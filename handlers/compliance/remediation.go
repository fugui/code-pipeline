package compliance

import (
	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/handlers/httpx"
	"code-pipeline/models"
	compliancesvc "code-pipeline/services/compliance"
	"fmt"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
)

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
