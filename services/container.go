package services

import (
	"context"
	"log"
	"net/http"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	authsvc "code-pipeline/services/auth"
	benchclient "code-pipeline/services/clients/bench"
	"code-pipeline/services/clients/codehub"
	pipelineclient "code-pipeline/services/clients/pipeline"
	starclient "code-pipeline/services/clients/star"
	tokenclient "code-pipeline/services/clients/token"
	compliancesvc "code-pipeline/services/compliance"
	govsvc "code-pipeline/services/governance"
	pipelinesvc "code-pipeline/services/pipeline"
	reposvc "code-pipeline/services/repo"
	"code-pipeline/utils"

	"gorm.io/gorm"
)

// ContainerOptions 允许测试或调用方按需覆写外部客户端与队列节流参数
type ContainerOptions struct {
	HTTPClient         *http.Client
	PipelineClient     pipelineclient.Client
	CodeHubClient      codehub.Client
	StarClient         starclient.StarClient
	BenchSyncClient    benchclient.BenchSyncClient
	BranchAuditor      reposvc.BranchAuditor
	GroupSyncQueue     *reposvc.GroupSyncQueue
	GroupSyncStepDelay *time.Duration
	OAuthTokenManager  *authsvc.OAuthTokenManager
}

// Container 聚合后端全部仓储、外部客户端、后台队列与领域服务实例
type Container struct {
	Store           *repositories.Store
	Cfg             *models.Config
	TokenManager    *tokenclient.TokenManager
	PipelineClient  pipelineclient.Client
	CodeHubClient   codehub.Client
	StarClient      starclient.StarClient
	BenchSyncClient benchclient.BenchSyncClient
	BranchAuditor   reposvc.BranchAuditor
	GroupSyncQueue  *reposvc.GroupSyncQueue
	CommitterCache  *reposvc.CommitterCache
	MergeGateEngine *reposvc.MergeGateEngine

	Auth                  *authsvc.AuthService
	SystemOptions         *authsvc.SystemOptionsService
	Languages             *pipelinesvc.LanguageService
	MR                    *pipelinesvc.MRService
	Execution             *pipelinesvc.ExecutionService
	Repos                 *pipelinesvc.CIRepoService
	Pipelines             *pipelinesvc.PipelineService
	Schemes               *pipelinesvc.ExecutionSchemeService
	PipelineSync          *pipelinesvc.PipelineSyncService
	ManagedGroups         *reposvc.GroupService
	ManagedRepos          *reposvc.RepoService
	Approvals             *reposvc.ApprovalService
	ApprovalReviewers     *reposvc.ApprovalReviewerService
	Compliance            *compliancesvc.ComplianceService
	ComplianceScheduler   *compliancesvc.ComplianceScheduler
	ComplianceRemediation *compliancesvc.RemediationService
	Governance            *govsvc.Service
	Committers            *reposvc.CommitterService
	MergeGate             *reposvc.MergeGateService
	OAuthTokenManager     *authsvc.OAuthTokenManager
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
	tokenMgr := tokenclient.NewTokenManager(cfg.PipelineSystem.APIG, apigHTTPClient)

	codehubLimiter := utils.NewRateLimiter(utils.RateLimiterOptions{
		PerMinute: cfg.CodeHub.RateLimitPerMinute,
		PerHour:   cfg.CodeHub.RateLimitPerHour,
		HourBurst: cfg.CodeHub.RateLimitHourBurst,
	})

	pClient := o.PipelineClient
	if pClient == nil {
		var pStore pipelineclient.Store
		if db != nil {
			pStore = pipelineclient.NewGormPipelineStore(db)
		}
		pc := pipelineclient.NewHTTPClient(cfg.PipelineSystem, tokenMgr, pStore, pipelineHTTPClient)
		pc.SetAPIGHTTPClient(apigHTTPClient)
		pClient = pc
	}

	chClient := o.CodeHubClient
	if chClient == nil {
		ch := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), httpClient)
		ch.SetRateLimiter(codehubLimiter)
		chClient = ch
	}

	sClient := o.StarClient
	if sClient == nil {
		sClient = starclient.NewStarClient(cfg.StarSmartSheet, httpClient)
	}

	bClient := o.BenchSyncClient
	if bClient == nil {
		var bStore benchclient.BenchSyncStore
		if db != nil {
			bStore = benchclient.NewGormBenchSyncStore(db)
		}
		bClient = benchclient.NewBenchSyncClient(cfg.BenchSync, cfg.Auth, bStore, httpClient)
	}

	branchAuditor := o.BranchAuditor
	if branchAuditor == nil {
		branchAuditor = reposvc.NewBranchAuditor(db, chClient)
	}

	syncQueue := o.GroupSyncQueue
	if syncQueue == nil {
		stepDelay := reposvc.DefaultGroupSyncStepDelay
		if o.GroupSyncStepDelay != nil {
			stepDelay = *o.GroupSyncStepDelay
		}
		syncQueue = reposvc.NewGroupSyncQueue(db, chClient, bClient, branchAuditor, stepDelay)
	}

	committerCache := reposvc.NewCommitterCache()
	mergeGateEngine := reposvc.NewDefaultMergeGateEngine(committerCache)
	langService := pipelinesvc.NewLanguageService(cfg)
	complianceSvc := compliancesvc.NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	complianceScheduler := compliancesvc.NewComplianceScheduler(store.Compliance, store.ManagedRepos, complianceSvc, branchAuditor, cfg)
	complianceScheduler.SetRateLimiter(codehubLimiter)
	if db != nil {
		complianceScheduler.SetCycleLocker(newAdvisoryCycleLocker(db, 74202612))
	}
	remediationSvc := compliancesvc.NewRemediationService(complianceSvc, store.Compliance, store.ManagedRepos, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	governanceSvc := govsvc.NewService(store.Governance, store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, store.Approvals, chClient, branchAuditor, cfg, httpClient)
	complianceScheduler.SetPostCycleHook(governanceSvc.RunScheduledPostCycle)

	// OAuth 用户身份管理器：仅配置启用且 DB 就绪时创建；nil 时不注入以避免 typed-nil 接口陷阱
	oauthMgr := o.OAuthTokenManager
	if oauthMgr == nil && cfg.CodeHubOAuth.Enabled && db != nil {
		oauthMgr = authsvc.NewOAuthTokenManager(cfg.EffectiveCodeHubOAuthConfig(), store.OauthTokens, httpClient)
	}
	if oauthMgr != nil {
		remediationSvc.SetOAuthTokenResolver(oauthMgr)
		complianceSvc.SetOAuthTokenResolver(oauthMgr)
		if gormAuditor, ok := branchAuditor.(*reposvc.GormBranchAuditor); ok {
			gormAuditor.SetOAuthTokenResolver(oauthMgr, cfg)
		}
	}

	// bench 克隆走 30 分钟仓级 CI token（仅 OAuth 启用时注入；换发失败时 code-bench 回落既有凭证）
	if httpBench, ok := bClient.(*benchclient.HTTPBenchSyncClient); ok && oauthMgr != nil && oauthMgr.Enabled() {
		httpBench.SetCloneTokenIssuer(func(ctx context.Context, userID uint, projectID string) (string, error) {
			token, _, err := oauthMgr.CreateCIToken(ctx, userID, projectID)
			return token, err
		})
	}

	approvalsSvc := reposvc.NewApprovalService(store.Approvals, store.ApprovalReviewers, store.Users, store.ManagedGroups, store.ManagedRepos, chClient, bClient)
	approvalsSvc.SetBaselineInitializer(remediationSvc)
	approvalsSvc.SetCodeRepoRepo(store.CodeRepos)
	approvalsSvc.SetConfig(cfg)
	approvalsSvc.SetQuadrantEvidenceProvider(governanceSvc)
	approvalsSvc.SetNotifier(governanceSvc)

	managedReposSvc := reposvc.NewRepoService(store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, chClient, bClient, branchAuditor)
	managedReposSvc.SetApprovalRepo(store.Approvals)
	managedReposSvc.SetBranchClaimNotifier(governanceSvc)
	managedReposSvc.SetConfig(cfg)
	if oauthMgr != nil {
		managedReposSvc.SetOAuthTokenResolver(oauthMgr)
	}

	mrSvc := pipelinesvc.NewMRService(store.MrExec)
	mrSvc.SetConfig(cfg)
	if db != nil {
		mrSvc.SetCycleLocker(newAdvisoryCycleLocker(db, 74202613))
	}

	return &Container{
		Store:           store,
		Cfg:             cfg,
		TokenManager:    tokenMgr,
		PipelineClient:  pClient,
		CodeHubClient:   chClient,
		StarClient:      sClient,
		BenchSyncClient: bClient,
		BranchAuditor:   branchAuditor,
		GroupSyncQueue:  syncQueue,
		CommitterCache:  committerCache,
		MergeGateEngine: mergeGateEngine,

		Auth:                  authsvc.NewAuthService(store.Users, cfg),
		SystemOptions:         authsvc.NewSystemOptionsService(store.Users, cfg),
		Languages:             langService,
		MR:                    mrSvc,
		Execution:             pipelinesvc.NewExecutionService(store.MrExec, store.Pipelines, store.ManagedRepos, store.CodeRepos, cfg),
		Repos:                 pipelinesvc.NewCIRepoService(store.CodeRepos, store.Users, store.Pipelines, pClient, chClient, cfg),
		Pipelines:             pipelinesvc.NewPipelineService(store.Pipelines, store, pClient, cfg),
		Schemes:               pipelinesvc.NewExecutionSchemeService(store.Pipelines, store.CodeRepos, pClient, langService, cfg),
		PipelineSync:          pipelinesvc.NewPipelineSyncService(store.Pipelines, store.CodeRepos, store, pClient),
		ManagedGroups:         reposvc.NewGroupService(store.ManagedGroups, store.ManagedRepos, store.Compliance, store, chClient, syncQueue),
		ManagedRepos:          managedReposSvc,
		Approvals:             approvalsSvc,
		ApprovalReviewers:     reposvc.NewApprovalReviewerService(store.ApprovalReviewers, store.Approvals, store.Users, store.ManagedGroups),
		Compliance:            complianceSvc,
		ComplianceScheduler:   complianceScheduler,
		ComplianceRemediation: remediationSvc,
		Governance:            governanceSvc,
		Committers:            reposvc.NewCommitterService(store.Committers, store.Users, store.ManagedRepos, sClient, bClient, committerCache),
		MergeGate:             reposvc.NewMergeGateService(mergeGateEngine, store.Committers),
		OAuthTokenManager:     oauthMgr,
	}
}

func newAdvisoryCycleLocker(db *gorm.DB, lockID int64) func(context.Context) (func(), bool, error) {
	return func(ctx context.Context) (func(), bool, error) {
		sqlDB, err := db.DB()
		if err != nil {
			return nil, false, err
		}
		conn, err := sqlDB.Conn(ctx)
		if err != nil {
			return nil, false, err
		}
		var acquired bool
		if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", lockID).Scan(&acquired); err != nil {
			if closeErr := conn.Close(); closeErr != nil {
				log.Printf("[ComplianceScheduler] close lock conn failed: %v", closeErr)
			}
			return nil, false, err
		}
		if !acquired {
			if closeErr := conn.Close(); closeErr != nil {
				log.Printf("[ComplianceScheduler] close lock conn failed: %v", closeErr)
			}
			return nil, false, nil
		}
		release := func() {
			unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var unlocked bool
			if err := conn.QueryRowContext(unlockCtx, "SELECT pg_advisory_unlock($1)", lockID).Scan(&unlocked); err != nil {
				log.Printf("[ComplianceScheduler] release advisory lock %d failed: %v", lockID, err)
			}
			if closeErr := conn.Close(); closeErr != nil {
				log.Printf("[ComplianceScheduler] close unlocked conn failed: %v", closeErr)
			}
		}
		return release, true, nil
	}
}
