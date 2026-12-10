package handlers

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	"code-pipeline/repositories"

	reposvc "code-pipeline/services/repo"
	"github.com/gin-gonic/gin"
)

// changeLogEntry 类型别名，兼容同包单测
type changeLogEntry = reposvc.CommitterChangeLogEntry

// GetCommitters 分页查询 Committer 列表
func (h *Handlers) GetCommitters(c *gin.Context) {
	page, pageSize := ParsePagination(c, 25, 100)

	filter := repositories.CommitterListFilter{
		Query:        strings.TrimSpace(c.Query("q")),
		Status:       strings.TrimSpace(c.Query("status")),
		PositionType: strings.TrimSpace(c.Query("position_type")),
		SortField:    strings.TrimSpace(c.DefaultQuery("sort", "appointed_at")),
		SortOrder:    strings.TrimSpace(c.DefaultQuery("order", "desc")),
		Page:         page,
		PageSize:     pageSize,
	}

	if deptIDStr := strings.TrimSpace(c.Query("department_id")); deptIDStr != "" {
		if deptIDStr == "0" || strings.EqualFold(deptIDStr, "unassigned") {
			filter.UnassignedDept = true
		} else if deptID, err := strconv.Atoi(deptIDStr); err == nil && deptID > 0 {
			d := uint(deptID)
			filter.DepartmentID = &d
		}
	}

	committers, total, err := h.svc.Committers.ListCommitters(c.Request.Context(), filter)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"items":     committers,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetCommitterFilterOptions 返回 Committer 列表筛选项 (岗位类型、关联部门)
func (h *Handlers) GetCommitterFilterOptions(c *gin.Context) {
	opts, err := h.svc.Committers.GetFilterOptions(c.Request.Context())
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, opts)
}

// GetCommitter 获取单个 Committer 详情
func (h *Handlers) GetCommitter(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	committer, err := h.svc.Committers.GetCommitter(c.Request.Context(), uint(id))
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, committer)
}

// CreateCommitter 手动任命 Committer
func (h *Handlers) CreateCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	var req reposvc.CreateCommitterInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	uc := commonAuth.GetUserContext(c)
	committer, err := h.svc.Committers.CreateCommitter(c.Request.Context(), req, uc.UserID)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "committer", "create", models.AuditLevelP1,
		fmt.Sprintf("手动任命 Committer: %s (ID: %d)", committer.Account, committer.ID),
		"managed_committer", strconv.FormatUint(uint64(committer.ID), 10), committer.Account,
		nil, committer)

	c.JSON(http.StatusCreated, committer)
}

// UpdateCommitter 更新 Committer 信息
func (h *Handlers) UpdateCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	var req reposvc.UpdateCommitterInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	before, updated, err := h.svc.Committers.UpdateCommitter(c.Request.Context(), uint(id), req)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "committer", "update", models.AuditLevelP1,
		fmt.Sprintf("更新 Committer 信息: %s (ID: %d)", updated.Account, updated.ID),
		"managed_committer", strconv.FormatUint(uint64(updated.ID), 10), updated.Account,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// DeleteCommitter 删除 Committer 记录
func (h *Handlers) DeleteCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	deleted, err := h.svc.Committers.DeleteCommitter(c.Request.Context(), uint(id))
	if err != nil {
		respondServiceError(c, err)
		return
	}

	targetName := fmt.Sprintf("committer-%d", id)
	if deleted != nil && deleted.Account != "" {
		targetName = deleted.Account
	}
	commonAudit.SetAuditContext(c, "committer", "delete", models.AuditLevelP0,
		fmt.Sprintf("删除 Committer 记录: %s (ID: %d)", targetName, id),
		"managed_committer", strconv.Itoa(id), targetName,
		deleted, nil)

	c.JSON(http.StatusOK, gin.H{"message": "删除成功"})
}

// DismissCommitter 免职 (status → deactive)
func (h *Handlers) DismissCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	uc := commonAuth.GetUserContext(c)
	before, updated, err := h.svc.Committers.DismissCommitter(c.Request.Context(), uint(id), uc.UserID)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "committer", "dismiss", models.AuditLevelP1,
		fmt.Sprintf("免职 Committer: %s (ID: %d)", updated.Account, updated.ID),
		"managed_committer", strconv.FormatUint(uint64(updated.ID), 10), updated.Account,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// ReactivateCommitter 重新任命 (status → active)
func (h *Handlers) ReactivateCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	uc := commonAuth.GetUserContext(c)
	before, updated, err := h.svc.Committers.ReactivateCommitter(c.Request.Context(), uint(id), uc.UserID)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "committer", "reactivate", models.AuditLevelP1,
		fmt.Sprintf("复任 Committer: %s (ID: %d)", updated.Account, updated.ID),
		"managed_committer", strconv.FormatUint(uint64(updated.ID), 10), updated.Account,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// GetMergeGateLogs 分页查询门禁拦截记录
func (h *Handlers) GetMergeGateLogs(c *gin.Context) {
	page, pageSize := ParsePagination(c, 25, 100)

	filter := repositories.MergeGateLogFilter{
		Username: strings.TrimSpace(c.Query("username")),
		Page:     page,
		PageSize: pageSize,
	}
	if passedStr := strings.TrimSpace(c.Query("passed")); passedStr != "" {
		if passedStr == "true" {
			v := true
			filter.Passed = &v
		} else if passedStr == "false" {
			v := false
			filter.Passed = &v
		}
	}
	if pidStr := c.Query("project_id"); pidStr != "" {
		if pid, err := strconv.Atoi(pidStr); err == nil {
			filter.ProjectID = &pid
		}
	}

	items, total, err := h.svc.Committers.ListMergeGateLogs(c.Request.Context(), filter)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// ClearMergeGateLogs 清理指定天数之前的门禁拦截日志
func (h *Handlers) ClearMergeGateLogs(c *gin.Context) {
	days, err := strconv.Atoi(c.Query("days"))
	if err != nil || days <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "必须指定保留天数 days (且 days > 0)"})
		return
	}

	deleted, err := h.svc.Committers.ClearMergeGateLogs(c.Request.Context(), days)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "merge_gate", "clear_logs", models.AuditLevelP0,
		fmt.Sprintf("清理 %d 天前的门禁拦截日志，共删除 %d 条", days, deleted),
		"merge_gate_log", fmt.Sprintf("days=%d", days), "门禁拦截日志清理",
		nil, map[string]interface{}{"days": days, "deleted": deleted})

	c.JSON(http.StatusOK, gin.H{
		"deleted": deleted,
		"message": fmt.Sprintf("成功清理 %d 天前的门禁拦截日志，共删除 %d 条", days, deleted),
	})
}
