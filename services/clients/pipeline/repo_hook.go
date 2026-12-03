package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// FetchRemotePipelineInfo 调用远程接口获取三方流水线元数据
func (c *HTTPClient) FetchRemotePipelineInfo(ctx context.Context, pipelineID string, headers map[string]string) (*models.Pipeline, error) {
	apiURLStr := c.cfg.GetPipelineURL
	if apiURLStr == "" {
		return nil, fmt.Errorf("get_pipeline_url not configured")
	}

	body, err := c.sendRequest(ctx, "GET", apiURLStr, nil, utils.HTTPOptions{
		Headers:     headers,
		QueryParams: map[string]string{"pipelineId": pipelineID},
	}, []int{http.StatusOK}, "FetchPipelineInfo")
	if err != nil {
		return nil, err
	}

	var prettyJSON bytes.Buffer
	if err := json.Indent(&prettyJSON, body, "", "  "); err == nil {
		log.Printf("[PipelineClient] FetchPipelineInfo remote response:\n%s\n", prettyJSON.String())
	} else {
		log.Printf("[PipelineClient] FetchPipelineInfo remote response: %s\n", string(body))
	}

	type RemoteResponse struct {
		Entity struct {
			Result struct {
				ID           string `json:"id"`
				PipelineName string `json:"pipelineName"`
				ServiceID    string `json:"serviceId"`
				ServiceName  string `json:"serviceName"`
				WorkspaceID  string `json:"workspaceId"`
				OwnerID      string `json:"ownerId"`
				OwnerName    string `json:"owner"`
			} `json:"result"`
		} `json:"entity"`
	}

	var remoteResp RemoteResponse
	if err := json.Unmarshal(body, &remoteResp); err != nil {
		log.Printf("[FetchPipelineInfo] Failed to parse JSON: %v, Body: %s", err, string(body))
		return nil, fmt.Errorf("failed to parse remote response JSON: %v", err)
	}

	res := remoteResp.Entity.Result
	name := res.PipelineName
	if name == "" {
		name = fmt.Sprintf("Pipeline_%s", pipelineID)
	}

	return &models.Pipeline{
		PipelineID:  res.ID,
		Name:        name,
		Type:        "每日构建",
		GroupName:   "DefaultGroup",
		Description: fmt.Sprintf("三方服务 %s (%s) 自动同步录入", res.ServiceName, res.ServiceID),
		ServiceID:   res.ServiceID,
		WorkspaceID: res.WorkspaceID,
		OwnerID:     res.OwnerID,
		OwnerName:   res.OwnerName,
		ServiceName: res.ServiceName,
	}, nil
}

// CheckRepoAuthorized 检查代码仓是否授权
func (c *HTTPClient) CheckRepoAuthorized(ctx context.Context, repository string, headers map[string]string) (string, error) {
	apiURLStr := c.cfg.RepoAuthCheckURL
	if apiURLStr == "" {
		return "", fmt.Errorf("repo_auth_check_url not configured")
	}

	fuzzyPath := utils.ExtractRepoPath(repository)
	log.Printf("[checkRepoAuthorized] Checking repo auth for repository=%s (fuzzyMatch=%s), headersCount=%d", repository, fuzzyPath, len(headers))

	body, err := c.sendRequest(ctx, "GET", apiURLStr, nil, utils.HTTPOptions{
		Headers: headers,
		QueryParams: map[string]string{
			"fuzzyMatch": fuzzyPath,
			"filterType": "allTeam",
			"page-size":  "10",
			"page-no":    "1",
		},
	}, []int{http.StatusOK}, "checkRepoAuthorized")
	if err != nil {
		log.Printf("[checkRepoAuthorized] HTTP request failed for repository=%s: %v", repository, err)
		return "", err
	}

	type RepoAuthCheckResp struct {
		Status   string `json:"status"`
		Count    int    `json:"count"`
		Entities []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			RepositoryURL string `json:"repositoryUrl"`
		} `json:"entities"`
	}

	var resp RepoAuthCheckResp
	if err := json.Unmarshal(body, &resp); err != nil {
		log.Printf("[checkRepoAuthorized] Failed to parse JSON: %v, Body: %s", err, string(body))
		return "", fmt.Errorf("failed to parse auth check response JSON: %v", err)
	}

	if resp.Status != "success" {
		return "", fmt.Errorf("auth check failed with status: %s", resp.Status)
	}

	if len(resp.Entities) == 0 || resp.Entities[0].ID == "" {
		log.Printf("[checkRepoAuthorized] Authorized entity or credential ID is empty for repository=%s", repository)
		return "", nil
	}

	return resp.Entities[0].ID, nil
}

// GetRepoBranchesRemote 调用三方系统获取分支列表
func (c *HTTPClient) GetRepoBranchesRemote(ctx context.Context, repository, authID string, headers map[string]string) ([]string, error) {
	apiURLStr := c.cfg.GetBranchesURL
	if apiURLStr == "" {
		return nil, fmt.Errorf("get_branches_url not configured")
	}

	queryParams := map[string]string{
		"queryType":        "new",
		"credentialId":     authID,
		"codeUrl":          repository,
		"repositorySystem": "CodeHubGreen",
	}

	body, err := c.sendRequest(ctx, "GET", apiURLStr, nil, utils.HTTPOptions{
		Headers:     headers,
		QueryParams: queryParams,
	}, []int{http.StatusOK}, "GetRepoBranchesRemote")
	if err != nil {
		return nil, err
	}

	var responseData struct {
		Status string   `json:"status"`
		Result []string `json:"result"`
	}
	if err := json.Unmarshal(body, &responseData); err != nil {
		log.Printf("[GetRepoBranchesRemote] Failed to parse JSON: %v, Body: %s", err, string(body))
		return nil, fmt.Errorf("failed to parse branches response JSON: %v", err)
	}

	if responseData.Status != "success" {
		return nil, fmt.Errorf("fetch branches failed with status: %s", responseData.Status)
	}

	return responseData.Result, nil
}

// CheckWebhookRegistered 调用代码托管平台 API 检查指定仓库是否已注册指向 code-pipeline 的 Webhook
// 严格按 x-next-page 串行翻页裸数组并丢弃明文 token（同时禁止响应体日志输出）。
func (c *HTTPClient) CheckWebhookRegistered(ctx context.Context, projectID string, headers map[string]string) (bool, error) {
	apiURLStr := strings.TrimSpace(c.cfg.GetWebhooksURL)
	if apiURLStr == "" {
		return false, fmt.Errorf("get_webhooks_url not configured")
	}

	callbackURL := strings.TrimSpace(c.cfg.WebhookCallbackURL)
	if callbackURL == "" {
		return false, fmt.Errorf("webhook_callback_url not configured")
	}

	apiURLStr = strings.ReplaceAll(apiURLStr, "{REPO_ID}", projectID)
	apiURLStr = strings.ReplaceAll(apiURLStr, "{PROJECT_ID}", projectID)

	parsedBase, err := url.Parse(apiURLStr)
	if err != nil {
		return false, fmt.Errorf("invalid get_webhooks_url %q: %w", apiURLStr, err)
	}

	const (
		perPage  = 100
		maxPages = 50
	)
	page := 1

	for i := 0; i < maxPages; i++ {
		pageURL := *parsedBase
		q := pageURL.Query()
		q.Set("page", strconv.Itoa(page))
		q.Set("per_page", strconv.Itoa(perPage))
		pageURL.RawQuery = q.Encode()

		if err := c.waitCodeHubRateLimit(ctx); err != nil {
			return false, err
		}
		body, respHeaders, reqErr := c.sendRequestWithMeta(ctx, "GET", pageURL.String(), nil, utils.HTTPOptions{
			Headers:         headers,
			SuppressBodyLog: true,
		}, []int{http.StatusOK}, "CheckWebhookRegistered")
		if reqErr != nil {
			return false, reqErr
		}

		// 仅解析 id 与 url，明文 token 不做任何绑定与存储
		var responseData []struct {
			ID  uint   `json:"id"`
			URL string `json:"url"`
		}
		if err := json.Unmarshal(body, &responseData); err != nil {
			return false, fmt.Errorf("failed to parse webhook query response: %v", err)
		}

		for _, entity := range responseData {
			if strings.Contains(entity.URL, callbackURL) {
				return true, nil
			}
		}

		nextPageStr := strings.TrimSpace(respHeaders.Get("x-next-page"))
		if nextPageStr == "" {
			break
		}
		nextPage, convErr := strconv.Atoi(nextPageStr)
		if convErr != nil || nextPage <= page {
			break
		}
		page = nextPage
	}

	return false, nil
}

// RegisterWebhook 调用代码托管平台 API 为指定仓库注册 Webhook
func (c *HTTPClient) RegisterWebhook(ctx context.Context, projectID string, headers map[string]string) error {
	apiURLStr := c.cfg.CreateWebhookURL
	if apiURLStr == "" {
		return fmt.Errorf("create_webhook_url not configured")
	}

	apiURLStr = strings.ReplaceAll(apiURLStr, "{REPO_ID}", projectID)
	apiURLStr = strings.ReplaceAll(apiURLStr, "{PROJECT_ID}", projectID)

	callbackURL := c.cfg.WebhookCallbackURL

	tmpl := c.cfg.CreateWebhookBody
	payload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
		"WEBHOOK_URL": callbackURL,
		"PROJECT_ID":  projectID,
		"REPO_ID":     projectID,
	})
	if err != nil {
		return fmt.Errorf("failed to render create_webhook_body template: %w", err)
	}

	if err := c.waitCodeHubRateLimit(ctx); err != nil {
		return err
	}

	_, err = c.sendRequest(ctx, "POST", apiURLStr, payload, utils.HTTPOptions{
		Headers: headers,
	}, []int{http.StatusOK, http.StatusCreated}, "RegisterWebhook")
	if err != nil {
		return err
	}

	if err := c.UpdateRepoSettings(ctx, projectID, headers); err != nil {
		return err
	}

	return nil
}

// UpdateRepoSettings 调用代码托管平台 API 修改代码仓设置
func (c *HTTPClient) UpdateRepoSettings(ctx context.Context, projectID string, headers map[string]string) error {
	apiURLStr := c.cfg.UpdateRepoSettingsURL
	if apiURLStr == "" {
		return fmt.Errorf("update_repo_settings_url not configured")
	}

	apiURLStr = strings.ReplaceAll(apiURLStr, "{REPO_ID}", projectID)
	apiURLStr = strings.ReplaceAll(apiURLStr, "{PROJECT_ID}", projectID)

	tmpl := c.cfg.UpdateRepoSettingsBody
	payload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
		"PROJECT_ID": projectID,
		"REPO_ID":    projectID,
	})
	if err != nil {
		return fmt.Errorf("failed to render update_repo_settings_body template: %w", err)
	}

	if err := c.waitCodeHubRateLimit(ctx); err != nil {
		return err
	}

	_, err = c.sendRequest(ctx, "PUT", apiURLStr, payload, utils.HTTPOptions{
		Headers: headers,
	}, []int{http.StatusOK, http.StatusAccepted, http.StatusNoContent}, "UpdateRepoSettings")
	if err != nil {
		return err
	}

	return nil
}
