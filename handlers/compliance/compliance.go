package compliance

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	"code-pipeline/repositories"

	"code-pipeline/handlers/httpx"
	compliancesvc "code-pipeline/services/compliance"
	"github.com/gin-gonic/gin"
)

// GetGlobalComplianceBaseline 获取全局唯一的合规基线配置
func (h *Handler) GetGlobalComplianceBaseline(c *gin.Context) {
	baseline, err := h.complianceSvc.GetGlobalBaseline(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取全局合规基线失败"})
		return
	}
	c.JSON(http.StatusOK, baseline)
}

// UpdateGlobalComplianceBaseline 更新全局合规基线配置
func (h *Handler) UpdateGlobalComplianceBaseline(c *gin.Context) {
	var req struct {
		Name        string                  `json:"name"`
		Description string                  `json:"description"`
		Rules       []models.ComplianceRule `json:"rules"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	before, updated, err := h.complianceSvc.UpdateGlobalBaseline(c.Request.Context(), compliancesvc.ComplianceBaselineUpdateInput{
		Name:        req.Name,
		Description: req.Description,
		Rules:       req.Rules,
	})
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "update_global_baseline", models.AuditLevelP1,
		fmt.Sprintf("更新全局合规基线: %s (ID: %d)", updated.Name, updated.ID),
		"compliance_baseline", strconv.FormatUint(uint64(updated.ID), 10), updated.Name,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// GetComplianceBaselines 获取所有合规基线模板
func (h *Handler) GetComplianceBaselines(c *gin.Context) {
	items, err := h.complianceSvc.ListBaselines(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	if items == nil {
		items = []models.ComplianceBaseline{}
	}
	c.JSON(http.StatusOK, items)
}

// GetComplianceBaseline 获取单个合规基线模板
func (h *Handler) GetComplianceBaseline(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的合规基线 ID"})
		return
	}
	baseline, err := h.complianceSvc.GetBaselineByID(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, baseline)
}

// CreateComplianceBaseline 创建合规基线模板
func (h *Handler) CreateComplianceBaseline(c *gin.Context) {
	var req struct {
		Name        string                  `json:"name" binding:"required"`
		Description string                  `json:"description"`
		IsDefault   bool                    `json:"is_default"`
		Rules       []models.ComplianceRule `json:"rules"`
		GroupIDs    []uint                  `json:"group_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	// 保持既有行为：从 c.GetUint("user_id") 读取 CreatorID
	baseline, err := h.complianceSvc.CreateBaseline(c.Request.Context(), compliancesvc.ComplianceBaselineCreateInput{
		Name:        req.Name,
		Description: req.Description,
		IsDefault:   req.IsDefault,
		Rules:       req.Rules,
		GroupIDs:    req.GroupIDs,
		CreatorID:   c.GetUint("user_id"),
	})
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "create_baseline", models.AuditLevelP1,
		fmt.Sprintf("创建合规基线模板: %s (ID: %d)", baseline.Name, baseline.ID),
		"compliance_baseline", strconv.FormatUint(uint64(baseline.ID), 10), baseline.Name,
		nil, baseline)

	c.JSON(http.StatusCreated, baseline)
}

// UpdateComplianceBaseline 更新合规基线模板
func (h *Handler) UpdateComplianceBaseline(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	var req struct {
		Name        string                  `json:"name"`
		Description string                  `json:"description"`
		IsDefault   *bool                   `json:"is_default"`
		Rules       []models.ComplianceRule `json:"rules"`
		GroupIDs    []uint                  `json:"group_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	before, updated, err := h.complianceSvc.UpdateBaseline(c.Request.Context(), uint(id), compliancesvc.ComplianceBaselineUpdateInput{
		Name:        req.Name,
		Description: req.Description,
		IsDefault:   req.IsDefault,
		Rules:       req.Rules,
		GroupIDs:    req.GroupIDs,
	})
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "update_baseline", models.AuditLevelP1,
		fmt.Sprintf("更新合规基线模板: %s (ID: %d)", updated.Name, updated.ID),
		"compliance_baseline", strconv.FormatUint(uint64(updated.ID), 10), updated.Name,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// DeleteComplianceBaseline 删除合规基线模板
func (h *Handler) DeleteComplianceBaseline(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	deleted, err := h.complianceSvc.DeleteBaseline(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "delete_baseline", models.AuditLevelP0,
		fmt.Sprintf("删除合规基线模板: %s (ID: %d)", deleted.Name, deleted.ID),
		"compliance_baseline", strconv.FormatUint(uint64(deleted.ID), 10), deleted.Name,
		deleted, nil)

	c.JSON(http.StatusOK, gin.H{"message": "已删除"})
}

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

// GetDefaultComplianceRules 获取系统内置的默认合规规则集
func (h *Handler) GetDefaultComplianceRules(c *gin.Context) {
	c.JSON(http.StatusOK, compliancesvc.DefaultComplianceRules())
}

// TriggerRepoRemoteProtectionCheck 管理员主动触发远程保护状态查询
func (h *Handler) TriggerRepoRemoteProtectionCheck(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	if err := h.complianceSvc.GetRemoteProtectionStatus(c.Request.Context(), uint(id)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "remote_protection_check", models.AuditLevelP2,
		fmt.Sprintf("同步单仓远程保护分支状态 (仓库 ID: %d)", id),
		"managed_repository", strconv.Itoa(id), fmt.Sprintf("repo-%d", id),
		nil, nil)

	c.JSON(http.StatusOK, gin.H{"message": "远程保护状态已同步"})
}

// PlanRepoComplianceRemediation 生成单仓「一键合格」Dry-Run 修复计划与 Pre-flight 预检结果（Owner + Admin）
func (h *Handler) PlanRepoComplianceRemediation(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}

	uc := commonAuth.GetUserContext(c)
	plan, err := h.remediationSvc.Plan(c.Request.Context(), uint(id), uc.UserID, uc.Roles)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, plan)
}

// ApplyRepoComplianceRemediation 下发选中的一键合格修复项，落盘脱敏快照并自动复检（Owner + Admin，P1 审计）
func (h *Handler) ApplyRepoComplianceRemediation(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}

	var req compliancesvc.ApplyRemediationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	uc := commonAuth.GetUserContext(c)
	res, err := h.remediationSvc.Apply(c.Request.Context(), uint(id), uc.UserID, uc.Username, uc.Roles, req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	logID := uint(0)
	status := ""
	if res.RemediationLog != nil {
		logID = res.RemediationLog.ID
		status = res.RemediationLog.Status
	}
	commonAudit.SetAuditContext(c, "compliance", "remediate_apply", models.AuditLevelP1,
		fmt.Sprintf("执行仓库 %d 一键合格修复 (流水 ID: %d, 状态: %s)", id, logID, status),
		"managed_repository", strconv.Itoa(id), fmt.Sprintf("repo-%d", id),
		nil, map[string]interface{}{
			"remediation_log_id": logID,
			"status":             status,
			"check_keys":         req.CheckKeys,
		})

	c.JSON(http.StatusOK, res)
}

// RollbackRepoComplianceRemediation 基于修复前脱敏快照按本次变更字段精准回滚（Owner + Admin，P1 审计）
func (h *Handler) RollbackRepoComplianceRemediation(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}
	logID, err := strconv.Atoi(c.Param("log_id"))
	if err != nil || logID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的修复流水 ID"})
		return
	}

	uc := commonAuth.GetUserContext(c)
	res, err := h.remediationSvc.Rollback(c.Request.Context(), uint(id), uint(logID), uc.UserID, uc.Username, uc.Roles)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	rbLogID := uint(0)
	status := ""
	if res.RemediationLog != nil {
		rbLogID = res.RemediationLog.ID
		status = res.RemediationLog.Status
	}
	commonAudit.SetAuditContext(c, "compliance", "remediate_rollback", models.AuditLevelP1,
		fmt.Sprintf("回滚仓库 %d 修复流水 #%d (新回滚流水 ID: %d, 状态: %s)", id, logID, rbLogID, status),
		"managed_repository", strconv.Itoa(id), fmt.Sprintf("repo-%d", id),
		nil, map[string]interface{}{
			"rollback_from_id":   logID,
			"remediation_log_id": rbLogID,
			"status":             status,
		})

	c.JSON(http.StatusOK, res)
}

// ListRepoComplianceRemediationLogs 查询单仓修复与回滚历史流水（全员可读）
func (h *Handler) ListRepoComplianceRemediationLogs(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}
	limit := 50
	if rawLimit := c.Query("limit"); rawLimit != "" {
		if v, convErr := strconv.Atoi(rawLimit); convErr == nil && v > 0 {
			limit = v
		}
	}

	logs, err := h.remediationSvc.ListLogs(c.Request.Context(), uint(id), limit)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	if logs == nil {
		logs = []models.ComplianceRemediationLog{}
	}
	c.JSON(http.StatusOK, logs)
}

func parseExemptionExpiresAt(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, fmt.Errorf("expires_at 不能为空")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if d, err := time.Parse("2006-01-02", s); err == nil {
		return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 0, time.UTC), nil
	}
	return time.Time{}, fmt.Errorf("无效的失效时间格式，请使用 RFC3339 或 YYYY-MM-DD")
}

// ListRepoComplianceExemptions 查询单仓规则豁免记录（全员可读）
func (h *Handler) ListRepoComplianceExemptions(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}
	items, err := h.complianceSvc.ListRepoExemptions(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	if items == nil {
		items = []models.ComplianceExemption{}
	}
	c.JSON(http.StatusOK, items)
}

// CreateRepoComplianceExemption 新增/审批单仓规则豁免（管理员专属，P1 审计）
func (h *Handler) CreateRepoComplianceExemption(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}
	var req struct {
		CheckKey  string `json:"check_key" binding:"required"`
		Reason    string `json:"reason" binding:"required"`
		ExpiresAt string `json:"expires_at" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}
	expTime, parseErr := parseExemptionExpiresAt(req.ExpiresAt)
	if parseErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": parseErr.Error()})
		return
	}

	uc := commonAuth.GetUserContext(c)
	entry, err := h.complianceSvc.CreateRepoExemption(c.Request.Context(), uint(id), compliancesvc.ComplianceExemptionCreateInput{
		CheckKey:    req.CheckKey,
		Reason:      req.Reason,
		ExpiresAt:   expTime,
		ApplicantID: uc.UserID,
	})
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "create_exemption", models.AuditLevelP1,
		fmt.Sprintf("新增仓库 %d 合规规则豁免 [%s] (ID: %d, 失效: %s)", id, entry.CheckKey, entry.ID, entry.ExpiresAt.Format("2006-01-02")),
		"compliance_exemption", strconv.FormatUint(uint64(entry.ID), 10), entry.CheckKey,
		nil, entry)

	c.JSON(http.StatusCreated, entry)
}

// DeleteRepoComplianceExemption 撤销单仓规则豁免（管理员专属，P0 审计）
func (h *Handler) DeleteRepoComplianceExemption(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}
	exID, err := strconv.Atoi(c.Param("exemption_id"))
	if err != nil || exID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的豁免记录 ID"})
		return
	}

	entry, err := h.complianceSvc.RevokeRepoExemption(c.Request.Context(), uint(id), uint(exID))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "revoke_exemption", models.AuditLevelP0,
		fmt.Sprintf("撤销仓库 %d 合规规则豁免 #%d (%s)", id, entry.ID, entry.CheckKey),
		"compliance_exemption", strconv.FormatUint(uint64(entry.ID), 10), entry.CheckKey,
		nil, entry)

	c.JSON(http.StatusOK, entry)
}

// BatchPlanComplianceRemediation 批量「一键合格」Dry-Run Diff 影响评估预览（管理员专属）
func (h *Handler) BatchPlanComplianceRemediation(c *gin.Context) {
	var req compliancesvc.BatchRemediationPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的批量预览请求参数"})
		return
	}
	uc := commonAuth.GetUserContext(c)
	resp, err := h.remediationSvc.BatchPlan(c.Request.Context(), uc.UserID, uc.Roles, req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

// BatchApplyComplianceRemediation 并发信号量限流执行批量「一键合格」（管理员专属，P1 审计）
func (h *Handler) BatchApplyComplianceRemediation(c *gin.Context) {
	var req compliancesvc.BatchRemediationApplyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的批量下发请求参数"})
		return
	}
	uc := commonAuth.GetUserContext(c)
	resp, err := h.remediationSvc.BatchApply(c.Request.Context(), uc.UserID, uc.Username, uc.Roles, req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "batch_remediate_apply", models.AuditLevelP1,
		fmt.Sprintf("批量一键合格下发 %d 个仓库 (成功 %d, 部分失败 %d, 失败 %d, 跳过 %d)",
			resp.TotalRepos, resp.SucceededRepos, resp.PartialFailedRepos, resp.FailedRepos, resp.SkippedRepos),
		"compliance_batch_remediation", fmt.Sprintf("%d-repos", resp.TotalRepos), "batch_remediate",
		nil, map[string]interface{}{
			"repo_ids":             req.RepoIDs,
			"check_keys":           req.CheckKeys,
			"succeeded_repos":      resp.SucceededRepos,
			"partial_failed_repos": resp.PartialFailedRepos,
			"failed_repos":         resp.FailedRepos,
			"skipped_repos":        resp.SkippedRepos,
		})

	c.JSON(http.StatusOK, resp)
}
