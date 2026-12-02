package handlers

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	commonAudit "code-common/backend/audit"
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
)

// CreateManagedGroup 引入被管顶层根组
func (h *Handlers) CreateManagedGroup(c *gin.Context) {
	var req services.CreateManagedGroupInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	group, err := h.svc.ManagedGroups.CreateGroup(c.Request.Context(), req)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_group", "create", models.AuditLevelP1,
		fmt.Sprintf("引入被管根组: %s (%s)", group.Name, group.FullPath),
		"managed_group", strconv.FormatUint(uint64(group.ID), 10), group.Name,
		nil, group)

	c.JSON(http.StatusCreated, group)
}

// GetManagedGroups 获取嵌套组列表
func (h *Handlers) GetManagedGroups(c *gin.Context) {
	groups, err := h.svc.ManagedGroups.ListGroups(c.Request.Context())
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, groups)
}

// CreateManagedRepo 在系统内及远程创建被管代码仓
func (h *Handlers) CreateManagedRepo(c *gin.Context) {
	var req services.CreateManagedRepoInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	repo, err := h.svc.ManagedRepos.CreateRepo(
		c.Request.Context(),
		req,
		getCurrentUserID(c),
		prepareRequestHeaders(c),
		extractCallerBearerToken(c),
	)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "create", models.AuditLevelP1,
		fmt.Sprintf("创建被管代码仓: %s (ID: %d)", repo.Name, repo.ID),
		"managed_repository", strconv.FormatUint(uint64(repo.ID), 10), repo.Name,
		nil, repo)

	c.JSON(http.StatusCreated, repo)
}

// GetManagedRepos 获取被管代码仓列表 (默认排除归档和隐藏的仓库)
func (h *Handlers) GetManagedRepos(c *gin.Context) {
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

	repos, err := h.svc.ManagedRepos.ListRepos(c.Request.Context(), filter)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, repos)
}

// CreateManagedBranch 统一入口创建受保护开发分支
func (h *Handlers) CreateManagedBranch(c *gin.Context) {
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

	res, err := h.svc.ManagedRepos.CreateBranch(c.Request.Context(), uint(repoID), req.BranchName, req.SourceBranch)
	if err != nil {
		respondServiceError(c, err)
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
func (h *Handlers) ConfigureManagedACL(c *gin.Context) {
	var req services.ConfigureManagedACLInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	access, err := h.svc.ManagedGroups.ConfigureACL(c.Request.Context(), req)
	if err != nil {
		respondServiceError(c, err)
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

// GetManagedRepoBranchAudit 获取某代码仓在本地缓存的非活动分支分析列表
func (h *Handlers) GetManagedRepoBranchAudit(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	audits, err := h.svc.ManagedRepos.GetBranchAudit(c.Request.Context(), uint(repoID), c.Query("status"))
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, audits)
}

// TriggerManagedRepoBranchAudit 手动即时触发单个仓库的分支审计分析
func (h *Handlers) TriggerManagedRepoBranchAudit(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	if err := h.svc.ManagedRepos.TriggerBranchAudit(c.Request.Context(), uint(repoID)); err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "trigger_branch_audit", models.AuditLevelP2,
		fmt.Sprintf("触发仓库分支审计缓存刷新 (ID: %d)", repoID),
		"managed_repository", strconv.FormatUint(repoID, 10), fmt.Sprintf("repo-%d", repoID),
		nil, nil)

	c.JSON(http.StatusOK, gin.H{"message": "Audit completed and cache synchronized successfully"})
}

// NotifyBranchOwner 提醒某个分支的最后提交人清理非活动分支
func (h *Handlers) NotifyBranchOwner(c *gin.Context) {
	var req struct {
		BranchName string `json:"branch_name" binding:"required"`
		OwnerName  string `json:"owner_name" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	msg := h.svc.ManagedRepos.NotifyBranchOwner(req.BranchName, req.OwnerName)

	commonAudit.SetAuditContext(c, "managed_repo", "notify_branch_owner", models.AuditLevelP2,
		fmt.Sprintf("通知分支负责人 %s 清理分支 %s", req.OwnerName, req.BranchName),
		"managed_repository", c.Param("id"), req.BranchName,
		nil, map[string]interface{}{"branch_name": req.BranchName, "owner_name": req.OwnerName})

	c.JSON(http.StatusOK, gin.H{"message": msg})
}

// CleanupManagedBranches 批量或单个在远程 Git 平台物理删除非活动分支，并触发本地审计同步
func (h *Handlers) CleanupManagedBranches(c *gin.Context) {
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

	res, err := h.svc.ManagedRepos.CleanupBranches(c.Request.Context(), uint(repoID), req.BranchNames)
	if err != nil {
		respondServiceError(c, err)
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
func (h *Handlers) SyncManagedGroup(c *gin.Context) {
	groupID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid group ID"})
		return
	}

	group, err := h.svc.ManagedGroups.SyncGroup(c.Request.Context(), uint(groupID), getCurrentUserID(c))
	if err != nil {
		respondServiceError(c, err)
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
func (h *Handlers) ToggleGroupHide(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid group ID"})
		return
	}

	group, isHidden, err := h.svc.ManagedGroups.ToggleGroupHide(c.Request.Context(), uint(id))
	if err != nil {
		respondServiceError(c, err)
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
func (h *Handlers) DeleteManagedGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid group ID"})
		return
	}

	group, err := h.svc.ManagedGroups.DeleteGroup(c.Request.Context(), uint(id))
	if err != nil {
		respondServiceError(c, err)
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

// ToggleRepoArchive 切换仓库归档状态
func (h *Handlers) ToggleRepoArchive(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	res, err := h.svc.ManagedRepos.ToggleArchive(c.Request.Context(), uint(repoID), extractCallerBearerToken(c))
	if err != nil {
		respondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "toggle_archive", models.AuditLevelP1,
		fmt.Sprintf("切换被管代码仓归档状态: %s -> is_archived=%v", res.Repo.Name, res.IsArchived),
		"managed_repository", strconv.FormatUint(uint64(res.Repo.ID), 10), res.Repo.Name,
		nil, map[string]interface{}{"is_archived": res.IsArchived, "is_active": res.IsActive, "is_hidden": res.IsHidden})

	c.JSON(http.StatusOK, gin.H{
		"message":     "Repository archive status updated successfully",
		"is_archived": res.IsArchived,
		"is_active":   res.IsActive,
		"is_hidden":   res.IsHidden,
	})
}

// ToggleRepoHide 切换仓库单独的隐藏状态
func (h *Handlers) ToggleRepoHide(c *gin.Context) {
	repoID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	repo, newHidden, err := h.svc.ManagedRepos.ToggleHide(c.Request.Context(), uint(repoID))
	if err != nil {
		respondServiceError(c, err)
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
