package repo

import (
	"fmt"
	"net/http"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/models"

	"code-pipeline/handlers/httpx"
	"github.com/gin-gonic/gin"
)

// SyncCommitters 从 Star smartSheet 同步 Committer 数据（保持现网行为：任意 pipeline_admin 可调用）
func (h *Handler) SyncCommitters(c *gin.Context) {
	uc := commonAuth.GetUserContext(c)
	result, err := h.commSvc.SyncFromStar(c.Request.Context(), httpx.PrepareRequestHeaders(c), uc.UserID)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	summary := fmt.Sprintf("从 Star 智慧表格同步 Committer: 总计 %d (新增 %d, 更新 %d, 免职 %d)", result.TotalSynced, result.New, result.Updated, result.Dismissed)
	if result.DeptSyncEnabled {
		summary += fmt.Sprintf(", 部门更新 %d/跳过 %d/失败 %d", result.DeptSynced, result.DeptSkipped, result.DeptFailed)
	} else if result.DeptFailed > 0 {
		summary += fmt.Sprintf(", 部门同步异常 %d", result.DeptFailed)
	}
	commonAudit.SetAuditContext(c, "committer", "sync_star", models.AuditLevelP0,
		summary,
		"managed_committer", "star_sync", "Star Committer 全量同步",
		nil, result)

	c.JSON(http.StatusOK, result)
}
