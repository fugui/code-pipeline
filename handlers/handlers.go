package handlers

import (
	authhandler "code-pipeline/handlers/auth"
	compliancehandler "code-pipeline/handlers/compliance"
	govhandler "code-pipeline/handlers/governance"
	pipelinehandler "code-pipeline/handlers/pipeline"
	repohandler "code-pipeline/handlers/repo"
	"code-pipeline/models"
	"code-pipeline/services"

	"gorm.io/gorm"
)

// Handlers 聚合四大业务域 HTTP 子处理器、配置指针与认证 DB 引用
type Handlers struct {
	Auth       *authhandler.Handler
	Pipeline   *pipelinehandler.Handler
	Repo       *repohandler.Handler
	Compliance *compliancehandler.Handler
	Governance *govhandler.Handler

	cfg    *models.Config
	authDB *gorm.DB
}

// New 构造注入领域服务容器与配置指针的 Handlers 组合门面
func New(svc *services.Container, cfg *models.Config, authDB *gorm.DB) *Handlers {
	if cfg == nil && svc != nil {
		cfg = svc.Cfg
	}
	if cfg == nil {
		cfg = &models.Config{}
	}
	var authH *authhandler.Handler
	var pipeH *pipelinehandler.Handler
	var repoH *repohandler.Handler
	var compH *compliancehandler.Handler
	var govH *govhandler.Handler

	if svc != nil {
		authH = authhandler.NewHandler(svc.Auth, svc.SystemOptions, svc.OAuthTokenManager, cfg)
		pipeH = pipelinehandler.NewHandler(svc.Pipelines, svc.Schemes, svc.PipelineSync, svc.Execution, svc.Languages, svc.Repos, svc.MR, cfg)
		repoH = repohandler.NewHandler(svc.ManagedRepos, svc.ManagedGroups, svc.Approvals, svc.ApprovalReviewers, svc.Committers, svc.MergeGate)
		compH = compliancehandler.NewHandler(svc.Compliance, svc.ComplianceScheduler, svc.ComplianceRemediation)
		govH = govhandler.NewHandler(svc.Governance)
	} else {
		authH = authhandler.NewHandler(nil, nil, nil, cfg)
		pipeH = pipelinehandler.NewHandler(nil, nil, nil, nil, nil, nil, nil, cfg)
		repoH = repohandler.NewHandler(nil, nil, nil, nil, nil, nil)
		compH = compliancehandler.NewHandler(nil, nil, nil)
		govH = govhandler.NewHandler(nil)
	}

	return &Handlers{
		Auth:       authH,
		Pipeline:   pipeH,
		Repo:       repoH,
		Compliance: compH,
		Governance: govH,
		cfg:        cfg,
		authDB:     authDB,
	}
}
