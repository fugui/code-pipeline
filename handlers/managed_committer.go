package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	commonAuth "code-common/backend/auth"
	depttree "code-common/backend/depttree"
	"code-pipeline/database"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

// changeLogEntry 记录单次任免操作，存入 ManagedCommitter.ChangeLog JSON 数组
type changeLogEntry struct {
	Action     string `json:"action"`                // appoint / dismiss
	Source     string `json:"source"`                // manual / star_sync
	OperatedAt string `json:"operated_at"`           // 操作时间 (RFC3339)
	OperatorID *uint  `json:"operator_id,omitempty"` // 操作人用户 ID
	Note       string `json:"note,omitempty"`        // 备注
}

// appendChangeLog 向 committer 的 ChangeLog JSON 追加一条记录
func appendChangeLog(committer *models.ManagedCommitter, entry changeLogEntry) {
	var entries []changeLogEntry
	if len(committer.ChangeLog) > 0 {
		_ = json.Unmarshal(committer.ChangeLog, &entries)
	}
	entries = append(entries, entry)
	raw, _ := json.Marshal(entries)
	committer.ChangeLog = datatypes.JSON(raw)
}

// requireSuperAdmin 校验当前用户是否为超级管理员，非超级管理员返回 403
func requireSuperAdmin(c *gin.Context) bool {
	uc := commonAuth.GetUserContext(c)
	for _, r := range uc.Roles {
		if r == commonAuth.RoleSuperAdmin {
			return true
		}
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "仅超级管理员可执行此操作"})
	return false
}

// GetCommitters 分页查询 Committer 列表
func GetCommitters(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "25"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 25
	}

	query := database.DB.Model(&models.ManagedCommitter{})

	q := strings.TrimSpace(c.Query("q"))
	if q != "" {
		searchPattern := "%" + q + "%"
		query = query.Where("account ILIKE ? OR role ILIKE ?", searchPattern, searchPattern)
	}

	status := strings.TrimSpace(c.Query("status"))
	if status != "" {
		query = query.Where("status = ?", status)
	}

	if pt := strings.TrimSpace(c.Query("position_type")); pt != "" {
		query = query.Where("position_type = ?", pt)
	}

	needUsersJoin := false
	needDeptsJoin := false

	if deptIDStr := strings.TrimSpace(c.Query("department_id")); deptIDStr != "" {
		if deptIDStr == "0" || strings.EqualFold(deptIDStr, "unassigned") {
			needUsersJoin = true
			query = query.Where("users.department_id IS NULL")
		} else if deptID, err := strconv.Atoi(deptIDStr); err == nil && deptID > 0 {
			needUsersJoin = true
			if subtreeIDs, err := depttree.ResolveSubtreeIDs(database.DB, uint(deptID)); err == nil && len(subtreeIDs) > 0 {
				query = query.Where("users.department_id IN ?", subtreeIDs)
			} else {
				query = query.Where("users.department_id = ?", deptID)
			}
		}
	}

	// 排序参数 (默认按任命时间倒序)
	sortField := strings.TrimSpace(c.DefaultQuery("sort", "appointed_at"))
	sortOrder := strings.TrimSpace(c.DefaultQuery("order", "desc"))
	if sortOrder != "asc" {
		sortOrder = "desc"
	}
	var sortColumn string
	switch sortField {
	case "role":
		sortColumn = "managed_committers.role"
	case "status":
		sortColumn = "managed_committers.status"
	case "department":
		needUsersJoin = true
		needDeptsJoin = true
		sortColumn = "COALESCE(NULLIF(departments.dept_path, ''), departments.name)"
	default:
		sortColumn = "managed_committers.appointed_at"
	}

	if needUsersJoin {
		query = query.Joins("LEFT JOIN users ON users.id = managed_committers.user_id")
	}
	if needDeptsJoin {
		query = query.Joins("LEFT JOIN departments ON departments.id = users.department_id")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取 Committer 总数失败"})
		return
	}

	var committers []models.ManagedCommitter
	offset := (page - 1) * pageSize
	if err := query.Preload("User").Preload("User.Department").
		Order(sortColumn + " " + sortOrder).
		Offset(offset).
		Limit(pageSize).
		Find(&committers).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询 Committer 列表失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"items":     committers,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetCommitterFilterOptions 返回 Committer 列表筛选项 (岗位类型、关联部门)
func GetCommitterFilterOptions(c *gin.Context) {
	// 岗位类型
	var positionTypes []string
	_ = database.DB.Model(&models.ManagedCommitter{}).
		Where("position_type != ''").
		Distinct("position_type").
		Order("position_type ASC").
		Pluck("position_type", &positionTypes).Error

	// 关联部门树（返回完整树层级便于前端树形选择器完整展示层级）
	type DeptOption struct {
		ID       uint   `json:"id"`
		Name     string `json:"name"`
		ParentID *uint  `json:"parent_id,omitempty"`
		Level    int    `json:"level"`
		IDPath   string `json:"id_path,omitempty"`
		DeptPath string `json:"dept_path,omitempty"`
	}
	var departments []DeptOption
	_ = database.DB.Table("departments").
		Select("id, name, parent_id, level, id_path, dept_path").
		Order("level ASC, id ASC").
		Scan(&departments).Error

	c.JSON(http.StatusOK, gin.H{
		"position_types": positionTypes,
		"departments":    departments,
	})
}

// GetCommitter 获取单个 Committer 详情
func GetCommitter(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	var committer models.ManagedCommitter
	if err := database.DB.Preload("User").Preload("User.Department").First(&committer, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Committer 不存在"})
		return
	}

	c.JSON(http.StatusOK, committer)
}

// CreateCommitter 手动任命 Committer
func CreateCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	var req struct {
		UserID       *uint  `json:"user_id"`
		Account      string `json:"account"`
		Role         string `json:"role"`
		PositionType string `json:"position_type"`
		Note         string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	account := strings.TrimSpace(req.Account)
	if account == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "account 不能为空"})
		return
	}

	// 检查是否已存在同 account 的记录
	var existing models.ManagedCommitter
	if err := database.DB.Where("account = ?", account).First(&existing).Error; err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "该 account 的 Committer 已存在"})
		return
	}

	uc := commonAuth.GetUserContext(c)
	now := time.Now()
	committer := models.ManagedCommitter{
		UserID:       req.UserID,
		Account:      account,
		AppointedAt:  now,
		Status:       "active",
		Role:         req.Role,
		PositionType: req.PositionType,
	}

	entry := changeLogEntry{
		Action:     "appoint",
		Source:     "manual",
		OperatedAt: now.Format(time.RFC3339),
		OperatorID: &uc.UserID,
		Note:       req.Note,
	}
	appendChangeLog(&committer, entry)

	if err := database.DB.Create(&committer).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建 Committer 失败"})
		return
	}

	services.RefreshCommitterCache()
	c.JSON(http.StatusCreated, committer)
}

// UpdateCommitter 更新 Committer 信息
func UpdateCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	var committer models.ManagedCommitter
	if err := database.DB.First(&committer, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Committer 不存在"})
		return
	}

	var req struct {
		UserID       *uint   `json:"user_id"`
		Role         *string `json:"role"`
		PositionType *string `json:"position_type"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}

	if req.UserID != nil {
		committer.UserID = req.UserID
	}
	if req.Role != nil {
		committer.Role = *req.Role
	}
	if req.PositionType != nil {
		committer.PositionType = *req.PositionType
	}

	if err := database.DB.Save(&committer).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新 Committer 失败"})
		return
	}

	c.JSON(http.StatusOK, committer)
}

// DeleteCommitter 删除 Committer 记录
func DeleteCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	result := database.DB.Delete(&models.ManagedCommitter{}, id)
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除 Committer 失败"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Committer 不存在"})
		return
	}

	services.RefreshCommitterCache()
	c.JSON(http.StatusOK, gin.H{"message": "删除成功"})
}

// DismissCommitter 免职 (status → deactive)
func DismissCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	var committer models.ManagedCommitter
	if err := database.DB.First(&committer, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Committer 不存在"})
		return
	}

	if committer.Status == "deactive" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该 Committer 已处于免职状态"})
		return
	}

	now := time.Now()
	committer.Status = "deactive"
	committer.DismissedAt = &now

	uc := commonAuth.GetUserContext(c)
	appendChangeLog(&committer, changeLogEntry{
		Action:     "dismiss",
		Source:     "manual",
		OperatedAt: now.Format(time.RFC3339),
		OperatorID: &uc.UserID,
	})

	if err := database.DB.Save(&committer).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "免职操作失败"})
		return
	}

	services.RefreshCommitterCache()
	c.JSON(http.StatusOK, committer)
}

// ReactivateCommitter 重新任命 (status → active)
func ReactivateCommitter(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return
	}

	var committer models.ManagedCommitter
	if err := database.DB.First(&committer, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Committer 不存在"})
		return
	}

	if committer.Status == "active" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该 Committer 已处于在任状态"})
		return
	}

	now := time.Now()
	committer.Status = "active"
	committer.AppointedAt = now
	committer.DismissedAt = nil

	uc := commonAuth.GetUserContext(c)
	appendChangeLog(&committer, changeLogEntry{
		Action:     "appoint",
		Source:     "manual",
		OperatedAt: now.Format(time.RFC3339),
		OperatorID: &uc.UserID,
	})

	if err := database.DB.Save(&committer).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "复任操作失败"})
		return
	}

	services.RefreshCommitterCache()
	c.JSON(http.StatusOK, committer)
}

// GetMergeGateLogs 分页查询门禁拦截记录
func GetMergeGateLogs(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "25"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 25
	}

	query := database.DB.Model(&models.MergeGateLog{})

	if username := strings.TrimSpace(c.Query("username")); username != "" {
		query = query.Where("username = ?", username)
	}
	if passed := strings.TrimSpace(c.Query("passed")); passed != "" {
		if passed == "true" {
			query = query.Where("passed = ?", true)
		} else if passed == "false" {
			query = query.Where("passed = ?", false)
		}
	}
	if pidStr := c.Query("project_id"); pidStr != "" {
		if pid, err := strconv.Atoi(pidStr); err == nil {
			query = query.Where("project_id = ?", pid)
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取门禁日志总数失败"})
		return
	}

	var logs []models.MergeGateLog
	offset := (page - 1) * pageSize
	if err := query.Order("id DESC").
		Offset(offset).
		Limit(pageSize).
		Find(&logs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询门禁日志失败"})
		return
	}

	// 批量查询关联的仓库信息 (project_id → ManagedRepository)
	projectIDSet := make(map[int]bool)
	for _, l := range logs {
		projectIDSet[l.ProjectID] = true
	}
	projectIDs := make([]uint, 0, len(projectIDSet))
	for pid := range projectIDSet {
		projectIDs = append(projectIDs, uint(pid))
	}
	repoMap := make(map[uint]models.ManagedRepository)
	if len(projectIDs) > 0 {
		var repos []models.ManagedRepository
		if err := database.DB.Where("id IN ?", projectIDs).Find(&repos).Error; err == nil {
			for _, r := range repos {
				repoMap[r.ID] = r
			}
		}
	}

	// 批量查询关联的用户信息 (username → ManagedCommitter.account → User)
	usernameSet := make(map[string]bool)
	for _, l := range logs {
		if l.Username != "" {
			usernameSet[l.Username] = true
		}
	}
	usernames := make([]string, 0, len(usernameSet))
	for u := range usernameSet {
		usernames = append(usernames, u)
	}
	type committerWithUser struct {
		Account    string
		UserID     *uint
		UserName   string
		EmployeeID string
	}
	committerMap := make(map[string]committerWithUser)
	if len(usernames) > 0 {
		var committers []models.ManagedCommitter
		if err := database.DB.Where("account IN ?", usernames).Find(&committers).Error; err == nil {
			userIDSet := make(map[uint]bool)
			for _, cm := range committers {
				if cm.UserID != nil {
					userIDSet[*cm.UserID] = true
				}
			}
			userIDs := make([]uint, 0, len(userIDSet))
			for uid := range userIDSet {
				userIDs = append(userIDs, uid)
			}
			userMap := make(map[uint]models.User)
			if len(userIDs) > 0 {
				var users []models.User
				if err := database.DB.Where("id IN ?", userIDs).Find(&users).Error; err == nil {
					for _, u := range users {
						userMap[u.ID] = u
					}
				}
			}
			for _, cm := range committers {
				cw := committerWithUser{Account: cm.Account}
				if cm.UserID != nil {
					cw.UserID = cm.UserID
					if u, ok := userMap[*cm.UserID]; ok {
						cw.UserName = u.Name
						cw.EmployeeID = u.EmployeeID
					}
				}
				committerMap[cm.Account] = cw
			}
		}
	}

	// 组装富化响应
	type GateLogItem struct {
		models.MergeGateLog
		RepoName   string `json:"repo_name,omitempty"`
		RepoURL    string `json:"repo_url,omitempty"`
		UserName   string `json:"user_name,omitempty"`
		EmployeeID string `json:"employee_id,omitempty"`
	}
	items := make([]GateLogItem, 0, len(logs))
	for _, l := range logs {
		item := GateLogItem{MergeGateLog: l}
		if repo, ok := repoMap[uint(l.ProjectID)]; ok {
			item.RepoName = repo.Name
			item.RepoURL = repo.HTTPURL
		}
		if cw, ok := committerMap[l.Username]; ok {
			item.UserName = cw.UserName
			item.EmployeeID = cw.EmployeeID
		}
		items = append(items, item)
	}

	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// ClearMergeGateLogs 清理指定天数之前的门禁拦截日志
// DELETE /api/managed-repos/merge-gate-logs?days=30
func ClearMergeGateLogs(c *gin.Context) {
	daysStr := c.Query("days")
	days, err := strconv.Atoi(daysStr)
	if err != nil || days <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "必须指定保留天数 days (且 days > 0)"})
		return
	}

	cutoffTime := time.Now().AddDate(0, 0, -days)

	result := database.DB.Where("created_at < ?", cutoffTime).Delete(&models.MergeGateLog{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "清理门禁日志失败: " + result.Error.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"deleted": result.RowsAffected,
		"message": fmt.Sprintf("成功清理 %d 天前的门禁拦截日志，共删除 %d 条", days, result.RowsAffected),
	})
}
