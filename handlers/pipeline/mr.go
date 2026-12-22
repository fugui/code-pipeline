package pipeline

import (
	"fmt"
	"net/http"
	"strconv"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"
	"code-pipeline/repositories"

	"code-pipeline/handlers/httpx"
	"github.com/gin-gonic/gin"
)

// GetMrEvents 获取合并请求推送事件列表（支持分页及多字段筛选，响应保持 camelCase pageSize / totalPages）
func (h *Handler) GetMrEvents(c *gin.Context) {
	page, pageSize := httpx.ParsePagination(c, 25, 100)
	filter := repositories.MrEventListFilter{
		RepoFilter:   c.Query("repo"),
		AuthorFilter: c.Query("author"),
		Page:         page,
		PageSize:     pageSize,
	}

	events, total, err := h.mrSvc.ListMrEvents(c.Request.Context(), filter)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	totalPages := int((total + int64(pageSize) - 1) / int64(pageSize))
	if totalPages < 1 {
		totalPages = 1
	}

	c.JSON(http.StatusOK, gin.H{
		"items":      events,
		"total":      total,
		"page":       page,
		"pageSize":   pageSize,
		"totalPages": totalPages,
	})
}

// GetMrEventDetail 获取单条合并请求推送详情
func (h *Handler) GetMrEventDetail(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Event not found"})
		return
	}
	event, err := h.mrSvc.GetMrEventDetail(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, event)
}

// ClearMrEvents 清理指定天数之前的 MR 实时事件记录
func (h *Handler) ClearMrEvents(c *gin.Context) {
	days, err := strconv.Atoi(c.Query("days"))
	if err != nil || days <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "必须指定保留天数 days (且 days > 0)"})
		return
	}

	deleted, err := h.mrSvc.ClearMrEvents(c.Request.Context(), days)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "mr_event", "clear_events", models.AuditLevelP0,
		fmt.Sprintf("清理 %d 天前的 MR 实时事件，共删除 %d 条", days, deleted),
		"mr_event", fmt.Sprintf("days=%d", days), "MR 实时事件清理",
		nil, map[string]interface{}{"days": days, "deleted": deleted})

	c.JSON(http.StatusOK, gin.H{
		"deleted": deleted,
		"message": fmt.Sprintf("成功清理 %d 天前的 MR 实时事件，共删除 %d 条", days, deleted),
	})
}
