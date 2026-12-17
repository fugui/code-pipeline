package governance

import (
	"fmt"
	"net/http"
	"strconv"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/handlers/httpx"
	"code-pipeline/models"
	govsvc "code-pipeline/services/governance"

	"github.com/gin-gonic/gin"
)

// DryRunBranchCleanup 预览跨仓批量清理分支清单与安全排除统计
func (h *Handler) DryRunBranchCleanup(c *gin.Context) {
	var req govsvc.BranchCleanupFilter
	if err := c.ShouldBindJSON(&req); err != nil && c.Request.ContentLength > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的筛选请求格式"})
		return
	}
	res, err := h.govSvc.DryRunBranchCleanup(c.Request.Context(), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// CreateBranchCleanupJob 创建并异步启动跨仓批量分支清理任务（P0 审计）
func (h *Handler) CreateBranchCleanupJob(c *gin.Context) {
	var req govsvc.CreateBranchCleanupJobInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	uc := commonAuth.GetUserContext(c)
	operatorName := uc.Name
	if operatorName == "" {
		operatorName = uc.Username
	}
	if operatorName == "" {
		operatorName = uc.Email
	}

	job, err := h.govSvc.CreateAndStartBranchCleanupJob(c.Request.Context(), uc.UserID, operatorName, req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "governance", "create_branch_cleanup_job", models.AuditLevelP0,
		fmt.Sprintf("启动跨仓批量分支清理任务 #%d (共 %d 条分支)", job.ID, job.TotalBranches),
		"branch_cleanup_job", strconv.FormatUint(uint64(job.ID), 10), fmt.Sprintf("cleanup-job-%d", job.ID),
		nil, job)

	c.JSON(http.StatusAccepted, job)
}

// ListBranchCleanupJobs 分页查询跨仓批量分支清理任务历史
func (h *Handler) ListBranchCleanupJobs(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "25"))
	res, err := h.govSvc.ListBranchCleanupJobs(c.Request.Context(), page, pageSize)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GetBranchCleanupJob 查询批量清理任务详情及逐分支快照列表
func (h *Handler) GetBranchCleanupJob(c *gin.Context) {
	jobID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || jobID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的清理任务 ID"})
		return
	}
	detail, err := h.govSvc.GetBranchCleanupJobDetail(c.Request.Context(), uint(jobID))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, detail)
}

// CancelBranchCleanupJob 取消执行中的批量清理任务（P1 审计）
func (h *Handler) CancelBranchCleanupJob(c *gin.Context) {
	jobID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || jobID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的清理任务 ID"})
		return
	}
	job, err := h.govSvc.CancelBranchCleanupJob(c.Request.Context(), uint(jobID))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "governance", "cancel_branch_cleanup_job", models.AuditLevelP1,
		fmt.Sprintf("取消批量分支清理任务 #%d", job.ID),
		"branch_cleanup_job", strconv.FormatUint(uint64(job.ID), 10), fmt.Sprintf("cleanup-job-%d", job.ID),
		nil, job)

	c.JSON(http.StatusOK, job)
}

// RetryBranchCleanupJob 仅重试清理任务中的失败分支（P0 审计）
func (h *Handler) RetryBranchCleanupJob(c *gin.Context) {
	jobID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || jobID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的清理任务 ID"})
		return
	}
	job, err := h.govSvc.RetryBranchCleanupJob(c.Request.Context(), uint(jobID))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "governance", "retry_branch_cleanup_job", models.AuditLevelP0,
		fmt.Sprintf("重试批量分支清理任务 #%d 失败项", job.ID),
		"branch_cleanup_job", strconv.FormatUint(uint64(job.ID), 10), fmt.Sprintf("cleanup-job-%d", job.ID),
		nil, job)

	c.JSON(http.StatusAccepted, job)
}

// RestoreBranchCleanupItem 按快照 commit_hash 恢复已清理的分支（P1 审计）
func (h *Handler) RestoreBranchCleanupItem(c *gin.Context) {
	itemID, err := strconv.ParseUint(c.Param("item_id"), 10, 32)
	if err != nil || itemID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的清理明细 ID"})
		return
	}
	item, err := h.govSvc.RestoreCleanupBranchItem(c.Request.Context(), uint(itemID), httpx.GetCurrentUserID(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "governance", "restore_branch_cleanup_item", models.AuditLevelP1,
		fmt.Sprintf("恢复已清理分支: %s / %s (%s)", item.RepoName, item.BranchName, item.CommitHash),
		"branch_cleanup_item", strconv.FormatUint(uint64(item.ID), 10), item.BranchName,
		nil, item)

	c.JSON(http.StatusOK, item)
}
