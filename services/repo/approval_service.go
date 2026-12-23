package repo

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
	"code-pipeline/utils"

	"code-pipeline/services/clients/bench"
	"code-pipeline/services/svcerr"
	"gorm.io/datatypes"
)

var (
	managedRepoNameRegex   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	archBindOccupyingTypes = []string{"repo_create", "arch_bind"}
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
	RepoName          string `json:"repo_name,omitempty"`
	FDCode            string `json:"fd_code,omitempty"`
	Subdirectory      string `json:"subdirectory,omitempty"`
	FullPath          string `json:"full_path"`
	ProductID         *uint  `json:"product_id,omitempty"`
	SubsystemID       *uint  `json:"subsystem_id,omitempty"`
	PendingApprovalID *uint  `json:"pending_approval_id,omitempty"`
}

// CreateApprovalInput 提交代码仓或保护分支创建申请入参
type CreateApprovalInput struct {
	Type                    string                           `json:"type" binding:"required"`
	ManagedGroupID          uint                             `json:"managed_group_id"`
	RepoName                string                           `json:"repo_name"`
	RepoID                  *uint                            `json:"repo_id"`
	TargetBranch            string                           `json:"target_branch"`
	BaseBranch              string                           `json:"base_branch"`
	MultiRepoIDs            []uint                           `json:"multi_repo_ids"`
	Reason                  string                           `json:"reason"`
	OwnerID                 *uint                            `json:"owner_id"`
	SubsystemID             *uint                            `json:"subsystem_id"`
	DepartmentID            *uint                            `json:"department_id"`
	Language                string                           `json:"language"`
	MachineType             string                           `json:"machine_type"`
	Tags                    string                           `json:"tags"`
	Description             string                           `json:"description"`
	DefaultBranch           string                           `json:"default_branch"`
	SyncToBench             *bool                            `json:"sync_to_bench"`
	ArchBindMode            string                           `json:"arch_bind_mode"`
	ArchBindings            []models.ApprovalArchBindingItem `json:"arch_bindings"`
	ExemptReason            string                           `json:"exempt_reason"`
	ArchiveOwnerConfirmMode string                           `json:"archive_owner_confirm_mode"`
	ArchiveOwnerConfirmNote string                           `json:"archive_owner_confirm_note"`
}

// BaselineInitializer 为审批建仓与保护分支创建提供解耦的合规初始化契约（消费者定义接口）
type BaselineInitializer interface {
	EnsureProtectedBranchTwoStep(ctx context.Context, projectID, branchName string) error
	InitializeSafeBaselineForNewRepo(ctx context.Context, repo *models.ManagedRepository, operatorID uint) (string, error)
}

// QuadrantEvidenceProvider 为归档审批单采集四象限结构化证据（消费者定义接口，避免与 governance 循环依赖）
type QuadrantEvidenceProvider interface {
	GetRepoQuadrantEvidence(ctx context.Context, repoID uint) (map[string]interface{}, error)
}

// ApprovalEventNotifier 为审批生效事件发送站内通知（消费者定义接口）
type ApprovalEventNotifier interface {
	NotifyApprovalEvent(ctx context.Context, recipientID uint, category, severity, title, content, linkPath, resourceType, resourceID string)
}

// ApprovalService 封装代码仓/保护分支/归档审批单流转服务
type ApprovalService struct {
	approvalRepo     repositories.ApprovalRepository
	reviewerRepo     repositories.ApprovalReviewerRepository
	userRepo         repositories.UserDeptRepository
	groupRepo        repositories.ManagedGroupRepository
	managedRepo      repositories.ManagedRepoRepository
	codeRepoRepo     repositories.CodeRepoRepository
	codehubClient    codehub.Client
	benchClient      bench.BenchSyncClient
	baselineInit     BaselineInitializer
	evidenceProvider QuadrantEvidenceProvider
	notifier         ApprovalEventNotifier
	cfg              *models.Config
}

// SetBaselineInitializer 注入合规基线初始化器（避免容器初始化时的循环依赖）
func (s *ApprovalService) SetBaselineInitializer(init BaselineInitializer) {
	s.baselineInit = init
}

// SetCodeRepoRepo 注入 CodeBench 代码仓镜像仓储（用于检测存量仓已绑定的架构元素）
func (s *ApprovalService) SetCodeRepoRepo(r repositories.CodeRepoRepository) {
	s.codeRepoRepo = r
}

// SetConfig 注入全局配置（用于读取豁免标签白名单与远端归档灰度开关）
func (s *ApprovalService) SetConfig(cfg *models.Config) {
	s.cfg = cfg
}

// SetQuadrantEvidenceProvider 注入 R1 四象限结构化证据采集器
func (s *ApprovalService) SetQuadrantEvidenceProvider(p QuadrantEvidenceProvider) {
	s.evidenceProvider = p
}

// SetNotifier 注入站内通知回调器
func (s *ApprovalService) SetNotifier(n ApprovalEventNotifier) {
	s.notifier = n
}

func (s *ApprovalService) effectiveExemptTags() []string {
	if s != nil {
		return s.cfg.EffectiveExemptRepoTags()
	}
	return models.DefaultExemptRepoTags()
}

func (s *ApprovalService) remoteArchiveEnabled() bool {
	return s != nil && s.cfg != nil && s.cfg.Governance.RemoteArchiveEnabled
}

// NewApprovalService 构造审批领域服务
func NewApprovalService(
	approvalRepo repositories.ApprovalRepository,
	reviewerRepo repositories.ApprovalReviewerRepository,
	userRepo repositories.UserDeptRepository,
	groupRepo repositories.ManagedGroupRepository,
	managedRepo repositories.ManagedRepoRepository,
	codehubClient codehub.Client,
	benchClient bench.BenchSyncClient,
) *ApprovalService {
	return &ApprovalService{
		approvalRepo:  approvalRepo,
		reviewerRepo:  reviewerRepo,
		userRepo:      userRepo,
		groupRepo:     groupRepo,
		managedRepo:   managedRepo,
		codehubClient: codehubClient,
		benchClient:   benchClient,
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

func (s *ApprovalService) loadArchNodeMap(ctx context.Context) (map[uint]models.Subsystem, []models.Subsystem, error) {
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

// ListArchTreeForApproval 查询四级架构元素树及在途审批占用状态（兼容独立与嵌入模式）
func (s *ApprovalService) ListArchTreeForApproval(ctx context.Context) ([]ArchTreeNodeVO, error) {
	nodeMap, nodes, err := s.loadArchNodeMap(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询架构元素树失败", err)
	}

	pendingOccupied := make(map[uint]uint)
	activeApps, appErr := s.approvalRepo.ListActiveByTypes(ctx, archBindOccupyingTypes)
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

	repoIDSet := make(map[uint]bool)
	repoIDs := make([]uint, 0)
	for _, n := range nodes {
		if n.RepoID != nil && *n.RepoID > 0 && !repoIDSet[*n.RepoID] {
			repoIDSet[*n.RepoID] = true
			repoIDs = append(repoIDs, *n.RepoID)
		}
	}
	repoNameMap := make(map[uint]string)
	if s.userRepo != nil && len(repoIDs) > 0 {
		if names, nameErr := s.userRepo.ListBenchRepoNamesByIDs(ctx, repoIDs); nameErr == nil {
			repoNameMap = names
		} else {
			log.Printf("[ListArchTreeForApproval] Warning: failed resolving bench repo names: %v", nameErr)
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
		var repoName string
		if n.RepoID != nil && *n.RepoID > 0 {
			repoName = repoNameMap[*n.RepoID]
		}
		out = append(out, ArchTreeNodeVO{
			ID:                n.ID,
			Identifier:        n.Identifier,
			NameCn:            n.NameCn,
			NameEn:            n.NameEn,
			Type:              n.Type,
			ParentID:          n.ParentID,
			RepoID:            n.RepoID,
			RepoName:          repoName,
			FDCode:            n.FDCode,
			Subdirectory:      n.Subdirectory,
			FullPath:          buildArchNodeFullPath(n.ID, nodeMap),
			ProductID:         prodPtr,
			SubsystemID:       subPtr,
			PendingApprovalID: pendPtr,
		})
	}
	return out, nil
}

// ListApprovals 查询审批单列表（支持 mine / pending_my_review / all 视图及按单操作权标记）
func (s *ApprovalService) ListApprovals(ctx context.Context, currentUserID uint, status, appType, view string) ([]models.ManagedRepoApproval, error) {
	if currentUserID == 0 {
		return nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}

	user, err := s.userRepo.FindUserByID(ctx, currentUserID)
	if err != nil {
		return nil, svcerr.NewServiceError(http.StatusUnauthorized, "User not found")
	}
	activeRules, err := s.reviewerRepo.ListActiveByUserID(ctx, currentUserID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询用户审核权限失败", err)
	}
	nodeMap, _, err := s.loadArchNodeMap(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "加载架构树字典失败", err)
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
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch approval requests", err)
	}

	out := make([]models.ManagedRepoApproval, 0, len(approvals))
	for i := range approvals {
		app := approvals[i]
		canReview := CanUserReview(user, activeRules, &app, nodeMap)
		app.CanReview = canReview
		app.CanWithdraw = app.Status == "pending" && app.ApplicantID == currentUserID
		app.CanRetryProvision = (app.Type == "repo_create" || app.Type == "arch_bind" || app.Type == "archive") &&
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

// RepoNameMatchItem 描述同名已存在代码仓的简要信息
type RepoNameMatchItem struct {
	ID            uint   `json:"id"`
	Name          string `json:"name"`
	GroupID       uint   `json:"group_id"`
	GroupFullPath string `json:"group_full_path"`
	IsArchived    bool   `json:"is_archived"`
	IsHidden      bool   `json:"is_hidden"`
	HTTPURL       string `json:"http_url,omitempty"`
	SSHURL        string `json:"ssh_url,omitempty"`
}

// RepoNameCheckResult 描述申请新建代码仓前的同名检测结果
type RepoNameCheckResult struct {
	ExistsInGroup     bool                `json:"exists_in_group"`
	ExistingRepo      *RepoNameMatchItem  `json:"existing_repo,omitempty"`
	OtherGroupMatches []RepoNameMatchItem `json:"other_group_matches,omitempty"`
	PendingApprovalID *uint               `json:"pending_approval_id,omitempty"`
}

func existingRepoConflictError(groupFullPath string, existing *models.ManagedRepository) error {
	var msg string
	if existing.IsArchived {
		msg = fmt.Sprintf("代码组 %s 下已存在同名已归档代码仓 %q（ID #%d），请勿重复新建；如需复用请先在代码仓台账中恢复该归档仓", groupFullPath, existing.Name, existing.ID)
	} else {
		msg = fmt.Sprintf("代码组 %s 下已存在同名代码仓 %q（ID #%d），无需新建，请前往代码仓台账对该仓发起架构绑定或纳管申请", groupFullPath, existing.Name, existing.ID)
	}
	return svcerr.NewServiceError(http.StatusConflict, msg).WithDetails(map[string]interface{}{
		"existing_repo_id":   existing.ID,
		"existing_repo_name": existing.Name,
		"existing_group_id":  existing.ManagedGroupID,
		"is_archived":        existing.IsArchived,
	})
}

// CheckRepoNameAvailability 检测指定代码组及跨组是否存在同名被管代码仓，以及同组在途建仓单
func (s *ApprovalService) CheckRepoNameAvailability(ctx context.Context, groupID uint, repoName string) (*RepoNameCheckResult, error) {
	trimmed := strings.TrimSpace(repoName)
	res := &RepoNameCheckResult{}
	if trimmed == "" {
		return res, nil
	}

	if s.managedRepo != nil {
		matches, err := s.managedRepo.ListByName(ctx, trimmed, 10)
		if err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "校验同名代码仓失败", err)
		}
		for _, m := range matches {
			item := RepoNameMatchItem{
				ID:            m.ID,
				Name:          m.Name,
				GroupID:       m.ManagedGroupID,
				GroupFullPath: m.ManagedGroup.FullPath,
				IsArchived:    m.IsArchived,
				IsHidden:      m.IsHidden,
				HTTPURL:       m.HTTPURL,
				SSHURL:        m.SSHURL,
			}
			if groupID > 0 && m.ManagedGroupID == groupID {
				copied := item
				res.ExistsInGroup = true
				res.ExistingRepo = &copied
			} else {
				res.OtherGroupMatches = append(res.OtherGroupMatches, item)
			}
		}
	}

	if groupID > 0 && s.approvalRepo != nil {
		activeApps, err := s.approvalRepo.ListActiveByTypes(ctx, []string{"repo_create"})
		if err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "校验在途建仓审批单失败", err)
		}
		for _, act := range activeApps {
			if act.ManagedGroupID == groupID && strings.EqualFold(strings.TrimSpace(act.RepoName), trimmed) {
				aid := act.ID
				res.PendingApprovalID = &aid
				break
			}
		}
	}

	return res, nil
}

// CreateApproval 提交审批单（强制 sync_to_bench=true 且强制绑定架构元素）
func (s *ApprovalService) CreateApproval(ctx context.Context, applicantID uint, req CreateApprovalInput) (*models.ManagedRepoApproval, error) {
	if applicantID == 0 {
		return nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}

	appType := strings.TrimSpace(req.Type)
	if appType != "repo_create" && appType != "protected_branch" && appType != "arch_bind" && appType != "archive" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("不支持的审批单类型: %s", req.Type))
	}

	var multiRepoJSON datatypes.JSON
	if len(req.MultiRepoIDs) > 0 {
		if raw, err := json.Marshal(req.MultiRepoIDs); err == nil {
			multiRepoJSON = raw
		}
	}

	if appType == "protected_branch" {
		if req.RepoID == nil || *req.RepoID == 0 {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "保护分支申请必须指定目标代码仓")
		}
		repo, err := s.managedRepo.FindByID(ctx, *req.RepoID)
		if err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				return nil, svcerr.NewServiceError(http.StatusNotFound, "目标代码仓不存在")
			}
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询目标代码仓失败", err)
		}
		targetBranch := strings.TrimSpace(req.TargetBranch)
		if !IsValidManagedBranchName(targetBranch) {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("目标分支名称 '%s' 不合法", req.TargetBranch))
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
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to create approval request: %v", err), err)
		}
		if reloaded, err := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); err == nil && reloaded != nil {
			reloaded.CanWithdraw = true
			return reloaded, nil
		}
		approval.CanWithdraw = true
		return approval, nil
	}

	if appType == "archive" {
		if req.RepoID == nil || *req.RepoID == 0 {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "归档申请必须指定目标代码仓")
		}
		repo, err := s.managedRepo.FindByID(ctx, *req.RepoID)
		if err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				return nil, svcerr.NewServiceError(http.StatusNotFound, "目标代码仓不存在")
			}
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询目标代码仓失败", err)
		}
		if repo.IsArchived {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "该代码仓已处于归档状态")
		}
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "归档申请必须填写归档理由")
		}
		confirmMode := strings.TrimSpace(req.ArchiveOwnerConfirmMode)
		if confirmMode == "" {
			confirmMode = "owner_confirmed"
		}
		if confirmMode != "owner_confirmed" && confirmMode != "timeout_30d" {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "Owner 确认方式仅支持 owner_confirmed 或 timeout_30d")
		}

		activeArchiveApps, err := s.approvalRepo.ListActiveByTypes(ctx, []string{"archive"})
		if err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "校验在途归档审批单失败", err)
		}
		for _, act := range activeArchiveApps {
			if act.RepoID != nil && *act.RepoID == repo.ID {
				return nil, svcerr.NewServiceError(http.StatusConflict, fmt.Sprintf("该代码仓已存在在途归档审批单 (#%d)，请勿重复提交", act.ID))
			}
		}

		evidenceMap := map[string]interface{}{
			"repo_id":              repo.ID,
			"repo_name":            repo.Name,
			"branch_count":         repo.BranchCount,
			"stale_unmerged_count": repo.StaleUnmergedCount,
			"stale_merged_count":   repo.StaleMergedCount,
			"last_commit_time":     repo.LastCommitTime,
		}
		if s.evidenceProvider != nil {
			if ev, evErr := s.evidenceProvider.GetRepoQuadrantEvidence(ctx, repo.ID); evErr == nil && ev != nil {
				evidenceMap = ev
			}
		}
		evidenceMap["owner_confirm_mode"] = confirmMode
		evidenceMap["owner_confirm_note"] = strings.TrimSpace(req.ArchiveOwnerConfirmNote)
		evidenceJSON, mErr := json.Marshal(evidenceMap)
		if mErr != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化归档证据失败", mErr)
		}

		var ownerIDPtr *uint
		if repo.OwnerID > 0 {
			oid := repo.OwnerID
			ownerIDPtr = &oid
		}
		approval := &models.ManagedRepoApproval{
			Type:            "archive",
			ApplicantID:     applicantID,
			ManagedGroupID:  repo.ManagedGroupID,
			RepoName:        repo.Name,
			RepoID:          &repo.ID,
			OwnerID:         ownerIDPtr,
			DepartmentID:    repo.DepartmentID,
			SubsystemID:     repo.SubsystemID,
			ArchiveEvidence: datatypes.JSON(evidenceJSON),
			Reason:          reason,
			Status:          "pending",
			CreatedAt:       time.Now(),
			UpdatedAt:       time.Now(),
		}
		if err := s.approvalRepo.Create(ctx, approval); err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to create archive approval request: %v", err), err)
		}
		if reloaded, err := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); err == nil && reloaded != nil {
			reloaded.CanWithdraw = true
			return reloaded, nil
		}
		approval.CanWithdraw = true
		return approval, nil
	}

	if appType == "arch_bind" {
		if req.RepoID == nil || *req.RepoID == 0 {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "架构绑定申请必须指定目标代码仓")
		}
		repo, err := s.managedRepo.FindByID(ctx, *req.RepoID)
		if err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				return nil, svcerr.NewServiceError(http.StatusNotFound, "目标代码仓不存在")
			}
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询目标代码仓失败", err)
		}
		if repo.IsArchived {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "已归档代码仓不支持申请绑定架构模块")
		}

		activeApps, err := s.approvalRepo.ListActiveByTypes(ctx, archBindOccupyingTypes)
		if err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "校验在途审批单失败", err)
		}
		for _, act := range activeApps {
			if act.Type == "arch_bind" && act.RepoID != nil && *act.RepoID == repo.ID {
				return nil, svcerr.NewServiceError(http.StatusConflict, fmt.Sprintf("该代码仓已存在在途的架构绑定审批单 (#%d)，请等待处理或撤回后再提交", act.ID))
			}
		}

		nodeMap, _, err := s.loadArchNodeMap(ctx)
		if err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "加载架构元素字典失败", err)
		}

		isExemptBind := strings.TrimSpace(req.ArchBindMode) == "exempt"
		var (
			archBindMode        string
			archBindingsJSON    datatypes.JSON
			resolvedSubsystemID *uint
			syncToBench         bool
			exemptReason        string
			reason              string
		)
		if isExemptBind {
			existingBoundNodes := s.loadExistingBoundArchNodes(ctx, repo, nodeMap)
			if len(existingBoundNodes) > 0 {
				return nil, svcerr.NewServiceError(http.StatusBadRequest, "该代码仓已绑定架构元素，无需申请豁免绑定")
			}
			exemptReason = strings.TrimSpace(req.ExemptReason)
			if exemptReason == "" {
				return nil, svcerr.NewServiceError(http.StatusBadRequest, "公共/工具/验证仓豁免绑定必须填写豁免理由 (exempt_reason)")
			}
			if !hasAnyExemptTag(req.Tags, s.effectiveExemptTags()) {
				return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("公共/工具/验证仓豁免绑定必须包含至少一个标准豁免标签（%s）", strings.Join(s.effectiveExemptTags(), ", ")))
			}
			archBindMode = "exempt"
			resolvedSubsystemID = repo.SubsystemID
			syncToBench = true
			if req.SyncToBench != nil {
				syncToBench = *req.SyncToBench
			}
			reason = strings.TrimSpace(req.Reason)
			if reason == "" {
				reason = exemptReason
			}
		} else {
			if len(nodeMap) == 0 {
				return nil, svcerr.NewServiceError(http.StatusBadRequest, "系统尚未初始化架构元素树，无法提交绑定申请")
			}

			existingBoundNodes := s.loadExistingBoundArchNodes(ctx, repo, nodeMap)
			var subID uint
			archBindMode, archBindingsJSON, subID, err = validateAndBuildRepoArchBindingWithExisting(
				req.ArchBindMode,
				req.ArchBindings,
				nodeMap,
				activeApps,
				0,
				existingBoundNodes,
			)
			if err != nil {
				return nil, err
			}
			resolvedSubsystemID = &subID
			syncToBench = true
			reason = strings.TrimSpace(req.Reason)
		}

		var ownerIDPtr *uint
		if req.OwnerID != nil && *req.OwnerID > 0 {
			if _, err := s.userRepo.FindUserByID(ctx, *req.OwnerID); err != nil {
				return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("责任人用户 ID %d 不存在", *req.OwnerID))
			}
			oid := *req.OwnerID
			ownerIDPtr = &oid
		} else if repo.OwnerID > 0 {
			oid := repo.OwnerID
			ownerIDPtr = &oid
		}

		var deptIDPtr *uint
		if req.DepartmentID != nil && *req.DepartmentID > 0 {
			if _, err := s.userRepo.FindDepartmentByID(ctx, *req.DepartmentID); err != nil {
				return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("部门 ID %d 不存在", *req.DepartmentID))
			}
			did := *req.DepartmentID
			deptIDPtr = &did
		} else if repo.DepartmentID != nil && *repo.DepartmentID > 0 {
			did := *repo.DepartmentID
			deptIDPtr = &did
		}

		approval := &models.ManagedRepoApproval{
			Type:           "arch_bind",
			ApplicantID:    applicantID,
			ManagedGroupID: repo.ManagedGroupID,
			RepoName:       repo.Name,
			RepoID:         &repo.ID,
			OwnerID:        ownerIDPtr,
			DepartmentID:   deptIDPtr,
			SubsystemID:    resolvedSubsystemID,
			Tags:           strings.TrimSpace(req.Tags),
			SyncToBench:    syncToBench,
			ArchBindMode:   archBindMode,
			ArchBindings:   archBindingsJSON,
			ExemptReason:   exemptReason,
			Reason:         reason,
			Status:         "pending",
			CreatedAt:      time.Now(),
			UpdatedAt:      time.Now(),
		}
		if err := s.approvalRepo.Create(ctx, approval); err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to create approval request: %v", err), err)
		}
		// 规避 ManagedRepoApproval.SyncToBench 上 gorm:"default:true" 导致 INSERT 忽略 false 零值。
		if !syncToBench {
			if err := s.approvalRepo.UpdateFields(ctx, approval.ID, map[string]interface{}{"sync_to_bench": false}); err != nil {
				return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to persist sync_to_bench=false: %v", err), err)
			}
			approval.SyncToBench = false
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
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "必须选择归属代码组")
	}
	group, err := s.groupRepo.FindByID(ctx, req.ManagedGroupID)
	if err != nil {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "所选归属代码组不存在")
	}
	if group.IsHidden {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "所选归属代码组已被隐藏，禁止在其下新建代码仓")
	}

	repoName := strings.TrimSpace(req.RepoName)
	if !managedRepoNameRegex.MatchString(repoName) || strings.Contains(repoName, "..") {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "仓库名称格式非法（仅允许字母、数字、点、下划线和连字符，且不能包含 '..'）")
	}

	isExemptCreate := strings.TrimSpace(req.ArchBindMode) == "exempt"
	if !isExemptCreate && req.SyncToBench != nil && !*req.SyncToBench {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "新建代码仓必须强制纳管至 CodeBench 并绑定架构元素（工具/验证仓可选择豁免绑定模式）")
	}

	if req.DepartmentID == nil || *req.DepartmentID == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "必须选择所属部门")
	}
	if _, err := s.userRepo.FindDepartmentByID(ctx, *req.DepartmentID); err != nil {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("部门 ID %d 不存在", *req.DepartmentID))
	}

	ownerID := applicantID
	if req.OwnerID != nil && *req.OwnerID > 0 {
		ownerID = *req.OwnerID
	}
	if _, err := s.userRepo.FindUserByID(ctx, ownerID); err != nil {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("责任人用户 ID %d 不存在", ownerID))
	}

	defaultBranch := strings.TrimSpace(req.DefaultBranch)
	if defaultBranch == "" {
		defaultBranch = strings.TrimSpace(req.TargetBranch)
	}
	if defaultBranch == "" {
		defaultBranch = "master"
	}
	if !IsValidManagedBranchName(defaultBranch) {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("默认主分支名称 '%s' 不合法", defaultBranch))
	}

	existingRepo, err := s.managedRepo.FindByGroupAndName(ctx, req.ManagedGroupID, repoName)
	if err != nil && !errors.Is(err, repositories.ErrNotFound) {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "校验仓库重名失败", err)
	}
	if err == nil && existingRepo != nil {
		return nil, existingRepoConflictError(group.FullPath, existingRepo)
	}

	activeApps, err := s.approvalRepo.ListActiveByTypes(ctx, archBindOccupyingTypes)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "校验在途审批单失败", err)
	}
	for _, act := range activeApps {
		if act.Type == "repo_create" && act.ManagedGroupID == req.ManagedGroupID && strings.EqualFold(strings.TrimSpace(act.RepoName), repoName) {
			return nil, svcerr.NewServiceError(http.StatusConflict, fmt.Sprintf("代码组 %s 下已存在同名在途建仓申请单 (#%d)", group.FullPath, act.ID))
		}
	}

	var (
		archBindMode        string
		archBindingsJSON    datatypes.JSON
		resolvedSubsystemID *uint
		syncToBench         bool
		exemptReason        string
	)
	if isExemptCreate {
		exemptReason = strings.TrimSpace(req.ExemptReason)
		if exemptReason == "" {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "公共/工具/验证仓豁免建仓必须填写豁免理由 (exempt_reason)")
		}
		if !hasAnyExemptTag(req.Tags, s.effectiveExemptTags()) {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("公共/工具/验证仓豁免建仓必须包含至少一个标准豁免标签（%s）", strings.Join(s.effectiveExemptTags(), ", ")))
		}
		archBindMode = "exempt"
		syncToBench = true
		if req.SyncToBench != nil {
			syncToBench = *req.SyncToBench
		}
	} else {
		nodeMap, _, err := s.loadArchNodeMap(ctx)
		if err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "加载架构元素字典失败", err)
		}
		if len(nodeMap) == 0 {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "系统尚未初始化架构元素树，无法提交绑定申请")
		}

		var subID uint
		var valErr error
		archBindMode, archBindingsJSON, subID, valErr = validateAndBuildRepoArchBinding(
			req.ArchBindMode,
			req.ArchBindings,
			nodeMap,
			activeApps,
			0,
		)
		if valErr != nil {
			return nil, valErr
		}
		resolvedSubsystemID = &subID
		syncToBench = true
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
		SubsystemID:    resolvedSubsystemID,
		Language:       strings.TrimSpace(req.Language),
		MachineType:    strings.TrimSpace(req.MachineType),
		Tags:           strings.TrimSpace(req.Tags),
		Description:    strings.TrimSpace(req.Description),
		DefaultBranch:  defaultBranch,
		SyncToBench:    syncToBench,
		ArchBindMode:   archBindMode,
		ArchBindings:   archBindingsJSON,
		ExemptReason:   exemptReason,
		Status:         "pending",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}

	if err := s.approvalRepo.Create(ctx, approval); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to create approval request: %v", err), err)
	}
	// 规避 ManagedRepoApproval.SyncToBench 上 gorm:"default:true" 导致 INSERT 忽略 false 零值。
	if !syncToBench {
		if err := s.approvalRepo.UpdateFields(ctx, approval.ID, map[string]interface{}{"sync_to_bench": false}); err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to persist sync_to_bench=false: %v", err), err)
		}
		approval.SyncToBench = false
	}

	if reloaded, err := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); err == nil && reloaded != nil {
		reloaded.CanWithdraw = true
		return reloaded, nil
	}
	approval.CanWithdraw = true
	return approval, nil
}

func (s *ApprovalService) loadExistingBoundArchNodes(ctx context.Context, repo *models.ManagedRepository, nodeMap map[uint]models.Subsystem) []models.Subsystem {
	if repo == nil || s.codeRepoRepo == nil || !s.codeRepoRepo.HasRepoTable(ctx) || len(nodeMap) == 0 {
		return nil
	}
	benchRepos, err := s.codeRepoRepo.ListForLinkage(ctx)
	if err != nil || len(benchRepos) == 0 {
		return nil
	}

	pid := strconv.FormatUint(uint64(repo.ID), 10)
	var matchedBenchRepoID uint
	for _, br := range benchRepos {
		if strings.TrimSpace(br.ProjectID) == pid {
			matchedBenchRepoID = br.ID
			break
		}
	}
	if matchedBenchRepoID == 0 {
		sshNorm := utils.ExtractRepoPath(repo.SSHURL)
		httpNorm := utils.ExtractRepoPath(repo.HTTPURL)
		for _, br := range benchRepos {
			if (sshNorm != "" && (utils.ExtractRepoPath(br.URL) == sshNorm || utils.ExtractRepoPath(br.HTTPURL) == sshNorm)) ||
				(httpNorm != "" && (utils.ExtractRepoPath(br.URL) == httpNorm || utils.ExtractRepoPath(br.HTTPURL) == httpNorm)) {
				matchedBenchRepoID = br.ID
				break
			}
		}
	}
	if matchedBenchRepoID == 0 {
		return nil
	}

	var existing []models.Subsystem
	for _, node := range nodeMap {
		if node.RepoID != nil && *node.RepoID == matchedBenchRepoID {
			existing = append(existing, node)
		}
	}
	return existing
}

func validateAndBuildRepoArchBinding(
	rawMode string,
	rawBindings []models.ApprovalArchBindingItem,
	nodeMap map[uint]models.Subsystem,
	activeApps []models.ManagedRepoApproval,
	excludeApprovalID uint,
) (string, datatypes.JSON, uint, error) {
	return validateAndBuildRepoArchBindingWithExisting(rawMode, rawBindings, nodeMap, activeApps, excludeApprovalID, nil)
}

func validateAndBuildRepoArchBindingWithExisting(
	rawMode string,
	rawBindings []models.ApprovalArchBindingItem,
	nodeMap map[uint]models.Subsystem,
	activeApps []models.ManagedRepoApproval,
	excludeApprovalID uint,
	existingBoundNodes []models.Subsystem,
) (string, datatypes.JSON, uint, error) {
	mode := strings.TrimSpace(rawMode)
	if mode == "" {
		mode = "existing"
	}
	if mode == "create" {
		return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, "架构元素由架构师统一维护，不允许在申请时同步新建，请先在「架构元素管理」中创建节点后再绑定")
	}
	if mode != "existing" {
		return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, "仅支持绑定已有架构元素（arch_bind_mode=existing）")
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

	if len(rawBindings) == 0 {
		return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, "请至少选择一个未绑定的架构功能组或功能模块")
	}
	if len(rawBindings) > 20 {
		return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, "单仓最多绑定 20 个架构元素")
	}

	existingIDSet := make(map[uint]bool, len(existingBoundNodes))
	var commonSubsystemID uint
	for _, ex := range existingBoundNodes {
		existingIDSet[ex.ID] = true
		_, subID := resolveArchAncestors(ex.ID, nodeMap)
		if subID > 0 && commonSubsystemID == 0 {
			commonSubsystemID = subID
		}
	}

	seen := make(map[uint]bool, len(rawBindings))
	selectedNodes := make(map[uint]models.Subsystem, len(rawBindings))
	normalized := make([]models.ApprovalArchBindingItem, 0, len(rawBindings))

	for _, item := range rawBindings {
		if item.ElementID == 0 {
			return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, "架构元素 ID 不能为空")
		}
		if seen[item.ElementID] {
			continue
		}
		seen[item.ElementID] = true

		node, ok := nodeMap[item.ElementID]
		if !ok {
			return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("架构元素 ID %d 不存在", item.ElementID))
		}
		if node.Type != "group" && node.Type != "module" {
			return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("架构元素 %s [%s] 类型为 %s，仅允许绑定功能组或功能模块", archNodeLabel(node), node.Identifier, node.Type))
		}
		if existingIDSet[node.ID] {
			return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("架构元素 %s [%s] 已绑定当前代码仓", archNodeLabel(node), node.Identifier))
		}
		if node.RepoID != nil && *node.RepoID != 0 {
			return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("架构元素 %s [%s] 已绑定其他代码仓", archNodeLabel(node), node.Identifier))
		}
		if occAppID, occ := occupiedByPending[item.ElementID]; occ {
			return "", nil, 0, svcerr.NewServiceError(http.StatusConflict, fmt.Sprintf("架构元素 %s [%s] 已被在途审批单 #%d 占用", archNodeLabel(node), node.Identifier, occAppID))
		}

		_, subID := resolveArchAncestors(node.ID, nodeMap)
		if subID == 0 {
			return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("架构元素 %s [%s] 无法解析所属子系统", archNodeLabel(node), node.Identifier))
		}
		if commonSubsystemID == 0 {
			commonSubsystemID = subID
		} else if commonSubsystemID != subID {
			return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, "单仓绑定的多个架构元素必须归属同一个子系统")
		}

		subdir, err := cleanApprovalRelPath(item.Subdirectory)
		if err != nil {
			return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, err.Error())
		}

		selectedNodes[node.ID] = node
		normalized = append(normalized, models.ApprovalArchBindingItem{
			ElementID:    node.ID,
			Subdirectory: subdir,
			PathSnapshot: buildArchNodeFullPath(node.ID, nodeMap),
			Identifier:   node.Identifier,
			NameCn:       archNodeLabel(node),
			Type:         node.Type,
			FDCode:       node.FDCode,
		})
	}

	if len(existingBoundNodes)+len(normalized) > 20 {
		return "", nil, 0, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("单仓累计最多绑定 20 个架构元素（当前已绑 %d 个，本次新增 %d 个）", len(existingBoundNodes), len(normalized)))
	}

	// 父子互斥校验：同一代码仓不允许同时存在功能组及其下属节点（含存量已绑节点与本次新增节点）
	combinedNodes := make(map[uint]models.Subsystem, len(existingBoundNodes)+len(selectedNodes))
	for _, ex := range existingBoundNodes {
		combinedNodes[ex.ID] = ex
	}
	for id, node := range selectedNodes {
		combinedNodes[id] = node
	}
	for _, node := range combinedNodes {
		visited := map[uint]bool{node.ID: true}
		curr := node.ParentID
		for curr != nil && *curr > 0 && !visited[*curr] {
			visited[*curr] = true
			if ancestor, ok := combinedNodes[*curr]; ok {
				return "", nil, 0, svcerr.NewServiceError(
					http.StatusBadRequest,
					fmt.Sprintf("架构元素 %s [%s] 与其父级功能组 %s [%s] 不能同时绑定到同一代码仓",
						archNodeLabel(node), node.Identifier, archNodeLabel(ancestor), ancestor.Identifier),
				)
			}
			parentNode, ok := nodeMap[*curr]
			if !ok {
				break
			}
			curr = parentNode.ParentID
		}
	}

	rawJSON, err := json.Marshal(normalized)
	if err != nil {
		return "", nil, 0, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化架构绑定信息失败", err)
	}
	return mode, datatypes.JSON(rawJSON), commonSubsystemID, nil
}

// Withdraw 申请人撤回待审批单据，释放架构节点与仓名占位
func (s *ApprovalService) Withdraw(ctx context.Context, id uint, currentUserID uint) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
	if currentUserID == 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	approval, err := s.approvalRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "Approval request not found")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query approval request", err)
	}
	if approval.ApplicantID != currentUserID {
		return nil, nil, svcerr.NewServiceError(http.StatusForbidden, "仅申请人本人可撤回该审批单")
	}
	if approval.Status != "pending" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("审批单当前状态为 %s，仅待审批单据支持撤回", approval.Status))
	}
	before := *approval

	affected, err := s.approvalRepo.TransitionStatus(ctx, id, "pending", "withdrawn", map[string]interface{}{
		"updated_at": time.Now(),
	})
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "撤回审批单失败", err)
	}
	if affected == 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusConflict, "审批单状态已变更，请刷新后重试")
	}

	if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, id, true); reloadErr == nil && reloaded != nil {
		return &before, reloaded, nil
	}
	approval.Status = "withdrawn"
	return &before, approval, nil
}

func buildBenchArchBindingFromApproval(approval *models.ManagedRepoApproval) (*bench.BenchArchBindingInput, error) {
	switch approval.ArchBindMode {
	case "", "exempt":
		return nil, nil
	case "existing":
		var items []models.ApprovalArchBindingItem
		if err := json.Unmarshal(approval.ArchBindings, &items); err != nil || len(items) == 0 {
			return nil, fmt.Errorf("审批单缺少有效的已有架构绑定配置")
		}
		bindings := make([]bench.BenchExistingArchBind, 0, len(items))
		for _, item := range items {
			bindings = append(bindings, bench.BenchExistingArchBind{
				ElementID:    item.ElementID,
				Subdirectory: item.Subdirectory,
			})
		}
		return &bench.BenchArchBindingInput{
			Mode:     "existing",
			Bindings: bindings,
		}, nil
	default:
		return nil, fmt.Errorf("不支持的架构绑定模式 %q：请先在架构元素管理中创建节点后再绑定", approval.ArchBindMode)
	}
}

// Approve 独立审核人（或 super_admin 兜底）核准审批单并原子执行远端建仓、CodeBench 同步与架构元素绑定
func (s *ApprovalService) Approve(ctx context.Context, id uint, approverID uint, comment string, headers map[string]string, _ string) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
	if approverID == 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	approver, err := s.userRepo.FindUserByID(ctx, approverID)
	if err != nil {
		return nil, nil, svcerr.NewServiceError(http.StatusUnauthorized, "Approver user not found")
	}

	approval, err := s.approvalRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "Approval request not found")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query approval request", err)
	}
	if approval.Status != "pending" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("Approval request is already %s", approval.Status))
	}

	activeRules, err := s.reviewerRepo.ListActiveByUserID(ctx, approverID)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询审核人员配置失败", err)
	}
	nodeMap, _, err := s.loadArchNodeMap(ctx)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "加载架构元素字典失败", err)
	}

	if allowed, reason := CanUserReviewApproval(approver, activeRules, approval, nodeMap); !allowed {
		return nil, nil, svcerr.NewServiceError(http.StatusForbidden, reason)
	}

	before := *approval

	affected, err := s.approvalRepo.TransitionStatus(ctx, id, "pending", "approving", map[string]interface{}{
		"updated_at": time.Now(),
	})
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "锁定审批单状态失败", err)
	}
	if affected == 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusConflict, "审批单正在处理或已被其他审核人处理")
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
			return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "Invalid repository creation details in approval")
		}
		group, groupErr := s.groupRepo.FindByID(ctx, approval.ManagedGroupID)
		if groupErr != nil || group.IsHidden {
			rollbackToPending()
			return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "Target managed group not found or hidden")
		}

		existingRepo, dupErr := s.managedRepo.FindByGroupAndName(ctx, approval.ManagedGroupID, approval.RepoName)
		if dupErr != nil && !errors.Is(dupErr, repositories.ErrNotFound) {
			rollbackToPending()
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "校验仓库重名失败", dupErr)
		}
		if dupErr == nil && existingRepo != nil {
			rollbackToPending()
			return nil, nil, existingRepoConflictError(group.FullPath, existingRepo)
		}

		if approval.ArchBindMode != "" && approval.ArchBindMode != "exempt" {
			var curBindings []models.ApprovalArchBindingItem
			if len(approval.ArchBindings) > 0 {
				if uErr := json.Unmarshal(approval.ArchBindings, &curBindings); uErr != nil {
					rollbackToPending()
					return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "架构绑定明细数据损坏")
				}
			}
			activeApps, actErr := s.approvalRepo.ListActiveByTypes(ctx, archBindOccupyingTypes)
			if actErr != nil {
				rollbackToPending()
				return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "复检在途架构占位失败", actErr)
			}
			if _, _, _, valErr := validateAndBuildRepoArchBinding(
				approval.ArchBindMode, curBindings, nodeMap, activeApps, approval.ID,
			); valErr != nil {
				rollbackToPending()
				return nil, nil, valErr
			}
		}

		remoteID, sshURL, httpURL, createErr := s.codehubClient.CreateRemoteRepo(ctx, approval.RepoName, group.FullPath, group.ID, approval.Tags, approval.Description)
		if createErr != nil {
			rollbackToPending()
			return nil, nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to create remote repository: %v", createErr), createErr)
		}

		projectIDStr := strconv.Itoa(int(remoteID))
		webhookRegistered := false
		if s.codehubClient != nil {
			if whErr := s.codehubClient.RegisterWebhook(ctx, projectIDStr, headers); whErr != nil {
				log.Printf("[ApproveManagedApproval] Warning: register webhook for repo %d failed: %v", remoteID, whErr)
				// RegisterWebhook 失败时兜底尝试更新仓设置（成功时内部已按需调用）
				if setErr := s.codehubClient.UpdateRepoSettings(ctx, projectIDStr, headers); setErr != nil {
					log.Printf("[ApproveManagedApproval] Warning: update repo settings for repo %d failed: %v", remoteID, setErr)
				}
			} else {
				webhookRegistered = true
			}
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

		syncToBench := approval.SyncToBench
		if approval.ArchBindMode != "exempt" {
			syncToBench = true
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
			WebhookRegistered: webhookRegistered,
			CreatedAt:         time.Now(),
		}

		if saveRepoErr := s.managedRepo.Create(ctx, &newRepo); saveRepoErr != nil {
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to save approved repo to database: %v", saveRepoErr), saveRepoErr)
		}

		approval.RepoID = &newRepo.ID
		approval.SyncToBench = syncToBench
		if updErr := s.approvalRepo.UpdateFields(ctx, approval.ID, map[string]interface{}{
			"repo_id":          newRepo.ID,
			"sync_to_bench":    syncToBench,
			"provision_status": "running",
			"updated_at":       time.Now(),
		}); updErr != nil {
			log.Printf("[ApproveManagedApproval] Warning: failed persisting repo_id for approval %d: %v", approval.ID, updErr)
		}

		if !syncToBench {
			approval.ProvisionStatus = "completed"
			approval.ProvisionError = ""
		} else {
			benchBinding, buildErr := buildBenchArchBindingFromApproval(approval)
			if buildErr != nil {
				approval.ProvisionStatus = "partial_failed"
				approval.ProvisionError = buildErr.Error()
			} else if s.benchClient == nil {
				approval.ProvisionStatus = "partial_failed"
				approval.ProvisionError = "CodeBench 同步客户端未初始化"
			} else {
				syncRes, syncErr := s.benchClient.SyncManagedRepoWithArchToBench(ctx, newRepo.ID, benchBinding, approverID)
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
		}

		// M5.3: 建仓后自动注入全局基线中的 safe 低风险合规项（不覆盖已成功的 Bench 同步 completed 状态，避免误触发 CanRetryProvision）
		if s.baselineInit != nil {
			initStatus, initErr := s.baselineInit.InitializeSafeBaselineForNewRepo(ctx, &newRepo, approverID)
			if initErr != nil {
				log.Printf("[ApproveManagedApproval] Warning: repo %d safe baseline init issue: %v", newRepo.ID, initErr)
				if approval.ProvisionStatus == "" {
					approval.ProvisionStatus = initStatus
				}
				warnMsg := "[合规初始化告警] " + initErr.Error()
				if approval.ProvisionError != "" {
					approval.ProvisionError += "; " + warnMsg
				} else {
					approval.ProvisionError = warnMsg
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
				if s.baselineInit != nil {
					if protErr := s.baselineInit.EnsureProtectedBranchTwoStep(ctx, projectIDStr, targetBranch); protErr != nil {
						log.Printf("[ApproveManagedApproval] Warning: two-step branch protection %s for repo %d failed: %v", targetBranch, repo.ID, protErr)
					}
				} else if protErr := s.codehubClient.ConfigureBranchProtection(ctx, projectIDStr, targetBranch); protErr != nil {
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
	} else if approval.Type == "arch_bind" {
		if approval.RepoID == nil || *approval.RepoID == 0 {
			rollbackToPending()
			return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "架构绑定申请缺少目标代码仓 ID")
		}
		repo, repoErr := s.managedRepo.FindByID(ctx, *approval.RepoID)
		if repoErr != nil {
			rollbackToPending()
			if errors.Is(repoErr, repositories.ErrNotFound) {
				return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "目标代码仓不存在")
			}
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询目标代码仓失败", repoErr)
		}
		if repo.IsArchived {
			rollbackToPending()
			return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "已归档代码仓不支持绑定架构模块")
		}

		existingBoundNodes := s.loadExistingBoundArchNodes(ctx, repo, nodeMap)
		beforeRepo := *repo
		var (
			benchBinding         *bench.BenchArchBindingInput
			repoUpdates          map[string]interface{}
			effectiveSyncToBench bool
		)
		benchIdx := loadBenchLinkageIndex(ctx, s.codeRepoRepo)
		matchedBench, _ := benchIdx.Match(*repo)
		isBenchManaged := IsBenchRepoManaged(matchedBench)

		if approval.ArchBindMode == "exempt" {
			if len(existingBoundNodes) > 0 {
				rollbackToPending()
				return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "该代码仓已绑定架构元素，无需执行豁免绑定")
			}
			if !hasAnyExemptTag(approval.Tags, s.effectiveExemptTags()) {
				rollbackToPending()
				return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("公共/工具/验证仓豁免绑定必须包含至少一个标准豁免标签（%s）", strings.Join(s.effectiveExemptTags(), ", ")))
			}
			mergedTags := mergeRepoTags(repo.Tags, approval.Tags)
			effectiveSyncToBench = approval.SyncToBench || isBenchManaged
			repoUpdates = map[string]interface{}{
				"tags": mergedTags,
			}
		} else {
			var curBindings []models.ApprovalArchBindingItem
			if len(approval.ArchBindings) > 0 {
				if uErr := json.Unmarshal(approval.ArchBindings, &curBindings); uErr != nil {
					rollbackToPending()
					return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "架构绑定明细数据损坏")
				}
			}
			activeApps, actErr := s.approvalRepo.ListActiveByTypes(ctx, archBindOccupyingTypes)
			if actErr != nil {
				rollbackToPending()
				return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "复检在途架构占位失败", actErr)
			}
			if _, _, _, valErr := validateAndBuildRepoArchBindingWithExisting(
				approval.ArchBindMode, curBindings, nodeMap, activeApps, approval.ID, existingBoundNodes,
			); valErr != nil {
				rollbackToPending()
				return nil, nil, valErr
			}

			var buildErr error
			benchBinding, buildErr = buildBenchArchBindingFromApproval(approval)
			if buildErr != nil {
				rollbackToPending()
				return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, buildErr.Error())
			}
			effectiveSyncToBench = true
			repoUpdates = map[string]interface{}{}
			if approval.SubsystemID != nil && *approval.SubsystemID > 0 {
				repoUpdates["subsystem_id"] = *approval.SubsystemID
			}
		}

		if repo.OwnerID == 0 && approval.OwnerID != nil && *approval.OwnerID > 0 {
			repoUpdates["owner_id"] = *approval.OwnerID
		}
		if (repo.DepartmentID == nil || *repo.DepartmentID == 0) && approval.DepartmentID != nil && *approval.DepartmentID > 0 {
			repoUpdates["department_id"] = *approval.DepartmentID
		}
		if len(repoUpdates) > 0 {
			if updRepoErr := s.managedRepo.UpdateFields(ctx, repo.ID, repoUpdates); updRepoErr != nil {
				rollbackToPending()
				return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "更新代码仓纳管与归属状态失败", updRepoErr)
			}
		}

		approval.SyncToBench = effectiveSyncToBench
		if updErr := s.approvalRepo.UpdateFields(ctx, approval.ID, map[string]interface{}{
			"sync_to_bench":    effectiveSyncToBench,
			"provision_status": "running",
			"updated_at":       time.Now(),
		}); updErr != nil {
			log.Printf("[ApproveManagedApproval] Warning: failed persisting provision_status for arch_bind approval %d: %v", approval.ID, updErr)
		}

		if !effectiveSyncToBench {
			approval.ProvisionStatus = "completed"
			approval.ProvisionError = ""
		} else if s.benchClient == nil {
			approval.ProvisionStatus = "partial_failed"
			approval.ProvisionError = "CodeBench 同步客户端未初始化"
		} else {
			syncRes, syncErr := s.benchClient.SyncManagedRepoWithArchToBench(ctx, repo.ID, benchBinding, approverID)
			if syncErr != nil {
				if syncRes != nil && syncRes.Action == "conflict" {
					rollbackUpdates := map[string]interface{}{
						"tags":              beforeRepo.Tags,
						"subsystem_id":      beforeRepo.SubsystemID,
						"owner_id":          beforeRepo.OwnerID,
						"department_id":     beforeRepo.DepartmentID,
						"bench_sync_status": beforeRepo.BenchSyncStatus,
						"bench_sync_error":  beforeRepo.BenchSyncError,
						"bench_synced_at":   beforeRepo.BenchSyncedAt,
					}
					if rbRepoErr := s.managedRepo.UpdateFields(ctx, repo.ID, rollbackUpdates); rbRepoErr != nil {
						log.Printf("[ApproveManagedApproval] Warning: failed rolling back repo %d fields after bench conflict: %v", repo.ID, rbRepoErr)
					}
					rollbackToPending()
					return nil, nil, svcerr.NewServiceError(http.StatusConflict, syncErr.Error())
				}
				log.Printf("[ApproveManagedApproval] Warning: arch_bind approval %d approved but failed pushing/binding to CodeBench for repo %d: %v", approval.ID, repo.ID, syncErr)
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
	} else if approval.Type == "archive" {
		if approval.RepoID == nil || *approval.RepoID == 0 {
			rollbackToPending()
			return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "归档审批单缺少目标代码仓 ID")
		}
		repo, repoErr := s.managedRepo.FindByID(ctx, *approval.RepoID)
		if repoErr != nil {
			rollbackToPending()
			if errors.Is(repoErr, repositories.ErrNotFound) {
				return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "目标代码仓不存在")
			}
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询目标代码仓失败", repoErr)
		}

		if updRepoErr := s.managedRepo.UpdateFields(ctx, repo.ID, map[string]interface{}{
			"is_archived": true,
			"is_active":   false,
			"is_hidden":   true,
		}); updRepoErr != nil {
			rollbackToPending()
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "更新仓库归档状态失败", updRepoErr)
		}

		var provWarnings []string
		if s.benchClient != nil {
			benchIdx := loadBenchLinkageIndex(ctx, s.codeRepoRepo)
			if br, _ := benchIdx.Match(*repo); IsBenchRepoManaged(br) {
				if _, syncErr := s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{repo.ID}, ""); syncErr != nil {
					log.Printf("[ApproveManagedApproval] Warning: repo %d archived locally but failed syncing to CodeBench: %v", repo.ID, syncErr)
					provWarnings = append(provWarnings, "CodeBench 同步告警: "+syncErr.Error())
				}
			}
		}
		if s.remoteArchiveEnabled() && s.codehubClient != nil {
			if remErr := s.codehubClient.ArchiveRemoteRepo(ctx, strconv.FormatUint(uint64(repo.ID), 10)); remErr != nil {
				log.Printf("[ApproveManagedApproval] Warning: repo %d remote CodeHub archive failed: %v", repo.ID, remErr)
				provWarnings = append(provWarnings, "CodeHub 远端归档失败: "+remErr.Error())
			}
		}

		if len(provWarnings) > 0 {
			approval.ProvisionStatus = "partial_failed"
			approval.ProvisionError = strings.Join(provWarnings, "; ")
		} else {
			approval.ProvisionStatus = "completed"
			approval.ProvisionError = ""
		}

		if s.notifier != nil {
			recipients := make([]uint, 0, 2)
			if repo.OwnerID > 0 {
				recipients = append(recipients, repo.OwnerID)
			}
			if approval.ApplicantID > 0 && approval.ApplicantID != repo.OwnerID {
				recipients = append(recipients, approval.ApplicantID)
			}
			for _, uid := range recipients {
				s.notifier.NotifyApprovalEvent(
					ctx,
					uid,
					models.NotificationCategoryRepoArchive,
					models.NotificationSeverityInfo,
					fmt.Sprintf("代码仓已审批归档：%s", repo.Name),
					fmt.Sprintf("代码仓「%s」归档审批单 #%d 已通过，仓库已设为软归档（非活跃且隐藏）。如需恢复可联系管理员在台账中发起恢复。", repo.Name, approval.ID),
					fmt.Sprintf("/managed-repos/hub?repo_id=%d", repo.ID),
					"managed_repository",
					strconv.FormatUint(uint64(repo.ID), 10),
				)
			}
		}
	}

	approval.Status = "approved"
	approval.ApproverID = &approverID
	approval.ApprovalComment = strings.TrimSpace(comment)
	approval.UpdatedAt = time.Now()

	if err := s.approvalRepo.Save(ctx, approval); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to update approval status", err)
	}

	if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); reloadErr == nil && reloaded != nil {
		reloaded.CanRetryProvision = (reloaded.Type == "repo_create" || reloaded.Type == "arch_bind" || reloaded.Type == "archive") && reloaded.ProvisionStatus == "partial_failed"
		return &before, reloaded, nil
	}
	return &before, approval, nil
}

// RetryProvision 对处于 partial_failed 的已通过建仓审批单跳过远程建仓，幂等重跑 CodeBench 同步与架构元素绑定
func (s *ApprovalService) RetryProvision(ctx context.Context, id uint, operatorID uint) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
	if operatorID == 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	user, err := s.userRepo.FindUserByID(ctx, operatorID)
	if err != nil {
		return nil, nil, svcerr.NewServiceError(http.StatusUnauthorized, "Operator user not found")
	}

	approval, err := s.approvalRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "Approval request not found")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query approval request", err)
	}
	if (approval.Type != "repo_create" && approval.Type != "arch_bind" && approval.Type != "archive") || approval.Status != "approved" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "仅已核准的新建代码仓、架构绑定或归档审批单支持重试同步与执行")
	}
	if approval.ProvisionStatus != "partial_failed" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "该审批单当前无需重试同步与绑定")
	}
	if approval.RepoID == nil || *approval.RepoID == 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "审批单缺少已建代码仓 ID，无法重试")
	}

	isAllowed := user.IsSuperAdmin() || user.HasRole("pipeline_admin")
	if !isAllowed {
		activeRules, rErr := s.reviewerRepo.ListActiveByUserID(ctx, operatorID)
		if rErr != nil {
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询审核权限失败", rErr)
		}
		nodeMap, _, nErr := s.loadArchNodeMap(ctx)
		if nErr != nil {
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "加载架构节点失败", nErr)
		}
		tempApp := *approval
		tempApp.Status = "pending"
		isAllowed = CanUserReview(user, activeRules, &tempApp, nodeMap)
	}
	if !isAllowed {
		return nil, nil, svcerr.NewServiceError(http.StatusForbidden, "仅管理员或对应作用域审核人可执行补偿重试")
	}

	before := *approval

	if approval.Type == "archive" {
		repo, repoErr := s.managedRepo.FindByID(ctx, *approval.RepoID)
		if repoErr != nil {
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询目标代码仓失败", repoErr)
		}
		if s.benchClient != nil {
			benchIdx := loadBenchLinkageIndex(ctx, s.codeRepoRepo)
			if br, _ := benchIdx.Match(*repo); IsBenchRepoManaged(br) {
				if _, syncErr := s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{repo.ID}, ""); syncErr != nil {
					if updErr := s.approvalRepo.UpdateFields(ctx, approval.ID, map[string]interface{}{
						"provision_status": "partial_failed",
						"provision_error":  "CodeBench 同步失败: " + syncErr.Error(),
						"updated_at":       time.Now(),
					}); updErr != nil {
						log.Printf("[RetryProvision] Warning: failed updating archive bench error for approval %d: %v", approval.ID, updErr)
					}
					return nil, nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("重试归档同步 CodeBench 失败: %v", syncErr), syncErr)
				}
			}
		}
		if s.remoteArchiveEnabled() && s.codehubClient != nil {
			if remErr := s.codehubClient.ArchiveRemoteRepo(ctx, strconv.FormatUint(uint64(repo.ID), 10)); remErr != nil {
				if updErr := s.approvalRepo.UpdateFields(ctx, approval.ID, map[string]interface{}{
					"provision_status": "partial_failed",
					"provision_error":  "CodeHub 远端归档失败: " + remErr.Error(),
					"updated_at":       time.Now(),
				}); updErr != nil {
					log.Printf("[RetryProvision] Warning: failed updating archive remote error for approval %d: %v", approval.ID, updErr)
				}
				return nil, nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("重试 CodeHub 远端归档失败: %v", remErr), remErr)
			}
		}
		approval.ProvisionStatus = "completed"
		approval.ProvisionError = ""
		approval.UpdatedAt = time.Now()
		if err := s.approvalRepo.Save(ctx, approval); err != nil {
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "保存归档重试结果失败", err)
		}
		if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); reloadErr == nil && reloaded != nil {
			return &before, reloaded, nil
		}
		return &before, approval, nil
	}

	benchBinding, buildErr := buildBenchArchBindingFromApproval(approval)
	if buildErr != nil {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, buildErr.Error())
	}
	if s.benchClient == nil {
		return nil, nil, svcerr.NewServiceError(http.StatusServiceUnavailable, "CodeBench 同步客户端未初始化")
	}

	if approval.Type == "arch_bind" {
		if approval.ArchBindMode == "exempt" && !approval.SyncToBench {
			approval.ProvisionStatus = "completed"
			approval.ProvisionError = ""
			approval.UpdatedAt = time.Now()
			if err := s.approvalRepo.Save(ctx, approval); err != nil {
				return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "保存重试结果失败", err)
			}
			if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); reloadErr == nil && reloaded != nil {
				return &before, reloaded, nil
			}
			return &before, approval, nil
		}
		if approval.ArchBindMode != "exempt" && approval.SubsystemID != nil && *approval.SubsystemID > 0 {
			if updErr := s.managedRepo.UpdateFields(ctx, *approval.RepoID, map[string]interface{}{
				"subsystem_id": *approval.SubsystemID,
			}); updErr != nil {
				return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "更新代码仓子系统归属失败", updErr)
			}
		}
	}

	syncRes, syncErr := s.benchClient.SyncManagedRepoWithArchToBench(ctx, *approval.RepoID, benchBinding, operatorID)
	if syncErr != nil {
		if updErr := s.approvalRepo.UpdateFields(ctx, approval.ID, map[string]interface{}{
			"provision_status": "partial_failed",
			"provision_error":  syncErr.Error(),
			"updated_at":       time.Now(),
		}); updErr != nil {
			log.Printf("[RetryProvision] Warning: failed updating provision_error for approval %d: %v", approval.ID, updErr)
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("重试同步与架构绑定失败: %v", syncErr), syncErr)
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
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "保存重试结果失败", err)
	}

	if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); reloadErr == nil && reloaded != nil {
		return &before, reloaded, nil
	}
	return &before, approval, nil
}

// Reject 独立审核人（或 super_admin 兜底）驳回审批单并返回变更前后快照
func (s *ApprovalService) Reject(ctx context.Context, id uint, approverID uint, comment string) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
	if approverID == 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	trimmedComment := strings.TrimSpace(comment)
	if trimmedComment == "" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "驳回时必须填写驳回理由说明")
	}

	approver, err := s.userRepo.FindUserByID(ctx, approverID)
	if err != nil {
		return nil, nil, svcerr.NewServiceError(http.StatusUnauthorized, "Approver user not found")
	}

	approval, err := s.approvalRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "Approval request not found")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query approval request", err)
	}
	if approval.Status != "pending" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("Approval request is already %s", approval.Status))
	}

	activeRules, err := s.reviewerRepo.ListActiveByUserID(ctx, approverID)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询审核人员配置失败", err)
	}
	nodeMap, _, err := s.loadArchNodeMap(ctx)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "加载架构元素字典失败", err)
	}
	if allowed, reason := CanUserReviewApproval(approver, activeRules, approval, nodeMap); !allowed {
		return nil, nil, svcerr.NewServiceError(http.StatusForbidden, reason)
	}

	before := *approval

	affected, err := s.approvalRepo.TransitionStatus(ctx, id, "pending", "rejected", map[string]interface{}{
		"approver_id":      approverID,
		"approval_comment": trimmedComment,
		"updated_at":       time.Now(),
	})
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to reject approval request", err)
	}
	if affected == 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusConflict, "审批单状态已变更，请刷新后重试")
	}

	if reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true); reloadErr == nil && reloaded != nil {
		return &before, reloaded, nil
	}
	approval.Status = "rejected"
	approval.ApproverID = &approverID
	approval.ApprovalComment = trimmedComment
	return &before, approval, nil
}

func splitTagTokens(rawTags string) []string {
	trimmed := strings.TrimSpace(rawTags)
	if trimmed == "" {
		return nil
	}
	var items []string
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			trimmed = strings.TrimSuffix(strings.TrimPrefix(trimmed, "["), "]")
			items = strings.FieldsFunc(trimmed, func(r rune) bool {
				return r == ',' || r == '，' || r == ';' || r == '；' || r == ' ' || r == '\t' || r == '\n'
			})
		}
	} else {
		items = strings.FieldsFunc(trimmed, func(r rune) bool {
			return r == ',' || r == '，' || r == ';' || r == '；' || r == ' ' || r == '\t' || r == '\n'
		})
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		clean := strings.TrimSpace(strings.Trim(it, "\"'`"))
		if clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func mergeRepoTags(existingRaw, incomingRaw string) string {
	seen := make(map[string]bool)
	merged := make([]string, 0)
	appendUnique := func(raw string) {
		for _, tok := range splitTagTokens(raw) {
			key := strings.ToLower(tok)
			if seen[key] {
				continue
			}
			seen[key] = true
			merged = append(merged, tok)
		}
	}
	appendUnique(existingRaw)
	appendUnique(incomingRaw)
	return strings.Join(merged, ", ")
}

func hasAnyExemptTag(rawTags string, exemptTags []string) bool {
	if len(exemptTags) == 0 {
		return false
	}
	tokens := splitTagTokens(rawTags)
	if len(tokens) == 0 {
		return false
	}
	allowed := make(map[string]bool, len(exemptTags))
	for _, t := range exemptTags {
		if c := strings.TrimSpace(t); c != "" {
			allowed[strings.ToLower(c)] = true
		}
	}
	for _, tok := range tokens {
		if allowed[strings.ToLower(tok)] {
			return true
		}
	}
	return false
}
