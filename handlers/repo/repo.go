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
	codehubclient "code-pipeline/services/clients/codehub"
	reposvc "code-pipeline/services/repo"
	"github.com/gin-gonic/gin"
)

// CreateManagedGroup 引入被管顶层根组
func (h *Handler) CreateManagedGroup(c *gin.Context) {
	var req reposvc.CreateManagedGroupInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	group, err := h.groupSvc.CreateGroup(c.Request.Context(), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_group", "create", models.AuditLevelP1,
		fmt.Sprintf("引入被管根组: %s (%s)", group.Name, group.FullPath),
		"managed_group", strconv.FormatUint(uint64(group.ID), 10), group.Name,
		nil, group)

	c.JSON(http.StatusCreated, group)
}

// GetManagedGroups 获取嵌套组列表
func (h *Handler) GetManagedGroups(c *gin.Context) {
	groups, err := h.groupSvc.ListGroups(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, groups)
}

// GetManagedRepos 获取被管代码仓列表 (默认排除归档和隐藏的仓库)
func (h *Handler) GetManagedRepos(c *gin.Context) {
	filter := repositories.ManagedRepoListFilter{
		IncludeArchived: c.Query("include_archived") == "true",
		IncludeHidden:   c.Query("include_hidden") == "true",
	}

	if groupIDStr := c.Query("group_id"); groupIDStr != "" {
		if gid, err := strconv.Atoi(groupIDStr); err == nil {
			g := uint(gid)
			filter.GroupID = &g
		}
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

	repos, err := h.repoSvc.ListRepos(c.Request.Context(), filter)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, repos)
}

// CreateManagedBranch 统一入口创建受保护开发分支
func (h *Handler) CreateManagedBranch(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	var req struct {
		BranchName   string `json:"branch_name" binding:"required"`
		SourceBranch string `json:"source_branch" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	ctx := codehubclient.WithOAuthUserID(c.Request.Context(), httpx.GetCurrentUserID(c))
	res, err := h.repoSvc.CreateBranch(ctx, uint(repoID), req.BranchName, req.SourceBranch)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "create_branch", models.AuditLevelP1,
		fmt.Sprintf("为仓库 %s 创建分支: %s (基线: %s)", res.Repo.Name, res.Branch, req.SourceBranch),
		"managed_repository", strconv.FormatUint(uint64(res.Repo.ID), 10), res.Repo.Name,
		nil, map[string]interface{}{"branch": res.Branch, "source_branch": req.SourceBranch})

	if res.ProtectionWarning != "" {
		c.JSON(http.StatusOK, gin.H{
			"message": "Branch created successfully, but failed to apply branch protection rules automatically",
			"warning": res.ProtectionWarning,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Branch created and protection rules applied successfully",
		"branch":  res.Branch,
	})
}

// ConfigureManagedACL 成员或群组授权配置
func (h *Handler) ConfigureManagedACL(c *gin.Context) {
	var req reposvc.ConfigureManagedACLInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	access, err := h.groupSvc.ConfigureACL(c.Request.Context(), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_acl", "configure", models.AuditLevelP1,
		fmt.Sprintf("下发权限策略: %s/%d -> %s/%d (level=%d)", req.TargetType, req.TargetID, req.PrincipalType, req.PrincipalID, req.AccessLevel),
		"managed_acl", strconv.FormatUint(uint64(req.TargetID), 10), req.PrincipalName,
		nil, access)

	c.JSON(http.StatusOK, gin.H{
		"message":     "Authorization configured and synchronized successfully",
		"sync_status": "synced",
	})
}

// GetManagedRepoMembers 实时获取指定被管代码仓在远端托管平台的全量成员与权限视图（只读）
func (h *Handler) GetManagedRepoMembers(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || repoID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	ctx := codehubclient.WithOAuthUserID(c.Request.Context(), httpx.GetCurrentUserID(c))
	res, err := h.repoSvc.GetRemoteMembers(ctx, uint(repoID))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GetManagedRepoBranchAudit 获取某代码仓在本地缓存的非活动分支分析列表
func (h *Handler) GetManagedRepoBranchAudit(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	audits, err := h.repoSvc.GetBranchAudit(c.Request.Context(), uint(repoID), c.Query("status"))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, audits)
}

// TriggerManagedRepoBranchAudit 手动即时触发单个仓库的分支审计分析
func (h *Handler) TriggerManagedRepoBranchAudit(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	ctx := codehubclient.WithOAuthUserID(c.Request.Context(), httpx.GetCurrentUserID(c))
	if err := h.repoSvc.TriggerBranchAudit(ctx, uint(repoID)); err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "trigger_branch_audit", models.AuditLevelP2,
		fmt.Sprintf("触发仓库分支审计缓存刷新 (ID: %d)", repoID),
		"managed_repository", strconv.FormatUint(repoID, 10), fmt.Sprintf("repo-%d", repoID),
		nil, nil)

	c.JSON(http.StatusOK, gin.H{"message": "Audit completed and cache synchronized successfully"})
}

// NotifyBranchOwner 提醒某个分支的最后提交人清理非活动分支（生成认领单并发送站内通知）
func (h *Handler) NotifyBranchOwner(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}
	var req struct {
		BranchName string `json:"branch_name" binding:"required"`
		OwnerName  string `json:"owner_name" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	msg, notifyErr := h.repoSvc.NotifyBranchOwner(c.Request.Context(), uint(repoID), req.BranchName, req.OwnerName)
	if notifyErr != nil {
		httpx.RespondServiceError(c, notifyErr)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "notify_branch_owner", models.AuditLevelP2,
		fmt.Sprintf("通知分支负责人 %s 清理分支 %s", req.OwnerName, req.BranchName),
		"managed_repository", c.Param("id"), req.BranchName,
		nil, map[string]interface{}{"branch_name": req.BranchName, "owner_name": req.OwnerName})

	c.JSON(http.StatusOK, gin.H{"message": msg})
}

// CleanupManagedBranches 批量或单个在远程 Git 平台物理删除非活动分支，并触发本地审计同步
func (h *Handler) CleanupManagedBranches(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	var req struct {
		BranchNames []string `json:"branch_names" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.BranchNames) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format or empty branch list"})
		return
	}

	ctx := codehubclient.WithOAuthUserID(c.Request.Context(), httpx.GetCurrentUserID(c))
	res, err := h.repoSvc.CleanupBranches(ctx, uint(repoID), req.BranchNames)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "cleanup_branches", models.AuditLevelP0,
		fmt.Sprintf("物理清理仓库 %s 陈旧分支 %d 个", res.Repo.Name, res.DeletedCount),
		"managed_repository", strconv.FormatUint(uint64(res.Repo.ID), 10), res.Repo.Name,
		req.BranchNames, map[string]interface{}{"deleted_count": res.DeletedCount, "errors": res.Errors})

	c.JSON(http.StatusOK, gin.H{
		"message":       fmt.Sprintf("Successfully cleaned up %d branch(es)", res.DeletedCount),
		"deleted_count": res.DeletedCount,
		"errors":        res.Errors,
	})
}

// SyncManagedGroup 接收嵌套组同步请求并加入后台异步任务队列
func (h *Handler) SyncManagedGroup(c *gin.Context) {
	groupID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid group ID"})
		return
	}

	group, err := h.groupSvc.SyncGroup(c.Request.Context(), uint(groupID), httpx.GetCurrentUserID(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_group", "sync", models.AuditLevelP1,
		fmt.Sprintf("触发被管组递归同步入队: %s (ID: %d)", group.Name, group.ID),
		"managed_group", strconv.FormatUint(uint64(group.ID), 10), group.Name,
		nil, nil)

	c.JSON(http.StatusOK, gin.H{
		"message": "同步任务已成功提交到后台处理队列，系统正在后台进行递归同步及分支审计。请稍后刷新页面查看最新状态。",
	})
}

// ToggleGroupHide 切换嵌套组的隐藏状态
func (h *Handler) ToggleGroupHide(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid group ID"})
		return
	}

	group, isHidden, err := h.groupSvc.ToggleGroupHide(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_group", "toggle_hide", models.AuditLevelP1,
		fmt.Sprintf("切换被管组隐藏状态: %s -> is_hidden=%v", group.Name, isHidden),
		"managed_group", strconv.FormatUint(uint64(group.ID), 10), group.Name,
		nil, map[string]interface{}{"is_hidden": isHidden})

	c.JSON(http.StatusOK, gin.H{
		"message":   "Group hide status toggled successfully and database cleaned",
		"is_hidden": isHidden,
	})
}

// DeleteManagedGroup 彻底移除被管组及其下辖所有子组、仓库与监控数据
func (h *Handler) DeleteManagedGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid group ID"})
		return
	}

	group, err := h.groupSvc.DeleteGroup(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_group", "delete", models.AuditLevelP0,
		fmt.Sprintf("级联删除被管根组及其下属数据: %s (%s)", group.Name, group.FullPath),
		"managed_group", strconv.FormatUint(uint64(group.ID), 10), group.Name,
		group, nil)

	c.JSON(http.StatusOK, gin.H{
		"message": "Group and all associated data deleted successfully",
	})
}

// ToggleRepoArchive 兼容恢复已归档仓；未归档仓直接归档已被收口禁止
func (h *Handler) ToggleRepoArchive(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	ctx := codehubclient.WithOAuthUserID(c.Request.Context(), httpx.GetCurrentUserID(c))
	res, err := h.repoSvc.ToggleArchive(ctx, uint(repoID), httpx.ExtractCallerBearerToken(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "toggle_archive", models.AuditLevelP1,
		fmt.Sprintf("切换被管代码仓归档状态: %s -> is_archived=%v", res.Repo.Name, res.IsArchived),
		"managed_repository", strconv.FormatUint(uint64(res.Repo.ID), 10), res.Repo.Name,
		&res.Before, res.Repo)

	c.JSON(http.StatusOK, gin.H{
		"message":     "Repository archive status updated successfully",
		"is_archived": res.IsArchived,
		"is_active":   res.IsActive,
		"is_hidden":   res.IsHidden,
		"warning":     res.Warning,
	})
}

// RestoreManagedRepo 恢复已归档代码仓（需填写恢复理由，P1 字段级 Diff 审计）
func (h *Handler) RestoreManagedRepo(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	var req struct {
		Reason string `json:"reason" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "恢复已归档仓库必须填写恢复理由"})
		return
	}

	ctx := codehubclient.WithOAuthUserID(c.Request.Context(), httpx.GetCurrentUserID(c))
	res, err := h.repoSvc.RestoreArchive(ctx, uint(repoID), req.Reason, httpx.ExtractCallerBearerToken(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "restore_archive", models.AuditLevelP1,
		fmt.Sprintf("恢复已归档代码仓: %s (理由: %s)", res.Repo.Name, strings.TrimSpace(req.Reason)),
		"managed_repository", strconv.FormatUint(uint64(res.Repo.ID), 10), res.Repo.Name,
		&res.Before, res.Repo)

	c.JSON(http.StatusOK, gin.H{
		"message":     "代码仓已恢复为活跃状态",
		"is_archived": res.IsArchived,
		"is_active":   res.IsActive,
		"is_hidden":   res.IsHidden,
		"warning":     res.Warning,
	})
}

// ToggleRepoHide 切换仓库单独的隐藏状态
func (h *Handler) ToggleRepoHide(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	repo, newHidden, err := h.repoSvc.ToggleHide(c.Request.Context(), uint(repoID))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "toggle_hide", models.AuditLevelP1,
		fmt.Sprintf("切换被管代码仓隐藏状态: %s -> is_hidden=%v", repo.Name, newHidden),
		"managed_repository", strconv.FormatUint(uint64(repo.ID), 10), repo.Name,
		nil, map[string]interface{}{"is_hidden": newHidden})

	c.JSON(http.StatusOK, gin.H{
		"message":   "Repository hidden status updated successfully",
		"is_hidden": newHidden,
	})
}
