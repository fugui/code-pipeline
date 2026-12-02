package codehub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"code-pipeline/utils"
)

// RemoteSubgroup 远程子群组
type RemoteSubgroup struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	FullPath string `json:"full_path"`
}

// RemoteProject 远程项目
type RemoteProject struct {
	ID            uint   `json:"id"`
	Name          string `json:"name"`
	SSHURL        string `json:"ssh_url"`
	HTTPURL       string `json:"http_url"`
	SSHURLToRepo  string `json:"ssh_url_to_repo"`
	HTTPURLToRepo string `json:"http_url_to_repo"`
	Archived      bool   `json:"archived"`
}

// GetRemoteGroupDetails 获取远程 Group 详情，用于转换本地 ID 为 CodeHub 真实 ID
func (c *HTTPClient) GetRemoteGroupDetails(ctx context.Context, fullPath string) (uint, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return 0, err
	}
	apiURL := fmt.Sprintf("%s/groups?search=%s&all_available=true", baseURL, url.QueryEscape(fullPath))

	reqHeaders := make(map[string]string, len(c.cfg.Headers))
	for k, v := range c.cfg.Headers {
		reqHeaders[k] = v
	}

	body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
		Headers: reqHeaders,
	}, []int{http.StatusOK}, "GetRemoteGroupDetails")
	if err != nil {
		return 0, fmt.Errorf("failed to fetch group details: %w", err)
	}

	type GroupDetail struct {
		ID       uint   `json:"id"`
		FullPath string `json:"full_path"`
	}

	type WrappedResp struct {
		Status string        `json:"status"`
		Result []GroupDetail `json:"result"`
	}

	var resp WrappedResp
	if err := json.Unmarshal(body, &resp); err == nil && resp.Status == "success" {
		for _, g := range resp.Result {
			if g.FullPath == fullPath {
				return g.ID, nil
			}
		}
		if len(resp.Result) > 0 {
			return resp.Result[0].ID, nil
		}
		return 0, fmt.Errorf("group not found with full_path: %s", fullPath)
	}

	var list []GroupDetail
	if err := json.Unmarshal(body, &list); err != nil {
		return 0, fmt.Errorf("failed to parse group details list JSON: %w", err)
	}

	for _, g := range list {
		if g.FullPath == fullPath {
			return g.ID, nil
		}
	}
	if len(list) > 0 {
		return list[0].ID, nil
	}

	return 0, fmt.Errorf("group not found with full_path: %s", fullPath)
}

// GetRemoteSubgroups 获取远程子群组列表 (支持多页合并)
func (c *HTTPClient) GetRemoteSubgroups(ctx context.Context, groupID uint) ([]RemoteSubgroup, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}

	var allSubgroups []RemoteSubgroup
	page := 1
	perPage := 100

	for {
		apiURL := fmt.Sprintf("%s/groups/%d/subgroups?all_available=true&page=%d&per_page=%d", baseURL, groupID, page, perPage)

		reqHeaders := make(map[string]string, len(c.cfg.Headers))
		for k, v := range c.cfg.Headers {
			reqHeaders[k] = v
		}

		body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
			Headers: reqHeaders,
		}, []int{http.StatusOK}, "GetRemoteSubgroups")
		if err != nil {
			return nil, fmt.Errorf("failed to fetch remote subgroups page %d: %w", page, err)
		}

		type WrappedResp struct {
			Status string           `json:"status"`
			Result []RemoteSubgroup `json:"result"`
		}

		var pageList []RemoteSubgroup
		var resp WrappedResp
		if err := json.Unmarshal(body, &resp); err == nil && resp.Status == "success" {
			pageList = resp.Result
		} else {
			var list []RemoteSubgroup
			if err := json.Unmarshal(body, &list); err != nil {
				return nil, fmt.Errorf("failed to parse subgroups JSON at page %d: %w", page, err)
			}
			pageList = list
		}

		if len(pageList) == 0 {
			break
		}

		allSubgroups = append(allSubgroups, pageList...)
		if len(pageList) < perPage {
			break
		}
		page++
	}

	return allSubgroups, nil
}

// GetRemoteProjects 获取群组下的远程项目列表 (支持多页合并)
func (c *HTTPClient) GetRemoteProjects(ctx context.Context, groupID uint) ([]RemoteProject, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}

	var allProjects []RemoteProject
	page := 1
	perPage := 100

	for {
		apiURL := fmt.Sprintf("%s/groups/%d/projects?all_available=true&page=%d&per_page=%d", baseURL, groupID, page, perPage)

		reqHeaders := make(map[string]string, len(c.cfg.Headers))
		for k, v := range c.cfg.Headers {
			reqHeaders[k] = v
		}

		body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
			Headers: reqHeaders,
		}, []int{http.StatusOK}, "GetRemoteProjects")
		if err != nil {
			return nil, fmt.Errorf("failed to fetch remote projects page %d: %w", page, err)
		}

		type WrappedResp struct {
			Status string          `json:"status"`
			Result []RemoteProject `json:"result"`
		}

		var pageList []RemoteProject
		var resp WrappedResp
		if err := json.Unmarshal(body, &resp); err == nil && resp.Status == "success" {
			pageList = resp.Result
		} else {
			var list []RemoteProject
			if err := json.Unmarshal(body, &list); err != nil {
				return nil, fmt.Errorf("failed to parse projects JSON at page %d: %w", page, err)
			}
			pageList = list
		}

		if len(pageList) == 0 {
			break
		}

		allProjects = append(allProjects, pageList...)
		if len(pageList) < perPage {
			break
		}
		page++
	}

	return allProjects, nil
}
