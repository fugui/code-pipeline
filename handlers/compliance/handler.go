package compliance

import (
	compliancesvc "code-pipeline/services/compliance"

	"github.com/gin-gonic/gin"
)

// Handler 聚合仓库合规基线、巡检调度、豁免与一键自愈 HTTP 处理器
type Handler struct {
	complianceSvc  *compliancesvc.ComplianceService
	scheduler      *compliancesvc.ComplianceScheduler
	remediationSvc *compliancesvc.RemediationService
}

// NewHandler 构造注入合规域服务的 HTTP 处理器
func NewHandler(
	complianceSvc *compliancesvc.ComplianceService,
	scheduler *compliancesvc.ComplianceScheduler,
	remediationSvc *compliancesvc.RemediationService,
) *Handler {
	return &Handler{
		complianceSvc:  complianceSvc,
		scheduler:      scheduler,
		remediationSvc: remediationSvc,
	}
}

// RegisterRoutes 注册合规基线、巡检、自愈与豁免路由
func (h *Handler) RegisterRoutes(_, authed, admin *gin.RouterGroup) {
	// 登录态只读与 Owner 自助接口
	authed.GET("/managed-repos/compliance/baseline", h.GetGlobalComplianceBaseline)
	authed.GET("/managed-repos/compliance/baselines", h.GetComplianceBaselines)
	authed.GET("/managed-repos/compliance/baselines/:id", h.GetComplianceBaseline)
	authed.GET("/managed-repos/compliance/default-rules", h.GetDefaultComplianceRules)
	authed.GET("/managed-repos/compliance/reports", h.ListComplianceReports)
	authed.GET("/managed-repos/:id/compliance/report", h.GetRepoComplianceReport)
	authed.GET("/managed-repos/:id/compliance/history", h.GetRepoComplianceHistory)
	authed.POST("/managed-repos/:id/compliance/audit", h.TriggerSingleRepoComplianceAudit)
	authed.POST("/managed-repos/:id/compliance/remediate/plan", h.PlanRepoComplianceRemediation)
	authed.POST("/managed-repos/:id/compliance/remediate/apply", h.ApplyRepoComplianceRemediation)
	authed.POST("/managed-repos/:id/compliance/remediate/:log_id/rollback", h.RollbackRepoComplianceRemediation)
	authed.GET("/managed-repos/:id/compliance/remediate/logs", h.ListRepoComplianceRemediationLogs)
	authed.GET("/managed-repos/:id/compliance/exemptions", h.ListRepoComplianceExemptions)
	authed.GET("/managed-repos/dashboard/stats", h.GetManagedDashboardStats)

	// 管理员专属写/管控接口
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
	admin.POST("/managed-repos/:id/compliance/exemptions/:exemption_id/renew", h.RenewRepoComplianceExemption)
	admin.DELETE("/managed-repos/:id/compliance/exemptions/:exemption_id", h.DeleteRepoComplianceExemption)
	admin.POST("/managed-repos/compliance/batch-remediate/plan", h.BatchPlanComplianceRemediation)
	admin.POST("/managed-repos/compliance/batch-remediate/apply", h.BatchApplyComplianceRemediation)
}
