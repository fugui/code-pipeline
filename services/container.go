package services

import (
	"context"
	"net/http"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/bench"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/clients/pipeline"
	"code-pipeline/services/clients/star"
	"code-pipeline/services/clients/token"
	"code-pipeline/utils"

	"gorm.io/gorm"
)

// ContainerOptions 允许测试或调用方按需覆写外部客户端与队列节流参数
type ContainerOptions struct {
	HTTPClient         *http.Client
	PipelineClient     pipeline.Client
	CodeHubClient      codehub.Client
	StarClient         star.StarClient
	BenchSyncClient    bench.BenchSyncClient
	BranchAuditor      BranchAuditor
	GroupSyncQueue     *GroupSyncQueue
	GroupSyncStepDelay *time.Duration
	OAuthTokenManager  *OAuthTokenManager
}

// Container 聚合后端全部仓储、外部客户端、后台队列与领域服务实例
type Container struct {
	Store           *repositories.Store
	Cfg             *models.Config
	TokenManager    *token.TokenManager
	PipelineClient  pipeline.Client
	CodeHubClient   codehub.Client
	StarClient      star.StarClient
	BenchSyncClient bench.BenchSyncClient
	BranchAuditor   BranchAuditor
	GroupSyncQueue  *GroupSyncQueue
	CommitterCache  *CommitterCache
	MergeGateEngine *MergeGateEngine

	Auth                  *AuthService
	SystemOptions         *SystemOptionsService
	Languages             *LanguageService
	MR                    *MRService
	Execution             *ExecutionService
	Repos                 *RepoService
	Pipelines             *PipelineService
	Schemes               *ExecutionSchemeService
	PipelineSync          *PipelineSyncService
	ManagedGroups         *ManagedGroupService
	ManagedRepos          *ManagedRepoService
	Approvals             *ManagedApprovalService
	ApprovalReviewers     *ApprovalReviewerService
	Compliance            *ComplianceService
	ComplianceScheduler   *ComplianceScheduler
	ComplianceRemediation *ComplianceRemediationService
	Committers            *CommitterService
	MergeGate             *MergeGateService
	OAuthTokenManager     *OAuthTokenManager
}

// NewContainer 基于注入的 *gorm.DB 与 *models.Config 指针装配完整的三层 DI 服务容器
func NewContainer(db *gorm.DB, cfg *models.Config, opts *ContainerOptions) *Container {
	if cfg == nil {
		cfg = &models.Config{}
	}
	var o ContainerOptions
	if opts != nil {
		o = *opts
	}

	httpClient := o.HTTPClient
	if httpClient == nil {
		httpClient = utils.NewInsecureHTTPClient(60 * time.Second)
	}
	pipelineHTTPClient := o.HTTPClient
	if pipelineHTTPClient == nil {
		pipelineHTTPClient = utils.NewInsecureHTTPClient(cfg.PipelineSystem.EffectiveHTTPTimeout())
	}
	apigHTTPClient := o.HTTPClient
	if apigHTTPClient == nil {
		apigHTTPClient = utils.NewInsecureHTTPClient(cfg.PipelineSystem.APIG.EffectiveTimeout())
	}

	store := repositories.NewStore(db)
	tokenMgr := token.NewTokenManager(cfg.PipelineSystem.APIG, apigHTTPClient)

	codehubLimiter := utils.NewRateLimiter(utils.RateLimiterOptions{
		PerMinute: cfg.CodeHub.RateLimitPerMinute,
		PerHour:   cfg.CodeHub.RateLimitPerHour,
		HourBurst: cfg.CodeHub.RateLimitHourBurst,
	})

	pipelineClient := o.PipelineClient
	if pipelineClient == nil {
		var pStore pipeline.Store
		if db != nil {
			pStore = pipeline.NewGormPipelineStore(db)
		}
		pc := pipeline.NewHTTPClient(cfg.PipelineSystem, tokenMgr, pStore, pipelineHTTPClient)
		pc.SetAPIGHTTPClient(apigHTTPClient)
		pipelineClient = pc
	}

	codehubClient := o.CodeHubClient
	if codehubClient == nil {
		ch := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), httpClient)
		ch.SetRateLimiter(codehubLimiter)
		codehubClient = ch
	}

	starClient := o.StarClient
	if starClient == nil {
		starClient = star.NewStarClient(cfg.StarSmartSheet, httpClient)
	}

	benchClient := o.BenchSyncClient
	if benchClient == nil {
		var bStore bench.BenchSyncStore
		if db != nil {
			bStore = bench.NewGormBenchSyncStore(db)
		}
		benchClient = bench.NewBenchSyncClient(cfg.BenchSync, cfg.Auth, bStore, httpClient)
	}

	branchAuditor := o.BranchAuditor
	if branchAuditor == nil {
		branchAuditor = NewBranchAuditor(db, codehubClient)
	}

	syncQueue := o.GroupSyncQueue
	if syncQueue == nil {
		stepDelay := DefaultGroupSyncStepDelay
		if o.GroupSyncStepDelay != nil {
			stepDelay = *o.GroupSyncStepDelay
		}
		syncQueue = NewGroupSyncQueue(db, codehubClient, benchClient, branchAuditor, stepDelay)
	}

	committerCache := NewCommitterCache()
	mergeGateEngine := NewDefaultMergeGateEngine(committerCache)
	langService := NewLanguageService(cfg)
	complianceSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, codehubClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	complianceScheduler := NewComplianceScheduler(store.Compliance, store.ManagedRepos, complianceSvc, branchAuditor, cfg)
	complianceScheduler.SetRateLimiter(codehubLimiter)
	remediationSvc := NewComplianceRemediationService(complianceSvc, store.Compliance, store.ManagedRepos, codehubClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

	// OAuth 用户身份管理器：仅配置启用且 DB 就绪时创建；nil 时全部调用回落服务 token（灰度开关）
	oauthMgr := o.OAuthTokenManager
	if oauthMgr == nil && cfg.CodeHubOAuth.Enabled && db != nil {
		oauthMgr = NewOAuthTokenManager(cfg.EffectiveCodeHubOAuthConfig(), store.OauthTokens, httpClient)
	}
	remediationSvc.SetOAuthTokenManager(oauthMgr)

	// bench 克隆走 30 分钟仓级 CI token（仅 OAuth 启用时注入；换发失败时 code-bench 回落既有凭证）
	if httpBench, ok := benchClient.(*bench.HTTPBenchSyncClient); ok && oauthMgr.Enabled() {
		httpBench.SetCloneTokenIssuer(func(ctx context.Context, userID uint, projectID string) (string, error) {
			token, _, err := oauthMgr.CreateCIToken(ctx, userID, projectID)
			return token, err
		})
	}

	approvalsSvc := NewManagedApprovalService(store.Approvals, store.ApprovalReviewers, store.Users, store.ManagedGroups, store.ManagedRepos, codehubClient, benchClient)
	approvalsSvc.SetBaselineInitializer(remediationSvc)

	return &Container{
		Store:           store,
		Cfg:             cfg,
		TokenManager:    tokenMgr,
		PipelineClient:  pipelineClient,
		CodeHubClient:   codehubClient,
		StarClient:      starClient,
		BenchSyncClient: benchClient,
		BranchAuditor:   branchAuditor,
		GroupSyncQueue:  syncQueue,
		CommitterCache:  committerCache,
		MergeGateEngine: mergeGateEngine,

		Auth:                  NewAuthService(store.Users, cfg),
		SystemOptions:         NewSystemOptionsService(store.Users),
		Languages:             langService,
		MR:                    NewMRService(store.MrExec, store.CodeRepos, codehubClient),
		Execution:             NewExecutionService(store.MrExec, store.Pipelines, store.ManagedRepos, store.CodeRepos, cfg),
		Repos:                 NewRepoService(store.CodeRepos, store.Users, store.Pipelines, pipelineClient, codehubClient, cfg),
		Pipelines:             NewPipelineService(store.Pipelines, store, pipelineClient, cfg),
		Schemes:               NewExecutionSchemeService(store.Pipelines, store.CodeRepos, pipelineClient, langService, cfg),
		PipelineSync:          NewPipelineSyncService(store.Pipelines, store.CodeRepos, store, pipelineClient),
		ManagedGroups:         NewManagedGroupService(store.ManagedGroups, store.ManagedRepos, store.Compliance, store, codehubClient, syncQueue),
		ManagedRepos:          NewManagedRepoService(store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, codehubClient, benchClient, branchAuditor),
		Approvals:             approvalsSvc,
		ApprovalReviewers:     NewApprovalReviewerService(store.ApprovalReviewers, store.Approvals, store.Users, store.ManagedGroups),
		Compliance:            complianceSvc,
		ComplianceScheduler:   complianceScheduler,
		ComplianceRemediation: remediationSvc,
		Committers:            NewCommitterService(store.Committers, store.Users, store.ManagedRepos, starClient, benchClient, committerCache),
		MergeGate:             NewMergeGateService(mergeGateEngine, store.Committers),
		OAuthTokenManager:     oauthMgr,
	}
}
