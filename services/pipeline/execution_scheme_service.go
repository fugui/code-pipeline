package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	pipelineclient "code-pipeline/services/clients/pipeline"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

// ExecutionSchemeInput 执行方案创建/更新入参
type ExecutionSchemeInput struct {
	GroupID          *uint  `json:"group_id"`
	PipelineID       *uint  `json:"pipeline_id"`
	RepositoryID     *uint  `json:"repository_id" binding:"required"`
	Name             string `json:"name" binding:"required"`
	Branchs          string `json:"branchs" binding:"required"`
	Languages        string `json:"languages"`
	MRTrigger        *bool  `json:"mr_trigger"`
	DailyBuild       *bool  `json:"daily_build"`
	DailyBuildTime   string `json:"daily_build_time"`
	CustomAttributes string `json:"custom_attributes"`
}

// ExecutionSchemeService 封装执行方案 CRUD、组调度/直连优先级、语言校验与三方联动服务
type ExecutionSchemeService struct {
	pipelineRepo   repositories.PipelineRepository
	codeRepoRepo   repositories.CodeRepoRepository
	pipelineClient pipelineclient.Client
	langService    *LanguageService
	cfg            *models.Config
}

// NewExecutionSchemeService 构造执行方案领域服务
func NewExecutionSchemeService(
	pipelineRepo repositories.PipelineRepository,
	codeRepoRepo repositories.CodeRepoRepository,
	pipelineClient pipelineclient.Client,
	langService *LanguageService,
	cfg *models.Config,
) *ExecutionSchemeService {
	return &ExecutionSchemeService{
		pipelineRepo:   pipelineRepo,
		codeRepoRepo:   codeRepoRepo,
		pipelineClient: pipelineClient,
		langService:    langService,
		cfg:            cfg,
	}
}

// remoteSyncContext 为执行方案创建/修改中的远端同步构造脱离前端断连取消、具备独立超时保护的上下文（对齐 handlers/pipeline_sync.go）
func (s *ExecutionSchemeService) remoteSyncContext(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := 90 * time.Second
	if s.cfg != nil {
		baseTimeout := s.cfg.PipelineSystem.EffectiveHTTPTimeout()
		if apigTimeout := s.cfg.PipelineSystem.APIG.EffectiveTimeout(); apigTimeout > baseTimeout {
			baseTimeout = apigTimeout
		}
		if candidate := baseTimeout + 30*time.Second; candidate > timeout {
			timeout = candidate
		}
	}
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

func (s *ExecutionSchemeService) updateSchemeFieldsIsolated(ctx context.Context, schemeID uint, fields map[string]interface{}) error {
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultPipelineSyncDBTimeout)
	defer cancel()
	return s.pipelineRepo.UpdateSchemeFields(dbCtx, schemeID, fields)
}

// ListSchemes 查询执行方案并补齐外链 URL
func (s *ExecutionSchemeService) ListSchemes(ctx context.Context, pipelineID *uint, repoID *uint) ([]models.ExecutionScheme, error) {
	schemes, err := s.pipelineRepo.ListSchemes(ctx, pipelineID, repoID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch execution schemes", err)
	}
	template := ""
	taskTemplate := ""
	if s.cfg != nil {
		template = s.cfg.PipelineSystem.PipelineLinkTemplate
		taskTemplate = s.cfg.PipelineSystem.LinkCheckerTaskURL
	}
	for i := range schemes {
		if template != "" && schemes[i].PipelineInfo != nil {
			schemes[i].PipelineInfo.WebURL = GenerateWebURL(schemes[i].PipelineInfo, template)
		}
		if taskTemplate != "" {
			schemes[i].CodeCheckerTaskWebURL = GenerateTaskWebURL(schemes[i].CodeCheckerTaskID, taskTemplate)
		}
	}
	return schemes, nil
}

// CreateScheme 创建执行方案（pipeline_id > group_id > 400），远端创建并本地失败时同步回滚
func (s *ExecutionSchemeService) CreateScheme(ctx context.Context, req ExecutionSchemeInput, headers map[string]string) (*models.ExecutionScheme, error) {
	if req.RepositoryID == nil {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "repository_id is required")
	}

	var targetPipeline *models.Pipeline
	if req.PipelineID != nil && *req.PipelineID > 0 {
		p, err := s.pipelineRepo.FindPipelineByIDWithGroup(ctx, *req.PipelineID)
		if err != nil {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, "指定关联的物理流水线不存在")
		}
		targetPipeline = p
	} else if req.GroupID != nil && *req.GroupID > 0 {
		selected, count, err := s.pipelineRepo.SelectLeastLoadedPipelineInGroup(ctx, *req.GroupID)
		if err != nil {
			return nil, svcerr.WrapServiceError(http.StatusBadRequest, fmt.Sprintf("流水线组调度失败: %v", err), err)
		}
		log.Printf("[PipelineGroup] Selected pipeline %s (ID: %d) in group ID %d (current schemes: %d)",
			selected.Name, selected.ID, *req.GroupID, count)
		targetPipeline = selected
	} else {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "创建执行方案必须指定流水线组 (group_id) 或具体物理流水线 (pipeline_id)")
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "执行方案名称 (name) 不能为空")
	}

	langs := strings.Split(req.Languages, ",")
	var nonEmptyLangs []string
	for _, l := range langs {
		if t := strings.TrimSpace(l); t != "" {
			nonEmptyLangs = append(nonEmptyLangs, t)
		}
	}
	if len(nonEmptyLangs) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "请至少选择一种编程语言")
	}

	if s.langService != nil {
		if supported, err := s.langService.GetSupportedLanguages(); err == nil {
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
	}

	scheme := models.ExecutionScheme{
		LocalPipelineID:  targetPipeline.ID,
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

	remoteCtx, remoteCancel := s.remoteSyncContext(ctx)
	defer remoteCancel()

	extID, err := s.pipelineClient.SyncCreateExecutionSchemeRemote(remoteCtx, targetPipeline.PipelineID, &scheme, headers)
	if err != nil {
		log.Printf("[Pipeline] Remote sync failed for CreateExecutionScheme: %v", err)
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("同步到三方流水线系统失败: %v", err), err)
	}
	scheme.ExecutionSchemeID = extID

	dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultPipelineSyncDBTimeout)
	createErr := s.pipelineRepo.CreateScheme(dbCtx, &scheme)
	dbCancel()
	if createErr != nil {
		log.Printf("[Pipeline] DB.Create failed for scheme %s: %v. Rolling back remote objects...", scheme.Name, createErr)
		rbCtx, rbCancel := s.remoteSyncContext(ctx)
		rbErr := s.pipelineClient.SyncDeleteExecutionSchemeRemote(rbCtx, scheme, headers)
		rbCancel()
		if rbErr != nil {
			log.Printf("[Pipeline] Warning: remote rollback failed for scheme %s: %v", scheme.Name, rbErr)
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to create execution scheme in local DB", createErr)
	}

	reloadCtx, reloadCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultPipelineSyncDBTimeout)
	reloaded, reloadErr := s.pipelineRepo.FindSchemeByIDPreloaded(reloadCtx, scheme.ID)
	reloadCancel()
	if reloadErr == nil && reloaded != nil {
		scheme = *reloaded
	}
	if s.cfg != nil && s.cfg.PipelineSystem.LinkCheckerTaskURL != "" {
		scheme.CodeCheckerTaskWebURL = GenerateTaskWebURL(scheme.CodeCheckerTaskID, s.cfg.PipelineSystem.LinkCheckerTaskURL)
	}
	return &scheme, nil
}

// UpdateScheme 更新执行方案（含语言只增不减校验、三方联动更新）并返回变更前后快照
func (s *ExecutionSchemeService) UpdateScheme(ctx context.Context, id uint, req ExecutionSchemeInput, headers map[string]string) (*models.ExecutionScheme, *models.ExecutionScheme, error) {
	schemePtr, err := s.pipelineRepo.FindSchemeByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "Execution scheme not found")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query execution scheme", err)
	}
	scheme := *schemePtr
	oldBeforeScheme := scheme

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
	languagesChanged := req.Languages != "" && CanonicalLanguages(req.Languages) != CanonicalLanguages(oldLanguages)

	if strings.TrimSpace(req.Languages) == "" && strings.TrimSpace(oldLanguages) != "" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "至少需要选择一种编程语言，不能清空语言")
	}

	effectiveLanguages := oldLanguages
	if req.Languages != "" {
		effectiveLanguages = req.Languages
	}
	if removed := ValidateLanguageSubset(oldLanguages, effectiveLanguages); len(removed) > 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest,
			fmt.Sprintf("已选中的编程语言不支持移除，请保留以下语言: %s", strings.Join(removed, ", ")))
	}

	updates := map[string]interface{}{
		"custom_attributes": req.CustomAttributes,
	}
	if req.Name != "" {
		newName := strings.TrimSpace(req.Name)
		updates["name"] = newName
		if nameChanged {
			updates["execution_scheme_name"] = newName
		}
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

	repoURL := ""
	if scheme.Repository != nil {
		repoURL = scheme.Repository.HTTPURL
		if repoURL == "" {
			repoURL = scheme.Repository.URL
		}
	}
	if repoURL == "" && s.codeRepoRepo != nil {
		if repo, repoErr := s.codeRepoRepo.FindByID(ctx, scheme.RepositoryID); repoErr == nil && repo != nil {
			repoURL = repo.HTTPURL
			if repoURL == "" {
				repoURL = repo.URL
			}
		}
	}
	if repoURL != "" {
		repoURL = utils.SSHToHTTPS(repoURL)
	}

	remoteCtx, remoteCancel := s.remoteSyncContext(ctx)
	defer remoteCancel()

	languagesPreSynced := false
	if languagesChanged && repoURL != "" {
		pendingScheme := scheme
		pendingScheme.Languages = effectiveLanguages
		if nameChanged {
			pendingScheme.Name = strings.TrimSpace(req.Name)
			pendingScheme.ExecutionSchemeName = pendingScheme.Name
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

		usedTaskID, syncErr := s.pipelineClient.SyncUpdateCheckerTaskRemote(remoteCtx, pendingScheme.CodeCheckerTaskID, targetCheckerName, repoURL, pendingScheme.Branch, effectiveLanguages, headers)
		if syncErr != nil {
			log.Printf("[UpdateExecutionScheme] Failed to sync remote CheckerTask for scheme %d: %v", scheme.ID, syncErr)
			return nil, nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("同步三方代码检查任务失败，本次修改已取消: %v", syncErr), syncErr)
		}
		if usedTaskID != "" && usedTaskID != pendingScheme.CodeCheckerTaskID {
			pendingScheme.CodeCheckerTaskID = usedTaskID
			updates["code_checker_task_id"] = usedTaskID
			if pendingScheme.CodeCheckerTaskName == "" {
				updates["code_checker_task_name"] = targetCheckerName
			}
		}

		if syncErr := s.pipelineClient.SyncUpdateExecutionSchemeRemote(remoteCtx, &pendingScheme, repoURL, headers); syncErr != nil {
			log.Printf("[UpdateExecutionScheme] Failed to sync remote ExecutionScheme for scheme %d: %v", scheme.ID, syncErr)
			return nil, nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("同步三方执行方案失败，本次修改已取消: %v", syncErr), syncErr)
		}
		languagesPreSynced = true
	}

	if err := s.updateSchemeFieldsIsolated(ctx, scheme.ID, updates); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to update execution scheme in local DB", err)
	}

	reloadCtx, reloadCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultPipelineSyncDBTimeout)
	reloaded, reloadErr := s.pipelineRepo.FindSchemeByIDPreloaded(reloadCtx, scheme.ID)
	reloadCancel()
	if reloadErr == nil && reloaded != nil {
		scheme = *reloaded
	}

	customAttrsChanged := req.CustomAttributes != oldCustomAttrs
	if !languagesPreSynced && (nameChanged || customAttrsChanged) && repoURL != "" {
		if syncErr := s.pipelineClient.SyncUpdateExecutionSchemeRemote(remoteCtx, &scheme, repoURL, headers); syncErr != nil {
			if errors.Is(syncErr, utils.ErrSSOExpired) {
				return nil, nil, svcerr.WrapServiceError(http.StatusUnauthorized, "SSO session expired", syncErr)
			}
			log.Printf("[UpdateExecutionScheme] Warning: failed to sync remote ExecutionScheme for scheme %d: %v", scheme.ID, syncErr)
		}
	}

	mrTriggerToggledOff := oldMRTrigger && !scheme.MRTrigger
	mrTriggerToggledOn := !oldMRTrigger && scheme.MRTrigger
	branchChanged := (req.Branchs != "" && req.Branchs != oldBranch) || scheme.Branch != oldBranch

	if mrTriggerToggledOff && oldMRBindingID != "" {
		schemeToDelete := scheme
		schemeToDelete.MRBindingID = oldMRBindingID
		if delErr := s.pipelineClient.SyncDeleteMRBindingRemote(remoteCtx, &schemeToDelete, headers); delErr != nil {
			if errors.Is(delErr, utils.ErrSSOExpired) {
				return nil, nil, svcerr.WrapServiceError(http.StatusUnauthorized, "SSO session expired", delErr)
			}
			log.Printf("[UpdateExecutionScheme] Warning: failed to delete remote MR binding for scheme %d: %v", scheme.ID, delErr)
		} else {
			scheme.MRBindingID = ""
			scheme.MRBindingName = ""
		}
	} else if scheme.MRTrigger && (branchChanged || mrTriggerToggledOn || scheme.MRBindingID == "") && repoURL != "" {
		if updErr := s.pipelineClient.SyncUpdateMRBindingRemote(remoteCtx, &scheme, repoURL, headers); updErr != nil {
			if errors.Is(updErr, utils.ErrSSOExpired) {
				return nil, nil, svcerr.WrapServiceError(http.StatusUnauthorized, "SSO session expired", updErr)
			}
			log.Printf("[UpdateExecutionScheme] Warning: failed to sync remote MR binding for scheme %d: %v", scheme.ID, updErr)
		}
	}

	dailyBuildToggledOff := oldDailyBuild && !scheme.DailyBuild
	dailyBuildToggledOn := !oldDailyBuild && scheme.DailyBuild
	dailyBuildTimeChanged := scheme.DailyBuild && req.DailyBuildTime != "" && req.DailyBuildTime != oldDailyBuildTime

	var pipelineBusinessID string
	if scheme.PipelineInfo != nil {
		pipelineBusinessID = scheme.PipelineInfo.PipelineID
	}

	if dailyBuildToggledOff && oldExecutionPlanID != "" {
		if delErr := s.pipelineClient.SyncDeleteExecutionPlanRemote(remoteCtx, oldExecutionPlanID, headers); delErr != nil {
			if errors.Is(delErr, utils.ErrSSOExpired) {
				return nil, nil, svcerr.WrapServiceError(http.StatusUnauthorized, "SSO session expired", delErr)
			}
			log.Printf("[UpdateExecutionScheme] Warning: failed to delete remote execution plan for scheme %d: %v", scheme.ID, delErr)
		} else {
			scheme.ExecutionPlanID = ""
			scheme.ExecutionPlanName = ""
			if dbErr := s.updateSchemeFieldsIsolated(ctx, scheme.ID, map[string]interface{}{
				"execution_plan_id":   "",
				"execution_plan_name": "",
			}); dbErr != nil {
				log.Printf("[UpdateExecutionScheme] Warning: failed clearing execution plan fields for scheme %d: %v", scheme.ID, dbErr)
			}
		}
	} else if (dailyBuildToggledOn || (scheme.DailyBuild && scheme.ExecutionPlanID == "")) && pipelineBusinessID != "" {
		planID, planErr := s.pipelineClient.CreateExecutionPlanStep(remoteCtx, pipelineBusinessID, &scheme, scheme.ExecutionSchemeID, headers)
		if planErr != nil {
			if errors.Is(planErr, utils.ErrSSOExpired) {
				return nil, nil, svcerr.WrapServiceError(http.StatusUnauthorized, "SSO session expired", planErr)
			}
			log.Printf("[UpdateExecutionScheme] Warning: failed to create remote execution plan for scheme %d: %v", scheme.ID, planErr)
		} else {
			planName := strings.TrimSpace(scheme.ExecutionPlanName)
			if planName == "" {
				planName = scheme.Name
			}
			scheme.ExecutionPlanID = planID
			scheme.ExecutionPlanName = planName
			if dbErr := s.updateSchemeFieldsIsolated(ctx, scheme.ID, map[string]interface{}{
				"execution_plan_id":   planID,
				"execution_plan_name": planName,
			}); dbErr != nil {
				log.Printf("[UpdateExecutionScheme] Warning: failed saving execution plan fields for scheme %d: %v", scheme.ID, dbErr)
			}
		}
	} else if dailyBuildTimeChanged && oldExecutionPlanID != "" && pipelineBusinessID != "" {
		if delErr := s.pipelineClient.SyncDeleteExecutionPlanRemote(remoteCtx, oldExecutionPlanID, headers); delErr != nil {
			if errors.Is(delErr, utils.ErrSSOExpired) {
				return nil, nil, svcerr.WrapServiceError(http.StatusUnauthorized, "SSO session expired", delErr)
			}
			log.Printf("[UpdateExecutionScheme] Warning: failed to delete old remote execution plan for scheme %d: %v", scheme.ID, delErr)
		} else {
			// 旧计划已删除，立即清空本地 execution_plan_id / execution_plan_name，防止后续新建失败留下失效脏 ID
			scheme.ExecutionPlanID = ""
			scheme.ExecutionPlanName = ""
			if dbErr := s.updateSchemeFieldsIsolated(ctx, scheme.ID, map[string]interface{}{
				"execution_plan_id":   "",
				"execution_plan_name": "",
			}); dbErr != nil {
				log.Printf("[UpdateExecutionScheme] Warning: failed clearing old execution plan fields for scheme %d: %v", scheme.ID, dbErr)
			}

			planID, planErr := s.pipelineClient.CreateExecutionPlanStep(remoteCtx, pipelineBusinessID, &scheme, scheme.ExecutionSchemeID, headers)
			if planErr != nil {
				if errors.Is(planErr, utils.ErrSSOExpired) {
					return nil, nil, svcerr.WrapServiceError(http.StatusUnauthorized, "SSO session expired", planErr)
				}
				log.Printf("[UpdateExecutionScheme] Warning: failed to recreate remote execution plan for scheme %d: %v", scheme.ID, planErr)
			} else {
				planName := strings.TrimSpace(scheme.ExecutionPlanName)
				if planName == "" {
					planName = scheme.Name
				}
				scheme.ExecutionPlanID = planID
				scheme.ExecutionPlanName = planName
				if dbErr := s.updateSchemeFieldsIsolated(ctx, scheme.ID, map[string]interface{}{
					"execution_plan_id":   planID,
					"execution_plan_name": planName,
				}); dbErr != nil {
					log.Printf("[UpdateExecutionScheme] Warning: failed updating execution plan fields for scheme %d: %v", scheme.ID, dbErr)
				}
			}
		}
	}

	if s.cfg != nil && s.cfg.PipelineSystem.LinkCheckerTaskURL != "" {
		scheme.CodeCheckerTaskWebURL = GenerateTaskWebURL(scheme.CodeCheckerTaskID, s.cfg.PipelineSystem.LinkCheckerTaskURL)
	}

	return &oldBeforeScheme, &scheme, nil
}

// DeleteScheme 删除执行方案并同步下架远端资源
func (s *ExecutionSchemeService) DeleteScheme(ctx context.Context, id uint, headers map[string]string) (*models.ExecutionScheme, error) {
	scheme, err := s.pipelineRepo.FindSchemeByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Execution scheme not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query execution scheme", err)
	}

	if scheme.ExecutionSchemeID != "" || scheme.MRBindingID != "" || scheme.ExecutionPlanID != "" || scheme.CodeCheckerTaskID != "" {
		if delErr := s.pipelineClient.SyncDeleteExecutionSchemeRemote(ctx, *scheme, headers); delErr != nil {
			return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("在三方系统中下架方案失败: %v", delErr), delErr)
		}
	}

	if err := s.pipelineRepo.DeleteScheme(ctx, scheme.ID); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete execution scheme locally", err)
	}
	return scheme, nil
}

// RunScheme 手动触发运行远程执行方案
func (s *ExecutionSchemeService) RunScheme(ctx context.Context, id uint, headers map[string]string) (*models.ExecutionScheme, string, error) {
	scheme, err := s.pipelineRepo.FindSchemeByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, "", svcerr.NewServiceError(http.StatusNotFound, "Execution scheme not found")
		}
		return nil, "", svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query execution scheme", err)
	}
	if scheme.ExecutionSchemeID == "" {
		return nil, "", svcerr.NewServiceError(http.StatusBadRequest, "Execution scheme has no remote binding ID")
	}

	p, err := s.pipelineRepo.FindPipelineByID(ctx, scheme.LocalPipelineID)
	if err != nil {
		return nil, "", svcerr.NewServiceError(http.StatusBadRequest, "Associated pipeline not found")
	}

	employeeID := s.pipelineClient.ResolveOperatorIdentifier(ctx)
	callHeaders := make(map[string]string, len(headers)+2)
	for k, v := range headers {
		// Q11 审计红线：严禁透传外部传入的 x-user-name / x-user-owner，统一由服务端基于已鉴权 ctx 与 DB 注入
		if strings.EqualFold(k, "x-user-name") || strings.EqualFold(k, "x-user-owner") {
			continue
		}
		callHeaders[k] = v
	}
	callHeaders["x-user-name"] = employeeID
	callHeaders["x-user-owner"] = p.OwnerID

	jobID, err := s.pipelineClient.SyncRunExecutionSchemeRemote(ctx, *scheme, callHeaders)
	if err != nil {
		log.Printf("[Pipeline] Remote run failed for scheme %s: %v", scheme.ExecutionSchemeID, err)
		return nil, "", svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("启动流水线失败: %v", err), err)
	}
	return scheme, jobID, nil
}
