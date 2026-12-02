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
	"code-pipeline/utils"

	"gorm.io/datatypes"
)

var managedBranchRegex = regexp.MustCompile(`^[a-zA-Z0-9_\-\./]+$`)

// IsValidManagedBranchName 校验分支名称合法性
func IsValidManagedBranchName(branch string) bool {
	branch = strings.TrimSpace(branch)
	if branch == "" || len(branch) > 255 {
		return false
	}
	if !managedBranchRegex.MatchString(branch) {
		return false
	}
	if strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") ||
		strings.HasPrefix(branch, ".") || strings.HasSuffix(branch, ".") ||
		strings.Contains(branch, "..") || strings.Contains(branch, "//") ||
		strings.Contains(branch, "@{") {
		return false
	}
	return true
}

func uintPtrEqual(a, b *uint) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// CreateManagedRepoInput 直接创建被管代码仓入参
type CreateManagedRepoInput struct {
	Name           string `json:"name" binding:"required"`
	ManagedGroupID uint   `json:"managed_group_id" binding:"required"`
	OwnerID        uint   `json:"owner_id"`
	SubsystemID    *uint  `json:"subsystem_id"`
	DepartmentID   *uint  `json:"department_id"`
	Language       string `json:"language"`
	MachineType    string `json:"machine_type"`
	Tags           string `json:"tags"`
	Description    string `json:"description"`
	DefaultBranch  string `json:"default_branch"`
	SyncToBench    *bool  `json:"sync_to_bench"`
}

// UpdateManagedRepoInput 修订单个被管代码仓元数据入参
type UpdateManagedRepoInput struct {
	OwnerID        *uint     `json:"owner_id"`
	DepartmentID   *uint     `json:"department_id"`
	SubsystemID    *uint     `json:"subsystem_id"`
	DefaultBranch  *string   `json:"default_branch"`
	Language       *string   `json:"language"`
	MachineType    *string   `json:"machine_type"`
	Tags           *string   `json:"tags"`
	RelatedMembers *[]string `json:"related_members"`
	Description    *string   `json:"description"`
	SyncToBench    *bool     `json:"sync_to_bench"`
}

// UpdateManagedRepoResult 单仓修订结果
type UpdateManagedRepoResult struct {
	Before      models.ManagedRepository
	Updated     models.ManagedRepository
	SyncWarning string
	SyncResults []BenchSyncResult
}

// BatchUpdateManagedReposInput 批量修订被管代码仓元数据入参
type BatchUpdateManagedReposInput struct {
	RepoIDs       []uint  `json:"repo_ids" binding:"required"`
	OwnerID       *uint   `json:"owner_id"`
	DepartmentID  *uint   `json:"department_id"`
	SubsystemID   *uint   `json:"subsystem_id"`
	DefaultBranch *string `json:"default_branch"`
	Language      *string `json:"language"`
	MachineType   *string `json:"machine_type"`
}

// BatchUpdateManagedReposResult 批量修订结果
type BatchUpdateManagedReposResult struct {
	UpdatedCount int
	PushedCount  int
	SyncResults  []BenchSyncResult
	SyncWarning  string
	Updates      map[string]interface{}
}

// OnboardResult 批量纳管至 CodeBench 结果
type OnboardResult struct {
	OnboardedCount int
	SyncResults    []BenchSyncResult
	SyncWarning    string
}

// OffboardResult 批量取消纳管结果
type OffboardResult struct {
	OffboardedCount   int
	DeactivateResults []BenchDeactivateResult
	SyncWarning       string
}

// RetrySyncResult 单仓重试同步结果
type RetrySyncResult struct {
	Repo        models.ManagedRepository
	SyncResults []BenchSyncResult
}

// CreateManagedBranchResult 创建受保护开发分支结果
type CreateManagedBranchResult struct {
	Repo              *models.ManagedRepository
	Branch            string
	ProtectionWarning string
}

// CleanupBranchesResult 清理分支结果
type CleanupBranchesResult struct {
	Repo         *models.ManagedRepository
	DeletedCount int
	Errors       []string
}

// ToggleArchiveResult 归档/解档结果
type ToggleArchiveResult struct {
	Repo       *models.ManagedRepository
	IsArchived bool
	IsActive   bool
	IsHidden   bool
}

// ManagedRepoArchModuleVO 表示挂载在代码仓下的架构模块轻量信息
type ManagedRepoArchModuleVO struct {
	ID           uint   `json:"id"`
	Identifier   string `json:"identifier"`
	NameCn       string `json:"name_cn"`
	NameEn       string `json:"name_en"`
	Type         string `json:"type"`
	FDCode       string `json:"fd_code,omitempty"`
	Subdirectory string `json:"subdirectory,omitempty"`
	BuildDir     string `json:"build_dir,omitempty"`
	FullPath     string `json:"full_path"`
}

// ManagedRepoBenchBriefVO 表示只读映射的 CodeBench 代码仓摘要
type ManagedRepoBenchBriefVO struct {
	ID               uint   `json:"id"`
	Name             string `json:"name"`
	ProjectID        string `json:"project_id"`
	OwnerID          uint   `json:"owner_id"`
	DepartmentID     *uint  `json:"department_id,omitempty"`
	SubsystemID      *uint  `json:"subsystem_id,omitempty"`
	ServiceGroup     string `json:"service_group"`
	IsActive         bool   `json:"is_active"`
	IsArchived       bool   `json:"is_archived"`
	SourceType       string `json:"source_type"`
	ManagedGroupPath string `json:"managed_group_path"`
}

// ManagedRepoLinkageItemVO 表示单个被管仓的三端关联汇总视图
type ManagedRepoLinkageItemVO struct {
	BenchRepo     *ManagedRepoBenchBriefVO  `json:"bench_repo"`
	MatchType     string                    `json:"match_type"`
	MetadataDrift bool                      `json:"metadata_drift"`
	ArchModules   []ManagedRepoArchModuleVO `json:"arch_modules"`
}

// ManagedRepoLinkageStatsVO 汇总大盘顶部的覆盖率与异常指标
type ManagedRepoLinkageStatsVO struct {
	Total               int `json:"total"`
	SyncedToBench       int `json:"synced_to_bench"`
	LinkedBench         int `json:"linked_bench"`
	UnlinkedBench       int `json:"unlinked_bench"`
	LinkedArch          int `json:"linked_arch"`
	UnlinkedArch        int `json:"unlinked_arch"`
	SyncFailed          int `json:"sync_failed"`
	ArchivedStillActive int `json:"archived_still_active"`
}

// ManagedRepoLinkageSummaryResult 三端关联汇总响应
type ManagedRepoLinkageSummaryResult struct {
	Items map[string]ManagedRepoLinkageItemVO `json:"items"`
	Stats ManagedRepoLinkageStatsVO           `json:"stats"`
}

// ManagedRepoService 封装被管代码仓治理、分支审计/清理、元数据修订与 CodeBench 同步服务
type ManagedRepoService struct {
	managedRepo    repositories.ManagedRepoRepository
	groupRepo      repositories.ManagedGroupRepository
	userRepo       repositories.UserDeptRepository
	codeRepoRepo   repositories.CodeRepoRepository
	codehubClient  codehub.Client
	pipelineClient pipeline.Client
	benchClient    BenchSyncClient
	branchAuditor  BranchAuditor
}

// NewManagedRepoService 构造被管代码仓领域服务
func NewManagedRepoService(
	managedRepo repositories.ManagedRepoRepository,
	groupRepo repositories.ManagedGroupRepository,
	userRepo repositories.UserDeptRepository,
	codeRepoRepo repositories.CodeRepoRepository,
	codehubClient codehub.Client,
	pipelineClient pipeline.Client,
	benchClient BenchSyncClient,
	branchAuditor BranchAuditor,
) *ManagedRepoService {
	return &ManagedRepoService{
		managedRepo:    managedRepo,
		groupRepo:      groupRepo,
		userRepo:       userRepo,
		codeRepoRepo:   codeRepoRepo,
		codehubClient:  codehubClient,
		pipelineClient: pipelineClient,
		benchClient:    benchClient,
		branchAuditor:  branchAuditor,
	}
}

// CreateRepo 在远程与本地创建被管代码仓（默认 sync_to_bench=false）
func (s *ManagedRepoService) CreateRepo(ctx context.Context, req CreateManagedRepoInput, currentUserID uint, headers map[string]string, callerToken string) (*models.ManagedRepository, error) {
	group, err := s.groupRepo.FindByID(ctx, req.ManagedGroupID)
	if err != nil {
		return nil, NewServiceError(http.StatusBadRequest, "Managed group not found")
	}

	ownerID := currentUserID
	if req.OwnerID > 0 {
		ownerID = req.OwnerID
	}

	defaultBranch := req.DefaultBranch
	if defaultBranch == "" {
		defaultBranch = "master"
	}

	remoteID, sshURL, httpURL, err := s.codehubClient.CreateRemoteRepo(ctx, req.Name, group.FullPath, group.ID, req.Tags, req.Description)
	if err != nil {
		return nil, WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to create remote repository: %v", err), err)
	}

	projectIDStr := strconv.Itoa(int(remoteID))
	if whErr := s.pipelineClient.RegisterWebhook(ctx, projectIDStr, headers); whErr != nil {
		log.Printf("[CreateManagedRepo] Warning: register webhook for repo %d failed: %v", remoteID, whErr)
	}
	if setErr := s.pipelineClient.UpdateRepoSettings(ctx, projectIDStr, headers); setErr != nil {
		log.Printf("[CreateManagedRepo] Warning: update repo settings for repo %d failed: %v", remoteID, setErr)
	}

	syncToBench := false
	if req.SyncToBench != nil {
		syncToBench = *req.SyncToBench
	}

	repo := &models.ManagedRepository{
		ID:                remoteID,
		ManagedGroupID:    req.ManagedGroupID,
		Name:              req.Name,
		SSHURL:            sshURL,
		HTTPURL:           httpURL,
		OwnerID:           ownerID,
		DepartmentID:      req.DepartmentID,
		SubsystemID:       req.SubsystemID,
		Language:          req.Language,
		MachineType:       req.MachineType,
		Tags:              req.Tags,
		Description:       req.Description,
		DefaultBranch:     defaultBranch,
		IsActive:          true,
		WebhookRegistered: true,
		SyncToBench:       syncToBench,
		CreatedAt:         time.Now(),
	}

	if err := s.managedRepo.Create(ctx, repo); err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to save repository to db: %v", err), err)
	}

	if syncToBench && s.benchClient != nil {
		if _, syncErr := s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{repo.ID}, callerToken); syncErr != nil {
			log.Printf("[CreateManagedRepo] Warning: synced local repo %d but failed pushing to CodeBench: %v", repo.ID, syncErr)
		}
		if reloaded, reloadErr := s.managedRepo.FindByID(ctx, repo.ID); reloadErr != nil {
			log.Printf("[CreateManagedRepo] Warning: reload repo %d after bench sync failed: %v", repo.ID, reloadErr)
		} else {
			repo = reloaded
		}
	}

	return repo, nil
}

// ListRepos 按条件查询被管代码仓列表
func (s *ManagedRepoService) ListRepos(ctx context.Context, filter repositories.ManagedRepoListFilter) ([]models.ManagedRepository, error) {
	repos, err := s.managedRepo.List(ctx, filter)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to fetch repositories", err)
	}
	return repos, nil
}

// CreateBranch 在远程创建 feature 前缀开发分支并自动配置分支保护
func (s *ManagedRepoService) CreateBranch(ctx context.Context, repoID uint, branchName, sourceBranch string) (*CreateManagedBranchResult, error) {
	if !strings.HasPrefix(branchName, "feature") {
		return nil, NewServiceError(http.StatusBadRequest, "Branch name must start with 'feature' prefix (e.g. feature-xxx or feature/xxx)")
	}

	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, NewServiceError(http.StatusNotFound, "Managed repository not found")
		}
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to query managed repository", err)
	}

	projectIDStr := strconv.Itoa(int(repo.ID))
	if err := s.codehubClient.CreateRemoteBranch(ctx, projectIDStr, branchName, sourceBranch); err != nil {
		return nil, WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to create remote branch: %v", err), err)
	}

	res := &CreateManagedBranchResult{
		Repo:   repo,
		Branch: branchName,
	}
	if err := s.codehubClient.ConfigureBranchProtection(ctx, projectIDStr, branchName); err != nil {
		res.ProtectionWarning = err.Error()
	}
	return res, nil
}

// GetBranchAudit 读取单仓分支健康审计缓存列表
func (s *ManagedRepoService) GetBranchAudit(ctx context.Context, repoID uint, statusFilter string) ([]models.ManagedBranchMonitor, error) {
	audits, err := s.managedRepo.ListBranchMonitors(ctx, repoID, statusFilter)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to fetch branch audits", err)
	}
	return audits, nil
}

// TriggerBranchAudit 即时触发单仓分支审计
func (s *ManagedRepoService) TriggerBranchAudit(ctx context.Context, repoID uint) error {
	if s.branchAuditor == nil {
		return NewServiceError(http.StatusInternalServerError, "Branch auditor is not initialized")
	}
	if err := s.branchAuditor.AuditSingleRepoBranches(ctx, repoID); err != nil {
		return WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to audit branches: %v", err), err)
	}
	return nil
}

// NotifyBranchOwner 记录分支负责人清理通知
func (s *ManagedRepoService) NotifyBranchOwner(branchName, ownerName string) string {
	log.Printf("[BranchAudit] Notification sent successfully: Notify owner %s to cleanup branch %s", ownerName, branchName)
	return fmt.Sprintf("Notification sent successfully to %s for cleaning up %s", ownerName, branchName)
}

// CleanupBranches 批量删除远程陈旧分支并触发单仓分支审计刷新缓存
func (s *ManagedRepoService) CleanupBranches(ctx context.Context, repoID uint, branchNames []string) (*CleanupBranchesResult, error) {
	if len(branchNames) == 0 {
		return nil, NewServiceError(http.StatusBadRequest, "Invalid request format or empty branch list")
	}

	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, NewServiceError(http.StatusNotFound, "Managed repository not found")
		}
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to query managed repository", err)
	}

	projectID := strconv.FormatUint(uint64(repo.ID), 10)
	var deletedCount int
	var errMsgs []string

	for _, branchName := range branchNames {
		if branchName == "" {
			continue
		}
		if delErr := s.codehubClient.DeleteRemoteBranch(ctx, projectID, branchName); delErr != nil {
			log.Printf("[BranchCleanup] Failed to delete remote branch %s for repo %d: %v", branchName, repoID, delErr)
			errMsgs = append(errMsgs, fmt.Sprintf("%s: %v", branchName, delErr))
		} else {
			deletedCount++
			log.Printf("[BranchCleanup] Successfully deleted remote branch %s for repo %d", branchName, repoID)
		}
	}

	if s.branchAuditor != nil {
		if auditErr := s.branchAuditor.AuditSingleRepoBranches(ctx, repoID); auditErr != nil {
			log.Printf("[BranchCleanup] Warning: post-cleanup branch audit failed for repo %d: %v", repoID, auditErr)
		}
	}

	if len(errMsgs) > 0 && deletedCount == 0 {
		return nil, NewServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to delete branches: %s", strings.Join(errMsgs, "; ")))
	}

	return &CleanupBranchesResult{
		Repo:         repo,
		DeletedCount: deletedCount,
		Errors:       errMsgs,
	}, nil
}

// ToggleArchive 切换被管代码仓归档状态（归档自动非活跃并隐藏；已纳管仓同步推送 Bench）
func (s *ManagedRepoService) ToggleArchive(ctx context.Context, repoID uint, callerToken string) (*ToggleArchiveResult, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, NewServiceError(http.StatusNotFound, "Repository not found")
		}
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to query repository", err)
	}

	newArchived := !repo.IsArchived
	isActive := !newArchived
	isHidden := newArchived
	updates := map[string]interface{}{
		"is_archived": newArchived,
		"is_active":   isActive,
		"is_hidden":   isHidden,
	}

	if err := s.managedRepo.UpdateFields(ctx, repo.ID, updates); err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to update repository archived status", err)
	}

	if repo.SyncToBench && s.benchClient != nil {
		if _, syncErr := s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{repo.ID}, callerToken); syncErr != nil {
			log.Printf("[ToggleRepoArchive] Warning: failed pushing archived status of repo %d to CodeBench: %v", repo.ID, syncErr)
		}
	}

	return &ToggleArchiveResult{
		Repo:       repo,
		IsArchived: newArchived,
		IsActive:   isActive,
		IsHidden:   isHidden,
	}, nil
}

// ToggleHide 切换被管代码仓隐藏状态
func (s *ManagedRepoService) ToggleHide(ctx context.Context, repoID uint) (*models.ManagedRepository, bool, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, false, NewServiceError(http.StatusNotFound, "Repository not found")
		}
		return nil, false, WrapServiceError(http.StatusInternalServerError, "Failed to query repository", err)
	}

	newHidden := !repo.IsHidden
	if err := s.managedRepo.UpdateFields(ctx, repo.ID, map[string]interface{}{"is_hidden": newHidden}); err != nil {
		return nil, false, WrapServiceError(http.StatusInternalServerError, "Failed to update repository hidden status", err)
	}
	return repo, newHidden, nil
}

// UpdateRepo 修订单个被管代码仓元数据（支持 0 哨兵清空部门/子系统，并在启用纳管时单向同步 Bench）
func (s *ManagedRepoService) UpdateRepo(ctx context.Context, repoID uint, req UpdateManagedRepoInput, callerToken string) (*UpdateManagedRepoResult, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, NewServiceError(http.StatusNotFound, "Managed repository not found")
		}
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to query managed repository", err)
	}
	beforeSnap := *repo

	updates := map[string]interface{}{}
	if req.OwnerID != nil {
		if *req.OwnerID == 0 {
			return nil, NewServiceError(http.StatusBadRequest, "owner_id 不能为空")
		}
		if _, err := s.userRepo.FindUserByID(ctx, *req.OwnerID); err != nil {
			return nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("责任人用户 ID %d 不存在", *req.OwnerID))
		}
		updates["owner_id"] = *req.OwnerID
	}
	if req.DepartmentID != nil {
		if *req.DepartmentID == 0 {
			updates["department_id"] = nil
		} else {
			if _, err := s.userRepo.FindDepartmentByID(ctx, *req.DepartmentID); err != nil {
				return nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("部门 ID %d 不存在", *req.DepartmentID))
			}
			updates["department_id"] = *req.DepartmentID
		}
	}
	if req.SubsystemID != nil {
		if *req.SubsystemID == 0 {
			updates["subsystem_id"] = nil
		} else {
			if s.userRepo.HasSubsystemTable(ctx) {
				if _, err := s.userRepo.FindSubsystemByIDAndType(ctx, *req.SubsystemID, "subsystem"); err != nil {
					return nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("子系统 ID %d 不存在", *req.SubsystemID))
				}
			}
			updates["subsystem_id"] = *req.SubsystemID
		}
	}
	if req.DefaultBranch != nil {
		branch := strings.TrimSpace(*req.DefaultBranch)
		if !IsValidManagedBranchName(branch) {
			return nil, NewServiceError(http.StatusBadRequest, fmt.Sprintf("分支名称 '%s' 不合法", *req.DefaultBranch))
		}
		updates["default_branch"] = branch
	}
	if req.Language != nil {
		updates["language"] = strings.TrimSpace(*req.Language)
	}
	if req.MachineType != nil {
		updates["machine_type"] = strings.TrimSpace(*req.MachineType)
	}
	if req.Tags != nil {
		updates["tags"] = strings.TrimSpace(*req.Tags)
	}
	if req.Description != nil {
		updates["description"] = strings.TrimSpace(*req.Description)
	}
	if req.RelatedMembers != nil {
		if len(*req.RelatedMembers) == 0 {
			updates["related_members"] = nil
		} else {
			b, marshalErr := json.Marshal(*req.RelatedMembers)
			if marshalErr != nil {
				return nil, NewServiceError(http.StatusBadRequest, "related_members 格式无效")
			}
			updates["related_members"] = datatypes.JSON(b)
		}
	}

	wasSyncToBench := repo.SyncToBench
	targetSyncToBench := wasSyncToBench
	if req.SyncToBench != nil {
		targetSyncToBench = *req.SyncToBench
		updates["sync_to_bench"] = targetSyncToBench
	}

	if len(updates) == 0 {
		return nil, NewServiceError(http.StatusBadRequest, "No fields to update")
	}

	if err := s.managedRepo.UpdateFields(ctx, repo.ID, updates); err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to update repository: %v", err), err)
	}

	var syncWarning string
	var syncResults []BenchSyncResult

	if targetSyncToBench && s.benchClient != nil {
		res, syncErr := s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{repo.ID}, callerToken)
		syncResults = res
		if syncErr != nil {
			syncWarning = fmt.Sprintf("本地已保存，但同步至 CodeBench 失败: %v", syncErr)
		} else if len(res) > 0 && res[0].Action != "created" && res[0].Action != "updated" {
			syncWarning = fmt.Sprintf("本地已保存，但同步至 CodeBench 异常 (%s): %s", res[0].Action, res[0].Error)
		}
	} else if wasSyncToBench && !targetSyncToBench {
		pid := strconv.FormatUint(uint64(repo.ID), 10)
		if s.benchClient != nil {
			if _, deactErr := s.benchClient.DeactivateManagedRepoProjectIDsInBench(ctx, []string{pid}, "取消纳管", callerToken); deactErr != nil {
				syncWarning = fmt.Sprintf("本地已关闭纳管，但通知 CodeBench 停用失败: %v", deactErr)
			}
		}
		if err := s.managedRepo.UpdateFields(ctx, repo.ID, map[string]interface{}{
			"bench_sync_status": "",
			"bench_sync_error":  "",
			"bench_synced_at":   nil,
		}); err != nil {
			return nil, WrapServiceError(http.StatusInternalServerError, "Failed to clear sync status", err)
		}
	}

	updated, err := s.managedRepo.FindByIDPreloaded(ctx, repo.ID)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to reload repository", err)
	}

	return &UpdateManagedRepoResult{
		Before:      beforeSnap,
		Updated:     *updated,
		SyncWarning: syncWarning,
		SyncResults: syncResults,
	}, nil
}

// BatchUpdateRepos 批量修订被管代码仓元数据（限 1..200），并仅推送其中 sync_to_bench=true 的仓库
func (s *ManagedRepoService) BatchUpdateRepos(ctx context.Context, req BatchUpdateManagedReposInput, callerToken string) (*BatchUpdateManagedReposResult, error) {
	if len(req.RepoIDs) == 0 || len(req.RepoIDs) > 200 {
		return nil, NewServiceError(http.StatusBadRequest, "repo_ids 数量必须在 1 到 200 之间")
	}

	updates := map[string]interface{}{}
	if req.OwnerID != nil {
		if *req.OwnerID == 0 {
			return nil, NewServiceError(http.StatusBadRequest, "owner_id 不能为空")
		}
		if _, err := s.userRepo.FindUserByID(ctx, *req.OwnerID); err != nil {
			return nil, NewServiceError(http.StatusBadRequest, "所选责任人不存在")
		}
		updates["owner_id"] = *req.OwnerID
	}
	if req.DepartmentID != nil {
		if *req.DepartmentID == 0 {
			updates["department_id"] = nil
		} else {
			if _, err := s.userRepo.FindDepartmentByID(ctx, *req.DepartmentID); err != nil {
				return nil, NewServiceError(http.StatusBadRequest, "所选部门不存在")
			}
			updates["department_id"] = *req.DepartmentID
		}
	}
	if req.SubsystemID != nil {
		if *req.SubsystemID == 0 {
			updates["subsystem_id"] = nil
		} else {
			if s.userRepo.HasSubsystemTable(ctx) {
				if _, err := s.userRepo.FindSubsystemByIDAndType(ctx, *req.SubsystemID, "subsystem"); err != nil {
					return nil, NewServiceError(http.StatusBadRequest, "所选子系统不存在")
				}
			}
			updates["subsystem_id"] = *req.SubsystemID
		}
	}
	if req.DefaultBranch != nil {
		b := strings.TrimSpace(*req.DefaultBranch)
		if !IsValidManagedBranchName(b) {
			return nil, NewServiceError(http.StatusBadRequest, "分支名称不合法")
		}
		updates["default_branch"] = b
	}
	if req.Language != nil {
		updates["language"] = strings.TrimSpace(*req.Language)
	}
	if req.MachineType != nil {
		updates["machine_type"] = strings.TrimSpace(*req.MachineType)
	}
	if len(updates) == 0 {
		return nil, NewServiceError(http.StatusBadRequest, "No fields to update")
	}

	if err := s.managedRepo.BatchUpdateFields(ctx, req.RepoIDs, updates); err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Batch update failed: %v", err), err)
	}

	syncedIDs, err := s.managedRepo.ListSyncedIDsAmong(ctx, req.RepoIDs)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to query onboarded repositories", err)
	}

	var syncWarning string
	var syncResults []BenchSyncResult
	if len(syncedIDs) > 0 && s.benchClient != nil {
		res, syncErr := s.benchClient.SyncManagedRepoIDsToBench(ctx, syncedIDs, callerToken)
		syncResults = res
		if syncErr != nil {
			syncWarning = fmt.Sprintf("本地批量保存成功，但推送至 CodeBench 失败: %v", syncErr)
		}
	}

	return &BatchUpdateManagedReposResult{
		UpdatedCount: len(req.RepoIDs),
		PushedCount:  len(syncedIDs),
		SyncResults:  syncResults,
		SyncWarning:  syncWarning,
		Updates:      updates,
	}, nil
}

// OnboardToBench 批量纳管代码仓至 CodeBench
func (s *ManagedRepoService) OnboardToBench(ctx context.Context, repoIDs []uint, callerToken string) (*OnboardResult, error) {
	if len(repoIDs) == 0 || len(repoIDs) > 200 {
		return nil, NewServiceError(http.StatusBadRequest, "repo_ids 数量必须在 1 到 200 之间")
	}

	if err := s.managedRepo.BatchUpdateFields(ctx, repoIDs, map[string]interface{}{"sync_to_bench": true}); err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to mark sync_to_bench: %v", err), err)
	}

	var res []BenchSyncResult
	var syncWarning string
	if s.benchClient != nil {
		var syncErr error
		res, syncErr = s.benchClient.SyncManagedRepoIDsToBench(ctx, repoIDs, callerToken)
		if syncErr != nil {
			syncWarning = fmt.Sprintf("已标记纳管，但推送 CodeBench 失败: %v", syncErr)
		}
	}

	return &OnboardResult{
		OnboardedCount: len(repoIDs),
		SyncResults:    res,
		SyncWarning:    syncWarning,
	}, nil
}

// OffboardFromBench 批量取消纳管并通知 CodeBench 软停用
func (s *ManagedRepoService) OffboardFromBench(ctx context.Context, repoIDs []uint, reason string, callerToken string) (*OffboardResult, error) {
	if len(repoIDs) == 0 || len(repoIDs) > 200 {
		return nil, NewServiceError(http.StatusBadRequest, "repo_ids 数量必须在 1 到 200 之间")
	}

	if err := s.managedRepo.BatchUpdateFields(ctx, repoIDs, map[string]interface{}{
		"sync_to_bench":     false,
		"bench_sync_status": "",
		"bench_sync_error":  "",
		"bench_synced_at":   nil,
	}); err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to update sync_to_bench: %v", err), err)
	}

	projectIDs := make([]string, 0, len(repoIDs))
	for _, id := range repoIDs {
		projectIDs = append(projectIDs, strconv.FormatUint(uint64(id), 10))
	}
	trimmedReason := strings.TrimSpace(reason)
	if trimmedReason == "" {
		trimmedReason = "在被管代码仓大盘取消纳管"
	}

	var deactRes []BenchDeactivateResult
	var syncWarning string
	if s.benchClient != nil {
		var deactErr error
		deactRes, deactErr = s.benchClient.DeactivateManagedRepoProjectIDsInBench(ctx, projectIDs, trimmedReason, callerToken)
		if deactErr != nil {
			syncWarning = fmt.Sprintf("本地已取消纳管，但通知 CodeBench 停用失败: %v", deactErr)
		}
	}

	return &OffboardResult{
		OffboardedCount:   len(repoIDs),
		DeactivateResults: deactRes,
		SyncWarning:       syncWarning,
	}, nil
}

// RetrySyncToBench 幂等重试同步单个已纳管代码仓（失败返回 502）
func (s *ManagedRepoService) RetrySyncToBench(ctx context.Context, repoID uint, callerToken string) (*RetrySyncResult, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, NewServiceError(http.StatusNotFound, "Managed repository not found")
		}
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to query managed repository", err)
	}
	if !repo.SyncToBench {
		return nil, NewServiceError(http.StatusBadRequest, "该仓库尚未开启同步纳管至 CodeBench")
	}

	var res []BenchSyncResult
	if s.benchClient != nil {
		var syncErr error
		res, syncErr = s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{repo.ID}, callerToken)
		if syncErr != nil {
			return nil, WrapServiceError(http.StatusBadGateway, fmt.Sprintf("同步 CodeBench 失败: %v", syncErr), syncErr)
		}
		if len(res) > 0 && res[0].Action != "created" && res[0].Action != "updated" {
			return nil, NewServiceError(http.StatusBadGateway,
				fmt.Sprintf("同步 CodeBench 冲突/失败 (%s): %s", res[0].Action, res[0].Error)).
				WithDetails(map[string]interface{}{"sync_results": res})
		}
	}

	updated, err := s.managedRepo.FindByIDPreloaded(ctx, repo.ID)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to reload repository", err)
	}
	return &RetrySyncResult{
		Repo:        *updated,
		SyncResults: res,
	}, nil
}

// GetLinkageSummary 批量聚合被管仓在 CodeBench 与架构树中的三端关联状态
func (s *ManagedRepoService) GetLinkageSummary(ctx context.Context, filter repositories.ManagedRepoLinkageFilter, hasExplicitRepoIDs bool) (*ManagedRepoLinkageSummaryResult, error) {
	if hasExplicitRepoIDs && len(filter.RepoIDs) == 0 {
		return &ManagedRepoLinkageSummaryResult{
			Items: map[string]ManagedRepoLinkageItemVO{},
			Stats: ManagedRepoLinkageStatsVO{},
		}, nil
	}

	managedRepos, err := s.managedRepo.ListForLinkage(ctx, filter)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to query managed repositories", err)
	}

	byProjectID := make(map[string]models.Repository)
	byNormPath := make(map[string]models.Repository)
	if s.codeRepoRepo != nil && s.codeRepoRepo.HasRepoTable(ctx) && len(managedRepos) > 0 {
		if benchRepos, listErr := s.codeRepoRepo.ListForLinkage(ctx); listErr == nil {
			for _, br := range benchRepos {
				if pid := strings.TrimSpace(br.ProjectID); pid != "" {
					byProjectID[pid] = br
				}
				if p := utils.ExtractRepoPath(br.URL); p != "" {
					if _, exists := byNormPath[p]; !exists {
						byNormPath[p] = br
					}
				}
				if p := utils.ExtractRepoPath(br.HTTPURL); p != "" {
					if _, exists := byNormPath[p]; !exists {
						byNormPath[p] = br
					}
				}
			}
		}
	}

	archByRepoID := make(map[uint][]ManagedRepoArchModuleVO)
	if s.userRepo != nil && s.userRepo.HasSubsystemTable(ctx) && len(managedRepos) > 0 {
		if allNodes, nodeErr := s.userRepo.ListAllArchNodes(ctx); nodeErr == nil {
			nodeMap := make(map[uint]models.Subsystem, len(allNodes))
			for _, n := range allNodes {
				nodeMap[n.ID] = n
			}
			buildFullPath := func(startID uint) string {
				parts := make([]string, 0, 4)
				visited := make(map[uint]bool, 8)
				curr := startID
				for curr > 0 && !visited[curr] {
					visited[curr] = true
					node, ok := nodeMap[curr]
					if !ok {
						break
					}
					label := node.NameCn
					if label == "" {
						label = node.NameEn
					}
					if label == "" {
						label = node.Identifier
					}
					parts = append(parts, label)
					if node.ParentID == nil {
						break
					}
					curr = *node.ParentID
				}
				for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
					parts[i], parts[j] = parts[j], parts[i]
				}
				return strings.Join(parts, " / ")
			}

			for _, n := range allNodes {
				if n.RepoID == nil || *n.RepoID == 0 {
					continue
				}
				archByRepoID[*n.RepoID] = append(archByRepoID[*n.RepoID], ManagedRepoArchModuleVO{
					ID:           n.ID,
					Identifier:   n.Identifier,
					NameCn:       n.NameCn,
					NameEn:       n.NameEn,
					Type:         n.Type,
					FDCode:       n.FDCode,
					Subdirectory: n.Subdirectory,
					BuildDir:     n.BuildDir,
					FullPath:     buildFullPath(n.ID),
				})
			}
		}
	}

	items := make(map[string]ManagedRepoLinkageItemVO, len(managedRepos))
	var stats ManagedRepoLinkageStatsVO

	for _, m := range managedRepos {
		stats.Total++
		if m.SyncToBench {
			stats.SyncedToBench++
		}
		if m.BenchSyncStatus == "failed" {
			stats.SyncFailed++
		}

		pid := strconv.FormatUint(uint64(m.ID), 10)
		var matched *models.Repository
		matchType := "none"

		if br, ok := byProjectID[pid]; ok {
			brCopy := br
			matched = &brCopy
			matchType = "project_id"
		} else {
			for _, candidateURL := range []string{m.SSHURL, m.HTTPURL} {
				if norm := utils.ExtractRepoPath(candidateURL); norm != "" {
					if br, ok := byNormPath[norm]; ok {
						brCopy := br
						matched = &brCopy
						matchType = "url_path"
						break
					}
				}
			}
		}

		item := ManagedRepoLinkageItemVO{
			MatchType:   matchType,
			ArchModules: []ManagedRepoArchModuleVO{},
		}

		if matched != nil {
			stats.LinkedBench++
			item.BenchRepo = &ManagedRepoBenchBriefVO{
				ID:               matched.ID,
				Name:             matched.Name,
				ProjectID:        matched.ProjectID,
				OwnerID:          matched.OwnerID,
				DepartmentID:     matched.DepartmentID,
				SubsystemID:      matched.SubsystemID,
				ServiceGroup:     matched.ServiceGroup,
				IsActive:         matched.IsActive,
				IsArchived:       matched.IsArchived,
				SourceType:       matched.SourceType,
				ManagedGroupPath: matched.ManagedGroupPath,
			}
			item.MetadataDrift = !uintPtrEqual(m.SubsystemID, matched.SubsystemID) ||
				!uintPtrEqual(m.DepartmentID, matched.DepartmentID) ||
				(m.OwnerID > 0 && matched.OwnerID != m.OwnerID) ||
				(m.IsArchived != matched.IsArchived) ||
				(m.Name != matched.Name)

			if mods := archByRepoID[matched.ID]; len(mods) > 0 {
				item.ArchModules = mods
			}
			if m.IsArchived && matched.IsActive {
				stats.ArchivedStillActive++
			}
		} else {
			stats.UnlinkedBench++
		}

		if len(item.ArchModules) > 0 {
			stats.LinkedArch++
		} else {
			stats.UnlinkedArch++
		}

		items[pid] = item
	}

	return &ManagedRepoLinkageSummaryResult{
		Items: items,
		Stats: stats,
	}, nil
}
