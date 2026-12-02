package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/clients/pipeline"

	"gorm.io/datatypes"
)

var (
	managedRepoNameRegex    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	archElemIdentifierRegex = regexp.MustCompile(`^[A-Z0-9_-]+$`)
	archElemFDCodeRegex     = regexp.MustCompile(`^FD\d{4}$`)
	archElemArtifactSegRe   = regexp.MustCompile(`^[A-Za-z0-9_.\-]+:(SCH|LCH|MCH|DHH)(,(SCH|LCH|MCH|DHH))*$`)
)

// ArchTreeNodeVO 表示供代码仓申请与审批展示的四级架构树节点视图
type ArchTreeNodeVO struct {
	ID                uint   `json:"id"`
	Identifier        string `json:"identifier"`
	NameCn            string `json:"name_cn"`
	NameEn            string `json:"name_en"`
	Type              string `json:"type"`
	ParentID          *uint  `json:"parent_id"`
	RepoID            *uint  `json:"repo_id"`
	FDCode            string `json:"fd_code,omitempty"`
	Subdirectory      string `json:"subdirectory,omitempty"`
	BuildDir          string `json:"build_dir,omitempty"`
	FullPath          string `json:"full_path"`
	ProductID         *uint  `json:"product_id,omitempty"`
	SubsystemID       *uint  `json:"subsystem_id,omitempty"`
	PendingApprovalID *uint  `json:"pending_approval_id,omitempty"`
}

// CreateApprovalInput 提交代码仓或保护分支创建申请入参
type CreateApprovalInput struct {
	Type           string                           `json:"type" binding:"required"`
	ManagedGroupID uint                             `json:"managed_group_id"`
	RepoName       string                           `json:"repo_name"`
	RepoID         *uint                            `json:"repo_id"`
	TargetBranch   string                           `json:"target_branch"`
	BaseBranch     string                           `json:"base_branch"`
	MultiRepoIDs   []uint                           `json:"multi_repo_ids"`
	Reason         string                           `json:"reason"`
	OwnerID        *uint                            `json:"owner_id"`
	SubsystemID    *uint                            `json:"subsystem_id"`
	DepartmentID   *uint                            `json:"department_id"`
	Language       string                           `json:"language"`
	MachineType    string                           `json:"machine_type"`
	Tags           string                           `json:"tags"`
	Description    string                           `json:"description"`
	DefaultBranch  string                           `json:"default_branch"`
	SyncToBench    *bool                            `json:"sync_to_bench"`
	ArchBindMode   string                           `json:"arch_bind_mode"`
	ArchBindings   []models.ApprovalArchBindingItem `json:"arch_bindings"`
	ArchCreateSpec *models.ApprovalArchCreateSpec   `json:"arch_create_spec"`
}

// ManagedApprovalService 封装代码仓/保护分支审批单流转服务
type ManagedApprovalService struct {
	approvalRepo   repositories.ApprovalRepository
	reviewerRepo   repositories.ApprovalReviewerRepository
	userRepo       repositories.UserDeptRepository
	groupRepo      repositories.ManagedGroupRepository
	managedRepo    repositories.ManagedRepoRepository
	codehubClient  codehub.Client
	pipelineClient pipeline.Client
	benchClient    BenchSyncClient
}

// NewManagedApprovalService 构造审批领域服务
func NewManagedApprovalService(
	approvalRepo repositories.ApprovalRepository,
	reviewerRepo repositories.ApprovalReviewerRepository,
	userRepo repositories.UserDeptRepository,
	groupRepo repositories.ManagedGroupRepository,
	managedRepo repositories.ManagedRepoRepository,
	codehubClient codehub.Client,
	pipelineClient pipeline.Client,
	benchClient BenchSyncClient,
) *ManagedApprovalService {
	return &ManagedApprovalService{
		approvalRepo:   approvalRepo,
		reviewerRepo:   reviewerRepo,
		userRepo:       userRepo,
		groupRepo:      groupRepo,
		managedRepo:    managedRepo,
		codehubClient:  codehubClient,
		pipelineClient: pipelineClient,
		benchClient:    benchClient,
	}
}

func cleanApprovalRelPath(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	for strings.HasPrefix(s, "./") || strings.HasPrefix(s, "/") {
		s = strings.TrimPrefix(s, "./")
		s = strings.TrimPrefix(s, "/")
		s = strings.TrimSpace(s)
	}
	if s == "." || s == "" {
		return "", nil
	}
	for _, part := range strings.Split(s, "/") {
		if part == ".." {
			return "", fmt.Errorf("路径不允许包含 '..' 上级跳转")
		}
	}
	return strings.TrimSuffix(s, "/"), nil
}

func cleanApprovalBuildDir(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	parts := strings.Split(raw, ";")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		seg, err := cleanApprovalRelPath(p)
		if err != nil {
			return "", fmt.Errorf("构建目录不允许包含 '..' 上级跳转")
		}
		if seg != "" {
			cleaned = append(cleaned, seg)
		}
	}
	out := strings.Join(cleaned, ";")
	if len(out) > 255 {
		return "", fmt.Errorf("构建目录总长度不能超过 255 个字符")
	}
	return out, nil
}

func cleanApprovalArtifacts(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	parts := strings.Split(raw, ";")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		seg := strings.TrimSpace(p)
		if seg == "" {
			continue
		}
		if !archElemArtifactSegRe.MatchString(seg) {
			return "", fmt.Errorf("构建产物格式非法，应为 名称:SCH/LCH/MCH/DHH（多项以分号分隔）")
		}
		cleaned = append(cleaned, seg)
	}
	return strings.Join(cleaned, ";"), nil
}

func (s *ManagedApprovalService) loadArchNodeMap(ctx context.Context) (map[uint]models.Subsystem, []models.Subsystem, error) {
	if s.userRepo == nil || !s.userRepo.HasSubsystemTable(ctx) {
		return map[uint]models.Subsystem{}, nil, nil
	}
	nodes, err := s.userRepo.ListAllArchNodes(ctx)
	if err != nil {
		return nil, nil, err
	}
	nodeMap := make(map[uint]models.Subsystem, len(nodes))
	for _, n := range nodes {
		nodeMap[n.ID] = n
	}
	return nodeMap, nodes, nil
}

func buildArchNodeFullPath(startID uint, nodeMap map[uint]models.Subsystem) string {
	parts := make([]string, 0, 4)
	visited := make(map[uint]bool, 8)
	curr := startID
	for curr > 0 && !visited[curr] {
		visited[curr] = true
		n, ok := nodeMap[curr]
		if !ok {
			break
		}
		parts = append(parts, archNodeLabel(n))
		if n.ParentID == nil {
			break
		}
		curr = *n.ParentID
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, " / ")
}

func resolveArchAncestors(startID uint, nodeMap map[uint]models.Subsystem) (productID uint, subsystemID uint) {
	curr := startID
	visited := make(map[uint]bool, 8)
	for curr > 0 && !visited[curr] {
		visited[curr] = true
		n, ok := nodeMap[curr]
		if !ok {
			break
		}
		if n.Type == "subsystem" && subsystemID == 0 {
			subsystemID = n.ID
		}
		if n.Type == "product" && productID == 0 {
			productID = n.ID
		}
		if n.ParentID == nil {
			break
		}
		curr = *n.ParentID
	}
	return productID, subsystemID
}

func resolveRootProductID(startID uint, nodeMap map[uint]models.Subsystem) uint {
	prodID, _ := resolveArchAncestors(startID, nodeMap)
	return prodID
}

// ListArchTreeForApproval 查询四级架构元素树及在途审批占用状态（兼容独立与嵌入模式）
func (s *ManagedApprovalService) ListArchTreeForApproval(ctx context.Context) ([]ArchTreeNodeVO, error) {
	nodeMap, nodes, err := s.loadArchNodeMap(ctx)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "查询架构元素树失败", err)
	}

	pendingOccupied := make(map[uint]uint)
	activeApps, appErr := s.approvalRepo.ListActiveByType(ctx, "repo_create")
	if appErr == nil {
		for _, app := range activeApps {
			if app.ArchBindMode == "existing" && len(app.ArchBindings) > 0 {
				var bindings []models.ApprovalArchBindingItem
				if uErr := json.Unmarshal(app.ArchBindings, &bindings); uErr == nil {
					for _, b := range bindings {
						if b.ElementID > 0 {
							pendingOccupied[b.ElementID] = app.ID
						}
					}
				}
			}
		}
	}

	out := make([]ArchTreeNodeVO, 0, len(nodes))
	for _, n := range nodes {
		prodID, subID := resolveArchAncestors(n.ID, nodeMap)
		var prodPtr, subPtr, pendPtr *uint
		if prodID > 0 {
			p := prodID
			prodPtr = &p
		}
		if subID > 0 {
			sb := subID
			subPtr = &sb
		}
		if aid, ok := pendingOccupied[n.ID]; ok && aid > 0 {
			a := aid
			pendPtr = &a
		}
		out = append(out, ArchTreeNodeVO{
			ID:                n.ID,
			Identifier:        n.Identifier,
			NameCn:            n.NameCn,
			NameEn:            n.NameEn,
			Type:              n.Type,
			ParentID:          n.ParentID,
			RepoID:            n.RepoID,
			FDCode:            n.FDCode,
			Subdirectory:      n.Subdirectory,
			BuildDir:          n.BuildDir,
			FullPath:          buildArchNodeFullPath(n.ID, nodeMap),
			ProductID:         prodPtr,
			SubsystemID:       subPtr,
			PendingApprovalID: pendPtr,
		})
	}
	return out, nil
}

// ListApprovals 查询审批单列表（支持 mine / pending_my_review / all 视图及按单操作权标记）
func (s *ManagedApprovalService) ListApprovals(ctx context.Context, currentUserID uint, status, appType, view string) ([]models.ManagedRepoApproval, error) {
	if currentUserID == 0 {
		return nil, NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}

	user, err := s.userRepo.FindUserByID(ctx, currentUserID)
	if err != nil {
		return nil, NewServiceError(http.StatusUnauthorized, "User not found")
	}
	activeRules, err := s.reviewerRepo.ListActiveByUserID(ctx, currentUserID)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "查询用户审核权限失败", err)
	}
	nodeMap, _, err := s.loadArchNodeMap(ctx)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "加载架构树字典失败", err)
	}

	isSuperAdmin := user.IsSuperAdmin()
	isPipelineAdmin := user.HasRole("pipeline_admin")
	hasGlobalReviewer := false
	for _, r := range activeRules {
		if r.ScopeType == "global" {
			hasGlobalReviewer = true
			break
		}
	}

	filter := repositories.ApprovalListFilter{
		Status: status,
		Type:   appType,
	}
	if view == "mine" || (!isSuperAdmin && !isPipelineAdmin && len(activeRules) == 0) {
		uid := currentUserID
		filter.ApplicantID = &uid
	}

	approvals, err := s.approvalRepo.List(ctx, filter)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to fetch approval requests", err)
	}

	out := make([]models.ManagedRepoApproval, 0, len(approvals))
	for i := range approvals {
		app := approvals[i]
		canReview := CanUserReview(user, activeRules, &app, nodeMap)
		app.CanReview = canReview
		app.CanWithdraw = app.Status == "pending" && app.ApplicantID == currentUserID
		app.CanRetryProvision = app.Type == "repo_create" &&
			app.Status == "approved" &&
			app.ProvisionStatus == "partial_failed" &&
			app.RepoID != nil &&
			*app.RepoID > 0 &&
			(isSuperAdmin || isPipelineAdmin || len(activeRules) > 0)

		switch view {
		case "pending_my_review":
			if !app.CanReview {
				continue
			}
		case "mine":
			if app.ApplicantID != currentUserID {
				continue
			}
		default:
			if !isSuperAdmin && !isPipelineAdmin && !hasGlobalReviewer && len(activeRules) > 0 {
				isOwn := app.ApplicantID == currentUserID
				isReviewedByMe := app.ApproverID != nil && *app.ApproverID == currentUserID
				if !isOwn && !isReviewedByMe && !app.CanReview {
					continue
				}
			}
		}

		out = append(out, app)
	}

	return out, nil
}

// CreateApproval 提交审批单（强制 sync_to_bench=true 且强制绑定架构元素）
func (s *ManagedApprovalService) CreateApproval(ctx context.Context, applicantID uint, req CreateApprovalInput) (*models.ManagedRepoApproval, error) {
	if applicantID == 0 {
		return nil, NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}

	appType := strings.TrimSpace(req.Type)
	if appType != "repo_create" && appType != "protected_branch" {
		return nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("不支持的审批单类型: %s", req.Type))
	}

	var multiRepoJSON datatypes.JSON
	if len(req.MultiRepoIDs) > 0 {
		if raw, err := json.Marshal(req.MultiRepoIDs); err == nil {
			multiRepoJSON = raw
		}
	}

	if appType == "protected_branch" {
		if req.RepoID == nil || *req.RepoID == 0 {
			return nil, NewServiceError(http.StatusBadRequest, "保护分支申请必须指定目标代码仓")
		}
		repo, err := s.managedRepo.FindByID(ctx, *req.RepoID)
		if err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				return nil, NewServiceError(http.StatusNotFound, "目标代码仓不存在")
			}
			return nil, WrapServiceError(http.StatusInternalServerError, "查询目标代码仓失败", err)
		}
		targetBranch := strings.TrimSpace(req.TargetBranch)
		if !IsValidManagedBranchName(targetBranch) {
			return nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("目标分支名称 '%s' 不合法", req.TargetBranch))
		}
		baseBranch := strings.TrimSpace(req.BaseBranch)
		if baseBranch == "" {
			baseBranch = repo.DefaultBranch
		}
		if baseBranch == "" {
			baseBranch = "master"
		}
		managedGroupID := req.ManagedGroupID
		if managedGroupID == 0 {
			managedGroupID = repo.ManagedGroupID
		}
		subsystemID := req.SubsystemID
		if subsystemID == nil {
			subsystemID = repo.SubsystemID
		}

		approval := &models.ManagedRepoApproval{
			Type:           "protected_branch",
			ApplicantID:    applicantID,
			ManagedGroupID: managedGroupID,
			RepoName:       repo.Name,
			RepoID:         req.RepoID,
			TargetBranch:   targetBranch,
			BaseBranch:     baseBranch,
			MultiRepoIDs:   multiRepoJSON,
			SubsystemID:    subsystemID,
			Reason:         strings.TrimSpace(req.Reason),
			Status:         "pending",
			CreatedAt:      time.Now(),
			UpdatedAt:      time.Now(),
		}
		if err := s.approvalRepo.Create(ctx, approval); err != nil {
			return nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to create approval request: %v", err), err)
		}
		if reloaded, err := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); err == nil && reloaded != nil {
			reloaded.CanWithdraw = true
			return reloaded, nil
		}
		approval.CanWithdraw = true
		return approval, nil
	}

	// repo_create 强制校验
	if req.ManagedGroupID == 0 {
		return nil, NewServiceError(http.StatusBadRequest, "必须选择归属代码组")
	}
	group, err := s.groupRepo.FindByID(ctx, req.ManagedGroupID)
	if err != nil {
		return nil, NewServiceError(http.StatusBadRequest, "所选归属代码组不存在")
	}
	if group.IsHidden {
		return nil, NewServiceError(http.StatusBadRequest, "所选归属代码组已被隐藏，禁止在其下新建代码仓")
	}

	repoName := strings.TrimSpace(req.RepoName)
	if !managedRepoNameRegex.MatchString(repoName) || strings.Contains(repoName, "..") {
		return nil, NewServiceError(http.StatusBadRequest, "仓库名称格式非法（仅允许字母、数字、点、下划线和连字符，且不能包含 '..'）")
	}

	if req.SyncToBench != nil && !*req.SyncToBench {
		return nil, NewServiceError(http.StatusBadRequest, "新建代码仓必须强制纳管至 CodeBench 并绑定架构元素")
	}

	if req.DepartmentID == nil || *req.DepartmentID == 0 {
		return nil, NewServiceError(http.StatusBadRequest, "必须选择所属部门")
	}
	if _, err := s.userRepo.FindDepartmentByID(ctx, *req.DepartmentID); err != nil {
		return nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("部门 ID %d 不存在", *req.DepartmentID))
	}

	ownerID := applicantID
	if req.OwnerID != nil && *req.OwnerID > 0 {
		ownerID = *req.OwnerID
	}
	if _, err := s.userRepo.FindUserByID(ctx, ownerID); err != nil {
		return nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("责任人用户 ID %d 不存在", ownerID))
	}

	defaultBranch := strings.TrimSpace(req.DefaultBranch)
	if defaultBranch == "" {
		defaultBranch = strings.TrimSpace(req.TargetBranch)
	}
	if defaultBranch == "" {
		defaultBranch = "master"
	}
	if !IsValidManagedBranchName(defaultBranch) {
		return nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("默认主分支名称 '%s' 不合法", defaultBranch))
	}

	existsRepo, err := s.managedRepo.ExistsByGroupAndName(ctx, req.ManagedGroupID, repoName)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "校验仓库重名失败", err)
	}
	if existsRepo {
		return nil, NewServiceError(http.StatusConflict, fmt.Sprintf("代码组 %s 下已存在同名代码仓 %q", group.FullPath, repoName))
	}

	activeApps, err := s.approvalRepo.ListActiveByType(ctx, "repo_create")
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "校验在途审批单失败", err)
	}
	for _, act := range activeApps {
		if act.ManagedGroupID == req.ManagedGroupID && strings.EqualFold(strings.TrimSpace(act.RepoName), repoName) {
			return nil, NewServiceError(http.StatusConflict, fmt.Sprintf("代码组 %s 下已存在同名在途建仓申请单 (#%d)", group.FullPath, act.ID))
		}
	}

	nodeMap, allNodes, err := s.loadArchNodeMap(ctx)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "加载架构元素字典失败", err)
	}
	if len(nodeMap) == 0 {
		return nil, NewServiceError(http.StatusBadRequest, "系统尚未初始化架构元素树，无法提交建仓申请")
	}

	archBindMode, archBindingsJSON, archCreateSpecJSON, resolvedSubsystemID, err := validateAndBuildRepoArchBinding(
		req.ArchBindMode,
		req.ArchBindings,
		req.ArchCreateSpec,
		nodeMap,
		allNodes,
		activeApps,
		0,
	)
	if err != nil {
		return nil, err
	}

	approval := &models.ManagedRepoApproval{
		Type:           "repo_create",
		ApplicantID:    applicantID,
		ManagedGroupID: req.ManagedGroupID,
		RepoName:       repoName,
		TargetBranch:   defaultBranch,
		BaseBranch:     req.BaseBranch,
		MultiRepoIDs:   multiRepoJSON,
		Reason:         strings.TrimSpace(req.Reason),
		OwnerID:        &ownerID,
		DepartmentID:   req.DepartmentID,
		SubsystemID:    &resolvedSubsystemID,
		Language:       strings.TrimSpace(req.Language),
		MachineType:    strings.TrimSpace(req.MachineType),
		Tags:           strings.TrimSpace(req.Tags),
		Description:    strings.TrimSpace(req.Description),
		DefaultBranch:  defaultBranch,
		SyncToBench:    true,
		ArchBindMode:   archBindMode,
		ArchBindings:   archBindingsJSON,
		ArchCreateSpec: archCreateSpecJSON,
		Status:         "pending",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}

	if err := s.approvalRepo.Create(ctx, approval); err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to create approval request: %v", err), err)
	}

	if reloaded, err := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); err == nil && reloaded != nil {
		reloaded.CanWithdraw = true
		return reloaded, nil
	}
	approval.CanWithdraw = true
	return approval, nil
}

func validateAndBuildRepoArchBinding(
	rawMode string,
	rawBindings []models.ApprovalArchBindingItem,
	rawSpec *models.ApprovalArchCreateSpec,
	nodeMap map[uint]models.Subsystem,
	allNodes []models.Subsystem,
	activeApps []models.ManagedRepoApproval,
	excludeApprovalID uint,
) (string, datatypes.JSON, datatypes.JSON, uint, error) {
	mode := strings.TrimSpace(rawMode)
	if mode != "existing" && mode != "create" {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "必须选择架构元素绑定模式（existing 或 create）")
	}

	occupiedByPending := make(map[uint]uint)
	for _, act := range activeApps {
		if act.ID == excludeApprovalID || act.ArchBindMode != "existing" || len(act.ArchBindings) == 0 {
			continue
		}
		var list []models.ApprovalArchBindingItem
		if uErr := json.Unmarshal(act.ArchBindings, &list); uErr == nil {
			for _, item := range list {
				if item.ElementID > 0 {
					occupiedByPending[item.ElementID] = act.ID
				}
			}
		}
	}

	if mode == "existing" {
		if len(rawBindings) == 0 {
			return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "请至少选择一个未绑定的架构功能组或功能模块")
		}
		if len(rawBindings) > 20 {
			return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "单次建仓最多绑定 20 个架构元素")
		}

		seen := make(map[uint]bool, len(rawBindings))
		normalized := make([]models.ApprovalArchBindingItem, 0, len(rawBindings))
		var commonSubsystemID uint

		for _, item := range rawBindings {
			if item.ElementID == 0 {
				return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "架构元素 ID 不能为空")
			}
			if seen[item.ElementID] {
				continue
			}
			seen[item.ElementID] = true

			node, ok := nodeMap[item.ElementID]
			if !ok {
				return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, fmt.Sprintf("架构元素 ID %d 不存在", item.ElementID))
			}
			if node.Type != "group" && node.Type != "module" {
				return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, fmt.Sprintf("架构元素 %s [%s] 类型为 %s，仅允许绑定功能组或功能模块", archNodeLabel(node), node.Identifier, node.Type))
			}
			if node.RepoID != nil && *node.RepoID != 0 {
				return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, fmt.Sprintf("架构元素 %s [%s] 已绑定其他代码仓", archNodeLabel(node), node.Identifier))
			}
			if occAppID, occ := occupiedByPending[item.ElementID]; occ {
				return "", nil, nil, 0, NewServiceError(http.StatusConflict, fmt.Sprintf("架构元素 %s [%s] 已被在途审批单 #%d 占用", archNodeLabel(node), node.Identifier, occAppID))
			}

			_, subID := resolveArchAncestors(node.ID, nodeMap)
			if subID == 0 {
				return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, fmt.Sprintf("架构元素 %s [%s] 无法解析所属子系统", archNodeLabel(node), node.Identifier))
			}
			if commonSubsystemID == 0 {
				commonSubsystemID = subID
			} else if commonSubsystemID != subID {
				return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "单仓绑定的多个架构元素必须归属同一个子系统")
			}

			subdir, err := cleanApprovalRelPath(item.Subdirectory)
			if err != nil {
				return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, err.Error())
			}
			buildDir, err := cleanApprovalBuildDir(item.BuildDir)
			if err != nil {
				return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, err.Error())
			}

			normalized = append(normalized, models.ApprovalArchBindingItem{
				ElementID:    node.ID,
				Subdirectory: subdir,
				BuildDir:     buildDir,
				PathSnapshot: buildArchNodeFullPath(node.ID, nodeMap),
				Identifier:   node.Identifier,
				NameCn:       archNodeLabel(node),
				Type:         node.Type,
				FDCode:       node.FDCode,
			})
		}

		rawJSON, err := json.Marshal(normalized)
		if err != nil {
			return "", nil, nil, 0, WrapServiceError(http.StatusInternalServerError, "序列化架构绑定信息失败", err)
		}
		return mode, datatypes.JSON(rawJSON), nil, commonSubsystemID, nil
	}

	// mode == "create"
	if rawSpec == nil {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "同步新建架构元素模式必须提供节点规格")
	}
	nodeType := strings.TrimSpace(rawSpec.Type)
	if nodeType != "module" && nodeType != "group" {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "新建架构元素仅支持 module（功能模块）或 group（功能组）")
	}
	identifier := strings.ToUpper(strings.TrimSpace(rawSpec.Identifier))
	if identifier == "" || !archElemIdentifierRegex.MatchString(identifier) {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "架构元素标识必须由大写英文字母、数字、下划线或连字符组成")
	}
	nameCn := strings.TrimSpace(rawSpec.NameCn)
	nameEn := strings.TrimSpace(rawSpec.NameEn)
	if nameCn == "" || nameEn == "" {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "新建架构元素的中英文名称均不能为空")
	}
	if rawSpec.ParentID == 0 {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "必须选择新建架构元素的父级节点")
	}
	parentNode, ok := nodeMap[rawSpec.ParentID]
	if !ok {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "所选父级架构节点不存在")
	}
	if parentNode.Type != "subsystem" && parentNode.Type != "group" {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "新建功能组或模块的父级节点必须为子系统或功能组")
	}

	fdCode := strings.ToUpper(strings.TrimSpace(rawSpec.FDCode))
	if fdCode != "" && !archElemFDCodeRegex.MatchString(fdCode) {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "所属 FD 格式非法，应为 FD 加 4 位数字（如 FD0102）")
	}
	subdir, err := cleanApprovalRelPath(rawSpec.Subdirectory)
	if err != nil {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, err.Error())
	}
	buildDir, err := cleanApprovalBuildDir(rawSpec.BuildDir)
	if err != nil {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, err.Error())
	}
	artifacts, err := cleanApprovalArtifacts(rawSpec.Artifacts)
	if err != nil {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, err.Error())
	}
	if nodeType == "module" && subdir == "" && buildDir != "" && !strings.Contains(buildDir, ";") {
		subdir = buildDir
	}

	rootProductID, subID := resolveArchAncestors(parentNode.ID, nodeMap)
	if subID == 0 {
		return "", nil, nil, 0, NewServiceError(http.StatusBadRequest, "无法从所选父级节点解析所属子系统")
	}

	for _, n := range allNodes {
		if !strings.EqualFold(n.Identifier, identifier) {
			continue
		}
		if nodeType == "group" && n.Type == "group" && n.ParentID != nil && *n.ParentID == parentNode.ID {
			return "", nil, nil, 0, NewServiceError(http.StatusConflict, fmt.Sprintf("同一父节点下已存在相同标识的功能组 %q", identifier))
		}
		if nodeType == "module" && n.Type == "module" {
			nProdID := resolveRootProductID(n.ID, nodeMap)
			if nProdID == rootProductID {
				return "", nil, nil, 0, NewServiceError(http.StatusConflict, fmt.Sprintf("同一产品下已存在相同标识的功能模块 %q", identifier))
			}
		}
	}

	for _, act := range activeApps {
		if act.ID == excludeApprovalID || act.ArchBindMode != "create" || len(act.ArchCreateSpec) == 0 {
			continue
		}
		var other models.ApprovalArchCreateSpec
		if uErr := json.Unmarshal(act.ArchCreateSpec, &other); uErr != nil {
			continue
		}
		if !strings.EqualFold(other.Identifier, identifier) {
			continue
		}
		if nodeType == "group" && other.Type == "group" && other.ParentID == parentNode.ID {
			return "", nil, nil, 0, NewServiceError(http.StatusConflict, fmt.Sprintf("在途审批单 #%d 已申报同父节点下的功能组 %q", act.ID, identifier))
		}
		if nodeType == "module" && other.Type == "module" {
			otherProdID := resolveRootProductID(other.ParentID, nodeMap)
			if otherProdID == rootProductID {
				return "", nil, nil, 0, NewServiceError(http.StatusConflict, fmt.Sprintf("在途审批单 #%d 已申报同产品下的功能模块 %q", act.ID, identifier))
			}
		}
	}

	normalizedSpec := models.ApprovalArchCreateSpec{
		ParentID:           parentNode.ID,
		ParentPathSnapshot: buildArchNodeFullPath(parentNode.ID, nodeMap),
		Type:               nodeType,
		Identifier:         identifier,
		NameCn:             nameCn,
		NameEn:             nameEn,
		FDCode:             fdCode,
		Subdirectory:       subdir,
		BuildDir:           buildDir,
		Artifacts:          artifacts,
		Description:        strings.TrimSpace(rawSpec.Description),
	}
	rawJSON, err := json.Marshal(normalizedSpec)
	if err != nil {
		return "", nil, nil, 0, WrapServiceError(http.StatusInternalServerError, "序列化新建架构节点规格失败", err)
	}
	return mode, nil, datatypes.JSON(rawJSON), subID, nil
}

// Withdraw 申请人撤回待审批单据，释放架构节点与仓名占位
func (s *ManagedApprovalService) Withdraw(ctx context.Context, id uint, currentUserID uint) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
	if currentUserID == 0 {
		return nil, nil, NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	approval, err := s.approvalRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, NewServiceError(http.StatusNotFound, "Approval request not found")
		}
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "Failed to query approval request", err)
	}
	if approval.ApplicantID != currentUserID {
		return nil, nil, NewServiceError(http.StatusForbidden, "仅申请人本人可撤回该审批单")
	}
	if approval.Status != "pending" {
		return nil, nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("审批单当前状态为 %s，仅待审批单据支持撤回", approval.Status))
	}
	before := *approval

	affected, err := s.approvalRepo.TransitionStatus(ctx, id, "pending", "withdrawn", map[string]interface{}{
		"updated_at": time.Now(),
	})
	if err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "撤回审批单失败", err)
	}
	if affected == 0 {
		return nil, nil, NewServiceError(http.StatusConflict, "审批单状态已变更，请刷新后重试")
	}

	if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, id, true); reloadErr == nil && reloaded != nil {
		return &before, reloaded, nil
	}
	approval.Status = "withdrawn"
	return &before, approval, nil
}

func buildBenchArchBindingFromApproval(approval *models.ManagedRepoApproval) (*BenchArchBindingInput, error) {
	switch approval.ArchBindMode {
	case "":
		return nil, nil
	case "existing":
		var items []models.ApprovalArchBindingItem
		if err := json.Unmarshal(approval.ArchBindings, &items); err != nil || len(items) == 0 {
			return nil, fmt.Errorf("审批单缺少有效的已有架构绑定配置")
		}
		bindings := make([]BenchExistingArchBind, 0, len(items))
		for _, item := range items {
			bindings = append(bindings, BenchExistingArchBind{
				ElementID:    item.ElementID,
				Subdirectory: item.Subdirectory,
				BuildDir:     item.BuildDir,
			})
		}
		return &BenchArchBindingInput{
			Mode:     "existing",
			Bindings: bindings,
		}, nil
	case "create":
		var spec models.ApprovalArchCreateSpec
		if err := json.Unmarshal(approval.ArchCreateSpec, &spec); err != nil {
			return nil, fmt.Errorf("审批单缺少有效的新建架构节点规格")
		}
		return &BenchArchBindingInput{
			Mode: "create",
			CreateSpec: &BenchCreateArchSpec{
				ParentID:     spec.ParentID,
				Type:         spec.Type,
				Identifier:   spec.Identifier,
				NameCn:       spec.NameCn,
				NameEn:       spec.NameEn,
				FDCode:       spec.FDCode,
				Subdirectory: spec.Subdirectory,
				BuildDir:     spec.BuildDir,
				Artifacts:    spec.Artifacts,
				Description:  spec.Description,
			},
		}, nil
	default:
		return nil, fmt.Errorf("未知的架构绑定模式: %s", approval.ArchBindMode)
	}
}

// Approve 独立审核人（或 super_admin 兜底）核准审批单并原子执行远端建仓、CodeBench 同步与架构元素绑定
func (s *ManagedApprovalService) Approve(ctx context.Context, id uint, approverID uint, comment string, headers map[string]string, _ string) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
	if approverID == 0 {
		return nil, nil, NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	approver, err := s.userRepo.FindUserByID(ctx, approverID)
	if err != nil {
		return nil, nil, NewServiceError(http.StatusUnauthorized, "Approver user not found")
	}

	approval, err := s.approvalRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, NewServiceError(http.StatusNotFound, "Approval request not found")
		}
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "Failed to query approval request", err)
	}
	if approval.Status != "pending" {
		return nil, nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("Approval request is already %s", approval.Status))
	}

	activeRules, err := s.reviewerRepo.ListActiveByUserID(ctx, approverID)
	if err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "查询审核人员配置失败", err)
	}
	nodeMap, allNodes, err := s.loadArchNodeMap(ctx)
	if err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "加载架构元素字典失败", err)
	}

	if allowed, reason := CanUserReviewApproval(approver, activeRules, approval, nodeMap); !allowed {
		return nil, nil, NewServiceError(http.StatusForbidden, reason)
	}

	before := *approval

	affected, err := s.approvalRepo.TransitionStatus(ctx, id, "pending", "approving", map[string]interface{}{
		"updated_at": time.Now(),
	})
	if err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "锁定审批单状态失败", err)
	}
	if affected == 0 {
		return nil, nil, NewServiceError(http.StatusConflict, "审批单正在处理或已被其他审核人处理")
	}

	rollbackToPending := func() {
		if _, rbErr := s.approvalRepo.TransitionStatus(ctx, id, "approving", "pending", map[string]interface{}{
			"updated_at": time.Now(),
		}); rbErr != nil {
			log.Printf("[ApproveManagedApproval] Warning: rollback approval %d from approving to pending failed: %v", id, rbErr)
		}
	}

	if approval.Type == "repo_create" {
		if approval.ManagedGroupID == 0 || approval.RepoName == "" {
			rollbackToPending()
			return nil, nil, NewServiceError(http.StatusBadRequest, "Invalid repository creation details in approval")
		}
		group, groupErr := s.groupRepo.FindByID(ctx, approval.ManagedGroupID)
		if groupErr != nil || group.IsHidden {
			rollbackToPending()
			return nil, nil, NewServiceError(http.StatusBadRequest, "Target managed group not found or hidden")
		}

		existsRepo, dupErr := s.managedRepo.ExistsByGroupAndName(ctx, approval.ManagedGroupID, approval.RepoName)
		if dupErr != nil {
			rollbackToPending()
			return nil, nil, WrapServiceError(http.StatusInternalServerError, "校验仓库重名失败", dupErr)
		}
		if existsRepo {
			rollbackToPending()
			return nil, nil, NewServiceError(http.StatusConflict, fmt.Sprintf("代码组 %s 下已存在同名代码仓 %q", group.FullPath, approval.RepoName))
		}

		if approval.ArchBindMode != "" {
			var curBindings []models.ApprovalArchBindingItem
			if len(approval.ArchBindings) > 0 {
				if uErr := json.Unmarshal(approval.ArchBindings, &curBindings); uErr != nil {
					rollbackToPending()
					return nil, nil, NewServiceError(http.StatusBadRequest, "架构绑定明细数据损坏")
				}
			}
			var curSpec *models.ApprovalArchCreateSpec
			if len(approval.ArchCreateSpec) > 0 {
				var parsed models.ApprovalArchCreateSpec
				if uErr := json.Unmarshal(approval.ArchCreateSpec, &parsed); uErr != nil {
					rollbackToPending()
					return nil, nil, NewServiceError(http.StatusBadRequest, "新建架构节点规格数据损坏")
				}
				curSpec = &parsed
			}
			activeApps, actErr := s.approvalRepo.ListActiveByType(ctx, "repo_create")
			if actErr != nil {
				rollbackToPending()
				return nil, nil, WrapServiceError(http.StatusInternalServerError, "复检在途架构占位失败", actErr)
			}
			if _, _, _, _, valErr := validateAndBuildRepoArchBinding(
				approval.ArchBindMode, curBindings, curSpec, nodeMap, allNodes, activeApps, approval.ID,
			); valErr != nil {
				rollbackToPending()
				return nil, nil, valErr
			}
		}

		remoteID, sshURL, httpURL, createErr := s.codehubClient.CreateRemoteRepo(ctx, approval.RepoName, group.FullPath, group.ID, approval.Tags, approval.Description)
		if createErr != nil {
			rollbackToPending()
			return nil, nil, WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to create remote repository: %v", createErr), createErr)
		}

		projectIDStr := strconv.Itoa(int(remoteID))
		if whErr := s.pipelineClient.RegisterWebhook(ctx, projectIDStr, headers); whErr != nil {
			log.Printf("[ApproveManagedApproval] Warning: register webhook for repo %d failed: %v", remoteID, whErr)
		}
		if setErr := s.pipelineClient.UpdateRepoSettings(ctx, projectIDStr, headers); setErr != nil {
			log.Printf("[ApproveManagedApproval] Warning: update repo settings for repo %d failed: %v", remoteID, setErr)
		}

		defaultBranch := approval.DefaultBranch
		if defaultBranch == "" {
			defaultBranch = approval.TargetBranch
		}
		if defaultBranch == "" {
			defaultBranch = "master"
		}

		ownerID := approval.ApplicantID
		if approval.OwnerID != nil && *approval.OwnerID > 0 {
			ownerID = *approval.OwnerID
		}

		newRepo := models.ManagedRepository{
			ID:                remoteID,
			ManagedGroupID:    approval.ManagedGroupID,
			Name:              approval.RepoName,
			SSHURL:            sshURL,
			HTTPURL:           httpURL,
			OwnerID:           ownerID,
			DepartmentID:      approval.DepartmentID,
			SubsystemID:       approval.SubsystemID,
			Language:          approval.Language,
			MachineType:       approval.MachineType,
			Tags:              approval.Tags,
			Description:       approval.Description,
			DefaultBranch:     defaultBranch,
			IsActive:          true,
			WebhookRegistered: true,
			SyncToBench:       true,
			CreatedAt:         time.Now(),
		}

		if saveRepoErr := s.managedRepo.Create(ctx, &newRepo); saveRepoErr != nil {
			return nil, nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to save approved repo to database: %v", saveRepoErr), saveRepoErr)
		}

		approval.RepoID = &newRepo.ID
		approval.SyncToBench = true
		if updErr := s.approvalRepo.UpdateFields(ctx, approval.ID, map[string]interface{}{
			"repo_id":          newRepo.ID,
			"sync_to_bench":    true,
			"provision_status": "running",
			"updated_at":       time.Now(),
		}); updErr != nil {
			log.Printf("[ApproveManagedApproval] Warning: failed persisting repo_id for approval %d: %v", approval.ID, updErr)
		}

		benchBinding, buildErr := buildBenchArchBindingFromApproval(approval)
		if buildErr != nil {
			approval.ProvisionStatus = "partial_failed"
			approval.ProvisionError = buildErr.Error()
		} else if s.benchClient == nil {
			approval.ProvisionStatus = "partial_failed"
			approval.ProvisionError = "CodeBench 同步客户端未初始化"
		} else {
			syncRes, syncErr := s.benchClient.SyncManagedRepoWithArchToBench(ctx, newRepo.ID, benchBinding)
			if syncErr != nil {
				log.Printf("[ApproveManagedApproval] Warning: repo %d approved but failed pushing/binding to CodeBench: %v", newRepo.ID, syncErr)
				approval.ProvisionStatus = "partial_failed"
				approval.ProvisionError = syncErr.Error()
			} else {
				approval.ProvisionStatus = "completed"
				approval.ProvisionError = ""
				if syncRes != nil && syncRes.BenchRepoID > 0 {
					bid := syncRes.BenchRepoID
					approval.BenchRepoID = &bid
				}
				if syncRes != nil && len(syncRes.BoundArchElementIDs) > 0 {
					if rawIDs, mErr := json.Marshal(syncRes.BoundArchElementIDs); mErr == nil {
						approval.BoundArchElementIDs = datatypes.JSON(rawIDs)
					}
				}
			}
		}
	} else if approval.Type == "protected_branch" {
		if approval.RepoID != nil && *approval.RepoID > 0 {
			if repo, repoErr := s.managedRepo.FindByID(ctx, *approval.RepoID); repoErr == nil && repo != nil {
				projectIDStr := strconv.Itoa(int(repo.ID))
				targetBranch := approval.TargetBranch
				if targetBranch == "" {
					targetBranch = "master"
				}
				baseBranch := approval.BaseBranch
				if baseBranch == "" {
					baseBranch = "master"
				}
				if brErr := s.codehubClient.CreateRemoteBranch(ctx, projectIDStr, targetBranch, baseBranch); brErr != nil {
					log.Printf("[ApproveManagedApproval] Warning: create remote branch %s for repo %d failed: %v", targetBranch, repo.ID, brErr)
				}
				if protErr := s.codehubClient.ConfigureBranchProtection(ctx, projectIDStr, targetBranch); protErr != nil {
					log.Printf("[ApproveManagedApproval] Warning: configure branch protection %s for repo %d failed: %v", targetBranch, repo.ID, protErr)
				}

				rule := &models.ManagedProtectedBranchRule{
					ManagedRepositoryID: repo.ID,
					BranchPattern:       targetBranch,
					AllowForcePush:      false,
					RequireMrAudit:      true,
					CreatorID:           approverID,
					CreatedAt:           time.Now(),
				}
				if ruleErr := s.managedRepo.CreateProtectedBranchRule(ctx, rule); ruleErr != nil {
					log.Printf("[ApproveManagedApproval] Warning: failed saving protected branch rule for repo %d: %v", repo.ID, ruleErr)
				}
			}
		}
		approval.ProvisionStatus = "completed"
		approval.ProvisionError = ""
	}

	approval.Status = "approved"
	approval.ApproverID = &approverID
	approval.ApprovalComment = strings.TrimSpace(comment)
	approval.UpdatedAt = time.Now()

	if err := s.approvalRepo.Save(ctx, approval); err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "Failed to update approval status", err)
	}

	if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); reloadErr == nil && reloaded != nil {
		reloaded.CanRetryProvision = reloaded.Type == "repo_create" && reloaded.ProvisionStatus == "partial_failed"
		return &before, reloaded, nil
	}
	return &before, approval, nil
}

// RetryProvision 对处于 partial_failed 的已通过建仓审批单跳过远程建仓，幂等重跑 CodeBench 同步与架构元素绑定
func (s *ManagedApprovalService) RetryProvision(ctx context.Context, id uint, operatorID uint) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
	if operatorID == 0 {
		return nil, nil, NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	user, err := s.userRepo.FindUserByID(ctx, operatorID)
	if err != nil {
		return nil, nil, NewServiceError(http.StatusUnauthorized, "Operator user not found")
	}

	approval, err := s.approvalRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, NewServiceError(http.StatusNotFound, "Approval request not found")
		}
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "Failed to query approval request", err)
	}
	if approval.Type != "repo_create" || approval.Status != "approved" {
		return nil, nil, NewServiceError(http.StatusBadRequest, "仅已核准的新建代码仓审批单支持重试同步与绑定")
	}
	if approval.ProvisionStatus != "partial_failed" {
		return nil, nil, NewServiceError(http.StatusBadRequest, "该审批单当前无需重试同步与绑定")
	}
	if approval.RepoID == nil || *approval.RepoID == 0 {
		return nil, nil, NewServiceError(http.StatusBadRequest, "审批单缺少已建代码仓 ID，无法重试")
	}

	isAllowed := user.IsSuperAdmin() || user.HasRole("pipeline_admin")
	if !isAllowed {
		activeRules, rErr := s.reviewerRepo.ListActiveByUserID(ctx, operatorID)
		if rErr != nil {
			return nil, nil, WrapServiceError(http.StatusInternalServerError, "查询审核权限失败", rErr)
		}
		nodeMap, _, nErr := s.loadArchNodeMap(ctx)
		if nErr != nil {
			return nil, nil, WrapServiceError(http.StatusInternalServerError, "加载架构节点失败", nErr)
		}
		tempApp := *approval
		tempApp.Status = "pending"
		tempApp.ApplicantID = 0
		isAllowed = CanUserReview(user, activeRules, &tempApp, nodeMap)
	}
	if !isAllowed {
		return nil, nil, NewServiceError(http.StatusForbidden, "仅管理员或对应作用域审核人可执行补偿重试")
	}

	before := *approval

	benchBinding, buildErr := buildBenchArchBindingFromApproval(approval)
	if buildErr != nil {
		return nil, nil, NewServiceError(http.StatusBadRequest, buildErr.Error())
	}
	if s.benchClient == nil {
		return nil, nil, NewServiceError(http.StatusServiceUnavailable, "CodeBench 同步客户端未初始化")
	}

	syncRes, syncErr := s.benchClient.SyncManagedRepoWithArchToBench(ctx, *approval.RepoID, benchBinding)
	if syncErr != nil {
		if updErr := s.approvalRepo.UpdateFields(ctx, approval.ID, map[string]interface{}{
			"provision_status": "partial_failed",
			"provision_error":  syncErr.Error(),
			"updated_at":       time.Now(),
		}); updErr != nil {
			log.Printf("[RetryProvision] Warning: failed updating provision_error for approval %d: %v", approval.ID, updErr)
		}
		return nil, nil, WrapServiceError(http.StatusBadGateway, fmt.Sprintf("重试同步与架构绑定失败: %v", syncErr), syncErr)
	}

	approval.ProvisionStatus = "completed"
	approval.ProvisionError = ""
	if syncRes != nil && syncRes.BenchRepoID > 0 {
		bid := syncRes.BenchRepoID
		approval.BenchRepoID = &bid
	}
	if syncRes != nil && len(syncRes.BoundArchElementIDs) > 0 {
		if rawIDs, mErr := json.Marshal(syncRes.BoundArchElementIDs); mErr == nil {
			approval.BoundArchElementIDs = datatypes.JSON(rawIDs)
		}
	}
	approval.UpdatedAt = time.Now()

	if err := s.approvalRepo.Save(ctx, approval); err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "保存重试结果失败", err)
	}

	if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); reloadErr == nil && reloaded != nil {
		return &before, reloaded, nil
	}
	return &before, approval, nil
}

// Reject 独立审核人（或 super_admin 兜底）驳回审批单并返回变更前后快照
func (s *ManagedApprovalService) Reject(ctx context.Context, id uint, approverID uint, comment string) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
	if approverID == 0 {
		return nil, nil, NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	trimmedComment := strings.TrimSpace(comment)
	if trimmedComment == "" {
		return nil, nil, NewServiceError(http.StatusBadRequest, "驳回时必须填写驳回理由说明")
	}

	approver, err := s.userRepo.FindUserByID(ctx, approverID)
	if err != nil {
		return nil, nil, NewServiceError(http.StatusUnauthorized, "Approver user not found")
	}

	approval, err := s.approvalRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, NewServiceError(http.StatusNotFound, "Approval request not found")
		}
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "Failed to query approval request", err)
	}
	if approval.Status != "pending" {
		return nil, nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("Approval request is already %s", approval.Status))
	}

	activeRules, err := s.reviewerRepo.ListActiveByUserID(ctx, approverID)
	if err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "查询审核人员配置失败", err)
	}
	nodeMap, _, err := s.loadArchNodeMap(ctx)
	if err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "加载架构元素字典失败", err)
	}
	if allowed, reason := CanUserReviewApproval(approver, activeRules, approval, nodeMap); !allowed {
		return nil, nil, NewServiceError(http.StatusForbidden, reason)
	}

	before := *approval

	affected, err := s.approvalRepo.TransitionStatus(ctx, id, "pending", "rejected", map[string]interface{}{
		"approver_id":      approverID,
		"approval_comment": trimmedComment,
		"updated_at":       time.Now(),
	})
	if err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "Failed to reject approval request", err)
	}
	if affected == 0 {
		return nil, nil, NewServiceError(http.StatusConflict, "审批单状态已变更，请刷新后重试")
	}

	if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); reloadErr == nil && reloaded != nil {
		return &before, reloaded, nil
	}
	approval.Status = "rejected"
	approval.ApproverID = &approverID
	approval.ApprovalComment = trimmedComment
	return &before, approval, nil
}
