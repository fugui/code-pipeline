package pipeline

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"
	"code-pipeline/repositories"

	"code-pipeline/handlers/httpx"
	"github.com/gin-gonic/gin"
)

// GetRepos 获取代码仓列表，支持分页和多维过滤
func (h *Handler) GetRepos(c *gin.Context) {
	page, pageSize := httpx.ParsePagination(c, 25, 200)
	filter := repositories.CodeRepoListFilter{
		Search:       c.Query("search"),
		ServiceGroup: c.Query("service_group"),
		OwnerName:    c.Query("owner_name"),
		HasScheme:    c.Query("has_scheme"),
		Page:         page,
		PageSize:     pageSize,
	}

	if subStr := strings.TrimSpace(c.Query("subsystem_id")); subStr != "" {
		if subID, err := strconv.ParseUint(subStr, 10, 64); err == nil && subID > 0 {
			s := uint(subID)
			filter.SubsystemID = &s
		}
	} else if prodStr := strings.TrimSpace(c.Query("product_id")); prodStr != "" {
		if prodID, err := strconv.ParseUint(prodStr, 10, 64); err == nil && prodID > 0 {
			p := uint(prodID)
			filter.ProductID = &p
		}
	}

	repos, total, err := h.ciRepoSvc.ListRepos(c.Request.Context(), filter)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"items":     repos,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetRepoFilterOptions 返回用于前端下拉过滤的候选项
func (h *Handler) GetRepoFilterOptions(c *gin.Context) {
	opts, err := h.ciRepoSvc.GetFilterOptions(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, opts)
}

// GetRepoDetails 获取单个代码仓详情
func (h *Handler) GetRepoDetails(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Repository not found"})
		return
	}
	repo, err := h.ciRepoSvc.GetRepoDetails(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, repo)
}

// TriggerRepo 触发代码仓对应分支执行方案
func (h *Handler) TriggerRepo(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}
	branch := c.Query("branch")
	res, err := h.ciRepoSvc.TriggerRepo(c.Request.Context(), uint(repoID), branch)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "repo", "trigger", models.AuditLevelP1,
		fmt.Sprintf("触发代码仓执行方案: 仓库 ID %d (分支: %s, 方案: %s)", res.RepoID, res.Branch, res.ExecutionSchemeID),
		"repository", strconv.FormatUint(repoID, 10), res.Branch,
		nil, map[string]interface{}{"branch": res.Branch, "execution_scheme_id": res.ExecutionSchemeID})

	c.JSON(http.StatusOK, gin.H{
		"message":             "Third-party pipeline triggered successfully",
		"execution_scheme_id": res.ExecutionSchemeID,
		"status":              "running",
	})
}

// GetRepoLatestLog 拉取仓库对应分支最新执行日志及状态
func (h *Handler) GetRepoLatestLog(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}
	res, err := h.ciRepoSvc.GetRepoLatestLog(c.Request.Context(), uint(repoID), c.Query("branch"))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GetRepoBranches 获取仓库相关的分支列表
func (h *Handler) GetRepoBranches(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Repository not found"})
		return
	}
	branches, err := h.ciRepoSvc.GetRepoBranches(c.Request.Context(), uint(id), httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, branches)
}

// CheckRepoWebhook 检查代码仓在托管平台的 Webhook 注册状态
func (h *Handler) CheckRepoWebhook(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Repository not found"})
		return
	}
	registered, err := h.ciRepoSvc.CheckRepoWebhook(c.Request.Context(), uint(id), httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"registered": registered})
}

// RegisterRepoWebhook 为代码仓在托管平台注册 Webhook 并更新本地缓存
func (h *Handler) RegisterRepoWebhook(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Repository not found"})
		return
	}
	res, err := h.ciRepoSvc.RegisterRepoWebhook(c.Request.Context(), uint(id), httpx.PrepareRequestHeaders(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "repo", "register_webhook", models.AuditLevelP1,
		fmt.Sprintf("为代码仓注册 Webhook: %s (ID: %d)", res.Repo.Name, res.Repo.ID),
		"repository", strconv.FormatUint(uint64(res.Repo.ID), 10), res.Repo.Name,
		nil, map[string]interface{}{"webhook_registered": true, "already_registered": res.AlreadyRegistered})

	c.JSON(http.StatusOK, gin.H{"success": true, "message": res.Message})
}
