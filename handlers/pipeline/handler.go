package pipeline

import (
	"code-pipeline/models"
	pipelinesvc "code-pipeline/services/pipeline"

	"github.com/gin-gonic/gin"
)

// Handler 聚合流水线编排、同步、执行方案、CI 关联仓、MR 与 Webhook HTTP 处理器
type Handler struct {
	pipelineSvc *pipelinesvc.PipelineService
	schemeSvc   *pipelinesvc.ExecutionSchemeService
	syncSvc     *pipelinesvc.PipelineSyncService
	execSvc     *pipelinesvc.ExecutionService
	langSvc     *pipelinesvc.LanguageService
	ciRepoSvc   *pipelinesvc.CIRepoService
	mrSvc       *pipelinesvc.MRService
	cfg         *models.Config
}

// NewHandler 构造注入流水线业务域服务的 HTTP 处理器
func NewHandler(
	pipelineSvc *pipelinesvc.PipelineService,
	schemeSvc *pipelinesvc.ExecutionSchemeService,
	syncSvc *pipelinesvc.PipelineSyncService,
	execSvc *pipelinesvc.ExecutionService,
	langSvc *pipelinesvc.LanguageService,
	ciRepoSvc *pipelinesvc.CIRepoService,
	mrSvc *pipelinesvc.MRService,
	cfg *models.Config,
) *Handler {
	if cfg == nil {
		cfg = &models.Config{}
	}
	return &Handler{
		pipelineSvc: pipelineSvc,
		schemeSvc:   schemeSvc,
		syncSvc:     syncSvc,
		execSvc:     execSvc,
		langSvc:     langSvc,
		ciRepoSvc:   ciRepoSvc,
		mrSvc:       mrSvc,
		cfg:         cfg,
	}
}

// RegisterRoutes 注册流水线、执行方案、CI 关联仓与 Webhook/上报路由
func (h *Handler) RegisterRoutes(pub, authed, admin *gin.RouterGroup) {
	// 免密 Webhook 与三方任务日志上报端点
	pub.POST("/webhook", h.HandleWebhook)
	pub.POST("/report/execution-log", h.ReportExecutionLog)
	pub.POST("/report/build-log", h.ReportExecutionLog)
	pub.POST("/report/code-check-log", h.ReportExecutionLog)
	pub.POST("/v1/report/execution-log", h.ReportExecutionLog)
	pub.POST("/v1/report/build-log", h.ReportExecutionLog)
	pub.POST("/v1/report/code-check-log", h.ReportExecutionLog)

	// 登录态只读与触发接口
	authed.GET("/mr/hook", h.GetMrEvents)
	authed.GET("/mr/hook/:id", h.GetMrEventDetail)
	authed.GET("/mr/list", h.GetMrListFromGit)

	authed.GET("/repos", h.GetRepos)
	authed.GET("/repos/filter-options", h.GetRepoFilterOptions)
	authed.GET("/repos/:id", h.GetRepoDetails)
	authed.POST("/repos/:id/trigger", h.TriggerRepo)
	authed.GET("/repos/:id/latest-log", h.GetRepoLatestLog)
	authed.GET("/repos/:id/branches", h.GetRepoBranches)
	authed.GET("/repos/:id/webhook", h.CheckRepoWebhook)

	authed.GET("/pipeline-groups", h.GetPipelineGroups)
	authed.GET("/pipelines", h.GetPipelines)
	authed.GET("/execution-schemes", h.GetExecutionSchemes)
	authed.GET("/execution-schemes/supported-languages", h.GetSupportedLanguages)
	authed.POST("/execution-schemes/:id/run", h.RunExecutionScheme)
	authed.GET("/dashboard/stats", h.GetDashboardStats)

	// 管理员专属写/管控接口
	admin.POST("/repos/:id/webhook", h.RegisterRepoWebhook)

	admin.POST("/pipeline-groups", h.CreatePipelineGroup)
	admin.PUT("/pipeline-groups/:id", h.UpdatePipelineGroup)
	admin.DELETE("/pipeline-groups/:id", h.DeletePipelineGroup)
	admin.POST("/pipeline-groups/:id/pipelines", h.AttachDetachPipelinesToGroup)

	admin.POST("/pipelines", h.CreatePipeline)
	admin.PUT("/pipelines/:id", h.UpdatePipeline)
	admin.DELETE("/pipelines/:id", h.DeletePipeline)
	admin.GET("/pipelines/fetch-info", h.FetchPipelineInfoFromRemote)

	admin.POST("/execution-schemes", h.CreateExecutionScheme)
	admin.PUT("/execution-schemes/:id", h.UpdateExecutionScheme)
	admin.DELETE("/execution-schemes/:id", h.DeleteExecutionScheme)
	admin.POST("/execution-schemes/sync", h.SyncExecutionSchemes)
	admin.POST("/execution-schemes/diff", h.CalculateExecutionSchemeDiff)
	admin.POST("/execution-schemes/sync-confirm", h.ConfirmSyncExecutionSchemes)
	admin.POST("/execution-schemes/sync-item", h.SyncSingleExecutionSchemeItem)
}
