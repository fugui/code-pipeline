package codehub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"code-pipeline/utils"
)

// RemoteBranchDetail 用于分支大盘审计的分支详情
type RemoteBranchDetail struct {
	Name           string    `json:"name"`
	LastCommitHash string    `json:"last_commit_hash"`
	LastCommitTime time.Time `json:"last_commit_time"`
	LastAuthor     string    `json:"last_author"`
	IsMerged       bool      `json:"is_merged"`
	IsProtected    bool      `json:"is_protected"`
}

// CreateRemoteBranch 在远程 Git 平台创建分支
func (c *HTTPClient) CreateRemoteBranch(ctx context.Context, projectID, branchName, ref string) error {
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}
	apiURL := fmt.Sprintf("%s/projects/%s/branches", baseURL, projectID)

	payload, err := utils.RenderJSONTemplate(c.cfg.CreateBranchBody, map[string]string{
		"BRANCH_NAME": branchName,
		"SOURCE_REF":  ref,
	})
	if err != nil {
		return fmt.Errorf("failed to render create branch template: %w", err)
	}

	_, err = c.sendRequest(ctx, "POST", apiURL, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated, http.StatusAccepted}, "CreateRemoteBranch")
	if err != nil {
		return fmt.Errorf("failed to create remote branch: %w", err)
	}
	return nil
}

// DeleteRemoteBranch 在远程 Git 平台物理删除指定分支
func (c *HTTPClient) DeleteRemoteBranch(ctx context.Context, projectID, branchName string) error {
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}
	encodedBranch := url.PathEscape(branchName)
	apiURL := fmt.Sprintf("%s/projects/%s/repository/branches/%s", baseURL, projectID, encodedBranch)

	_, err = c.sendRequest(ctx, "DELETE", apiURL, nil, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted}, "DeleteRemoteBranch")
	if err != nil {
		return fmt.Errorf("failed to delete remote branch %s: %w", branchName, err)
	}
	return nil
}

// ConfigureBranchProtection 在远程 Git 平台设置保护分支规则
func (c *HTTPClient) ConfigureBranchProtection(ctx context.Context, projectID, branchPattern string) error {
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}
	apiURL := fmt.Sprintf("%s/projects/%s/protected_branches", baseURL, projectID)

	payload, err := utils.RenderJSONTemplate(c.cfg.ConfigureProtectionBody, map[string]string{
		"BRANCH_PATTERN": branchPattern,
	})
	if err != nil {
		return fmt.Errorf("failed to render branch protection template: %w", err)
	}

	_, err = c.sendRequest(ctx, "POST", apiURL, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent}, "ConfigureBranchProtection")
	if err != nil {
		return fmt.Errorf("failed to configure branch protection: %w", err)
	}
	return nil
}

// GetRemoteProjectBranchCount 获取特定代码仓的分支总数
func (c *HTTPClient) GetRemoteProjectBranchCount(ctx context.Context, projectID string) (int, error) {
	detail, err := c.GetRemoteRepoDetail(ctx, projectID)
	if err != nil {
		return 0, err
	}
	return detail.BranchCount, nil
}

// GetRemoteBranchesDetail 分页获取包含最后 Commit 信息的全量分支明细
func (c *HTTPClient) GetRemoteBranchesDetail(ctx context.Context, projectID string, branchCount int) ([]RemoteBranchDetail, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}

	perPage := 100
	totalPages := 1
	if branchCount > 0 {
		totalPages = (branchCount + perPage - 1) / perPage
	}

	reqHeaders := c.buildHeaders(true, nil)
	var allBranches []RemoteBranchDetail

	for page := 1; page <= totalPages; page++ {
		apiURL := fmt.Sprintf("%s/projects/%s/repository/branches?page=%d&per_page=%d", baseURL, projectID, page, perPage)

		body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
			Headers: reqHeaders,
		}, []int{http.StatusOK}, "GetRemoteBranchesDetail")
		if err != nil {
			return nil, err
		}

		type CodehubBranchResp struct {
			Name      string `json:"name"`
			Merged    bool   `json:"merged"`
			Protected bool   `json:"protected"`
			Commit    struct {
				ID            string    `json:"id"`
				CommittedDate time.Time `json:"committed_date"`
				AuthorName    string    `json:"author_name"`
			} `json:"commit"`
		}

		type RemoteResp struct {
			Status string              `json:"status"`
			Result []CodehubBranchResp `json:"result"`
		}

		var pageItems []CodehubBranchResp
		var resp RemoteResp
		if err := json.Unmarshal(body, &resp); err == nil && resp.Status == "success" {
			pageItems = resp.Result
		} else {
			var list []CodehubBranchResp
			if err := json.Unmarshal(body, &list); err != nil {
				return nil, fmt.Errorf("failed to parse page %d branches JSON: %w", page, err)
			}
			pageItems = list
		}

		for _, item := range pageItems {
			allBranches = append(allBranches, RemoteBranchDetail{
				Name:           item.Name,
				LastCommitHash: item.Commit.ID,
				LastCommitTime: item.Commit.CommittedDate,
				LastAuthor:     item.Commit.AuthorName,
				IsMerged:       item.Merged,
				IsProtected:    item.Protected,
			})
		}

		if len(pageItems) < perPage {
			break
		}
	}

	return allBranches, nil
}
