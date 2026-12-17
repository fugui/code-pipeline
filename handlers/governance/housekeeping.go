package governance

import (
	"fmt"
	"net/http"

	commonAudit "code-common/backend/audit"
	"code-pipeline/handlers/httpx"
	"code-pipeline/models"

	"github.com/gin-gonic/gin"
)

// TriggerDailyHousekeeping 手动触发一次每日治理收尾（快照采集 + 豁免到期提醒 + 分支认领检查）
func (h *Handler) TriggerDailyHousekeeping(c *gin.Context) {
	res, err := h.govSvc.RunDailyHousekeeping(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "governance", "housekeeping", models.AuditLevelP2,
		fmt.Sprintf("手动触发每日治理收尾: date=%s 快照=%d 豁免提醒=%d", res.SnapshotDate, res.SnapshotsWritten, res.ExemptionsReminded),
		"governance", res.SnapshotDate, "daily_housekeeping",
		nil, res)

	c.JSON(http.StatusOK, res)
}
