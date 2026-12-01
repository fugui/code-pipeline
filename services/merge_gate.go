package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"

	"code-pipeline/database"
	"code-pipeline/models"

	"gorm.io/gorm"
)

// committerCache Active Committer 账号内存缓存 (key: account, value: true)
var committerCache sync.Map

// cacheLoaded 标记缓存是否已加载，用于 fail-close 降级判断
var cacheLoaded bool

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
type CommitterInterceptor struct{}

func (i *CommitterInterceptor) Name() string { return "committer_check" }

func (i *CommitterInterceptor) Check(ctx context.Context, params MergeGateParams) (bool, string) {
	if !cacheLoaded {
		return false, "门禁缓存未加载，请稍后重试或联系管理员"
	}
	if !IsCommitterActive(params.Username) {
		return false, fmt.Sprintf("当前合并人: %s 不是任命的Committer，不允许合入", params.Username)
	}
	return true, ""
}

// MergeGateEngine 门禁拦截规则链引擎
type MergeGateEngine struct {
	interceptors []MergeGateInterceptor
}

func NewMergeGateEngine() *MergeGateEngine {
	return &MergeGateEngine{}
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

// DefaultMergeGateEngine 默认门禁引擎实例 (注册 CommitterInterceptor)
var DefaultMergeGateEngine = func() *MergeGateEngine {
	engine := NewMergeGateEngine()
	engine.Register(&CommitterInterceptor{})
	return engine
}()

// RefreshCommitterCache 从数据库全量刷新缓存
func RefreshCommitterCache() error {
	var accounts []string
	if err := database.DB.Model(&models.ManagedCommitter{}).
		Where("status = ?", "active").
		Pluck("account", &accounts).Error; err != nil {
		return err
	}
	committerCache = sync.Map{}
	for _, acc := range accounts {
		committerCache.Store(acc, true)
	}
	cacheLoaded = true
	log.Printf("[MergeGate] Committer cache refreshed: %d active committers", len(accounts))
	return nil
}

// IsCommitterActive 检查账号是否在 Active 名单中 (O(1) 内存查询)
func IsCommitterActive(account string) bool {
	_, ok := committerCache.Load(account)
	return ok
}

// FindActiveCommitterByAccount 通过 account 查询 Active Committer (用于门禁日志关联)
func FindActiveCommitterByAccount(account string) (*models.ManagedCommitter, error) {
	var committer models.ManagedCommitter
	err := database.DB.Where("account = ? AND status = ?", account, "active").
		First(&committer).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &committer, nil
}
