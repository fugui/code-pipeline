package codehub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// CodeHubAPIError 封装 CodeHub api/v4 返回的业务错误码与状态信息
type CodeHubAPIError struct {
	HTTPStatus int
	Code       string
	Title      string
	Message    string
}

func (e *CodeHubAPIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = e.Title
	}
	if e.Code != "" {
		return fmt.Sprintf("codehub API error (status=%d, code=%s): %s", e.HTTPStatus, e.Code, msg)
	}
	return fmt.Sprintf("codehub API error (status=%d): %s", e.HTTPStatus, msg)
}

// IsCodeHubErrorCode 判断错误是否为指定的 CodeHub 业务错误码
func IsCodeHubErrorCode(err error, code string) bool {
	if err == nil || code == "" {
		return false
	}
	var apiErr *CodeHubAPIError
	if errors.As(err, &apiErr) {
		return strings.EqualFold(strings.TrimSpace(apiErr.Code), strings.TrimSpace(code))
	}
	return false
}

// IsUnauthorizedCodeHubErr 判断错误是否为 CodeHub 无写权限错误 (403 CH.00401008)
func IsUnauthorizedCodeHubErr(err error) bool {
	return IsCodeHubErrorCode(err, "CH.00401008")
}

func parseCodeHubError(err error) error {
	if err == nil {
		return nil
	}
	var statusErr *utils.HTTPStatusError
	if !errors.As(err, &statusErr) {
		return err
	}
	apiErr := &CodeHubAPIError{
		HTTPStatus: statusErr.StatusCode,
	}
	if len(statusErr.Body) > 0 {
		var payload struct {
			Code      string `json:"code"`
			ErrorCode string `json:"error_code"`
			Title     string `json:"title"`
			Message   string `json:"message"`
			ErrorMsg  string `json:"error_msg"`
			ErrorText string `json:"error"`
		}
		if uErr := json.Unmarshal(statusErr.Body, &payload); uErr == nil {
			if payload.Code != "" {
				apiErr.Code = payload.Code
			} else {
				apiErr.Code = payload.ErrorCode
			}
			apiErr.Title = payload.Title
			switch {
			case payload.Message != "":
				apiErr.Message = payload.Message
			case payload.ErrorMsg != "":
				apiErr.Message = payload.ErrorMsg
			default:
				apiErr.Message = payload.ErrorText
			}
		}
	}
	return apiErr
}

// Client 定义 CodeHub Git 托管平台客户端接口
type Client interface {
	GetMrListFromGitRemote(ctx context.Context, projectID, repoName string, contextHeaders map[string]string) ([]GitMr, error)
	CreateRemoteRepo(ctx context.Context, name, groupPath string, groupID uint, tags, description string) (uint, string, string, error)
	GetRemoteRepoDetail(ctx context.Context, projectID string) (*RemoteRepoDetail, error)
	GetRemoteMrSetting(ctx context.Context, projectID string) (*RemoteMrSetting, error)
	GetRemoteProtectedBranches(ctx context.Context, projectID string) ([]RemoteProtectedBranch, error)
	GetRemoteVerifyServices(ctx context.Context, projectID string) ([]RemoteVerifyService, error)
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
	body, _, err := c.sendRequestWithMeta(ctx, method, rawURL, payload, opt, expectedStatuses, contextMsg)
	return body, err
}

func (c *HTTPClient) sendRequestWithMeta(ctx context.Context, method, rawURL string, payload interface{}, opt utils.HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, http.Header, error) {
	body, headers, err := utils.SendHTTPRequestWithMeta(ctx, c.httpClient, method, rawURL, payload, opt, expectedStatuses, contextMsg)
	if err != nil {
		return nil, headers, parseCodeHubError(err)
	}
	return body, headers, nil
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
