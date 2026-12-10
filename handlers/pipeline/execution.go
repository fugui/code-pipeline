package pipeline

import (
	"errors"
	"fmt"
	"net/http"

	commonAudit "code-common/backend/audit"

	"code-pipeline/handlers/httpx"
	pipelinesvc "code-pipeline/services/pipeline"
	"github.com/gin-gonic/gin"
)

// ReportExecutionLog 处理第三方构建与代码检查日志上报
func (h *Handler) ReportExecutionLog(c *gin.Context) {
	// 代码检查/构建执行日志为第三方流水线自动化上报，跳过全局操作审计
	commonAudit.Skip(c)

	rawData, err := c.GetRawData()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":  4001,
			"error": fmt.Sprintf("Failed to read request body: %v", err),
		})
		return
	}

	report, err := h.execSvc.ReportExecutionLog(c.Request.Context(), rawData, c.Request.URL.Path)
	if err != nil {
		var repErr *pipelinesvc.ExecutionReportError
		if errors.As(err, &repErr) {
			c.JSON(repErr.HTTPStatus, gin.H{
				"code":  repErr.Code,
				"error": repErr.Message,
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":  5000,
			"error": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "Execution log report accepted successfully",
		"data": gin.H{
			"report_id":  report.ID,
			"task_id":    report.TaskID,
			"task_type":  report.TaskType,
			"status":     report.Status,
			"created_at": report.CreatedAt,
		},
	})
}

// GetDashboardStats 获取 Dashboard 看板数据与最新执行轨迹
func (h *Handler) GetDashboardStats(c *gin.Context) {
	stats, err := h.execSvc.GetDashboardStats(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, stats)
}
