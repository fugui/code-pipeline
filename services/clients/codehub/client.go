package codehub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// Client 定义 CodeHub Git 托管平台客户端接口
type Client interface {
	GetMrListFromGitRemote(ctx context.Context, projectID, repoName string, contextHeaders map[string]string) ([]GitMr, error)
	CreateRemoteRepo(ctx context.Context, name, groupPath string, groupID uint, tags, description string) (uint, string, string, error)
	GetRemoteRepoDetail(ctx context.Context, projectID string) (*RemoteRepoDetail, error)
	GetRemoteMrSetting(ctx context.Context, projectID string) (*RemoteMrSetting, error)
	CreateRemoteBranch(ctx context.Context, projectID, branchName, ref string) error
	DeleteRemoteBranch(ctx context.Context, projectID, branchName string) error
	ConfigureBranchProtection(ctx context.Context, projectID, branchPattern string) error
	GetRemoteProjectBranchCount(ctx context.Context, projectID string) (int, error)
	GetRemoteBranchesDetail(ctx context.Context, projectID string, branchCount int) ([]RemoteBranchDetail, error)
	GetRemoteGroupDetails(ctx context.Context, fullPath string) (uint, error)
	GetRemoteSubgroups(ctx context.Context, groupID uint) ([]RemoteSubgroup, error)
	GetRemoteProjects(ctx context.Context, groupID uint) ([]RemoteProject, error)
	ConfigureRemoteACL(ctx context.Context, targetType, targetID, principalType, principalID string, accessLevel int) error
	GetRemoteRepoMembers(ctx context.Context, projectID string) ([]RemoteRepoMember, error)
}

// HTTPClient 为 CodeHub 平台客户端的默认 HTTP 实现
type HTTPClient struct {
	cfg        models.CodeHubConfig
	httpClient *http.Client
}

// NewHTTPClient 构造注入 CodeHubConfig 与 *http.Client 的客户端实例
func NewHTTPClient(cfg models.CodeHubConfig, httpClient *http.Client) *HTTPClient {
	return &HTTPClient{
		cfg:        cfg,
		httpClient: httpClient,
	}
}

func (c *HTTPClient) baseURL() (string, error) {
	base := strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/")
	if base == "" {
		return "", fmt.Errorf("codehub.base_url is not configured")
	}
	return base, nil
}

func (c *HTTPClient) buildHeaders(withJSONContentType bool, extra map[string]string) map[string]string {
	reqHeaders := make(map[string]string, len(c.cfg.Headers)+len(extra)+2)
	for k, v := range c.cfg.Headers {
		reqHeaders[k] = v
	}
	reqHeaders["Accept"] = "application/json"
	if withJSONContentType {
		reqHeaders["Content-Type"] = "application/json"
	}
	for k, v := range extra {
		reqHeaders[k] = v
	}
	return reqHeaders
}

func (c *HTTPClient) sendRequest(ctx context.Context, method, rawURL string, payload interface{}, opt utils.HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, error) {
	return utils.SendHTTPRequestWithClient(ctx, c.httpClient, method, rawURL, payload, opt, expectedStatuses, contextMsg)
}

// FormatTagList 将输入的标签字符串格式化为可直接嵌入 JSON 数组的带引号字符串切片 (例如 `"A","B","CodeShield"`)
func FormatTagList(tags string) string {
	tags = strings.TrimSpace(tags)
	var rawItems []string

	if tags != "" {
		if strings.HasPrefix(tags, "[") && strings.HasSuffix(tags, "]") {
			var jsonList []string
			if err := json.Unmarshal([]byte(tags), &jsonList); err == nil {
				rawItems = jsonList
			} else {
				trimmed := strings.TrimSuffix(strings.TrimPrefix(tags, "["), "]")
				rawItems = strings.FieldsFunc(trimmed, func(r rune) bool {
					return r == ',' || r == '，' || r == '\n' || r == '\t'
				})
			}
		} else {
			rawItems = strings.FieldsFunc(tags, func(r rune) bool {
				return r == ',' || r == '，' || r == '\n' || r == '\t'
			})
		}
	}

	var items []string
	seen := make(map[string]bool)

	for _, item := range rawItems {
		trimmed := strings.TrimSpace(item)
		trimmed = strings.Trim(trimmed, "\"'`")
		if trimmed != "" && !seen[strings.ToLower(trimmed)] {
			seen[strings.ToLower(trimmed)] = true
			items = append(items, fmt.Sprintf("%q", trimmed))
		}
	}

	if !seen["codeshield"] {
		items = append(items, fmt.Sprintf("%q", "CodeShield"))
	}

	return strings.Join(items, ",")
}
