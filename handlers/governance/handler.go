package governance

import (
	govsvc "code-pipeline/services/governance"

	"github.com/gin-gonic/gin"
)

// Handler 聚合站内通知、R1 四象限评估、R3 批量清理、R4 认领、R5/R6 看板与日常收尾 HTTP 处理器
type Handler struct {
	govSvc *govsvc.Service
}

// NewHandler 构造注入治理领域服务的 HTTP 处理器
func NewHandler(govSvc *govsvc.Service) *Handler {
	return &Handler{govSvc: govSvc}
}

// RegisterRoutes 注册代码仓治理专项相关路由
func (h *Handler) RegisterRoutes(_, authed, admin *gin.RouterGroup) {
	// 站内通知中心（登录用户本人）
	authed.GET("/notifications", h.ListMyNotifications)
	authed.GET("/notifications/unread-count", h.CountMyUnreadNotifications)
	authed.POST("/notifications/:id/read", h.MarkMyNotificationRead)
	authed.POST("/notifications/read-all", h.MarkAllMyNotificationsRead)

	// R1 四象限价值打标与清单导出
	authed.GET("/managed-repos/governance/quadrants", h.GetQuadrants)
	authed.GET("/managed-repos/governance/quadrants/export", h.ExportQuadrants)

	// R6 治理看板：部门/组排行榜、趋势、进度与周报自动化
	authed.GET("/managed-repos/governance/leaderboard", h.GetLeaderboard)
	authed.GET("/managed-repos/governance/trends", h.GetTrends)
	authed.GET("/managed-repos/governance/progress", h.GetProgress)
	authed.GET("/managed-repos/governance/weekly-report", h.GetWeeklyReport)

	// R3 跨仓批量分支清理编排（管理员专属）
	admin.POST("/managed-repos/governance/branch-cleanup/dry-run", h.DryRunBranchCleanup)
	admin.POST("/managed-repos/governance/branch-cleanup/jobs", h.CreateBranchCleanupJob)
	admin.GET("/managed-repos/governance/branch-cleanup/jobs", h.ListBranchCleanupJobs)
	admin.GET("/managed-repos/governance/branch-cleanup/jobs/:id", h.GetBranchCleanupJob)
	admin.POST("/managed-repos/governance/branch-cleanup/jobs/:id/cancel", h.CancelBranchCleanupJob)
	admin.POST("/managed-repos/governance/branch-cleanup/jobs/:id/retry", h.RetryBranchCleanupJob)
	admin.POST("/managed-repos/governance/branch-cleanup/items/:item_id/restore", h.RestoreBranchCleanupItem)

	// R4 未合并分支认领台账与批量通知
	authed.GET("/managed-repos/governance/branch-claims", h.ListBranchClaims)
	authed.GET("/managed-repos/governance/branch-claims/export", h.ExportBranchClaims)
	authed.POST("/managed-repos/governance/branch-claims/claim", h.ClaimBranch)
	admin.POST("/managed-repos/governance/branch-claims/notify", h.BatchNotifyBranchClaims)

	// 管理员日常巡检收尾手动触发（采集快照 + 豁免提醒 + 分支认领超期检查）
	admin.POST("/managed-repos/governance/housekeeping", h.TriggerDailyHousekeeping)
}
