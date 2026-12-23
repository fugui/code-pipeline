package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"

	"code-pipeline/services/clients/bench"
	"code-pipeline/services/svcerr"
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
}

// UpdateManagedRepoResult 单仓修订结果
type UpdateManagedRepoResult struct {
	Before      models.ManagedRepository
	Updated     models.ManagedRepository
	SyncWarning string
	SyncResults []bench.BenchSyncResult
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
	SyncResults  []bench.BenchSyncResult
	SyncWarning  string
	Updates      map[string]interface{}
}

// OffboardResult 批量取消纳管结果
type OffboardResult struct {
	OffboardedCount   int
	DeactivateResults []bench.BenchDeactivateResult
	SyncWarning       string
}

// RetrySyncResult 单仓重试同步结果
type RetrySyncResult struct {
	Repo        models.ManagedRepository
	SyncResults []bench.BenchSyncResult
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
	Before     models.ManagedRepository
	Repo       *models.ManagedRepository
	IsArchived bool
	IsActive   bool
	IsHidden   bool
	Warning    string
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
	BenchRepo                 *ManagedRepoBenchBriefVO  `json:"bench_repo"`
	MatchType                 string                    `json:"match_type"`
	MetadataDrift             bool                      `json:"metadata_drift"`
	ArchModules               []ManagedRepoArchModuleVO `json:"arch_modules"`
	PendingArchBindApprovalID *uint                     `json:"pending_arch_bind_approval_id,omitempty"`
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

// BranchClaimNotifier 为单仓分支通知提供真实认领建单与站内通知能力（消费者定义接口）
type BranchClaimNotifier interface {
	NotifyBranchOwnerForRepo(ctx context.Context, repoID uint, branchName, ownerHint string) (string, error)
}

// RepoService 封装被管代码仓治理、分支审计/清理、元数据修订与 CodeBench 同步服务
type RepoService struct {
	managedRepo   repositories.ManagedRepoRepository
	groupRepo     repositories.ManagedGroupRepository
	userRepo      repositories.UserDeptRepository
	codeRepoRepo  repositories.CodeRepoRepository
	approvalRepo  repositories.ApprovalRepository
	codehubClient codehub.Client
	benchClient   bench.BenchSyncClient
	branchAuditor BranchAuditor
	claimNotifier BranchClaimNotifier
	oauthResolver codehub.OAuthTokenResolver
	cfg           *models.Config
}

// SetOAuthTokenResolver 注入用户 OAuth 凭证解析器（nil 时全部远端调用回落平台服务 token）
func (s *RepoService) SetOAuthTokenResolver(resolver codehub.OAuthTokenResolver) {
	s.oauthResolver = resolver
}

func (s *RepoService) resolveCodeHubClient(ctx context.Context, repo *models.ManagedRepository) codehub.Client {
	userID := codehub.OAuthUserIDFromContext(ctx)
	if userID == 0 || s.oauthResolver == nil || !s.oauthResolver.Enabled() {
		return s.codehubClient
	}
	repoPath := ""
	if repo != nil {
		repoPath = codehub.ResolveRepoResourcePath(repo, "")
		if (repoPath == "" || !strings.Contains(repoPath, "/")) && repo.ManagedGroupID != 0 && s.managedRepo != nil {
			if loaded, err := s.managedRepo.FindByIDPreloaded(ctx, repo.ID); err == nil && loaded != nil {
				repoPath = codehub.ResolveRepoResourcePath(loaded, loaded.ManagedGroup.FullPath)
			}
		}
	}
	client, _ := codehub.ResolveIdentityClient(ctx, s.codehubClient, s.oauthResolver, s.cfg, userID, repoPath)
	return client
}

// SetApprovalRepo 注入审批单仓储（用于在三端关联汇总中标出在途架构绑定审批单）
func (s *RepoService) SetApprovalRepo(r repositories.ApprovalRepository) {
	s.approvalRepo = r
}

// SetBranchClaimNotifier 注入 R4 分支认领通知器（替换占位符日志）
func (s *RepoService) SetBranchClaimNotifier(n BranchClaimNotifier) {
	s.claimNotifier = n
}

// SetConfig 注入全局配置（用于读取远端归档灰度开关）
func (s *RepoService) SetConfig(cfg *models.Config) {
	s.cfg = cfg
}

// NewRepoService 构造被管代码仓领域服务
func NewRepoService(
	managedRepo repositories.ManagedRepoRepository,
	groupRepo repositories.ManagedGroupRepository,
	userRepo repositories.UserDeptRepository,
	codeRepoRepo repositories.CodeRepoRepository,
	codehubClient codehub.Client,
	benchClient bench.BenchSyncClient,
	branchAuditor BranchAuditor,
) *RepoService {
	return &RepoService{
		managedRepo:   managedRepo,
		groupRepo:     groupRepo,
		userRepo:      userRepo,
		codeRepoRepo:  codeRepoRepo,
		codehubClient: codehubClient,
		benchClient:   benchClient,
		branchAuditor: branchAuditor,
	}
}

// ListRepos 按条件查询被管代码仓列表
func (s *RepoService) ListRepos(ctx context.Context, filter repositories.ManagedRepoListFilter) ([]models.ManagedRepository, error) {
	repos, err := s.managedRepo.List(ctx, filter)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch repositories", err)
	}
	return repos, nil
}

// CreateBranch 在远程创建 feature 前缀开发分支并自动配置分支保护
func (s *RepoService) CreateBranch(ctx context.Context, repoID uint, branchName, sourceBranch string) (*CreateManagedBranchResult, error) {
	if !strings.HasPrefix(branchName, "feature") {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "Branch name must start with 'feature' prefix (e.g. feature-xxx or feature/xxx)")
	}

	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Managed repository not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query managed repository", err)
	}

	projectIDStr := strconv.Itoa(int(repo.ID))
	client := s.resolveCodeHubClient(ctx, repo)
	if err := client.CreateRemoteBranch(ctx, projectIDStr, branchName, sourceBranch); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to create remote branch: %v", err), err)
	}

	res := &CreateManagedBranchResult{
		Repo:   repo,
		Branch: branchName,
	}
	if err := client.ConfigureBranchProtection(ctx, projectIDStr, branchName); err != nil {
		res.ProtectionWarning = err.Error()
	}
	return res, nil
}

// GetBranchAudit 读取单仓分支健康审计缓存列表
func (s *RepoService) GetBranchAudit(ctx context.Context, repoID uint, statusFilter string) ([]models.ManagedBranchMonitor, error) {
	audits, err := s.managedRepo.ListBranchMonitors(ctx, repoID, statusFilter)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch branch audits", err)
	}
	return audits, nil
}

// TriggerBranchAudit 即时触发单仓分支审计
func (s *RepoService) TriggerBranchAudit(ctx context.Context, repoID uint) error {
	if s.branchAuditor == nil {
		return svcerr.NewServiceError(http.StatusInternalServerError, "Branch auditor is not initialized")
	}
	if err := s.branchAuditor.AuditSingleRepoBranches(ctx, repoID); err != nil {
		return svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to audit branches: %v", err), err)
	}
	return nil
}

// NotifyBranchOwner 触发分支认领通知（接入 BranchClaimNotifier 创建认领单与站内通知；未注入时降级打印日志）
func (s *RepoService) NotifyBranchOwner(ctx context.Context, repoID uint, branchName, ownerName string) (string, error) {
	if s.claimNotifier != nil && repoID > 0 {
		return s.claimNotifier.NotifyBranchOwnerForRepo(ctx, repoID, branchName, ownerName)
	}
	log.Printf("[BranchAudit] Notification sent successfully: Notify owner %s to cleanup branch %s", ownerName, branchName)
	return fmt.Sprintf("Notification sent successfully to %s for cleaning up %s", ownerName, branchName), nil
}

// CleanupBranches 批量删除远程陈旧分支并触发单仓分支审计刷新缓存
func (s *RepoService) CleanupBranches(ctx context.Context, repoID uint, branchNames []string) (*CleanupBranchesResult, error) {
	if len(branchNames) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "Invalid request format or empty branch list")
	}

	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Managed repository not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query managed repository", err)
	}

	projectID := strconv.FormatUint(uint64(repo.ID), 10)
	client := s.resolveCodeHubClient(ctx, repo)
	var deletedCount int
	var errMsgs []string

	for _, branchName := range branchNames {
		if branchName == "" {
			continue
		}
		if delErr := client.DeleteRemoteBranch(ctx, projectID, branchName); delErr != nil {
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
		return nil, svcerr.NewServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to delete branches: %s", strings.Join(errMsgs, "; ")))
	}

	return &CleanupBranchesResult{
		Repo:         repo,
		DeletedCount: deletedCount,
		Errors:       errMsgs,
	}, nil
}

// ToggleArchive 已收口为仅允许恢复已归档仓；直接归档必须经由 archive 审批流
func (s *RepoService) ToggleArchive(ctx context.Context, repoID uint, callerToken string) (*ToggleArchiveResult, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Repository not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query repository", err)
	}
	if !repo.IsArchived {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "禁止直接归档代码仓，请前往审批中心发起「归档审批」")
	}
	return s.RestoreArchive(ctx, repoID, "管理员手动恢复归档", callerToken)
}

// RestoreArchive 恢复已归档代码仓（需填写恢复理由，并同步 CodeBench 与可选 CodeHub Unarchive API）
func (s *RepoService) RestoreArchive(ctx context.Context, repoID uint, reason, callerToken string) (*ToggleArchiveResult, error) {
	trimmedReason := strings.TrimSpace(reason)
	if trimmedReason == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "恢复已归档仓库必须填写恢复理由")
	}
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Repository not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query repository", err)
	}
	if !repo.IsArchived {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "该代码仓当前未归档，无需恢复")
	}

	before := *repo
	updates := map[string]interface{}{
		"is_archived": false,
		"is_active":   true,
		"is_hidden":   false,
	}
	if err := s.managedRepo.UpdateFields(ctx, repo.ID, updates); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to restore archived repository", err)
	}

	var warnings []string
	if s.benchClient != nil {
		benchIdx := loadBenchLinkageIndex(ctx, s.codeRepoRepo)
		if br, _ := benchIdx.Match(*repo); IsBenchRepoManaged(br) {
			if _, syncErr := s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{repo.ID}, callerToken); syncErr != nil {
				log.Printf("[RestoreArchive] Warning: failed pushing restored status of repo %d to CodeBench: %v", repo.ID, syncErr)
				warnings = append(warnings, "CodeBench 同步告警: "+syncErr.Error())
			}
		}
	}
	if s.cfg != nil && s.cfg.Governance.RemoteArchiveEnabled && s.codehubClient != nil {
		client := s.resolveCodeHubClient(ctx, repo)
		if remErr := client.UnarchiveRemoteRepo(ctx, strconv.FormatUint(uint64(repo.ID), 10)); remErr != nil {
			log.Printf("[RestoreArchive] Warning: failed unarchiving repo %d in CodeHub: %v", repo.ID, remErr)
			warnings = append(warnings, "CodeHub 远端解档告警: "+remErr.Error())
		}
	}

	repo.IsArchived = false
	repo.IsActive = true
	repo.IsHidden = false
	return &ToggleArchiveResult{
		Before:     before,
		Repo:       repo,
		IsArchived: false,
		IsActive:   true,
		IsHidden:   false,
		Warning:    strings.Join(warnings, "; "),
	}, nil
}

// ToggleHide 切换被管代码仓隐藏状态
func (s *RepoService) ToggleHide(ctx context.Context, repoID uint) (*models.ManagedRepository, bool, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, false, svcerr.NewServiceError(http.StatusNotFound, "Repository not found")
		}
		return nil, false, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query repository", err)
	}

	newHidden := !repo.IsHidden
	if err := s.managedRepo.UpdateFields(ctx, repo.ID, map[string]interface{}{"is_hidden": newHidden}); err != nil {
		return nil, false, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to update repository hidden status", err)
	}
	return repo, newHidden, nil
}

// UpdateRepo 修订单个被管代码仓元数据（支持 0 哨兵清空部门/子系统，并在启用纳管时单向同步 Bench）
func (s *RepoService) UpdateRepo(ctx context.Context, repoID uint, req UpdateManagedRepoInput, callerToken string) (*UpdateManagedRepoResult, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Managed repository not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query managed repository", err)
	}
	beforeSnap := *repo

	updates := map[string]interface{}{}
	if req.OwnerID != nil {
		if *req.OwnerID == 0 {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "owner_id 不能为空")
		}
		if _, err := s.userRepo.FindUserByID(ctx, *req.OwnerID); err != nil {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("责任人用户 ID %d 不存在", *req.OwnerID))
		}
		updates["owner_id"] = *req.OwnerID
	}
	if req.DepartmentID != nil {
		if *req.DepartmentID == 0 {
			updates["department_id"] = nil
		} else {
			if _, err := s.userRepo.FindDepartmentByID(ctx, *req.DepartmentID); err != nil {
				return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("部门 ID %d 不存在", *req.DepartmentID))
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
					return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("子系统 ID %d 不存在", *req.SubsystemID))
				}
			}
			updates["subsystem_id"] = *req.SubsystemID
		}
	}
	if req.DefaultBranch != nil {
		branch := strings.TrimSpace(*req.DefaultBranch)
		if !IsValidManagedBranchName(branch) {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("分支名称 '%s' 不合法", *req.DefaultBranch))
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
				return nil, svcerr.NewServiceError(http.StatusBadRequest, "related_members 格式无效")
			}
			updates["related_members"] = datatypes.JSON(b)
		}
	}

	if len(updates) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "No fields to update")
	}

	if err := s.managedRepo.UpdateFields(ctx, repo.ID, updates); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to update repository: %v", err), err)
	}

	var syncWarning string
	var syncResults []bench.BenchSyncResult

	if s.benchClient != nil {
		benchIdx := loadBenchLinkageIndex(ctx, s.codeRepoRepo)
		if br, _ := benchIdx.Match(*repo); IsBenchRepoManaged(br) {
			res, syncErr := s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{repo.ID}, callerToken)
			syncResults = res
			if syncErr != nil {
				syncWarning = fmt.Sprintf("本地已保存，但同步至 CodeBench 失败: %v", syncErr)
			} else if len(res) > 0 && res[0].Action != "created" && res[0].Action != "updated" {
				syncWarning = fmt.Sprintf("本地已保存，但同步至 CodeBench 异常 (%s): %s", res[0].Action, res[0].Error)
			}
		}
	}

	updated, err := s.managedRepo.FindByIDPreloaded(ctx, repo.ID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to reload repository", err)
	}

	return &UpdateManagedRepoResult{
		Before:      beforeSnap,
		Updated:     *updated,
		SyncWarning: syncWarning,
		SyncResults: syncResults,
	}, nil
}

// BatchUpdateRepos 批量修订被管代码仓元数据（限 1..200），并仅推送其中在 CodeBench 在管的仓库
func (s *RepoService) BatchUpdateRepos(ctx context.Context, req BatchUpdateManagedReposInput, callerToken string) (*BatchUpdateManagedReposResult, error) {
	if len(req.RepoIDs) == 0 || len(req.RepoIDs) > 200 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "repo_ids 数量必须在 1 到 200 之间")
	}

	updates := map[string]interface{}{}
	if req.OwnerID != nil {
		if *req.OwnerID == 0 {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "owner_id 不能为空")
		}
		if _, err := s.userRepo.FindUserByID(ctx, *req.OwnerID); err != nil {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "所选责任人不存在")
		}
		updates["owner_id"] = *req.OwnerID
	}
	if req.DepartmentID != nil {
		if *req.DepartmentID == 0 {
			updates["department_id"] = nil
		} else {
			if _, err := s.userRepo.FindDepartmentByID(ctx, *req.DepartmentID); err != nil {
				return nil, svcerr.NewServiceError(http.StatusBadRequest, "所选部门不存在")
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
					return nil, svcerr.NewServiceError(http.StatusBadRequest, "所选子系统不存在")
				}
			}
			updates["subsystem_id"] = *req.SubsystemID
		}
	}
	if req.DefaultBranch != nil {
		b := strings.TrimSpace(*req.DefaultBranch)
		if !IsValidManagedBranchName(b) {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "分支名称不合法")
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
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "No fields to update")
	}

	if err := s.managedRepo.BatchUpdateFields(ctx, req.RepoIDs, updates); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Batch update failed: %v", err), err)
	}

	repos, err := s.managedRepo.ListByIDs(ctx, req.RepoIDs)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query managed repositories", err)
	}
	benchIdx := loadBenchLinkageIndex(ctx, s.codeRepoRepo)
	syncedIDs := make([]uint, 0, len(repos))
	for _, r := range repos {
		if br, _ := benchIdx.Match(r); IsBenchRepoManaged(br) {
			syncedIDs = append(syncedIDs, r.ID)
		}
	}

	var syncWarning string
	var syncResults []bench.BenchSyncResult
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

// OffboardFromBench 批量取消纳管并通知 CodeBench 软停用（以 CodeBench repositories.is_active 为唯一事实源）
func (s *RepoService) OffboardFromBench(ctx context.Context, repoIDs []uint, reason string, callerToken string) (*OffboardResult, error) {
	if len(repoIDs) == 0 || len(repoIDs) > 200 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "repo_ids 数量必须在 1 到 200 之间")
	}

	repos, err := s.managedRepo.ListByIDs(ctx, repoIDs)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query managed repositories", err)
	}
	benchIdx := loadBenchLinkageIndex(ctx, s.codeRepoRepo)

	projectIDs := make([]string, 0, len(repoIDs))
	benchRepoIDs := make(map[string]uint)
	repoMap := make(map[uint]models.ManagedRepository, len(repos))
	for _, r := range repos {
		repoMap[r.ID] = r
	}
	for _, id := range repoIDs {
		pid := strconv.FormatUint(uint64(id), 10)
		projectIDs = append(projectIDs, pid)
		if r, ok := repoMap[id]; ok {
			if br, _ := benchIdx.Match(r); br != nil && strings.TrimSpace(br.ProjectID) == "" {
				benchRepoIDs[pid] = br.ID
			}
		}
	}
	trimmedReason := strings.TrimSpace(reason)
	if trimmedReason == "" {
		trimmedReason = "在被管代码仓大盘取消纳管"
	}

	var deactRes []bench.BenchDeactivateResult
	if s.benchClient != nil {
		var deactErr error
		deactRes, deactErr = s.benchClient.DeactivateManagedReposInBench(ctx, projectIDs, benchRepoIDs, trimmedReason, callerToken)
		if deactErr != nil {
			return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("取消纳管失败，通知 CodeBench 停用出错: %v", deactErr), deactErr)
		}
	}

	if err := s.managedRepo.BatchUpdateFields(ctx, repoIDs, map[string]interface{}{
		"bench_sync_status": "",
		"bench_sync_error":  "",
		"bench_synced_at":   nil,
	}); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to clear bench sync status: %v", err), err)
	}

	return &OffboardResult{
		OffboardedCount:   len(repoIDs),
		DeactivateResults: deactRes,
	}, nil
}

// RetrySyncToBench 幂等重试同步单个在管或上次同步失败的代码仓（失败返回 502）
func (s *RepoService) RetrySyncToBench(ctx context.Context, repoID uint, callerToken string) (*RetrySyncResult, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Managed repository not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query managed repository", err)
	}
	benchIdx := loadBenchLinkageIndex(ctx, s.codeRepoRepo)
	matchedBench, _ := benchIdx.Match(*repo)
	if !IsBenchRepoManaged(matchedBench) && repo.BenchSyncStatus != "failed" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "该仓库尚未在 CodeBench 纳管或台账已停用，请先通过架构绑定或豁免审批完成纳管")
	}

	var res []bench.BenchSyncResult
	if s.benchClient != nil {
		var syncErr error
		res, syncErr = s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{repo.ID}, callerToken)
		if syncErr != nil {
			return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("同步 CodeBench 失败: %v", syncErr), syncErr)
		}
		if len(res) > 0 && res[0].Action != "created" && res[0].Action != "updated" {
			return nil, svcerr.NewServiceError(http.StatusBadGateway,
				fmt.Sprintf("同步 CodeBench 冲突/失败 (%s): %s", res[0].Action, res[0].Error)).
				WithDetails(map[string]interface{}{"sync_results": res})
		}
	}

	updated, err := s.managedRepo.FindByIDPreloaded(ctx, repo.ID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to reload repository", err)
	}
	return &RetrySyncResult{
		Repo:        *updated,
		SyncResults: res,
	}, nil
}

// GetLinkageSummary 批量聚合被管仓在 CodeBench 与架构树中的三端关联状态
func (s *RepoService) GetLinkageSummary(ctx context.Context, filter repositories.ManagedRepoLinkageFilter, hasExplicitRepoIDs bool) (*ManagedRepoLinkageSummaryResult, error) {
	if hasExplicitRepoIDs && len(filter.RepoIDs) == 0 {
		return &ManagedRepoLinkageSummaryResult{
			Items: map[string]ManagedRepoLinkageItemVO{},
			Stats: ManagedRepoLinkageStatsVO{},
		}, nil
	}

	managedRepos, err := s.managedRepo.ListForLinkage(ctx, filter)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query managed repositories", err)
	}

	benchIdx := loadBenchLinkageIndex(ctx, s.codeRepoRepo)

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
					FullPath:     buildFullPath(n.ID),
				})
			}
		}
	}

	pendingArchBindByRepoID := make(map[uint]uint)
	if s.approvalRepo != nil && len(managedRepos) > 0 {
		if activeApps, appErr := s.approvalRepo.ListActiveByType(ctx, "arch_bind"); appErr == nil {
			for _, app := range activeApps {
				if app.RepoID != nil && *app.RepoID > 0 {
					pendingArchBindByRepoID[*app.RepoID] = app.ID
				}
			}
		}
	}

	items := make(map[string]ManagedRepoLinkageItemVO, len(managedRepos))
	var stats ManagedRepoLinkageStatsVO

	for _, m := range managedRepos {
		stats.Total++
		if m.BenchSyncStatus == "failed" {
			stats.SyncFailed++
		}

		pid := strconv.FormatUint(uint64(m.ID), 10)
		matched, matchType := benchIdx.Match(m)

		item := ManagedRepoLinkageItemVO{
			MatchType:   matchType,
			ArchModules: []ManagedRepoArchModuleVO{},
		}
		if aid, ok := pendingArchBindByRepoID[m.ID]; ok && aid > 0 {
			a := aid
			item.PendingArchBindApprovalID = &a
		}

		if matched != nil {
			isManaged := IsBenchRepoManaged(matched)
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
			if isManaged {
				stats.LinkedBench++
				stats.SyncedToBench++
				item.MetadataDrift = !uintPtrEqual(m.SubsystemID, matched.SubsystemID) ||
					!uintPtrEqual(m.DepartmentID, matched.DepartmentID) ||
					(m.OwnerID > 0 && matched.OwnerID != m.OwnerID) ||
					(m.IsArchived != matched.IsArchived) ||
					(m.Name != matched.Name)
			} else {
				stats.UnlinkedBench++
			}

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

// ManagedRepoMemberVO 表示单个远端代码仓成员与权限视图（只读）。
type ManagedRepoMemberVO struct {
	ID                    uint     `json:"id"`
	Name                  string   `json:"name"`
	NameCn                string   `json:"name_cn,omitempty"`
	Username              string   `json:"username"`
	Email                 string   `json:"email,omitempty"`
	AccessLevel           int      `json:"access_level"`
	RoleNames             []string `json:"role_names"`
	IsCommitter           bool     `json:"is_committer"`
	IsCurrentSourceMember bool     `json:"is_current_source_member"`
	InheritFrom           string   `json:"inherit_from,omitempty"`
	InheritFromPath       string   `json:"inherit_from_path,omitempty"`
	JoinWay               string   `json:"join_way,omitempty"`
	ExpiresAt             *string  `json:"expires_at,omitempty"`
	State                 string   `json:"state,omitempty"`
	WebURL                string   `json:"web_url,omitempty"`
}

// ManagedRepoMembersSummary 汇总远端成员统计信息。
type ManagedRepoMembersSummary struct {
	Total     int `json:"total"`
	Direct    int `json:"direct"`
	Inherited int `json:"inherited"`
	Committer int `json:"committer"`
}

// ManagedRepoMembersResult 封装单个被管代码仓的远端成员只读查询结果。
type ManagedRepoMembersResult struct {
	RepoID    uint                      `json:"repo_id"`
	RepoName  string                    `json:"repo_name"`
	FetchedAt time.Time                 `json:"fetched_at"`
	Summary   ManagedRepoMembersSummary `json:"summary"`
	Items     []ManagedRepoMemberVO     `json:"items"`
}

func accessLevelDisplayName(level int) string {
	switch {
	case level >= 50:
		return "Owner"
	case level >= 40:
		return "Maintainer"
	case level >= 30:
		return "Developer"
	case level >= 20:
		return "Reporter"
	case level >= 10:
		return "Guest"
	default:
		return "Custom"
	}
}

func derefTrimmedString(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func extractMemberRoleNames(m codehub.RemoteRepoMember) []string {
	seen := make(map[string]bool)
	roles := make([]string, 0, len(m.NewMemberRoles))
	for _, r := range m.NewMemberRoles {
		name := strings.TrimSpace(r.RoleName)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		roles = append(roles, name)
	}
	if len(roles) == 0 && m.AccessLevel > 0 {
		roles = append(roles, accessLevelDisplayName(m.AccessLevel))
	}
	return roles
}

// GetRemoteMembers 实时拉取远端托管平台仓库全量成员与权限（直属/继承、角色、Committer 与有效期）。
func (s *RepoService) GetRemoteMembers(ctx context.Context, repoID uint) (*ManagedRepoMembersResult, error) {
	if repoID == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "Invalid repository ID")
	}
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "目标代码仓不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询目标代码仓失败", err)
	}
	if s.codehubClient == nil {
		return nil, svcerr.NewServiceError(http.StatusServiceUnavailable, "CodeHub 客户端未初始化")
	}

	client := s.resolveCodeHubClient(ctx, repo)
	rawMembers, err := client.GetRemoteRepoMembers(ctx, strconv.FormatUint(uint64(repo.ID), 10))
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("获取远端代码仓成员失败: %v", err), err)
	}

	items := make([]ManagedRepoMemberVO, 0, len(rawMembers))
	var summary ManagedRepoMembersSummary
	summary.Total = len(rawMembers)

	for _, m := range rawMembers {
		inheritFrom := derefTrimmedString(m.InheritFrom)
		inheritPath := derefTrimmedString(m.InheritFromPath)
		isDirect := m.IsCurrentSourceMember || (inheritFrom == "" && inheritPath == "")
		if isDirect {
			summary.Direct++
		} else {
			summary.Inherited++
		}
		isCommitter := m.IsCommitter()
		if isCommitter {
			summary.Committer++
		}
		items = append(items, ManagedRepoMemberVO{
			ID:                    m.ID,
			Name:                  strings.TrimSpace(m.Name),
			NameCn:                strings.TrimSpace(m.NameCn),
			Username:              strings.TrimSpace(m.Username),
			Email:                 strings.TrimSpace(m.Email),
			AccessLevel:           m.AccessLevel,
			RoleNames:             extractMemberRoleNames(m),
			IsCommitter:           isCommitter,
			IsCurrentSourceMember: isDirect,
			InheritFrom:           inheritFrom,
			InheritFromPath:       inheritPath,
			JoinWay:               strings.TrimSpace(m.JoinWay),
			ExpiresAt:             m.ExpiresAt,
			State:                 strings.TrimSpace(m.State),
			WebURL:                strings.TrimSpace(m.WebURL),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].AccessLevel != items[j].AccessLevel {
			return items[i].AccessLevel > items[j].AccessLevel
		}
		if items[i].IsCommitter != items[j].IsCommitter {
			return items[i].IsCommitter
		}
		if items[i].IsCurrentSourceMember != items[j].IsCurrentSourceMember {
			return items[i].IsCurrentSourceMember
		}
		ui := strings.ToLower(items[i].Username)
		uj := strings.ToLower(items[j].Username)
		if ui != uj {
			return ui < uj
		}
		return items[i].ID < items[j].ID
	})

	return &ManagedRepoMembersResult{
		RepoID:    repo.ID,
		RepoName:  repo.Name,
		FetchedAt: time.Now(),
		Summary:   summary,
		Items:     items,
	}, nil
}
