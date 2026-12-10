package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/utils"
)

type apigDomain int

const (
	apigDomainPipeline      apigDomain = iota // Pipeline 域：x-auth-token + service_headers
	apigDomainPipelineCache                   // Pipeline Cache 域：仅 service_headers（免 x-auth-token）
	apigDomainCodeCheck                       // CodeCheck 域：x-auth-token + checker_task_headers
)

func isAPIGTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func hasAPIGAuthErrorCode(body []byte) bool {
	if len(body) == 0 || !bytes.Contains(body, []byte("DEV.00000001")) {
		return false
	}
	var errResp struct {
		ErrorCode string `json:"error_code"`
	}
	return json.Unmarshal(body, &errResp) == nil && errResp.ErrorCode == "DEV.00000001"
}

func isAPIGAuthFailure(err error) bool {
	if err == nil {
		return false
	}
	var statusErr *utils.HTTPStatusError
	if !errors.As(err, &statusErr) {
		return false
	}
	if statusErr.StatusCode == http.StatusUnauthorized {
		return true
	}
	return bytes.Contains(statusErr.Body, []byte("DEV.00000001"))
}

func isRemoteNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	if utils.IsHTTPStatus(err, http.StatusNotFound) {
		return true
	}
	var statusErr *utils.HTTPStatusError
	if errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusBadRequest {
		bodyStr := string(statusErr.Body)
		bodyLower := strings.ToLower(bodyStr)
		return strings.Contains(bodyLower, "not exist") ||
			strings.Contains(bodyLower, "not found") ||
			strings.Contains(bodyStr, "不存在")
	}
	return false
}

// buildAPIGHeaders 按网关服务域独立组装 APIG 请求头，避免不同服务域的 AppCode / Host 串味。
func (c *HTTPClient) buildAPIGHeaders(ctx context.Context, domain apigDomain, extraHeaders map[string]string) (map[string]string, error) {
	headers := map[string]string{
		"Content-Type": "application/json",
	}

	switch domain {
	case apigDomainPipeline:
		if c.tokenProvider == nil {
			return nil, fmt.Errorf("APIG token provider is not configured")
		}
		token, err := c.tokenProvider.GetToken(ctx)
		if err != nil {
			return nil, err
		}
		headers["x-auth-token"] = token
		for k, v := range c.cfg.APIG.ServiceHeaders {
			headers[k] = v
		}
	case apigDomainPipelineCache:
		for k, v := range c.cfg.APIG.ServiceHeaders {
			headers[k] = v
		}
	case apigDomainCodeCheck:
		if c.tokenProvider == nil {
			return nil, fmt.Errorf("APIG token provider is not configured")
		}
		token, err := c.tokenProvider.GetToken(ctx)
		if err != nil {
			return nil, err
		}
		headers["x-auth-token"] = token
		for k, v := range c.cfg.APIG.CheckerTaskHeaders {
			headers[k] = v
		}
	default:
		return nil, fmt.Errorf("unsupported APIG domain: %d", domain)
	}

	for k, v := range extraHeaders {
		if strings.TrimSpace(k) != "" && v != "" {
			headers[k] = v
		}
	}
	return headers, nil
}

// sendAPIGRequest 统一发送 APIG 请求：
// 1. 按服务域组装独立请求头并使用独立 APIG 超时客户端；
// 2. 当使用 Token 的请求收到 401 或响应含 DEV.00000001 时立即清 Token 缓存；
// 3. 幂等 GET 自动重取 Token 重试 1 次，写操作清缓存后直接报错。
func (c *HTTPClient) sendAPIGRequest(ctx context.Context, domain apigDomain, method, rawURL string, payload interface{}, opt utils.HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, error) {
	usesToken := domain != apigDomainPipelineCache
	maxAttempts := 1
	if usesToken && strings.EqualFold(method, http.MethodGet) {
		maxAttempts = 2
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		headers, err := c.buildAPIGHeaders(ctx, domain, opt.Headers)
		if err != nil {
			return nil, fmt.Errorf("failed to get APIG headers: %w", err)
		}
		reqOpt := opt
		reqOpt.Headers = headers

		body, err := utils.SendHTTPRequestWithClient(ctx, c.effectiveAPIGHTTPClient(), method, rawURL, payload, reqOpt, expectedStatuses, contextMsg)
		if err == nil && usesToken && hasAPIGAuthErrorCode(body) {
			err = &utils.HTTPStatusError{
				Method:     method,
				URL:        rawURL,
				StatusCode: http.StatusUnauthorized,
				Body:       body,
			}
		}
		if err == nil {
			return body, nil
		}

		if usesToken && isAPIGAuthFailure(err) {
			if c.tokenProvider != nil {
				c.tokenProvider.ResetTokenCache()
			}
			log.Printf("[APIG] Auth failure (401/DEV.00000001) on %s %s, reset token cache (attempt %d/%d)", method, rawURL, attempt, maxAttempts)
			if attempt < maxAttempts && ctx.Err() == nil {
				continue
			}
		}
		return nil, err
	}

	return nil, fmt.Errorf("APIG request %s %s exhausted attempts", method, rawURL)
}

// CreateMRBindingAPIG 在 APIG 模式下创建 MR 触发关联
func (c *HTTPClient) CreateMRBindingAPIG(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID, repoURL string, userHeaders map[string]string) (string, error) {
	log.Printf("[APIG] Enter CreateMRBindingAPIG: pipelineBusinessID=%s, schemeID=%s, repoURL=%s", pipelineBusinessID, schemeID, repoURL)

	apiURLStr := c.cfg.APIG.ResolveRouteURL(models.APIGRouteMRBinding)
	if apiURLStr == "" {
		return "", fmt.Errorf("apig.mr_binding_url (or apig.base_url) not configured")
	}

	tmpl := c.cfg.CreateMRBindingBody
	if tmpl == "" {
		return "", fmt.Errorf("create_mr_binding_body not configured")
	}

	credentialID, err := c.CheckRepoAuthorized(ctx, repoURL, userHeaders)
	if err != nil {
		log.Printf("[APIG] Step 3: Failed to check repo authorized: %v", err)
		return "", fmt.Errorf("failed to check repo authorized: %w", err)
	}

	customAttributesJSON, err := json.Marshal(scheme.CustomAttributes)
	if err != nil {
		log.Printf("[APIG] Step 3: Failed to escape custom_attributes: %v", err)
		return "", fmt.Errorf("failed to escape custom_attributes to JSON: %w", err)
	}

	escapedCustomAttributes := string(customAttributesJSON)
	if len(escapedCustomAttributes) >= 2 && escapedCustomAttributes[0] == '"' && escapedCustomAttributes[len(escapedCustomAttributes)-1] == '"' {
		escapedCustomAttributes = escapedCustomAttributes[1 : len(escapedCustomAttributes)-1]
	}

	branchFuzzy := "false"
	if strings.ContainsAny(scheme.Branch, "*?") {
		branchFuzzy = "true"
	}

	bodyPayload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
		"NAME":              scheme.Name,
		"REPO_URL":          repoURL,
		"BRANCHES":          scheme.Branch,
		"BRANCH_FUZZY":      branchFuzzy,
		"PIPELINE_ID":       pipelineBusinessID,
		"SCHEME_ID":         schemeID,
		"CREDENTIAL_ID":     credentialID,
		"CUSTOM_ATTRIBUTES": escapedCustomAttributes,
	})
	if err != nil {
		return "", fmt.Errorf("failed to render template: %w", err)
	}

	body, err := c.sendAPIGRequest(ctx, apigDomainPipeline, "POST", apiURLStr, bodyPayload, utils.HTTPOptions{
		QueryParams: map[string]string{
			"isSingle": "true",
		},
	}, []int{http.StatusOK, http.StatusCreated}, "APIGCreateMRBinding")
	if err != nil {
		return "", err
	}

	var respStruct struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &respStruct); err == nil {
		if respStruct.Status != "" && strings.ToLower(respStruct.Status) != "success" && strings.ToLower(respStruct.Status) != "ok" {
			log.Printf("[APIG] Step 3: Create MR binding failed: status=%s, message=%s", respStruct.Status, respStruct.Message)
			if respStruct.Message != "" {
				return "", fmt.Errorf("create MR binding failed: %s", respStruct.Message)
			}
			return "", fmt.Errorf("create MR binding failed: status %s", respStruct.Status)
		}
	}

	bindingID := ParseMRBindingID(body)
	if bindingID == "" {
		log.Printf("[APIG] Step 3: Could not parse MR binding ID from response: %s", string(body))
		if respStruct.Message != "" {
			return "", fmt.Errorf("create MR binding failed: %s", respStruct.Message)
		}
		return "", fmt.Errorf("failed to parse created MR binding ID from response: %s", string(body))
	}

	log.Printf("[APIG] Step 3: Successfully created MR binding, bindingID=%s", bindingID)
	return bindingID, nil
}

// SyncUpdateMRBindingRemoteAPIG 在 APIG 模式下同步更新 MR 触发关联
func (c *HTTPClient) SyncUpdateMRBindingRemoteAPIG(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, repoURL string, userHeaders map[string]string) error {
	log.Printf("[APIG] Enter SyncUpdateMRBindingRemoteAPIG: pipelineBusinessID=%s, schemeID=%s, bindingID=%s", pipelineBusinessID, scheme.ExecutionSchemeID, scheme.MRBindingID)

	existsOnRemote := false
	if pipelineBusinessID != "" {
		// APIG 模式下 FetchRemoteMRBindings 走统一账号通道，不再依赖 userHeaders；
		// 列表查询失败必须直接报错中止，严禁吞错并退化为 POST 重复建绑定（ADR-04 根因 #2）。
		remoteBindings, err := c.FetchRemoteMRBindings(ctx, pipelineBusinessID, nil)
		if err != nil {
			log.Printf("[APIG] Update MR Binding aborted: failed to fetch remote MR bindings for pipeline %s: %v", pipelineBusinessID, err)
			return fmt.Errorf("failed to fetch remote MR bindings before update: %w", err)
		}
		for _, b := range remoteBindings {
			if (scheme.MRBindingID != "" && b.ID == scheme.MRBindingID) || (scheme.ExecutionSchemeID != "" && b.SchemeID == scheme.ExecutionSchemeID) {
				existsOnRemote = true
				scheme.MRBindingID = b.ID
				break
			}
		}
	}

	if !existsOnRemote {
		log.Printf("[APIG] Remote MR binding not found on remote (MRBindingID=%s, SchemeID=%s), performing CreateMRBindingAPIG (POST)", scheme.MRBindingID, scheme.ExecutionSchemeID)
		newBindingID, err := c.CreateMRBindingAPIG(ctx, pipelineBusinessID, scheme, scheme.ExecutionSchemeID, repoURL, userHeaders)
		if err != nil {
			return fmt.Errorf("failed to create MR binding during update via APIG (POST): %w", err)
		}
		scheme.MRBindingID = newBindingID
		if c.store != nil && scheme.ID != 0 {
			if err := c.store.UpdateSchemeFields(scheme.ID, map[string]interface{}{
				"mr_trigger":      true,
				"mr_binding_id":   newBindingID,
				"mr_binding_name": scheme.Name,
			}); err != nil {
				log.Printf("[APIG] Warning: failed updating MR binding fields on scheme %d: %v", scheme.ID, err)
			}
		}
		return nil
	}

	apiURLStr := c.cfg.APIG.ResolveRouteURL(models.APIGRouteMRBinding)
	if apiURLStr == "" {
		return fmt.Errorf("apig.mr_binding_url (or apig.base_url) not configured")
	}

	tmpl := c.cfg.CreateMRBindingBody
	if tmpl == "" {
		return fmt.Errorf("create_mr_binding_body not configured")
	}

	credentialID, err := c.CheckRepoAuthorized(ctx, repoURL, userHeaders)
	if err != nil {
		log.Printf("[APIG] Update MR Binding: Failed to check repo authorized: %v", err)
		return fmt.Errorf("failed to check repo authorized: %w", err)
	}

	customAttributesJSON, err := json.Marshal(scheme.CustomAttributes)
	if err != nil {
		return fmt.Errorf("failed to escape custom_attributes: %w", err)
	}

	escapedCustomAttributes := string(customAttributesJSON)
	if len(escapedCustomAttributes) >= 2 && escapedCustomAttributes[0] == '"' && escapedCustomAttributes[len(escapedCustomAttributes)-1] == '"' {
		escapedCustomAttributes = escapedCustomAttributes[1 : len(escapedCustomAttributes)-1]
	}

	branchFuzzy := "false"
	if strings.ContainsAny(scheme.Branch, "*?") {
		branchFuzzy = "true"
	}

	bodyPayload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
		"NAME":              scheme.Name,
		"REPO_URL":          repoURL,
		"BRANCHES":          scheme.Branch,
		"BRANCH_FUZZY":      branchFuzzy,
		"PIPELINE_ID":       pipelineBusinessID,
		"SCHEME_ID":         scheme.ExecutionSchemeID,
		"CREDENTIAL_ID":     credentialID,
		"CUSTOM_ATTRIBUTES": escapedCustomAttributes,
	})
	if err != nil {
		return fmt.Errorf("failed to render template: %w", err)
	}

	if m, ok := bodyPayload.(map[string]interface{}); ok {
		m["id"] = scheme.MRBindingID
	} else if arr, ok := bodyPayload.([]interface{}); ok {
		for _, item := range arr {
			if m, ok := item.(map[string]interface{}); ok {
				m["id"] = scheme.MRBindingID
			}
		}
	}

	const maxAttempts = 2
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		_, err = c.sendAPIGRequest(ctx, apigDomainPipeline, "PUT", apiURLStr, bodyPayload, utils.HTTPOptions{
			QueryParams: map[string]string{
				"isSingle": "true",
			},
		}, []int{http.StatusOK, http.StatusAccepted}, "APIGUpdateMRBinding")
		if err == nil {
			break
		}
		if attempt < maxAttempts && ctx.Err() == nil && isAPIGTimeoutErr(err) {
			log.Printf("[APIG] Update MR Binding timed out on attempt %d/%d, retrying once after backoff: %v", attempt, maxAttempts, err)
			timer := time.NewTimer(500 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return fmt.Errorf("failed to update remote MR binding via APIG: %w", ctx.Err())
			case <-timer.C:
				continue
			}
		}
		log.Printf("[APIG] Update MR Binding failed: %v", err)
		return fmt.Errorf("failed to update remote MR binding via APIG: %w", err)
	}

	log.Printf("[APIG] Successfully updated remote MR binding: %s", scheme.MRBindingID)
	return nil
}

// ParseMRBindingID 从多种三方响应格式中提取 MR 绑定 ID
func ParseMRBindingID(body []byte) string {
	var genericData interface{}
	if err := json.Unmarshal(body, &genericData); err != nil {
		return ""
	}
	return extractIDFromValue(genericData)
}

func extractIDFromValue(val interface{}) string {
	if val == nil {
		return ""
	}

	switch v := val.(type) {
	case map[string]interface{}:
		if id, ok := v["id"].(string); ok && id != "" {
			return id
		}
		if res, exists := v["result"]; exists {
			if id := extractIDFromValue(res); id != "" {
				return id
			}
		}
		for _, key := range []string{"entity", "entities", "data"} {
			if item, exists := v[key]; exists {
				if id := extractIDFromValue(item); id != "" {
					return id
				}
			}
		}
	case []interface{}:
		for _, item := range v {
			if id := extractIDFromValue(item); id != "" {
				return id
			}
		}
	}

	return ""
}

// SyncDeleteMRBindingAPIG 在 APIG 模式下同步删除 MR 触发关联（对 404/不存在保持幂等）
func (c *HTTPClient) SyncDeleteMRBindingAPIG(ctx context.Context, pipelineBusinessID, mrBindingID string) error {
	if mrBindingID == "" {
		return nil
	}

	log.Printf("[APIG] Enter SyncDeleteMRBindingAPIG: pipelineBusinessID=%s, mrBindingID=%s", pipelineBusinessID, mrBindingID)

	apiURLStr := c.cfg.APIG.ResolveRouteURL(models.APIGRouteMRBinding)
	if apiURLStr == "" {
		return fmt.Errorf("apig.mr_binding_url (or apig.base_url) not configured")
	}

	_, err := c.sendAPIGRequest(ctx, apigDomainPipeline, "DELETE", apiURLStr, nil, utils.HTTPOptions{
		QueryParams: map[string]string{
			"pipelineId": pipelineBusinessID,
			"configId":   mrBindingID,
			"isSingle":   "true",
		},
	}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted, http.StatusNotFound}, "APIGDeleteMRBinding")
	if err != nil {
		if isRemoteNotFoundErr(err) {
			log.Printf("[APIG] MR binding %s already absent on remote, treating delete as idempotent success: %v", mrBindingID, err)
			return nil
		}
		log.Printf("[APIG] Failed to delete mr binding %s: %v", mrBindingID, err)
		return fmt.Errorf("failed to delete mr binding via APIG: %w", err)
	}

	log.Printf("[APIG] Successfully deleted MR binding: %s", mrBindingID)
	return nil
}

// UpdateCheckerTaskAPIG 在 APIG 模式下更新代码检查任务的规则集（使用独立的 CodeCheck 域头，避免串味）
func (c *HTTPClient) UpdateCheckerTaskAPIG(ctx context.Context, taskID, languages string) error {
	log.Printf("[APIG] Enter UpdateCheckerTaskAPIG: taskID=%s", taskID)

	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("checker task ID is empty")
	}

	apiURLStr := c.cfg.APIG.ResolveRouteURL(models.APIGRouteCheckerTask)
	if apiURLStr == "" {
		return fmt.Errorf("apig.checker_task_url (or apig.base_url) not configured")
	}

	var langs []string
	for _, lang := range strings.Split(languages, ",") {
		if lang = strings.TrimSpace(lang); lang != "" {
			langs = append(langs, lang)
		}
	}

	type ruleSetParam struct {
		Language  string `json:"language"`
		RuleSetID string `json:"ruleSetId"`
	}
	ruleSets := make([]ruleSetParam, 0, len(langs))
	for _, lang := range langs {
		langUpper := strings.ToUpper(lang)
		ruleSetID, ok := c.cfg.RuleSets[langUpper]
		if !ok {
			log.Printf("[APIG] Warning: no rule set configured for checker language %q", lang)
			continue
		}
		ruleSets = append(ruleSets, ruleSetParam{
			Language:  langUpper,
			RuleSetID: ruleSetID,
		})
	}

	apiURLStr = strings.TrimSuffix(apiURLStr, "/") + "/" + taskID
	log.Printf("[APIG] Updating Checker Task via APIG. URL: %s", apiURLStr)
	body, err := c.sendAPIGRequest(ctx, apigDomainCodeCheck, "PUT", apiURLStr, map[string]interface{}{
		"ruleSets": ruleSets,
	}, utils.HTTPOptions{}, []int{http.StatusOK, http.StatusNoContent}, "APIGUpdateCheckerTask")
	if err != nil {
		log.Printf("[APIG] Update Checker Task failed: %v", err)
		return fmt.Errorf("failed to update checker task via APIG: %w", err)
	}

	if len(body) > 0 {
		var statusResp struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(body, &statusResp); err == nil &&
			statusResp.Status != "" &&
			!strings.EqualFold(statusResp.Status, "success") &&
			!strings.EqualFold(statusResp.Status, "ok") {
			log.Printf("[APIG] Update Checker Task failed: status=%s, message=%s", statusResp.Status, statusResp.Message)
			if statusResp.Message != "" {
				return fmt.Errorf("failed to update checker task: %s", statusResp.Message)
			}
			return fmt.Errorf("failed to update checker task: status %s", statusResp.Status)
		}
	}

	log.Printf("[APIG] Successfully updated Checker Task: %s", taskID)
	return nil
}
