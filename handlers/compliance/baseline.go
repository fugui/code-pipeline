package compliance

import (
	commonAudit "code-common/backend/audit"
	"code-pipeline/handlers/httpx"
	"code-pipeline/models"
	compliancesvc "code-pipeline/services/compliance"
	"fmt"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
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

// GetDefaultComplianceRules 获取系统内置的默认合规规则集
func (h *Handler) GetDefaultComplianceRules(c *gin.Context) {
	c.JSON(http.StatusOK, compliancesvc.DefaultComplianceRules())
}
