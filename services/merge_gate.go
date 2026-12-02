package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
)

// CommitterCache 线程安全维护 Active Committer 账号内存缓存与加载状态（支持 fail-close 降级）
type CommitterCache struct {
	mu       sync.RWMutex
	accounts map[string]struct{}
	loaded   bool
}

// NewCommitterCache 构造初始未加载状态的 Committer 内存缓存
func NewCommitterCache() *CommitterCache {
	return &CommitterCache{
		accounts: make(map[string]struct{}),
	}
}

// Refresh 从仓储加载全部 Active Committer 账号并原子替换内存快照
func (c *CommitterCache) Refresh(ctx context.Context, repo repositories.CommitterRepository) error {
	if repo == nil {
		return errors.New("committer repository is not initialized")
	}
	accounts, err := repo.ListActiveAccounts(ctx)
	if err != nil {
		return err
	}
	next := make(map[string]struct{}, len(accounts))
	for _, acc := range accounts {
		next[acc] = struct{}{}
	}
	c.mu.Lock()
	c.accounts = next
	c.loaded = true
	c.mu.Unlock()
	log.Printf("[MergeGate] Committer cache refreshed: %d active committers", len(accounts))
	return nil
}

// IsLoaded 返回缓存是否已完成初始化加载
func (c *CommitterCache) IsLoaded() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.loaded
}

// IsActive 检查账号是否在 Active Committer 名单中 (O(1) 内存查询)
func (c *CommitterCache) IsActive(account string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.accounts[account]
	return ok
}

// MergeGateParams 门禁检查上下文参数
type MergeGateParams struct {
	ProjectID int    // CodeHub 项目 ID
	MRIid     int    // MR 序号
	Username  string // 合并操作人账号
}

// MergeGateInterceptor 定义合并门禁拦截器接口
type MergeGateInterceptor interface {
	Name() string
	Check(ctx context.Context, params MergeGateParams) (passed bool, message string)
}

// CommitterInterceptor Committer 名单拦截器
type CommitterInterceptor struct {
	cache *CommitterCache
}

// NewCommitterInterceptor 构造基于注入缓存的 Committer 拦截器
func NewCommitterInterceptor(cache *CommitterCache) *CommitterInterceptor {
	return &CommitterInterceptor{cache: cache}
}

func (i *CommitterInterceptor) Name() string { return "committer_check" }

func (i *CommitterInterceptor) Check(ctx context.Context, params MergeGateParams) (bool, string) {
	if i.cache == nil || !i.cache.IsLoaded() {
		return false, "门禁缓存未加载，请稍后重试或联系管理员"
	}
	if !i.cache.IsActive(params.Username) {
		return false, fmt.Sprintf("当前合并人: %s 不是任命的Committer，不允许合入", params.Username)
	}
	return true, ""
}

// MergeGateEngine 门禁拦截规则链引擎
type MergeGateEngine struct {
	interceptors []MergeGateInterceptor
}

// NewMergeGateEngine 构造空拦截器链引擎
func NewMergeGateEngine() *MergeGateEngine {
	return &MergeGateEngine{}
}

// NewDefaultMergeGateEngine 构造注册了 CommitterInterceptor 的默认门禁引擎
func NewDefaultMergeGateEngine(cache *CommitterCache) *MergeGateEngine {
	engine := NewMergeGateEngine()
	engine.Register(NewCommitterInterceptor(cache))
	return engine
}

func (e *MergeGateEngine) Register(interceptor MergeGateInterceptor) {
	e.interceptors = append(e.interceptors, interceptor)
}

// Execute 顺序执行所有拦截器，任一失败则短路返回
func (e *MergeGateEngine) Execute(ctx context.Context, params MergeGateParams) (bool, string, string) {
	for _, interceptor := range e.interceptors {
		passed, message := interceptor.Check(ctx, params)
		if !passed {
			log.Printf("[MergeGate] Interceptor %s rejected: %s", interceptor.Name(), message)
			return false, message, interceptor.Name()
		}
	}
	return true, "", ""
}

// MergeGateCheckResult 封装门禁检查结果
type MergeGateCheckResult struct {
	Passed  bool
	Message string
}

// MergeGateService 编排合并门禁引擎检查与拦截日志落库
type MergeGateService struct {
	engine *MergeGateEngine
	repo   repositories.CommitterRepository
}

// NewMergeGateService 构造合并门禁服务
func NewMergeGateService(engine *MergeGateEngine, repo repositories.CommitterRepository) *MergeGateService {
	return &MergeGateService{
		engine: engine,
		repo:   repo,
	}
}

// Check 执行门禁拦截器链并记录 MergeGateLog（日志写库失败不影响门禁判定结果）
func (s *MergeGateService) Check(ctx context.Context, params MergeGateParams) MergeGateCheckResult {
	passed, message, interceptorName := s.engine.Execute(ctx, params)

	var committerID *uint
	if passed && s.repo != nil {
		committer, err := s.repo.FindActiveByAccount(ctx, params.Username)
		if err != nil && !errors.Is(err, repositories.ErrNotFound) {
			log.Printf("[MergeGate] Warning: failed to look up active committer %s: %v", params.Username, err)
		} else if committer != nil {
			committerID = &committer.ID
		}
	}

	if s.repo != nil {
		logEntry := models.MergeGateLog{
			ProjectID:   params.ProjectID,
			MRIid:       params.MRIid,
			Username:    params.Username,
			CommitterID: committerID,
			Passed:      passed,
			Interceptor: interceptorName,
			Message:     message,
			CreatedAt:   time.Now(),
		}
		if err := s.repo.CreateMergeGateLog(ctx, &logEntry); err != nil {
			log.Printf("[MergeGate] Warning: failed to record merge gate log: %v", err)
		}
	}

	return MergeGateCheckResult{
		Passed:  passed,
		Message: message,
	}
}
