package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
)

// GetGlobalComplianceBaseline 获取全局唯一的合规基线配置
func (h *Handlers) GetGlobalComplianceBaseline(c *gin.Context) {
	baseline, err := h.svc.Compliance.GetGlobalBaseline(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取全局合规基线失败"})
		return
	}
	c.JSON(http.StatusOK, baseline)
}

// UpdateGlobalComplianceBaseline 更新全局合规基线配置
func (h *Handlers) UpdateGlobalComplianceBaseline(c *gin.Context) {
	var req struct {
		Name        string                  `json:"name"`
		Description string                  `json:"description"`
		Rules       []models.ComplianceRule `json:"rules"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	before, updated, err := h.svc.Compliance.UpdateGlobalBaseline(c.Request.Context(), services.ComplianceBaselineUpdateInput{
		Name:        req.Name,
		Description: req.Description,
		Rules:       req.Rules,
	})
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "update_global_baseline", models.AuditLevelP1,
		fmt.Sprintf("更新全局合规基线: %s (ID: %d)", updated.Name, updated.ID),
		"compliance_baseline", strconv.FormatUint(uint64(updated.ID), 10), updated.Name,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// GetComplianceBaselines 获取所有合规基线模板
func (h *Handlers) GetComplianceBaselines(c *gin.Context) {
	baseline, err := h.svc.Compliance.GetGlobalBaseline(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取合规基线失败"})
		return
	}
	c.JSON(http.StatusOK, []models.ComplianceBaseline{*baseline})
}

// GetComplianceBaseline 获取单个合规基线模板
func (h *Handlers) GetComplianceBaseline(c *gin.Context) {
	baseline, err := h.svc.Compliance.GetGlobalBaseline(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取合规基线失败"})
		return
	}
	c.JSON(http.StatusOK, baseline)
}

// CreateComplianceBaseline 创建合规基线模板
func (h *Handlers) CreateComplianceBaseline(c *gin.Context) {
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
	baseline, err := h.svc.Compliance.CreateBaseline(c.Request.Context(), services.ComplianceBaselineCreateInput{
		Name:        req.Name,
		Description: req.Description,
		IsDefault:   req.IsDefault,
		Rules:       req.Rules,
		GroupIDs:    req.GroupIDs,
		CreatorID:   c.GetUint("user_id"),
	})
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "create_baseline", models.AuditLevelP1,
		fmt.Sprintf("创建合规基线模板: %s (ID: %d)", baseline.Name, baseline.ID),
		"compliance_baseline", strconv.FormatUint(uint64(baseline.ID), 10), baseline.Name,
		nil, baseline)

	c.JSON(http.StatusCreated, baseline)
}

// UpdateComplianceBaseline 更新合规基线模板
func (h *Handlers) UpdateComplianceBaseline(c *gin.Context) {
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

	before, updated, err := h.svc.Compliance.UpdateBaseline(c.Request.Context(), uint(id), services.ComplianceBaselineUpdateInput{
		Name:        req.Name,
		Description: req.Description,
		IsDefault:   req.IsDefault,
		Rules:       req.Rules,
		GroupIDs:    req.GroupIDs,
	})
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "update_baseline", models.AuditLevelP1,
		fmt.Sprintf("更新合规基线模板: %s (ID: %d)", updated.Name, updated.ID),
		"compliance_baseline", strconv.FormatUint(uint64(updated.ID), 10), updated.Name,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// DeleteComplianceBaseline 删除合规基线模板
func (h *Handlers) DeleteComplianceBaseline(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	deleted, err := h.svc.Compliance.DeleteBaseline(c.Request.Context(), uint(id))
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "delete_baseline", models.AuditLevelP0,
		fmt.Sprintf("删除合规基线模板: %s (ID: %d)", deleted.Name, deleted.ID),
		"compliance_baseline", strconv.FormatUint(uint64(deleted.ID), 10), deleted.Name,
		deleted, nil)

	c.JSON(http.StatusOK, gin.H{"message": "已删除"})
}

// TriggerComplianceAudit 触发全量合规巡检
func (h *Handlers) TriggerComplianceAudit(c *gin.Context) {
	success, fail, err := h.svc.Compliance.AuditAllReposCompliance(context.Background())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "success": success, "fail": fail})
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "audit_all", models.AuditLevelP2,
		fmt.Sprintf("触发全量合规巡检: 成功 %d, 失败 %d", success, fail),
		"compliance_audit", "all", "全量合规巡检",
		nil, map[string]interface{}{"success": success, "fail": fail})

	c.JSON(http.StatusOK, gin.H{"message": "合规巡检完成", "success": success, "fail": fail})
}

// TriggerSingleRepoComplianceAudit 触发单仓合规巡检
func (h *Handlers) TriggerSingleRepoComplianceAudit(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	repo, report, err := h.svc.Compliance.AuditSingleRepoByID(c.Request.Context(), uint(id))
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "audit_single", models.AuditLevelP2,
		fmt.Sprintf("触发单仓合规巡检: %s (得分: %d, 等级: %s)", repo.Name, report.Score, report.Grade),
		"managed_repository", strconv.FormatUint(uint64(repo.ID), 10), repo.Name,
		nil, map[string]interface{}{"score": report.Score, "grade": report.Grade})

	c.JSON(http.StatusOK, report)
}

// GetRepoComplianceReport 获取单仓最新合规报告
func (h *Handlers) GetRepoComplianceReport(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	report, err := h.svc.Compliance.GetRepoComplianceReport(c.Request.Context(), uint(id))
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, report)
}

// GetManagedDashboardStats 管控模块全局 Dashboard 统计接口
func (h *Handlers) GetManagedDashboardStats(c *gin.Context) {
	stats, err := h.svc.Compliance.GetManagedDashboardStats(c.Request.Context())
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, stats)
}

// GetDefaultComplianceRules 获取系统内置的默认合规规则集
func (h *Handlers) GetDefaultComplianceRules(c *gin.Context) {
	c.JSON(http.StatusOK, services.DefaultComplianceRules())
}

// TriggerRepoRemoteProtectionCheck 管理员主动触发远程保护状态查询
func (h *Handlers) TriggerRepoRemoteProtectionCheck(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	if err := h.svc.Compliance.GetRemoteProtectionStatus(c.Request.Context(), uint(id)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "remote_protection_check", models.AuditLevelP2,
		fmt.Sprintf("同步单仓远程保护分支状态 (仓库 ID: %d)", id),
		"managed_repository", strconv.Itoa(id), fmt.Sprintf("repo-%d", id),
		nil, nil)

	c.JSON(http.StatusOK, gin.H{"message": "远程保护状态已同步"})
}
