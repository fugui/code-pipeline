package compliance

import (
	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// CanOperateRepoCompliance 判断操作者是否有权执行单仓巡检、修复计划/下发与回滚（Owner + Admin）
func (s *ComplianceService) CanOperateRepoCompliance(userID uint, roles []string, repo *models.ManagedRepository) bool {
	for _, r := range roles {
		if r == commonAuth.RoleSuperAdmin || r == commonAuth.RolePipelineAdmin {
			return true
		}
	}
	return repo != nil && userID > 0 && repo.OwnerID > 0 && repo.OwnerID == userID
}

// ComplianceExemptionCreateInput 定义新增单仓规则豁免入参
type ComplianceExemptionCreateInput struct {
	CheckKey    string
	Reason      string
	ExpiresAt   time.Time
	ApplicantID uint
	ApproverID  *uint
}

func isKnownComplianceCheckKey(checkKey string) bool {
	for _, r := range DefaultComplianceRules() {
		if r.CheckKey == checkKey {
			return true
		}
	}
	return false
}

// ListRepoExemptions 查询单仓的全部规则豁免记录
func (s *ComplianceService) ListRepoExemptions(ctx context.Context, repoID uint) ([]models.ComplianceExemption, error) {
	if _, err := s.managedRepo.FindByID(ctx, repoID); err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	items, err := s.complianceRepo.ListExemptionsByRepoID(ctx, repoID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规豁免失败", err)
	}
	return items, nil
}

// CreateRepoExemption 新增/审批单仓规则豁免，并自动触发单仓合规复检刷新状态
func (s *ComplianceService) CreateRepoExemption(ctx context.Context, repoID uint, input ComplianceExemptionCreateInput) (*models.ComplianceExemption, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	checkKey := strings.TrimSpace(input.CheckKey)
	if !isKnownComplianceCheckKey(checkKey) {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "无效的合规检查项 check_key")
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "豁免原因不能为空")
	}
	if !input.ExpiresAt.After(time.Now().UTC()) {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "豁免失效时间必须晚于当前时间")
	}

	approverID := input.ApproverID
	if approverID == nil && input.ApplicantID > 0 {
		uid := input.ApplicantID
		approverID = &uid
	}
	entry := &models.ComplianceExemption{
		ManagedRepositoryID: repo.ID,
		CheckKey:            checkKey,
		Reason:              reason,
		ApplicantID:         input.ApplicantID,
		ApproverID:          approverID,
		Status:              models.ExemptionStatusApproved,
		ExpiresAt:           input.ExpiresAt.UTC(),
	}
	if err := s.complianceRepo.CreateExemption(ctx, entry); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "创建合规豁免失败", err)
	}
	return entry, nil
}

// RevokeRepoExemption 撤销单仓指定规则豁免
func (s *ComplianceService) RevokeRepoExemption(ctx context.Context, repoID, exemptionID uint) (*models.ComplianceExemption, error) {
	entry, err := s.complianceRepo.FindExemptionByID(ctx, exemptionID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "合规豁免记录不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规豁免失败", err)
	}
	if entry.ManagedRepositoryID != repoID {
		return nil, svcerr.NewServiceError(http.StatusNotFound, "该豁免记录不属于当前仓库")
	}
	if entry.Status == models.ExemptionStatusRevoked {
		return entry, nil
	}
	if err := s.complianceRepo.UpdateExemptionFields(ctx, entry.ID, map[string]interface{}{
		"status":     models.ExemptionStatusRevoked,
		"updated_at": time.Now().UTC(),
	}); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "撤销合规豁免失败", err)
	}
	updated, err := s.complianceRepo.FindExemptionByID(ctx, entry.ID)
	if err != nil {
		return entry, nil
	}
	return updated, nil
}
