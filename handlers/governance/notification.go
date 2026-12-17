package governance

import (
	"net/http"
	"strconv"

	"code-pipeline/handlers/httpx"

	"github.com/gin-gonic/gin"
)

// ListMyNotifications 分页查询当前用户站内通知
func (h *Handler) ListMyNotifications(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "25"))
	unreadOnly := c.Query("unread_only") == "true"

	res, err := h.govSvc.ListMyNotifications(
		c.Request.Context(),
		httpx.GetCurrentUserID(c),
		unreadOnly,
		c.Query("category"),
		page,
		pageSize,
	)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// CountMyUnreadNotifications 查询当前用户未读站内通知数
func (h *Handler) CountMyUnreadNotifications(c *gin.Context) {
	cnt, err := h.govSvc.CountMyUnreadNotifications(c.Request.Context(), httpx.GetCurrentUserID(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"unread_count": cnt})
}

// MarkMyNotificationRead 标记单条站内通知已读
func (h *Handler) MarkMyNotificationRead(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知 ID"})
		return
	}
	updated, err := h.govSvc.MarkMyNotificationRead(c.Request.Context(), httpx.GetCurrentUserID(c), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, updated)
}

// MarkAllMyNotificationsRead 将当前用户全部未读通知标为已读
func (h *Handler) MarkAllMyNotificationsRead(c *gin.Context) {
	affected, err := h.govSvc.MarkAllMyNotificationsRead(c.Request.Context(), httpx.GetCurrentUserID(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"updated": affected})
}
