package pipeline

import (
	"fmt"
	"log"
	"net/http"
	"strconv"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"

	"code-pipeline/handlers/httpx"
	pipelinesvc "code-pipeline/services/pipeline"
	"github.com/gin-gonic/gin"
)

// PipelineRequest 流水线输入结构体
type PipelineRequest = pipelinesvc.PipelineInput

// ExecutionSchemeRequest 执行方案输入结构体
type ExecutionSchemeRequest = pipelinesvc.ExecutionSchemeInput

// GetPipelines 获取流水线列表
func (h *Handler) GetPipelines(c *gin.Context) {
	var groupIDPtr *uint
	if groupIDStr := c.Query("group_id"); groupIDStr != "" {
		if gID, err := strconv.ParseUint(groupIDStr, 10, 32); err == nil {
			g := uint(gID)
			groupIDPtr = &g
		}
	}

	pipelines, err := h.pipelineSvc.ListPipelines(c.Request.Context(), c.Query("search"), groupIDPtr)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, pipelines)
}

// CreatePipeline 创建流水线
func (h *Handler) CreatePipeline(c *gin.Context) {
	var req PipelineRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	pipeline, err := h.pipelineSvc.CreatePipeline(c.Request.Context(), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "create", models.AuditLevelP1,
		fmt.Sprintf("创建了流水线配置: %s (%s)", pipeline.Name, pipeline.PipelineID),
		"pipeline", fmt.Sprintf("%d", pipeline.ID), pipeline.Name,
		nil, pipeline)

	c.JSON(http.StatusCreated, pipeline)
}

// UpdatePipeline 修改流水线
func (h *Handler) UpdatePipeline(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Pipeline not found"})
		return
	}

	var req PipelineRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	before, updated, err := h.pipelineSvc.UpdatePipeline(c.Request.Context(), uint(id), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "update", models.AuditLevelP1,
		fmt.Sprintf("修改了流水线配置: %s (%s)", updated.Name, updated.PipelineID),
		"pipeline", fmt.Sprintf("%d", updated.ID), updated.Name,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// DeletePipeline 删除流水线及关联的执行方案
func (h *Handler) DeletePipeline(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Pipeline not found"})
		return
	}

	deleted, err := h.pipelineSvc.DeletePipeline(c.Request.Context(), uint(id), httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "delete", models.AuditLevelP1,
		fmt.Sprintf("删除了流水线配置: %s (%s)", deleted.Name, deleted.PipelineID),
		"pipeline", fmt.Sprintf("%d", deleted.ID), deleted.Name,
		deleted, nil)

	c.JSON(http.StatusOK, gin.H{"message": "Pipeline and associated execution schemes deleted successfully"})
}

// GetExecutionSchemes 获取指定流水线的执行方案
func (h *Handler) GetExecutionSchemes(c *gin.Context) {
	var pipelineIDPtr *uint
	if pipelineIDStr := c.Query("pipeline_id"); pipelineIDStr != "" {
		pipelineID, err := strconv.ParseUint(pipelineIDStr, 10, 32)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid pipeline_id"})
			return
		}
		p := uint(pipelineID)
		pipelineIDPtr = &p
	}

	var repoIDPtr *uint
	if repoIDStr := c.Query("repository_id"); repoIDStr != "" {
		repoID, err := strconv.ParseUint(repoIDStr, 10, 32)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository_id"})
			return
		}
		r := uint(repoID)
		repoIDPtr = &r
	}

	schemes, err := h.schemeSvc.ListSchemes(c.Request.Context(), pipelineIDPtr, repoIDPtr)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, schemes)
}

// CreateExecutionScheme 创建执行方案，并同步到三方流水线系统
func (h *Handler) CreateExecutionScheme(c *gin.Context) {
	var req ExecutionSchemeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.Printf("[CreateExecutionScheme] Bind JSON failed: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	scheme, err := h.schemeSvc.CreateScheme(c.Request.Context(), req, httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "create_scheme", models.AuditLevelP1,
		fmt.Sprintf("创建了流水线执行方案: %s (关联代码仓 ID: %d)", scheme.Name, scheme.RepositoryID),
		"execution_scheme", fmt.Sprintf("%d", scheme.ID), scheme.Name,
		nil, scheme)

	c.JSON(http.StatusCreated, scheme)
}

// UpdateExecutionScheme 更新执行方案（更新构建参数、触发参数等）
func (h *Handler) UpdateExecutionScheme(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Execution scheme not found"})
		return
	}

	var req ExecutionSchemeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.Printf("[UpdateExecutionScheme] Bind JSON failed: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	before, updated, err := h.schemeSvc.UpdateScheme(c.Request.Context(), uint(id), req, httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "update_scheme", models.AuditLevelP1,
		fmt.Sprintf("修改了流水线执行方案: %s", updated.Name),
		"execution_scheme", fmt.Sprintf("%d", updated.ID), updated.Name,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// DeleteExecutionScheme 删除执行方案，并从三方流水线系统删除
func (h *Handler) DeleteExecutionScheme(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Execution scheme not found"})
		return
	}

	scheme, err := h.schemeSvc.DeleteScheme(c.Request.Context(), uint(id), httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "delete_scheme", models.AuditLevelP1,
		fmt.Sprintf("删除了流水线执行方案: %s", scheme.Name),
		"execution_scheme", fmt.Sprintf("%d", scheme.ID), scheme.Name,
		scheme, nil)

	c.JSON(http.StatusOK, gin.H{"message": "Execution scheme deleted successfully"})
}

// RunExecutionScheme 运行/触发执行方案
func (h *Handler) RunExecutionScheme(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Execution scheme not found"})
		return
	}

	scheme, jobID, err := h.schemeSvc.RunScheme(c.Request.Context(), uint(id), httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "run_scheme", models.AuditLevelP1,
		fmt.Sprintf("手动触发执行方案: %s (ID: %d, JobID: %s)", scheme.Name, scheme.ID, jobID),
		"execution_scheme", fmt.Sprintf("%d", scheme.ID), scheme.Name,
		nil, map[string]interface{}{"job_id": jobID})

	c.JSON(http.StatusOK, gin.H{"message": "流水线已成功启动", "job_id": jobID})
}
