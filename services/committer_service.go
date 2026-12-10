package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"

	"code-pipeline/services/clients/bench"
	"code-pipeline/services/clients/star"
	"code-pipeline/services/svcerr"
	"gorm.io/datatypes"
)

// CommitterChangeLogEntry 记录单次任免操作，存入 ManagedCommitter.ChangeLog JSON 数组
type CommitterChangeLogEntry struct {
	Action     string `json:"action"`                // appoint / dismiss
	Source     string `json:"source"`                // manual / star_sync
	OperatedAt string `json:"operated_at"`           // 操作时间 (RFC3339)
	OperatorID *uint  `json:"operator_id,omitempty"` // 操作人用户 ID
	Note       string `json:"note,omitempty"`        // 备注
}

// CreateCommitterInput 手工任命 Committer 入参
type CreateCommitterInput struct {
	UserID       *uint  `json:"user_id"`
	Account      string `json:"account"`
	Role         string `json:"role"`
	PositionType string `json:"position_type"`
	Note         string `json:"note"`
}

// UpdateCommitterInput 更新 Committer 信息入参
type UpdateCommitterInput struct {
	UserID       *uint   `json:"user_id"`
	Role         *string `json:"role"`
	PositionType *string `json:"position_type"`
}

// CommitterFilterOptionsResult Committer 筛选项响应
type CommitterFilterOptionsResult struct {
	PositionTypes []string                `json:"position_types"`
	Departments   []models.DeptOptionItem `json:"departments"`
}

// GateLogItem 富化后的门禁拦截日志项
type GateLogItem struct {
	models.MergeGateLog
	RepoName   string `json:"repo_name,omitempty"`
	RepoURL    string `json:"repo_url,omitempty"`
	UserName   string `json:"user_name,omitempty"`
	EmployeeID string `json:"employee_id,omitempty"`
}

const committerDeptSyncStaleHours = 24

// CommitterService 封装 Committer 个体管理、门禁日志查询清理与 Star 智慧表格全量同步业务
type CommitterService struct {
	committerRepo repositories.CommitterRepository
	userRepo      repositories.UserDeptRepository
	managedRepo   repositories.ManagedRepoRepository
	starClient    star.StarClient
	benchClient   bench.BenchSyncClient
	cache         *CommitterCache
}

// NewCommitterService 构造 Committer 领域服务
func NewCommitterService(
	committerRepo repositories.CommitterRepository,
	userRepo repositories.UserDeptRepository,
	managedRepo repositories.ManagedRepoRepository,
	starClient star.StarClient,
	benchClient bench.BenchSyncClient,
	cache *CommitterCache,
) *CommitterService {
	return &CommitterService{
		committerRepo: committerRepo,
		userRepo:      userRepo,
		managedRepo:   managedRepo,
		starClient:    starClient,
		benchClient:   benchClient,
		cache:         cache,
	}
}

// RefreshCache 从仓储刷新 Committer 内存门禁缓存
func (s *CommitterService) RefreshCache(ctx context.Context) error {
	if s.cache == nil {
		return nil
	}
	return s.cache.Refresh(ctx, s.committerRepo)
}

// ListCommitters 分页查询 Committer 列表
func (s *CommitterService) ListCommitters(ctx context.Context, filter repositories.CommitterListFilter) ([]models.ManagedCommitter, int64, error) {
	items, total, err := s.committerRepo.ListPaginated(ctx, filter)
	if err != nil {
		return nil, 0, svcerr.WrapServiceError(http.StatusInternalServerError, "查询 Committer 列表失败", err)
	}
	return items, total, nil
}

// GetFilterOptions 获取岗位类型与部门树筛选项
func (s *CommitterService) GetFilterOptions(ctx context.Context) (*CommitterFilterOptionsResult, error) {
	positionTypes, err := s.committerRepo.ListDistinctPositionTypes(ctx)
	if err != nil {
		log.Printf("[CommitterService] Warning: failed to query distinct position types: %v", err)
	}
	depts, err := s.userRepo.ListDepartments(ctx)
	if err != nil {
		log.Printf("[CommitterService] Warning: failed to query departments: %v", err)
	}
	deptOpts := make([]models.DeptOptionItem, 0, len(depts))
	for _, d := range depts {
		deptOpts = append(deptOpts, models.DeptOptionItem{
			ID:       d.ID,
			Name:     d.Name,
			ParentID: d.ParentID,
			Level:    d.Level,
			IDPath:   d.IDPath,
			DeptPath: d.DeptPath,
		})
	}
	return &CommitterFilterOptionsResult{
		PositionTypes: positionTypes,
		Departments:   deptOpts,
	}, nil
}

// GetCommitter 获取单个 Committer 详情
func (s *CommitterService) GetCommitter(ctx context.Context, id uint) (*models.ManagedCommitter, error) {
	committer, err := s.committerRepo.FindByIDPreloaded(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Committer 不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询 Committer 失败", err)
	}
	return committer, nil
}

// CreateCommitter 手工任命 Committer 并刷新门禁缓存
func (s *CommitterService) CreateCommitter(ctx context.Context, req CreateCommitterInput, operatorID uint) (*models.ManagedCommitter, error) {
	account := strings.TrimSpace(req.Account)
	if account == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "account 不能为空")
	}

	if existing, err := s.committerRepo.FindByAccount(ctx, account); err == nil && existing != nil {
		return nil, svcerr.NewServiceError(http.StatusConflict, "该 account 的 Committer 已存在")
	}

	now := time.Now()
	committer := &models.ManagedCommitter{
		UserID:       req.UserID,
		Account:      account,
		AppointedAt:  now,
		Status:       "active",
		Role:         req.Role,
		PositionType: req.PositionType,
	}
	opID := operatorID
	appendCommitterChangeLog(committer, CommitterChangeLogEntry{
		Action:     "appoint",
		Source:     "manual",
		OperatedAt: now.Format(time.RFC3339),
		OperatorID: &opID,
		Note:       req.Note,
	})

	if err := s.committerRepo.Create(ctx, committer); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "创建 Committer 失败", err)
	}
	if err := s.RefreshCache(ctx); err != nil {
		log.Printf("[CommitterService] Warning: failed to refresh committer cache after create: %v", err)
	}
	return committer, nil
}

// UpdateCommitter 更新 Committer 信息（保持现网行为：不刷新门禁缓存）
func (s *CommitterService) UpdateCommitter(ctx context.Context, id uint, req UpdateCommitterInput) (*models.ManagedCommitter, *models.ManagedCommitter, error) {
	committer, err := s.committerRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "Committer 不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询 Committer 失败", err)
	}
	before := *committer

	if req.UserID != nil {
		committer.UserID = req.UserID
	}
	if req.Role != nil {
		committer.Role = *req.Role
	}
	if req.PositionType != nil {
		committer.PositionType = *req.PositionType
	}

	if err := s.committerRepo.Save(ctx, committer); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "更新 Committer 失败", err)
	}
	return &before, committer, nil
}

// DeleteCommitter 删除 Committer 记录并刷新门禁缓存
func (s *CommitterService) DeleteCommitter(ctx context.Context, id uint) (*models.ManagedCommitter, error) {
	existing, findErr := s.committerRepo.FindByID(ctx, id)
	if findErr != nil && !errors.Is(findErr, repositories.ErrNotFound) {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询 Committer 失败", findErr)
	}

	rowsAffected, err := s.committerRepo.Delete(ctx, id)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "删除 Committer 失败", err)
	}
	if rowsAffected == 0 {
		return nil, svcerr.NewServiceError(http.StatusNotFound, "Committer 不存在")
	}

	if err := s.RefreshCache(ctx); err != nil {
		log.Printf("[CommitterService] Warning: failed to refresh committer cache after delete: %v", err)
	}
	return existing, nil
}

// DismissCommitter 免职 Committer 并刷新门禁缓存
func (s *CommitterService) DismissCommitter(ctx context.Context, id uint, operatorID uint) (*models.ManagedCommitter, *models.ManagedCommitter, error) {
	committer, err := s.committerRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "Committer 不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询 Committer 失败", err)
	}
	if committer.Status == "deactive" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "该 Committer 已处于免职状态")
	}
	before := *committer

	now := time.Now()
	committer.Status = "deactive"
	committer.DismissedAt = &now
	opID := operatorID
	appendCommitterChangeLog(committer, CommitterChangeLogEntry{
		Action:     "dismiss",
		Source:     "manual",
		OperatedAt: now.Format(time.RFC3339),
		OperatorID: &opID,
	})

	if err := s.committerRepo.Save(ctx, committer); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "免职操作失败", err)
	}
	if err := s.RefreshCache(ctx); err != nil {
		log.Printf("[CommitterService] Warning: failed to refresh committer cache after dismiss: %v", err)
	}
	return &before, committer, nil
}

// ReactivateCommitter 复任 Committer 并刷新门禁缓存
func (s *CommitterService) ReactivateCommitter(ctx context.Context, id uint, operatorID uint) (*models.ManagedCommitter, *models.ManagedCommitter, error) {
	committer, err := s.committerRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "Committer 不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询 Committer 失败", err)
	}
	if committer.Status == "active" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "该 Committer 已处于在任状态")
	}
	before := *committer

	now := time.Now()
	committer.Status = "active"
	committer.AppointedAt = now
	committer.DismissedAt = nil
	opID := operatorID
	appendCommitterChangeLog(committer, CommitterChangeLogEntry{
		Action:     "appoint",
		Source:     "manual",
		OperatedAt: now.Format(time.RFC3339),
		OperatorID: &opID,
	})

	if err := s.committerRepo.Save(ctx, committer); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "复任操作失败", err)
	}
	if err := s.RefreshCache(ctx); err != nil {
		log.Printf("[CommitterService] Warning: failed to refresh committer cache after reactivate: %v", err)
	}
	return &before, committer, nil
}

// ListMergeGateLogs 分页查询并富化门禁拦截日志
func (s *CommitterService) ListMergeGateLogs(ctx context.Context, filter repositories.MergeGateLogFilter) ([]GateLogItem, int64, error) {
	logs, total, err := s.committerRepo.ListMergeGateLogsPaginated(ctx, filter)
	if err != nil {
		return nil, 0, svcerr.WrapServiceError(http.StatusInternalServerError, "查询门禁日志失败", err)
	}

	projectIDSet := make(map[int]bool)
	usernameSet := make(map[string]bool)
	for _, l := range logs {
		projectIDSet[l.ProjectID] = true
		if l.Username != "" {
			usernameSet[l.Username] = true
		}
	}

	projectIDs := make([]uint, 0, len(projectIDSet))
	for pid := range projectIDSet {
		projectIDs = append(projectIDs, uint(pid))
	}
	repoMap := make(map[uint]models.ManagedRepository)
	if len(projectIDs) > 0 && s.managedRepo != nil {
		if repos, rErr := s.managedRepo.ListByIDs(ctx, projectIDs); rErr == nil {
			for _, r := range repos {
				repoMap[r.ID] = r
			}
		}
	}

	usernames := make([]string, 0, len(usernameSet))
	for u := range usernameSet {
		usernames = append(usernames, u)
	}
	type committerWithUser struct {
		Account    string
		UserID     *uint
		UserName   string
		EmployeeID string
	}
	committerMap := make(map[string]committerWithUser)
	if len(usernames) > 0 {
		if committers, cErr := s.committerRepo.ListByAccounts(ctx, usernames); cErr == nil {
			userIDSet := make(map[uint]bool)
			for _, cm := range committers {
				if cm.UserID != nil {
					userIDSet[*cm.UserID] = true
				}
			}
			userIDs := make([]uint, 0, len(userIDSet))
			for uid := range userIDSet {
				userIDs = append(userIDs, uid)
			}
			userMap := make(map[uint]models.User)
			if len(userIDs) > 0 && s.userRepo != nil {
				if users, uErr := s.userRepo.ListUsersByIDs(ctx, userIDs); uErr == nil {
					for _, u := range users {
						userMap[u.ID] = u
					}
				}
			}
			for _, cm := range committers {
				cw := committerWithUser{Account: cm.Account}
				if cm.UserID != nil {
					cw.UserID = cm.UserID
					if u, ok := userMap[*cm.UserID]; ok {
						cw.UserName = u.Name
						cw.EmployeeID = u.EmployeeID
					}
				}
				committerMap[cm.Account] = cw
			}
		}
	}

	items := make([]GateLogItem, 0, len(logs))
	for _, l := range logs {
		item := GateLogItem{MergeGateLog: l}
		if repo, ok := repoMap[uint(l.ProjectID)]; ok {
			item.RepoName = repo.Name
			item.RepoURL = repo.HTTPURL
		}
		if cw, ok := committerMap[l.Username]; ok {
			item.UserName = cw.UserName
			item.EmployeeID = cw.EmployeeID
		}
		items = append(items, item)
	}
	return items, total, nil
}

// ClearMergeGateLogs 清理指定天数之前的门禁拦截日志
func (s *CommitterService) ClearMergeGateLogs(ctx context.Context, days int) (int64, error) {
	if days <= 0 {
		return 0, svcerr.NewServiceError(http.StatusBadRequest, "必须指定保留天数 days (且 days > 0)")
	}
	cutoffTime := time.Now().AddDate(0, 0, -days)
	deleted, err := s.committerRepo.DeleteMergeGateLogsBefore(ctx, cutoffTime)
	if err != nil {
		return 0, svcerr.WrapServiceError(http.StatusInternalServerError, "清理门禁日志失败: "+err.Error(), err)
	}
	return deleted, nil
}

// SyncFromStar 从 Star smartSheet 拉取并同步 Committer 数据到本地，联动 code-bench iData 同步用户部门，完成后刷新门禁缓存
func (s *CommitterService) SyncFromStar(ctx context.Context, headers map[string]string, operatorID uint) (*star.SyncResult, error) {
	if s.starClient == nil {
		return nil, svcerr.NewServiceError(http.StatusInternalServerError, "Star client is not initialized")
	}
	starCommitters, err := s.starClient.FetchAllCommitters(ctx, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("同步失败: %v", err), err)
	}

	result, syncedUserIDs := s.syncCommittersToDB(ctx, starCommitters, operatorID)
	if s.benchClient != nil && len(syncedUserIDs) > 0 {
		deptResp, deptErr := s.benchClient.SyncUserDepartmentsInBench(ctx, syncedUserIDs, committerDeptSyncStaleHours)
		if deptErr != nil {
			log.Printf("[SyncCommitters] Warning: failed to sync user departments via code-bench: %v", deptErr)
			result.DeptFailed = len(syncedUserIDs)
		} else if deptResp != nil {
			result.DeptSyncEnabled = deptResp.Enabled
			result.DeptSynced = deptResp.Synced
			result.DeptSkipped = deptResp.Skipped
			result.DeptFailed = deptResp.Failed
		}
	}
	if cacheErr := s.RefreshCache(ctx); cacheErr != nil {
		log.Printf("[SyncCommitters] Warning: failed to refresh committer cache: %v", cacheErr)
	}
	log.Printf("[SyncCommitters] 同步完成: %+v", result)
	return &result, nil
}

func (s *CommitterService) syncCommittersToDB(ctx context.Context, starCommitters []star.StarCommitterData, operatorID uint) (star.SyncResult, []uint) {
	result := star.SyncResult{TotalSynced: len(starCommitters)}
	starAccounts := make(map[string]bool, len(starCommitters))
	for _, sc := range starCommitters {
		starAccounts[sc.Account] = true
	}

	syncedUserIDs := make([]uint, 0, len(starCommitters))
	seenUserIDs := make(map[uint]struct{}, len(starCommitters))
	recordSyncedUserID := func(uidPtr *uint) {
		if uidPtr == nil || *uidPtr == 0 {
			return
		}
		if _, ok := seenUserIDs[*uidPtr]; ok {
			return
		}
		seenUserIDs[*uidPtr] = struct{}{}
		syncedUserIDs = append(syncedUserIDs, *uidPtr)
	}

	for _, sc := range starCommitters {
		userID, autoCreated := s.matchOrCreateUser(ctx, sc)
		if autoCreated {
			result.AutoCreatedUsers++
		}

		existing, findErr := s.committerRepo.FindByAccount(ctx, sc.Account)
		found := findErr == nil && existing != nil

		appointedAt, parseErr := time.ParseInLocation("2006-01-02 15:04:05", sc.AppointTime, time.Local)
		if parseErr != nil || appointedAt.IsZero() {
			appointedAt = time.Now()
		}

		if !found {
			extID := sc.ID
			opID := operatorID
			committer := models.ManagedCommitter{
				UserID:       userID,
				Account:      sc.Account,
				ExternalID:   &extID,
				AppointedAt:  appointedAt,
				Status:       "active",
				Role:         sc.Role,
				PositionType: sc.Type,
			}
			appendCommitterChangeLog(&committer, CommitterChangeLogEntry{
				Action:     "appoint",
				Source:     "star_sync",
				OperatedAt: time.Now().Format(time.RFC3339),
				OperatorID: &opID,
			})
			if err := s.committerRepo.Create(ctx, &committer); err != nil {
				log.Printf("[SyncCommitters] 创建 Committer 失败 (account=%s): %v", sc.Account, err)
			} else {
				result.New++
			}
			recordSyncedUserID(userID)
		} else {
			committer := *existing
			changed := false
			newStatus := "active"
			if sc.Status != "normal" {
				newStatus = "deactive"
			}
			if committer.ExternalID == nil || *committer.ExternalID != sc.ID {
				extID := sc.ID
				committer.ExternalID = &extID
				changed = true
			}
			if committer.Role != sc.Role {
				committer.Role = sc.Role
				changed = true
			}
			if committer.PositionType != sc.Type {
				committer.PositionType = sc.Type
				changed = true
			}
			if committer.UserID == nil && userID != nil {
				committer.UserID = userID
				changed = true
			}
			if committer.Status != newStatus {
				oldStatus := committer.Status
				committer.Status = newStatus
				opID := operatorID
				if newStatus == "deactive" {
					now := time.Now()
					committer.DismissedAt = &now
					appendCommitterChangeLog(&committer, CommitterChangeLogEntry{
						Action:     "dismiss",
						Source:     "star_sync",
						OperatedAt: time.Now().Format(time.RFC3339),
						OperatorID: &opID,
						Note:       fmt.Sprintf("Star 侧状态变更: %s → %s", oldStatus, sc.Status),
					})
				} else {
					committer.AppointedAt = appointedAt
					committer.DismissedAt = nil
					appendCommitterChangeLog(&committer, CommitterChangeLogEntry{
						Action:     "appoint",
						Source:     "star_sync",
						OperatedAt: time.Now().Format(time.RFC3339),
						OperatorID: &opID,
						Note:       fmt.Sprintf("Star 侧状态恢复: %s → %s", oldStatus, sc.Status),
					})
				}
				changed = true
			}
			if changed {
				if err := s.committerRepo.Save(ctx, &committer); err != nil {
					log.Printf("[SyncCommitters] 更新 Committer 失败 (account=%s): %v", sc.Account, err)
				} else {
					result.Updated++
				}
			}
			if committer.UserID != nil {
				recordSyncedUserID(committer.UserID)
			} else {
				recordSyncedUserID(userID)
			}
		}
	}

	localCommitters, err := s.committerRepo.ListAll(ctx)
	if err != nil {
		log.Printf("[SyncCommitters] Warning: failed to list local committers for dismissal check: %v", err)
		return result, syncedUserIDs
	}
	for i := range localCommitters {
		lc := localCommitters[i]
		if starAccounts[lc.Account] || !isStarSyncedCommitter(&lc) || lc.Status == "deactive" {
			continue
		}
		now := time.Now()
		lc.Status = "deactive"
		lc.DismissedAt = &now
		opID := operatorID
		appendCommitterChangeLog(&lc, CommitterChangeLogEntry{
			Action:     "dismiss",
			Source:     "star_sync",
			OperatedAt: now.Format(time.RFC3339),
			OperatorID: &opID,
			Note:       "Star 侧已移除",
		})
		if saveErr := s.committerRepo.Save(ctx, &lc); saveErr != nil {
			log.Printf("[SyncCommitters] 免职 Committer 失败 (account=%s): %v", lc.Account, saveErr)
		} else {
			result.Dismissed++
		}
	}

	return result, syncedUserIDs
}

func (s *CommitterService) matchOrCreateUser(ctx context.Context, sc star.StarCommitterData) (*uint, bool) {
	employeeNum := star.ExtractEmployeeDigits(sc.Account)
	if employeeNum == "" || s.userRepo == nil {
		return nil, false
	}

	if user, err := s.userRepo.FindUserByEmployeeIDLike(ctx, employeeNum); err == nil && user != nil {
		return &user.ID, false
	}

	email := sc.Account + "@sunlit-cn.com"
	newUser := models.User{
		EmployeeID: sc.Account,
		Name:       sc.Name,
		Email:      email,
		Username:   email,
		Password:   "SSO_USER_NO_PASSWORD",
		RegMethod:  "star_sync",
		IsActive:   true,
	}
	if err := s.userRepo.CreateUser(ctx, &newUser); err != nil {
		log.Printf("[SyncCommitters] 自动创建 User 失败 (account=%s): %v", sc.Account, err)
		return nil, false
	}
	return &newUser.ID, true
}

func appendCommitterChangeLog(committer *models.ManagedCommitter, entry CommitterChangeLogEntry) {
	var entries []CommitterChangeLogEntry
	if len(committer.ChangeLog) > 0 {
		if err := json.Unmarshal(committer.ChangeLog, &entries); err != nil {
			log.Printf("[Committer] Warning: failed unmarshaling change_log for %s: %v", committer.Account, err)
		}
	}
	entries = append(entries, entry)
	raw, err := json.Marshal(entries)
	if err != nil {
		log.Printf("[Committer] Warning: failed marshaling change_log for %s: %v", committer.Account, err)
		return
	}
	committer.ChangeLog = datatypes.JSON(raw)
}

func isStarSyncedCommitter(committer *models.ManagedCommitter) bool {
	var entries []CommitterChangeLogEntry
	if len(committer.ChangeLog) == 0 {
		return false
	}
	if err := json.Unmarshal(committer.ChangeLog, &entries); err != nil {
		return false
	}
	for _, e := range entries {
		if e.Source == "star_sync" {
			return true
		}
	}
	return false
}
