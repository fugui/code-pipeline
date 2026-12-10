package pipeline

import (
	"context"
	"fmt"
	"net/http"
	"time"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"

	"code-pipeline/handlers/httpx"
	pipelinesvc "code-pipeline/services/pipeline"
	"github.com/gin-gonic/gin"
)

// ConfirmSyncRequest 确认同步提交 Payload
type ConfirmSyncRequest = pipelinesvc.ConfirmSyncRequest

// SyncSingleItemRequest 单条/分项定向同步请求
type SyncSingleItemRequest = pipelinesvc.SyncSingleItemRequest

// FetchPipelineInfoFromRemote 根据 pipeline_id 调用配置接口获取三方流水线系统中的名称等信息
func (h *Handler) FetchPipelineInfoFromRemote(c *gin.Context) {
	pipelineInfo, err := h.syncSvc.FetchRemotePipelineInfo(c.Request.Context(), c.Query("pipeline_id"), httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"pipeline_id":  pipelineInfo.PipelineID,
		"name":         pipelineInfo.Name,
		"type":         pipelineInfo.Type,
		"group_name":   pipelineInfo.GroupName,
		"description":  pipelineInfo.Description,
		"service_id":   pipelineInfo.ServiceID,
		"workspace_id": pipelineInfo.WorkspaceID,
		"owner_id":     pipelineInfo.OwnerID,
		"owner_name":   pipelineInfo.OwnerName,
		"service_name": pipelineInfo.ServiceName,
		"is_mock":      false,
	})
}

// SyncExecutionSchemes 从三方系统同步指定流水线的执行方案，并保存至本地数据库
func (h *Handler) SyncExecutionSchemes(c *gin.Context) {
	res, err := h.syncSvc.SyncExecutionSchemes(c.Request.Context(), c.Query("pipeline_id"), httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "sync_overwrite", models.AuditLevelP0,
		fmt.Sprintf("远程同步并全量覆盖流水线执行方案 (流水线: %s, ID: %d): 重建 %d 项方案", res.Pipeline.Name, res.Pipeline.ID, res.Count),
		"pipeline", fmt.Sprintf("%d", res.Pipeline.ID), res.Pipeline.Name,
		nil, map[string]interface{}{"synced_schemes_count": res.Count})

	c.JSON(http.StatusOK, gin.H{"message": fmt.Sprintf("Successfully synced %d execution schemes", res.Count)})
}

// CalculateExecutionSchemeDiff 计算三方控制台数据与本地数据库之间的全维度差异
func (h *Handler) CalculateExecutionSchemeDiff(c *gin.Context) {
	resp, err := h.syncSvc.CalculateDiff(c.Request.Context(), c.Query("pipeline_id"), httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "diff_schemes", models.AuditLevelP2,
		fmt.Sprintf("计算流水线执行方案差异: %s (新增 %d, 更新 %d, 移除 %d)", resp.PipelineName, resp.Summary.AddCount, resp.Summary.UpdateCount, resp.Summary.DeleteCount),
		"pipeline", fmt.Sprintf("%d", resp.PipelineID), resp.PipelineName,
		nil, resp.Summary)

	c.JSON(http.StatusOK, resp)
}

// ConfirmSyncExecutionSchemes 确认并应用选择的差异变更项到本地数据库
func (h *Handler) ConfirmSyncExecutionSchemes(c *gin.Context) {
	var req ConfirmSyncRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.syncSvc.ConfirmSync(c.Request.Context(), req); err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "sync_diff", models.AuditLevelP0,
		fmt.Sprintf("批量同步并覆盖流水线执行方案 (流水线 ID: %d): 新增 %d 项, 更新 %d 项, 移除 %d 项", req.PipelineID, len(req.AddSchemes), len(req.UpdateSchemes), len(req.DeleteLocalIDs)),
		"pipeline", fmt.Sprintf("%d", req.PipelineID), fmt.Sprintf("流水线-%d方案同步", req.PipelineID),
		req.DeleteLocalIDs, map[string]interface{}{"added": len(req.AddSchemes), "updated": len(req.UpdateSchemes)})

	c.JSON(http.StatusOK, gin.H{
		"message": fmt.Sprintf("成功同步更新：新增 %d 项，更新 %d 项，移除 %d 项", len(req.AddSchemes), len(req.UpdateSchemes), len(req.DeleteLocalIDs)),
	})
}

// SyncSingleExecutionSchemeItem 支持对单个执行方案或分项模块进行双向定向同步
func (h *Handler) SyncSingleExecutionSchemeItem(c *gin.Context) {
	var req SyncSingleItemRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	syncCtx := c.Request.Context()
	if req.Direction == "push_to_remote" {
		pushTimeout := 90 * time.Second
		if h.cfg != nil {
			baseTimeout := h.cfg.PipelineSystem.EffectiveHTTPTimeout()
			if apigTimeout := h.cfg.PipelineSystem.APIG.EffectiveTimeout(); apigTimeout > baseTimeout {
				baseTimeout = apigTimeout
			}
			if candidate := baseTimeout + 30*time.Second; candidate > pushTimeout {
				pushTimeout = candidate
			}
		}
		var cancel context.CancelFunc
		syncCtx, cancel = context.WithTimeout(context.WithoutCancel(c.Request.Context()), pushTimeout)
		defer cancel()
	}

	msg, err := h.syncSvc.SyncSingleItem(syncCtx, req, httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "sync_item", models.AuditLevelP0,
		fmt.Sprintf("单条执行方案定向同步 (流水线 ID: %d, 方向: %s, 分类: %s, 动作: %s)", req.PipelineID, req.Direction, req.Category, req.Action),
		"execution_scheme", fmt.Sprintf("%d", req.LocalID), req.SchemeData.Name,
		nil, map[string]interface{}{"direction": req.Direction, "category": req.Category, "action": req.Action, "remote_scheme_id": req.RemoteSchemeID})

	c.JSON(http.StatusOK, gin.H{"message": msg})
}
