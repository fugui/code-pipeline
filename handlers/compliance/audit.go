package compliance

import (
	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/handlers/httpx"
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"fmt"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
)

// TriggerComplianceAudit 异步提交全量合规巡检任务，立即返回 202 + job_id
func (h *Handler) TriggerComplianceAudit(c *gin.Context) {
	uc := commonAuth.GetUserContext(c)
	job, alreadyRunning, err := h.scheduler.EnqueueAllReposAudit(c.Request.Context(), models.AuditJobTriggerManual, uc.UserID)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	msg := "已提交全量合规巡检任务"
	if alreadyRunning {
		msg = "已有全量合规巡检任务正在执行，已返回当前任务"
	}

	commonAudit.SetAuditContext(c, "compliance", "audit_all", models.AuditLevelP2,
		fmt.Sprintf("提交全量合规巡检任务 (Job ID: %d, 复用运行中任务: %v)", job.ID, alreadyRunning),
		"compliance_audit", strconv.FormatUint(uint64(job.ID), 10), "全量合规巡检",
		nil, map[string]interface{}{"job_id": job.ID, "already_running": alreadyRunning})

	c.JSON(http.StatusAccepted, gin.H{
		"message":         msg,
		"job_id":          job.ID,
		"already_running": alreadyRunning,
		"job":             job,
	})
}

// GetComplianceAuditJob 查询异步全量合规巡检任务状态与实时进度
func (h *Handler) GetComplianceAuditJob(c *gin.Context) {
	jobID, err := strconv.Atoi(c.Param("job_id"))
	if err != nil || jobID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的任务 ID"})
		return
	}

	job, err := h.scheduler.GetAuditJob(c.Request.Context(), uint(jobID))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, job)
}

// GetActiveComplianceAuditJob 查询当前是否有运行中或排队中的全量合规巡检任务
func (h *Handler) GetActiveComplianceAuditJob(c *gin.Context) {
	job, err := h.scheduler.GetActiveAuditJob(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": job})
}

// CancelComplianceAuditJob 手动取消正在排队或执行中的全量合规巡检任务
func (h *Handler) CancelComplianceAuditJob(c *gin.Context) {
	jobID, err := strconv.Atoi(c.Param("job_id"))
	if err != nil || jobID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的任务 ID"})
		return
	}

	job, err := h.scheduler.CancelAuditJob(c.Request.Context(), uint(jobID), "")
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "cancel_audit_job", models.AuditLevelP2,
		fmt.Sprintf("手动取消全量合规巡检任务 (Job ID: %d)", job.ID),
		"compliance_audit", strconv.FormatUint(uint64(job.ID), 10), "全量合规巡检",
		nil, map[string]interface{}{"job_id": job.ID, "status": job.Status})

	c.JSON(http.StatusOK, gin.H{
		"message": "已取消全量合规巡检任务",
		"job":     job,
	})
}

// TriggerSingleRepoComplianceAudit 触发单仓合规巡检（仓库 Owner 或管理员放行）
func (h *Handler) TriggerSingleRepoComplianceAudit(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	uc := commonAuth.GetUserContext(c)
	repo, report, err := h.complianceSvc.AuditSingleRepoByIDAuthorized(c.Request.Context(), uint(id), uc.UserID, uc.Roles)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "audit_single", models.AuditLevelP2,
		fmt.Sprintf("触发单仓合规巡检: %s (得分: %d, 等级: %s)", repo.Name, report.Score, report.Grade),
		"managed_repository", strconv.FormatUint(uint64(repo.ID), 10), repo.Name,
		nil, map[string]interface{}{"score": report.Score, "grade": report.Grade})

	c.JSON(http.StatusOK, report)
}

// ListComplianceReports 分页查询全域最新合规台账
func (h *Handler) ListComplianceReports(c *gin.Context) {
	page, pageSize := httpx.ParsePagination(c, 25, 100)
	filter := repositories.ComplianceReportListFilter{
		Grade:     c.Query("grade"),
		FailedKey: c.Query("failed_key"),
		Page:      page,
		PageSize:  pageSize,
	}
	if rawDept := c.Query("department_id"); rawDept != "" {
		if v, err := strconv.Atoi(rawDept); err == nil && v > 0 {
			u := uint(v)
			filter.DepartmentID = &u
		}
	}
	if rawSub := c.Query("subsystem_id"); rawSub != "" {
		if v, err := strconv.Atoi(rawSub); err == nil && v > 0 {
			u := uint(v)
			filter.SubsystemID = &u
		}
	}

	items, total, err := h.complianceSvc.ListLatestReports(c.Request.Context(), filter)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	if items == nil {
		items = []models.RepoComplianceReport{}
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetRepoComplianceHistory 获取单仓近 N 天按日合规趋势快照
func (h *Handler) GetRepoComplianceHistory(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}
	days := 90
	if rawDays := c.Query("days"); rawDays != "" {
		if v, convErr := strconv.Atoi(rawDays); convErr == nil && v > 0 {
			days = v
		}
	}

	history, err := h.complianceSvc.GetRepoComplianceHistory(c.Request.Context(), uint(id), days)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	if history == nil {
		history = []models.RepoComplianceReport{}
	}
	c.JSON(http.StatusOK, history)
}

// GetRepoComplianceReport 获取单仓最新合规报告
func (h *Handler) GetRepoComplianceReport(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	report, err := h.complianceSvc.GetRepoComplianceReport(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, report)
}

// GetManagedDashboardStats 管控模块全局 Dashboard 统计接口
func (h *Handler) GetManagedDashboardStats(c *gin.Context) {
	stats, err := h.complianceSvc.GetManagedDashboardStats(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, stats)
}

// TriggerRepoRemoteProtectionCheck 管理员主动触发远程保护状态查询
func (h *Handler) TriggerRepoRemoteProtectionCheck(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	ctx := codehub.WithOAuthUserID(c.Request.Context(), commonAuth.GetUserContext(c).UserID)
	if err := h.complianceSvc.GetRemoteProtectionStatus(ctx, uint(id)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "remote_protection_check", models.AuditLevelP2,
		fmt.Sprintf("同步单仓远程保护分支状态 (仓库 ID: %d)", id),
		"managed_repository", strconv.Itoa(id), fmt.Sprintf("repo-%d", id),
		nil, nil)

	c.JSON(http.StatusOK, gin.H{"message": "远程保护状态已同步"})
}
