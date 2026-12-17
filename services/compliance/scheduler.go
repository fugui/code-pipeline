package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

const (
	defaultAuditRepoTimeout           = 20 * time.Second
	defaultAuditBaseBackoff           = 200 * time.Millisecond
	defaultAudit429Backoff            = 5 * time.Second
	defaultAuditRetryCount            = 2
	defaultAuditConcurrency           = 10
	defaultSnapshotRetention          = 90
	defaultAuditProgressFlushInterval = 3 * time.Second
	defaultAuditProgressFlushBatch    = 20
	defaultAuthDeniedCircuitThreshold = 30

	interruptedAuditJobReason = "服务重启，上次巡检任务已异常中断"
	manualCancelAuditReason   = "管理员手动取消巡检任务"
	shutdownCancelAuditReason = "服务停止，巡检任务已取消"
)

// BranchAuditor 定义定时巡检所需的分支活跃度审计消费端接口
type BranchAuditor interface {
	AuditAllReposBranches(ctx context.Context)
}

// ComplianceScheduler 管理全量合规异步巡检队列、有界并发 Worker 池与每日定时巡检调度
type ComplianceScheduler struct {
	complianceRepo repositories.ComplianceRepository
	managedRepo    repositories.ManagedRepoRepository
	complianceSvc  *ComplianceService
	branchAuditor  BranchAuditor
	cfg            *models.Config
	rateLimiter    *utils.RateLimiter

	repoTimeout                time.Duration
	baseBackoff                time.Duration
	retryCount                 int
	customTiming               bool
	progressFlushInterval      time.Duration
	progressFlushBatch         int
	authDeniedCircuitThreshold int

	mu            sync.Mutex
	rootCtx       context.Context
	cancel        context.CancelFunc
	started       bool
	wg            sync.WaitGroup
	driftHandler  func(context.Context, ComplianceDriftAlert)
	cycleLocker   func(context.Context) (func(), bool, error)
	postCycleHook func(context.Context)
	jobCancels    map[uint]context.CancelFunc
	cancelReasons map[uint]string
}

// ComplianceDriftItem 描述单条从 passed 劣化为 failed 的 critical 红线规则
type ComplianceDriftItem struct {
	CheckKey       string `json:"check_key"`
	Label          string `json:"label"`
	Severity       string `json:"severity"`
	PreviousStatus string `json:"previous_status"`
	CurrentStatus  string `json:"current_status"`
	CurrentValue   string `json:"current_value"`
}

// ComplianceDriftAlert 描述单仓 critical 红线配置漂移劣化告警事件
type ComplianceDriftAlert struct {
	RepoID       uint                  `json:"repo_id"`
	RepoName     string                `json:"repo_name"`
	SnapshotDate string                `json:"snapshot_date"`
	PreviousDate string                `json:"previous_date"`
	Items        []ComplianceDriftItem `json:"items"`
	DetectedAt   time.Time             `json:"detected_at"`
}

// SetDriftHandler 注册 critical 合规项漂移劣化告警回调函数
func (s *ComplianceScheduler) SetDriftHandler(fn func(context.Context, ComplianceDriftAlert)) {
	s.mu.Lock()
	s.driftHandler = fn
	s.mu.Unlock()
}

// SetCycleLocker 注入定时巡检周期的非阻塞分布式锁，避免多副本部署重复执行全量周期。
func (s *ComplianceScheduler) SetCycleLocker(fn func(context.Context) (release func(), acquired bool, err error)) {
	s.mu.Lock()
	s.cycleLocker = fn
	s.mu.Unlock()
}

// SetPostCycleHook 注册定时巡检周期完成后的收尾钩子（如每日治理快照采集、豁免提醒与分支超期检查）。
func (s *ComplianceScheduler) SetPostCycleHook(fn func(context.Context)) {
	s.mu.Lock()
	s.postCycleHook = fn
	s.mu.Unlock()
}

// DetectCriticalDrift 比对前后两份合规快照，筛选从 passed 劣化为 failed 的 critical 红线规则
func DetectCriticalDrift(prev, curr *models.RepoComplianceReport) []ComplianceDriftItem {
	if prev == nil || curr == nil || len(prev.Details) == 0 || len(curr.Details) == 0 {
		return nil
	}
	var prevResults []models.ComplianceCheckResult
	var currResults []models.ComplianceCheckResult
	if err := json.Unmarshal(prev.Details, &prevResults); err != nil {
		return nil
	}
	if err := json.Unmarshal(curr.Details, &currResults); err != nil {
		return nil
	}
	prevStatusByKey := make(map[string]string, len(prevResults))
	for _, r := range prevResults {
		prevStatusByKey[r.CheckKey] = r.Status
	}
	var drifted []ComplianceDriftItem
	for _, r := range currResults {
		if r.Severity != "critical" {
			continue
		}
		if prevStatusByKey[r.CheckKey] == models.ComplianceStatusPassed && r.Status == models.ComplianceStatusFailed {
			drifted = append(drifted, ComplianceDriftItem{
				CheckKey:       r.CheckKey,
				Label:          r.Label,
				Severity:       r.Severity,
				PreviousStatus: models.ComplianceStatusPassed,
				CurrentStatus:  r.Status,
				CurrentValue:   r.CurrentValue,
			})
		}
	}
	return drifted
}

// NewComplianceScheduler 构造注入仓储、合规引擎、分支审计器与配置的调度器实例
func NewComplianceScheduler(
	complianceRepo repositories.ComplianceRepository,
	managedRepo repositories.ManagedRepoRepository,
	complianceSvc *ComplianceService,
	branchAuditor BranchAuditor,
	cfg *models.Config,
) *ComplianceScheduler {
	return &ComplianceScheduler{
		complianceRepo:             complianceRepo,
		managedRepo:                managedRepo,
		complianceSvc:              complianceSvc,
		branchAuditor:              branchAuditor,
		cfg:                        cfg,
		repoTimeout:                defaultAuditRepoTimeout,
		baseBackoff:                defaultAuditBaseBackoff,
		retryCount:                 defaultAuditRetryCount,
		progressFlushInterval:      defaultAuditProgressFlushInterval,
		progressFlushBatch:         defaultAuditProgressFlushBatch,
		authDeniedCircuitThreshold: defaultAuthDeniedCircuitThreshold,
		jobCancels:                 make(map[uint]context.CancelFunc),
		cancelReasons:              make(map[uint]string),
	}
}

// SetRateLimiter 注入与 CodeHub 客户端共享的全局限流器，用于在单仓重试前等待 429 冷却窗口。
func (s *ComplianceScheduler) SetRateLimiter(limiter *utils.RateLimiter) {
	s.rateLimiter = limiter
}

// WithTiming 允许测试覆写单仓超时、退避基数与重试次数
func (s *ComplianceScheduler) WithTiming(repoTimeout, baseBackoff time.Duration, retryCount int) *ComplianceScheduler {
	if repoTimeout > 0 {
		s.repoTimeout = repoTimeout
		s.customTiming = true
	}
	if baseBackoff > 0 {
		s.baseBackoff = baseBackoff
	}
	if retryCount >= 0 {
		s.retryCount = retryCount
	}
	return s
}

// WithProgressFlush 允许测试或调用方覆写巡检进度批量落库的刷新间隔与批次阈值
func (s *ComplianceScheduler) WithProgressFlush(interval time.Duration, batch int) *ComplianceScheduler {
	if interval > 0 {
		s.progressFlushInterval = interval
	}
	if batch > 0 {
		s.progressFlushBatch = batch
	}
	return s
}

// WithAuthDeniedCircuitThreshold 配置全量巡检连续 401/403 权限拒绝的告警与熔断阈值（<= 0 表示关闭熔断）
func (s *ComplianceScheduler) WithAuthDeniedCircuitThreshold(threshold int) *ComplianceScheduler {
	s.authDeniedCircuitThreshold = threshold
	return s
}

func (s *ComplianceScheduler) effectiveRepoTimeout(_ int) time.Duration {
	return s.repoTimeout
}

func (s *ComplianceScheduler) ensureRootCtxLocked() context.Context {
	if s.rootCtx == nil {
		s.rootCtx, s.cancel = context.WithCancel(context.Background())
	}
	return s.rootCtx
}

func (s *ComplianceScheduler) registerJobCancelLocked(parent context.Context, jobID uint) (context.Context, func()) {
	if s.jobCancels == nil {
		s.jobCancels = make(map[uint]context.CancelFunc)
	}
	jobCtx, cancel := context.WithCancel(parent)
	s.jobCancels[jobID] = cancel
	cleanup := func() {
		cancel()
		s.mu.Lock()
		delete(s.jobCancels, jobID)
		delete(s.cancelReasons, jobID)
		s.mu.Unlock()
	}
	return jobCtx, cleanup
}

func (s *ComplianceScheduler) registerJobCancel(parent context.Context, jobID uint) (context.Context, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registerJobCancelLocked(parent, jobID)
}

func (s *ComplianceScheduler) getCancelReason(jobID uint) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelReasons == nil {
		return ""
	}
	return s.cancelReasons[jobID]
}

func (s *ComplianceScheduler) resolveCancelReason(jobID uint) string {
	if reason := strings.TrimSpace(s.getCancelReason(jobID)); reason != "" {
		return reason
	}
	return shutdownCancelAuditReason
}

func (s *ComplianceScheduler) recoverInterruptedAuditJobs(ctx context.Context) {
	if s.complianceRepo == nil {
		return
	}
	affected, err := s.complianceRepo.CancelActiveAuditJobs(ctx, interruptedAuditJobReason)
	if err != nil {
		log.Printf("[ComplianceScheduler] 清理遗留中断巡检任务失败: %v", err)
		return
	}
	if affected > 0 {
		log.Printf("[ComplianceScheduler] 启动恢复：已将 %d 个遗留未完成巡检任务标记为 cancelled", affected)
	}
}

// Start 初始化调度器、清理上次进程遗留的未完成巡检任务，并在启用定时开关时开启每日固定窗口巡检循环
func (s *ComplianceScheduler) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.rootCtx, s.cancel = context.WithCancel(ctx)
	s.started = true
	runCtx := s.rootCtx
	s.recoverInterruptedAuditJobs(runCtx)
	schedulerEnabled := s.cfg != nil && s.cfg.Compliance.SchedulerEnabled
	scheduleTime := "02:00"
	if s.cfg != nil && strings.TrimSpace(s.cfg.Compliance.ScheduleTime) != "" {
		scheduleTime = strings.TrimSpace(s.cfg.Compliance.ScheduleTime)
	}
	if schedulerEnabled {
		s.wg.Add(1)
	}
	s.mu.Unlock()

	if !schedulerEnabled {
		return
	}

	log.Printf("[ComplianceScheduler] 每日定时巡检已启用，触发窗口: %s", scheduleTime)
	go func() {
		defer s.wg.Done()
		for {
			delay := nextScheduleDelay(time.Now(), scheduleTime)
			timer := time.NewTimer(delay)
			select {
			case <-runCtx.Done():
				timer.Stop()
				log.Println("[ComplianceScheduler] 定时循环已停止")
				return
			case <-timer.C:
				s.RunScheduledCycle(runCtx)
			}
		}
	}()
}

// Stop 发送取消信号通知所有在途异步任务与定时循环退出
func (s *ComplianceScheduler) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	s.rootCtx = nil
	s.started = false
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

// Wait 阻塞等待所有调度与巡检协程完全退出
func (s *ComplianceScheduler) Wait() {
	s.wg.Wait()
}

// EnqueueAllReposAudit 幂等提交异步全量合规巡检任务（若已有 pending/running 任务则返回该已有任务）
func (s *ComplianceScheduler) EnqueueAllReposAudit(ctx context.Context, triggerType string, triggeredBy uint) (*models.ComplianceAuditJob, bool, error) {
	if strings.TrimSpace(triggerType) == "" {
		triggerType = models.AuditJobTriggerManual
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if active, err := s.complianceRepo.FindActiveAuditJob(ctx); err == nil && active != nil {
		return active, true, nil
	} else if err != nil && !errors.Is(err, repositories.ErrNotFound) {
		return nil, false, svcerr.WrapServiceError(http.StatusInternalServerError, "查询运行中巡检任务失败", err)
	}

	now := time.Now()
	job := &models.ComplianceAuditJob{
		TriggerType: triggerType,
		TriggeredBy: triggeredBy,
		Status:      models.AuditJobStatusPending,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.complianceRepo.CreateAuditJob(ctx, job); err != nil {
		return nil, false, svcerr.WrapServiceError(http.StatusInternalServerError, "创建合规巡检任务失败", err)
	}

	runCtx := s.ensureRootCtxLocked()
	jobCtx, cleanup := s.registerJobCancelLocked(runCtx, job.ID)
	s.wg.Add(1)
	go func(jobID uint) {
		defer s.wg.Done()
		defer cleanup()
		s.runAuditJob(jobCtx, jobID)
	}(job.ID)

	return job, false, nil
}

// GetActiveAuditJob 查询当前是否存在排队中或执行中的全量合规巡检任务
func (s *ComplianceScheduler) GetActiveAuditJob(ctx context.Context) (*models.ComplianceAuditJob, error) {
	job, err := s.complianceRepo.FindActiveAuditJob(ctx)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询运行中巡检任务失败", err)
	}
	return job, nil
}

// CancelAuditJob 手动取消正在排队或执行中的全量合规巡检任务
func (s *ComplianceScheduler) CancelAuditJob(ctx context.Context, jobID uint, reason string) (*models.ComplianceAuditJob, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = manualCancelAuditReason
	}

	job, err := s.complianceRepo.FindAuditJobByID(ctx, jobID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "合规巡检任务不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规巡检任务失败", err)
	}

	if job.Status == models.AuditJobStatusCancelled {
		return job, nil
	}
	if job.Status != models.AuditJobStatusPending && job.Status != models.AuditJobStatusRunning {
		return nil, svcerr.NewServiceError(http.StatusConflict, "巡检任务已结束，无法取消")
	}

	s.mu.Lock()
	var cancelFn context.CancelFunc
	if s.jobCancels != nil {
		cancelFn = s.jobCancels[jobID]
	}
	if cancelFn != nil {
		if s.cancelReasons == nil {
			s.cancelReasons = make(map[uint]string)
		}
		s.cancelReasons[jobID] = reason
	}
	s.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}

	now := time.Now()
	if err := s.complianceRepo.UpdateAuditJobFields(ctx, jobID, map[string]interface{}{
		"status":        models.AuditJobStatusCancelled,
		"error_message": reason,
		"finished_at":   now,
		"updated_at":    now,
	}); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "取消合规巡检任务失败", err)
	}

	updated, err := s.complianceRepo.FindAuditJobByID(ctx, jobID)
	if err != nil {
		job.Status = models.AuditJobStatusCancelled
		job.ErrorMessage = reason
		job.FinishedAt = &now
		job.UpdatedAt = now
		return job, nil
	}
	return updated, nil
}

// GetAuditJob 根据任务 ID 查询异步巡检任务状态
func (s *ComplianceScheduler) GetAuditJob(ctx context.Context, jobID uint) (*models.ComplianceAuditJob, error) {
	job, err := s.complianceRepo.FindAuditJobByID(ctx, jobID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "合规巡检任务不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规巡检任务失败", err)
	}
	return job, nil
}

// RunScheduledCycle 执行单次定时巡检周期：获取分布式锁 -> 分支健康审计 -> 全量合规巡检 -> 每日治理收尾 -> 清理超过保留期的非最新快照
func (s *ComplianceScheduler) RunScheduledCycle(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	locker := s.cycleLocker
	postHook := s.postCycleHook
	s.mu.Unlock()

	if locker != nil {
		release, acquired, lockErr := locker(ctx)
		if lockErr != nil {
			log.Printf("[ComplianceScheduler] 获取定时巡检周期分布式锁失败，跳过本轮执行: %v", lockErr)
			return
		}
		if !acquired {
			log.Println("[ComplianceScheduler] 已有其他副本持有定时巡检周期锁，跳过本轮执行")
			return
		}
		if release != nil {
			defer release()
		}
	}

	cycleCtx := codehub.WithRepoDetailCache(utils.WithRateLimitPriority(ctx, utils.RateLimitPriorityBackground))

	if s.branchAuditor != nil {
		s.branchAuditor.AuditAllReposBranches(cycleCtx)
	}
	if cycleCtx.Err() != nil {
		return
	}

	now := time.Now()
	job := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerScheduled,
		TriggeredBy: 0,
		Status:      models.AuditJobStatusPending,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.complianceRepo.CreateAuditJob(cycleCtx, job); err != nil {
		log.Printf("[ComplianceScheduler] 创建定时巡检任务失败: %v", err)
	} else {
		jobCtx, cleanup := s.registerJobCancel(cycleCtx, job.ID)
		s.runAuditJob(jobCtx, job.ID)
		cleanup()
	}

	if cycleCtx.Err() != nil {
		return
	}

	if postHook != nil {
		postHook(ctx)
	}

	retentionDays := defaultSnapshotRetention
	if s.cfg != nil && s.cfg.Compliance.SnapshotRetentionDays > 0 {
		retentionDays = s.cfg.Compliance.SnapshotRetentionDays
	}
	deleted, err := s.complianceRepo.CleanupOldSnapshots(ctx, retentionDays)
	if err != nil {
		log.Printf("[ComplianceScheduler] 清理超期合规快照失败: %v", err)
	} else if deleted > 0 {
		log.Printf("[ComplianceScheduler] 已清理超过 %d 天的非最新合规快照 %d 条", retentionDays, deleted)
	}
}

func (s *ComplianceScheduler) runAuditJob(ctx context.Context, jobID uint) {
	startedAt := time.Now()
	persistCtx := context.Background()

	if ctx.Err() != nil {
		finishedAt := time.Now()
		if updErr := s.complianceRepo.UpdateAuditJobFields(persistCtx, jobID, map[string]interface{}{
			"status":        models.AuditJobStatusCancelled,
			"error_message": s.resolveCancelReason(jobID),
			"finished_at":   finishedAt,
			"updated_at":    finishedAt,
		}); updErr != nil {
			log.Printf("[ComplianceScheduler] 回写任务 %d 取消状态出错: %v", jobID, updErr)
		}
		return
	}

	if err := s.complianceRepo.UpdateAuditJobFields(persistCtx, jobID, map[string]interface{}{
		"status":     models.AuditJobStatusRunning,
		"started_at": startedAt,
		"updated_at": startedAt,
	}); err != nil {
		log.Printf("[ComplianceScheduler] 更新任务 %d 为 running 失败: %v", jobID, err)
	}

	repos, err := s.managedRepo.ListActiveVisible(ctx)
	if err != nil {
		finishedAt := time.Now()
		status := models.AuditJobStatusFailed
		errMsg := err.Error()
		if ctx.Err() != nil {
			status = models.AuditJobStatusCancelled
			errMsg = s.resolveCancelReason(jobID)
		}
		if updErr := s.complianceRepo.UpdateAuditJobFields(persistCtx, jobID, map[string]interface{}{
			"status":        status,
			"error_message": errMsg,
			"finished_at":   finishedAt,
			"updated_at":    finishedAt,
		}); updErr != nil {
			log.Printf("[ComplianceScheduler] 回写任务 %d 失败状态出错: %v", jobID, updErr)
		}
		return
	}

	if updErr := s.complianceRepo.UpdateAuditJobFields(persistCtx, jobID, map[string]interface{}{
		"total_repos": len(repos),
		"updated_at":  time.Now(),
	}); updErr != nil {
		log.Printf("[ComplianceScheduler] 更新任务 %d total_repos 失败: %v", jobID, updErr)
	}

	concurrency := defaultAuditConcurrency
	if s.cfg != nil && s.cfg.Compliance.AuditConcurrency > 0 {
		concurrency = s.cfg.Compliance.AuditConcurrency
	}
	repoTimeout := s.effectiveRepoTimeout(concurrency)
	var (
		rateLimitMin  int
		rateLimitHour int
		sustainedMin  float64
	)
	if s.cfg != nil {
		rateLimitMin = s.cfg.CodeHub.RateLimitPerMinute
		rateLimitHour = s.cfg.CodeHub.RateLimitPerHour
		sustainedMin = utils.EffectiveSustainedRatePerMinute(utils.RateLimiterOptions{
			PerMinute: s.cfg.CodeHub.RateLimitPerMinute,
			PerHour:   s.cfg.CodeHub.RateLimitPerHour,
			HourBurst: s.cfg.CodeHub.RateLimitHourBurst,
		})
	}
	log.Printf("[ComplianceScheduler] 启动全量合规巡检任务 job=%d, repos=%d, concurrency=%d, rate_limit_min=%d/min, rate_limit_hour=%d/h, sustained=%.1f/min, repo_timeout=%s",
		jobID, len(repos), concurrency, rateLimitMin, rateLimitHour, sustainedMin, repoTimeout)

	bgCtx := utils.WithRateLimitPriority(ctx, utils.RateLimitPriorityBackground)
	sem := make(chan struct{}, concurrency)
	flushInterval := s.progressFlushInterval
	if flushInterval <= 0 {
		flushInterval = defaultAuditProgressFlushInterval
	}
	flushBatch := s.progressFlushBatch
	if flushBatch <= 0 {
		flushBatch = defaultAuditProgressFlushBatch
	}

	var (
		workerWG              sync.WaitGroup
		completed             atomic.Int64
		successCount          atomic.Int64
		failCount             atomic.Int64
		authDeniedRepos       atomic.Int64
		consecutiveAuthDenied atomic.Int64
		authAlertLogged       atomic.Bool
		authCircuitTripped    atomic.Bool
	)

	flushNotify := make(chan struct{}, 1)
	flushStop := make(chan struct{})
	flushDone := make(chan struct{})
	go func() {
		defer close(flushDone)
		ticker := time.NewTicker(flushInterval)
		defer ticker.Stop()
		var lastFlushed int64
		flushProgress := func() {
			cVal := completed.Load()
			if cVal == lastFlushed {
				return
			}
			sVal := successCount.Load()
			fVal := failCount.Load()
			flushCtx, cancelFlush := context.WithTimeout(persistCtx, defaultComplianceDBTimeout)
			updErr := s.complianceRepo.UpdateAuditJobFields(flushCtx, jobID, map[string]interface{}{
				"completed_repos": int(cVal),
				"success_count":   int(sVal),
				"fail_count":      int(fVal),
				"updated_at":      time.Now(),
			})
			cancelFlush()
			if updErr != nil {
				log.Printf("[ComplianceScheduler] 更新任务 %d 进度失败: %v", jobID, updErr)
				return
			}
			lastFlushed = cVal
		}
		for {
			select {
			case <-flushStop:
				return
			case <-ticker.C:
				flushProgress()
			case <-flushNotify:
				flushProgress()
			}
		}
	}()

	for i := range repos {
		if ctx.Err() != nil || authCircuitTripped.Load() {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil || authCircuitTripped.Load() {
			// 若在排队获取信号量前已取消或触发熔断，直接跳出并汇总已完成进度
			select {
			case <-sem:
			default:
			}
			break
		}

		repo := repos[i]
		workerWG.Add(1)
		go func(r models.ManagedRepository) {
			defer workerWG.Done()
			defer func() { <-sem }()

			authDenied, auditErr := s.auditSingleRepoWithRetryTimeout(bgCtx, &r, repoTimeout)
			if auditErr != nil {
				failCount.Add(1)
				log.Printf("[ComplianceScheduler] 仓库 %s (ID:%d) 合规巡检失败: %v", r.Name, r.ID, auditErr)
			} else {
				successCount.Add(1)
			}
			cVal := completed.Add(1)
			if authDenied {
				deniedTotal := authDeniedRepos.Add(1)
				consec := consecutiveAuthDenied.Add(1)
				threshold := int64(s.authDeniedCircuitThreshold)
				if threshold > 0 && consec >= threshold {
					if authAlertLogged.CompareAndSwap(false, true) {
						log.Printf("[ComplianceScheduler] 告警：连续 %d 个仓库返回 401/403 权限拒绝，请检查平台服务账号权限配置或 Token 状态", consec)
					}
					if cVal == deniedTotal && authCircuitTripped.CompareAndSwap(false, true) {
						log.Printf("[ComplianceScheduler] 触发连续权限拒绝熔断：前 %d 个仓库均返回 401/403，中止剩余仓库派发", cVal)
					}
				}
			} else {
				consecutiveAuthDenied.Store(0)
			}
			if cVal%int64(flushBatch) == 0 {
				select {
				case flushNotify <- struct{}{}:
				default:
				}
			}
		}(repo)
	}

	workerWG.Wait()
	close(flushStop)
	<-flushDone

	finishedAt := time.Now()
	finalStatus := models.AuditJobStatusCompleted
	updates := map[string]interface{}{
		"completed_repos": int(completed.Load()),
		"success_count":   int(successCount.Load()),
		"fail_count":      int(failCount.Load()),
		"finished_at":     finishedAt,
		"updated_at":      finishedAt,
	}
	if ctx.Err() != nil {
		finalStatus = models.AuditJobStatusCancelled
		updates["error_message"] = s.resolveCancelReason(jobID)
	} else if authCircuitTripped.Load() {
		finalStatus = models.AuditJobStatusFailed
		updates["error_message"] = fmt.Sprintf("触发连续权限拒绝熔断：前 %d 个仓库均返回 401/403，请检查平台服务账号 Token 或权限配置", authDeniedRepos.Load())
	}
	updates["status"] = finalStatus
	if updErr := s.complianceRepo.UpdateAuditJobFields(persistCtx, jobID, updates); updErr != nil {
		log.Printf("[ComplianceScheduler] 回写任务 %d 最终状态失败: %v", jobID, updErr)
	}
	log.Printf("[ComplianceScheduler] 全量合规巡检任务结束 job=%d, status=%s, total=%d, completed=%d, success=%d, fail=%d, auth_denied_repos=%d, elapsed=%s",
		jobID, finalStatus, len(repos), completed.Load(), successCount.Load(), failCount.Load(), authDeniedRepos.Load(), finishedAt.Sub(startedAt).Round(time.Millisecond))
}

func (s *ComplianceScheduler) auditSingleRepoWithRetry(ctx context.Context, repo *models.ManagedRepository) error {
	_, err := s.auditSingleRepoWithRetryTimeout(ctx, repo, s.repoTimeout)
	return err
}

func (s *ComplianceScheduler) auditSingleRepoWithRetryTimeout(ctx context.Context, repo *models.ManagedRepository, repoTimeout time.Duration) (bool, error) {
	if repoTimeout <= 0 {
		repoTimeout = s.repoTimeout
	}
	var (
		lastErr    error
		lastWas429 bool
	)
	for attempt := 0; attempt <= s.retryCount; attempt++ {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if attempt > 0 {
			base := s.baseBackoff
			if lastWas429 && !s.customTiming {
				base = defaultAudit429Backoff
			}
			backoff := base << uint(attempt-1)
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false, ctx.Err()
			case <-timer.C:
			}
		}

		// 若触发了全局 429 冷却，等待冷却结束后再开启单仓超时预算，防止排队等待冷却误触发 timeout
		if s.rateLimiter != nil {
			if err := s.rateLimiter.WaitCooldown(ctx); err != nil {
				return false, err
			}
		}

		resolveCtx, resolveCancel := context.WithTimeout(ctx, defaultComplianceDBTimeout)
		baseline, resolveErr := s.complianceSvc.ResolveBaselineForRepo(resolveCtx, repo)
		resolveCancel()
		if resolveErr != nil {
			lastErr = resolveErr
			lastWas429 = is429AuditReason(resolveErr.Error())
			if isRetryableAuditError(resolveErr) && attempt < s.retryCount {
				continue
			}
			return false, resolveErr
		}

		attemptCtx := codehub.WithExecBudget(ctx, repoTimeout)
		report, auditErr := s.complianceSvc.AuditRepoCompliance(attemptCtx, repo, baseline)

		if auditErr != nil {
			lastErr = auditErr
			lastWas429 = is429AuditReason(auditErr.Error())
			if isRetryableAuditError(auditErr) && attempt < s.retryCount {
				continue
			}
			return codehub.IsAuthDeniedErr(auditErr), auditErr
		}

		// Fail-Closed 报告若包含由 429/5xx/超时引发的 unknown 项，执行指数退避重试
		if reportHasRetryableUnknown(report) && attempt < s.retryCount {
			lastWas429 = reportHas429Unknown(report)
			continue
		}
		s.evaluateAndEmitDrift(ctx, repo, report)
		return reportHasAuthDeniedUnknown(report), nil
	}
	return codehub.IsAuthDeniedErr(lastErr), lastErr
}

func (s *ComplianceScheduler) evaluateAndEmitDrift(ctx context.Context, repo *models.ManagedRepository, curr *models.RepoComplianceReport) {
	if repo == nil || curr == nil || s.complianceRepo == nil {
		return
	}
	prev, err := s.complianceRepo.FindPreviousSnapshotByRepoID(ctx, repo.ID, curr.SnapshotDate)
	if err != nil {
		if !errors.Is(err, repositories.ErrNotFound) {
			log.Printf("[ComplianceDrift] 查询仓库 %d 前一日快照失败: %v", repo.ID, err)
		}
		return
	}
	items := DetectCriticalDrift(prev, curr)
	if len(items) == 0 {
		return
	}
	log.Printf("[ComplianceDrift] 仓库 %s (ID=%d) 关键合规项发生配置漂移劣化 (%d 项, %s -> %s)",
		repo.Name, repo.ID, len(items), prev.SnapshotDate, curr.SnapshotDate)

	s.mu.Lock()
	handler := s.driftHandler
	s.mu.Unlock()
	if handler != nil {
		handler(ctx, ComplianceDriftAlert{
			RepoID:       repo.ID,
			RepoName:     repo.Name,
			SnapshotDate: curr.SnapshotDate,
			PreviousDate: prev.SnapshotDate,
			Items:        items,
			DetectedAt:   time.Now().UTC(),
		})
	}
}

func reportHasRetryableUnknown(report *models.RepoComplianceReport) bool {
	if report == nil || report.UnknownChecks <= 0 || len(report.Details) == 0 {
		return false
	}
	var results []models.ComplianceCheckResult
	if err := json.Unmarshal(report.Details, &results); err != nil {
		return false
	}
	for _, item := range results {
		if item.Status == models.ComplianceStatusUnknown && isRetryableAuditReason(item.ErrorReason) {
			return true
		}
	}
	return false
}

func reportHas429Unknown(report *models.RepoComplianceReport) bool {
	if report == nil || report.UnknownChecks <= 0 || len(report.Details) == 0 {
		return false
	}
	var results []models.ComplianceCheckResult
	if err := json.Unmarshal(report.Details, &results); err != nil {
		return false
	}
	for _, item := range results {
		if item.Status == models.ComplianceStatusUnknown && is429AuditReason(item.ErrorReason) {
			return true
		}
	}
	return false
}

func reportHasAuthDeniedUnknown(report *models.RepoComplianceReport) bool {
	if report == nil || report.UnknownChecks <= 0 || len(report.Details) == 0 {
		return false
	}
	var results []models.ComplianceCheckResult
	if err := json.Unmarshal(report.Details, &results); err != nil {
		return false
	}
	for _, item := range results {
		if item.Status != models.ComplianceStatusUnknown {
			continue
		}
		lower := strings.ToLower(item.ErrorReason)
		if strings.Contains(lower, "ch.00401008") ||
			strings.Contains(lower, "status=403") ||
			strings.Contains(lower, "status code 403") ||
			strings.Contains(lower, "403 ") ||
			strings.Contains(lower, "status=401") ||
			strings.Contains(lower, "status code 401") ||
			strings.Contains(lower, "401 ") {
			return true
		}
	}
	return false
}

func is429AuditReason(reason string) bool {
	lower := strings.ToLower(reason)
	return strings.Contains(lower, "status=429") || strings.Contains(lower, "status code 429")
}

func isRetryableAuditError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, ErrComplianceExemptionLookupFailed) {
		return true
	}
	return isRetryableAuditReason(err.Error())
}

func isRetryableAuditReason(reason string) bool {
	lower := strings.ToLower(reason)
	for _, token := range []string{
		"status=429",
		"status code 429",
		"status=500",
		"status code 500",
		"status=502",
		"status code 502",
		"status=503",
		"status code 503",
		"status=504",
		"status code 504",
		"timeout",
		"deadline exceeded",
		"connection reset",
		"eof",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func nextScheduleDelay(now time.Time, scheduleTime string) time.Duration {
	hour, minute := 2, 0
	parts := strings.Split(strings.TrimSpace(scheduleTime), ":")
	if len(parts) == 2 {
		if h, err := strconv.Atoi(parts[0]); err == nil && h >= 0 && h <= 23 {
			if m, err2 := strconv.Atoi(parts[1]); err2 == nil && m >= 0 && m <= 59 {
				hour, minute = h, m
			}
		}
	}
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	d := next.Sub(now)
	if d < time.Second {
		d = time.Second
	}
	return d
}

// FormatAuditJobSummary 格式化异步巡检任务摘要，用于日志输出
func FormatAuditJobSummary(job *models.ComplianceAuditJob) string {
	if job == nil {
		return "<nil>"
	}
	return fmt.Sprintf("job=%d status=%s (%d/%d)", job.ID, job.Status, job.CompletedRepos, job.TotalRepos)
}
