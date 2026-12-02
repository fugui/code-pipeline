package handlers

import (
	"net/http"
	"strconv"

	"code-pipeline/repositories"

	"github.com/gin-gonic/gin"
)

// GetMrEvents 获取合并请求推送事件列表（支持分页及多字段筛选，响应保持 camelCase pageSize / totalPages）
func (h *Handlers) GetMrEvents(c *gin.Context) {
	page, pageSize := ParsePagination(c, 25, 100)
	filter := repositories.MrEventListFilter{
		RepoFilter:   c.Query("repo"),
		AuthorFilter: c.Query("author"),
		Page:         page,
		PageSize:     pageSize,
	}

	events, total, err := h.svc.MR.ListMrEvents(c.Request.Context(), filter)
	if err != nil {
		respondServiceError(c, err)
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
func (h *Handlers) GetMrEventDetail(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Event not found"})
		return
	}
	event, err := h.svc.MR.GetMrEventDetail(c.Request.Context(), uint(id))
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, event)
}

// GetMrListFromGit 从托管平台实时获取合并请求列表并聚合返回
func (h *Handlers) GetMrListFromGit(c *gin.Context) {
	var repoIDPtr *uint
	if repoIDStr := c.Query("repo_id"); repoIDStr != "" {
		parsed, err := strconv.ParseUint(repoIDStr, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repo_id"})
			return
		}
		rid := uint(parsed)
		repoIDPtr = &rid
	}

	headers := prepareRequestHeaders(c)
	allMRs, err := h.svc.MR.GetMrListFromGit(c.Request.Context(), repoIDPtr, headers)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, allMRs)
}
