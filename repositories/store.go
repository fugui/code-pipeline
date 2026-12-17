package repositories

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// ErrNotFound 表示单实体查询未命中记录，隔离底层 gorm.ErrRecordNotFound 依赖
var ErrNotFound = errors.New("record not found")

// Repos 聚合各业务域仓储接口，供 Service 与 TxManager 统一消费
type Repos struct {
	Users             UserDeptRepository
	CodeRepos         CodeRepoRepository
	Pipelines         PipelineRepository
	ManagedGroups     ManagedGroupRepository
	ManagedRepos      ManagedRepoRepository
	Approvals         ApprovalRepository
	ApprovalReviewers ApprovalReviewerRepository
	Compliance        ComplianceRepository
	Committers        CommitterRepository
	MrExec            MrExecutionRepository
	OauthTokens       OAuthTokenRepository
	Governance        GovernanceRepository
}

// TxManager 提供跨多个仓储的原子数据库事务边界
type TxManager interface {
	WithinTx(ctx context.Context, fn func(r Repos) error) error
}

// Store 封装全部 GORM 仓储实现并实现 TxManager
type Store struct {
	Repos
	db *gorm.DB
}

// NewStore 基于注入的 *gorm.DB 构建完整仓储集合
func NewStore(db *gorm.DB) *Store {
	return &Store{
		Repos: Repos{
			Users:             NewGormUserDeptRepository(db),
			CodeRepos:         NewGormCodeRepoRepository(db),
			Pipelines:         NewGormPipelineRepository(db),
			ManagedGroups:     NewGormManagedGroupRepository(db),
			ManagedRepos:      NewGormManagedRepoRepository(db),
			Approvals:         NewGormApprovalRepository(db),
			ApprovalReviewers: NewGormApprovalReviewerRepository(db),
			Compliance:        NewGormComplianceRepository(db),
			Committers:        NewGormCommitterRepository(db),
			MrExec:            NewGormMrExecutionRepository(db),
			OauthTokens:       NewGormOAuthTokenRepository(db),
			Governance:        NewGormGovernanceRepository(db),
		},
		db: db,
	}
}

// WithinTx 在单一 GORM 事务中构造绑定 tx 的临时 Repos 执行回调函数
func (s *Store) WithinTx(ctx context.Context, fn func(r Repos) error) error {
	if s.db == nil {
		return errors.New("database is not initialized")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(NewStore(tx).Repos)
	})
}

func mapNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}
