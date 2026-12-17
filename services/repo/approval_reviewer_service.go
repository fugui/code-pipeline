package repo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
)

// ApprovalReviewerInput 定义审核人员配置新增/编辑入参
type ApprovalReviewerInput struct {
	UserID       uint    `json:"user_id"`
	ApprovalType string  `json:"approval_type"` // "all" | "repo_create" | "protected_branch" | "arch_bind" | "archive"
	ScopeType    string  `json:"scope_type"`    // "global" | "product" | "subsystem" | "managed_group"
	ScopeID      uint    `json:"scope_id"`
	IsActive     *bool   `json:"is_active"`
	Remark       *string `json:"remark"`
}

// ApprovalCapabilitiesResult 描述当前用户的审批与审核配置能力
type ApprovalCapabilitiesResult struct {
	IsReviewer         bool                      `json:"is_reviewer"`
	IsSuperAdmin       bool                      `json:"is_super_admin"`
	CanManageReviewers bool                      `json:"can_manage_reviewers"`
	PendingReviewCount int64                     `json:"pending_review_count"`
	ReviewRules        []models.ApprovalReviewer `json:"review_rules"`
}

// ApprovalReviewerService 封装独立审核人员配置与作用域鉴权判定服务
type ApprovalReviewerService struct {
	reviewerRepo repositories.ApprovalReviewerRepository
	approvalRepo repositories.ApprovalRepository
	userRepo     repositories.UserDeptRepository
	groupRepo    repositories.ManagedGroupRepository
}

// NewApprovalReviewerService 构造审核人员领域服务
func NewApprovalReviewerService(
	reviewerRepo repositories.ApprovalReviewerRepository,
	approvalRepo repositories.ApprovalRepository,
	userRepo repositories.UserDeptRepository,
	groupRepo repositories.ManagedGroupRepository,
) *ApprovalReviewerService {
	return &ApprovalReviewerService{
		reviewerRepo: reviewerRepo,
		approvalRepo: approvalRepo,
		userRepo:     userRepo,
		groupRepo:    groupRepo,
	}
}

func normalizeApprovalType(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "all", nil
	}
	switch v {
	case "all", "repo_create", "protected_branch", "arch_bind", "archive":
		return v, nil
	default:
		return "", svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("不支持的审批类型: %s", raw))
	}
}

func normalizeReviewerScopeType(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "global", nil
	}
	switch v {
	case "global", "product", "subsystem", "managed_group":
		return v, nil
	default:
		return "", svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("不支持的审核作用域类型: %s", raw))
	}
}

func (s *ApprovalReviewerService) validateScopeTarget(ctx context.Context, scopeType string, scopeID uint) (uint, error) {
	if scopeType == "global" {
		return 0, nil
	}
	if scopeID == 0 {
		return 0, svcerr.NewServiceError(http.StatusBadRequest, "非全局作用域必须指定关联范围 ID")
	}
	switch scopeType {
	case "product":
		if _, err := s.userRepo.FindSubsystemByIDAndType(ctx, scopeID, "product"); err != nil {
			return 0, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("产品 ID %d 不存在", scopeID))
		}
	case "subsystem":
		if _, err := s.userRepo.FindSubsystemByIDAndType(ctx, scopeID, "subsystem"); err != nil {
			return 0, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("子系统 ID %d 不存在", scopeID))
		}
	case "managed_group":
		if _, err := s.groupRepo.FindByID(ctx, scopeID); err != nil {
			return 0, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("被管代码组 ID %d 不存在", scopeID))
		}
	}
	return scopeID, nil
}

func (s *ApprovalReviewerService) loadScopeDictionaries(ctx context.Context) (map[uint]models.Subsystem, map[uint]models.ManagedGroup) {
	nodeMap := make(map[uint]models.Subsystem)
	if s.userRepo != nil && s.userRepo.HasSubsystemTable(ctx) {
		if nodes, err := s.userRepo.ListAllArchNodes(ctx); err == nil {
			for _, n := range nodes {
				nodeMap[n.ID] = n
			}
		}
	}
	groupMap := make(map[uint]models.ManagedGroup)
	if s.groupRepo != nil {
		if groups, err := s.groupRepo.ListAllOrdered(ctx); err == nil {
			for _, g := range groups {
				groupMap[g.ID] = g
			}
		}
	}
	return nodeMap, groupMap
}

func archNodeLabel(n models.Subsystem) string {
	if n.NameCn != "" {
		return n.NameCn
	}
	if n.NameEn != "" {
		return n.NameEn
	}
	return n.Identifier
}

func populateReviewerScopeNames(items []models.ApprovalReviewer, nodeMap map[uint]models.Subsystem, groupMap map[uint]models.ManagedGroup) {
	for i := range items {
		switch items[i].ScopeType {
		case "global":
			items[i].ScopeName = "全局（全部产品与代码组）"
		case "product":
			if n, ok := nodeMap[items[i].ScopeID]; ok {
				items[i].ScopeName = archNodeLabel(n)
			} else {
				items[i].ScopeName = fmt.Sprintf("产品 #%d", items[i].ScopeID)
			}
		case "subsystem":
			if n, ok := nodeMap[items[i].ScopeID]; ok {
				label := archNodeLabel(n)
				if n.ParentID != nil {
					if p, okP := nodeMap[*n.ParentID]; okP {
						label = archNodeLabel(p) + " / " + label
					}
				}
				items[i].ScopeName = label
			} else {
				items[i].ScopeName = fmt.Sprintf("子系统 #%d", items[i].ScopeID)
			}
		case "managed_group":
			if g, ok := groupMap[items[i].ScopeID]; ok {
				if g.FullPath != "" {
					items[i].ScopeName = g.FullPath
				} else {
					items[i].ScopeName = g.Name
				}
			} else {
				items[i].ScopeName = fmt.Sprintf("代码组 #%d", items[i].ScopeID)
			}
		}
	}
}

// ListReviewers 查询审核人员配置列表并回填作用域名称
func (s *ApprovalReviewerService) ListReviewers(ctx context.Context, filter repositories.ApprovalReviewerFilter) ([]models.ApprovalReviewer, error) {
	items, err := s.reviewerRepo.List(ctx, filter)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询审核人员列表失败", err)
	}
	nodeMap, groupMap := s.loadScopeDictionaries(ctx)
	populateReviewerScopeNames(items, nodeMap, groupMap)
	return items, nil
}

// CreateReviewer 新增审核人员配置
func (s *ApprovalReviewerService) CreateReviewer(ctx context.Context, req ApprovalReviewerInput, operatorID uint) (*models.ApprovalReviewer, error) {
	if req.UserID == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "必须选择审核人员")
	}
	user, err := s.userRepo.FindUserByID(ctx, req.UserID)
	if err != nil {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "所选用户不存在")
	}
	if !user.IsActive {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "不能将已停用账号配置为审核人员")
	}

	appType, err := normalizeApprovalType(req.ApprovalType)
	if err != nil {
		return nil, err
	}
	scopeType, err := normalizeReviewerScopeType(req.ScopeType)
	if err != nil {
		return nil, err
	}
	scopeID, err := s.validateScopeTarget(ctx, scopeType, req.ScopeID)
	if err != nil {
		return nil, err
	}

	dup, err := s.reviewerRepo.ExistsDuplicate(ctx, 0, req.UserID, appType, scopeType, scopeID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "校验审核人员唯一性失败", err)
	}
	if dup {
		return nil, svcerr.NewServiceError(http.StatusConflict, "该用户已配置过相同审批类型与作用域的审核权限")
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	remark := ""
	if req.Remark != nil {
		remark = strings.TrimSpace(*req.Remark)
	}

	item := &models.ApprovalReviewer{
		UserID:       req.UserID,
		ApprovalType: appType,
		ScopeType:    scopeType,
		ScopeID:      scopeID,
		IsActive:     isActive,
		Remark:       remark,
		CreatedBy:    operatorID,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}
	if err := s.reviewerRepo.Create(ctx, item); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "保存审核人员配置失败", err)
	}

	reloaded, err := s.reviewerRepo.FindByID(ctx, item.ID)
	if err != nil {
		return item, nil
	}
	nodeMap, groupMap := s.loadScopeDictionaries(ctx)
	single := []models.ApprovalReviewer{*reloaded}
	populateReviewerScopeNames(single, nodeMap, groupMap)
	return &single[0], nil
}

// UpdateReviewer 更新审核人员配置（返回变更前后快照供审计使用）
func (s *ApprovalReviewerService) UpdateReviewer(ctx context.Context, id uint, req ApprovalReviewerInput) (*models.ApprovalReviewer, *models.ApprovalReviewer, error) {
	existing, err := s.reviewerRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "审核人员配置不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询审核人员配置失败", err)
	}
	before := *existing

	targetAppType := existing.ApprovalType
	if strings.TrimSpace(req.ApprovalType) != "" {
		var normErr error
		targetAppType, normErr = normalizeApprovalType(req.ApprovalType)
		if normErr != nil {
			return nil, nil, normErr
		}
	}

	targetScopeType := existing.ScopeType
	targetScopeID := existing.ScopeID
	if strings.TrimSpace(req.ScopeType) != "" {
		var normErr error
		targetScopeType, normErr = normalizeReviewerScopeType(req.ScopeType)
		if normErr != nil {
			return nil, nil, normErr
		}
		targetScopeID = req.ScopeID
	} else if req.ScopeID > 0 {
		targetScopeID = req.ScopeID
	}

	var validErr error
	targetScopeID, validErr = s.validateScopeTarget(ctx, targetScopeType, targetScopeID)
	if validErr != nil {
		return nil, nil, validErr
	}

	dup, err := s.reviewerRepo.ExistsDuplicate(ctx, existing.ID, existing.UserID, targetAppType, targetScopeType, targetScopeID)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "校验审核人员唯一性失败", err)
	}
	if dup {
		return nil, nil, svcerr.NewServiceError(http.StatusConflict, "已存在相同审批类型与作用域的审核人员配置")
	}

	existing.ApprovalType = targetAppType
	existing.ScopeType = targetScopeType
	existing.ScopeID = targetScopeID
	if req.IsActive != nil {
		existing.IsActive = *req.IsActive
	}
	if req.Remark != nil {
		existing.Remark = strings.TrimSpace(*req.Remark)
	}
	existing.UpdatedAt = time.Now()

	if err := s.reviewerRepo.Save(ctx, existing); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "更新审核人员配置失败", err)
	}

	reloaded, err := s.reviewerRepo.FindByID(ctx, existing.ID)
	if err != nil {
		return &before, existing, nil
	}
	nodeMap, groupMap := s.loadScopeDictionaries(ctx)
	single := []models.ApprovalReviewer{*reloaded}
	populateReviewerScopeNames(single, nodeMap, groupMap)
	return &before, &single[0], nil
}

// DeleteReviewer 删除审核人员配置
func (s *ApprovalReviewerService) DeleteReviewer(ctx context.Context, id uint) (*models.ApprovalReviewer, error) {
	existing, err := s.reviewerRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "审核人员配置不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询审核人员配置失败", err)
	}
	nodeMap, groupMap := s.loadScopeDictionaries(ctx)
	single := []models.ApprovalReviewer{*existing}
	populateReviewerScopeNames(single, nodeMap, groupMap)

	if err := s.reviewerRepo.Delete(ctx, id); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "删除审核人员配置失败", err)
	}
	return &single[0], nil
}

// resolveProductIDFromSubsystem 沿架构树向上解析所属产品 ID
func resolveProductIDFromSubsystem(subsystemID *uint, nodeMap map[uint]models.Subsystem) uint {
	if subsystemID == nil || *subsystemID == 0 {
		return 0
	}
	curr := *subsystemID
	visited := make(map[uint]bool, 8)
	for curr > 0 && !visited[curr] {
		visited[curr] = true
		n, ok := nodeMap[curr]
		if !ok {
			return 0
		}
		if n.Type == "product" {
			return n.ID
		}
		if n.ParentID == nil {
			return 0
		}
		curr = *n.ParentID
	}
	return 0
}

// CanUserReviewApproval 判断用户是否具备指定审批单的审核权限（严格禁止自审，pipeline_admin 需在名单内，super_admin 可兜底）
func CanUserReviewApproval(user *models.User, activeRules []models.ApprovalReviewer, app *models.ManagedRepoApproval, nodeMap map[uint]models.Subsystem) (bool, string) {
	if user == nil || !user.IsActive {
		return false, "当前账号无效或已被停用"
	}
	if app == nil {
		return false, "审批单不存在"
	}
	if app.Status != "pending" {
		return false, fmt.Sprintf("审批单当前状态 (%s) 不可审核", app.Status)
	}
	if app.ApplicantID == user.ID {
		return false, "不允许审核本人提交的申请单"
	}
	if user.IsSuperAdmin() {
		return true, ""
	}

	productID := resolveProductIDFromSubsystem(app.SubsystemID, nodeMap)
	for _, rule := range activeRules {
		if !rule.IsActive || rule.UserID != user.ID {
			continue
		}
		if rule.ApprovalType != "all" && rule.ApprovalType != app.Type {
			continue
		}
		switch rule.ScopeType {
		case "global":
			return true, ""
		case "managed_group":
			if app.ManagedGroupID > 0 && rule.ScopeID == app.ManagedGroupID {
				return true, ""
			}
		case "subsystem":
			if app.SubsystemID != nil && *app.SubsystemID > 0 && rule.ScopeID == *app.SubsystemID {
				return true, ""
			}
		case "product":
			if productID > 0 && rule.ScopeID == productID {
				return true, ""
			}
		}
	}

	return false, "当前账号不在该审批单的审核人员名单或审核范围内"
}

// CanUserReview 返回当前用户是否具备审批该单据的权限（布尔简写）
func CanUserReview(user *models.User, activeRules []models.ApprovalReviewer, app *models.ManagedRepoApproval, nodeMap map[uint]models.Subsystem) bool {
	ok, _ := CanUserReviewApproval(user, activeRules, app, nodeMap)
	return ok
}

// GetCapabilities 返回当前用户的审批能力、待办数量及个人审核规则
func (s *ApprovalReviewerService) GetCapabilities(ctx context.Context, currentUserID uint) (*ApprovalCapabilitiesResult, error) {
	if currentUserID == 0 {
		return nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	user, err := s.userRepo.FindUserByID(ctx, currentUserID)
	if err != nil {
		return nil, svcerr.NewServiceError(http.StatusUnauthorized, "User not found")
	}

	rules, err := s.reviewerRepo.ListActiveByUserID(ctx, currentUserID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询个人审核权限失败", err)
	}
	nodeMap, groupMap := s.loadScopeDictionaries(ctx)
	populateReviewerScopeNames(rules, nodeMap, groupMap)

	isSuperAdmin := user.IsSuperAdmin()
	canManage := isSuperAdmin || user.HasRole("pipeline_admin")
	isReviewer := isSuperAdmin || len(rules) > 0

	var pendingCount int64
	if isReviewer {
		pendingList, listErr := s.approvalRepo.List(ctx, repositories.ApprovalListFilter{Status: "pending"})
		if listErr != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "统计待我审批数量失败", listErr)
		}
		for i := range pendingList {
			if CanUserReview(user, rules, &pendingList[i], nodeMap) {
				pendingCount++
			}
		}
	}

	return &ApprovalCapabilitiesResult{
		IsReviewer:         isReviewer,
		IsSuperAdmin:       isSuperAdmin,
		CanManageReviewers: canManage,
		PendingReviewCount: pendingCount,
		ReviewRules:        rules,
	}, nil
}
