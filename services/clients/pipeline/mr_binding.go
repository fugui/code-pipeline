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

// CreateMRBindingStep 步骤三：创建 MR 触发关联
func (c *HTTPClient) CreateMRBindingStep(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID, repoURL string, headers map[string]string) (string, error) {
	log.Printf("[SyncCreateScheme] Enter createMRBindingStep: pipelineBusinessID=%s, schemeName=%s, schemeID=%s, repoURL=%s, headersCount=%d", pipelineBusinessID, schemeNameForLog(scheme), schemeID, repoURL, len(headers))

	if c.cfg.EnableAPIGAuth {
		log.Println("[SyncCreateScheme] Using APIG Token Authentication for createMRBindingStep")
		return c.CreateMRBindingAPIG(ctx, pipelineBusinessID, scheme, schemeID, repoURL, headers)
	}

	apiURLStr := c.cfg.CreateMRBindingURL
	if apiURLStr == "" {
		apiURLStr = c.cfg.GetMRBindingsURL
	}
	if apiURLStr == "" {
		return "", fmt.Errorf("create_mr_binding_url and get_mr_bindings_url not configured")
	}

	tmpl := c.cfg.CreateMRBindingBody
	if tmpl == "" {
		return "", fmt.Errorf("create_mr_binding_body not configured")
	}

	credentialID, err := c.CheckRepoAuthorized(ctx, repoURL, headers)
	if err != nil {
		log.Printf("[SyncCreateScheme] Step 3: Failed to check repo authorized: %v", err)
		return "", fmt.Errorf("failed to check repo authorized: %w", err)
	}

	customAttributesJSON, err := json.Marshal(scheme.CustomAttributes)
	if err != nil {
		log.Printf("[SyncCreateScheme] Step 3: Failed to escape custom_attributes: %v", err)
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

	mrPayload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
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
		return "", fmt.Errorf("failed to render create_mr_binding_body template: %w", err)
	}

	log.Printf("[SyncCreateScheme] Step 3: Creating MR Binding. URL: %s", apiURLStr)

	body, err := c.sendRequest(ctx, "POST", apiURLStr, mrPayload, utils.HTTPOptions{
		Headers: headers,
	}, []int{http.StatusOK, http.StatusCreated, http.StatusNoContent}, "CreateMRBindingStep")
	if err != nil {
		return "", err
	}

	var respStruct struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &respStruct); err == nil {
		if respStruct.Status != "" && strings.ToLower(respStruct.Status) != "success" && strings.ToLower(respStruct.Status) != "ok" {
			log.Printf("[SyncCreateScheme] Step 3: Create MR binding failed: status=%s, message=%s", respStruct.Status, respStruct.Message)
			if respStruct.Message != "" {
				return "", fmt.Errorf("create MR binding failed: %s", respStruct.Message)
			}
			return "", fmt.Errorf("create MR binding failed: status %s", respStruct.Status)
		}
	}

	mrBindingID := ParseMRBindingID(body)
	if mrBindingID == "" {
		if respStruct.Message != "" {
			return "", fmt.Errorf("create MR binding failed: %s", respStruct.Message)
		}
		return "", fmt.Errorf("failed to fetch created mr binding ID, response: %s", string(body))
	}

	return mrBindingID, nil
}

// SyncUpdateMRBindingRemote 同步调用三方系统 /modify 接口更新 MR 触发关联的分支及配置
func (c *HTTPClient) SyncUpdateMRBindingRemote(ctx context.Context, scheme *models.ExecutionScheme, repoURL string, headers map[string]string) error {
	if scheme == nil {
		return fmt.Errorf("execution scheme is nil")
	}

	pipelineBusinessID := c.lookupPipelineBusinessID(scheme.LocalPipelineID, false)

	if c.cfg.EnableAPIGAuth {
		log.Println("[SyncUpdateMRBinding] Using APIG Token Authentication for SyncUpdateMRBindingRemote")
		return c.SyncUpdateMRBindingRemoteAPIG(ctx, pipelineBusinessID, scheme, repoURL, headers)
	}

	existsOnRemote := false
	if pipelineBusinessID != "" {
		// 列表查询失败必须直接报错中止，严禁吞错并退化为 POST 重复建绑定（ADR-04 根因 #2）。
		remoteBindings, err := c.FetchRemoteMRBindings(ctx, pipelineBusinessID, headers)
		if err != nil {
			log.Printf("[SyncUpdateMRBinding] Aborted: failed to fetch remote MR bindings for pipeline %s: %v", pipelineBusinessID, err)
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
		log.Printf("[SyncUpdateMRBinding] Remote MR binding not found on remote (MRBindingID=%s, SchemeID=%s), performing CreateMRBindingStep (POST)", scheme.MRBindingID, scheme.ExecutionSchemeID)
		newBindingID, err := c.CreateMRBindingStep(ctx, pipelineBusinessID, scheme, scheme.ExecutionSchemeID, repoURL, headers)
		if err != nil {
			return fmt.Errorf("failed to create remote MR binding (POST): %w", err)
		}
		scheme.MRBindingID = newBindingID
		if c.store != nil && scheme.ID != 0 {
			if err := c.store.UpdateSchemeFields(scheme.ID, map[string]interface{}{
				"mr_trigger":      true,
				"mr_binding_id":   newBindingID,
				"mr_binding_name": scheme.Name,
			}); err != nil {
				log.Printf("[SyncUpdateMRBinding] Warning: failed updating MR binding fields on scheme %d: %v", scheme.ID, err)
			}
		}
		return nil
	}

	apiURLStr := c.cfg.CreateMRBindingURL
	if apiURLStr == "" {
		apiURLStr = c.cfg.GetMRBindingsURL
	}
	if apiURLStr == "" {
		return fmt.Errorf("create_mr_binding_url not configured")
	}

	modifyURL := apiURLStr
	if strings.HasSuffix(modifyURL, "/add") {
		modifyURL = strings.TrimSuffix(modifyURL, "/add") + "/modify"
	} else if !strings.HasSuffix(modifyURL, "/modify") {
		modifyURL = strings.TrimSuffix(modifyURL, "/") + "/modify"
	}

	tmpl := c.cfg.CreateMRBindingBody
	if tmpl == "" {
		return fmt.Errorf("create_mr_binding_body not configured")
	}

	credentialID, err := c.CheckRepoAuthorized(ctx, repoURL, headers)
	if err != nil {
		log.Printf("[SyncUpdateMRBinding] Failed to check repo authorized: %v", err)
		return fmt.Errorf("failed to check repo authorized: %w", err)
	}

	customAttributesJSON, err := json.Marshal(scheme.CustomAttributes)
	if err != nil {
		log.Printf("[SyncUpdateMRBinding] Failed to escape custom_attributes: %v", err)
		return fmt.Errorf("failed to escape custom_attributes to JSON: %w", err)
	}

	escapedCustomAttributes := string(customAttributesJSON)
	if len(escapedCustomAttributes) >= 2 && escapedCustomAttributes[0] == '"' && escapedCustomAttributes[len(escapedCustomAttributes)-1] == '"' {
		escapedCustomAttributes = escapedCustomAttributes[1 : len(escapedCustomAttributes)-1]
	}

	branchFuzzy := "false"
	if strings.ContainsAny(scheme.Branch, "*?") {
		branchFuzzy = "true"
	}

	payload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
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

	if m, ok := payload.(map[string]interface{}); ok {
		m["id"] = scheme.MRBindingID
	} else if arr, ok := payload.([]interface{}); ok {
		for _, item := range arr {
			if m, ok := item.(map[string]interface{}); ok {
				m["id"] = scheme.MRBindingID
			}
		}
	}

	log.Printf("[SyncUpdateMRBinding] Calling Modify MR Binding. URL: %s", modifyURL)

	_, err = c.sendRequest(ctx, "PUT", modifyURL, payload, utils.HTTPOptions{
		Headers: headers,
		QueryParams: map[string]string{
			"isSingle": "true",
		},
	}, []int{http.StatusOK, http.StatusCreated, http.StatusNoContent}, "SyncUpdateMRBindingRemote")
	if err != nil {
		log.Printf("[SyncUpdateMRBinding] Remote modify failed: %v", err)
		return err
	}

	return nil
}

// SyncDeleteMRBindingRemote 在三方系统中删除 MR 触发关联
func (c *HTTPClient) SyncDeleteMRBindingRemote(ctx context.Context, scheme *models.ExecutionScheme, headers map[string]string) error {
	if scheme == nil || scheme.MRBindingID == "" {
		return nil
	}

	pipelineBusinessID := c.lookupPipelineBusinessID(scheme.LocalPipelineID, true)

	if c.cfg.EnableAPIGAuth {
		log.Printf("[SyncDeleteMRBinding] Using APIG Token Authentication to delete MR binding %s", scheme.MRBindingID)
		if err := c.SyncDeleteMRBindingAPIG(ctx, pipelineBusinessID, scheme.MRBindingID); err != nil {
			log.Printf("[SyncDeleteMRBinding] Failed to delete mr binding %s via APIG: %v\n", scheme.MRBindingID, err)
			return fmt.Errorf("删除三方 MR 触发关联失败: %w", err)
		}
	} else {
		apiURLStr := c.cfg.GetMRBindingsURL
		if apiURLStr != "" {
			deleteURL := strings.TrimSuffix(apiURLStr, "/") + "/delete"
			_, err := c.sendRequest(ctx, "DELETE", deleteURL, nil, utils.HTTPOptions{
				Headers: headers,
				QueryParams: map[string]string{
					"pipelineId": pipelineBusinessID,
					"configId":   scheme.MRBindingID,
					"isSingle":   "true",
				},
			}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted, http.StatusNotFound}, "SyncDeleteMRBinding")
			if err != nil {
				log.Printf("[SyncDeleteMRBinding] Failed to delete mr binding %s: %v\n", scheme.MRBindingID, err)
				return fmt.Errorf("删除三方 MR 触发关联失败: %w", err)
			}
		}
	}

	if c.store != nil && scheme.ID != 0 {
		if err := c.store.UpdateSchemeFields(scheme.ID, map[string]interface{}{
			"mr_trigger":      false,
			"mr_binding_id":   "",
			"mr_binding_name": "",
		}); err != nil {
			log.Printf("[SyncDeleteMRBinding] Warning: failed clearing MR binding fields on scheme %d: %v", scheme.ID, err)
		}
	}
	scheme.MRBindingID = ""
	scheme.MRBindingName = ""
	scheme.MRTrigger = false
	return nil
}

// FetchRemoteMRBindings 从三方系统获取指定流水线的 MR 绑定列表
func (c *HTTPClient) FetchRemoteMRBindings(ctx context.Context, pipelineBusinessID string, headers map[string]string) ([]models.MRBinding, error) {
	var (
		body []byte
		err  error
	)
	if c.cfg.EnableAPIGAuth {
		apiURLStr := c.cfg.APIG.ResolveRouteURL(models.APIGRouteMRBinding)
		if apiURLStr == "" {
			return nil, fmt.Errorf("apig.mr_binding_url (or apig.base_url) not configured")
		}
		body, err = c.sendAPIGRequest(ctx, apigDomainPipeline, "GET", apiURLStr, nil, utils.HTTPOptions{
			QueryParams: map[string]string{"pipelineId": pipelineBusinessID},
		}, []int{http.StatusOK}, "APIGFetchMRBindings")
	} else {
		apiURLStr := c.cfg.GetMRBindingsURL
		if apiURLStr == "" {
			return nil, fmt.Errorf("get_mr_bindings_url not configured")
		}
		body, err = c.sendRequest(ctx, "GET", apiURLStr, nil, utils.HTTPOptions{
			Headers:     headers,
			QueryParams: map[string]string{"pipelineId": pipelineBusinessID},
		}, []int{http.StatusOK}, "FetchMRBindings")
	}
	if err != nil {
		return nil, err
	}

	var remoteResp struct {
		Status    string          `json:"status"`
		Message   string          `json:"message"`
		ErrorCode string          `json:"error_code"`
		ErrorMsg  string          `json:"error_msg"`
		Result    json.RawMessage `json:"result"`
	}

	if err := json.Unmarshal(body, &remoteResp); err != nil {
		log.Printf("[FetchMRBindings] Failed to parse JSON: %v, Body: %s", err, string(body))
		return nil, fmt.Errorf("failed to parse remote response JSON: %v", err)
	}

	if remoteResp.ErrorCode != "" {
		return nil, fmt.Errorf("remote API returned error %s: %s", remoteResp.ErrorCode, remoteResp.ErrorMsg)
	}
	if remoteResp.Status != "" && !strings.EqualFold(remoteResp.Status, "success") && !strings.EqualFold(remoteResp.Status, "ok") {
		if remoteResp.Message != "" {
			return nil, fmt.Errorf("remote API returned status %s: %s", remoteResp.Status, remoteResp.Message)
		}
		return nil, fmt.Errorf("remote API returned status: %s", remoteResp.Status)
	}

	// 兼容 APIG 响应信封无 status 字段（{"result":[...]}），但要求 result 字段必须存在
	trimmedResult := strings.TrimSpace(string(remoteResp.Result))
	if trimmedResult == "" {
		if remoteResp.Status == "" {
			return nil, fmt.Errorf("remote API response missing result field")
		}
		return nil, nil
	}
	if trimmedResult == "null" {
		return nil, nil
	}

	var bindings []models.MRBinding
	if err := json.Unmarshal(remoteResp.Result, &bindings); err != nil {
		log.Printf("[FetchMRBindings] Failed to parse result array: %v, Body: %s", err, string(body))
		return nil, fmt.Errorf("failed to parse remote MR bindings result: %w", err)
	}

	return bindings, nil
}
