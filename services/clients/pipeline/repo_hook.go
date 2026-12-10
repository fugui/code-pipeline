package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// FetchRemotePipelineInfo 调用远程接口获取三方流水线元数据
func (c *HTTPClient) FetchRemotePipelineInfo(ctx context.Context, pipelineID string, headers map[string]string) (*models.Pipeline, error) {
	var (
		body []byte
		err  error
	)
	if c.cfg.EnableAPIGAuth {
		apiURLStr := c.cfg.APIG.ResolveRouteURL(models.APIGRoutePipelineDetail)
		if apiURLStr == "" {
			return nil, fmt.Errorf("apig.base_url (or routes.pipeline_detail) not configured")
		}
		// pipeline_cache 域仅需 service_headers（免 x-auth-token）
		body, err = c.sendAPIGRequest(ctx, apigDomainPipelineCache, "GET", apiURLStr, nil, utils.HTTPOptions{
			QueryParams: map[string]string{"pipelineId": pipelineID},
		}, []int{http.StatusOK}, "APIGFetchPipelineInfo")
	} else {
		apiURLStr := c.cfg.GetPipelineURL
		if apiURLStr == "" {
			return nil, fmt.Errorf("get_pipeline_url not configured")
		}
		body, err = c.sendRequest(ctx, "GET", apiURLStr, nil, utils.HTTPOptions{
			Headers:     headers,
			QueryParams: map[string]string{"pipelineId": pipelineID},
		}, []int{http.StatusOK}, "FetchPipelineInfo")
	}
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
