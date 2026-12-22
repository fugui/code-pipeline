package governance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"

	"gorm.io/datatypes"
)

// BranchCleanupFilter 定义 R3 跨仓批量分支清理圈选条件
type BranchCleanupFilter struct {
	ManagedGroupIDs []uint `json:"managed_group_ids"`
	DepartmentIDs   []uint `json:"department_ids"`
	RepoIDs         []uint `json:"repo_ids"`
	MinStaleDays    int    `json:"min_stale_days"`
}

// CreateBranchCleanupJobInput 定义创建批量清理任务入参（必须显式确认 confirm_execute=true）
type CreateBranchCleanupJobInput struct {
	BranchCleanupFilter
	ConfirmExecute bool `json:"confirm_execute"`
}

// BranchCleanupCandidate 描述单条即将清理的分支快照预览
type BranchCleanupCandidate struct {
	ManagedRepositoryID uint      `json:"managed_repository_id"`
	RepoName            string    `json:"repo_name"`
	RepoURL             string    `json:"repo_url,omitempty"`
	GroupPath           string    `json:"group_path"`
	BranchName          string    `json:"branch_name"`
	CommitHash          string    `json:"commit_hash"`
	LastAuthor          string    `json:"last_author"`
	LastAuthorEmail     string    `json:"last_author_email"`
	LastCommitTime      time.Time `json:"last_commit_time"`
	StaleDays           int       `json:"stale_days"`
}

// BranchCleanupDryRunResult 封装 Dry-Run 预览结果与安全排除统计
type BranchCleanupDryRunResult struct {
	Candidates             []BranchCleanupCandidate `json:"candidates"`
	TotalRepos             int                      `json:"total_repos"`
	TotalBranches          int                      `json:"total_branches"`
	ExcludedProtectedCount int                      `json:"excluded_protected_count"`
	ExcludedWhitelistCount int                      `json:"excluded_whitelist_count"`
	ExcludedRecentCount    int                      `json:"excluded_recent_count"`
}

// BranchCleanupJobDetail 封装批量清理任务头与逐分支明细
type BranchCleanupJobDetail struct {
	Job   *models.BranchCleanupJob   `json:"job"`
	Items []models.BranchCleanupItem `json:"items"`
}

// BranchCleanupJobListResult 封装清理任务分页列表
type BranchCleanupJobListResult struct {
	Items    []models.BranchCleanupJob `json:"items"`
	Total    int64                     `json:"total"`
	Page     int                       `json:"page"`
	PageSize int                       `json:"page_size"`
}

var builtinProtectedBranchPatterns = []string{
	"master",
	"main",
	"develop",
	"release/*",
	"hotfix/*",
}

// IsProtectedBranchForCleanup 判定分支是否命中安全保护红线（Fail-Closed：受保护/默认分支/白名单均禁止清理）
func IsProtectedBranchForCleanup(branchName, defaultBranch string, isProtected bool, extraWhitelist []string) (bool, string) {
	name := strings.TrimSpace(branchName)
	if name == "" {
		return true, "empty_branch"
	}
	if isProtected {
		return true, "protected"
	}
	def := strings.TrimSpace(defaultBranch)
	if def == "" {
		def = "master"
	}
	if strings.EqualFold(name, def) {
		return true, "default_branch"
	}

	allPatterns := make([]string, 0, len(builtinProtectedBranchPatterns)+len(extraWhitelist))
	allPatterns = append(allPatterns, builtinProtectedBranchPatterns...)
	allPatterns = append(allPatterns, extraWhitelist...)

	lowerName := strings.ToLower(name)
	for _, rawPat := range allPatterns {
		pat := strings.ToLower(strings.TrimSpace(rawPat))
		if pat == "" {
			continue
		}
		if pat == lowerName {
			return true, "whitelist"
		}
		if matched, err := path.Match(pat, lowerName); err == nil && matched {
			return true, "whitelist"
		}
		if strings.HasSuffix(pat, "/*") {
			prefix := strings.TrimSuffix(pat, "*")
			if strings.HasPrefix(lowerName, prefix) {
				return true, "whitelist"
			}
		}
	}
	return false, ""
}

// DryRunBranchCleanup 按筛选条件圈选 merged_stale 分支并执行严格白名单安全过滤
func (s *Service) DryRunBranchCleanup(ctx context.Context, filter BranchCleanupFilter) (*BranchCleanupDryRunResult, error) {
	minStaleDays := filter.MinStaleDays
	if minStaleDays < 7 {
		minStaleDays = 7
	}

	repos, err := s.managedRepo.List(ctx, repositories.ManagedRepoListFilter{
		IncludeArchived: false,
		IncludeHidden:   false,
	})
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询被管代码仓失败", err)
	}

	groupFilter := make(map[uint]bool, len(filter.ManagedGroupIDs))
	for _, id := range filter.ManagedGroupIDs {
		if id > 0 {
			groupFilter[id] = true
		}
	}
	deptFilter := make(map[uint]bool, len(filter.DepartmentIDs))
	for _, id := range filter.DepartmentIDs {
		if id > 0 {
			deptFilter[id] = true
		}
	}
	repoFilter := make(map[uint]bool, len(filter.RepoIDs))
	for _, id := range filter.RepoIDs {
		if id > 0 {
			repoFilter[id] = true
		}
	}

	repoMap := make(map[uint]models.ManagedRepository, len(repos))
	targetRepoIDs := make([]uint, 0, len(repos))
	for _, r := range repos {
		if len(groupFilter) > 0 && !groupFilter[r.ManagedGroupID] {
			continue
		}
		if len(deptFilter) > 0 && (r.DepartmentID == nil || !deptFilter[*r.DepartmentID]) {
			continue
		}
		if len(repoFilter) > 0 && !repoFilter[r.ID] {
			continue
		}
		repoMap[r.ID] = r
		targetRepoIDs = append(targetRepoIDs, r.ID)
	}

	out := &BranchCleanupDryRunResult{
		Candidates: []BranchCleanupCandidate{},
	}
	if len(targetRepoIDs) == 0 {
		return out, nil
	}

	// 严格限定仅查询 status='merged_stale'（unmerged_stale 绝对不进入批量清理）
	monitors, err := s.govRepo.ListBranchMonitorsByStatuses(ctx, targetRepoIDs, []string{"merged_stale"})
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询待清理分支清单失败", err)
	}

	now := time.Now().UTC()
	cutoff := now.Add(-time.Duration(minStaleDays) * 24 * time.Hour)
	whitelist := s.effectiveCleanupWhitelist()
	matchedRepos := make(map[uint]bool)

	for _, mon := range monitors {
		repo, ok := repoMap[mon.ManagedRepositoryID]
		if !ok {
			continue
		}
		blocked, reason := IsProtectedBranchForCleanup(mon.BranchName, repo.DefaultBranch, mon.IsProtected, whitelist)
		if blocked {
			if reason == "protected" {
				out.ExcludedProtectedCount++
			} else {
				out.ExcludedWhitelistCount++
			}
			continue
		}
		if mon.LastCommitTime.After(cutoff) {
			out.ExcludedRecentCount++
			continue
		}
		staleDays := int(now.Sub(mon.LastCommitTime).Hours() / 24)
		if staleDays < 0 {
			staleDays = 0
		}
		groupPath := repo.ManagedGroup.FullPath
		if strings.TrimSpace(groupPath) == "" {
			groupPath = repo.ManagedGroup.Name
		}
		out.Candidates = append(out.Candidates, BranchCleanupCandidate{
			ManagedRepositoryID: repo.ID,
			RepoName:            repo.Name,
			RepoURL:             firstNonEmptyRepoURL(repo.HTTPURL, repo.SSHURL),
			GroupPath:           groupPath,
			BranchName:          mon.BranchName,
			CommitHash:          mon.LastCommitHash,
			LastAuthor:          mon.LastAuthor,
			LastAuthorEmail:     mon.LastAuthorEmail,
			LastCommitTime:      mon.LastCommitTime,
			StaleDays:           staleDays,
		})
		matchedRepos[repo.ID] = true
	}

	out.TotalRepos = len(matchedRepos)
	out.TotalBranches = len(out.Candidates)
	return out, nil
}

// CreateAndStartBranchCleanupJob 创建跨仓批量清理任务单（逐分支快照）并提交至 Worker 池异步执行
func (s *Service) CreateAndStartBranchCleanupJob(
	ctx context.Context,
	operatorID uint,
	operatorName string,
	req CreateBranchCleanupJobInput,
) (*models.BranchCleanupJob, error) {
	if !req.ConfirmExecute {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "必须先预览清单并显式确认 confirm_execute=true 才可执行批量清理")
	}

	dryRun, err := s.DryRunBranchCleanup(ctx, req.BranchCleanupFilter)
	if err != nil {
		return nil, err
	}
	if len(dryRun.Candidates) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "当前筛选条件下没有可安全清理的已合并陈旧分支")
	}

	filterBytes, err := json.Marshal(req.BranchCleanupFilter)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化清理筛选条件失败", err)
	}

	now := time.Now().UTC()
	job := &models.BranchCleanupJob{
		OperatorID:     operatorID,
		OperatorName:   strings.TrimSpace(operatorName),
		Status:         models.BranchCleanupJobPending,
		FilterSnapshot: datatypes.JSON(filterBytes),
		TotalBranches:  len(dryRun.Candidates),
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	items := make([]models.BranchCleanupItem, 0, len(dryRun.Candidates))
	for _, c := range dryRun.Candidates {
		items = append(items, models.BranchCleanupItem{
			ManagedRepositoryID: c.ManagedRepositoryID,
			RepoName:            c.RepoName,
			BranchName:          c.BranchName,
			CommitHash:          c.CommitHash,
			LastAuthor:          c.LastAuthor,
			LastAuthorEmail:     c.LastAuthorEmail,
			LastCommitTime:      c.LastCommitTime,
			Status:              models.BranchCleanupItemPending,
			CreatedAt:           now,
			UpdatedAt:           now,
		})
	}

	if err := s.govRepo.CreateCleanupJob(ctx, job, items); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "创建批量清理任务失败", err)
	}

	s.launchCleanupJobWorker(job.ID)
	return job, nil
}

func (s *Service) launchCleanupJobWorker(jobID uint) {
	s.cleanupMu.Lock()
	if s.cleanupRootCtx == nil {
		s.cleanupRootCtx, s.cleanupRootCancel = context.WithCancel(context.Background())
	}
	if s.cleanupJobCancels == nil {
		s.cleanupJobCancels = make(map[uint]context.CancelFunc)
	}
	jobCtx, cancel := context.WithCancel(s.cleanupRootCtx)
	s.cleanupJobCancels[jobID] = cancel
	s.cleanupWG.Add(1)
	s.cleanupMu.Unlock()

	go func() {
		defer s.cleanupWG.Done()
		defer func() {
			cancel()
			s.cleanupMu.Lock()
			delete(s.cleanupJobCancels, jobID)
			s.cleanupMu.Unlock()
		}()
		s.executeCleanupJob(jobCtx, jobID)
	}()
}

func (s *Service) executeCleanupJob(ctx context.Context, jobID uint) {
	persistCtx := context.Background()
	startedAt := time.Now().UTC()
	if err := s.govRepo.UpdateCleanupJobFields(persistCtx, jobID, map[string]interface{}{
		"status":     models.BranchCleanupJobRunning,
		"started_at": startedAt,
		"updated_at": startedAt,
	}); err != nil {
		log.Printf("[BranchCleanupJob] 更新任务 %d running 失败: %v", jobID, err)
	}

	allItems, err := s.govRepo.ListCleanupItemsByJobID(persistCtx, jobID)
	if err != nil {
		finishedAt := time.Now().UTC()
		if updErr := s.govRepo.UpdateCleanupJobFields(persistCtx, jobID, map[string]interface{}{
			"status":        models.BranchCleanupJobFailed,
			"error_message": err.Error(),
			"finished_at":   finishedAt,
			"updated_at":    finishedAt,
		}); updErr != nil {
			log.Printf("[BranchCleanupJob] 回写任务 %d 失败状态出错: %v", jobID, updErr)
		}
		return
	}

	var (
		pendingItems   []models.BranchCleanupItem
		alreadySuccess int64
	)
	for _, it := range allItems {
		switch it.Status {
		case models.BranchCleanupItemPending:
			pendingItems = append(pendingItems, it)
		case models.BranchCleanupItemDeleted, models.BranchCleanupItemRestored, models.BranchCleanupItemSkipped:
			alreadySuccess++
		}
	}

	bgCtx := utils.WithRateLimitPriority(ctx, utils.RateLimitPriorityBackground)
	concurrency := s.effectiveCleanupConcurrency()
	sem := make(chan struct{}, concurrency)
	var (
		wg            sync.WaitGroup
		completed     atomic.Int64
		successCount  atomic.Int64
		failCount     atomic.Int64
		touchedReposM sync.Mutex
		touchedRepos  = make(map[uint]bool)
	)
	completed.Store(alreadySuccess)
	successCount.Store(alreadySuccess)

	for i := range pendingItems {
		if ctx.Err() != nil {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			select {
			case <-sem:
			default:
			}
			break
		}

		item := pendingItems[i]
		wg.Add(1)
		go func(it models.BranchCleanupItem) {
			defer wg.Done()
			defer func() { <-sem }()

			now := time.Now().UTC()
			if s.codehubClient == nil {
				failCount.Add(1)
				completed.Add(1)
				if updErr := s.govRepo.UpdateCleanupItemFields(persistCtx, it.ID, map[string]interface{}{
					"status":        models.BranchCleanupItemFailed,
					"error_message": "codehub client not initialized",
					"executed_at":   now,
					"updated_at":    now,
				}); updErr != nil {
					log.Printf("[BranchCleanupJob] 更新明细 %d 失败状态出错: %v", it.ID, updErr)
				}
				return
			}

			projectID := strconv.FormatUint(uint64(it.ManagedRepositoryID), 10)
			delErr := s.codehubClient.DeleteRemoteBranch(bgCtx, projectID, it.BranchName)
			if delErr != nil {
				failCount.Add(1)
				if updErr := s.govRepo.UpdateCleanupItemFields(persistCtx, it.ID, map[string]interface{}{
					"status":        models.BranchCleanupItemFailed,
					"error_message": delErr.Error(),
					"executed_at":   now,
					"updated_at":    now,
				}); updErr != nil {
					log.Printf("[BranchCleanupJob] 更新明细 %d 失败状态出错: %v", it.ID, updErr)
				}
			} else {
				successCount.Add(1)
				touchedReposM.Lock()
				touchedRepos[it.ManagedRepositoryID] = true
				touchedReposM.Unlock()
				if updErr := s.govRepo.UpdateCleanupItemFields(persistCtx, it.ID, map[string]interface{}{
					"status":        models.BranchCleanupItemDeleted,
					"error_message": "",
					"executed_at":   now,
					"updated_at":    now,
				}); updErr != nil {
					log.Printf("[BranchCleanupJob] 更新明细 %d 成功状态出错: %v", it.ID, updErr)
				}
			}
			cVal := completed.Add(1)
			if cVal%10 == 0 {
				if updErr := s.govRepo.UpdateCleanupJobFields(persistCtx, jobID, map[string]interface{}{
					"completed_branches": int(cVal),
					"success_count":      int(successCount.Load()),
					"fail_count":         int(failCount.Load()),
					"updated_at":         time.Now().UTC(),
				}); updErr != nil {
					log.Printf("[BranchCleanupJob] 刷新任务 %d 进度出错: %v", jobID, updErr)
				}
			}
		}(item)
	}

	wg.Wait()

	// 执行完成后为受影响仓库去重刷新分支审计缓存
	if s.branchAuditor != nil && ctx.Err() == nil {
		for repoID := range touchedRepos {
			if auditErr := s.branchAuditor.AuditSingleRepoBranches(bgCtx, repoID); auditErr != nil {
				log.Printf("[BranchCleanupJob] 清理后刷新仓库 %d 分支审计缓存告警: %v", repoID, auditErr)
			}
		}
	}

	finishedAt := time.Now().UTC()
	finalStatus := models.BranchCleanupJobCompleted
	errMsg := ""
	sVal := int(successCount.Load())
	fVal := int(failCount.Load())
	if ctx.Err() != nil {
		finalStatus = models.BranchCleanupJobCancelled
		errMsg = "任务已被取消"
	} else if fVal > 0 && sVal > 0 {
		finalStatus = models.BranchCleanupJobPartialFailed
		errMsg = fmt.Sprintf("%d 条分支清理失败，可点击重试失败项", fVal)
	} else if fVal > 0 && sVal == 0 {
		finalStatus = models.BranchCleanupJobFailed
		errMsg = fmt.Sprintf("全部 %d 条分支清理失败", fVal)
	}

	if updErr := s.govRepo.UpdateCleanupJobFields(persistCtx, jobID, map[string]interface{}{
		"status":             finalStatus,
		"completed_branches": int(completed.Load()),
		"success_count":      sVal,
		"fail_count":         fVal,
		"error_message":      errMsg,
		"finished_at":        finishedAt,
		"updated_at":         finishedAt,
	}); updErr != nil {
		log.Printf("[BranchCleanupJob] 回写任务 %d 终态失败: %v", jobID, updErr)
	}
}

// ListBranchCleanupJobs 分页查询跨仓批量分支清理任务历史
func (s *Service) ListBranchCleanupJobs(ctx context.Context, page, pageSize int) (*BranchCleanupJobListResult, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 25
	}
	items, total, err := s.govRepo.ListCleanupJobs(ctx, page, pageSize)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询清理任务列表失败", err)
	}
	if items == nil {
		items = []models.BranchCleanupJob{}
	}
	return &BranchCleanupJobListResult{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

// GetBranchCleanupJobDetail 查询清理任务详情及逐分支快照列表
func (s *Service) GetBranchCleanupJobDetail(ctx context.Context, jobID uint) (*BranchCleanupJobDetail, error) {
	job, err := s.govRepo.FindCleanupJobByID(ctx, jobID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "批量清理任务不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询批量清理任务失败", err)
	}
	items, err := s.govRepo.ListCleanupItemsByJobID(ctx, jobID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询清理明细失败", err)
	}
	if items == nil {
		items = []models.BranchCleanupItem{}
	}
	if len(items) > 0 && s.managedRepo != nil {
		repoIDs := make([]uint, 0, len(items))
		for _, it := range items {
			repoIDs = append(repoIDs, it.ManagedRepositoryID)
		}
		urlMap := resolveRepoURLMap(ctx, s.managedRepo, repoIDs)
		for i := range items {
			items[i].RepoURL = urlMap[items[i].ManagedRepositoryID]
		}
	}
	return &BranchCleanupJobDetail{Job: job, Items: items}, nil
}

// CancelBranchCleanupJob 取消排队或执行中的批量清理任务
func (s *Service) CancelBranchCleanupJob(ctx context.Context, jobID uint) (*models.BranchCleanupJob, error) {
	job, err := s.govRepo.FindCleanupJobByID(ctx, jobID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "批量清理任务不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询批量清理任务失败", err)
	}
	if job.Status == models.BranchCleanupJobCancelled {
		return job, nil
	}
	if job.Status != models.BranchCleanupJobPending && job.Status != models.BranchCleanupJobRunning {
		return nil, svcerr.NewServiceError(http.StatusConflict, "清理任务已结束，无法取消")
	}

	s.cleanupMu.Lock()
	cancelFn := s.cleanupJobCancels[jobID]
	s.cleanupMu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}

	now := time.Now().UTC()
	if err := s.govRepo.UpdateCleanupJobFields(ctx, jobID, map[string]interface{}{
		"status":        models.BranchCleanupJobCancelled,
		"error_message": "管理员手动取消清理任务",
		"finished_at":   now,
		"updated_at":    now,
	}); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "取消清理任务失败", err)
	}
	updated, err := s.govRepo.FindCleanupJobByID(ctx, jobID)
	if err != nil {
		job.Status = models.BranchCleanupJobCancelled
		return job, nil
	}
	return updated, nil
}

// RetryBranchCleanupJob 仅重置清理任务中的失败明细为 pending 并重新执行
func (s *Service) RetryBranchCleanupJob(ctx context.Context, jobID uint) (*models.BranchCleanupJob, error) {
	job, err := s.govRepo.FindCleanupJobByID(ctx, jobID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "批量清理任务不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询批量清理任务失败", err)
	}
	if job.Status == models.BranchCleanupJobPending || job.Status == models.BranchCleanupJobRunning {
		return nil, svcerr.NewServiceError(http.StatusConflict, "任务正在执行中，无需重试")
	}

	items, err := s.govRepo.ListCleanupItemsByJobID(ctx, jobID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询清理明细失败", err)
	}

	resetCount := 0
	now := time.Now().UTC()
	for _, it := range items {
		if it.Status == models.BranchCleanupItemFailed {
			if err := s.govRepo.UpdateCleanupItemFields(ctx, it.ID, map[string]interface{}{
				"status":        models.BranchCleanupItemPending,
				"error_message": "",
				"updated_at":    now,
			}); err != nil {
				return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "重置失败明细状态失败", err)
			}
			resetCount++
		}
	}
	if resetCount == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "该清理任务没有需要重试的失败分支")
	}

	if err := s.govRepo.UpdateCleanupJobFields(ctx, jobID, map[string]interface{}{
		"status":        models.BranchCleanupJobPending,
		"fail_count":    0,
		"error_message": "",
		"finished_at":   nil,
		"updated_at":    now,
	}); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "重置清理任务状态失败", err)
	}

	s.launchCleanupJobWorker(jobID)
	updated, err := s.govRepo.FindCleanupJobByID(ctx, jobID)
	if err != nil {
		return job, nil
	}
	return updated, nil
}

// RestoreCleanupBranchItem 根据清理前快照中的 commit_hash 在远端按分支名重建恢复分支
func (s *Service) RestoreCleanupBranchItem(ctx context.Context, itemID, operatorID uint) (*models.BranchCleanupItem, error) {
	item, err := s.govRepo.FindCleanupItemByID(ctx, itemID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "清理明细记录不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询清理明细失败", err)
	}
	if item.Status != models.BranchCleanupItemDeleted {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "仅支持恢复状态为 deleted 的已清理分支")
	}
	if strings.TrimSpace(item.CommitHash) == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "该分支缺少清理前 commit_hash 快照，无法自动恢复")
	}
	if s.codehubClient == nil {
		return nil, svcerr.NewServiceError(http.StatusServiceUnavailable, "CodeHub 客户端未初始化")
	}

	projectID := strconv.FormatUint(uint64(item.ManagedRepositoryID), 10)
	if err := s.codehubClient.CreateRemoteBranch(ctx, projectID, item.BranchName, item.CommitHash); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("恢复分支 %s 失败: %v", item.BranchName, err), err)
	}

	now := time.Now().UTC()
	var restoredBy *uint
	if operatorID > 0 {
		uid := operatorID
		restoredBy = &uid
	}
	if err := s.govRepo.UpdateCleanupItemFields(ctx, item.ID, map[string]interface{}{
		"status":      models.BranchCleanupItemRestored,
		"restored_at": now,
		"restored_by": restoredBy,
		"updated_at":  now,
	}); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "更新分支恢复状态失败", err)
	}

	if s.branchAuditor != nil {
		if auditErr := s.branchAuditor.AuditSingleRepoBranches(ctx, item.ManagedRepositoryID); auditErr != nil {
			log.Printf("[BranchCleanupRestore] 恢复分支后刷新仓库 %d 分支审计缓存告警: %v", item.ManagedRepositoryID, auditErr)
		}
	}

	updated, err := s.govRepo.FindCleanupItemByID(ctx, item.ID)
	if err != nil {
		item.Status = models.BranchCleanupItemRestored
		item.RestoredAt = &now
		item.RestoredBy = restoredBy
		return item, nil
	}
	return updated, nil
}
