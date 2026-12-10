package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// FetchRemoteExecutionSchemes 从三方系统获取指定流水线的执行方案原始数据列表
func (c *HTTPClient) FetchRemoteExecutionSchemes(ctx context.Context, pipelineBusinessID string, headers map[string]string) ([]models.RemoteExecutionScheme, error) {
	var (
		body []byte
		err  error
	)
	if c.cfg.EnableAPIGAuth {
		apiURLStr := c.cfg.APIG.ResolveRouteURL(models.APIGRouteExecutionScheme)
		if apiURLStr == "" {
			return nil, fmt.Errorf("apig.base_url (or routes.execution_scheme) not configured")
		}
		body, err = c.sendAPIGRequest(ctx, apigDomainPipeline, "GET", apiURLStr, nil, utils.HTTPOptions{
			QueryParams: map[string]string{"pipelineId": pipelineBusinessID},
		}, []int{http.StatusOK}, "APIGSyncExecutionSchemes")
	} else {
		apiURLStr := c.cfg.GetExecutionSchemeURL
		if apiURLStr == "" {
			return nil, fmt.Errorf("get_execution_scheme_url not configured")
		}
		body, err = c.sendRequest(ctx, "GET", apiURLStr, nil, utils.HTTPOptions{
			Headers:     headers,
			QueryParams: map[string]string{"pipelineId": pipelineBusinessID},
		}, []int{http.StatusOK}, "SyncExecutionSchemes")
	}
	if err != nil {
		return nil, err
	}

	var remoteResp struct {
		Entities []models.RemoteExecutionScheme `json:"entities"`
	}

	if err := json.Unmarshal(body, &remoteResp); err != nil {
		log.Printf("[SyncExecutionSchemes] Failed to parse JSON: %v, Body: %s", err, string(body))
		return nil, fmt.Errorf("failed to parse remote response JSON: %v", err)
	}

	return remoteResp.Entities, nil
}

func (c *HTTPClient) buildMergedCustomAttributes(scheme *models.ExecutionScheme, taskID, repoURL string) (string, error) {
	type CustomAttr struct {
		Name  string      `json:"name"`
		Value interface{} `json:"value"`
	}

	var cp struct {
		BuildParameters                 []CustomAttr `json:"buildParameters"`
		GateEnabled                     *bool        `json:"gateEnabled"`
		CoverChildrenPipelineParameters *bool        `json:"coverChildrenPipelineParameters"`
	}

	if scheme.CustomAttributes != "" {
		if err := json.Unmarshal([]byte(scheme.CustomAttributes), &cp); err != nil {
			log.Printf("[SyncScheme] Failed to unmarshal custom_attributes: %v", err)
			return "", fmt.Errorf("failed to parse custom_attributes JSON: %w", err)
		}
	}

	gateEnabled := true
	if cp.GateEnabled != nil {
		gateEnabled = *cp.GateEnabled
	}

	coverChildrenPipelineParameters := false
	if cp.CoverChildrenPipelineParameters != nil {
		coverChildrenPipelineParameters = *cp.CoverChildrenPipelineParameters
	}

	customAttrMap := make(map[string]interface{})
	for _, param := range cp.BuildParameters {
		if param.Name != "" {
			customAttrMap[param.Name] = param.Value
		}
	}

	customAttrMap["code_checker_task_id"] = taskID
	customAttrMap["codehubTargetRepoHttpUrl"] = repoURL
	customAttrMap["selectedBranchs"] = scheme.Branch
	customAttrMap["languages"] = scheme.Languages

	var keys []string
	for k := range customAttrMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	customAttrList := make([]CustomAttr, 0, len(keys))
	for _, k := range keys {
		customAttrList = append(customAttrList, CustomAttr{
			Name:  k,
			Value: customAttrMap[k],
		})
	}

	var finalObj struct {
		BuildParameters                 []CustomAttr `json:"buildParameters"`
		GateEnabled                     bool         `json:"gateEnabled"`
		CoverChildrenPipelineParameters bool         `json:"coverChildrenPipelineParameters"`
	}
	finalObj.BuildParameters = customAttrList
	finalObj.GateEnabled = gateEnabled
	finalObj.CoverChildrenPipelineParameters = coverChildrenPipelineParameters

	mergedBytes, err := json.Marshal(finalObj)
	if err != nil {
		log.Printf("[SyncScheme] Failed to marshal merged custom_attributes: %v", err)
		return "", fmt.Errorf("failed to marshal custom_attributes to JSON: %w", err)
	}

	customAttributesJSON, err := json.Marshal(string(mergedBytes))
	if err != nil {
		log.Printf("[SyncScheme] Failed to escape custom_attributes: %v", err)
		return "", fmt.Errorf("failed to escape custom_attributes to JSON: %w", err)
	}

	escapedCustomAttributes := string(customAttributesJSON)
	if len(escapedCustomAttributes) >= 2 && escapedCustomAttributes[0] == '"' && escapedCustomAttributes[len(escapedCustomAttributes)-1] == '"' {
		escapedCustomAttributes = escapedCustomAttributes[1 : len(escapedCustomAttributes)-1]
	}

	return escapedCustomAttributes, nil
}

// createExecutionSchemeStep 步骤二：创建执行方案（关联代码检查任务；若三方因幽灵重名冲突报错，自动加短后缀重试）
func (c *HTTPClient) createExecutionSchemeStep(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, taskID, repoURL string, headers map[string]string) (string, string, error) {
	var apiURLStr string
	if c.cfg.EnableAPIGAuth {
		apiURLStr = c.cfg.APIG.ResolveRouteURL(models.APIGRouteExecutionScheme)
		if apiURLStr == "" {
			return "", "", fmt.Errorf("apig.base_url (or routes.execution_scheme) not configured")
		}
	} else {
		apiURLStr = c.cfg.CreateExecutionSchemeURL
		if apiURLStr == "" {
			return "", "", fmt.Errorf("create_execution_scheme_url not configured")
		}
	}

	tmpl := c.cfg.CreateExecutionSchemeBody
	if tmpl == "" {
		return "", "", fmt.Errorf("create_execution_scheme_body not configured")
	}

	escapedCustomAttributes, err := c.buildMergedCustomAttributes(scheme, taskID, repoURL)
	if err != nil {
		return "", "", err
	}

	baseName := strings.TrimSpace(scheme.Name)
	if baseName == "" {
		return "", "", fmt.Errorf("execution scheme name cannot be empty")
	}
	formattedEmpID := c.ResolveOperatorIdentifier(ctx)

	var lastDupCode, lastDupMsg string
	for attempt := 0; attempt <= maxNameConflictRetries; attempt++ {
		candidateName := baseName
		if attempt > 0 {
			candidateName = generateConflictSafeName(baseName)
		}

		payload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
			"SCHEME_NAME":       candidateName,
			"NAME":              candidateName,
			"PIPELINE_ID":       pipelineBusinessID,
			"USER_EMAIL":        formattedEmpID,
			"CUSTOM_ATTRIBUTES": escapedCustomAttributes,
		})
		if err != nil {
			return "", "", fmt.Errorf("failed to render create_execution_scheme_body template: %w", err)
		}

		log.Printf("[SyncCreateScheme] Step 2: Creating Execution Scheme. URL: %s, Name: %s (attempt %d)", apiURLStr, candidateName, attempt+1)

		var body []byte
		if c.cfg.EnableAPIGAuth {
			body, err = c.sendAPIGRequest(ctx, apigDomainPipeline, "POST", apiURLStr, payload, utils.HTTPOptions{}, []int{http.StatusOK, http.StatusCreated}, "APIGCreateExecutionSchemeStep")
		} else {
			body, err = c.sendRequest(ctx, "POST", apiURLStr, payload, utils.HTTPOptions{
				Headers: headers,
			}, []int{http.StatusOK, http.StatusCreated}, "CreateExecutionSchemeStep")
		}
		if err != nil {
			var statusErr *utils.HTTPStatusError
			if errors.As(err, &statusErr) && len(statusErr.Body) > 0 {
				code, msg := parseRemoteErrorEnvelope(statusErr.Body)
				if isDuplicateRemoteNameError(code, msg) {
					lastDupCode, lastDupMsg = code, msg
					log.Printf("[SyncCreateScheme] Step 2: Scheme name %q conflicted remotely (HTTP %d, code=%s, message=%s), retrying with suffix", candidateName, statusErr.StatusCode, code, msg)
					continue
				}
			}
			return "", "", err
		}

		var env remoteErrorEnvelope
		if err := json.Unmarshal(body, &env); err != nil {
			log.Printf("[SyncCreateScheme] Step 2: Failed to parse create response: %v, Body: %s", err, string(body))
			return "", "", fmt.Errorf("failed to parse create execution scheme response: %w", err)
		}

		var resultStr string
		if len(env.Result) > 0 {
			_ = json.Unmarshal(env.Result, &resultStr)
		}
		if resultStr != "success" {
			code, msg := parseRemoteErrorEnvelope(body)
			if isDuplicateRemoteNameError(code, msg) {
				lastDupCode, lastDupMsg = code, msg
				log.Printf("[SyncCreateScheme] Step 2: Scheme name %q conflicted remotely (code=%s, message=%s), retrying with suffix", candidateName, code, msg)
				continue
			}
			if msg == "" {
				msg = env.Message
			}
			log.Printf("[SyncCreateScheme] Step 2: Create response result is not success: %s, Message: %s", resultStr, msg)
			return "", "", fmt.Errorf("failed to create execution scheme: status %s, message %s", resultStr, msg)
		}

		log.Printf("[SyncCreateScheme] Step 2: Create success. Fetching scheme ID for name: %s", candidateName)

		var extID string
		for retry := 0; retry < 3; retry++ {
			if retry > 0 {
				time.Sleep(500 * time.Millisecond)
			}

			entities, err := c.FetchRemoteExecutionSchemes(ctx, pipelineBusinessID, headers)
			if err != nil {
				log.Printf("[SyncCreateScheme] Step 2: Failed to fetch remote execution schemes (retry %d): %v", retry, err)
				continue
			}

			for _, entity := range entities {
				if entity.Name == candidateName {
					extID = entity.ID
					break
				}
			}

			if extID != "" {
				break
			}
		}

		if extID == "" {
			log.Printf("[SyncCreateScheme] Step 2: Failed to retrieve scheme ID by name %s after retries", candidateName)
			return "", "", fmt.Errorf("failed to retrieve scheme ID by name %s", candidateName)
		}

		return extID, candidateName, nil
	}

	return "", "", fmt.Errorf("execution scheme %q conflict retries exhausted (%d attempts, code: %s, message: %s)", baseName, maxNameConflictRetries+1, lastDupCode, lastDupMsg)
}

// SyncUpdateExecutionSchemeRemote 同步调用三方系统接口修改 ExecutionScheme（构建参数更新）
func (c *HTTPClient) SyncUpdateExecutionSchemeRemote(ctx context.Context, scheme *models.ExecutionScheme, repoURL string, headers map[string]string) error {
	if scheme == nil {
		return fmt.Errorf("execution scheme is nil")
	}

	pipelineBusinessID := c.lookupPipelineBusinessID(scheme.LocalPipelineID, false)

	var modifyURL string
	if c.cfg.EnableAPIGAuth {
		// APIG 遵循 RESTful 路由，直接向 .../v2/exescheme 发起 PUT，禁止拼接 /put
		modifyURL = c.cfg.APIG.ResolveRouteURL(models.APIGRouteExecutionScheme)
		if modifyURL == "" {
			return fmt.Errorf("apig.base_url (or routes.execution_scheme) not configured")
		}
	} else {
		apiURLStr := c.cfg.CreateExecutionSchemeURL
		if apiURLStr == "" {
			return fmt.Errorf("create_execution_scheme_url not configured")
		}
		modifyURL = apiURLStr
		if strings.HasSuffix(modifyURL, "/post") {
			modifyURL = strings.TrimSuffix(modifyURL, "/post") + "/put"
		} else if strings.HasSuffix(modifyURL, "/add") {
			modifyURL = strings.TrimSuffix(modifyURL, "/add") + "/put"
		} else if !strings.HasSuffix(modifyURL, "/put") {
			modifyURL = strings.TrimSuffix(modifyURL, "/") + "/put"
		}
	}

	tmpl := c.cfg.CreateExecutionSchemeBody
	if tmpl == "" {
		return fmt.Errorf("create_execution_scheme_body not configured")
	}

	escapedCustomAttributes, err := c.buildMergedCustomAttributes(scheme, scheme.CodeCheckerTaskID, repoURL)
	if err != nil {
		return err
	}

	schemeName := strings.TrimSpace(scheme.ExecutionSchemeName)
	if schemeName == "" {
		schemeName = strings.TrimSpace(scheme.Name)
	}
	formattedEmpID := c.ResolveOperatorIdentifier(ctx)

	payload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
		"SCHEME_NAME":       schemeName,
		"NAME":              schemeName,
		"PIPELINE_ID":       pipelineBusinessID,
		"USER_EMAIL":        formattedEmpID,
		"CUSTOM_ATTRIBUTES": escapedCustomAttributes,
	})
	if err != nil {
		return fmt.Errorf("failed to render template: %w", err)
	}

	if scheme.ExecutionSchemeID != "" {
		if m, ok := payload.(map[string]interface{}); ok {
			m["id"] = scheme.ExecutionSchemeID
		} else if arr, ok := payload.([]interface{}); ok {
			for _, item := range arr {
				if m, ok := item.(map[string]interface{}); ok {
					m["id"] = scheme.ExecutionSchemeID
				}
			}
		}
	}

	log.Printf("[SyncUpdateExecutionScheme] Calling Modify Execution Scheme. URL: %s", modifyURL)

	if c.cfg.EnableAPIGAuth {
		_, err = c.sendAPIGRequest(ctx, apigDomainPipeline, "PUT", modifyURL, payload, utils.HTTPOptions{}, []int{http.StatusOK, http.StatusCreated, http.StatusNoContent}, "APIGSyncUpdateExecutionSchemeRemote")
	} else {
		_, err = c.sendRequest(ctx, "PUT", modifyURL, payload, utils.HTTPOptions{
			Headers: headers,
		}, []int{http.StatusOK, http.StatusCreated, http.StatusNoContent}, "SyncUpdateExecutionSchemeRemote")
	}
	if err != nil {
		log.Printf("[SyncUpdateExecutionScheme] Remote modify failed: %v", err)
		return err
	}

	return nil
}

// SyncCreateExecutionSchemeRemote 在三方系统中同步创建执行方案（依次执行各步骤）
func (c *HTTPClient) SyncCreateExecutionSchemeRemote(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, headers map[string]string) (string, error) {
	log.Printf("[SyncCreateScheme] Start remote sync execution scheme. pipelineBusinessID: %s, RepositoryID: %d", pipelineBusinessID, scheme.RepositoryID)
	var repo models.Repository
	if c.store != nil {
		if loaded, err := c.store.FindRepositoryByID(scheme.RepositoryID); err == nil && loaded != nil {
			repo = *loaded
		}
	}
	repoURL := repo.HTTPURL
	if repoURL == "" {
		repoURL = repo.URL
	}
	if repoURL == "" && scheme.Repository != nil {
		repoURL = scheme.Repository.HTTPURL
		if repoURL == "" {
			repoURL = scheme.Repository.URL
		}
	}
	if repoURL != "" {
		repoURL = utils.SSHToHTTPS(repoURL)
	}

	schemeName := strings.TrimSpace(scheme.Name)
	if schemeName == "" {
		return "", fmt.Errorf("execution scheme name cannot be empty")
	}
	scheme.Name = schemeName
	log.Printf("[SyncCreateScheme] Using scheme name: %s", scheme.Name)

	// 1. 获取或创建代码检查执行任务
	var taskID string
	var taskName string
	var checkerTaskCreated bool

	if repo.CodeCheckerTaskID != "" {
		taskID = repo.CodeCheckerTaskID
		taskName = repo.CodeCheckerTaskName
		log.Printf("[SyncCreateScheme] Reusing existing code checker task ID: %s, Name: %s for repo ID: %d", taskID, taskName, repo.ID)
	} else if c.store != nil {
		if foundID, foundName, err := c.store.FindSchemeCheckerByRepoID(scheme.RepositoryID); err == nil && foundID != "" {
			taskID = foundID
			taskName = foundName
			log.Printf("[SyncCreateScheme] Reusing code checker task from existing scheme (ID: %s, Name: %s) for repo ID: %d", taskID, taskName, repo.ID)
		}
	}

	if taskID != "" {
		if strings.TrimSpace(taskName) == "" {
			if scheme.Name != "" {
				taskName = scheme.Name
			} else if repo.Name != "" {
				taskName = repo.Name
			} else {
				taskName = utils.ExtractRepoName(repoURL)
			}
		}
		if (repo.CodeCheckerTaskID != taskID || repo.CodeCheckerTaskName != taskName) && c.store != nil && repo.ID != 0 {
			repo.CodeCheckerTaskID = taskID
			repo.CodeCheckerTaskName = taskName
			if err := c.store.UpdateRepoCheckerTask(repo.ID, taskID, taskName); err != nil {
				log.Printf("[Pipeline] Warning: failed to update CodeCheckerTask info to Repository %d: %v\n", repo.ID, err)
			}
		}
	} else {
		if scheme.Languages == "" {
			log.Printf("[SyncCreateScheme] No languages selected, skipping checker task creation for repo ID: %d", repo.ID)
		} else {
			targetTaskName := strings.TrimSpace(scheme.Name)
			if targetTaskName == "" {
				targetTaskName = strings.TrimSpace(repo.Name)
			}
			if targetTaskName == "" {
				targetTaskName = utils.ExtractRepoName(repoURL)
			}

			createdTaskID, actualTaskName, created, err := c.createOrReuseCheckerTaskStep(ctx, repoURL, scheme.Branch, scheme.Languages, targetTaskName, headers)
			if err != nil {
				log.Printf("[Pipeline] Remote sync Step 1 failed: %v\n", err)
				return "", err
			}
			taskID = createdTaskID
			taskName = actualTaskName
			if strings.TrimSpace(taskName) == "" {
				taskName = targetTaskName
			}
			checkerTaskCreated = created

			repo.CodeCheckerTaskID = taskID
			repo.CodeCheckerTaskName = taskName
			if c.store != nil && repo.ID != 0 {
				if err := c.store.UpdateRepoCheckerTask(repo.ID, taskID, taskName); err != nil {
					log.Printf("[Pipeline] Warning: failed to save CodeCheckerTaskID to Repository %d: %v\n", repo.ID, err)
				}
			}
		}
	}
	scheme.CodeCheckerTaskID = taskID
	scheme.CodeCheckerTaskName = taskName

	// 2. 创建执行方案（并关联代码检查任务）
	extID, actualSchemeName, err := c.createExecutionSchemeStep(ctx, pipelineBusinessID, scheme, taskID, repoURL, headers)
	if err != nil {
		log.Printf("[Pipeline] Remote sync Step 2 failed: %v\n", err)
		c.rollbackCreateExecutionScheme(ctx, scheme, checkerTaskCreated, headers, "Step 2")
		return "", err
	}
	if strings.TrimSpace(actualSchemeName) == "" {
		actualSchemeName = scheme.Name
	}
	scheme.ExecutionSchemeID = extID
	scheme.ExecutionSchemeName = actualSchemeName

	// 3. 创建 MR 触发关联（关联该方案）
	if scheme.MRTrigger {
		mrBindingID, err := c.CreateMRBindingStep(ctx, pipelineBusinessID, scheme, extID, repoURL, headers)
		if err != nil {
			log.Printf("[Pipeline] Remote sync Step 3 failed: %v\n", err)
			c.rollbackCreateExecutionScheme(ctx, scheme, checkerTaskCreated, headers, "Step 3")
			return "", err
		}
		scheme.MRBindingID = mrBindingID
		scheme.MRBindingName = actualSchemeName
	}

	// 4. 创建每日构建的执行计划
	if scheme.DailyBuild {
		planID, err := c.CreateExecutionPlanStep(ctx, pipelineBusinessID, scheme, extID, headers)
		if err != nil {
			log.Printf("[Pipeline] Remote sync Step 4 failed: %v\n", err)
			c.rollbackCreateExecutionScheme(ctx, scheme, checkerTaskCreated, headers, "Step 4")
			return "", err
		}
		scheme.ExecutionPlanID = planID
		if strings.TrimSpace(scheme.ExecutionPlanName) == "" {
			scheme.ExecutionPlanName = actualSchemeName
		}
	}

	return extID, nil
}

func (c *HTTPClient) rollbackCreateExecutionScheme(ctx context.Context, scheme *models.ExecutionScheme, checkerTaskCreated bool, headers map[string]string, stepLabel string) {
	if scheme == nil {
		return
	}
	if rollbackErr := c.syncDeleteExecutionSchemeRemote(ctx, *scheme, headers, checkerTaskCreated, checkerTaskCreated); rollbackErr != nil {
		log.Printf("[Pipeline] Warning: rollback failed after %s error: %v", stepLabel, rollbackErr)
		return
	}
	if checkerTaskCreated {
		scheme.CodeCheckerTaskID = ""
		scheme.CodeCheckerTaskName = ""
	}
}

// SyncDeleteExecutionSchemeRemote 在三方系统中删除执行方案及其关联的所有对象（方案、计划、MR触发、检查任务）
func (c *HTTPClient) SyncDeleteExecutionSchemeRemote(ctx context.Context, scheme models.ExecutionScheme, headers map[string]string) error {
	return c.syncDeleteExecutionSchemeRemote(ctx, scheme, headers, true, false)
}

func (c *HTTPClient) syncDeleteExecutionSchemeRemote(ctx context.Context, scheme models.ExecutionScheme, headers map[string]string, allowDeleteCheckerTask, forceDeleteWithoutStore bool) error {
	// 1. 删除执行计划（每日构建）；未配置 get_execution_plan_url 时跳过
	if scheme.ExecutionPlanID != "" && c.cfg.GetExecutionPlanURL != "" {
		if err := c.SyncDeleteExecutionPlanRemote(ctx, scheme.ExecutionPlanID, headers); err != nil {
			return fmt.Errorf("删除三方执行计划失败: %w", err)
		}
		if scheme.ID != 0 && c.store != nil {
			if err := c.store.UpdateSchemeFields(scheme.ID, map[string]interface{}{
				"daily_build":         false,
				"execution_plan_id":   "",
				"execution_plan_name": "",
			}); err != nil {
				log.Printf("[SyncDelete] Warning: failed clearing execution_plan fields on scheme %d: %v", scheme.ID, err)
			}
		}
	}

	// 2. 删除 MR 触发
	if err := c.SyncDeleteMRBindingRemote(ctx, &scheme, headers); err != nil {
		log.Printf("[SyncDelete] Failed to delete mr binding %s: %v\n", scheme.MRBindingID, err)
		return fmt.Errorf("删除三方 MR 触发关联失败: %w", err)
	}

	// 3. 删除执行方案
	if scheme.ExecutionSchemeID != "" {
		var (
			deleteURL string
			err       error
		)
		if c.cfg.EnableAPIGAuth {
			// APIG 遵循 RESTful 路由，直接向 .../v2/exescheme 发起 DELETE，禁止 /get -> /delete 改写
			deleteURL = c.cfg.APIG.ResolveRouteURL(models.APIGRouteExecutionScheme)
			if deleteURL != "" {
				_, err = c.sendAPIGRequest(ctx, apigDomainPipeline, "DELETE", deleteURL, nil, utils.HTTPOptions{
					QueryParams: map[string]string{
						"id": scheme.ExecutionSchemeID,
					},
				}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted, http.StatusNotFound}, "APIGSyncDeleteScheme")
				if err != nil && isRemoteNotFoundErr(err) {
					log.Printf("[SyncDelete] Execution scheme %s already absent on remote, treating delete as idempotent success: %v", scheme.ExecutionSchemeID, err)
					err = nil
				}
			}
		} else if apiURLStr := c.cfg.GetExecutionSchemeURL; apiURLStr != "" {
			deleteURL = apiURLStr
			if strings.HasSuffix(deleteURL, "/get") {
				deleteURL = deleteURL[:len(deleteURL)-3] + "delete"
			}
			_, err = c.sendRequest(ctx, "DELETE", deleteURL, nil, utils.HTTPOptions{
				Headers: headers,
				QueryParams: map[string]string{
					"id": scheme.ExecutionSchemeID,
				},
			}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted, http.StatusNotFound}, "SyncDeleteScheme")
		}
		if deleteURL != "" {
			if err != nil {
				log.Printf("[SyncDelete] Failed to delete execution scheme %s: %v\n", scheme.ExecutionSchemeID, err)
				return fmt.Errorf("删除三方执行方案失败: %w", err)
			}
			if scheme.ID != 0 && c.store != nil {
				if err := c.store.UpdateSchemeFields(scheme.ID, map[string]interface{}{
					"execution_scheme_id": "",
				}); err != nil {
					log.Printf("[SyncDelete] Warning: failed clearing execution_scheme_id on scheme %d: %v", scheme.ID, err)
				}
			}
		}
	}

	// 4. 代码检查任务删除判定：仅当允许清理且该 CodeCheckerTaskID 不再被其他执行方案引用时删除
	if allowDeleteCheckerTask {
		taskID := scheme.CodeCheckerTaskID
		if taskID == "" && scheme.RepositoryID != 0 && c.store != nil {
			if repo, err := c.store.FindRepositoryByID(scheme.RepositoryID); err == nil && repo != nil {
				taskID = repo.CodeCheckerTaskID
			}
		}

		if taskID != "" && c.store != nil {
			remainingCount, err := c.store.CountRemainingSchemesForCheckerTask(taskID, scheme.ID)
			if err != nil {
				log.Printf("[SyncDelete] DB error counting remaining schemes for task %s: %v\n", taskID, err)
				return fmt.Errorf("查询代码检查任务关联方案失败: %w", err)
			}

			if remainingCount == 0 {
				if err := c.SyncDeleteCheckerTaskRemote(ctx, taskID, headers); err != nil {
					log.Printf("[SyncDelete] Failed to delete checker task %s: %v\n", taskID, err)
					return fmt.Errorf("删除三方代码检查任务失败: %w", err)
				}

				if err := c.store.ResetRepoCheckerTaskByTaskID(taskID); err != nil {
					log.Printf("[SyncDelete] Warning: failed to reset repository checker task cache for task %s: %v\n", taskID, err)
					return fmt.Errorf("更新代码仓检查任务缓存失败: %w", err)
				}
			}
		} else if taskID != "" && c.store == nil && forceDeleteWithoutStore {
			if err := c.SyncDeleteCheckerTaskRemote(ctx, taskID, headers); err != nil {
				log.Printf("[SyncDelete] Failed to delete checker task %s: %v\n", taskID, err)
				return fmt.Errorf("删除三方代码检查任务失败: %w", err)
			}
		}
	}

	return nil
}

// SyncRunExecutionSchemeRemote 在三方系统中触发运行指定的执行方案
func (c *HTTPClient) SyncRunExecutionSchemeRemote(ctx context.Context, scheme models.ExecutionScheme, headers map[string]string) (string, error) {
	pipelineBusinessID := c.lookupPipelineBusinessID(scheme.LocalPipelineID, false)

	payload := map[string]interface{}{
		"pipelineId": pipelineBusinessID,
		"schemeIds":  []string{scheme.ExecutionSchemeID},
	}

	var (
		body []byte
		err  error
	)
	if c.cfg.EnableAPIGAuth {
		apiURLStr := c.cfg.APIG.ResolveRouteURL(models.APIGRouteRunExecutionScheme)
		if apiURLStr == "" {
			return "", fmt.Errorf("apig.base_url (or routes.run_execution_scheme) not configured")
		}
		// Q11 审计红线：仅携带服务端生成的 x-user-name / x-user-owner 用于审计归属，不透传浏览器 Cookie/cftk
		auditHeaders := make(map[string]string, 2)
		if userName := getHeaderCaseInsensitive(headers, "x-user-name"); userName != "" {
			auditHeaders["x-user-name"] = userName
		} else {
			auditHeaders["x-user-name"] = c.ResolveOperatorIdentifier(ctx)
		}
		if ownerID := getHeaderCaseInsensitive(headers, "x-user-owner"); ownerID != "" {
			auditHeaders["x-user-owner"] = ownerID
		} else if ownerID := c.lookupPipelineOwnerID(scheme.LocalPipelineID); ownerID != "" {
			auditHeaders["x-user-owner"] = ownerID
		}
		body, err = c.sendAPIGRequest(ctx, apigDomainPipeline, "POST", apiURLStr, payload, utils.HTTPOptions{
			Headers: auditHeaders,
		}, []int{http.StatusOK, http.StatusAccepted, http.StatusNoContent}, "APIGSyncRunScheme")
	} else {
		apiURLStr := c.cfg.RunExecutionSchemeURL
		if apiURLStr == "" {
			return "", fmt.Errorf("run_execution_scheme_url not configured")
		}
		body, err = c.sendRequest(ctx, "POST", apiURLStr, payload, utils.HTTPOptions{
			Headers: headers,
		}, []int{http.StatusOK, http.StatusAccepted, http.StatusNoContent}, "SyncRunScheme")
	}
	if err != nil {
		return "", err
	}

	if len(body) > 0 {
		var responseData struct {
			Result   string `json:"result"`
			Message  string `json:"message"`
			Entities []struct {
				JobID string `json:"jobId"`
			} `json:"entities"`
		}
		if err := json.Unmarshal(body, &responseData); err == nil {
			if responseData.Result == "failed" {
				return "", fmt.Errorf("%s", responseData.Message)
			}
			if len(responseData.Entities) > 0 {
				return responseData.Entities[0].JobID, nil
			}
		} else {
			log.Printf("[SyncRunScheme] Failed to parse response JSON: %v, Body: %s", err, string(body))
		}
	}

	return "", nil
}
