package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/svcerr"
)

// CreateManagedGroupInput 创建顶层被管根组入参
type CreateManagedGroupInput struct {
	Name     string `json:"name" binding:"required"`
	Path     string `json:"path" binding:"required"`
	ParentID *uint  `json:"parent_id"`
}

// ConfigureManagedACLInput 配置成员或群组 ACL 权限入参
type ConfigureManagedACLInput struct {
	TargetType    string `json:"target_type" binding:"required"`
	TargetID      uint   `json:"target_id" binding:"required"`
	PrincipalType string `json:"principal_type" binding:"required"`
	PrincipalID   uint   `json:"principal_id" binding:"required"`
	PrincipalName string `json:"principal_name"`
	AccessLevel   int    `json:"access_level" binding:"required"`
}

// GroupSyncEnqueuer 定义异步同步队列入队接口
type GroupSyncEnqueuer interface {
	Enqueue(groupID uint, userID uint) error
}

// ManagedGroupService 封装被管嵌套代码组管控与 ACL 下发服务
type ManagedGroupService struct {
	groupRepo     repositories.ManagedGroupRepository
	managedRepo   repositories.ManagedRepoRepository
	compRepo      repositories.ComplianceRepository
	txManager     repositories.TxManager
	codehubClient codehub.Client
	syncQueue     GroupSyncEnqueuer
}

// NewManagedGroupService 构造被管代码组领域服务
func NewManagedGroupService(
	groupRepo repositories.ManagedGroupRepository,
	managedRepo repositories.ManagedRepoRepository,
	compRepo repositories.ComplianceRepository,
	txManager repositories.TxManager,
	codehubClient codehub.Client,
	syncQueue GroupSyncEnqueuer,
) *ManagedGroupService {
	return &ManagedGroupService{
		groupRepo:     groupRepo,
		managedRepo:   managedRepo,
		compRepo:      compRepo,
		txManager:     txManager,
		codehubClient: codehubClient,
		syncQueue:     syncQueue,
	}
}

// CreateGroup 引入被管顶层根组（远程换取真实 GroupID）
func (s *ManagedGroupService) CreateGroup(ctx context.Context, req CreateManagedGroupInput) (*models.ManagedGroup, error) {
	if req.ParentID != nil && *req.ParentID > 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "仅允许在系统内引入顶层根组。子组必须先在托管平台上创建，再通过父组同步按钮递归拉取同步。")
	}

	fullPath := req.Path
	remoteID, err := s.codehubClient.GetRemoteGroupDetails(ctx, fullPath)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadRequest, fmt.Sprintf("该组路径在托管平台上不存在，无法引入: %v", err), err)
	}

	if existing, findErr := s.groupRepo.FindByID(ctx, remoteID); findErr == nil && existing != nil {
		return nil, svcerr.NewServiceError(http.StatusConflict, "该群组已存在于本地数据库中")
	}

	group := &models.ManagedGroup{
		ID:        remoteID,
		Name:      req.Name,
		Path:      req.Path,
		FullPath:  fullPath,
		ParentID:  req.ParentID,
		CreatedAt: time.Now(),
	}
	if err := s.groupRepo.Create(ctx, group); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to create group in db: %v", err), err)
	}
	return group, nil
}

// ListGroups 获取按 full_path 升序排列的嵌套组全量列表
func (s *ManagedGroupService) ListGroups(ctx context.Context) ([]models.ManagedGroup, error) {
	groups, err := s.groupRepo.ListAllOrdered(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch groups", err)
	}
	return groups, nil
}

// SyncGroup 校验根组存在并将同步任务推入后台队列
func (s *ManagedGroupService) SyncGroup(ctx context.Context, groupID uint, userID uint) (*models.ManagedGroup, error) {
	group, err := s.groupRepo.FindByID(ctx, groupID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Managed group not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query managed group", err)
	}
	if s.syncQueue == nil {
		return nil, svcerr.NewServiceError(http.StatusServiceUnavailable, "当前同步队列未就绪，请稍后再试")
	}
	if err := s.syncQueue.Enqueue(groupID, userID); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusServiceUnavailable, fmt.Sprintf("当前同步队列繁忙，请稍后再试: %v", err), err)
	}
	return group, nil
}

// ToggleGroupHide 切换被管组隐藏状态；切换为隐藏时原子清理其子孙组及下属仓库缓存数据
func (s *ManagedGroupService) ToggleGroupHide(ctx context.Context, groupID uint) (*models.ManagedGroup, bool, error) {
	group, err := s.groupRepo.FindByID(ctx, groupID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, false, svcerr.NewServiceError(http.StatusNotFound, "Group not found")
		}
		return nil, false, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query group", err)
	}

	newHidden := !group.IsHidden
	applyFn := func(gr repositories.ManagedGroupRepository, mr repositories.ManagedRepoRepository) error {
		updates := map[string]interface{}{"is_hidden": newHidden}
		if newHidden {
			updates["synced_at"] = nil
		}
		if updErr := gr.UpdateFields(ctx, group.ID, updates); updErr != nil {
			return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to update group hide status", updErr)
		}
		if !newHidden {
			return nil
		}

		subGroupIDs, subErr := gr.ListDescendantIDsByFullPath(ctx, group.FullPath)
		if subErr != nil {
			return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query sub groups", subErr)
		}
		allGroupIDs := append([]uint{group.ID}, subGroupIDs...)
		repoIDs, repoErr := mr.ListIDsByGroupIDs(ctx, allGroupIDs)
		if repoErr != nil {
			return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query repositories", repoErr)
		}
		if len(repoIDs) > 0 {
			if err := mr.DeleteBranchMonitorsByRepoIDs(ctx, repoIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete branch monitors", err)
			}
			if err := gr.DeleteRepoACLsBySourceIDs(ctx, repoIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete repository ACLs", err)
			}
			if err := mr.DeleteByIDs(ctx, repoIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete repositories", err)
			}
		}
		if len(subGroupIDs) > 0 {
			if err := gr.DeleteGroupACLsBySourceIDs(ctx, subGroupIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete group ACLs", err)
			}
			if err := gr.DeleteByIDs(ctx, subGroupIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete sub groups", err)
			}
		}
		return nil
	}

	if s.txManager != nil {
		if txErr := s.txManager.WithinTx(ctx, func(r repositories.Repos) error {
			return applyFn(r.ManagedGroups, r.ManagedRepos)
		}); txErr != nil {
			return nil, false, txErr
		}
	} else if err := applyFn(s.groupRepo, s.managedRepo); err != nil {
		return nil, false, err
	}

	group.IsHidden = newHidden
	if newHidden {
		group.SyncedAt = nil
	}
	return group, newHidden, nil
}

// DeleteGroup 原子级联清理根组及其下属子组、仓库、分支监控、保护规则、合规报告与 ACL
func (s *ManagedGroupService) DeleteGroup(ctx context.Context, groupID uint) (*models.ManagedGroup, error) {
	group, err := s.groupRepo.FindByID(ctx, groupID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Group not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query group", err)
	}

	applyFn := func(gr repositories.ManagedGroupRepository, mr repositories.ManagedRepoRepository, cr repositories.ComplianceRepository) error {
		subGroupIDs, subErr := gr.ListDescendantIDsByFullPath(ctx, group.FullPath)
		if subErr != nil {
			return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query sub groups", subErr)
		}
		allGroupIDs := append([]uint{group.ID}, subGroupIDs...)
		repoIDs, repoErr := mr.ListIDsByGroupIDs(ctx, allGroupIDs)
		if repoErr != nil {
			return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query repositories", repoErr)
		}
		if len(repoIDs) > 0 {
			if err := mr.DeleteBranchMonitorsByRepoIDs(ctx, repoIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete branch monitors", err)
			}
			if err := mr.DeleteProtectedBranchRulesByRepoIDs(ctx, repoIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete protected branch rules", err)
			}
			if err := cr.DeleteReportsByRepoIDs(ctx, repoIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete repo compliance reports", err)
			}
			if err := gr.DeleteRepoACLsBySourceIDs(ctx, repoIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete repository ACLs", err)
			}
			if err := mr.DeleteByIDs(ctx, repoIDs); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete repositories", err)
			}
		}
		if err := gr.DeleteGroupACLsBySourceIDs(ctx, allGroupIDs); err != nil {
			return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete group ACLs", err)
		}
		if err := gr.DeleteByIDs(ctx, allGroupIDs); err != nil {
			return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete groups", err)
		}
		return nil
	}

	if s.txManager != nil {
		if txErr := s.txManager.WithinTx(ctx, func(r repositories.Repos) error {
			return applyFn(r.ManagedGroups, r.ManagedRepos, r.Compliance)
		}); txErr != nil {
			return nil, txErr
		}
	} else if err := applyFn(s.groupRepo, s.managedRepo, s.compRepo); err != nil {
		return nil, err
	}

	return group, nil
}

// ConfigureACL 本地记录并远程下发组/仓成员或群组权限
func (s *ManagedGroupService) ConfigureACL(ctx context.Context, req ConfigureManagedACLInput) (*models.ManagedMemberAccess, error) {
	access := &models.ManagedMemberAccess{
		SourceType:    req.TargetType,
		SourceID:      req.TargetID,
		PrincipalType: req.PrincipalType,
		PrincipalID:   req.PrincipalID,
		PrincipalName: req.PrincipalName,
		AccessLevel:   req.AccessLevel,
		SyncStatus:    "pending",
		UpdatedAt:     time.Now(),
	}
	if err := s.groupRepo.UpsertMemberAccess(ctx, access); err != nil {
		log.Printf("[ConfigureManagedACL] Warning: failed to upsert local ACL record: %v", err)
	}

	targetIDStr := strconv.Itoa(int(req.TargetID))
	principalIDStr := strconv.Itoa(int(req.PrincipalID))
	if err := s.codehubClient.ConfigureRemoteACL(ctx, req.TargetType, targetIDStr, req.PrincipalType, principalIDStr, req.AccessLevel); err != nil {
		if updErr := s.groupRepo.UpdateMemberAccessSyncStatus(ctx, access.ID, "failed", err.Error()); updErr != nil {
			log.Printf("[ConfigureManagedACL] Warning: failed marking ACL %d failed: %v", access.ID, updErr)
		}
		return access, svcerr.WrapServiceError(http.StatusBadGateway,
			fmt.Sprintf("Failed to sync authorization to Git platform: %v", err), err).
			WithDetails(map[string]interface{}{"sync_status": "failed"})
	}

	if updErr := s.groupRepo.UpdateMemberAccessSyncStatus(ctx, access.ID, "synced", ""); updErr != nil {
		log.Printf("[ConfigureManagedACL] Warning: failed marking ACL %d synced: %v", access.ID, updErr)
	}
	access.SyncStatus = "synced"
	return access, nil
}
