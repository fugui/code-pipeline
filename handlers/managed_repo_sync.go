package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/database"
	"code-pipeline/models"
	"code-pipeline/services"
	"code-pipeline/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

var managedBranchRegex = regexp.MustCompile(`^[a-zA-Z0-9_\-\./]+$`)

func isValidManagedBranchName(branch string) bool {
	branch = strings.TrimSpace(branch)
	if branch == "" || len(branch) > 255 {
		return false
	}
	if !managedBranchRegex.MatchString(branch) {
		return false
	}
	if strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") ||
		strings.HasPrefix(branch, ".") || strings.HasSuffix(branch, ".") ||
		strings.Contains(branch, "..") || strings.Contains(branch, "//") ||
		strings.Contains(branch, "@{") {
		return false
	}
	return true
}

func extractCallerBearerToken(c *gin.Context) string {
	return commonAuth.ExtractToken(c)
}

func uintPtrEqual(a, b *uint) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// UpdateManagedRepo 修订单个被管代码仓元数据，并在启用纳管时单向同步至 code-bench。
func UpdateManagedRepo(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	var repo models.ManagedRepository
	if err := database.DB.First(&repo, uint(id)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Managed repository not found"})
		return
	}
	beforeSnap := repo

	var req struct {
		OwnerID        *uint     `json:"owner_id"`
		DepartmentID   *uint     `json:"department_id"`
		SubsystemID    *uint     `json:"subsystem_id"`
		DefaultBranch  *string   `json:"default_branch"`
		Language       *string   `json:"language"`
		MachineType    *string   `json:"machine_type"`
		Tags           *string   `json:"tags"`
		RelatedMembers *[]string `json:"related_members"`
		Description    *string   `json:"description"`
		SyncToBench    *bool     `json:"sync_to_bench"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	updates := map[string]interface{}{}
	if req.OwnerID != nil {
		if *req.OwnerID == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "owner_id 不能为空"})
			return
		}
		var owner models.User
		if err := database.DB.Select("id").First(&owner, *req.OwnerID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("责任人用户 ID %d 不存在", *req.OwnerID)})
			return
		}
		updates["owner_id"] = *req.OwnerID
	}
	if req.DepartmentID != nil {
		if *req.DepartmentID == 0 {
			updates["department_id"] = nil
		} else {
			var dept models.Department
			if err := database.DB.Select("id").First(&dept, *req.DepartmentID).Error; err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("部门 ID %d 不存在", *req.DepartmentID)})
				return
			}
			updates["department_id"] = *req.DepartmentID
		}
	}
	if req.SubsystemID != nil {
		if *req.SubsystemID == 0 {
			updates["subsystem_id"] = nil
		} else {
			if database.DB.Migrator().HasTable(&models.Subsystem{}) {
				var sub models.Subsystem
				if err := database.DB.Select("id").Where("id = ? AND type = ?", *req.SubsystemID, "subsystem").First(&sub).Error; err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("子系统 ID %d 不存在", *req.SubsystemID)})
					return
				}
			}
			updates["subsystem_id"] = *req.SubsystemID
		}
	}
	if req.DefaultBranch != nil {
		branch := strings.TrimSpace(*req.DefaultBranch)
		if !isValidManagedBranchName(branch) {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("分支名称 '%s' 不合法", *req.DefaultBranch)})
			return
		}
		updates["default_branch"] = branch
	}
	if req.Language != nil {
		updates["language"] = strings.TrimSpace(*req.Language)
	}
	if req.MachineType != nil {
		updates["machine_type"] = strings.TrimSpace(*req.MachineType)
	}
	if req.Tags != nil {
		updates["tags"] = strings.TrimSpace(*req.Tags)
	}
	if req.Description != nil {
		updates["description"] = strings.TrimSpace(*req.Description)
	}
	if req.RelatedMembers != nil {
		if len(*req.RelatedMembers) == 0 {
			updates["related_members"] = nil
		} else {
			b, marshalErr := json.Marshal(*req.RelatedMembers)
			if marshalErr != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "related_members 格式无效"})
				return
			}
			updates["related_members"] = datatypes.JSON(b)
		}
	}

	wasSyncToBench := repo.SyncToBench
	targetSyncToBench := wasSyncToBench
	if req.SyncToBench != nil {
		targetSyncToBench = *req.SyncToBench
		updates["sync_to_bench"] = targetSyncToBench
	}

	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No fields to update"})
		return
	}

	if err := database.DB.Model(&repo).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to update repository: %v", err)})
		return
	}

	callerToken := extractCallerBearerToken(c)
	var syncWarning string
	var syncResults []services.BenchSyncResult

	if targetSyncToBench {
		res, syncErr := services.SyncManagedRepoIDsToBench(c.Request.Context(), []uint{repo.ID}, callerToken)
		syncResults = res
		if syncErr != nil {
			syncWarning = fmt.Sprintf("本地已保存，但同步至 CodeBench 失败: %v", syncErr)
		} else if len(res) > 0 && res[0].Action != "created" && res[0].Action != "updated" {
			syncWarning = fmt.Sprintf("本地已保存，但同步至 CodeBench 异常 (%s): %s", res[0].Action, res[0].Error)
		}
	} else if wasSyncToBench && !targetSyncToBench {
		pid := strconv.FormatUint(uint64(repo.ID), 10)
		if _, deactErr := services.DeactivateManagedRepoProjectIDsInBench(c.Request.Context(), []string{pid}, "取消纳管", callerToken); deactErr != nil {
			syncWarning = fmt.Sprintf("本地已关闭纳管，但通知 CodeBench 停用失败: %v", deactErr)
		}
		if err := database.DB.Model(&repo).Updates(map[string]interface{}{
			"bench_sync_status": "",
			"bench_sync_error":  "",
			"bench_synced_at":   nil,
		}).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear sync status"})
			return
		}
	}

	var updated models.ManagedRepository
	if err := database.DB.Preload("ManagedGroup").Preload("Owner").Preload("Department").Preload("Subsystem").Preload("Subsystem.Parent").First(&updated, repo.ID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload repository"})
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "update", models.AuditLevelP1,
		fmt.Sprintf("修订被管代码仓元数据: %s (ID: %d)", updated.Name, updated.ID),
		"managed_repository", strconv.FormatUint(uint64(updated.ID), 10), updated.Name,
		beforeSnap, updated)

	c.JSON(http.StatusOK, gin.H{
		"repo":         updated,
		"sync_warning": syncWarning,
		"sync_results": syncResults,
	})
}

// BatchUpdateManagedRepos 批量修订被管代码仓元数据，并仅推送其中 sync_to_bench=true 的仓库。
func BatchUpdateManagedRepos(c *gin.Context) {
	var req struct {
		RepoIDs       []uint  `json:"repo_ids" binding:"required"`
		OwnerID       *uint   `json:"owner_id"`
		DepartmentID  *uint   `json:"department_id"`
		SubsystemID   *uint   `json:"subsystem_id"`
		DefaultBranch *string `json:"default_branch"`
		Language      *string `json:"language"`
		MachineType   *string `json:"machine_type"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	if len(req.RepoIDs) == 0 || len(req.RepoIDs) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "repo_ids 数量必须在 1 到 200 之间"})
		return
	}

	updates := map[string]interface{}{}
	if req.OwnerID != nil {
		if *req.OwnerID == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "owner_id 不能为空"})
			return
		}
		var owner models.User
		if err := database.DB.Select("id").First(&owner, *req.OwnerID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "所选责任人不存在"})
			return
		}
		updates["owner_id"] = *req.OwnerID
	}
	if req.DepartmentID != nil {
		if *req.DepartmentID == 0 {
			updates["department_id"] = nil
		} else {
			var dept models.Department
			if err := database.DB.Select("id").First(&dept, *req.DepartmentID).Error; err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "所选部门不存在"})
				return
			}
			updates["department_id"] = *req.DepartmentID
		}
	}
	if req.SubsystemID != nil {
		if *req.SubsystemID == 0 {
			updates["subsystem_id"] = nil
		} else {
			if database.DB.Migrator().HasTable(&models.Subsystem{}) {
				var sub models.Subsystem
				if err := database.DB.Select("id").Where("id = ? AND type = ?", *req.SubsystemID, "subsystem").First(&sub).Error; err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "所选子系统不存在"})
					return
				}
			}
			updates["subsystem_id"] = *req.SubsystemID
		}
	}
	if req.DefaultBranch != nil {
		b := strings.TrimSpace(*req.DefaultBranch)
		if !isValidManagedBranchName(b) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "分支名称不合法"})
			return
		}
		updates["default_branch"] = b
	}
	if req.Language != nil {
		updates["language"] = strings.TrimSpace(*req.Language)
	}
	if req.MachineType != nil {
		updates["machine_type"] = strings.TrimSpace(*req.MachineType)
	}
	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No fields to update"})
		return
	}

	if err := database.DB.Model(&models.ManagedRepository{}).Where("id IN ?", req.RepoIDs).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Batch update failed: %v", err)})
		return
	}

	var syncedIDs []uint
	if err := database.DB.Model(&models.ManagedRepository{}).
		Where("id IN ? AND sync_to_bench = ?", req.RepoIDs, true).
		Pluck("id", &syncedIDs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query onboarded repositories"})
		return
	}

	var syncWarning string
	var syncResults []services.BenchSyncResult
	if len(syncedIDs) > 0 {
		res, syncErr := services.SyncManagedRepoIDsToBench(c.Request.Context(), syncedIDs, extractCallerBearerToken(c))
		syncResults = res
		if syncErr != nil {
			syncWarning = fmt.Sprintf("本地批量保存成功，但推送至 CodeBench 失败: %v", syncErr)
		}
	}

	commonAudit.SetAuditContext(c, "managed_repo", "batch_update", models.AuditLevelP1,
		fmt.Sprintf("批量修订 %d 个被管代码仓元数据（触发推送 %d 个）", len(req.RepoIDs), len(syncedIDs)),
		"managed_repository", fmt.Sprintf("batch=%d", len(req.RepoIDs)), "批量修订代码仓",
		nil, updates)

	c.JSON(http.StatusOK, gin.H{
		"updated_count": len(req.RepoIDs),
		"pushed_count":  len(syncedIDs),
		"sync_results":  syncResults,
		"sync_warning":  syncWarning,
	})
}

// OnboardManagedReposToBench 将选中的被管代码仓标记为纳管并单向同步至 code-bench。
func OnboardManagedReposToBench(c *gin.Context) {
	var req struct {
		RepoIDs []uint `json:"repo_ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.RepoIDs) == 0 || len(req.RepoIDs) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "repo_ids 数量必须在 1 到 200 之间"})
		return
	}

	if err := database.DB.Model(&models.ManagedRepository{}).
		Where("id IN ?", req.RepoIDs).
		Update("sync_to_bench", true).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to mark sync_to_bench: %v", err)})
		return
	}

	res, syncErr := services.SyncManagedRepoIDsToBench(c.Request.Context(), req.RepoIDs, extractCallerBearerToken(c))
	var syncWarning string
	if syncErr != nil {
		syncWarning = fmt.Sprintf("已标记纳管，但推送 CodeBench 失败: %v", syncErr)
	}

	commonAudit.SetAuditContext(c, "managed_repo", "onboard", models.AuditLevelP1,
		fmt.Sprintf("纳管 %d 个被管代码仓至 CodeBench", len(req.RepoIDs)),
		"managed_repository", fmt.Sprintf("batch=%d", len(req.RepoIDs)), "纳管至 CodeBench",
		nil, map[string]interface{}{"repo_ids": req.RepoIDs, "sync_results": res})

	c.JSON(http.StatusOK, gin.H{
		"onboarded_count": len(req.RepoIDs),
		"sync_results":    res,
		"sync_warning":    syncWarning,
	})
}

// OffboardManagedReposFromBench 取消纳管并通知 code-bench 执行软停用。
func OffboardManagedReposFromBench(c *gin.Context) {
	var req struct {
		RepoIDs []uint `json:"repo_ids" binding:"required"`
		Reason  string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.RepoIDs) == 0 || len(req.RepoIDs) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "repo_ids 数量必须在 1 到 200 之间"})
		return
	}

	if err := database.DB.Model(&models.ManagedRepository{}).
		Where("id IN ?", req.RepoIDs).
		Updates(map[string]interface{}{
			"sync_to_bench":     false,
			"bench_sync_status": "",
			"bench_sync_error":  "",
			"bench_synced_at":   nil,
		}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to update sync_to_bench: %v", err)})
		return
	}

	projectIDs := make([]string, 0, len(req.RepoIDs))
	for _, id := range req.RepoIDs {
		projectIDs = append(projectIDs, strconv.FormatUint(uint64(id), 10))
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "在被管代码仓大盘取消纳管"
	}

	deactRes, deactErr := services.DeactivateManagedRepoProjectIDsInBench(c.Request.Context(), projectIDs, reason, extractCallerBearerToken(c))
	var syncWarning string
	if deactErr != nil {
		syncWarning = fmt.Sprintf("本地已取消纳管，但通知 CodeBench 停用失败: %v", deactErr)
	}

	commonAudit.SetAuditContext(c, "managed_repo", "offboard", models.AuditLevelP1,
		fmt.Sprintf("取消纳管 %d 个被管代码仓", len(req.RepoIDs)),
		"managed_repository", fmt.Sprintf("batch=%d", len(req.RepoIDs)), "取消纳管",
		nil, map[string]interface{}{"repo_ids": req.RepoIDs, "deactivate_results": deactRes})

	c.JSON(http.StatusOK, gin.H{
		"offboarded_count":   len(req.RepoIDs),
		"deactivate_results": deactRes,
		"sync_warning":       syncWarning,
	})
}

// RetrySyncManagedRepoToBench 对同步失败的已纳管代码仓执行幂等重试同步。
func RetrySyncManagedRepoToBench(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository ID"})
		return
	}

	var repo models.ManagedRepository
	if err := database.DB.First(&repo, uint(id)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Managed repository not found"})
		return
	}
	if !repo.SyncToBench {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该仓库尚未开启同步纳管至 CodeBench"})
		return
	}

	res, syncErr := services.SyncManagedRepoIDsToBench(c.Request.Context(), []uint{repo.ID}, extractCallerBearerToken(c))
	if syncErr != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("同步 CodeBench 失败: %v", syncErr)})
		return
	}
	if len(res) > 0 && res[0].Action != "created" && res[0].Action != "updated" {
		c.JSON(http.StatusBadGateway, gin.H{
			"error":        fmt.Sprintf("同步 CodeBench 冲突/失败 (%s): %s", res[0].Action, res[0].Error),
			"sync_results": res,
		})
		return
	}

	var updated models.ManagedRepository
	if err := database.DB.Preload("ManagedGroup").Preload("Owner").Preload("Department").Preload("Subsystem").Preload("Subsystem.Parent").First(&updated, repo.ID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload repository"})
		return
	}

	commonAudit.SetAuditContext(c, "managed_repo", "retry_sync", models.AuditLevelP1,
		fmt.Sprintf("重试同步代码仓至 CodeBench: %s (ID: %d)", updated.Name, updated.ID),
		"managed_repository", strconv.FormatUint(uint64(updated.ID), 10), updated.Name,
		nil, updated)

	c.JSON(http.StatusOK, gin.H{
		"repo":         updated,
		"sync_results": res,
	})
}

// ManagedRepoArchModuleVO 表示挂载在代码仓下的架构模块轻量信息。
type ManagedRepoArchModuleVO struct {
	ID           uint   `json:"id"`
	Identifier   string `json:"identifier"`
	NameCn       string `json:"name_cn"`
	NameEn       string `json:"name_en"`
	Type         string `json:"type"`
	FDCode       string `json:"fd_code,omitempty"`
	Subdirectory string `json:"subdirectory,omitempty"`
	BuildDir     string `json:"build_dir,omitempty"`
	FullPath     string `json:"full_path"`
}

// ManagedRepoBenchBriefVO 表示只读映射的 CodeBench 代码仓摘要。
type ManagedRepoBenchBriefVO struct {
	ID               uint   `json:"id"`
	Name             string `json:"name"`
	ProjectID        string `json:"project_id"`
	OwnerID          uint   `json:"owner_id"`
	DepartmentID     *uint  `json:"department_id,omitempty"`
	SubsystemID      *uint  `json:"subsystem_id,omitempty"`
	ServiceGroup     string `json:"service_group"`
	IsActive         bool   `json:"is_active"`
	IsArchived       bool   `json:"is_archived"`
	SourceType       string `json:"source_type"`
	ManagedGroupPath string `json:"managed_group_path"`
}

// ManagedRepoLinkageItemVO 表示单个被管仓的三端关联汇总视图。
type ManagedRepoLinkageItemVO struct {
	BenchRepo     *ManagedRepoBenchBriefVO  `json:"bench_repo"`
	MatchType     string                    `json:"match_type"` // "project_id" | "url_path" | "none"
	MetadataDrift bool                      `json:"metadata_drift"`
	ArchModules   []ManagedRepoArchModuleVO `json:"arch_modules"`
}

// ManagedRepoLinkageStatsVO 汇总大盘顶部的覆盖率与异常指标。
type ManagedRepoLinkageStatsVO struct {
	Total               int `json:"total"`
	SyncedToBench       int `json:"synced_to_bench"`
	LinkedBench         int `json:"linked_bench"`
	UnlinkedBench       int `json:"unlinked_bench"`
	LinkedArch          int `json:"linked_arch"`
	UnlinkedArch        int `json:"unlinked_arch"`
	SyncFailed          int `json:"sync_failed"`
	ArchivedStillActive int `json:"archived_still_active"`
}

// GetManagedReposLinkageSummary 批量只读聚合被管代码仓在 CodeBench 台账与四级架构树中的关联状态（零 N+1）。
func GetManagedReposLinkageSummary(c *gin.Context) {
	query := database.DB.Model(&models.ManagedRepository{})

	repoIDsParam := strings.TrimSpace(c.Query("repo_ids"))
	groupIDParam := strings.TrimSpace(c.Query("group_id"))
	includeHidden := c.Query("include_hidden") == "true"

	if repoIDsParam != "" {
		parts := strings.Split(repoIDsParam, ",")
		ids := make([]uint, 0, len(parts))
		for _, p := range parts {
			if id, err := strconv.ParseUint(strings.TrimSpace(p), 10, 64); err == nil && id > 0 {
				ids = append(ids, uint(id))
			}
		}
		if len(ids) == 0 {
			c.JSON(http.StatusOK, gin.H{
				"items": map[string]ManagedRepoLinkageItemVO{},
				"stats": ManagedRepoLinkageStatsVO{},
			})
			return
		}
		query = query.Where("id IN ?", ids)
	} else {
		if groupIDParam != "" {
			if gid, err := strconv.ParseUint(groupIDParam, 10, 64); err == nil && gid > 0 {
				query = query.Where("managed_group_id = ?", uint(gid))
			}
		}
		if !includeHidden {
			query = query.Where("is_hidden = ?", false)
		}
	}

	var managedRepos []models.ManagedRepository
	if err := query.Find(&managedRepos).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query managed repositories"})
		return
	}

	byProjectID := make(map[string]models.Repository)
	byNormPath := make(map[string]models.Repository)
	if database.DB.Migrator().HasTable(&models.Repository{}) && len(managedRepos) > 0 {
		var benchRepos []models.Repository
		if err := database.DB.Select(
			"id, name, project_id, url, http_url, owner_id, department_id, subsystem_id, service_group, is_active, is_archived, source_type, managed_group_path",
		).Find(&benchRepos).Error; err == nil {
			for _, br := range benchRepos {
				if pid := strings.TrimSpace(br.ProjectID); pid != "" {
					byProjectID[pid] = br
				}
				if p := utils.ExtractRepoPath(br.URL); p != "" {
					if _, exists := byNormPath[p]; !exists {
						byNormPath[p] = br
					}
				}
				if p := utils.ExtractRepoPath(br.HTTPURL); p != "" {
					if _, exists := byNormPath[p]; !exists {
						byNormPath[p] = br
					}
				}
			}
		}
	}

	archByRepoID := make(map[uint][]ManagedRepoArchModuleVO)
	if database.DB.Migrator().HasTable(&models.Subsystem{}) && len(managedRepos) > 0 {
		var allNodes []models.Subsystem
		if err := database.DB.Select("id, identifier, name_cn, name_en, type, parent_id, repo_id, fd_code, subdirectory, build_dir").Find(&allNodes).Error; err == nil {
			nodeMap := make(map[uint]models.Subsystem, len(allNodes))
			for _, n := range allNodes {
				nodeMap[n.ID] = n
			}
			buildFullPath := func(startID uint) string {
				parts := make([]string, 0, 4)
				visited := make(map[uint]bool, 8)
				curr := startID
				for curr > 0 && !visited[curr] {
					visited[curr] = true
					node, ok := nodeMap[curr]
					if !ok {
						break
					}
					label := node.NameCn
					if label == "" {
						label = node.NameEn
					}
					if label == "" {
						label = node.Identifier
					}
					parts = append(parts, label)
					if node.ParentID == nil {
						break
					}
					curr = *node.ParentID
				}
				for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
					parts[i], parts[j] = parts[j], parts[i]
				}
				return strings.Join(parts, " / ")
			}

			for _, n := range allNodes {
				if n.RepoID == nil || *n.RepoID == 0 {
					continue
				}
				archByRepoID[*n.RepoID] = append(archByRepoID[*n.RepoID], ManagedRepoArchModuleVO{
					ID:           n.ID,
					Identifier:   n.Identifier,
					NameCn:       n.NameCn,
					NameEn:       n.NameEn,
					Type:         n.Type,
					FDCode:       n.FDCode,
					Subdirectory: n.Subdirectory,
					BuildDir:     n.BuildDir,
					FullPath:     buildFullPath(n.ID),
				})
			}
		}
	}

	items := make(map[string]ManagedRepoLinkageItemVO, len(managedRepos))
	var stats ManagedRepoLinkageStatsVO

	for _, m := range managedRepos {
		stats.Total++
		if m.SyncToBench {
			stats.SyncedToBench++
		}
		if m.BenchSyncStatus == "failed" {
			stats.SyncFailed++
		}

		pid := strconv.FormatUint(uint64(m.ID), 10)
		var matched *models.Repository
		matchType := "none"

		if br, ok := byProjectID[pid]; ok {
			matched = &br
			matchType = "project_id"
		} else {
			for _, candidateURL := range []string{m.SSHURL, m.HTTPURL} {
				if norm := utils.ExtractRepoPath(candidateURL); norm != "" {
					if br, ok := byNormPath[norm]; ok {
						matched = &br
						matchType = "url_path"
						break
					}
				}
			}
		}

		item := ManagedRepoLinkageItemVO{
			MatchType:   matchType,
			ArchModules: []ManagedRepoArchModuleVO{},
		}

		if matched != nil {
			stats.LinkedBench++
			item.BenchRepo = &ManagedRepoBenchBriefVO{
				ID:               matched.ID,
				Name:             matched.Name,
				ProjectID:        matched.ProjectID,
				OwnerID:          matched.OwnerID,
				DepartmentID:     matched.DepartmentID,
				SubsystemID:      matched.SubsystemID,
				ServiceGroup:     matched.ServiceGroup,
				IsActive:         matched.IsActive,
				IsArchived:       matched.IsArchived,
				SourceType:       matched.SourceType,
				ManagedGroupPath: matched.ManagedGroupPath,
			}
			item.MetadataDrift = !uintPtrEqual(m.SubsystemID, matched.SubsystemID) ||
				!uintPtrEqual(m.DepartmentID, matched.DepartmentID) ||
				(m.OwnerID > 0 && matched.OwnerID != m.OwnerID) ||
				(m.IsArchived != matched.IsArchived) ||
				(m.Name != matched.Name)

			if mods := archByRepoID[matched.ID]; len(mods) > 0 {
				item.ArchModules = mods
			}
			if m.IsArchived && matched.IsActive {
				stats.ArchivedStillActive++
			}
		} else {
			stats.UnlinkedBench++
		}

		if len(item.ArchModules) > 0 {
			stats.LinkedArch++
		} else {
			stats.UnlinkedArch++
		}

		items[pid] = item
	}

	c.JSON(http.StatusOK, gin.H{
		"items": items,
		"stats": stats,
	})
}
