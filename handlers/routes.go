package handlers

import (
	commonAuth "code-common/backend/auth"

	"github.com/gin-gonic/gin"
)

// RegisterRoutes 注册 code-pipeline 全部 HTTP API 路由
func RegisterRoutes(r *gin.Engine, h *Handlers) {
	api := r.Group("/api")
	{
		// 免密路由
		api.POST("/login", h.Login)
		api.GET("/auth/config", h.GetAuthConfig)
		api.GET("/oauth2/authorize", h.StartOAuth2Flow)
		api.GET("/oauth2/callback", h.OAuth2Callback)
		api.POST("/webhook", h.HandleWebhook)

		// 第三方任务日志上报免密端点
		api.POST("/report/execution-log", h.ReportExecutionLog)
		api.POST("/report/build-log", h.ReportExecutionLog)
		api.POST("/report/code-check-log", h.ReportExecutionLog)
		api.POST("/v1/report/execution-log", h.ReportExecutionLog)
		api.POST("/v1/report/build-log", h.ReportExecutionLog)
		api.POST("/v1/report/code-check-log", h.ReportExecutionLog)

		// Merge Gate API (免认证信任模式, CodeHub 平台同步调用)
		api.GET("/merge-gate/verify", h.MergeGateVerify)
		api.GET("/merge-gate/projects/:project_id/merge_requests/:mr_iid/username/:username", h.CheckMergeGate)

		// CodeHub OAuth 用户授权回调 (免密路由，安全性由一次性 state 票据保障)
		api.GET("/codehub/oauth/callback", h.CodeHubOAuthCallback)

		// 受保护路由 (全员登录可访问)
		api.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
			JWTSecretGetter: func() string { return h.cfg.Auth.JWTSecret },
			DB:              h.authDB,
			MergeDBRoles:    true,
			OnUserNotFound:  ProvisionPipelineUser,
			OnUserSynced:    SyncPipelineUser,
		}))
		{
			api.GET("/me", h.GetMe)
			api.PATCH("/password", h.UpdatePassword)
			api.GET("/system-options", h.GetSystemOptions)
			api.GET("/users", h.GetUsers)

			// CodeHub OAuth 用户授权（个人级：发起授权/查询状态/解除授权）
			api.GET("/codehub/oauth/authorize", h.StartCodeHubOAuth)
			api.GET("/codehub/oauth/status", h.GetCodeHubOAuthStatus)
			api.DELETE("/codehub/oauth", h.DeleteCodeHubOAuth)

			// Merge Request 实时看护与全览相关接口
			api.GET("/mr/hook", h.GetMrEvents)
			api.GET("/mr/hook/:id", h.GetMrEventDetail)
			api.GET("/mr/list", h.GetMrListFromGit)

			// 仓库配置路由
			api.GET("/repos", h.GetRepos)
			api.GET("/repos/filter-options", h.GetRepoFilterOptions)
			api.GET("/repos/:id", h.GetRepoDetails)
			api.POST("/repos/:id/trigger", h.TriggerRepo)
			api.GET("/repos/:id/latest-log", h.GetRepoLatestLog)
			api.GET("/repos/:id/branches", h.GetRepoBranches)
			api.GET("/repos/:id/webhook", h.CheckRepoWebhook)

			// 独立被管代码仓与嵌套组管理路由 (只读与全员接口)
			api.GET("/managed-groups", h.GetManagedGroups)
			api.GET("/managed-repos", h.GetManagedRepos)
			api.GET("/managed-repos/arch-tree", h.GetManagedRepoArchTree)
			api.GET("/managed-repos/linkage-summary", h.GetManagedReposLinkageSummary)
			api.GET("/managed-repos/:id/branches_audit", h.GetManagedRepoBranchAudit)
			api.POST("/managed-repos/:id/branches_audit/notify", h.NotifyBranchOwner)

			// 审批单据与独立审核接口（审批权由独立审核人名单与作用域判定，与 admin 角色解耦）
			api.GET("/managed-approvals/capabilities", h.GetApprovalCapabilities)
			api.GET("/managed-approvals", h.GetManagedApprovals)
			api.POST("/managed-approvals", h.CreateManagedApproval)
			api.POST("/managed-approvals/:id/withdraw", h.WithdrawManagedApproval)
			api.POST("/managed-approvals/:id/approve", h.ApproveManagedApproval)
			api.POST("/managed-approvals/:id/reject", h.RejectManagedApproval)
			api.POST("/managed-approvals/:id/retry-provision", h.RetryManagedApprovalProvision)

			// 合规管控只读与 Owner 自助接口
			api.GET("/managed-repos/compliance/baseline", h.GetGlobalComplianceBaseline)
			api.GET("/managed-repos/compliance/baselines", h.GetComplianceBaselines)
			api.GET("/managed-repos/compliance/baselines/:id", h.GetComplianceBaseline)
			api.GET("/managed-repos/compliance/default-rules", h.GetDefaultComplianceRules)
			api.GET("/managed-repos/compliance/reports", h.ListComplianceReports)
			api.GET("/managed-repos/:id/compliance/report", h.GetRepoComplianceReport)
			api.GET("/managed-repos/:id/compliance/history", h.GetRepoComplianceHistory)
			api.POST("/managed-repos/:id/compliance/audit", h.TriggerSingleRepoComplianceAudit)
			api.POST("/managed-repos/:id/compliance/remediate/plan", h.PlanRepoComplianceRemediation)
			api.POST("/managed-repos/:id/compliance/remediate/apply", h.ApplyRepoComplianceRemediation)
			api.POST("/managed-repos/:id/compliance/remediate/:log_id/rollback", h.RollbackRepoComplianceRemediation)
			api.GET("/managed-repos/:id/compliance/remediate/logs", h.ListRepoComplianceRemediationLogs)
			api.GET("/managed-repos/:id/compliance/exemptions", h.ListRepoComplianceExemptions)
			api.GET("/managed-repos/dashboard/stats", h.GetManagedDashboardStats)

			// 流水线配置与方案只读/触发接口
			api.GET("/pipeline-groups", h.GetPipelineGroups)
			api.GET("/pipelines", h.GetPipelines)
			api.GET("/execution-schemes", h.GetExecutionSchemes)
			api.GET("/execution-schemes/supported-languages", h.GetSupportedLanguages)
			api.POST("/execution-schemes/:id/run", h.RunExecutionScheme)

			// Committer 个体管理查询接口
			api.GET("/managed-repos/committers", h.GetCommitters)
			api.GET("/managed-repos/committers/filter-options", h.GetCommitterFilterOptions)
			api.GET("/managed-repos/committers/:id", h.GetCommitter)
			api.GET("/managed-repos/merge-gate-logs", h.GetMergeGateLogs)

			// 看板状态大屏接口
			api.GET("/dashboard/stats", h.GetDashboardStats)

			// 管理员专属路由 (需要超级管理员或 pipeline_admin 权限)
			admin := api.Group("")
			admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))
			{
				// 审批审核人员配置（配置权归管理员，与审批权解耦）
				admin.GET("/managed-approvals/reviewers", h.ListApprovalReviewers)
				admin.POST("/managed-approvals/reviewers", h.CreateApprovalReviewer)
				admin.PUT("/managed-approvals/reviewers/:id", h.UpdateApprovalReviewer)
				admin.DELETE("/managed-approvals/reviewers/:id", h.DeleteApprovalReviewer)

				// 仓库 Webhook 注册
				admin.POST("/repos/:id/webhook", h.RegisterRepoWebhook)

				// 独立被管代码仓与嵌套组写/管控路由
				admin.POST("/managed-groups", h.CreateManagedGroup)
				admin.POST("/managed-groups/:id/sync", h.SyncManagedGroup)
				admin.POST("/managed-groups/:id/toggle-hide", h.ToggleGroupHide)
				admin.DELETE("/managed-groups/:id", h.DeleteManagedGroup)
				admin.PATCH("/managed-repos/batch", h.BatchUpdateManagedRepos)
				admin.PATCH("/managed-repos/:id", h.UpdateManagedRepo)
				admin.POST("/managed-repos/onboard-bench", h.OnboardManagedReposToBench)
				admin.POST("/managed-repos/offboard-bench", h.OffboardManagedReposFromBench)
				admin.POST("/managed-repos/:id/retry-sync", h.RetrySyncManagedRepoToBench)
				admin.POST("/managed-repos/:id/branches", h.CreateManagedBranch)
				admin.POST("/managed-repos/:id/toggle-archive", h.ToggleRepoArchive)
				admin.POST("/managed-repos/:id/toggle-hide", h.ToggleRepoHide)
				admin.POST("/managed-acl", h.ConfigureManagedACL)
				admin.POST("/managed-repos/:id/branches_audit/trigger", h.TriggerManagedRepoBranchAudit)
				admin.POST("/managed-repos/:id/branches/cleanup", h.CleanupManagedBranches)

				// 合规基线管理与巡检路由
				admin.PUT("/managed-repos/compliance/baseline", h.UpdateGlobalComplianceBaseline)
				admin.POST("/managed-repos/compliance/baselines", h.CreateComplianceBaseline)
				admin.PUT("/managed-repos/compliance/baselines/:id", h.UpdateComplianceBaseline)
				admin.DELETE("/managed-repos/compliance/baselines/:id", h.DeleteComplianceBaseline)
				admin.POST("/managed-repos/compliance/audit", h.TriggerComplianceAudit)
				admin.GET("/managed-repos/compliance/audit-jobs/active", h.GetActiveComplianceAuditJob)
				admin.GET("/managed-repos/compliance/audit-jobs/:job_id", h.GetComplianceAuditJob)
				admin.POST("/managed-repos/compliance/audit-jobs/:job_id/cancel", h.CancelComplianceAuditJob)
				admin.POST("/managed-repos/:id/compliance/remote-check", h.TriggerRepoRemoteProtectionCheck)
				admin.POST("/managed-repos/:id/compliance/exemptions", h.CreateRepoComplianceExemption)
				admin.DELETE("/managed-repos/:id/compliance/exemptions/:exemption_id", h.DeleteRepoComplianceExemption)
				admin.POST("/managed-repos/compliance/batch-remediate/plan", h.BatchPlanComplianceRemediation)
				admin.POST("/managed-repos/compliance/batch-remediate/apply", h.BatchApplyComplianceRemediation)

				// Committer 个体管理写/管控接口
				admin.POST("/managed-repos/committers", h.CreateCommitter)
				admin.PUT("/managed-repos/committers/:id", h.UpdateCommitter)
				admin.DELETE("/managed-repos/committers/:id", h.DeleteCommitter)
				admin.POST("/managed-repos/committers/:id/dismiss", h.DismissCommitter)
				admin.POST("/managed-repos/committers/:id/reactivate", h.ReactivateCommitter)

				// Star smartSheet 同步
				admin.POST("/managed-repos/committers/sync", h.SyncCommitters)

				// 门禁拦截日志清理 (admin 专属)
				admin.DELETE("/managed-repos/merge-gate-logs", h.ClearMergeGateLogs)

				// 流水线组写/管控接口
				admin.POST("/pipeline-groups", h.CreatePipelineGroup)
				admin.PUT("/pipeline-groups/:id", h.UpdatePipelineGroup)
				admin.DELETE("/pipeline-groups/:id", h.DeletePipelineGroup)
				admin.POST("/pipeline-groups/:id/pipelines", h.AttachDetachPipelinesToGroup)

				// 流水线配置写/管控接口
				admin.POST("/pipelines", h.CreatePipeline)
				admin.PUT("/pipelines/:id", h.UpdatePipeline)
				admin.DELETE("/pipelines/:id", h.DeletePipeline)
				admin.GET("/pipelines/fetch-info", h.FetchPipelineInfoFromRemote)

				// 执行方案写/管控接口
				admin.POST("/execution-schemes", h.CreateExecutionScheme)
				admin.PUT("/execution-schemes/:id", h.UpdateExecutionScheme)
				admin.DELETE("/execution-schemes/:id", h.DeleteExecutionScheme)
				admin.POST("/execution-schemes/sync", h.SyncExecutionSchemes)
				admin.POST("/execution-schemes/diff", h.CalculateExecutionSchemeDiff)
				admin.POST("/execution-schemes/sync-confirm", h.ConfirmSyncExecutionSchemes)
				admin.POST("/execution-schemes/sync-item", h.SyncSingleExecutionSchemeItem)
			}
		}
	}
}
