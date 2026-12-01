package handlers

import (
	commonAudit "code-common/backend/audit"
	"code-pipeline/database"
	"code-pipeline/models"
	"code-pipeline/services"
	"code-pipeline/utils"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// PipelineRequest 流水线输入结构体
type PipelineRequest struct {
	PipelineID  string `json:"pipeline_id" binding:"required"`
	Name        string `json:"name" binding:"required"`
	Type        string `json:"type" binding:"required"`
	GroupID     *uint  `json:"group_id"`
	Status      string `json:"status"`
	GroupName   string `json:"group_name"`
	Description string `json:"description"`
	ServiceID   string `json:"service_id"`
	WorkspaceID string `json:"workspace_id"`
	OwnerID     string `json:"owner_id"`
	OwnerName   string `json:"owner_name"`
	ServiceName string `json:"service_name"`
}

// ExecutionSchemeRequest 执行方案输入结构体 (支持 group_id 自动调度与 pipeline_id 物理指定)
type ExecutionSchemeRequest struct {
	GroupID          *uint  `json:"group_id"`    // 推荐：指定流水线组 ID 自动负载均衡调度
	PipelineID       *uint  `json:"pipeline_id"` // 兼容模式：直接指定特定物理流水线 ID
	RepositoryID     *uint  `json:"repository_id" binding:"required"`
	Name             string `json:"name" binding:"required"`
	Branchs          string `json:"branchs" binding:"required"`
	Languages        string `json:"languages"` // 英文逗号分隔字符串
	MRTrigger        *bool  `json:"mr_trigger"`
	DailyBuild       *bool  `json:"daily_build"`
	DailyBuildTime   string `json:"daily_build_time"`
	CustomAttributes string `json:"custom_attributes"`
}

// GetPipelines 获取流水线列表
func GetPipelines(c *gin.Context) {
	var pipelines []models.Pipeline
	query := database.DB.Model(&models.Pipeline{}).Preload("Group")

	search := c.Query("search")
	if search != "" {
		query = query.Where("name LIKE ? OR pipeline_id LIKE ? OR group_name LIKE ?", "%"+search+"%", "%"+search+"%", "%"+search+"%")
	}

	groupIDStr := c.Query("group_id")
	if groupIDStr != "" {
		if gID, err := strconv.ParseUint(groupIDStr, 10, 32); err == nil {
			query = query.Where("group_id = ?", uint(gID))
		}
	}

	if err := query.Find(&pipelines).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch pipelines"})
		return
	}

	template := models.AppConfig.PipelineSystem.PipelineLinkTemplate
	if template != "" {
		for i := range pipelines {
			pipelines[i].WebURL = generateWebURL(&pipelines[i], template)
		}
	}

	c.JSON(http.StatusOK, pipelines)
}

// CreatePipeline 创建流水线
func CreatePipeline(c *gin.Context) {
	var req PipelineRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = "active"
	}

	pipeline := models.Pipeline{
		PipelineID:  req.PipelineID,
		Name:        req.Name,
		Type:        req.Type,
		GroupID:     req.GroupID,
		Status:      status,
		GroupName:   req.GroupName,
		Description: req.Description,
		ServiceID:   req.ServiceID,
		WorkspaceID: req.WorkspaceID,
		OwnerID:     req.OwnerID,
		OwnerName:   req.OwnerName,
		ServiceName: req.ServiceName,
	}

	if err := database.DB.Create(&pipeline).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create pipeline. Pipeline ID might already exist."})
		return
	}

	template := models.AppConfig.PipelineSystem.PipelineLinkTemplate
	if template != "" {
		pipeline.WebURL = generateWebURL(&pipeline, template)
	}

	commonAudit.SetAuditContext(c, "pipeline", "create", models.AuditLevelP1,
		fmt.Sprintf("创建了流水线配置: %s (%s)", pipeline.Name, pipeline.PipelineID),
		"pipeline", fmt.Sprintf("%d", pipeline.ID), pipeline.Name,
		nil, pipeline)

	c.JSON(http.StatusCreated, pipeline)
}

// UpdatePipeline 修改流水线
func UpdatePipeline(c *gin.Context) {
	id := c.Param("id")
	var pipeline models.Pipeline
	if err := database.DB.First(&pipeline, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Pipeline not found"})
		return
	}

	oldPipeline := pipeline

	var req PipelineRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	pipeline.PipelineID = req.PipelineID
	pipeline.Name = req.Name
	pipeline.Type = req.Type
	if req.GroupID != nil {
		pipeline.GroupID = req.GroupID
	}
	if req.Status != "" {
		pipeline.Status = req.Status
	}
	pipeline.GroupName = req.GroupName
	pipeline.Description = req.Description
	pipeline.ServiceID = req.ServiceID
	pipeline.WorkspaceID = req.WorkspaceID
	pipeline.OwnerID = req.OwnerID
	pipeline.OwnerName = req.OwnerName
	pipeline.ServiceName = req.ServiceName

	if err := database.DB.Save(&pipeline).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update pipeline"})
		return
	}

	template := models.AppConfig.PipelineSystem.PipelineLinkTemplate
	if template != "" {
		pipeline.WebURL = generateWebURL(&pipeline, template)
	}

	commonAudit.SetAuditContext(c, "pipeline", "update", models.AuditLevelP1,
		fmt.Sprintf("修改了流水线配置: %s (%s)", pipeline.Name, pipeline.PipelineID),
		"pipeline", fmt.Sprintf("%d", pipeline.ID), pipeline.Name,
		oldPipeline, pipeline)

	c.JSON(http.StatusOK, pipeline)
}

// DeletePipeline 删除流水线及关联的执行方案
func DeletePipeline(c *gin.Context) {
	id := c.Param("id")
	var pipeline models.Pipeline
	if err := database.DB.First(&pipeline, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Pipeline not found"})
		return
	}

	// 事务删除关联的执行方案
	tx := database.DB.Begin()
	var schemes []models.ExecutionScheme
	if err := tx.Where("pipeline_id = ?", pipeline.ID).Find(&schemes).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query associated execution schemes"})
		return
	}

	headers := prepareRequestHeaders(c)
	// 同步从三方系统删除方案，若有失败则终止流程
	for _, scheme := range schemes {
		// 纯本地 scheme (所有三方 ID 均为空) 跳过远程 DELETE 网络调用
		if scheme.ExecutionSchemeID != "" || scheme.MRBindingID != "" || scheme.ExecutionPlanID != "" || scheme.CodeCheckerTaskID != "" {
			if err := services.SyncDeleteExecutionSchemeRemote(scheme, headers); err != nil {
				tx.Rollback()
				c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("下架关联执行方案[%s]失败: %v", scheme.Name, err)})
				return
			}
		}
	}

	// 远程下架全部成功后，在 tx 内统一批量删除 schemes 与 pipeline，保证事务原子性
	if err := tx.Where("pipeline_id = ?", pipeline.ID).Delete(&models.ExecutionScheme{}).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete associated execution schemes"})
		return
	}

	if err := tx.Delete(&pipeline).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete pipeline"})
		return
	}

	tx.Commit()

	commonAudit.SetAuditContext(c, "pipeline", "delete", models.AuditLevelP1,
		fmt.Sprintf("删除了流水线配置: %s (%s)", pipeline.Name, pipeline.PipelineID),
		"pipeline", fmt.Sprintf("%d", pipeline.ID), pipeline.Name,
		pipeline, nil)

	c.JSON(http.StatusOK, gin.H{"message": "Pipeline and associated execution schemes deleted successfully"})
}

// GetExecutionSchemes 获取指定流水线的执行方案
func GetExecutionSchemes(c *gin.Context) {
	pipelineIDStr := c.Query("pipeline_id")
	repoIDStr := c.Query("repository_id")

	query := database.DB.Preload("Repository").Preload("PipelineInfo")

	if pipelineIDStr != "" {
		pipelineID, err := strconv.ParseUint(pipelineIDStr, 10, 32)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid pipeline_id"})
			return
		}
		query = query.Where("pipeline_id = ?", uint(pipelineID))
	}

	if repoIDStr != "" {
		repoID, err := strconv.ParseUint(repoIDStr, 10, 32)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repository_id"})
			return
		}
		query = query.Where("repository_id = ?", uint(repoID))
	}

	var schemes []models.ExecutionScheme
	if err := query.Find(&schemes).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch execution schemes"})
		return
	}

	template := models.AppConfig.PipelineSystem.PipelineLinkTemplate
	taskTemplate := models.AppConfig.PipelineSystem.LinkCheckerTaskURL
	for i := range schemes {
		if template != "" && schemes[i].PipelineInfo != nil {
			schemes[i].PipelineInfo.WebURL = generateWebURL(schemes[i].PipelineInfo, template)
		}
		if taskTemplate != "" {
			schemes[i].CodeCheckerTaskWebURL = generateTaskWebURL(schemes[i].CodeCheckerTaskID, taskTemplate)
		}
	}

	c.JSON(http.StatusOK, schemes)
}

// CreateExecutionScheme 创建执行方案，并同步到三方流水线系统
func CreateExecutionScheme(c *gin.Context) {
	var req ExecutionSchemeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.Printf("[CreateExecutionScheme] Bind JSON failed: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.RepositoryID == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "repository_id is required"})
		return
	}

	var pipeline *models.Pipeline

	// 1. 若显式指定了具体的物理流水线 (pipeline_id > 0)，优先直接绑定该节点 (支持精确覆盖组调度)
	if req.PipelineID != nil && *req.PipelineID > 0 {
		var p models.Pipeline
		if err := database.DB.Preload("Group").First(&p, *req.PipelineID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定关联的物理流水线不存在"})
			return
		}
		pipeline = &p
	} else if req.GroupID != nil && *req.GroupID > 0 {
		// 2. 若指定了流水线组 (group_id > 0)，从组内智能调度负载最低 (方案数最少) 的物理流水线
		selected, err := services.SelectPipelineInGroup(c.Request.Context(), database.DB, *req.GroupID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("流水线组调度失败: %v", err)})
			return
		}
		pipeline = selected
	} else {
		// 3. group_id 和 pipeline_id 至少需明确指定一个，不做任何隐式兜底
		c.JSON(http.StatusBadRequest, gin.H{"error": "创建执行方案必须指定流水线组 (group_id) 或具体物理流水线 (pipeline_id)"})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "执行方案名称 (name) 不能为空"})
		return
	}

	// 编程语言校验：新建需至少选择一种（与前端一致）
	langs := strings.Split(req.Languages, ",")
	var nonEmptyLangs []string
	for _, l := range langs {
		if t := strings.TrimSpace(l); t != "" {
			nonEmptyLangs = append(nonEmptyLangs, t)
		}
	}
	if len(nonEmptyLangs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请至少选择一种编程语言"})
		return
	}
	// 若存在未在 rule_sets 配置中的语言，仅记录告警（保留历史/跨环境兼容），不阻断创建
	if supported, err := services.GetSupportedLanguages(); err == nil {
		allowed := make(map[string]struct{}, len(supported.Langs))
		for _, l := range supported.Langs {
			allowed[strings.ToUpper(l)] = struct{}{}
		}
		for _, l := range nonEmptyLangs {
			if _, ok := allowed[strings.ToUpper(l)]; !ok {
				log.Printf("[CreateExecutionScheme] Language %q is not configured in rule_sets, no rule set will be applied for it", l)
			}
		}
	}

	scheme := models.ExecutionScheme{
		LocalPipelineID:  pipeline.ID,
		RepositoryID:     *req.RepositoryID,
		Name:             name,
		Branch:           req.Branchs,
		Languages:        req.Languages,
		CustomAttributes: req.CustomAttributes,
	}
	if req.MRTrigger != nil {
		scheme.MRTrigger = *req.MRTrigger
	} else {
		scheme.MRTrigger = true
	}
	if req.DailyBuild != nil {
		scheme.DailyBuild = *req.DailyBuild
	} else {
		scheme.DailyBuild = true
	}
	if req.DailyBuildTime != "" {
		scheme.DailyBuildTime = req.DailyBuildTime
	} else {
		scheme.DailyBuildTime = utils.GetRandomDailyBuildTime()
	}

	// 创建一个流水线执行方案， 需要多个步骤
	// 1. 创建一个代码检查执行任务
	// 2. 创建一个执行方案（关联到这个代码检查任务）
	// 3. 创建一个 MR 触发关联（MR触发关联到这个方案）

	headers := prepareRequestHeaders(c)
	// 同步去三方流水线系统创建
	extID, err := services.SyncCreateExecutionSchemeRemote(c.Request.Context(), pipeline.PipelineID, &scheme, headers)
	if err != nil {
		log.Printf("[Pipeline] Remote sync failed for CreateExecutionScheme: %v\n", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("同步到三方流水线系统失败: %v", err)})
		return
	}
	scheme.ExecutionSchemeID = extID

	if err := database.DB.Create(&scheme).Error; err != nil {
		log.Printf("[Pipeline] DB.Create failed for scheme %s: %v. Rolling back remote objects...", scheme.Name, err)
		// 同步阻塞调用远程回滚，避免异步 goroutine 导致与客户端重试产生竞态
		_ = services.SyncDeleteExecutionSchemeRemote(scheme, headers)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create execution scheme in local DB"})
		return
	}

	// 加载 repository 与 pipeline
	database.DB.Preload("Repository").Preload("PipelineInfo").First(&scheme, scheme.ID)

	taskTemplate := models.AppConfig.PipelineSystem.LinkCheckerTaskURL
	if taskTemplate != "" {
		scheme.CodeCheckerTaskWebURL = generateTaskWebURL(scheme.CodeCheckerTaskID, taskTemplate)
	}

	commonAudit.SetAuditContext(c, "pipeline", "create_scheme", models.AuditLevelP1,
		fmt.Sprintf("创建了流水线执行方案: %s (关联代码仓 ID: %d)", scheme.Name, scheme.RepositoryID),
		"execution_scheme", fmt.Sprintf("%d", scheme.ID), scheme.Name,
		nil, scheme)

	c.JSON(http.StatusCreated, scheme)
}

// UpdateExecutionScheme 更新执行方案（更新构建参数、触发参数等）
func UpdateExecutionScheme(c *gin.Context) {
	id := c.Param("id")
	var scheme models.ExecutionScheme
	if err := database.DB.First(&scheme, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Execution scheme not found"})
		return
	}

	oldBeforeScheme := scheme

	var req ExecutionSchemeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.Printf("[UpdateExecutionScheme] Bind JSON failed: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	oldName := scheme.Name
	oldBranch := scheme.Branch
	oldCustomAttrs := scheme.CustomAttributes
	oldLanguages := scheme.Languages
	oldMRTrigger := scheme.MRTrigger
	oldMRBindingID := scheme.MRBindingID
	oldDailyBuild := scheme.DailyBuild
	oldDailyBuildTime := scheme.DailyBuildTime
	oldExecutionPlanID := scheme.ExecutionPlanID

	nameChanged := req.Name != "" && strings.TrimSpace(req.Name) != oldName
	// 语言是否发生“实质变更”：忽略顺序与大小写差异，避免仅调换顺序触发不必要的三方同步
	languagesChanged := req.Languages != "" && services.CanonicalLanguages(req.Languages) != services.CanonicalLanguages(oldLanguages)

	// 禁止显式清空已有语言（原有语言非空时，请求不得置空）
	if strings.TrimSpace(req.Languages) == "" && strings.TrimSpace(oldLanguages) != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "至少需要选择一种编程语言，不能清空语言"})
		return
	}

	// 编程语言约束：只增不减（已选中的语言不允许移除）。
	// 该约束为硬性校验，任何调用方（含绕过前端直接调用 API）均无法缩容，
	// 从而避免缩减语言导致三方代码检查任务规则集被销毁。
	effectiveLanguages := oldLanguages
	if req.Languages != "" {
		effectiveLanguages = req.Languages
	}
	if removed := services.ValidateLanguageSubset(oldLanguages, effectiveLanguages); len(removed) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("已选中的编程语言不支持移除，请保留以下语言: %s", strings.Join(removed, ", ")),
		})
		return
	}

	updates := map[string]interface{}{
		"custom_attributes": req.CustomAttributes,
	}
	if req.Name != "" {
		newName := strings.TrimSpace(req.Name)
		updates["name"] = newName
		updates["execution_scheme_name"] = newName
	}
	if req.Branchs != "" {
		updates["branch"] = req.Branchs
	}
	if req.Languages != "" {
		updates["languages"] = req.Languages
	}
	if req.MRTrigger != nil {
		updates["mr_trigger"] = *req.MRTrigger
	}
	if req.DailyBuild != nil {
		updates["daily_build"] = *req.DailyBuild
	}
	if req.DailyBuildTime != "" {
		updates["daily_build_time"] = req.DailyBuildTime
	}

	// 解析仓库地址（用于三方同步）
	repoURL := ""
	if scheme.Repository != nil {
		repoURL = scheme.Repository.HTTPURL
		if repoURL == "" {
			repoURL = scheme.Repository.URL
		}
	}
	if repoURL == "" {
		var repo models.Repository
		if err := database.DB.First(&repo, scheme.RepositoryID).Error; err == nil {
			repoURL = repo.HTTPURL
			if repoURL == "" {
				repoURL = repo.URL
			}
		}
	}
	if repoURL != "" {
		repoURL = utils.SSHToHTTPS(repoURL)
	}

	headers := prepareRequestHeaders(c)

	// 编程语言变更采用“整体失败”语义：先完成三方检查任务与执行方案的同步，
	// 任一失败则直接返回错误且不落库（本地保持原状），避免本地与三方规则集漂移。
	languagesPreSynced := false
	if languagesChanged && repoURL != "" {
		pendingScheme := scheme
		pendingScheme.Languages = effectiveLanguages
		if req.Name != "" {
			pendingScheme.Name = strings.TrimSpace(req.Name)
		}
		if req.Branchs != "" {
			pendingScheme.Branch = req.Branchs
		}
		pendingScheme.CustomAttributes = req.CustomAttributes

		targetCheckerName := pendingScheme.CodeCheckerTaskName
		if targetCheckerName == "" {
			targetCheckerName = oldName
		}
		if targetCheckerName == "" {
			targetCheckerName = pendingScheme.Name
		}

		// 1. 先同步三方代码检查任务（规则集）
		usedTaskID, err := services.SyncUpdateCheckerTaskRemote(c.Request.Context(), pendingScheme.CodeCheckerTaskID, targetCheckerName, repoURL, pendingScheme.Branch, effectiveLanguages, headers)
		if err != nil {
			log.Printf("[UpdateExecutionScheme] Failed to sync remote CheckerTask for scheme %d: %v\n", scheme.ID, err)
			c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("同步三方代码检查任务失败，本次修改已取消: %v", err)})
			return
		}
		if usedTaskID != "" && usedTaskID != pendingScheme.CodeCheckerTaskID {
			// 远程任务被删除重建（或回退新建）后 ID 已变化，一并回写本地 DB 自愈缓存 ID
			pendingScheme.CodeCheckerTaskID = usedTaskID
			updates["code_checker_task_id"] = usedTaskID
			if pendingScheme.CodeCheckerTaskName == "" {
				updates["code_checker_task_name"] = targetCheckerName
			}
		}

		// 2. 再同步三方执行方案（构建参数 + 语言）
		if err := services.SyncUpdateExecutionSchemeRemote(c.Request.Context(), &pendingScheme, repoURL, headers); err != nil {
			log.Printf("[UpdateExecutionScheme] Failed to sync remote ExecutionScheme for scheme %d: %v\n", scheme.ID, err)
			c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("同步三方执行方案失败，本次修改已取消: %v", err)})
			return
		}
		languagesPreSynced = true
	}

	if err := database.DB.Model(&scheme).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update execution scheme in local DB"})
		return
	}

	database.DB.Preload("Repository").Preload("PipelineInfo").First(&scheme, scheme.ID)

	// 1. 若修改了方案名称、构建参数或编程语言，同步修改三方 ExecutionScheme
	// 语言变更已在预期阶段完成同步（整体失败语义），此处跳过避免重复调用。
	customAttrsChanged := req.CustomAttributes != oldCustomAttrs
	if !languagesPreSynced && (nameChanged || customAttrsChanged) && repoURL != "" {
		if err := services.SyncUpdateExecutionSchemeRemote(c.Request.Context(), &scheme, repoURL, headers); err != nil {
			log.Printf("[UpdateExecutionScheme] Warning: failed to sync remote ExecutionScheme for scheme %d: %v\n", scheme.ID, err)
		}
	}

	// 2. MR 触发联动逻辑：
	// a. 如果从开启变为关闭：调用 SyncDeleteMRBindingRemote 解绑删除三方 MR 触发规则
	// b. 如果开启 MR 触发，且名称、分支变更、由关闭变为开启或尚未绑定：调用 SyncUpdateMRBindingRemote 同步或新建三方 MR 触发规则
	mrTriggerToggledOff := oldMRTrigger && !scheme.MRTrigger
	mrTriggerToggledOn := !oldMRTrigger && scheme.MRTrigger
	branchChanged := (req.Branchs != "" && req.Branchs != oldBranch) || scheme.Branch != oldBranch

	if mrTriggerToggledOff && oldMRBindingID != "" {
		schemeToDelete := scheme
		schemeToDelete.MRBindingID = oldMRBindingID
		if err := services.SyncDeleteMRBindingRemote(c.Request.Context(), &schemeToDelete, headers); err != nil {
			log.Printf("[UpdateExecutionScheme] Warning: failed to delete remote MR binding for scheme %d: %v\n", scheme.ID, err)
		} else {
			// 同步内存状态，避免接口响应中残留已删除的绑定 ID
			scheme.MRBindingID = ""
			scheme.MRBindingName = ""
		}
	} else if scheme.MRTrigger && (branchChanged || mrTriggerToggledOn || scheme.MRBindingID == "") && repoURL != "" {
		if err := services.SyncUpdateMRBindingRemote(c.Request.Context(), &scheme, repoURL, headers); err != nil {
			log.Printf("[UpdateExecutionScheme] Warning: failed to sync remote MR binding for scheme %d: %v\n", scheme.ID, err)
		}
	}

	// 3. 每日构建联动逻辑：
	// a. 如果从开启变为关闭：删除三方每日构建计划
	// b. 如果从关闭变为开启（或开启状态下无 planID）：创建三方每日构建计划
	// c. 如果在开启状态下修改了每日构建运行时间：删除旧计划并重新创建新计划
	dailyBuildToggledOff := oldDailyBuild && !scheme.DailyBuild
	dailyBuildToggledOn := !oldDailyBuild && scheme.DailyBuild
	dailyBuildTimeChanged := scheme.DailyBuild && req.DailyBuildTime != "" && req.DailyBuildTime != oldDailyBuildTime

	var pipelineBusinessID string
	if scheme.PipelineInfo != nil {
		pipelineBusinessID = scheme.PipelineInfo.PipelineID
	}

	if dailyBuildToggledOff && oldExecutionPlanID != "" {
		if err := services.SyncDeleteExecutionPlanRemote(oldExecutionPlanID, headers); err != nil {
			log.Printf("[UpdateExecutionScheme] Warning: failed to delete remote execution plan for scheme %d: %v\n", scheme.ID, err)
		} else {
			scheme.ExecutionPlanID = ""
			scheme.ExecutionPlanName = ""
			database.DB.Model(&scheme).Updates(map[string]interface{}{
				"execution_plan_id":   "",
				"execution_plan_name": "",
			})
		}
	} else if (dailyBuildToggledOn || (scheme.DailyBuild && scheme.ExecutionPlanID == "")) && pipelineBusinessID != "" {
		planID, err := services.CreateExecutionPlanStep(c.Request.Context(), pipelineBusinessID, &scheme, scheme.ExecutionSchemeID, headers)
		if err != nil {
			log.Printf("[UpdateExecutionScheme] Warning: failed to create remote execution plan for scheme %d: %v\n", scheme.ID, err)
		} else {
			scheme.ExecutionPlanID = planID
			scheme.ExecutionPlanName = scheme.Name
			database.DB.Model(&scheme).Updates(map[string]interface{}{
				"execution_plan_id":   planID,
				"execution_plan_name": scheme.Name,
			})
		}
	} else if dailyBuildTimeChanged && oldExecutionPlanID != "" && pipelineBusinessID != "" {
		if err := services.SyncDeleteExecutionPlanRemote(oldExecutionPlanID, headers); err != nil {
			// 删除旧计划失败时中止重建，保留旧 planID 不落库，避免三方残留孤儿计划，下次更新时再重试
			log.Printf("[UpdateExecutionScheme] Warning: failed to delete old remote execution plan for scheme %d: %v\n", scheme.ID, err)
		} else {
			planID, err := services.CreateExecutionPlanStep(c.Request.Context(), pipelineBusinessID, &scheme, scheme.ExecutionSchemeID, headers)
			if err != nil {
				log.Printf("[UpdateExecutionScheme] Warning: failed to recreate remote execution plan for scheme %d: %v\n", scheme.ID, err)
			} else {
				scheme.ExecutionPlanID = planID
				scheme.ExecutionPlanName = scheme.Name
				database.DB.Model(&scheme).Updates(map[string]interface{}{
					"execution_plan_id":   planID,
					"execution_plan_name": scheme.Name,
				})
			}
		}
	}

	taskTemplate := models.AppConfig.PipelineSystem.LinkCheckerTaskURL
	if taskTemplate != "" {
		scheme.CodeCheckerTaskWebURL = generateTaskWebURL(scheme.CodeCheckerTaskID, taskTemplate)
	}

	commonAudit.SetAuditContext(c, "pipeline", "update_scheme", models.AuditLevelP1,
		fmt.Sprintf("修改了流水线执行方案: %s", scheme.Name),
		"execution_scheme", fmt.Sprintf("%d", scheme.ID), scheme.Name,
		oldBeforeScheme, scheme)

	c.JSON(http.StatusOK, scheme)
}

// DeleteExecutionScheme 删除执行方案，并从三方流水线系统删除
func DeleteExecutionScheme(c *gin.Context) {
	id := c.Param("id")
	var scheme models.ExecutionScheme
	if err := database.DB.First(&scheme, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Execution scheme not found"})
		return
	}

	headers := prepareRequestHeaders(c)
	// 纯本地方案（无任何外部 ID）跳过远程 HTTP 删除逻辑
	if scheme.ExecutionSchemeID != "" || scheme.MRBindingID != "" || scheme.ExecutionPlanID != "" || scheme.CodeCheckerTaskID != "" {
		if err := services.SyncDeleteExecutionSchemeRemote(scheme, headers); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("在三方系统中下架方案失败: %v", err)})
			return
		}
	}

	if err := database.DB.Delete(&scheme).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete execution scheme locally"})
		return
	}

	commonAudit.SetAuditContext(c, "pipeline", "delete_scheme", models.AuditLevelP1,
		fmt.Sprintf("删除了流水线执行方案: %s", scheme.Name),
		"execution_scheme", fmt.Sprintf("%d", scheme.ID), scheme.Name,
		scheme, nil)

	c.JSON(http.StatusOK, gin.H{"message": "Execution scheme deleted successfully"})
}

// generateWebURL 使用公共的模板占位符替换函数生成可供前端跳转的流水线外链
func generateWebURL(p *models.Pipeline, template string) string {
	if template == "" || p == nil {
		return ""
	}
	return utils.ReplacePlaceholders(template, map[string]string{
		"{OWNER_ID}":    p.OwnerID,
		"{SERVICE_ID}":  p.ServiceID,
		"{PIPELINE_ID}": p.PipelineID,
	})
}

// generateTaskWebURL 使用公共的模板占位符替换函数生成可供前端跳转的检查任务外链
func generateTaskWebURL(taskID string, template string) string {
	if template == "" || taskID == "" {
		return ""
	}
	return utils.ReplacePlaceholders(template, map[string]string{
		"{TASK_ID}": taskID,
	})
}

// RunExecutionScheme 运行/触发执行方案
func RunExecutionScheme(c *gin.Context) {
	id := c.Param("id")
	var scheme models.ExecutionScheme
	if err := database.DB.First(&scheme, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Execution scheme not found"})
		return
	}

	if scheme.ExecutionSchemeID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Execution scheme has no remote binding ID"})
		return
	}

	// 查询对应的 Pipeline 以获取 OwnerID
	var pipeline models.Pipeline
	if err := database.DB.First(&pipeline, scheme.LocalPipelineID).Error; err == nil {
		pipelineBusinessID := pipeline.PipelineID
		_ = pipelineBusinessID
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Associated pipeline not found"})
		return
	}

	// 获取操作者工号标识，优先从上下文获取，若未命中则回退数据库与用户名
	employeeID := services.ResolveOperatorIdentifier(c.Request.Context())

	headers := prepareRequestHeaders(c)
	if headers == nil {
		headers = make(map[string]string)
	}
	headers["x-user-name"] = employeeID
	headers["x-user-owner"] = pipeline.OwnerID

	jobID, err := services.SyncRunExecutionSchemeRemote(scheme, headers)
	if err != nil {
		log.Printf("[Pipeline] Remote run failed for scheme %s: %v\n", scheme.ExecutionSchemeID, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("启动流水线失败: %v", err)})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "流水线已成功启动", "job_id": jobID})
}
