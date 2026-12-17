package governance

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"code-pipeline/handlers/httpx"
	govsvc "code-pipeline/services/governance"

	"github.com/gin-gonic/gin"
)

func parseQuadrantFilter(c *gin.Context) govsvc.QuadrantFilter {
	filter := govsvc.QuadrantFilter{
		Quadrant:     strings.TrimSpace(c.Query("quadrant")),
		ActivityTier: strings.TrimSpace(c.Query("activity_tier")),
		Search:       strings.TrimSpace(c.Query("search")),
	}
	if deptStr := strings.TrimSpace(c.Query("department_id")); deptStr != "" {
		if v, err := strconv.ParseUint(deptStr, 10, 32); err == nil {
			d := uint(v)
			filter.DepartmentID = &d
		}
	}
	if grpStr := strings.TrimSpace(c.Query("group_id")); grpStr != "" {
		if v, err := strconv.ParseUint(grpStr, 10, 32); err == nil && v > 0 {
			g := uint(v)
			filter.GroupID = &g
		}
	}
	if ciStr := strings.TrimSpace(c.Query("ci_connected")); ciStr == "true" || ciStr == "false" {
		b := ciStr == "true"
		filter.CIConnected = &b
	}
	if archStr := strings.TrimSpace(c.Query("arch_bound")); archStr == "true" || archStr == "false" {
		b := archStr == "true"
		filter.ArchBound = &b
	}
	return filter
}

// GetQuadrants 查询全量代码仓四象限价值评估与候选清单
func (h *Handler) GetQuadrants(c *gin.Context) {
	res, err := h.govSvc.EvaluateQuadrants(c.Request.Context(), parseQuadrantFilter(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// ExportQuadrants 导出带水印的四象限候选清单 CSV
func (h *Handler) ExportQuadrants(c *gin.Context) {
	csvBytes, err := h.govSvc.ExportQuadrantsCSV(c.Request.Context(), parseQuadrantFilter(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	filename := fmt.Sprintf("repo-quadrants-%s.csv", time.Now().Format("20060102-150405"))
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.Data(http.StatusOK, "text/csv; charset=utf-8", csvBytes)
}
