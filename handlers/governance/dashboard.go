package governance

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"code-pipeline/handlers/httpx"

	"github.com/gin-gonic/gin"
)

// GetLeaderboard 查询部门或被管组维度四指标排行榜及周环比
func (h *Handler) GetLeaderboard(c *gin.Context) {
	res, err := h.govSvc.GetLeaderboard(
		c.Request.Context(),
		strings.TrimSpace(c.DefaultQuery("group_by", "department")),
		strings.TrimSpace(c.DefaultQuery("sort_by", "compliance_avg_score")),
		strings.TrimSpace(c.DefaultQuery("order", "desc")),
	)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GetTrends 查询治理趋势序列（支持 global / department / managed_group）
func (h *Handler) GetTrends(c *gin.Context) {
	scopeType := strings.TrimSpace(c.DefaultQuery("scope_type", "global"))
	scopeID64, _ := strconv.ParseUint(strings.TrimSpace(c.DefaultQuery("scope_id", "0")), 10, 32)
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))

	res, err := h.govSvc.GetGovernanceTrends(c.Request.Context(), scopeType, uint(scopeID64), days)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GetProgress 查询各治理专项处置进度汇总
func (h *Handler) GetProgress(c *gin.Context) {
	res, err := h.govSvc.GetGovernanceProgress(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GetWeeklyReport 返回自动化周报（支持 json / markdown / csv 三种格式）
func (h *Handler) GetWeeklyReport(c *gin.Context) {
	format := strings.ToLower(strings.TrimSpace(c.DefaultQuery("format", "json")))
	switch format {
	case "csv":
		csvBytes, err := h.govSvc.ExportWeeklyReportCSV(c.Request.Context())
		if err != nil {
			httpx.RespondServiceError(c, err)
			return
		}
		filename := fmt.Sprintf("governance-weekly-report-%s.csv", time.Now().Format("20060102"))
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		c.Data(http.StatusOK, "text/csv; charset=utf-8", csvBytes)
	case "markdown", "md":
		rep, err := h.govSvc.BuildWeeklyReport(c.Request.Context())
		if err != nil {
			httpx.RespondServiceError(c, err)
			return
		}
		filename := fmt.Sprintf("governance-weekly-report-%s.md", rep.ReportDate)
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(rep.Markdown))
	default:
		rep, err := h.govSvc.BuildWeeklyReport(c.Request.Context())
		if err != nil {
			httpx.RespondServiceError(c, err)
			return
		}
		c.JSON(http.StatusOK, rep)
	}
}
