package pipeline

import (
	"net/http"
	"strconv"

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
