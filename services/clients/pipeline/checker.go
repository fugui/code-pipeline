package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// BuildCheckerTaskPayloadMap 渲染代码检查任务的基础 Body Payload Map
func (c *HTTPClient) BuildCheckerTaskPayloadMap(repoURL, branch, languages, taskName string) (map[string]interface{}, error) {
	firstBranch := branch
	if idx := strings.Index(branch, ","); idx != -1 {
		firstBranch = strings.TrimSpace(branch[:idx])
	} else if idx := strings.Index(branch, ";"); idx != -1 {
		firstBranch = strings.TrimSpace(branch[:idx])
	} else {
		firstBranch = strings.TrimSpace(branch)
	}

	var langs []string
	if languages != "" {
		for _, l := range strings.Split(languages, ",") {
			trimmed := strings.TrimSpace(l)
			if trimmed != "" {
				langs = append(langs, trimmed)
			}
		}
	}

	langsJSON, err := json.Marshal(langs)
	if err != nil {
		langsJSON = []byte("[]")
	}

	type RuleSetParam struct {
		Language  string `json:"language"`
		RuleSetID string `json:"ruleSetId"`
	}
	var ruleSets []RuleSetParam
	for _, lang := range langs {
		langUpper := strings.ToUpper(strings.TrimSpace(lang))
		if id, ok := c.cfg.RuleSets[langUpper]; ok {
			ruleSets = append(ruleSets, RuleSetParam{
				Language:  langUpper,
				RuleSetID: id,
			})
		}
	}
	ruleSetsJSON, err := json.Marshal(ruleSets)
	if err != nil {
		log.Printf("[buildCheckerTaskPayloadMap] Failed to marshal ruleSets: %v", err)
		return nil, fmt.Errorf("failed to marshal ruleSets to JSON: %w", err)
	}

	tmpl := c.cfg.CreateCheckerTaskBody
	if tmpl == "" {
		return nil, fmt.Errorf("create_checker_task_body not configured")
	}

	finalTaskName := strings.TrimSpace(taskName)
	if finalTaskName == "" {
		finalTaskName = utils.ExtractRepoName(repoURL)
	}
	if finalTaskName == "" {
		finalTaskName = "checker_task"
	}

	payloadObj, err := utils.RenderJSONTemplate(tmpl, map[string]string{
		"REPO_URL":          repoURL,
		"REPO_BRANCH":       firstBranch,
		"TASK_NAME":         finalTaskName,
		"NAME":              finalTaskName,
		"TASKNAME":          finalTaskName,
		"CHECKER_TASK_NAME": finalTaskName,
		"RULE_SETS":         string(ruleSetsJSON),
		"LANGUAGES":         string(langsJSON),
		"TEMPLATE_ID":       "",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to render create_checker_task_body template: %w", err)
	}

	resultMap, ok := payloadObj.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("create_checker_task_body template root must be a JSON object, got %T", payloadObj)
	}

	return resultMap, nil
}

// CreateCheckerTaskStep 步骤一：创建代码检查执行任务
func (c *HTTPClient) CreateCheckerTaskStep(ctx context.Context, repoURL, branch, languages, taskName string, headers map[string]string) (string, error) {
	apiURL := c.cfg.CreateCheckerTaskURL
	if apiURL == "" {
		return "", fmt.Errorf("create_checker_task_url not configured")
	}

	payloadMap, err := c.BuildCheckerTaskPayloadMap(repoURL, branch, languages, taskName)
	if err != nil {
		return "", err
	}

	log.Printf("[SyncCreatePlan] Step 1: Creating Checker Task. URL: %s", apiURL)

	body, err := c.sendRequest(ctx, "POST", apiURL, payloadMap, utils.HTTPOptions{
		Headers: headers,
	}, []int{http.StatusOK, http.StatusCreated}, "CreateCheckerTaskStep")
	if err != nil {
		return "", err
	}

	var statusResp struct {
		Status  string `json:"status"`
		Message string `json:"result"`
	}
	if err := json.Unmarshal(body, &statusResp); err != nil {
		log.Printf("[SyncCreatePlan] Step 1: Failed to parse response status: %v, Body: %s", err, string(body))
		return "", fmt.Errorf("failed to parse checker task status response JSON: %w", err)
	}
	if statusResp.Status != "" && !strings.EqualFold(statusResp.Status, "success") && !strings.EqualFold(statusResp.Status, "ok") {
		return "", fmt.Errorf("failed to create checker task: status is %s, message: %s", statusResp.Status, statusResp.Message)
	}

	infos, err := c.QueryCheckerTaskInfo(ctx, taskName, headers)
	if err != nil {
		return "", err
	}
	if len(infos) == 0 {
		return "", fmt.Errorf("no checker task found with name %s", taskName)
	}

	taskID := infos[0].ID
	if taskID == "" {
		return "", fmt.Errorf("checker task ID is empty for task name %s", taskName)
	}

	return taskID, nil
}

// SyncUpdateCheckerTaskRemote 在三方系统中修改/更新代码检查任务（PUT 方法）
func (c *HTTPClient) SyncUpdateCheckerTaskRemote(ctx context.Context, taskID, taskName, repoURL, branch, languages string, headers map[string]string) (string, error) {
	if c.cfg.EnableAPIGAuth {
		log.Println("[SyncUpdateCheckerTask] Using APIG Token Authentication for SyncUpdateCheckerTaskRemote")
		if err := c.UpdateCheckerTaskAPIG(ctx, taskID, languages); err != nil {
			return "", err
		}
		return taskID, nil
	}

	apiURL := c.cfg.CreateCheckerTaskURL
	if apiURL == "" {
		return "", fmt.Errorf("create_checker_task_url not configured")
	}

	infos, err := c.QueryCheckerTaskInfo(ctx, taskName, headers)
	if err != nil {
		return "", fmt.Errorf("failed to query existing checker task info for update: %w", err)
	}

	if len(infos) == 0 {
		if taskID != "" {
			return "", fmt.Errorf("remote query returned no checker task for name %q while local DB has cached task ID %q (task may have been renamed or deleted remotely); abort to avoid creating a duplicate task", taskName, taskID)
		}
		log.Printf("[SyncUpdateCheckerTask] Remote checker task %q not found, falling back to create dynamic task", taskName)
		createdID, createErr := c.CreateCheckerTaskStep(ctx, repoURL, branch, languages, taskName, headers)
		if createErr != nil {
			return "", fmt.Errorf("checker task not found remotely and fallback creation failed: %w", createErr)
		}
		return createdID, nil
	}

	var targetInfo *models.CheckerTaskInfo
	if taskID != "" {
		for i := range infos {
			if infos[i].ID == taskID {
				targetInfo = &infos[i]
				break
			}
		}
	}
	if targetInfo == nil && taskName != "" {
		for i := range infos {
			if infos[i].Name == taskName {
				targetInfo = &infos[i]
				break
			}
		}
	}
	if targetInfo == nil {
		if len(infos) == 1 {
			targetInfo = &infos[0]
		} else {
			return "", fmt.Errorf("remote query returned %d checker tasks but none exactly matches taskID %q / taskName %q, abort update to avoid modifying an unrelated task", len(infos), taskID, taskName)
		}
	}

	if targetInfo.ID == "" {
		return "", fmt.Errorf("checker task ID is empty for task name %s, cannot execute update", taskName)
	}

	usedTaskID := targetInfo.ID
	if taskID != "" && usedTaskID != taskID {
		log.Printf("[SyncUpdateCheckerTask] Warning: DB saved task ID (%s) differs from remote task ID (%s), continuing with name-matched task (remote task may have been deleted and recreated)", taskID, usedTaskID)
	}

	payloadMap, err := c.BuildCheckerTaskPayloadMap(repoURL, branch, languages, taskName)
	if err != nil {
		return "", err
	}

	payloadMap["id"] = targetInfo.ID

	if targetInfo.ConfigTemplateID != "" {
		payloadMap["configTemplateId"] = targetInfo.ConfigTemplateID

		var cfgTmpl map[string]interface{}
		if existingCfg, ok := payloadMap["configTemplate"].(map[string]interface{}); ok && existingCfg != nil {
			cfgTmpl = existingCfg
		} else {
			cfgTmpl = make(map[string]interface{})
		}
		cfgTmpl["id"] = targetInfo.ConfigTemplateID
		payloadMap["configTemplate"] = cfgTmpl
	}

	log.Printf("[SyncUpdateCheckerTask] Updating Checker Task (PUT). URL: %s, TaskID: %s, ConfigTemplateID: %s", apiURL, targetInfo.ID, targetInfo.ConfigTemplateID)

	body, err := c.sendRequest(ctx, "PUT", apiURL, payloadMap, utils.HTTPOptions{
		Headers: headers,
	}, []int{http.StatusOK, http.StatusCreated, http.StatusNoContent}, "SyncUpdateCheckerTaskRemote")
	if err != nil {
		return "", fmt.Errorf("failed to update remote checker task: %w", err)
	}

	if len(body) > 0 {
		var statusResp struct {
			Status  string `json:"status"`
			Message string `json:"result"`
		}
		if err := json.Unmarshal(body, &statusResp); err != nil {
			log.Printf("[SyncUpdateCheckerTask] Failed to parse response status: %v, Body: %s", err, string(body))
			return "", fmt.Errorf("failed to parse checker task status response JSON: %w", err)
		}
		if statusResp.Status != "" && !strings.EqualFold(statusResp.Status, "success") && !strings.EqualFold(statusResp.Status, "ok") {
			return "", fmt.Errorf("failed to update checker task: status is %s, message: %s", statusResp.Status, statusResp.Message)
		}
	}

	return usedTaskID, nil
}

// QueryCheckerTaskInfo 根据任务名称在三方系统查询代码检查任务信息列表
func (c *HTTPClient) QueryCheckerTaskInfo(ctx context.Context, taskName string, headers map[string]string) ([]models.CheckerTaskInfo, error) {
	var (
		queryBody []byte
		err       error
	)
	if c.cfg.EnableAPIGAuth {
		queryURL := c.cfg.APIG.ResolveRouteURL(models.APIGRouteQueryCheckerTask)
		if queryURL == "" {
			return nil, fmt.Errorf("apig.base_url (or routes.query_checker_task) not configured")
		}
		queryBody, err = c.sendAPIGRequest(ctx, apigDomainCodeCheck, "GET", queryURL, nil, utils.HTTPOptions{
			QueryParams: map[string]string{
				"search": taskName,
			},
		}, []int{http.StatusOK}, "APIGQueryCheckerTaskInfo")
	} else {
		queryURL := c.cfg.QueryCheckerTaskURL
		if queryURL == "" {
			return nil, fmt.Errorf("query_checker_task_url not configured")
		}
		queryBody, err = c.sendRequest(ctx, "GET", queryURL, nil, utils.HTTPOptions{
			Headers: headers,
			QueryParams: map[string]string{
				"search": taskName,
			},
		}, []int{http.StatusOK}, "QueryCheckerTaskInfo")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query checker task ID by name: %w", err)
	}

	var queryResp struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Result  *struct {
			Info []models.CheckerTaskInfo `json:"info"`
		} `json:"result"`
	}
	if err := json.Unmarshal(queryBody, &queryResp); err != nil {
		log.Printf("[QueryCheckerTaskInfo] Failed to parse query response: %v, Body: %s", err, string(queryBody))
		return nil, fmt.Errorf("failed to parse query checker task response JSON: %w", err)
	}
	// 兼容 HTTP 200 时 status 为空（如 APIG 仅返回 httpStatus + result）
	if queryResp.Status != "" && !strings.EqualFold(queryResp.Status, "success") && !strings.EqualFold(queryResp.Status, "ok") {
		if queryResp.Message != "" {
			return nil, fmt.Errorf("failed to query checker task: status is %s, message: %s", queryResp.Status, queryResp.Message)
		}
		return nil, fmt.Errorf("failed to query checker task: status is %s", queryResp.Status)
	}
	if queryResp.Result == nil {
		if queryResp.Status == "" {
			return nil, fmt.Errorf("failed to query checker task: empty status and missing result")
		}
		return nil, nil
	}

	return queryResp.Result.Info, nil
}

// GetCheckerTaskName 根据任务 ID 和搜索名称在三方系统查找并获取任务的真实名称
func (c *HTTPClient) GetCheckerTaskName(ctx context.Context, searchName, taskID string, headers map[string]string) (string, error) {
	infos, err := c.QueryCheckerTaskInfo(ctx, searchName, headers)
	if err != nil {
		return "", err
	}

	for _, info := range infos {
		if info.ID == taskID {
			return info.Name, nil
		}
	}

	if len(infos) > 0 {
		return infos[0].Name, nil
	}

	return "", fmt.Errorf("checker task not found with name: %s", searchName)
}

// SyncDeleteCheckerTaskRemote 在三方系统中删除代码检查任务（契约必须通过 JSON Body 传递 {"taskIds":[...]}）
func (c *HTTPClient) SyncDeleteCheckerTaskRemote(ctx context.Context, taskID string, headers map[string]string) error {
	if taskID == "" {
		return nil
	}
	payload := map[string]interface{}{
		"taskIds": []string{taskID},
	}
	var err error
	if c.cfg.EnableAPIGAuth {
		apiURLStr := c.cfg.APIG.ResolveRouteURL(models.APIGRouteDeleteCheckerTask)
		if apiURLStr == "" {
			return fmt.Errorf("apig.base_url (or routes.delete_checker_task) not configured")
		}
		_, err = c.sendAPIGRequest(ctx, apigDomainCodeCheck, "DELETE", apiURLStr, payload, utils.HTTPOptions{}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted, http.StatusNotFound}, "APIGSyncDeleteCheckerTask")
	} else {
		apiURLStr := c.cfg.DeleteCheckerTaskURL
		if apiURLStr == "" {
			log.Printf("[SyncDeleteCheckerTask] Warning: delete_checker_task_url is not configured, cannot delete remote task %s\n", taskID)
			return fmt.Errorf("三方代码检查任务删除接口 URL (delete_checker_task_url) 未配置")
		}
		_, err = c.sendRequest(ctx, "DELETE", apiURLStr, payload, utils.HTTPOptions{
			Headers: headers,
		}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted, http.StatusNotFound}, "SyncDeleteCheckerTask")
	}
	if err != nil {
		log.Printf("[SyncDeleteCheckerTask] Failed to delete checker task %s: %v\n", taskID, err)
		return err
	}
	return nil
}
