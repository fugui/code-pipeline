package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/clients/pipeline"

	"gorm.io/datatypes"
)

// CreateApprovalInput 提交代码仓或保护分支创建申请入参
type CreateApprovalInput struct {
	Type           string `json:"type" binding:"required"`
	ManagedGroupID uint   `json:"managed_group_id"`
	RepoName       string `json:"repo_name"`
	RepoID         *uint  `json:"repo_id"`
	TargetBranch   string `json:"target_branch"`
	BaseBranch     string `json:"base_branch"`
	MultiRepoIDs   []uint `json:"multi_repo_ids"`
	Reason         string `json:"reason"`
	OwnerID        *uint  `json:"owner_id"`
	SubsystemID    *uint  `json:"subsystem_id"`
	DepartmentID   *uint  `json:"department_id"`
	Language       string `json:"language"`
	MachineType    string `json:"machine_type"`
	Tags           string `json:"tags"`
	Description    string `json:"description"`
	DefaultBranch  string `json:"default_branch"`
	SyncToBench    *bool  `json:"sync_to_bench"`
}

// ManagedApprovalService 封装代码仓/保护分支审批单流转服务
type ManagedApprovalService struct {
	approvalRepo   repositories.ApprovalRepository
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
	userRepo repositories.UserDeptRepository,
	groupRepo repositories.ManagedGroupRepository,
	managedRepo repositories.ManagedRepoRepository,
	codehubClient codehub.Client,
	pipelineClient pipeline.Client,
	benchClient BenchSyncClient,
) *ManagedApprovalService {
	return &ManagedApprovalService{
		approvalRepo:   approvalRepo,
		userRepo:       userRepo,
		groupRepo:      groupRepo,
		managedRepo:    managedRepo,
		codehubClient:  codehubClient,
		pipelineClient: pipelineClient,
		benchClient:    benchClient,
	}
}

// ListApprovals 查询审批单列表（非管理员仅见本人申请）
func (s *ManagedApprovalService) ListApprovals(ctx context.Context, currentUserID uint, status, appType string) ([]models.ManagedRepoApproval, error) {
	isAdmin := false
	if currentUserID > 0 {
		if user, err := s.userRepo.FindUserByID(ctx, currentUserID); err == nil && user != nil {
			isAdmin = user.IsSuperAdmin() || user.HasRole("pipeline_admin")
		}
	}

	filter := repositories.ApprovalListFilter{
		Status: status,
		Type:   appType,
	}
	if !isAdmin {
		uid := currentUserID
		filter.ApplicantID = &uid
	}

	approvals, err := s.approvalRepo.List(ctx, filter)
	if err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, "Failed to fetch approval requests", err)
	}
	return approvals, nil
}

// CreateApproval 提交审批单（默认 sync_to_bench=true）
func (s *ManagedApprovalService) CreateApproval(ctx context.Context, applicantID uint, req CreateApprovalInput) (*models.ManagedRepoApproval, error) {
	if applicantID == 0 {
		return nil, NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}

	var multiRepoJSON datatypes.JSON
	if len(req.MultiRepoIDs) > 0 {
		if raw, err := json.Marshal(req.MultiRepoIDs); err == nil {
			multiRepoJSON = raw
		}
	}

	defaultBranch := req.DefaultBranch
	if defaultBranch == "" {
		defaultBranch = req.TargetBranch
	}
	if defaultBranch == "" {
		defaultBranch = "master"
	}

	syncToBench := true
	if req.SyncToBench != nil {
		syncToBench = *req.SyncToBench
	}

	approval := &models.ManagedRepoApproval{
		Type:           req.Type,
		ApplicantID:    applicantID,
		ManagedGroupID: req.ManagedGroupID,
		RepoName:       req.RepoName,
		RepoID:         req.RepoID,
		TargetBranch:   req.TargetBranch,
		BaseBranch:     req.BaseBranch,
		MultiRepoIDs:   multiRepoJSON,
		Reason:         req.Reason,
		OwnerID:        req.OwnerID,
		DepartmentID:   req.DepartmentID,
		SubsystemID:    req.SubsystemID,
		Language:       req.Language,
		MachineType:    req.MachineType,
		Tags:           req.Tags,
		Description:    req.Description,
		DefaultBranch:  defaultBranch,
		SyncToBench:    syncToBench,
		Status:         "pending",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}

	if err := s.approvalRepo.Create(ctx, approval); err != nil {
		return nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to create approval request: %v", err), err)
	}

	reloaded, err := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, true)
	if err == nil && reloaded != nil {
		return reloaded, nil
	}
	return approval, nil
}

// Approve 核准审批单并按类型自动执行远端建仓/Bench同步或保护分支下发，返回变更前后快照
func (s *ManagedApprovalService) Approve(ctx context.Context, id uint, approverID uint, comment string, headers map[string]string, callerToken string) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
	approval, err := s.approvalRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, NewServiceError(http.StatusNotFound, "Approval request not found")
		}
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "Failed to query approval request", err)
	}
	if approval.Status != "pending" {
		return nil, nil, NewServiceError(http.StatusBadRequest, "Approval request is already processed")
	}
	before := *approval

	if approval.Type == "repo_create" {
		if approval.ManagedGroupID == 0 || approval.RepoName == "" {
			return nil, nil, NewServiceError(http.StatusBadRequest, "Invalid repository creation details in approval")
		}
		group, groupErr := s.groupRepo.FindByID(ctx, approval.ManagedGroupID)
		if groupErr != nil {
			return nil, nil, NewServiceError(http.StatusBadRequest, "Target managed group not found")
		}

		remoteID, sshURL, httpURL, createErr := s.codehubClient.CreateRemoteRepo(ctx, approval.RepoName, group.FullPath, group.ID, approval.Tags, approval.Description)
		if createErr != nil {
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
			SyncToBench:       approval.SyncToBench,
			CreatedAt:         time.Now(),
		}

		if saveRepoErr := s.managedRepo.Create(ctx, &newRepo); saveRepoErr != nil {
			return nil, nil, WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to save approved repo to database: %v", saveRepoErr), saveRepoErr)
		}

		if newRepo.SyncToBench && s.benchClient != nil {
			if _, syncErr := s.benchClient.SyncManagedRepoIDsToBench(ctx, []uint{newRepo.ID}, callerToken); syncErr != nil {
				log.Printf("[ApproveManagedApproval] Warning: repo %d approved but failed pushing to CodeBench: %v", newRepo.ID, syncErr)
			}
		}

		approval.RepoID = &newRepo.ID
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
	}

	approval.Status = "approved"
	approval.ApproverID = &approverID
	approval.ApprovalComment = comment
	approval.UpdatedAt = time.Now()

	if err := s.approvalRepo.Save(ctx, approval); err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "Failed to update approval status", err)
	}

	reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, false)
	if reloadErr == nil && reloaded != nil {
		return &before, reloaded, nil
	}
	return &before, approval, nil
}

// Reject 驳回审批单并返回变更前后快照
func (s *ManagedApprovalService) Reject(ctx context.Context, id uint, approverID uint, comment string) (*models.ManagedRepoApproval, *models.ManagedRepoApproval, error) {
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
	before := *approval

	approval.Status = "rejected"
	approval.ApproverID = &approverID
	approval.ApprovalComment = comment
	approval.UpdatedAt = time.Now()

	if err := s.approvalRepo.Save(ctx, approval); err != nil {
		return nil, nil, WrapServiceError(http.StatusInternalServerError, "Failed to reject approval request", err)
	}

	reloaded, reloadErr := s.approvalRepo.FindByIDPreloaded(ctx, approval.ID, false)
	if reloadErr == nil && reloaded != nil {
		return &before, reloaded, nil
	}
	return &before, approval, nil
}
