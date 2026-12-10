package pipeline

import (
	"io"
	"net/http"

	commonAudit "code-common/backend/audit"

	"code-pipeline/handlers/httpx"
	"github.com/gin-gonic/gin"
)

// HandleWebhook 处理来自代码托管平台的合并请求推送
func (h *Handler) HandleWebhook(c *gin.Context) {
	// Webhook 为非人工系统自动化回调，跳过全局操作审计
	commonAudit.Skip(c)

	bodyBytes, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to read body"})
		return
	}

	result, err := h.mrSvc.HandleWebhook(c.Request.Context(), bodyBytes, c.GetHeader("X-Event"))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	if result.Ignored {
		c.JSON(http.StatusOK, gin.H{"status": "ignored", "reason": result.Reason})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "id": result.EventID})
}
