package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"code-pipeline/models"
	"code-pipeline/utils"
)

type checkerTaskErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type checkerTaskStatusResp struct {
	Status  string                  `json:"status"`
	Result  json.RawMessage         `json:"result"`
	Message string                  `json:"message"`
	Code    string                  `json:"code"`
	Error   *checkerTaskErrorDetail `json:"error"`
}

func (r checkerTaskStatusResp) errCode() string {
	if r.Error != nil && strings.TrimSpace(r.Error.Code) != "" {
		return strings.TrimSpace(r.Error.Code)
	}
	return strings.TrimSpace(r.Code)
}

func (r checkerTaskStatusResp) errMessage() string {
	if r.Error != nil && strings.TrimSpace(r.Error.Message) != "" {
		return strings.TrimSpace(r.Error.Message)
	}
	if strings.TrimSpace(r.Message) != "" {
		return strings.TrimSpace(r.Message)
	}
	if len(r.Result) > 0 {
		var resStr string
		if err := json.Unmarshal(r.Result, &resStr); err == nil && strings.TrimSpace(resStr) != "" {
			return strings.TrimSpace(resStr)
		}
	}
	return ""
}

func (r checkerTaskStatusResp) isFailed() bool {
	if r.Status != "" && !strings.EqualFold(r.Status, "success") && !strings.EqualFold(r.Status, "ok") {
		return true
	}
	if r.Status == "" && r.Error != nil && (strings.TrimSpace(r.Error.Code) != "" || strings.TrimSpace(r.Error.Message) != "") {
		return true
	}
	return false
}

func formatCheckerTaskStatusError(action string, resp checkerTaskStatusResp) error {
	status := strings.TrimSpace(resp.Status)
	if status == "" {
		status = "error"
	}
	msg := resp.errMessage()
	if code := resp.errCode(); code != "" {
		return fmt.Errorf("failed to %s checker task: status is %s, code: %s, message: %s", action, status, code, msg)
	}
	return fmt.Errorf("failed to %s checker task: status is %s, message: %s", action, status, msg)
}

func resolveCheckerTaskName(repoURL, taskName string) string {
	finalTaskName := strings.TrimSpace(taskName)
	if finalTaskName == "" {
		finalTaskName = utils.ExtractRepoName(repoURL)
	}
	if finalTaskName == "" {
		finalTaskName = "checker_task"
	}
	return finalTaskName
}

func isDuplicateCheckerTaskError(code, message string) bool {
	if strings.EqualFold(strings.TrimSpace(code), "CC.10010203.400") {
		return true
	}
	msgLower := strings.ToLower(strings.TrimSpace(message))
	if msgLower == "" {
		return false
	}
	for _, kw := range []string{
		"已存在相同任务名",
		"任务名已存在",
		"任务名称已存在",
		"任务名称重复",
		"任务重名",
		"duplicate",
		"already exist",
	} {
		if strings.Contains(msgLower, kw) {
			return true
		}
	}
	return false
}

func findExactCheckerTask(infos []models.CheckerTaskInfo, taskName string) *models.CheckerTaskInfo {
	target := strings.TrimSpace(taskName)
	if target == "" {
		return nil
	}
	for i := range infos {
		if strings.EqualFold(strings.TrimSpace(infos[i].Name), target) {
			return &infos[i]
		}
	}
	return nil
}

func isReusableCheckerTask(info *models.CheckerTaskInfo, repoURL string) bool {
	if info == nil || strings.TrimSpace(info.ID) == "" {
		return false
	}
	targetRepo := strings.TrimSpace(repoURL)
	remoteRepo := strings.TrimSpace(info.RepoURL)
	if targetRepo != "" && remoteRepo != "" {
		return utils.NormalizeGitURL(remoteRepo) == utils.NormalizeGitURL(targetRepo)
	}
	return true
}

func (c *HTTPClient) queryExactCheckerTaskID(ctx context.Context, taskName string, headers map[string]string) (string, error) {
	infos, err := c.QueryCheckerTaskInfo(ctx, taskName, headers)
	if err != nil {
		return "", err
	}
	if len(infos) == 0 {
		return "", fmt.Errorf("no checker task found with name %s", taskName)
	}
	matched := findExactCheckerTask(infos, taskName)
	if matched == nil {
		return "", fmt.Errorf("no checker task exactly matches name %q among %d remote results", taskName, len(infos))
	}
	taskID := strings.TrimSpace(matched.ID)
	if taskID == "" {
		return "", fmt.Errorf("checker task ID is empty for task name %s", taskName)
	}
	return taskID, nil
}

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

	finalTaskName := resolveCheckerTaskName(repoURL, taskName)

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

// CreateCheckerTaskStep 步骤一：创建代码检查执行任务（幂等：预查重 + 同仓复用 + 幽灵重名加后缀重试）
func (c *HTTPClient) CreateCheckerTaskStep(ctx context.Context, repoURL, branch, languages, taskName string, headers map[string]string) (string, error) {
	taskID, _, _, err := c.createOrReuseCheckerTaskStep(ctx, repoURL, branch, languages, taskName, headers)
	return taskID, err
}

func (c *HTTPClient) createOrReuseCheckerTaskStep(ctx context.Context, repoURL, branch, languages, taskName string, headers map[string]string) (string, string, bool, error) {
	apiURL := c.cfg.CreateCheckerTaskURL
	if apiURL == "" {
		return "", "", false, fmt.Errorf("create_checker_task_url not configured")
	}

	baseTaskName := resolveCheckerTaskName(repoURL, taskName)
	skipBaseName := false

	// POST 前预查重：远端若已精确存在同仓同名任务则直接复用；若归属其他仓则跳过原名直接走后缀创建
	existingInfos, preQueryErr := c.QueryCheckerTaskInfo(ctx, baseTaskName, headers)
	if preQueryErr != nil {
		if errors.Is(preQueryErr, utils.ErrSSOExpired) || ctx.Err() != nil {
			return "", "", false, preQueryErr
		}
		log.Printf("[SyncCreatePlan] Step 1: Pre-POST checker task lookup warning for %q: %v", baseTaskName, preQueryErr)
	} else if matched := findExactCheckerTask(existingInfos, baseTaskName); matched != nil && strings.TrimSpace(matched.ID) != "" {
		if isReusableCheckerTask(matched, repoURL) {
			actualName := strings.TrimSpace(matched.Name)
			if actualName == "" {
				actualName = baseTaskName
			}
			log.Printf("[SyncCreatePlan] Step 1: Reusing existing remote checker task %s (%s) found before POST", matched.ID, actualName)
			return strings.TrimSpace(matched.ID), actualName, false, nil
		}
		log.Printf("[SyncCreatePlan] Step 1: Remote checker task %q (%s) belongs to another repo (%s != %s), skipping base name", baseTaskName, matched.ID, matched.RepoURL, repoURL)
		skipBaseName = true
	}

	var lastDupCode, lastDupMsg string
	for attempt := 0; attempt <= maxNameConflictRetries; attempt++ {
		candidateName := baseTaskName
		if attempt > 0 || skipBaseName {
			candidateName = generateConflictSafeName(baseTaskName)
		}

		payloadMap, err := c.BuildCheckerTaskPayloadMap(repoURL, branch, languages, candidateName)
		if err != nil {
			return "", "", false, err
		}

		log.Printf("[SyncCreatePlan] Step 1: Creating Checker Task. URL: %s, Name: %s (attempt %d)", apiURL, candidateName, attempt+1)

		body, err := c.sendRequest(ctx, "POST", apiURL, payloadMap, utils.HTTPOptions{
			Headers: headers,
		}, []int{http.StatusOK, http.StatusCreated}, "CreateCheckerTaskStep")

		isDuplicate := false
		if err != nil {
			var statusErr *utils.HTTPStatusError
			if !errors.As(err, &statusErr) || len(statusErr.Body) == 0 {
				return "", "", false, err
			}
			code, msg := parseRemoteErrorEnvelope(statusErr.Body)
			if !isDuplicateCheckerTaskError(code, msg) {
				return "", "", false, err
			}
			isDuplicate = true
			lastDupCode, lastDupMsg = code, msg
		} else {
			var statusResp checkerTaskStatusResp
			if unmarshalErr := json.Unmarshal(body, &statusResp); unmarshalErr != nil {
				log.Printf("[SyncCreatePlan] Step 1: Failed to parse response status: %v, Body: %s", unmarshalErr, string(body))
				return "", "", false, fmt.Errorf("failed to parse checker task status response JSON: %w", unmarshalErr)
			}
			if statusResp.isFailed() {
				code, msg := statusResp.errCode(), statusResp.errMessage()
				if !isDuplicateCheckerTaskError(code, msg) {
					return "", "", false, formatCheckerTaskStatusError("create", statusResp)
				}
				isDuplicate = true
				lastDupCode, lastDupMsg = code, msg
			}
		}

		if isDuplicate {
			if candidateName == baseTaskName {
				infos, qErr := c.QueryCheckerTaskInfo(ctx, baseTaskName, headers)
				if qErr != nil {
					if errors.Is(qErr, utils.ErrSSOExpired) || ctx.Err() != nil {
						return "", "", false, qErr
					}
					log.Printf("[SyncCreatePlan] Step 1: Duplicate fallback query warning for %q: %v, retrying with suffix", baseTaskName, qErr)
				} else if matched := findExactCheckerTask(infos, baseTaskName); matched != nil && isReusableCheckerTask(matched, repoURL) {
					actualName := strings.TrimSpace(matched.Name)
					if actualName == "" {
						actualName = baseTaskName
					}
					log.Printf("[SyncCreatePlan] Step 1: Checker task %q already exists remotely (code=%s), reused existing task %s (%s)", baseTaskName, lastDupCode, matched.ID, actualName)
					return strings.TrimSpace(matched.ID), actualName, false, nil
				} else {
					log.Printf("[SyncCreatePlan] Step 1: Checker task %q returned duplicate (code=%s) but no reusable same-repo task found remotely (ghost/cross-repo conflict), retrying with suffix", baseTaskName, lastDupCode)
				}
			} else {
				log.Printf("[SyncCreatePlan] Step 1: Suffixed checker task %q also collided (code=%s), retrying with new suffix", candidateName, lastDupCode)
			}
			continue
		}

		taskID, err := c.queryExactCheckerTaskID(ctx, candidateName, headers)
		if err != nil {
			return "", "", false, err
		}

		return taskID, candidateName, true, nil
	}

	return "", "", false, fmt.Errorf("checker task %q conflict retries exhausted (%d attempts, code: %s, message: %s)", baseTaskName, maxNameConflictRetries+1, lastDupCode, lastDupMsg)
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
		targetInfo = findExactCheckerTask(infos, taskName)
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
		var statusResp checkerTaskStatusResp
		if err := json.Unmarshal(body, &statusResp); err != nil {
			log.Printf("[SyncUpdateCheckerTask] Failed to parse response status: %v, Body: %s", err, string(body))
			return "", fmt.Errorf("failed to parse checker task status response JSON: %w", err)
		}
		if statusResp.isFailed() {
			return "", formatCheckerTaskStatusError("update", statusResp)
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
		Status  string                  `json:"status"`
		Code    string                  `json:"code"`
		Message string                  `json:"message"`
		Error   *checkerTaskErrorDetail `json:"error"`
		Result  *struct {
			Info []models.CheckerTaskInfo `json:"info"`
		} `json:"result"`
	}
	if err := json.Unmarshal(queryBody, &queryResp); err != nil {
		log.Printf("[QueryCheckerTaskInfo] Failed to parse query response: %v, Body: %s", err, string(queryBody))
		return nil, fmt.Errorf("failed to parse query checker task response JSON: %w", err)
	}
	errCode := strings.TrimSpace(queryResp.Code)
	errMsg := strings.TrimSpace(queryResp.Message)
	if queryResp.Error != nil {
		if strings.TrimSpace(queryResp.Error.Code) != "" {
			errCode = strings.TrimSpace(queryResp.Error.Code)
		}
		if strings.TrimSpace(queryResp.Error.Message) != "" {
			errMsg = strings.TrimSpace(queryResp.Error.Message)
		}
	}
	// 兼容 HTTP 200 时 status 为空（如 APIG 仅返回 httpStatus + result）
	if (queryResp.Status != "" && !strings.EqualFold(queryResp.Status, "success") && !strings.EqualFold(queryResp.Status, "ok")) ||
		(queryResp.Status == "" && queryResp.Error != nil && (errCode != "" || errMsg != "")) {
		status := queryResp.Status
		if status == "" {
			status = "error"
		}
		if errCode != "" {
			return nil, fmt.Errorf("failed to query checker task: status is %s, code: %s, message: %s", status, errCode, errMsg)
		}
		if errMsg != "" {
			return nil, fmt.Errorf("failed to query checker task: status is %s, message: %s", status, errMsg)
		}
		return nil, fmt.Errorf("failed to query checker task: status is %s", status)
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
