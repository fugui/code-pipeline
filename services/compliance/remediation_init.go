package compliance

import (
	"code-pipeline/models"
	"code-pipeline/services/clients/codehub"
	"context"
	"fmt"
	"strings"
)

// EnsureProtectedBranchTwoStep 执行「POST /protected_branches + PUT /repository/branches/protect」两步建规，消除全员无权空规则缺陷
func (s *RemediationService) EnsureProtectedBranchTwoStep(ctx context.Context, projectID, branchName string) error {
	branchName = strings.TrimSpace(branchName)
	if branchName == "" {
		branchName = "master"
	}
	if err := s.codehubClient.CreateEmptyProtectedBranch(ctx, projectID, branchName); err != nil && !codehub.IsProtectedBranchExistsErr(err) {
		return err
	}
	pushLevels, mergeLevels := s.protectRoleLevels()
	emptyUser := ""
	return s.codehubClient.UpdateProtectedBranch(ctx, projectID, codehub.UpdateProtectedBranchInput{
		Name:              branchName,
		PushAccessLevels:  &pushLevels,
		MergeAccessLevels: &mergeLevels,
		PushUser:          &emptyUser,
	})
}

// InitializeSafeBaselineForNewRepo 为审批新建的代码仓自动初始化全局基线中的 safe 低风险自动项
func (s *RemediationService) InitializeSafeBaselineForNewRepo(ctx context.Context, repo *models.ManagedRepository, operatorID uint) (string, error) {
	if repo == nil {
		return "completed", nil
	}
	_, rules, err := s.loadBaselineRules(ctx, repo)
	if err != nil {
		return "partial_failed", err
	}

	client, identity := s.resolveIdentity(ctx, operatorID, repo)
	snap, snapErr := s.captureSnapshot(ctx, client, identity, repo)
	if snapErr != nil {
		return "partial_failed", snapErr
	}

	var initKeys []string
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		remType, riskLevel := ComplianceRuleMetadata(r.CheckKey)
		if remType != models.RemediationTypeAuto || riskLevel != models.RiskLevelSafe {
			continue
		}
		if r.CheckKey == "webhook_registered" && repo.WebhookRegistered {
			continue
		}
		if r.CheckKey == "merge_gate_registered" && (s.cfg == nil || strings.TrimSpace(s.cfg.PipelineSystem.MergeGateCallbackURL) == "") {
			continue
		}
		if snap.EmptyRepo && (r.CheckKey == "default_branch_protected" || r.CheckKey == "force_push_disabled" || r.CheckKey == "mr_audit_required") {
			continue
		}
		initKeys = append(initKeys, r.CheckKey)
	}
	if len(initKeys) == 0 {
		return "completed", nil
	}

	resp, applyErr := s.applyInternal(ctx, repo, operatorID, "system-init", ApplyRemediationRequest{
		CheckKeys: initKeys,
	}, models.RemediationActionInitOnCreate)
	if applyErr != nil {
		return "partial_failed", applyErr
	}
	if resp.Log != nil && resp.Log.Status != models.RemediationStatusSuccess {
		return "partial_failed", fmt.Errorf("建仓默认合规初始化部分失败 (status=%s)", resp.Log.Status)
	}
	return "completed", nil
}
