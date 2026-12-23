package compliance

import (
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/svcerr"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gorm.io/datatypes"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Apply 校验互斥锁、plan_hash 防漂移与权限后，执行勾选的自动化修复并在完成后自动 Verify 复检
func (s *RemediationService) Apply(
	ctx context.Context,
	repoID, operatorID uint,
	operatorName string,
	roles []string,
	req ApplyRemediationRequest,
) (*RemediationExecutionResponse, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	if !s.complianceSvc.CanOperateRepoCompliance(operatorID, roles, repo) {
		return nil, svcerr.NewServiceError(http.StatusForbidden, "仅仓库负责人或平台管理员可执行一键合格修复")
	}

	return s.applyInternal(ctx, repo, operatorID, operatorName, req, models.RemediationActionApply)
}

func (s *RemediationService) applyInternal(
	ctx context.Context,
	repo *models.ManagedRepository,
	operatorID uint,
	operatorName string,
	req ApplyRemediationRequest,
	actionType string,
) (*RemediationExecutionResponse, error) {
	keys := normalizeDistinctKeys(req.CheckKeys)
	if len(keys) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "请至少勾选一项需要自动修复的规则")
	}

	baseline, rules, err := s.loadBaselineRules(ctx, repo)
	if err != nil {
		return nil, err
	}
	ruleMap := make(map[string]models.ComplianceRule, len(rules))
	for _, r := range rules {
		if r.Enabled {
			ruleMap[r.CheckKey] = r
		}
	}

	hasBlocking := false
	for _, key := range keys {
		if _, ok := ruleMap[key]; !ok {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("规则 %s 不在当前启用基线中", key))
		}
		remType, riskLevel := ComplianceRuleMetadata(key)
		if remType != models.RemediationTypeAuto {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("规则 %s (%s) 不支持自动化下发，请按引导手工处理", key, remType))
		}
		if riskLevel == models.RiskLevelBlocking {
			hasBlocking = true
		}
	}
	if hasBlocking && !req.AcknowledgeBlocking {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "勾选列表包含强门禁阻断类规则，请显式确认 acknowledge_blocking=true")
	}

	unlock, lockErr := s.acquireRepoLock(repo.ID)
	if lockErr != nil {
		return nil, lockErr
	}
	defer unlock()

	client, identity := s.resolveIdentity(ctx, operatorID, repo)
	beforeSnap, err := s.captureSnapshot(ctx, client, identity, repo)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.PlanHash) != "" {
		currentHash := ComputePlanHash(beforeSnap, baseline.ID)
		if strings.TrimSpace(req.PlanHash) != currentHash {
			return nil, svcerr.NewServiceError(http.StatusConflict, "远端仓库配置在预览后发生变化，请重新生成修复计划后再执行")
		}
	}

	// Pre-flight 阻断检查（仅针对手动 Apply；建仓初始化时只下发 safe 项）
	if actionType == models.RemediationActionApply && hasBlocking {
		pf := s.collectPreflightInfo(ctx, repo)
		planItems := s.buildPlanItems(repo, rules, beforeSnap, pf)
		planByKey := make(map[string]RemediationPlanItem, len(planItems))
		for _, it := range planItems {
			planByKey[it.CheckKey] = it
		}
		for _, key := range keys {
			if _, risk := ComplianceRuleMetadata(key); risk == models.RiskLevelBlocking {
				if it, exists := planByKey[key]; exists && !it.PreflightPassed {
					return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("规则 %s Pre-flight 预检未通过: %s", key, it.PreflightWarning))
				}
			}
		}
	}

	beforeJSON, err := marshalSanitizedJSON(beforeSnap)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化修复前快照失败", err)
	}
	keysJSON, err := json.Marshal(keys)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化修复规则列表失败", err)
	}

	remLog := &models.ComplianceRemediationLog{
		ManagedRepositoryID: repo.ID,
		ActionType:          actionType,
		OperatorID:          operatorID,
		OperatorName:        operatorName,
		Status:              models.RemediationStatusRunning,
		ExecIdentity:        identity,
		SelectedKeys:        datatypes.JSON(keysJSON),
		BeforeSnapshot:      datatypes.JSON(beforeJSON),
		AfterSnapshot:       datatypes.JSON(`{}`),
		ItemResults:         datatypes.JSON(`[]`),
		CreatedAt:           time.Now(),
	}
	if createErr := s.complianceRepo.CreateRemediationLog(ctx, remLog); createErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "记录修复流水失败", createErr)
	}

	itemResults := s.executeApplySteps(ctx, client, identity, repo, ruleMap, keys, beforeSnap)

	afterSnap, capAfterErr := s.captureSnapshot(ctx, client, identity, repo)
	if capAfterErr != nil {
		log.Printf("[Remediation] 采集仓库 %d 修复后快照告警: %v", repo.ID, capAfterErr)
		afterSnap = beforeSnap
	}
	afterJSON, mAfterErr := marshalSanitizedJSON(afterSnap)
	if mAfterErr != nil {
		log.Printf("[Remediation] 序列化修复后快照告警: %v", mAfterErr)
		afterJSON = []byte(`{}`)
	}

	var report *models.RepoComplianceReport
	var reportIDAfter *uint
	if actionType != models.RemediationActionInitOnCreate {
		_, verifiedReport, verifyErr := s.complianceSvc.AuditSingleRepoWithClient(ctx, repo.ID, client, codehub.IsUserIdentity(identity))
		if verifyErr != nil {
			log.Printf("[Remediation] 仓库 %d 自动 Verify 复检告警: %v", repo.ID, verifyErr)
		} else if verifiedReport != nil {
			report = verifiedReport
			rid := verifiedReport.ID
			reportIDAfter = &rid
		}
	}

	finalStatus := summarizeItemResultsStatus(itemResults)
	itemResultsJSON, mResErr := json.Marshal(itemResults)
	if mResErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化逐项修复结果失败", mResErr)
	}
	finishedAt := time.Now()
	updates := map[string]interface{}{
		"status":          finalStatus,
		"after_snapshot":  string(afterJSON),
		"item_results":    string(itemResultsJSON),
		"report_id_after": reportIDAfter,
		"finished_at":     finishedAt,
	}
	if updErr := s.complianceRepo.UpdateRemediationLogFields(ctx, remLog.ID, updates); updErr != nil {
		log.Printf("[Remediation] 回写修复流水 %d 状态告警: %v", remLog.ID, updErr)
	}
	remLog.Status = finalStatus
	remLog.AfterSnapshot = datatypes.JSON(afterJSON)
	remLog.ItemResults = datatypes.JSON(itemResultsJSON)
	remLog.ReportIDAfter = reportIDAfter
	remLog.FinishedAt = &finishedAt

	return &RemediationExecutionResponse{
		RemediationLog:     remLog,
		Log:                remLog,
		Report:             report,
		ServiceAccountHint: s.serviceAccountHint(),
	}, nil
}

func (s *RemediationService) executeApplySteps(
	ctx context.Context,
	client codehub.Client,
	identity string,
	repo *models.ManagedRepository,
	ruleMap map[string]models.ComplianceRule,
	keys []string,
	before *RemediationSnapshot,
) []models.RemediationItemResult {
	repoStrID := strconv.Itoa(int(repo.ID))
	keySet := make(map[string]bool, len(keys))
	for _, k := range keys {
		keySet[k] = true
	}
	resultsByKey := make(map[string]models.RemediationItemResult, len(keys))

	// A 组：项目基础安全与权限开关 PUT /projects/{id}
	if keySet["private_repo_required"] || keySet["non_open_source_required"] || keySet["request_access_disabled"] {
		var secPayload codehub.RepoSecurityUpdatePayload
		needPair := keySet["private_repo_required"] || keySet["non_open_source_required"]
		if needPair {
			vis := before.Visibility
			if keySet["private_repo_required"] || (vis != "private" && vis != "internal") {
				vis = "private"
			}
			sec := before.Security
			if keySet["non_open_source_required"] || (sec != "confidential" && sec != "open_source") {
				sec = "confidential"
			}
			secPayload.Visibility = vis
			secPayload.Security = sec
		}
		if keySet["request_access_disabled"] {
			disableReq := false
			secPayload.RequestAccessEnabled = &disableReq
		}

		err := client.UpdateRemoteRepoSecurity(ctx, repoStrID, secPayload)
		for _, k := range []string{"private_repo_required", "non_open_source_required", "request_access_disabled"} {
			if !keySet[k] {
				continue
			}
			r := models.RemediationItemResult{
				CheckKey: k,
				Label:    ruleMap[k].Label,
			}
			switch k {
			case "private_repo_required":
				r.BeforeValue = before.Visibility
				r.TargetValue = secPayload.Visibility
			case "non_open_source_required":
				r.BeforeValue = before.Security
				r.TargetValue = secPayload.Security
			case "request_access_disabled":
				r.BeforeValue = strconv.FormatBool(before.RequestAccessEnabled)
				r.TargetValue = "false"
			}
			s.fillItemResultError(&r, identity, err)
			resultsByKey[k] = r
		}
	}

	// B 组：MR 与质量/追溯设置 PUT /projects/{id}/merge_requests/setting（局部更新）
	mrPatch := make(map[string]interface{})
	mrKeys := []string{
		"disable_merge_by_self",
		"can_force_merge_disabled",
		"reset_approvals_on_push",
		"discussions_resolved_required",
		"approval_min_approvers",
		"pipeline_succeed_required",
		"must_pass_quality_gate",
		"mr_codecheck_enabled",
		"forced_rebuild_required",
		"must_relate_issue",
		"issues_check_passed_required",
		"auto_delete_source_branch",
	}
	var selectedMRKeys []string
	for _, k := range mrKeys {
		if !keySet[k] {
			continue
		}
		selectedMRKeys = append(selectedMRKeys, k)
		rule := ruleMap[k]
		fieldName, targetVal := mrPatchSpecForRule(k, rule)
		mrPatch[fieldName] = targetVal
	}
	if len(selectedMRKeys) > 0 {
		mrErr := client.UpdateRemoteMrSetting(ctx, repoStrID, mrPatch)
		for _, k := range selectedMRKeys {
			rule := ruleMap[k]
			_, targetVal := mrPatchSpecForRule(k, rule)
			r := models.RemediationItemResult{
				CheckKey:    k,
				Label:       rule.Label,
				BeforeValue: currentMRFieldString(before.MRSetting, k),
				TargetValue: fmt.Sprint(targetVal),
			}
			s.fillItemResultError(&r, identity, mrErr)
			resultsByKey[k] = r
		}
	}

	// C 组：保护分支规则（两步建规或原地更新）
	var selectedProtKeys []string
	for _, k := range []string{"default_branch_protected", "force_push_disabled", "mr_audit_required"} {
		if keySet[k] {
			selectedProtKeys = append(selectedProtKeys, k)
		}
	}
	if len(selectedProtKeys) > 0 {
		defaultBranch := s.defaultBranchForRepo(repo, before)
		pushLevels, mergeLevels := s.protectRoleLevels()
		var protErr error
		if before.EmptyRepo {
			protErr = fmt.Errorf("该仓为空仓尚无分支 %s，请先初始化代码提交", defaultBranch)
		} else {
			if !before.ProtectedExisted {
				createErr := client.CreateEmptyProtectedBranch(ctx, repoStrID, defaultBranch)
				if createErr != nil && !codehub.IsProtectedBranchExistsErr(createErr) {
					protErr = createErr
				}
			}
			if protErr == nil {
				emptyUser := ""
				updateInput := codehub.UpdateProtectedBranchInput{
					Name:             defaultBranch,
					PushAccessLevels: &pushLevels,
					PushUser:         &emptyUser,
				}
				if keySet["default_branch_protected"] || keySet["mr_audit_required"] || !before.ProtectedExisted {
					updateInput.MergeAccessLevels = &mergeLevels
				}
				protErr = client.UpdateProtectedBranch(ctx, repoStrID, updateInput)
			}
		}
		for _, k := range selectedProtKeys {
			r := models.RemediationItemResult{
				CheckKey:    k,
				Label:       ruleMap[k].Label,
				BeforeValue: fmt.Sprintf("protected=%v", before.ProtectedExisted),
				TargetValue: fmt.Sprintf("%s (push=%q, merge=%q)", defaultBranch, pushLevels, mergeLevels),
			}
			s.fillItemResultError(&r, identity, protErr)
			resultsByKey[k] = r
		}
	}

	// D 组：Webhook 注册
	if keySet["webhook_registered"] {
		r := models.RemediationItemResult{
			CheckKey:    "webhook_registered",
			Label:       ruleMap["webhook_registered"].Label,
			BeforeValue: strconv.FormatBool(before.WebhookRegistered),
			TargetValue: "true",
		}
		var whErr error
		if before.WebhookRegistered {
			r.Status = "success"
		} else if client == nil {
			whErr = errors.New("codehub client not configured")
		} else {
			whErr = client.RegisterWebhook(ctx, repoStrID, nil)
			if whErr == nil {
				if updErr := s.managedRepo.UpdateFields(ctx, repo.ID, map[string]interface{}{
					"webhook_registered": true,
				}); updErr != nil {
					log.Printf("[Remediation] 回写仓库 %d WebhookRegistered=true 告警: %v", repo.ID, updErr)
				}
			}
		}
		if r.Status == "" {
			s.fillItemResultError(&r, identity, whErr)
		}
		resultsByKey["webhook_registered"] = r
	}

	// E 组：Merge Gate（注册/激活 mr_verify_services + 开启 evaluation_merge_gate）
	if keySet["merge_gate_registered"] {
		r := models.RemediationItemResult{
			CheckKey:    "merge_gate_registered",
			Label:       ruleMap["merge_gate_registered"].Label,
			BeforeValue: fmt.Sprintf("existed=%v", before.VerifyExisted),
			TargetValue: "evaluation_merge_gate=true & verify_service active",
		}
		mgErr := s.remediateMergeGate(ctx, client, repo, before)
		s.fillItemResultError(&r, identity, mgErr)
		resultsByKey["merge_gate_registered"] = r
	}

	ordered := make([]models.RemediationItemResult, 0, len(keys))
	for _, k := range keys {
		if r, ok := resultsByKey[k]; ok {
			ordered = append(ordered, r)
		}
	}
	return ordered
}

func (s *RemediationService) remediateMergeGate(ctx context.Context, client codehub.Client, repo *models.ManagedRepository, before *RemediationSnapshot) error {
	callbackURL := ""
	if s.cfg != nil {
		callbackURL = strings.TrimRight(strings.TrimSpace(s.cfg.PipelineSystem.MergeGateCallbackURL), "/")
	}
	if callbackURL == "" {
		return errors.New("pipeline_system.merge_gate_callback_url 未配置，无法启用 Merge Gate")
	}

	repoStrID := strconv.Itoa(int(repo.ID))
	defaultBranch := s.defaultBranchForRepo(repo, before)

	if before.VerifyExisted && before.VerifyService != nil && before.VerifyService.ID > 0 {
		mergedBranches := mergeAppliedBranches(before.VerifyService.AppliedBranches, defaultBranch)
		name := strings.TrimSpace(before.VerifyService.Name)
		if name == "" {
			name = "default"
		}
		_, err := client.UpdateRemoteVerifyService(ctx, repoStrID, before.VerifyService.ID, codehub.VerifyServicePayload{
			Name:            name,
			Active:          true,
			VerifyURL:       callbackURL,
			AppliedBranches: mergedBranches,
			AuthUser:        before.VerifyService.AuthUser,
			PrivateKey:      "",
		})
		if err != nil {
			return err
		}
	} else {
		_, err := client.CreateRemoteVerifyService(ctx, repoStrID, codehub.VerifyServicePayload{
			Name:            "default",
			Active:          true,
			VerifyURL:       callbackURL,
			AppliedBranches: defaultBranch,
			AuthUser:        "",
			PrivateKey:      "",
		})
		if err != nil {
			return err
		}
	}

	return client.UpdateRemoteMrSetting(ctx, repoStrID, map[string]interface{}{
		"evaluation_merge_gate": true,
	})
}

// BatchApply 使用信号量限流并发执行多仓「一键合格」（未指定 CheckKeys 时默认仅自动执行 safe 项）
func (s *RemediationService) BatchApply(
	ctx context.Context,
	operatorID uint,
	operatorName string,
	roles []string,
	req BatchRemediationApplyRequest,
) (*BatchRemediationApplyResponse, error) {
	repoIDs := normalizeDistinctRepoIDs(req.RepoIDs)
	if len(repoIDs) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "请至少选择一个代码仓")
	}
	if len(repoIDs) > 200 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "单次批量修复最多支持 200 个代码仓")
	}

	explicitKeys := normalizeDistinctKeys(req.CheckKeys)
	results := make([]BatchRemediationApplyRepoResult, len(repoIDs))
	sem := make(chan struct{}, s.batchConcurrency())
	var wg sync.WaitGroup

	for idx, rID := range repoIDs {
		wg.Add(1)
		go func(i int, repoID uint) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			repo, err := s.managedRepo.FindByID(ctx, repoID)
			if err != nil {
				results[i] = BatchRemediationApplyRepoResult{
					RepoID: repoID,
					Status: "failed",
					Error:  err.Error(),
				}
				return
			}
			if !s.complianceSvc.CanOperateRepoCompliance(operatorID, roles, repo) {
				results[i] = BatchRemediationApplyRepoResult{
					RepoID:   repoID,
					RepoName: repo.Name,
					Status:   "failed",
					Error:    "无权操作该仓库合规修复",
				}
				return
			}

			var keysToApply []string
			if len(explicitKeys) > 0 {
				keysToApply = explicitKeys
			} else {
				plan, pErr := s.Plan(ctx, repoID, operatorID, roles)
				if pErr != nil {
					results[i] = BatchRemediationApplyRepoResult{
						RepoID:   repoID,
						RepoName: repo.Name,
						Status:   "failed",
						Error:    pErr.Error(),
					}
					return
				}
				for _, it := range plan.Items {
					if it.RemediationType == models.RemediationTypeAuto && it.RiskLevel == models.RiskLevelSafe && it.PreflightPassed {
						keysToApply = append(keysToApply, it.CheckKey)
					}
				}
			}
			if len(keysToApply) == 0 {
				results[i] = BatchRemediationApplyRepoResult{
					RepoID:   repoID,
					RepoName: repo.Name,
					Status:   "skipped",
				}
				return
			}

			execResp, applyErr := s.applyInternal(ctx, repo, operatorID, operatorName, ApplyRemediationRequest{
				CheckKeys:           keysToApply,
				AcknowledgeBlocking: req.AcknowledgeBlocking,
			}, models.RemediationActionApply)
			if applyErr != nil {
				results[i] = BatchRemediationApplyRepoResult{
					RepoID:   repoID,
					RepoName: repo.Name,
					Status:   "failed",
					Error:    applyErr.Error(),
				}
				return
			}

			out := BatchRemediationApplyRepoResult{
				RepoID:   repoID,
				RepoName: repo.Name,
				Status:   models.RemediationStatusSuccess,
			}
			if execResp.Log != nil {
				out.LogID = execResp.Log.ID
				out.Status = execResp.Log.Status
			}
			if execResp.Report != nil {
				score := execResp.Report.Score
				out.ScoreAfter = &score
				out.GradeAfter = execResp.Report.Grade
			}
			results[i] = out
		}(idx, rID)
	}
	wg.Wait()

	resp := &BatchRemediationApplyResponse{
		TotalRepos: len(results),
		Results:    results,
	}
	for _, r := range results {
		switch r.Status {
		case models.RemediationStatusSuccess:
			resp.SucceededRepos++
		case models.RemediationStatusPartialFailed:
			resp.PartialFailedRepos++
		case "skipped":
			resp.SkippedRepos++
		default:
			resp.FailedRepos++
		}
	}
	return resp, nil
}
