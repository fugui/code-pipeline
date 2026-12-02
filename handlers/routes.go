package handlers

import (
	commonAuth "code-common/backend/auth"
	"code-pipeline/database"
	"code-pipeline/models"

	"github.com/gin-gonic/gin"
)

// RegisterRoutes 注册 code-pipeline 全部 HTTP API 路由
func RegisterRoutes(r *gin.Engine) {
	api := r.Group("/api")
	{
		// 免密路由
		api.POST("/login", Login)
		api.GET("/auth/config", GetAuthConfig)
		api.GET("/oauth2/authorize", StartOAuth2Flow)
		api.GET("/oauth2/callback", OAuth2Callback)
		api.POST("/webhook", HandleWebhook)

		// 第三方任务日志上报免密端点
		api.POST("/report/execution-log", ReportExecutionLog)
		api.POST("/report/build-log", ReportExecutionLog)
		api.POST("/report/code-check-log", ReportExecutionLog)
		api.POST("/v1/report/execution-log", ReportExecutionLog)
		api.POST("/v1/report/build-log", ReportExecutionLog)
		api.POST("/v1/report/code-check-log", ReportExecutionLog)

		// Merge Gate API (免认证信任模式, CodeHub 平台同步调用)
		api.GET("/merge-gate/verify", MergeGateVerify)
		api.GET("/merge-gate/projects/:project_id/merge_requests/:mr_iid/username/:username", CheckMergeGate)

		// 受保护路由 (全员登录可访问)
		api.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
			JWTSecretGetter: func() string { return models.AppConfig.Auth.JWTSecret },
			DB:              database.DB,
			MergeDBRoles:    true,
			OnUserNotFound:  ProvisionPipelineUser,
			OnUserSynced:    SyncPipelineUser,
		}))
		{
			api.GET("/me", GetMe)
			api.PATCH("/password", UpdatePassword)
			api.GET("/system-options", GetSystemOptions)
			api.GET("/users", GetUsers)

			// Merge Request 实时看护与全览相关接口
			api.GET("/mr/hook", GetMrEvents)
			api.GET("/mr/hook/:id", GetMrEventDetail)
			api.GET("/mr/list", GetMrListFromGit)

			// 仓库配置路由
			api.GET("/repos", GetRepos)
			api.GET("/repos/filter-options", GetRepoFilterOptions)
			api.GET("/repos/:id", GetRepoDetails)
			api.POST("/repos/:id/trigger", TriggerRepo)
			api.GET("/repos/:id/latest-log", GetRepoLatestLog)
			api.GET("/repos/:id/branches", GetRepoBranches)
			api.GET("/repos/:id/webhook", CheckRepoWebhook)

			// 独立被管代码仓与嵌套组管理路由 (只读与全员接口)
			api.GET("/managed-groups", GetManagedGroups)
			api.GET("/managed-repos", GetManagedRepos)
			api.GET("/managed-repos/linkage-summary", GetManagedReposLinkageSummary)
			api.GET("/managed-repos/:id/branches_audit", GetManagedRepoBranchAudit)
			api.POST("/managed-repos/:id/branches_audit/notify", NotifyBranchOwner)

			// 审批单据全员接口
			api.GET("/managed-approvals", GetManagedApprovals)
			api.POST("/managed-approvals", CreateManagedApproval)

			// 合规管控只读接口
			api.GET("/managed-repos/compliance/baseline", GetGlobalComplianceBaseline)
			api.GET("/managed-repos/compliance/baselines", GetComplianceBaselines)
			api.GET("/managed-repos/compliance/baselines/:id", GetComplianceBaseline)
			api.GET("/managed-repos/compliance/default-rules", GetDefaultComplianceRules)
			api.GET("/managed-repos/:id/compliance/report", GetRepoComplianceReport)
			api.GET("/managed-repos/dashboard/stats", GetManagedDashboardStats)

			// 流水线配置与方案只读/触发接口
			api.GET("/pipeline-groups", GetPipelineGroups)
			api.GET("/pipelines", GetPipelines)
			api.GET("/execution-schemes", GetExecutionSchemes)
			api.GET("/execution-schemes/supported-languages", GetSupportedLanguages)
			api.POST("/execution-schemes/:id/run", RunExecutionScheme)

			// Committer 个体管理查询接口
			api.GET("/managed-repos/committers", GetCommitters)
			api.GET("/managed-repos/committers/filter-options", GetCommitterFilterOptions)
			api.GET("/managed-repos/committers/:id", GetCommitter)
			api.GET("/managed-repos/merge-gate-logs", GetMergeGateLogs)

			// 看板状态大屏接口
			api.GET("/dashboard/stats", GetDashboardStats)

			// 管理员专属路由 (需要超级管理员或 pipeline_admin 权限)
			admin := api.Group("")
			admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))
			{
				// 审批单据核准与驳回
				admin.POST("/managed-approvals/:id/approve", ApproveManagedApproval)
				admin.POST("/managed-approvals/:id/reject", RejectManagedApproval)

				// 仓库 Webhook 注册
				admin.POST("/repos/:id/webhook", RegisterRepoWebhook)

				// 独立被管代码仓与嵌套组写/管控路由
				admin.POST("/managed-groups", CreateManagedGroup)
				admin.POST("/managed-groups/:id/sync", SyncManagedGroup)
				admin.POST("/managed-groups/:id/toggle-hide", ToggleGroupHide)
				admin.DELETE("/managed-groups/:id", DeleteManagedGroup)
				admin.POST("/managed-repos", CreateManagedRepo)
				admin.PATCH("/managed-repos/batch", BatchUpdateManagedRepos)
				admin.PATCH("/managed-repos/:id", UpdateManagedRepo)
				admin.POST("/managed-repos/onboard-bench", OnboardManagedReposToBench)
				admin.POST("/managed-repos/offboard-bench", OffboardManagedReposFromBench)
				admin.POST("/managed-repos/:id/retry-sync", RetrySyncManagedRepoToBench)
				admin.POST("/managed-repos/:id/branches", CreateManagedBranch)
				admin.POST("/managed-repos/:id/toggle-archive", ToggleRepoArchive)
				admin.POST("/managed-repos/:id/toggle-hide", ToggleRepoHide)
				admin.POST("/managed-acl", ConfigureManagedACL)
				admin.POST("/managed-repos/:id/branches_audit/trigger", TriggerManagedRepoBranchAudit)
				admin.POST("/managed-repos/:id/branches/cleanup", CleanupManagedBranches)

				// 合规基线管理与巡检路由
				admin.PUT("/managed-repos/compliance/baseline", UpdateGlobalComplianceBaseline)
				admin.POST("/managed-repos/compliance/baselines", CreateComplianceBaseline)
				admin.PUT("/managed-repos/compliance/baselines/:id", UpdateComplianceBaseline)
				admin.DELETE("/managed-repos/compliance/baselines/:id", DeleteComplianceBaseline)
				admin.POST("/managed-repos/compliance/audit", TriggerComplianceAudit)
				admin.POST("/managed-repos/:id/compliance/audit", TriggerSingleRepoComplianceAudit)
				admin.POST("/managed-repos/:id/compliance/remote-check", TriggerRepoRemoteProtectionCheck)

				// Committer 个体管理写/管控接口
				admin.POST("/managed-repos/committers", CreateCommitter)
				admin.PUT("/managed-repos/committers/:id", UpdateCommitter)
				admin.DELETE("/managed-repos/committers/:id", DeleteCommitter)
				admin.POST("/managed-repos/committers/:id/dismiss", DismissCommitter)
				admin.POST("/managed-repos/committers/:id/reactivate", ReactivateCommitter)

				// Star smartSheet 同步 (super_admin 专属, handler 内部校验)
				admin.POST("/managed-repos/committers/sync", SyncCommitters)

				// 门禁拦截日志清理 (admin 专属)
				admin.DELETE("/managed-repos/merge-gate-logs", ClearMergeGateLogs)

				// 流水线组写/管控接口
				admin.POST("/pipeline-groups", CreatePipelineGroup)
				admin.PUT("/pipeline-groups/:id", UpdatePipelineGroup)
				admin.DELETE("/pipeline-groups/:id", DeletePipelineGroup)
				admin.POST("/pipeline-groups/:id/pipelines", AttachDetachPipelinesToGroup)

				// 流水线配置写/管控接口
				admin.POST("/pipelines", CreatePipeline)
				admin.PUT("/pipelines/:id", UpdatePipeline)
				admin.DELETE("/pipelines/:id", DeletePipeline)
				admin.GET("/pipelines/fetch-info", FetchPipelineInfoFromRemote)

				// 执行方案写/管控接口
				admin.POST("/execution-schemes", CreateExecutionScheme)
				admin.PUT("/execution-schemes/:id", UpdateExecutionScheme)
				admin.DELETE("/execution-schemes/:id", DeleteExecutionScheme)
				admin.POST("/execution-schemes/sync", SyncExecutionSchemes)
				admin.POST("/execution-schemes/diff", CalculateExecutionSchemeDiff)
				admin.POST("/execution-schemes/sync-confirm", ConfirmSyncExecutionSchemes)
				admin.POST("/execution-schemes/sync-item", SyncSingleExecutionSchemeItem)
			}
		}
	}
}
