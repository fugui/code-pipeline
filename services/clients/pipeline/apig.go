package pipeline

import (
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

func (c *HTTPClient) getAPIGHeaders(ctx context.Context) (map[string]string, error) {
	if c.tokenProvider == nil {
		return nil, fmt.Errorf("APIG token provider is not configured")
	}
	return c.tokenProvider.GetAPIGHeaders(ctx)
}

// CreateMRBindingAPIG 在 APIG 模式下创建 MR 触发关联
func (c *HTTPClient) CreateMRBindingAPIG(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID, repoURL string, userHeaders map[string]string) (string, error) {
	log.Printf("[APIG] Enter CreateMRBindingAPIG: pipelineBusinessID=%s, schemeID=%s, repoURL=%s", pipelineBusinessID, schemeID, repoURL)

	apiURLStr := c.cfg.APIG.MRBindingURL
	if apiURLStr == "" {
		return "", fmt.Errorf("apig.mr_binding_url not configured")
	}

	tmpl := c.cfg.CreateMRBindingBody
	if tmpl == "" {
		return "", fmt.Errorf("create_mr_binding_body not configured")
	}

	headers, err := c.getAPIGHeaders(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to get APIG headers: %w", err)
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

	body, err := c.sendRequest(ctx, "POST", apiURLStr, bodyPayload, utils.HTTPOptions{
		Headers: headers,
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

	headers, err := c.getAPIGHeaders(ctx)
	if err != nil {
		return fmt.Errorf("failed to get APIG headers: %w", err)
	}

	existsOnRemote := false
	if pipelineBusinessID != "" {
		remoteBindings, err := c.FetchRemoteMRBindings(ctx, pipelineBusinessID, userHeaders)
		if err == nil {
			for _, b := range remoteBindings {
				if (scheme.MRBindingID != "" && b.ID == scheme.MRBindingID) || (scheme.ExecutionSchemeID != "" && b.SchemeID == scheme.ExecutionSchemeID) {
					existsOnRemote = true
					scheme.MRBindingID = b.ID
					break
				}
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

	apiURLStr := c.cfg.APIG.MRBindingURL
	if apiURLStr == "" {
		return fmt.Errorf("apig.mr_binding_url not configured")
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
		_, err = c.sendRequest(ctx, "PUT", apiURLStr, bodyPayload, utils.HTTPOptions{
			Headers: headers,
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

// SyncDeleteMRBindingAPIG 在 APIG 模式下同步删除 MR 触发关联
func (c *HTTPClient) SyncDeleteMRBindingAPIG(ctx context.Context, pipelineBusinessID, mrBindingID string) error {
	if mrBindingID == "" {
		return nil
	}

	log.Printf("[APIG] Enter SyncDeleteMRBindingAPIG: pipelineBusinessID=%s, mrBindingID=%s", pipelineBusinessID, mrBindingID)

	apiURLStr := c.cfg.APIG.MRBindingURL
	if apiURLStr == "" {
		return fmt.Errorf("apig.mr_binding_url not configured")
	}

	headers, err := c.getAPIGHeaders(ctx)
	if err != nil {
		return fmt.Errorf("failed to get APIG headers: %w", err)
	}

	_, err = c.sendRequest(ctx, "DELETE", apiURLStr, nil, utils.HTTPOptions{
		Headers: headers,
		QueryParams: map[string]string{
			"pipelineId": pipelineBusinessID,
			"configId":   mrBindingID,
			"isSingle":   "true",
		},
	}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted}, "APIGDeleteMRBinding")
	if err != nil {
		log.Printf("[APIG] Failed to delete mr binding %s: %v", mrBindingID, err)
		return fmt.Errorf("failed to delete mr binding via APIG: %w", err)
	}

	log.Printf("[APIG] Successfully deleted MR binding: %s", mrBindingID)
	return nil
}

// UpdateCheckerTaskAPIG 在 APIG 模式下更新代码检查任务的规则集
func (c *HTTPClient) UpdateCheckerTaskAPIG(ctx context.Context, taskID, languages string) error {
	log.Printf("[APIG] Enter UpdateCheckerTaskAPIG: taskID=%s", taskID)

	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("checker task ID is empty")
	}

	apiURLStr := c.cfg.APIG.CheckerTaskURL
	if apiURLStr == "" {
		return fmt.Errorf("apig.checker_task_url not configured")
	}

	headers, err := c.getAPIGHeaders(ctx)
	if err != nil {
		return fmt.Errorf("failed to get APIG headers: %w", err)
	}
	for key, value := range c.cfg.APIG.CheckerTaskHeaders {
		headers[key] = value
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
	body, err := c.sendRequest(ctx, "PUT", apiURLStr, map[string]interface{}{
		"ruleSets": ruleSets,
	}, utils.HTTPOptions{
		Headers: headers,
	}, []int{http.StatusOK, http.StatusNoContent}, "APIGUpdateCheckerTask")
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
