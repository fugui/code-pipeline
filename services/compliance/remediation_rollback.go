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
	"time"
)

// Rollback 基于指定修复流水记录中的 before_snapshot 精准还原本次修改过的字段并触发 Verify 复检
func (s *RemediationService) Rollback(
	ctx context.Context,
	repoID, logID, operatorID uint,
	operatorName string,
	roles []string,
) (*RemediationExecutionResponse, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	if !s.complianceSvc.CanOperateRepoCompliance(operatorID, roles, repo) {
		return nil, svcerr.NewServiceError(http.StatusForbidden, "仅仓库负责人或平台管理员可执行合规配置回滚")
	}

	origLog, err := s.complianceRepo.FindRemediationLogByID(ctx, logID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "修复流水记录不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询修复流水失败", err)
	}
	if origLog.ManagedRepositoryID != repoID {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "修复流水不属于当前仓库")
	}
	if origLog.Status == models.RemediationStatusRunning {
		return nil, svcerr.NewServiceError(http.StatusConflict, "该修复流水尚在执行中，请稍后再试")
	}

	var selectedKeys []string
	if len(origLog.SelectedKeys) > 0 {
		if uErr := json.Unmarshal(origLog.SelectedKeys, &selectedKeys); uErr != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "解析原修复勾选规则失败", uErr)
		}
	}
	selectedKeys = normalizeDistinctKeys(selectedKeys)
	if len(selectedKeys) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "该流水未记录可回滚的字段集合")
	}

	var beforeSnap, afterSnap RemediationSnapshot
	if len(origLog.BeforeSnapshot) > 0 {
		if uErr := json.Unmarshal(origLog.BeforeSnapshot, &beforeSnap); uErr != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "解析修改前快照失败", uErr)
		}
	}
	if len(origLog.AfterSnapshot) > 0 {
		if uErr := json.Unmarshal(origLog.AfterSnapshot, &afterSnap); uErr != nil {
			log.Printf("[Remediation] 解析原修改后快照告警: %v", uErr)
		}
	}

	unlock, lockErr := s.acquireRepoLock(repoID)
	if lockErr != nil {
		return nil, lockErr
	}
	defer unlock()

	client, identity := s.resolveIdentity(ctx, operatorID, repo)
	currentBeforeRollback, err := s.captureSnapshot(ctx, client, identity, repo)
	if err != nil {
		return nil, err
	}
	curJSON, err := marshalSanitizedJSON(currentBeforeRollback)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化回滚前状态失败", err)
	}

	origIDCopy := origLog.ID
	rbLog := &models.ComplianceRemediationLog{
		ManagedRepositoryID: repoID,
		ActionType:          models.RemediationActionRollback,
		RollbackFromID:      &origIDCopy,
		OperatorID:          operatorID,
		OperatorName:        operatorName,
		Status:              models.RemediationStatusRunning,
		ExecIdentity:        identity,
		SelectedKeys:        origLog.SelectedKeys,
		BeforeSnapshot:      datatypes.JSON(curJSON),
		AfterSnapshot:       datatypes.JSON(`{}`),
		ItemResults:         datatypes.JSON(`[]`),
		CreatedAt:           time.Now(),
	}
	if createErr := s.complianceRepo.CreateRemediationLog(ctx, rbLog); createErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "创建回滚流水失败", createErr)
	}

	_, rules, err := s.loadBaselineRules(ctx, repo)
	if err != nil {
		return nil, err
	}
	ruleMap := make(map[string]models.ComplianceRule, len(rules))
	for _, r := range rules {
		ruleMap[r.CheckKey] = r
	}

	itemResults := s.executeRollbackSteps(ctx, client, identity, repo, ruleMap, selectedKeys, &beforeSnap, &afterSnap)

	afterRB, capErr := s.captureSnapshot(ctx, client, identity, repo)
	if capErr != nil {
		log.Printf("[Remediation] 采集仓库 %d 回滚后快照告警: %v", repoID, capErr)
		afterRB = currentBeforeRollback
	}
	afterRBJSON, mErr := marshalSanitizedJSON(afterRB)
	if mErr != nil {
		log.Printf("[Remediation] 序列化回滚后快照告警: %v", mErr)
		afterRBJSON = []byte(`{}`)
	}

	var report *models.RepoComplianceReport
	var reportIDAfter *uint
	_, verifiedReport, verifyErr := s.complianceSvc.AuditSingleRepoWithClient(ctx, repoID, client, codehub.IsUserIdentity(identity))
	if verifyErr != nil {
		log.Printf("[Remediation] 仓库 %d 回滚后 Verify 复检告警: %v", repoID, verifyErr)
	} else if verifiedReport != nil {
		report = verifiedReport
		rid := verifiedReport.ID
		reportIDAfter = &rid
	}

	finalStatus := summarizeItemResultsStatus(itemResults)
	itemResultsJSON, mResErr := json.Marshal(itemResults)
	if mResErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化回滚逐项结果失败", mResErr)
	}
	finishedAt := time.Now()
	if updErr := s.complianceRepo.UpdateRemediationLogFields(ctx, rbLog.ID, map[string]interface{}{
		"status":          finalStatus,
		"after_snapshot":  string(afterRBJSON),
		"item_results":    string(itemResultsJSON),
		"report_id_after": reportIDAfter,
		"finished_at":     finishedAt,
	}); updErr != nil {
		log.Printf("[Remediation] 回写回滚流水 %d 告警: %v", rbLog.ID, updErr)
	}
	rbLog.Status = finalStatus
	rbLog.AfterSnapshot = datatypes.JSON(afterRBJSON)
	rbLog.ItemResults = datatypes.JSON(itemResultsJSON)
	rbLog.ReportIDAfter = reportIDAfter
	rbLog.FinishedAt = &finishedAt

	return &RemediationExecutionResponse{
		RemediationLog:     rbLog,
		Log:                rbLog,
		Report:             report,
		ServiceAccountHint: s.serviceAccountHint(),
	}, nil
}

func (s *RemediationService) executeRollbackSteps(
	ctx context.Context,
	client codehub.Client,
	identity string,
	repo *models.ManagedRepository,
	ruleMap map[string]models.ComplianceRule,
	keys []string,
	origBefore *RemediationSnapshot,
	origAfter *RemediationSnapshot,
) []models.RemediationItemResult {
	repoStrID := strconv.Itoa(int(repo.ID))
	keySet := make(map[string]bool, len(keys))
	for _, k := range keys {
		keySet[k] = true
	}
	resultsByKey := make(map[string]models.RemediationItemResult, len(keys))

	// A 组安全属性精准还原
	if keySet["private_repo_required"] || keySet["non_open_source_required"] || keySet["request_access_disabled"] {
		var payload codehub.RepoSecurityUpdatePayload
		canRestorePair := false
		if keySet["private_repo_required"] || keySet["non_open_source_required"] {
			if (origBefore.Visibility == "private" || origBefore.Visibility == "internal") &&
				(origBefore.Security == "confidential" || origBefore.Security == "open_source") {
				payload.Visibility = origBefore.Visibility
				payload.Security = origBefore.Security
				canRestorePair = true
			}
		}
		if keySet["request_access_disabled"] {
			reqVal := origBefore.RequestAccessEnabled
			payload.RequestAccessEnabled = &reqVal
		}

		var secErr error
		if canRestorePair || payload.RequestAccessEnabled != nil {
			secErr = client.UpdateRemoteRepoSecurity(ctx, repoStrID, payload)
		}
		for _, k := range []string{"private_repo_required", "non_open_source_required", "request_access_disabled"} {
			if !keySet[k] {
				continue
			}
			r := models.RemediationItemResult{CheckKey: k, Label: ruleMap[k].Label}
			switch k {
			case "private_repo_required":
				r.TargetValue = origBefore.Visibility
				if !canRestorePair {
					r.Status = "skipped"
					r.ErrorReason = "原远端 visibility 枚举不在允许直接写回范围"
				}
			case "non_open_source_required":
				r.TargetValue = origBefore.Security
				if !canRestorePair {
					r.Status = "skipped"
					r.ErrorReason = "原远端 security 枚举不在允许直接写回范围"
				}
			case "request_access_disabled":
				r.TargetValue = strconv.FormatBool(origBefore.RequestAccessEnabled)
			}
			if r.Status == "" {
				s.fillItemResultError(&r, identity, secErr)
			}
			resultsByKey[k] = r
		}
	}

	// B 组 MR 设置：严格只还原 origBefore 中对应的 selected_keys 字段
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
	rollbackPatch := make(map[string]interface{})
	var selectedMRKeys []string
	for _, k := range mrKeys {
		if !keySet[k] {
			continue
		}
		selectedMRKeys = append(selectedMRKeys, k)
		if origBefore.MRSetting != nil {
			fieldName, origVal := mrOriginalSpecForRule(k, origBefore.MRSetting)
			rollbackPatch[fieldName] = origVal
		}
	}
	if len(selectedMRKeys) > 0 {
		var mrErr error
		if len(rollbackPatch) > 0 {
			mrErr = client.UpdateRemoteMrSetting(ctx, repoStrID, rollbackPatch)
		}
		for _, k := range selectedMRKeys {
			r := models.RemediationItemResult{
				CheckKey:    k,
				Label:       ruleMap[k].Label,
				TargetValue: currentMRFieldString(origBefore.MRSetting, k),
			}
			if origBefore.MRSetting == nil {
				r.Status = "skipped"
				r.ErrorReason = "原快照缺少 MR 设置信息"
			} else {
				s.fillItemResultError(&r, identity, mrErr)
			}
			resultsByKey[k] = r
		}
	}

	// C 组保护分支：仅还原修复前已存在的保护规则权限，绝不删除新建的保护分支
	var selectedProtKeys []string
	for _, k := range []string{"default_branch_protected", "force_push_disabled", "mr_audit_required"} {
		if keySet[k] {
			selectedProtKeys = append(selectedProtKeys, k)
		}
	}
	if len(selectedProtKeys) > 0 {
		if !origBefore.ProtectedExisted || origBefore.ProtectedBranch == nil {
			for _, k := range selectedProtKeys {
				resultsByKey[k] = models.RemediationItemResult{
					CheckKey:    k,
					Label:       ruleMap[k].Label,
					Status:      "skipped",
					TargetValue: "保持保护分支（安全策略不自动移除保护规则）",
				}
			}
		} else {
			defaultBranch := origBefore.DefaultBranch
			if strings.TrimSpace(defaultBranch) == "" {
				defaultBranch = s.defaultBranchForRepo(repo, origBefore)
			}
			origPush, origMerge, origPushUsers, origMergeUsers := extractLevelsAndUsersFromProtected(origBefore.ProtectedBranch)
			pbErr := client.UpdateProtectedBranch(ctx, repoStrID, codehub.UpdateProtectedBranchInput{
				Name:              defaultBranch,
				PushAccessLevels:  &origPush,
				MergeAccessLevels: &origMerge,
				PushUser:          &origPushUsers,
				MergeUser:         &origMergeUsers,
			})
			for _, k := range selectedProtKeys {
				r := models.RemediationItemResult{
					CheckKey:    k,
					Label:       ruleMap[k].Label,
					TargetValue: fmt.Sprintf("%s (push=%q, merge=%q)", defaultBranch, origPush, origMerge),
				}
				s.fillItemResultError(&r, identity, pbErr)
				resultsByKey[k] = r
			}
		}
	}

	// D 组 Webhook：安全原则不自动删除 Webhook
	if keySet["webhook_registered"] {
		resultsByKey["webhook_registered"] = models.RemediationItemResult{
			CheckKey:    "webhook_registered",
			Label:       ruleMap["webhook_registered"].Label,
			Status:      "skipped",
			TargetValue: "不自动删除已注册 Webhook",
		}
	}

	// E 组 Merge Gate 回滚
	if keySet["merge_gate_registered"] {
		r := models.RemediationItemResult{
			CheckKey: "merge_gate_registered",
			Label:    ruleMap["merge_gate_registered"].Label,
		}
		mgErr := s.rollbackMergeGate(ctx, client, repoStrID, origBefore, origAfter)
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

func (s *RemediationService) rollbackMergeGate(ctx context.Context, client codehub.Client, projectID string, origBefore, origAfter *RemediationSnapshot) error {
	if origBefore.MRSetting != nil {
		if err := client.UpdateRemoteMrSetting(ctx, projectID, map[string]interface{}{
			"evaluation_merge_gate": origBefore.MRSetting.MergeRequestSetting.EvaluationMergeGate,
		}); err != nil {
			return err
		}
	}
	if !origBefore.VerifyExisted {
		if origAfter != nil && origAfter.VerifyService != nil && origAfter.VerifyService.ID > 0 {
			return client.DeleteRemoteVerifyService(ctx, projectID, origAfter.VerifyService.ID)
		}
		return nil
	}
	if origBefore.VerifyService != nil && origBefore.VerifyService.ID > 0 {
		_, err := client.UpdateRemoteVerifyService(ctx, projectID, origBefore.VerifyService.ID, codehub.VerifyServicePayload{
			Name:            origBefore.VerifyService.Name,
			Active:          origBefore.VerifyService.Active,
			VerifyURL:       origBefore.VerifyService.VerifyURL,
			AppliedBranches: origBefore.VerifyService.AppliedBranches,
			AuthUser:        origBefore.VerifyService.AuthUser,
			PrivateKey:      "",
		})
		return err
	}
	return nil
}

// ListLogs 查询指定仓库的修复与回滚历史流水
func (s *RemediationService) ListLogs(ctx context.Context, repoID uint, limit int) ([]models.ComplianceRemediationLog, error) {
	if _, err := s.managedRepo.FindByID(ctx, repoID); err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	logs, err := s.complianceRepo.ListRemediationLogsByRepoID(ctx, repoID, limit)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询修复流水失败", err)
	}
	return logs, nil
}
