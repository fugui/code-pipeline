package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
)

const (
	defaultIgnoredWebhookLogInterval = 5 * time.Minute
	defaultMrEventCleanupInterval    = 24 * time.Hour
	defaultMrEventCleanupTimeout     = 30 * time.Second
)

// WebhookCodeChange 表示 Webhook 回调中的代码变更路径项
type WebhookCodeChange struct {
	OldPath string `json:"old_path"`
	NewPath string `json:"new_path"`
}

// WebhookPayload 表示代码托管平台 MR Webhook 回调载荷
type WebhookPayload struct {
	ObjectKind string `json:"object_kind"`
	Project    struct {
		Name       string `json:"name"`
		HttpUrl    string `json:"git_http_url"`
		HttpUrlAlt string `json:"http_url"`
	} `json:"project"`
	Repository struct {
		Name    string `json:"name"`
		HttpUrl string `json:"homepage"`
	} `json:"repository"`
	User struct {
		Name     string `json:"name"`
		Username string `json:"username"`
	} `json:"user"`
	ObjectAttributes struct {
		Id           int64               `json:"id"`
		Iid          int64               `json:"iid"`
		Title        string              `json:"title"`
		SourceBranch string              `json:"source_branch"`
		TargetBranch string              `json:"target_branch"`
		Action       string              `json:"action"`
		Url          string              `json:"url"`
		CodeChanges  []WebhookCodeChange `json:"code_changes"`
	} `json:"object_attributes"`
	CodeChanges []WebhookCodeChange `json:"code_changes"`
}

// WebhookHandleResult 表示 Webhook 处理结果
type WebhookHandleResult struct {
	Ignored bool
	Reason  string
	EventID uint
}

// MRService 封装 MR Webhook 入库、事件查询与过期事件清理服务
type MRService struct {
	mrExecRepo repositories.MrExecutionRepository
	cfg        *models.Config

	cleanupInterval time.Duration
	cycleLocker     func(context.Context) (func(), bool, error)
	bgMu            sync.Mutex
	bgStarted       bool
	stopClosed      bool
	stopCh          chan struct{}
	stopDone        chan struct{}

	ignoredLogMu       sync.Mutex
	ignoredLogInterval time.Duration
	ignoredLastLogAt   time.Time
	ignoredCount       uint64
	ignoredByKind      map[string]uint64
	logf               func(string, ...interface{})
}

// NewMRService 构造 MR 领域服务
func NewMRService(
	mrExecRepo repositories.MrExecutionRepository,
) *MRService {
	return &MRService{
		mrExecRepo:         mrExecRepo,
		cleanupInterval:    defaultMrEventCleanupInterval,
		ignoredLogInterval: defaultIgnoredWebhookLogInterval,
		ignoredByKind:      make(map[string]uint64),
		logf:               log.Printf,
	}
}

// SetConfig 注入配置（用于读取 MR 事件自动保留天数）
func (s *MRService) SetConfig(cfg *models.Config) {
	if s == nil {
		return
	}
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	s.cfg = cfg
}

// SetCleanupInterval 覆盖后台自动清理周期（默认 24h，主要供单测使用）
func (s *MRService) SetCleanupInterval(d time.Duration) {
	if s == nil || d <= 0 {
		return
	}
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	s.cleanupInterval = d
}

// SetCycleLocker 注入分布式/咨询锁函数，避免多副本并发执行自动清理
func (s *MRService) SetCycleLocker(locker func(context.Context) (func(), bool, error)) {
	if s == nil {
		return
	}
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	s.cycleLocker = locker
}

// ClearMrEvents 清理指定天数之前的 MR 实时事件记录
func (s *MRService) ClearMrEvents(ctx context.Context, days int) (int64, error) {
	if days <= 0 {
		return 0, svcerr.NewServiceError(http.StatusBadRequest, "必须指定保留天数 days (且 days > 0)")
	}
	if s == nil || s.mrExecRepo == nil {
		return 0, svcerr.NewServiceError(http.StatusInternalServerError, "MR event repository is not initialized")
	}
	cutoff := time.Now().AddDate(0, 0, -days)
	deleted, err := s.mrExecRepo.DeleteMrEventsBefore(ctx, cutoff)
	if err != nil {
		return 0, svcerr.WrapServiceError(http.StatusInternalServerError, "清理 MR 事件失败: "+err.Error(), err)
	}
	return deleted, nil
}

// CleanupExpiredMrEvents 按配置保留天数执行一次过期 MR 事件自动清理
func (s *MRService) CleanupExpiredMrEvents(ctx context.Context) (int64, int, error) {
	if s == nil || s.mrExecRepo == nil {
		return 0, 0, nil
	}
	s.bgMu.Lock()
	cfg := s.cfg
	locker := s.cycleLocker
	s.bgMu.Unlock()

	days := cfg.EffectiveMrEventRetentionDays()
	if days <= 0 {
		return 0, 0, nil
	}
	if locker != nil {
		release, acquired, err := locker(ctx)
		if err != nil {
			return 0, days, err
		}
		if !acquired {
			return 0, days, nil
		}
		defer release()
	}
	deleted, err := s.ClearMrEvents(ctx, days)
	return deleted, days, err
}

// StartBackground 启动 MR 实时事件后台定时自动清理循环（幂等）
func (s *MRService) StartBackground(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.bgMu.Lock()
	if s.bgStarted {
		s.bgMu.Unlock()
		return
	}
	days := s.cfg.EffectiveMrEventRetentionDays()
	logFn := s.logf
	if logFn == nil {
		logFn = log.Printf
	}
	if days <= 0 {
		s.bgMu.Unlock()
		logFn("[MRRetention] MR 实时事件自动清理已禁用")
		return
	}
	interval := s.cleanupInterval
	if interval <= 0 {
		interval = defaultMrEventCleanupInterval
	}
	s.stopCh = make(chan struct{})
	s.stopDone = make(chan struct{})
	s.stopClosed = false
	s.bgStarted = true
	stopCh := s.stopCh
	stopDone := s.stopDone
	s.bgMu.Unlock()

	go func() {
		defer close(stopDone)
		s.runAutoCleanupOnce(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-ticker.C:
				s.runAutoCleanupOnce(ctx)
			}
		}
	}()
}

func (s *MRService) runAutoCleanupOnce(parentCtx context.Context) {
	logFn := s.logf
	if logFn == nil {
		logFn = log.Printf
	}
	runCtx, cancel := context.WithTimeout(parentCtx, defaultMrEventCleanupTimeout)
	defer cancel()
	deleted, days, err := s.CleanupExpiredMrEvents(runCtx)
	if err != nil {
		logFn("[MRRetention] 自动清理 MR 实时事件失败: %v", err)
		return
	}
	if deleted > 0 {
		logFn("[MRRetention] 自动清理 %d 天前的 MR 实时事件，共删除 %d 条", days, deleted)
	}
}

// Stop 请求停止后台自动清理循环（幂等，未启动时安全返回）
func (s *MRService) Stop() {
	if s == nil {
		return
	}
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	if s.bgStarted && !s.stopClosed && s.stopCh != nil {
		close(s.stopCh)
		s.stopClosed = true
	}
}

// Wait 等待后台自动清理循环优雅退出
func (s *MRService) Wait() {
	if s == nil {
		return
	}
	s.bgMu.Lock()
	done := s.stopDone
	started := s.bgStarted
	s.bgMu.Unlock()
	if started && done != nil {
		<-done
	}
}

// ListMrEvents 分页查询 MR Webhook 事件
func (s *MRService) ListMrEvents(ctx context.Context, filter repositories.MrEventListFilter) ([]models.MrEvent, int64, error) {
	events, total, err := s.mrExecRepo.ListMrEventsPaginated(ctx, filter)
	if err != nil {
		return nil, 0, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch events", err)
	}
	return events, total, nil
}

// GetMrEventDetail 查询单条 MR Webhook 事件详情
func (s *MRService) GetMrEventDetail(ctx context.Context, id uint) (*models.MrEvent, error) {
	event, err := s.mrExecRepo.FindMrEventByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Event not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch event", err)
	}
	return event, nil
}

func (s *MRService) recordIgnoredWebhook(kind, eventHeader string) {
	normalizedKind := strings.TrimSpace(kind)
	if normalizedKind == "" {
		normalizedKind = "<empty>"
	}

	s.ignoredLogMu.Lock()
	defer s.ignoredLogMu.Unlock()

	interval := s.ignoredLogInterval
	if interval <= 0 {
		interval = defaultIgnoredWebhookLogInterval
	}
	logFn := s.logf
	if logFn == nil {
		logFn = log.Printf
	}

	now := time.Now()
	if s.ignoredLastLogAt.IsZero() {
		s.ignoredLastLogAt = now
		logFn("[Webhook] Ignored non-MR event: kind=%q, header=%q (后续非 MR 事件将每 %s 汇总输出)", kind, eventHeader, interval)
		return
	}

	s.ignoredCount++
	if s.ignoredByKind == nil {
		s.ignoredByKind = make(map[string]uint64)
	}
	s.ignoredByKind[normalizedKind]++

	elapsed := now.Sub(s.ignoredLastLogAt)
	if elapsed < interval {
		return
	}

	keys := make([]string, 0, len(s.ignoredByKind))
	for k := range s.ignoredByKind {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, s.ignoredByKind[k]))
	}

	logFn("[Webhook] Ignored %d non-MR events in last %s (%s)", s.ignoredCount, elapsed.Round(time.Millisecond), strings.Join(parts, ", "))
	s.ignoredCount = 0
	s.ignoredByKind = make(map[string]uint64)
	s.ignoredLastLogAt = now
}

// HandleWebhook 解析并入库 MR Webhook 回调事件
func (s *MRService) HandleWebhook(ctx context.Context, rawBytes []byte, eventHeader string) (*WebhookHandleResult, error) {
	rawJSON := string(rawBytes)
	var payload WebhookPayload
	if err := json.Unmarshal(rawBytes, &payload); err != nil {
		log.Printf("[Webhook] JSON parse error: %v. Raw body: %s", err, rawJSON)
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "Invalid JSON format")
	}

	isMR := payload.ObjectKind == "merge_request" || eventHeader == "Merge Request Hook" || eventHeader == "Merge Request"
	if !isMR {
		s.recordIgnoredWebhook(payload.ObjectKind, eventHeader)
		return &WebhookHandleResult{
			Ignored: true,
			Reason:  "not a merge request event",
		}, nil
	}

	repoName := payload.Project.Name
	if repoName == "" {
		repoName = payload.Repository.Name
	}
	if repoName == "" {
		repoName = "未知仓库"
	}

	repoURL := payload.Project.HttpUrl
	if repoURL == "" {
		repoURL = payload.Project.HttpUrlAlt
	}
	if repoURL == "" {
		repoURL = payload.Repository.HttpUrl
	}

	authorName := payload.User.Name
	if authorName == "" {
		authorName = payload.User.Username
	}
	if authorName == "" {
		authorName = "匿名推送者"
	}

	action := payload.ObjectAttributes.Action
	if action == "" {
		action = "push"
	}

	allChanges := append([]WebhookCodeChange{}, payload.CodeChanges...)
	if payload.ObjectAttributes.CodeChanges != nil {
		allChanges = append(allChanges, payload.ObjectAttributes.CodeChanges...)
	}

	var protoFiles []string
	isProtoChange := false
	for _, change := range allChanges {
		filePath := change.NewPath
		if filePath == "" {
			filePath = change.OldPath
		}
		if filePath != "" && (strings.HasSuffix(filePath, ".proto") || strings.Contains(filePath, "pg/")) {
			isProtoChange = true
			exists := false
			for _, f := range protoFiles {
				if f == filePath {
					exists = true
					break
				}
			}
			if !exists {
				protoFiles = append(protoFiles, filePath)
			}
		}
	}

	protoFilesJSON := "[]"
	if len(protoFiles) > 0 {
		if jBytes, errMarshal := json.Marshal(protoFiles); errMarshal == nil {
			protoFilesJSON = string(jBytes)
		}
	}

	event := models.MrEvent{
		MrID:           payload.ObjectAttributes.Id,
		MrNum:          payload.ObjectAttributes.Iid,
		RepoName:       repoName,
		RepoURL:        repoURL,
		Title:          payload.ObjectAttributes.Title,
		SourceBranch:   payload.ObjectAttributes.SourceBranch,
		TargetBranch:   payload.ObjectAttributes.TargetBranch,
		Author:         authorName,
		Action:         action,
		MrURL:          payload.ObjectAttributes.Url,
		Payload:        rawJSON,
		IsProtoChange:  isProtoChange,
		InterfaceFiles: protoFilesJSON,
		CreatedAt:      time.Now(),
	}

	if err := s.mrExecRepo.CreateMrEvent(ctx, &event); err != nil {
		log.Printf("[Webhook] Database insert failed: %v", err)
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to save webhook event", err)
	}

	return &WebhookHandleResult{EventID: event.ID}, nil
}
