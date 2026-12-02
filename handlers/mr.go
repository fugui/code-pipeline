package handlers

import (
	"code-pipeline/database"
	"code-pipeline/models"
	"code-pipeline/services"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// GetMrEvents 获取合并请求推送事件列表（支持分页及多字段筛选）
func GetMrEvents(c *gin.Context) {
	pageStr := c.DefaultQuery("page", "1")
	pageSizeStr := c.DefaultQuery("pageSize", "15")
	repoFilter := c.Query("repo")
	authorFilter := c.Query("author")

	page := 1
	if parsedPage, err := strconv.Atoi(pageStr); err == nil && parsedPage >= 1 {
		page = parsedPage
	}
	pageSize := 15
	if parsedSize, err := strconv.Atoi(pageSizeStr); err == nil && parsedSize >= 1 && parsedSize <= 100 {
		pageSize = parsedSize
	}

	query := database.DB.Model(&models.MrEvent{})

	if repoFilter != "" {
		query = query.Where("repo_name LIKE ?", "%"+repoFilter+"%")
	}
	if authorFilter != "" {
		query = query.Where("author LIKE ?", "%"+authorFilter+"%")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count events"})
		return
	}

	var events []models.MrEvent
	offset := (page - 1) * pageSize
	if err := query.Order("id desc").Offset(offset).Limit(pageSize).Find(&events).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch events"})
		return
	}

	totalPages := int((total + int64(pageSize) - 1) / int64(pageSize))
	if totalPages < 1 {
		totalPages = 1
	}

	c.JSON(http.StatusOK, gin.H{
		"items":      events,
		"total":      total,
		"page":       page,
		"pageSize":   pageSize,
		"totalPages": totalPages,
	})
}

// GetMrEventDetail 获取单条合并请求推送详情
func GetMrEventDetail(c *gin.Context) {
	id := c.Param("id")
	var event models.MrEvent
	if err := database.DB.First(&event, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Event not found"})
		return
	}
	c.JSON(http.StatusOK, event)
}

// GetMrListFromGit 从托管平台实时获取合并请求列表并聚合返回
func GetMrListFromGit(c *gin.Context) {
	repoIDStr := c.Query("repo_id")
	headers := prepareRequestHeaders(c)

	var targetRepos []models.Repository

	if repoIDStr != "" {
		repoID, err := strconv.ParseUint(repoIDStr, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repo_id"})
			return
		}
		var repo models.Repository
		if err := database.DB.Where("id = ? AND is_active = ?", repoID, true).First(&repo).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Repository not found or inactive"})
			return
		}
		if repo.ProjectID == "" {
			c.JSON(http.StatusOK, []interface{}{})
			return
		}
		targetRepos = append(targetRepos, repo)
	} else {
		// 查询所有有效仓库
		if err := database.DB.Where("is_active = ?", true).Find(&targetRepos).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch repositories"})
			return
		}
	}

	// 使用信号量池有界并发查询各仓库最新的 MR（默认上限 10）
	allMRs := services.FetchReposMRsConcurrently(
		c.Request.Context(),
		targetRepos,
		headers,
		services.DefaultCodeHubClient(),
		services.DefaultMRMaxConcurrency,
	)

	c.JSON(http.StatusOK, allMRs)
}
