package compliance

import (
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Plan 执行 Dry-Run 合规差异计算与 Pre-flight 预检，生成修复方案与防漂移哈希
func (s *RemediationService) Plan(ctx context.Context, repoID, userID uint, roles []string) (*RemediationPlan, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	if !s.complianceSvc.CanOperateRepoCompliance(userID, roles, repo) {
		return nil, svcerr.NewServiceError(http.StatusForbidden, "仅仓库负责人或平台管理员可执行合规修复预览")
	}

	client, identity := s.resolveIdentity(ctx, userID, repo)
	baseline, rules, err := s.loadBaselineRules(ctx, repo)
	if err != nil {
		return nil, err
	}

	snap, err := s.captureSnapshot(ctx, client, identity, repo)
	if err != nil {
		return nil, err
	}

	preflight := s.collectPreflightInfo(ctx, repo)
	items := s.buildPlanItems(repo, rules, snap, preflight)

	canApply := false
	for _, it := range items {
		if it.RemediationType == models.RemediationTypeAuto && it.PreflightPassed {
			canApply = true
			break
		}
	}

	return &RemediationPlan{
		RepoID:             repo.ID,
		RepoName:           repo.Name,
		RepoPath:           s.resolveRepoResourcePath(ctx, repo),
		BaselineID:         baseline.ID,
		PlanHash:           ComputePlanHash(snap, baseline.ID),
		CanApply:           canApply,
		ServiceAccountHint: s.serviceAccountHint(),
		Items:              items,
	}, nil
}

func (s *RemediationService) buildPlanItems(
	repo *models.ManagedRepository,
	rules []models.ComplianceRule,
	snap *RemediationSnapshot,
	pf remediationPreflightInfo,
) []RemediationPlanItem {
	pushLevels, mergeLevels := s.protectRoleLevels()
	pushDesc := "禁止任何人直推 (push=\"\")"
	if pushLevels != "" {
		pushDesc = fmt.Sprintf("push=\"%s\"", pushLevels)
	}
	protectTarget := fmt.Sprintf("%s, merge=\"%s\"", pushDesc, mergeLevels)

	var items []RemediationPlanItem
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		remType, riskLevel := ComplianceRuleMetadata(rule.CheckKey)
		item := RemediationPlanItem{
			CheckKey:        rule.CheckKey,
			Dimension:       rule.Dimension,
			Label:           rule.Label,
			Severity:        rule.Severity,
			RemediationType: remType,
			RiskLevel:       riskLevel,
			PreflightPassed: true,
		}

		failed := false
		switch rule.CheckKey {
		case "private_repo_required":
			if snap.Visibility != "private" && snap.Visibility != "internal" {
				failed = true
				item.BeforeValue = snap.Visibility
				item.TargetValue = "private"
				item.PreflightWarning = "切换为私有仓后，未授权的非成员将立即失去克隆/访问权限，请确认团队成员均已加入项目组"
			}
		case "non_open_source_required":
			if snap.Security == "" || snap.Security == "open_source" {
				failed = true
				item.BeforeValue = snap.Security
				item.TargetValue = "confidential"
			}
		case "request_access_disabled":
			if snap.RequestAccessEnabled {
				failed = true
				item.BeforeValue = "true"
				item.TargetValue = "false"
			}
		case "disable_merge_by_self":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.DisableMergeBySelf {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
			}
		case "can_force_merge_disabled":
			if snap.MRSetting == nil || snap.MRSetting.MergeRequestSetting.CanForceMerge {
				failed = true
				item.BeforeValue = "true"
				item.TargetValue = "false"
			}
		case "reset_approvals_on_push":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.ResetApprovalsOnPush {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
			}
		case "discussions_resolved_required":
			if snap.MRSetting == nil || !snap.MRSetting.OnlyAllowMergeIfAllDiscussionsAreResolved {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
			}
		case "approval_min_approvers":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 1
			}
			cur := 0
			if snap.MRSetting != nil {
				cur = snap.MRSetting.MergeRequestSetting.ApprovalRequiredApprovers
			}
			if cur < threshold {
				failed = true
				item.BeforeValue = strconv.Itoa(cur)
				item.TargetValue = strconv.Itoa(threshold)
				if pf.activeCommitters < threshold {
					item.PreflightPassed = false
					item.PreflightWarning = fmt.Sprintf("平台当前活跃 Committer 为 %d 位，低于门槛 %d，开启后可能导致无人可批准 MR", pf.activeCommitters, threshold)
				} else {
					item.PreflightWarning = fmt.Sprintf("开启后每次 MR 需至少 %d 位法定审核人批准方能合入", threshold)
				}
			}
		case "pipeline_succeed_required":
			if snap.MRSetting == nil || !snap.MRSetting.OnlyAllowMergeIfPipelineSucceeds {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if !pf.hasPipeline {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓库尚未在本平台绑定 CI 流水线执行方案，开启后将导致所有 MR 无法合入"
				} else {
					item.PreflightWarning = "开启后必须等待 MR 流水线执行成功方可合入"
				}
			}
		case "must_pass_quality_gate":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.MustPassQualityGate {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if !pf.hasPipeline {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓库尚未在本平台绑定质量门禁/流水线方案，开启后将阻断 MR 合入"
				} else {
					item.PreflightWarning = "开启后必须通过质量门禁才可合入"
				}
			}
		case "mr_codecheck_enabled":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.MrCodeCheck {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if !pf.hasCodeCheck {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓库尚未关联 CodeCheck 静态检查任务，开启后将阻断 MR 合入"
				} else {
					item.PreflightWarning = "开启后强制校验 MR 代码静态检查通过"
				}
			}
		case "forced_rebuild_required":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.ForcedRebuildPipelineBeforeMerge {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if !pf.hasPipeline {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓库尚未绑定流水线方案，建议先配置流水线再开启强制重跑构建"
				} else {
					item.PreflightWarning = "开启后合入前如构建已过期将强制重跑"
				}
			}
		case "must_relate_issue":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.MustRelateIssue {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				item.PreflightWarning = "开启后所有 MR 必须关联需求/缺陷单据，请确认研发团队已在平台绑定工作项空间"
			}
		case "issues_check_passed_required":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.NeedAllIssuesCheckPassed {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.MustRelateIssue {
					item.PreflightPassed = false
					item.PreflightWarning = "前置规则「MR 必须关联工作项」尚未开启，建议先开启或同步勾选 must_relate_issue"
				} else {
					item.PreflightWarning = "开启后需关联工作项状态流转核验通过"
				}
			}
		case "auto_delete_source_branch":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.DeleteSourceBranchWhenMerged {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
			}
		case "default_branch_protected":
			if !snap.ProtectedExisted {
				failed = true
				item.BeforeValue = fmt.Sprintf("默认分支 %s 未保护", snap.DefaultBranch)
				item.TargetValue = fmt.Sprintf("保护 %s (%s)", snap.DefaultBranch, protectTarget)
				if snap.EmptyRepo {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓为空仓尚无初始化分支，请先初始化代码提交后再设置分支保护"
				}
			}
		case "force_push_disabled":
			if !snap.ProtectedExisted || snap.ProtectedBranch == nil || snap.ProtectedBranch.HasPushPermission() {
				failed = true
				if !snap.ProtectedExisted || snap.ProtectedBranch == nil {
					item.BeforeValue = "未配置保护分支"
				} else {
					item.BeforeValue = fmt.Sprintf("允许直推: %s", snap.ProtectedBranch.PushAllowedSummary())
				}
				item.TargetValue = pushDesc
				if snap.EmptyRepo {
					item.PreflightPassed = false
					item.PreflightWarning = "空仓尚无分支，请先初始化代码后再设置禁止直推/强推"
				}
			}
		case "mr_audit_required":
			if !snap.ProtectedExisted || snap.ProtectedBranch == nil || snap.ProtectedBranch.IsEmptyRule() || snap.ProtectedBranch.HasPushPermission() {
				failed = true
				switch {
				case !snap.ProtectedExisted || snap.ProtectedBranch == nil:
					item.BeforeValue = "未配置保护分支"
				case snap.ProtectedBranch.IsEmptyRule():
					item.BeforeValue = "空规则（无人可推且无人可合并）"
				default:
					item.BeforeValue = fmt.Sprintf("允许直推绕过 MR: %s", snap.ProtectedBranch.PushAllowedSummary())
				}
				item.TargetValue = protectTarget
				if snap.EmptyRepo {
					item.PreflightPassed = false
					item.PreflightWarning = "空仓尚无分支，请先初始化代码后再配置保护分支 MR 审核"
				}
			}
		case "webhook_registered":
			if !snap.WebhookRegistered {
				failed = true
				item.BeforeValue = "未注册"
				item.TargetValue = "注册 CodeHub Webhook"
				if !pf.hasWebhookCfg {
					item.PreflightPassed = false
					item.PreflightWarning = "系统尚未配置 pipeline_system.webhook_callback_url，无法注册 Webhook"
				}
			}
		case "merge_gate_registered":
			evalGate := snap.MRSetting != nil && snap.MRSetting.MergeRequestSetting.EvaluationMergeGate
			if !evalGate || !snap.VerifyExisted || snap.VerifyService == nil || !snap.VerifyService.Active {
				failed = true
				item.BeforeValue = fmt.Sprintf("开关:%v, 服务:%v", evalGate, snap.VerifyExisted && snap.VerifyService != nil && snap.VerifyService.Active)
				item.TargetValue = "注册/激活 mr_verify_services + evaluation_merge_gate=true"
				if !pf.hasMergeGateCfg {
					item.PreflightPassed = false
					item.PreflightWarning = "系统尚未配置 pipeline_system.merge_gate_callback_url，无法启用 Merge Gate"
				}
			}
		case "has_description":
			if strings.TrimSpace(repo.Description) == "" {
				failed = true
				item.BeforeValue = "无描述信息"
				item.TargetValue = "补充仓库描述（引导操作）"
				item.PreflightWarning = "请在仓库管控列表「编辑」窗口完善描述信息"
			}
		case "has_language":
			if strings.TrimSpace(repo.Language) == "" {
				failed = true
				item.BeforeValue = "未标识语言"
				item.TargetValue = "设置开发语言（引导操作）"
				item.PreflightWarning = "请在仓库管控列表「编辑」窗口设置语言标识"
			}
		case "stale_merged_limit":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 10
			}
			if repo.StaleMergedCount > threshold {
				failed = true
				item.BeforeValue = fmt.Sprintf("%d", repo.StaleMergedCount)
				item.TargetValue = fmt.Sprintf("≤ %d（引导清理已合并分支）", threshold)
				item.PreflightWarning = "请进入「分支审计」Tab 二次确认后批量清理已合并分支"
			}
		case "has_owner":
			if repo.OwnerID == 0 {
				failed = true
				item.BeforeValue = "未指派负责人"
				item.TargetValue = "指定 Owner（引导操作）"
				item.PreflightWarning = "请编辑元数据指派明确负责人"
			}
		case "has_department":
			if repo.DepartmentID == nil || *repo.DepartmentID == 0 {
				failed = true
				item.BeforeValue = "未归属部门"
				item.TargetValue = "归属部门（引导操作）"
				item.PreflightWarning = "请编辑元数据归属部门"
			}
		case "has_subsystem":
			if repo.SubsystemID == nil || *repo.SubsystemID == 0 {
				failed = true
				item.BeforeValue = "未归属子系统"
				item.TargetValue = "归属子系统（引导操作）"
				item.PreflightWarning = "请编辑元数据归属子系统"
			}
		case "stale_unmerged_limit":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 5
			}
			if repo.StaleUnmergedCount > threshold {
				failed = true
				item.BeforeValue = fmt.Sprintf("%d", repo.StaleUnmergedCount)
				item.TargetValue = fmt.Sprintf("≤ %d（人工确认清理）", threshold)
				item.PreflightWarning = "未合并分支可能含在研代码，禁止自动删除，请进入「分支审计」Tab 通知作者确认"
			}
		case "repo_storage_limit":
			// 仅做人工指引
		case "committer_group_required":
			// 人工指引
		}

		if !failed {
			continue
		}
		if remType == models.RemediationTypeAuto && riskLevel == models.RiskLevelSafe && item.PreflightPassed {
			item.DefaultSelected = true
		}
		items = append(items, item)
	}
	return items
}

// BatchPlan 并发生成多个仓库的「一键合格」Dry-Run Diff 影响评估汇总（仅信号量限流，不写远端）
func (s *RemediationService) BatchPlan(
	ctx context.Context,
	userID uint,
	roles []string,
	req BatchRemediationPlanRequest,
) (*BatchRemediationPlanResponse, error) {
	repoIDs := normalizeDistinctRepoIDs(req.RepoIDs)
	if len(repoIDs) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "请至少选择一个代码仓")
	}
	if len(repoIDs) > 200 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "单次批量预览最多支持 200 个代码仓")
	}

	items := make([]BatchRemediationPlanRepoItem, len(repoIDs))
	sem := make(chan struct{}, s.batchConcurrency())
	var wg sync.WaitGroup

	for idx, rID := range repoIDs {
		wg.Add(1)
		go func(i int, repoID uint) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			plan, err := s.Plan(ctx, repoID, userID, roles)
			if err != nil {
				repoName := ""
				if r, rErr := s.managedRepo.FindByID(ctx, repoID); rErr == nil && r != nil {
					repoName = r.Name
				}
				items[i] = BatchRemediationPlanRepoItem{
					RepoID:   repoID,
					RepoName: repoName,
					Status:   "failed",
					Error:    err.Error(),
				}
				return
			}

			safeKeys := make([]string, 0)
			blockingKeys := make([]string, 0)
			manualKeys := make([]string, 0)
			for _, p := range plan.Items {
				if p.RemediationType == models.RemediationTypeAuto && p.RiskLevel == models.RiskLevelSafe {
					safeKeys = append(safeKeys, p.CheckKey)
				} else if p.RemediationType == models.RemediationTypeAuto && p.RiskLevel == models.RiskLevelBlocking {
					blockingKeys = append(blockingKeys, p.CheckKey)
				} else {
					manualKeys = append(manualKeys, p.CheckKey)
				}
			}
			items[i] = BatchRemediationPlanRepoItem{
				RepoID:       repoID,
				RepoName:     plan.RepoName,
				Status:       "ready",
				CanApply:     plan.CanApply,
				SafeKeys:     safeKeys,
				BlockingKeys: blockingKeys,
				ManualKeys:   manualKeys,
			}
		}(idx, rID)
	}
	wg.Wait()

	resp := &BatchRemediationPlanResponse{
		TotalRepos: len(items),
		Items:      items,
	}
	for _, it := range items {
		if it.Status == "ready" {
			resp.ReadyRepos++
			resp.TotalSafeItems += len(it.SafeKeys)
			resp.TotalBlockingItems += len(it.BlockingKeys)
		} else {
			resp.FailedRepos++
		}
	}
	return resp, nil
}
