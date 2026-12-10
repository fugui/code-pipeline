package pipeline

import (
	"fmt"
	"net/http"
	"strconv"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"

	"code-pipeline/handlers/httpx"
	pipelinesvc "code-pipeline/services/pipeline"
	"github.com/gin-gonic/gin"
)

// PipelineGroupRequest 流水线组请求结构体
type PipelineGroupRequest = pipelinesvc.PipelineGroupInput

// PipelineGroupResponse 流水线组响应结构体 (包含实时方案数统计)
type PipelineGroupResponse = pipelinesvc.PipelineGroupSummary

// AttachDetachPipelinesRequest 批量关联/解绑流水线请求结构体
type AttachDetachPipelinesRequest struct {
	PipelineIDs []uint `json:"pipeline_ids" binding:"required"`
	Action      string `json:"action" binding:"required"` // "attach" | "detach"
}

// GetPipelineGroups 获取流水线组列表 (包含实时方案数统计)
func (h *Handler) GetPipelineGroups(c *gin.Context) {
	responses, err := h.pipelineSvc.ListPipelineGroups(c.Request.Context(), c.Query("search"))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, responses)
}

// CreatePipelineGroup 创建流水线组
func (h *Handler) CreatePipelineGroup(c *gin.Context) {
	var req PipelineGroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	group, err := h.pipelineSvc.CreatePipelineGroup(c.Request.Context(), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline_group", "create", models.AuditLevelP1,
		fmt.Sprintf("创建了流水线组: %s (%s)", group.Name, group.GroupKey),
		"pipeline_group", fmt.Sprintf("%d", group.ID), group.Name,
		nil, group)

	c.JSON(http.StatusCreated, group)
}

// UpdatePipelineGroup 更新流水线组
func (h *Handler) UpdatePipelineGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的组 ID"})
		return
	}

	var req PipelineGroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	before, updated, err := h.pipelineSvc.UpdatePipelineGroup(c.Request.Context(), uint(id), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline_group", "update", models.AuditLevelP1,
		fmt.Sprintf("修改了流水线组: %s (%s)", updated.Name, updated.GroupKey),
		"pipeline_group", fmt.Sprintf("%d", updated.ID), updated.Name,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// DeletePipelineGroup 删除流水线组
func (h *Handler) DeletePipelineGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的组 ID"})
		return
	}

	group, err := h.pipelineSvc.DeletePipelineGroup(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline_group", "delete", models.AuditLevelP1,
		fmt.Sprintf("删除了流水线组: %s (%s)", group.Name, group.GroupKey),
		"pipeline_group", fmt.Sprintf("%d", group.ID), group.Name,
		group, nil)

	c.JSON(http.StatusOK, gin.H{"message": "流水线组删除成功"})
}

// AttachDetachPipelinesToGroup 批量将物理流水线加入或移出指定流水线组
func (h *Handler) AttachDetachPipelinesToGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的组 ID"})
		return
	}

	var req AttachDetachPipelinesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	group, err := h.pipelineSvc.AttachDetachPipelinesToGroup(c.Request.Context(), uint(id), req.PipelineIDs, req.Action)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline_group", "attach_detach_pipelines", models.AuditLevelP1,
		fmt.Sprintf("调整流水线组 [%s] 成员 (%s %d 条流水线)", group.Name, req.Action, len(req.PipelineIDs)),
		"pipeline_group", fmt.Sprintf("%d", group.ID), group.Name,
		nil, map[string]interface{}{"action": req.Action, "pipeline_ids": req.PipelineIDs})

	c.JSON(http.StatusOK, gin.H{"message": "流水线分组调整成功"})
}
