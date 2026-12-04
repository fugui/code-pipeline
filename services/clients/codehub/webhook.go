package codehub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"code-pipeline/utils"
)

func (c *HTTPClient) resolveProjectEndpoint(overrideURL, projectID, defaultSuffix string) (string, error) {
	if raw := strings.TrimSpace(overrideURL); raw != "" {
		raw = strings.ReplaceAll(raw, "{REPO_ID}", projectID)
		raw = strings.ReplaceAll(raw, "{PROJECT_ID}", projectID)
		return raw, nil
	}
	baseURL, err := c.baseURL()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/projects/%s%s", baseURL, projectID, defaultSuffix), nil
}

// CheckWebhookRegistered 调用 CodeHub API 检查指定仓库是否已注册指向 code-pipeline 的 Webhook
// 严格按 x-next-page 串行翻页裸数组并丢弃明文 token（同时禁止响应体日志输出）。
func (c *HTTPClient) CheckWebhookRegistered(ctx context.Context, projectID string, extraHeaders map[string]string) (bool, error) {
	callbackURL := strings.TrimSpace(c.cfg.WebhookCallbackURL)
	if callbackURL == "" {
		return false, fmt.Errorf("webhook_callback_url not configured")
	}

	apiURLStr, err := c.resolveProjectEndpoint(c.cfg.GetWebhooksURL, projectID, "/hooks")
	if err != nil {
		return false, err
	}

	parsedBase, err := url.Parse(apiURLStr)
	if err != nil {
		return false, fmt.Errorf("invalid get_webhooks_url %q: %w", apiURLStr, err)
	}

	const (
		perPage  = 100
		maxPages = 50
	)
	page := 1
	reqHeaders := c.buildHeaders(false, extraHeaders)

	for i := 0; i < maxPages; i++ {
		pageURL := *parsedBase
		q := pageURL.Query()
		q.Set("page", strconv.Itoa(page))
		q.Set("per_page", strconv.Itoa(perPage))
		pageURL.RawQuery = q.Encode()

		body, respHeaders, reqErr := c.sendRequestWithMeta(ctx, http.MethodGet, pageURL.String(), nil, utils.HTTPOptions{
			Headers:         reqHeaders,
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
			return false, fmt.Errorf("failed to parse webhook query response: %w", err)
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

// RegisterWebhook 调用 CodeHub API 为指定仓库注册 Webhook，并在配置了仓设置模板时同步更新仓设置
func (c *HTTPClient) RegisterWebhook(ctx context.Context, projectID string, extraHeaders map[string]string) error {
	tmpl := c.cfg.CreateWebhookBody
	if strings.TrimSpace(tmpl) == "" {
		return fmt.Errorf("create_webhook_body not configured")
	}

	apiURLStr, err := c.resolveProjectEndpoint(c.cfg.CreateWebhookURL, projectID, "/hooks")
	if err != nil {
		return err
	}

	payload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
		"WEBHOOK_URL": c.cfg.WebhookCallbackURL,
		"PROJECT_ID":  projectID,
		"REPO_ID":     projectID,
	})
	if err != nil {
		return fmt.Errorf("failed to render create_webhook_body template: %w", err)
	}

	if _, _, err := c.sendRequestWithMeta(ctx, http.MethodPost, apiURLStr, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, extraHeaders),
	}, []int{http.StatusOK, http.StatusCreated}, "RegisterWebhook"); err != nil {
		return err
	}

	if strings.TrimSpace(c.cfg.UpdateRepoSettingsBody) != "" {
		if err := c.UpdateRepoSettings(ctx, projectID, extraHeaders); err != nil {
			return err
		}
	}

	return nil
}

// UpdateRepoSettings 调用 CodeHub API 修改代码仓 MR 设置（默认走 /projects/{id}/merge_requests/setting）
func (c *HTTPClient) UpdateRepoSettings(ctx context.Context, projectID string, extraHeaders map[string]string) error {
	tmpl := c.cfg.UpdateRepoSettingsBody
	if strings.TrimSpace(tmpl) == "" {
		return nil
	}

	apiURLStr, err := c.resolveProjectEndpoint(c.cfg.UpdateRepoSettingsURL, projectID, "/merge_requests/setting")
	if err != nil {
		return err
	}

	payload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
		"PROJECT_ID": projectID,
		"REPO_ID":    projectID,
	})
	if err != nil {
		return fmt.Errorf("failed to render update_repo_settings_body template: %w", err)
	}

	if _, _, err := c.sendRequestWithMeta(ctx, http.MethodPut, apiURLStr, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, extraHeaders),
	}, []int{http.StatusOK, http.StatusAccepted, http.StatusNoContent}, "UpdateRepoSettings"); err != nil {
		return err
	}

	return nil
}
