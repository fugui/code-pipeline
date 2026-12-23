package repo

import (
	reposvc "code-pipeline/services/repo"

	"github.com/gin-gonic/gin"
)

// Handler 聚合代码仓治理、嵌套组、建仓/保护分支审批、Committer 与 Merge Gate HTTP 处理器
type Handler struct {
	repoSvc     *reposvc.RepoService
	groupSvc    *reposvc.GroupService
	approvalSvc *reposvc.ApprovalService
	reviewerSvc *reposvc.ApprovalReviewerService
	commSvc     *reposvc.CommitterService
	gateSvc     *reposvc.MergeGateService
}

// NewHandler 构造注入代码仓治理域服务的 HTTP 处理器
func NewHandler(
	repoSvc *reposvc.RepoService,
	groupSvc *reposvc.GroupService,
	approvalSvc *reposvc.ApprovalService,
	reviewerSvc *reposvc.ApprovalReviewerService,
	commSvc *reposvc.CommitterService,
	gateSvc *reposvc.MergeGateService,
) *Handler {
	return &Handler{
		repoSvc:     repoSvc,
		groupSvc:    groupSvc,
		approvalSvc: approvalSvc,
		reviewerSvc: reviewerSvc,
		commSvc:     commSvc,
		gateSvc:     gateSvc,
	}
}

// RegisterRoutes 注册代码仓治理、审批流、Committer 与 Merge Gate 路由
func (h *Handler) RegisterRoutes(pub, authed, admin *gin.RouterGroup) {
	// Merge Gate 免认证信任接口 (CodeHub 平台同步调用)
	pub.GET("/merge-gate/verify", h.MergeGateVerify)
	pub.GET("/merge-gate/projects/:project_id/merge_requests/:mr_iid/username/:username", h.CheckMergeGate)

	// 登录态只读、自助与审批流接口
	authed.GET("/managed-groups", h.GetManagedGroups)
	authed.GET("/managed-repos", h.GetManagedRepos)
	authed.GET("/managed-repos/arch-tree", h.GetManagedRepoArchTree)
	authed.GET("/managed-repos/check-name", h.CheckManagedRepoName)
	authed.GET("/managed-repos/linkage-summary", h.GetManagedReposLinkageSummary)
	authed.GET("/managed-repos/:id/branches_audit", h.GetManagedRepoBranchAudit)
	authed.GET("/managed-repos/:id/members", h.GetManagedRepoMembers)
	authed.POST("/managed-repos/:id/branches_audit/notify", h.NotifyBranchOwner)

	authed.GET("/managed-approvals/capabilities", h.GetApprovalCapabilities)
	authed.GET("/managed-approvals", h.GetManagedApprovals)
	authed.POST("/managed-approvals", h.CreateManagedApproval)
	authed.POST("/managed-approvals/:id/withdraw", h.WithdrawManagedApproval)
	authed.POST("/managed-approvals/:id/approve", h.ApproveManagedApproval)
	authed.POST("/managed-approvals/:id/reject", h.RejectManagedApproval)
	authed.POST("/managed-approvals/:id/retry-provision", h.RetryManagedApprovalProvision)

	authed.GET("/managed-repos/committers", h.GetCommitters)
	authed.GET("/managed-repos/committers/filter-options", h.GetCommitterFilterOptions)
	authed.GET("/managed-repos/committers/:id", h.GetCommitter)
	authed.GET("/managed-repos/merge-gate-logs", h.GetMergeGateLogs)

	// 管理员专属写/管控接口
	admin.GET("/managed-approvals/reviewers", h.ListApprovalReviewers)
	admin.POST("/managed-approvals/reviewers", h.CreateApprovalReviewer)
	admin.PUT("/managed-approvals/reviewers/:id", h.UpdateApprovalReviewer)
	admin.DELETE("/managed-approvals/reviewers/:id", h.DeleteApprovalReviewer)

	admin.POST("/managed-groups", h.CreateManagedGroup)
	admin.POST("/managed-groups/:id/sync", h.SyncManagedGroup)
	admin.POST("/managed-groups/:id/toggle-hide", h.ToggleGroupHide)
	admin.DELETE("/managed-groups/:id", h.DeleteManagedGroup)
	admin.PATCH("/managed-repos/batch", h.BatchUpdateManagedRepos)
	admin.PATCH("/managed-repos/:id", h.UpdateManagedRepo)
	admin.POST("/managed-repos/offboard-bench", h.OffboardManagedReposFromBench)
	admin.POST("/managed-repos/:id/retry-sync", h.RetrySyncManagedRepoToBench)
	admin.POST("/managed-repos/:id/branches", h.CreateManagedBranch)
	admin.POST("/managed-repos/:id/toggle-archive", h.ToggleRepoArchive)
	admin.POST("/managed-repos/:id/restore", h.RestoreManagedRepo)
	admin.POST("/managed-repos/:id/toggle-hide", h.ToggleRepoHide)
	admin.POST("/managed-acl", h.ConfigureManagedACL)
	admin.POST("/managed-repos/:id/branches_audit/trigger", h.TriggerManagedRepoBranchAudit)
	admin.POST("/managed-repos/:id/branches/cleanup", h.CleanupManagedBranches)

	admin.POST("/managed-repos/committers", h.CreateCommitter)
	admin.PUT("/managed-repos/committers/:id", h.UpdateCommitter)
	admin.DELETE("/managed-repos/committers/:id", h.DeleteCommitter)
	admin.POST("/managed-repos/committers/:id/dismiss", h.DismissCommitter)
	admin.POST("/managed-repos/committers/:id/reactivate", h.ReactivateCommitter)
	admin.POST("/managed-repos/committers/sync", h.SyncCommitters)
	admin.DELETE("/managed-repos/merge-gate-logs", h.ClearMergeGateLogs)
}
