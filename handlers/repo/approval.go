package repo

import (
	"fmt"
	"log"
	"net/http"
	"strconv"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"
	"code-pipeline/repositories"

	"code-pipeline/handlers/httpx"
	reposvc "code-pipeline/services/repo"
	"github.com/gin-gonic/gin"
)

// GetManagedRepoArchTree 获取四级架构元素树及在途建仓占用状态（兼容独立与嵌入模式）
func (h *Handler) GetManagedRepoArchTree(c *gin.Context) {
	nodes, err := h.approvalSvc.ListArchTreeForApproval(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, nodes)
}

// CheckManagedRepoName 检测拟申请新建的代码仓名称是否已存在于同组或其他代码组
func (h *Handler) CheckManagedRepoName(c *gin.Context) {
	var groupID uint
	if raw := c.Query("group_id"); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			groupID = uint(parsed)
		}
	}
	res, err := h.approvalSvc.CheckRepoNameAvailability(c.Request.Context(), groupID, c.Query("name"))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GetApprovalCapabilities 获取当前用户的审批权限、待我审批数量及个人审核规则
func (h *Handler) GetApprovalCapabilities(c *gin.Context) {
	caps, err := h.reviewerSvc.GetCapabilities(c.Request.Context(), httpx.GetCurrentUserID(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, caps)
}

// GetManagedApprovals 获取被管代码仓与保护分支审批单列表
func (h *Handler) GetManagedApprovals(c *gin.Context) {
	approvals, err := h.approvalSvc.ListApprovals(
		c.Request.Context(),
		httpx.GetCurrentUserID(c),
		c.Query("status"),
		c.Query("type"),
		c.Query("view"),
	)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, approvals)
}

// CreateManagedApproval 提交代码仓或保护分支创建申请
func (h *Handler) CreateManagedApproval(c *gin.Context) {
	var req reposvc.CreateApprovalInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	approval, err := h.approvalSvc.CreateApproval(c.Request.Context(), httpx.GetCurrentUserID(c), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_approval", "create", models.AuditLevelP1,
		fmt.Sprintf("提交审批申请: type=%s, repo=%s (ID: %d)", approval.Type, approval.RepoName, approval.ID),
		"managed_approval", strconv.FormatUint(uint64(approval.ID), 10), approval.RepoName,
		nil, approval)

	c.JSON(http.StatusCreated, approval)
}

// WithdrawManagedApproval 申请人撤回待审批单据
func (h *Handler) WithdrawManagedApproval(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid approval ID"})
		return
	}

	before, withdrawn, err := h.approvalSvc.Withdraw(c.Request.Context(), uint(id), httpx.GetCurrentUserID(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_approval", "withdraw", models.AuditLevelP1,
		fmt.Sprintf("撤回审批申请 #%d (type=%s, repo=%s)", withdrawn.ID, withdrawn.Type, withdrawn.RepoName),
		"managed_approval", strconv.FormatUint(uint64(withdrawn.ID), 10), withdrawn.RepoName,
		before, withdrawn)

	c.JSON(http.StatusOK, withdrawn)
}

// ApproveManagedApproval 独立审核人核准申请单
func (h *Handler) ApproveManagedApproval(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid approval ID"})
		return
	}

	var req struct {
		Comment string `json:"comment"`
	}
	if bindErr := c.ShouldBindJSON(&req); bindErr != nil && c.Request.ContentLength > 0 {
		log.Printf("[ApproveManagedApproval] Optional JSON body ignored: %v", bindErr)
	}

	before, approved, err := h.approvalSvc.Approve(
		c.Request.Context(),
		uint(id),
		httpx.GetCurrentUserID(c),
		req.Comment,
		httpx.PrepareRequestHeaders(c),
		httpx.ExtractCallerBearerToken(c),
	)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_approval", "approve", models.AuditLevelP1,
		fmt.Sprintf("审核通过审批申请 #%d (type=%s, repo=%s)", approved.ID, approved.Type, approved.RepoName),
		"managed_approval", strconv.FormatUint(uint64(approved.ID), 10), approved.RepoName,
		before, approved)

	c.JSON(http.StatusOK, approved)
}

// RejectManagedApproval 独立审核人驳回申请单
func (h *Handler) RejectManagedApproval(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid approval ID"})
		return
	}

	var req struct {
		Comment string `json:"comment"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Comment is required for rejection"})
		return
	}

	before, rejected, err := h.approvalSvc.Reject(c.Request.Context(), uint(id), httpx.GetCurrentUserID(c), req.Comment)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_approval", "reject", models.AuditLevelP1,
		fmt.Sprintf("驳回审批申请 #%d (type=%s, repo=%s)", rejected.ID, rejected.Type, rejected.RepoName),
		"managed_approval", strconv.FormatUint(uint64(rejected.ID), 10), rejected.RepoName,
		before, rejected)

	c.JSON(http.StatusOK, rejected)
}

// RetryManagedApprovalProvision 对 partial_failed 的已通过建仓审批单执行幂等同步与架构绑定补偿重试
func (h *Handler) RetryManagedApprovalProvision(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid approval ID"})
		return
	}

	before, retried, err := h.approvalSvc.RetryProvision(c.Request.Context(), uint(id), httpx.GetCurrentUserID(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_approval", "retry_provision", models.AuditLevelP1,
		fmt.Sprintf("补偿重试同步与架构绑定 #%d (repo=%s)", retried.ID, retried.RepoName),
		"managed_approval", strconv.FormatUint(uint64(retried.ID), 10), retried.RepoName,
		before, retried)

	c.JSON(http.StatusOK, retried)
}

// ListApprovalReviewers 查询审核人员配置列表（管理员专属）
func (h *Handler) ListApprovalReviewers(c *gin.Context) {
	items, err := h.reviewerSvc.ListReviewers(c.Request.Context(), repositories.ApprovalReviewerFilter{
		ApprovalType: c.Query("approval_type"),
		ScopeType:    c.Query("scope_type"),
		ActiveOnly:   c.Query("active_only") == "true",
	})
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, items)
}

// CreateApprovalReviewer 新增审核人员配置（管理员专属）
func (h *Handler) CreateApprovalReviewer(c *gin.Context) {
	var req reposvc.ApprovalReviewerInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	created, err := h.reviewerSvc.CreateReviewer(c.Request.Context(), req, httpx.GetCurrentUserID(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	targetName := fmt.Sprintf("user#%d", created.UserID)
	if created.User != nil && created.User.Name != "" {
		targetName = created.User.Name
	}
	commonAudit.SetAuditContext(c, "approval_reviewer", "create", models.AuditLevelP1,
		fmt.Sprintf("新增审批审核人: %s (type=%s, scope=%s/%d)", targetName, created.ApprovalType, created.ScopeType, created.ScopeID),
		"approval_reviewer", strconv.FormatUint(uint64(created.ID), 10), targetName,
		nil, created)

	c.JSON(http.StatusCreated, created)
}

// UpdateApprovalReviewer 修改审核人员配置（管理员专属）
func (h *Handler) UpdateApprovalReviewer(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid reviewer ID"})
		return
	}

	var req reposvc.ApprovalReviewerInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	before, updated, err := h.reviewerSvc.UpdateReviewer(c.Request.Context(), uint(id), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	targetName := fmt.Sprintf("user#%d", updated.UserID)
	if updated.User != nil && updated.User.Name != "" {
		targetName = updated.User.Name
	}
	commonAudit.SetAuditContext(c, "approval_reviewer", "update", models.AuditLevelP1,
		fmt.Sprintf("更新审批审核人 #%d (%s)", updated.ID, targetName),
		"approval_reviewer", strconv.FormatUint(uint64(updated.ID), 10), targetName,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// DeleteApprovalReviewer 删除审核人员配置（管理员专属）
func (h *Handler) DeleteApprovalReviewer(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid reviewer ID"})
		return
	}

	deleted, err := h.reviewerSvc.DeleteReviewer(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	targetName := fmt.Sprintf("user#%d", deleted.UserID)
	if deleted.User != nil && deleted.User.Name != "" {
		targetName = deleted.User.Name
	}
	commonAudit.SetAuditContext(c, "approval_reviewer", "delete", models.AuditLevelP1,
		fmt.Sprintf("删除审批审核人 #%d (%s)", deleted.ID, targetName),
		"approval_reviewer", strconv.FormatUint(uint64(deleted.ID), 10), targetName,
		deleted, nil)

	c.JSON(http.StatusOK, gin.H{"message": "审核人员配置已删除"})
}
