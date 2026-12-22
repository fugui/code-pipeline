package repo

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"code-pipeline/models"
	"code-pipeline/services/clients/bench"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/utils"
	"gorm.io/gorm"
)

// DefaultGroupSyncStepDelay 生产环境每次递归及仓审计间的平滑限流间隔
const DefaultGroupSyncStepDelay = 500 * time.Millisecond

// SyncTask 表示嵌套组后台同步任务
type SyncTask struct {
	GroupID uint
	UserID  uint
}

// GroupSyncQueue 封装带生命周期管理与优雅停机支持的后台同步队列
type GroupSyncQueue struct {
	db            *gorm.DB
	codehubClient codehub.Client
	benchClient   bench.BenchSyncClient
	branchAuditor BranchAuditor
	stepDelay     time.Duration
	queue         chan SyncTask

	mu     sync.Mutex
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewGroupSyncQueue 构造可注入 DB、CodeHub/BenchSync 客户端、BranchAuditor 与节流时延的同步队列
func NewGroupSyncQueue(
	db *gorm.DB,
	codehubClient codehub.Client,
	benchClient bench.BenchSyncClient,
	branchAuditor BranchAuditor,
	stepDelay time.Duration,
) *GroupSyncQueue {
	if stepDelay < 0 {
		stepDelay = 0
	}
	return &GroupSyncQueue{
		db:            db,
		codehubClient: codehubClient,
		benchClient:   benchClient,
		branchAuditor: branchAuditor,
		stepDelay:     stepDelay,
		queue:         make(chan SyncTask, 100),
	}
}

// Enqueue 将嵌套组的同步任务推入后台队列
func (q *GroupSyncQueue) Enqueue(groupID uint, userID uint) error {
	select {
	case q.queue <- SyncTask{GroupID: groupID, UserID: userID}:
		log.Printf("[SyncQueue] Enqueued sync task for group ID %d (UserID: %d)", groupID, userID)
		return nil
	default:
		return errors.New("queue is full")
	}
}

// Start 启动同步队列 Worker 协程，绑定外部上下文并在 Stop() 时可优雅取消
func (q *GroupSyncQueue) Start(ctx context.Context) {
	q.mu.Lock()
	if q.cancel != nil {
		q.mu.Unlock()
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	workerCtx, cancel := context.WithCancel(ctx)
	q.cancel = cancel
	q.wg.Add(1)
	q.mu.Unlock()

	log.Println("[SyncQueue] Starting group sync queue worker...")
	go func() {
		defer q.wg.Done()
		for {
			select {
			case <-workerCtx.Done():
				log.Println("[SyncQueue] Worker stopped")
				return
			case task := <-q.queue:
				q.processTask(workerCtx, task)
			}
		}
	}()
}

// Stop 发送取消信号通知 Worker 停止接收后续任务并中止运行中任务
func (q *GroupSyncQueue) Stop() {
	q.mu.Lock()
	cancel := q.cancel
	q.cancel = nil
	q.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

// Wait 阻塞等待 Worker 协程完全退出
func (q *GroupSyncQueue) Wait() {
	q.wg.Wait()
}

func (q *GroupSyncQueue) processTask(ctx context.Context, task SyncTask) {
	if q.db == nil {
		log.Printf("[SyncQueue] Database is not initialized, skipping sync task for group %d", task.GroupID)
		return
	}
	log.Printf("[SyncQueue] Starting sync task for group %d", task.GroupID)

	var startGroup models.ManagedGroup
	if err := q.db.First(&startGroup, task.GroupID).Error; err != nil {
		log.Printf("[SyncQueue] Error loading root group %d for sync: %v", task.GroupID, err)
		return
	}

	bgCtx := utils.WithRateLimitPriority(ctx, utils.RateLimitPriorityBackground)
	if err := q.syncGroupRecursive(bgCtx, task.GroupID, task.UserID); err != nil {
		log.Printf("[SyncQueue] Error syncing group %d recursively: %v", task.GroupID, err)
	}

	if ctx.Err() != nil {
		return
	}

	now := time.Now()
	if err := q.db.Model(&startGroup).Update("synced_at", &now).Error; err != nil {
		log.Printf("[SyncQueue] Failed to update synced_at for root group %d: %v", task.GroupID, err)
	}
	log.Printf("[SyncQueue] Completed sync task for group %d", task.GroupID)
}

func (q *GroupSyncQueue) waitStepDelay(ctx context.Context) error {
	if q.stepDelay <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	timer := time.NewTimer(q.stepDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// syncGroupRecursive 递归同步组、子组和项目分支数据
func (q *GroupSyncQueue) syncGroupRecursive(ctx context.Context, groupID uint, userID uint) error {
	if q.db == nil {
		return errors.New("database is not initialized")
	}
	if err := q.waitStepDelay(ctx); err != nil {
		return err
	}

	// 检查当前分组是否已经被隐藏。如果是已隐藏分组，不再同步其自身及下面的任何数据
	var group models.ManagedGroup
	if err := q.db.First(&group, groupID).Error; err == nil {
		if group.IsHidden {
			log.Printf("[SyncQueue] Skipping sync for group %d (%s) because it is hidden.", groupID, group.FullPath)
			return nil
		}
	} else {
		return fmt.Errorf("failed to load group %d from database: %w", groupID, err)
	}

	// 1. 同步当前组的直属子组和直属仓库 (使用对比更新)
	if err := q.syncSingleGroupDirect(ctx, groupID, userID); err != nil {
		return fmt.Errorf("failed to sync direct structure for group %d: %w", groupID, err)
	}

	// 2. 查出当前组直属的所有仓库，并同步分支数据
	var repos []models.ManagedRepository
	if err := q.db.Where("managed_group_id = ?", groupID).Find(&repos).Error; err == nil {
		for _, repo := range repos {
			if err := q.waitStepDelay(ctx); err != nil {
				return err
			}

			// 同步项目分支及活跃分支数据统计
			if q.branchAuditor != nil {
				if err := q.branchAuditor.AuditSingleRepoBranches(ctx, repo.ID); err != nil {
					log.Printf("[SyncQueue] Error auditing branch for repo %s (ID: %d): %v", repo.Name, repo.ID, err)
				}
			}
		}
	}

	// 3. 递归查询当前组底下的直属子组，并逐一递归调用
	var subGroups []models.ManagedGroup
	if err := q.db.Where("parent_id = ?", groupID).Find(&subGroups).Error; err == nil {
		for _, sg := range subGroups {
			if err := q.syncGroupRecursive(ctx, sg.ID, userID); err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return err
				}
				log.Printf("[SyncQueue] Recursive sync failed for sub-group %s (ID: %d): %v", sg.FullPath, sg.ID, err)
			}
		}
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}

	// 4. 更新当前嵌套组（自身及子组节点）的同步状态
	now := time.Now()
	if err := q.db.Model(&group).Update("synced_at", &now).Error; err != nil {
		log.Printf("[SyncQueue] Failed to update synced_at for group %d: %v", groupID, err)
	}

	return nil
}

// syncSingleGroupDirect 同步单个嵌套组的直属子组和仓库 (核心差集比对与更新)
func (q *GroupSyncQueue) syncSingleGroupDirect(ctx context.Context, groupID uint, userID uint) error {
	if q.db == nil {
		return errors.New("database is not initialized")
	}
	if q.codehubClient == nil {
		return errors.New("codehub client is not initialized")
	}

	var startGroup models.ManagedGroup
	if err := q.db.First(&startGroup, groupID).Error; err != nil {
		return err
	}

	// 1. 从远程拉取直属项目和直属子群组
	remotes, err := q.codehubClient.GetRemoteProjects(ctx, startGroup.ID)
	if err != nil {
		return fmt.Errorf("failed to fetch remote projects: %w", err)
	}

	subgroups, err := q.codehubClient.GetRemoteSubgroups(ctx, startGroup.ID)
	if err != nil {
		return fmt.Errorf("failed to fetch remote subgroups: %w", err)
	}

	// 2. 开启事务进行比对更新与删除
	tx := q.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// 2.1 直属仓库比对
	remoteRepoIDs := make([]uint, 0, len(remotes))
	for _, rp := range remotes {
		remoteRepoIDs = append(remoteRepoIDs, rp.ID)
	}

	var localRepos []models.ManagedRepository
	if err := tx.Where("managed_group_id = ?", startGroup.ID).Find(&localRepos).Error; err != nil {
		tx.Rollback()
		return err
	}

	remoteRepoIDMap := make(map[uint]bool)
	for _, rid := range remoteRepoIDs {
		remoteRepoIDMap[rid] = true
	}

	var deletedRepoIDs []uint
	var deletedBenchProjectIDs []string
	deletedBenchRepoIDs := make(map[string]uint)
	var changedSyncRepoIDs []uint
	benchIdx := loadBenchLinkageIndexFromDB(ctx, tx)
	for _, lr := range localRepos {
		if !remoteRepoIDMap[lr.ID] {
			deletedRepoIDs = append(deletedRepoIDs, lr.ID)
			if br, _ := benchIdx.Match(lr); IsBenchRepoManaged(br) {
				pid := strconv.FormatUint(uint64(lr.ID), 10)
				deletedBenchProjectIDs = append(deletedBenchProjectIDs, pid)
				if strings.TrimSpace(br.ProjectID) == "" {
					deletedBenchRepoIDs[pid] = br.ID
				}
			}
		}
	}

	if len(deletedRepoIDs) > 0 {
		if err := tx.Where("managed_repository_id IN ?", deletedRepoIDs).Delete(&models.ManagedBranchMonitor{}).Error; err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Where("source_type = 'repository' AND source_id IN ?", deletedRepoIDs).Delete(&models.ManagedMemberAccess{}).Error; err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Where("id IN ?", deletedRepoIDs).Delete(&models.ManagedRepository{}).Error; err != nil {
			tx.Rollback()
			return err
		}
	}

	for _, rp := range remotes {
		sshURL := rp.SSHURL
		if sshURL == "" {
			sshURL = rp.SSHURLToRepo
		}
		httpURL := rp.HTTPURL
		if httpURL == "" {
			httpURL = rp.HTTPURLToRepo
		}

		var existing models.ManagedRepository
		errDb := tx.Where("id = ?", rp.ID).First(&existing).Error
		if errDb == nil {
			changed := existing.Name != rp.Name ||
				existing.SSHURL != sshURL ||
				existing.HTTPURL != httpURL ||
				existing.ManagedGroupID != startGroup.ID ||
				(rp.Archived && !existing.IsArchived) ||
				existing.BenchSyncStatus == "failed"

			updates := map[string]interface{}{
				"name":             rp.Name,
				"ssh_url":          sshURL,
				"http_url":         httpURL,
				"managed_group_id": startGroup.ID,
			}
			if rp.Archived {
				updates["is_archived"] = true
				updates["is_active"] = false
				updates["is_hidden"] = true
			}
			if err := tx.Model(&existing).Updates(updates).Error; err != nil {
				tx.Rollback()
				return err
			}
			if changed {
				if br, _ := benchIdx.Match(existing); IsBenchRepoManaged(br) {
					changedSyncRepoIDs = append(changedSyncRepoIDs, existing.ID)
				}
			}
		} else {
			newRepo := models.ManagedRepository{
				ID:             rp.ID,
				ManagedGroupID: startGroup.ID,
				Name:           rp.Name,
				SSHURL:         sshURL,
				HTTPURL:        httpURL,
				OwnerID:        userID,
				IsActive:       !rp.Archived,
				IsArchived:     rp.Archived,
				IsHidden:       rp.Archived,
				CreatedAt:      time.Now(),
			}
			if err := tx.Create(&newRepo).Error; err != nil {
				tx.Rollback()
				return err
			}
		}
	}

	// 2.2 直属子组比对
	remoteSubgroupIDs := make([]uint, 0, len(subgroups))
	for _, sub := range subgroups {
		remoteSubgroupIDs = append(remoteSubgroupIDs, sub.ID)
	}

	var localSubgroups []models.ManagedGroup
	if err := tx.Where("parent_id = ?", startGroup.ID).Find(&localSubgroups).Error; err != nil {
		tx.Rollback()
		return err
	}

	remoteSubgroupIDMap := make(map[uint]bool)
	for _, sgid := range remoteSubgroupIDs {
		remoteSubgroupIDMap[sgid] = true
	}

	var deletedSubgroupIDs []uint
	for _, lsg := range localSubgroups {
		if !remoteSubgroupIDMap[lsg.ID] {
			deletedSubgroupIDs = append(deletedSubgroupIDs, lsg.ID)
		}
	}

	if len(deletedSubgroupIDs) > 0 {
		var allDeletedGroupIDs []uint
		allDeletedGroupIDs = append(allDeletedGroupIDs, deletedSubgroupIDs...)

		for _, dsgID := range deletedSubgroupIDs {
			var dsg models.ManagedGroup
			if err := tx.First(&dsg, dsgID).Error; err == nil {
				var descGroupIDs []uint
				likePattern := dsg.FullPath + "/%"
				if err := tx.Model(&models.ManagedGroup{}).
					Where("full_path LIKE ?", likePattern).
					Pluck("id", &descGroupIDs).Error; err == nil {
					allDeletedGroupIDs = append(allDeletedGroupIDs, descGroupIDs...)
				}
			}
		}

		if len(allDeletedGroupIDs) > 0 {
			var subRepoIDs []uint
			if err := tx.Model(&models.ManagedRepository{}).
				Where("managed_group_id IN ?", allDeletedGroupIDs).
				Pluck("id", &subRepoIDs).Error; err != nil {
				tx.Rollback()
				return err
			}

			if len(subRepoIDs) > 0 {
				var subRepos []models.ManagedRepository
				if err := tx.Select("id, ssh_url, http_url").Where("id IN ?", subRepoIDs).Find(&subRepos).Error; err == nil {
					for _, sr := range subRepos {
						if br, _ := benchIdx.Match(sr); IsBenchRepoManaged(br) {
							pid := strconv.FormatUint(uint64(sr.ID), 10)
							deletedBenchProjectIDs = append(deletedBenchProjectIDs, pid)
							if strings.TrimSpace(br.ProjectID) == "" {
								deletedBenchRepoIDs[pid] = br.ID
							}
						}
					}
				}
				if err := tx.Where("managed_repository_id IN ?", subRepoIDs).Delete(&models.ManagedBranchMonitor{}).Error; err != nil {
					tx.Rollback()
					return err
				}
				if err := tx.Where("source_type = 'repository' AND source_id IN ?", subRepoIDs).Delete(&models.ManagedMemberAccess{}).Error; err != nil {
					tx.Rollback()
					return err
				}
				if err := tx.Where("id IN ?", subRepoIDs).Delete(&models.ManagedRepository{}).Error; err != nil {
					tx.Rollback()
					return err
				}
			}

			if err := tx.Where("source_type = 'group' AND source_id IN ?", allDeletedGroupIDs).Delete(&models.ManagedMemberAccess{}).Error; err != nil {
				tx.Rollback()
				return err
			}
			if err := tx.Where("id IN ?", allDeletedGroupIDs).Delete(&models.ManagedGroup{}).Error; err != nil {
				tx.Rollback()
				return err
			}
		}
	}

	for _, sub := range subgroups {
		var fullPath string
		if startGroup.FullPath != "" {
			fullPath = startGroup.FullPath + "/" + sub.Path
		} else {
			fullPath = sub.Path
		}

		var existingGroup models.ManagedGroup
		errDb := tx.Where("id = ?", sub.ID).First(&existingGroup).Error
		if errDb == nil {
			pID := startGroup.ID
			if err := tx.Model(&existingGroup).Updates(models.ManagedGroup{
				Name:     sub.Name,
				Path:     sub.Path,
				FullPath: fullPath,
				ParentID: &pID,
			}).Error; err != nil {
				tx.Rollback()
				return err
			}
		} else {
			pID := startGroup.ID
			newGroup := models.ManagedGroup{
				ID:        sub.ID,
				Name:      sub.Name,
				Path:      sub.Path,
				FullPath:  fullPath,
				ParentID:  &pID,
				CreatedAt: time.Now(),
			}
			if err := tx.Create(&newGroup).Error; err != nil {
				tx.Rollback()
				return err
			}
		}
	}

	if err := tx.Commit().Error; err != nil {
		return err
	}

	// 事务提交后再执行外部 HTTP 增量推送（严禁在事务内发起 HTTP 请求）
	if q.benchClient != nil {
		if len(changedSyncRepoIDs) > 0 {
			if _, syncErr := q.benchClient.SyncManagedRepoIDsToBench(ctx, changedSyncRepoIDs, ""); syncErr != nil {
				log.Printf("[SyncQueue] Warning: failed incremental bench sync for group %d: %v", groupID, syncErr)
			}
		}
		if len(deletedBenchProjectIDs) > 0 {
			if _, deactErr := q.benchClient.DeactivateManagedReposInBench(ctx, deletedBenchProjectIDs, deletedBenchRepoIDs, "远程仓库在托管平台已删除", ""); deactErr != nil {
				log.Printf("[SyncQueue] Warning: failed bench deactivation for deleted repos in group %d: %v", groupID, deactErr)
			}
		}
	}

	return nil
}
