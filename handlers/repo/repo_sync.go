package repo

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"
	"code-pipeline/repositories"

	"code-pipeline/handlers/httpx"
	reposvc "code-pipeline/services/repo"
	"github.com/gin-gonic/gin"
)

// UpdateManagedRepo 修订单个被管代码仓元数据，并在启用纳管时单向同步至 code-bench
func (h *Handler) UpdateManagedRepo(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	var req reposvc.UpdateManagedRepoInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	res, err := h.repoSvc.UpdateRepo(c.Request.Context(), uint(id), req, httpx.ExtractCallerBearerToken(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "update", models.AuditLevelP1,
		fmt.Sprintf("修订被管代码仓元数据: %s (ID: %d)", res.Updated.Name, res.Updated.ID),
		"managed_repository", strconv.FormatUint(uint64(res.Updated.ID), 10), res.Updated.Name,
		res.Before, res.Updated)

	c.JSON(http.StatusOK, gin.H{
		"repo":         res.Updated,
		"sync_warning": res.SyncWarning,
		"sync_results": res.SyncResults,
	})
}

// BatchUpdateManagedRepos 批量修订被管代码仓元数据，并仅推送其中 sync_to_bench=true 的仓库
func (h *Handler) BatchUpdateManagedRepos(c *gin.Context) {
	var req reposvc.BatchUpdateManagedReposInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	res, err := h.repoSvc.BatchUpdateRepos(c.Request.Context(), req, httpx.ExtractCallerBearerToken(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "batch_update", models.AuditLevelP1,
		fmt.Sprintf("批量修订 %d 个被管代码仓元数据（触发推送 %d 个）", res.UpdatedCount, res.PushedCount),
		"managed_repository", fmt.Sprintf("batch=%d", res.UpdatedCount), "批量修订代码仓",
		nil, res.Updates)

	c.JSON(http.StatusOK, gin.H{
		"updated_count": res.UpdatedCount,
		"pushed_count":  res.PushedCount,
		"sync_results":  res.SyncResults,
		"sync_warning":  res.SyncWarning,
	})
}

// OnboardManagedReposToBench 将选中的被管代码仓标记为纳管并单向同步至 code-bench
func (h *Handler) OnboardManagedReposToBench(c *gin.Context) {
	var req struct {
		RepoIDs []uint `json:"repo_ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "repo_ids 数量必须在 1 到 200 之间"})
		return
	}

	res, err := h.repoSvc.OnboardToBench(c.Request.Context(), req.RepoIDs, httpx.ExtractCallerBearerToken(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "onboard", models.AuditLevelP1,
		fmt.Sprintf("纳管 %d 个被管代码仓至 CodeBench", res.OnboardedCount),
		"managed_repository", fmt.Sprintf("batch=%d", res.OnboardedCount), "纳管至 CodeBench",
		nil, map[string]interface{}{"repo_ids": req.RepoIDs, "sync_results": res.SyncResults})

	c.JSON(http.StatusOK, gin.H{
		"onboarded_count": res.OnboardedCount,
		"sync_results":    res.SyncResults,
		"sync_warning":    res.SyncWarning,
	})
}

// OffboardManagedReposFromBench 取消纳管并通知 code-bench 执行软停用
func (h *Handler) OffboardManagedReposFromBench(c *gin.Context) {
	var req struct {
		RepoIDs []uint `json:"repo_ids" binding:"required"`
		Reason  string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "repo_ids 数量必须在 1 到 200 之间"})
		return
	}

	res, err := h.repoSvc.OffboardFromBench(c.Request.Context(), req.RepoIDs, req.Reason, httpx.ExtractCallerBearerToken(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "offboard", models.AuditLevelP1,
		fmt.Sprintf("取消纳管 %d 个被管代码仓", res.OffboardedCount),
		"managed_repository", fmt.Sprintf("batch=%d", res.OffboardedCount), "取消纳管",
		nil, map[string]interface{}{"repo_ids": req.RepoIDs, "deactivate_results": res.DeactivateResults})

	c.JSON(http.StatusOK, gin.H{
		"offboarded_count":   res.OffboardedCount,
		"deactivate_results": res.DeactivateResults,
		"sync_warning":       res.SyncWarning,
	})
}

// RetrySyncManagedRepoToBench 对同步失败的已纳管代码仓执行幂等重试同步
func (h *Handler) RetrySyncManagedRepoToBench(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	res, err := h.repoSvc.RetrySyncToBench(c.Request.Context(), uint(id), httpx.ExtractCallerBearerToken(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "retry_sync", models.AuditLevelP1,
		fmt.Sprintf("重试同步代码仓至 CodeBench: %s (ID: %d)", res.Repo.Name, res.Repo.ID),
		"managed_repository", strconv.FormatUint(uint64(res.Repo.ID), 10), res.Repo.Name,
		nil, res.Repo)

	c.JSON(http.StatusOK, gin.H{
		"repo":         res.Repo,
		"sync_results": res.SyncResults,
	})
}

// GetManagedReposLinkageSummary 批量只读聚合被管代码仓在 CodeBench 台账与四级架构树中的关联状态
func (h *Handler) GetManagedReposLinkageSummary(c *gin.Context) {
	repoIDsParam := strings.TrimSpace(c.Query("repo_ids"))
	groupIDParam := strings.TrimSpace(c.Query("group_id"))
	includeHidden := c.Query("include_hidden") == "true"

	filter := repositories.ManagedRepoLinkageFilter{
		IncludeHidden: includeHidden,
	}
	hasExplicitRepoIDs := repoIDsParam != ""
	if hasExplicitRepoIDs {
		parts := strings.Split(repoIDsParam, ",")
		ids := make([]uint, 0, len(parts))
		for _, p := range parts {
			if id, err := strconv.ParseUint(strings.TrimSpace(p), 10, 64); err == nil && id > 0 {
				ids = append(ids, uint(id))
			}
		}
		filter.RepoIDs = ids
	} else if groupIDParam != "" {
		if gid, err := strconv.ParseUint(groupIDParam, 10, 64); err == nil && gid > 0 {
			g := uint(gid)
			filter.GroupID = &g
		}
	}

	summary, err := h.repoSvc.GetLinkageSummary(c.Request.Context(), filter, hasExplicitRepoIDs)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, summary)
}
