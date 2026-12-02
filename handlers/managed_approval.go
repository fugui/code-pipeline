package handlers

import (
	"fmt"
	"log"
	"net/http"
	"strconv"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
)

// GetManagedApprovals 获取被管代码仓与保护分支审批单列表
func (h *Handlers) GetManagedApprovals(c *gin.Context) {
	approvals, err := h.svc.Approvals.ListApprovals(
		c.Request.Context(),
		getCurrentUserID(c),
		c.Query("status"),
		c.Query("type"),
	)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, approvals)
}

// CreateManagedApproval 提交代码仓或保护分支创建申请
func (h *Handlers) CreateManagedApproval(c *gin.Context) {
	var req services.CreateApprovalInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	approval, err := h.svc.Approvals.CreateApproval(c.Request.Context(), getCurrentUserID(c), req)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_approval", "create", models.AuditLevelP1,
		fmt.Sprintf("提交审批申请: type=%s, repo=%s (ID: %d)", approval.Type, approval.RepoName, approval.ID),
		"managed_approval", strconv.FormatUint(uint64(approval.ID), 10), approval.RepoName,
		nil, approval)

	c.JSON(http.StatusCreated, approval)
}

// ApproveManagedApproval 管理员审核通过申请单
func (h *Handlers) ApproveManagedApproval(c *gin.Context) {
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

	before, approved, err := h.svc.Approvals.Approve(
		c.Request.Context(),
		uint(id),
		getCurrentUserID(c),
		req.Comment,
		prepareRequestHeaders(c),
		extractCallerBearerToken(c),
	)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_approval", "approve", models.AuditLevelP1,
		fmt.Sprintf("审核通过审批申请 #%d (type=%s, repo=%s)", approved.ID, approved.Type, approved.RepoName),
		"managed_approval", strconv.FormatUint(uint64(approved.ID), 10), approved.RepoName,
		before, approved)

	c.JSON(http.StatusOK, approved)
}

// RejectManagedApproval 管理员驳回申请单
func (h *Handlers) RejectManagedApproval(c *gin.Context) {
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

	before, rejected, err := h.svc.Approvals.Reject(c.Request.Context(), uint(id), getCurrentUserID(c), req.Comment)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_approval", "reject", models.AuditLevelP1,
		fmt.Sprintf("驳回审批申请 #%d (type=%s, repo=%s)", rejected.ID, rejected.Type, rejected.RepoName),
		"managed_approval", strconv.FormatUint(uint64(rejected.ID), 10), rejected.RepoName,
		before, rejected)

	c.JSON(http.StatusOK, rejected)
}
