package codehub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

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

const (
	// ErrCodeNoWritePermission 表示平台账号缺少目标代码仓写权限 (HTTP 403)
	ErrCodeNoWritePermission = "CH.00401008"
	// ErrCodeInvalidParam 表示请求参数校验失败，例如缺少 applied_branches 等必填字段 (HTTP 400)
	ErrCodeInvalidParam = "CH.00401999"
	// ErrCodeProtectedBranchExists 表示保护分支规则已存在冲突 (HTTP 409)
	ErrCodeProtectedBranchExists = "CH.00404001"
	// ErrCodeVerifyServiceProbeError 表示开启 Merge Gate 时回调探活失败 (HTTP 422)
	ErrCodeVerifyServiceProbeError = "CH.00405174"
	// ErrCodeVerifyServiceInvalidURL 表示 Merge Gate verify_url 非法或不可达 (HTTP 422)
	ErrCodeVerifyServiceInvalidURL = "CH.00408040"
)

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
	return IsCodeHubErrorCode(err, ErrCodeNoWritePermission)
}

// IsAuthDeniedErr 判断错误是否为远端鉴权/权限拒绝错误（HTTP 401/403 或 CH.00401008）。
func IsAuthDeniedErr(err error) bool {
	if err == nil {
		return false
	}
	if IsUnauthorizedCodeHubErr(err) {
		return true
	}
	var apiErr *CodeHubAPIError
	if errors.As(err, &apiErr) {
		return apiErr.HTTPStatus == http.StatusUnauthorized || apiErr.HTTPStatus == http.StatusForbidden
	}
	return utils.IsHTTPStatus(err, http.StatusUnauthorized) || utils.IsHTTPStatus(err, http.StatusForbidden)
}

// IsProtectedBranchExistsErr 判断错误是否为保护分支规则已存在冲突 (409 CH.00404001)
func IsProtectedBranchExistsErr(err error) bool {
	return IsCodeHubErrorCode(err, ErrCodeProtectedBranchExists)
}

// IsVerifyServiceProbeErr 判断错误是否为 Merge Gate 回调探活失败 (422 CH.00405174)
func IsVerifyServiceProbeErr(err error) bool {
	return IsCodeHubErrorCode(err, ErrCodeVerifyServiceProbeError)
}

// IsVerifyServiceInvalidURLErr 判断错误是否为 Merge Gate verify_url 非法或不可达 (422 CH.00408040)
func IsVerifyServiceInvalidURLErr(err error) bool {
	return IsCodeHubErrorCode(err, ErrCodeVerifyServiceInvalidURL)
}

// IsTooManyRequestsErr 判断错误是否为远端 HTTP 429 限流错误（兼容 CodeHubAPIError 与 HTTPStatusError）。
func IsTooManyRequestsErr(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *CodeHubAPIError
	if errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusTooManyRequests {
		return true
	}
	return utils.IsHTTPStatus(err, http.StatusTooManyRequests)
}

type execBudgetCtxKey struct{}

type execBudget struct {
	mu        sync.Mutex
	remaining time.Duration
}

func (b *execBudget) remainingDuration() time.Duration {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	rem := b.remaining
	b.mu.Unlock()
	return rem
}

func (b *execBudget) consume(d time.Duration) {
	if b == nil || d <= 0 {
		return
	}
	b.mu.Lock()
	b.remaining -= d
	if b.remaining < 0 {
		b.remaining = 0
	}
	b.mu.Unlock()
}

func (b *execBudget) exhaust() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.remaining = 0
	b.mu.Unlock()
}

// WithExecBudget 为上下文附加纯远端 HTTP 执行时间预算（不包含限流排队与 429 冷却耗时）。
func WithExecBudget(ctx context.Context, budget time.Duration) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if budget <= 0 {
		return ctx
	}
	return context.WithValue(ctx, execBudgetCtxKey{}, &execBudget{remaining: budget})
}

func execBudgetFromContext(ctx context.Context) *execBudget {
	if ctx == nil {
		return nil
	}
	b, _ := ctx.Value(execBudgetCtxKey{}).(*execBudget)
	return b
}

// ExecBudgetExhausted 判断上下文附带的远端纯执行时间预算是否已耗尽；未配置预算时返回 false。
func ExecBudgetExhausted(ctx context.Context) bool {
	b := execBudgetFromContext(ctx)
	if b == nil {
		return false
	}
	return b.remainingDuration() <= 0
}

type repoDetailCacheCtxKey struct{}

type repoDetailCache struct {
	mu    sync.RWMutex
	items map[string]RemoteRepoDetail
}

// WithRepoDetailCache 返回附带单周期仓详情内存缓存的上下文，供同周期跨步骤复用 GetRemoteRepoDetail。
func WithRepoDetailCache(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if repoDetailCacheFromContext(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, repoDetailCacheCtxKey{}, &repoDetailCache{
		items: make(map[string]RemoteRepoDetail),
	})
}

func repoDetailCacheFromContext(ctx context.Context) *repoDetailCache {
	if ctx == nil {
		return nil
	}
	cache, _ := ctx.Value(repoDetailCacheCtxKey{}).(*repoDetailCache)
	return cache
}

func (c *repoDetailCache) get(projectID string) (*RemoteRepoDetail, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	item, ok := c.items[projectID]
	c.mu.RUnlock()
	if !ok {
		return nil, false
	}
	copied := item
	return &copied, true
}

func (c *repoDetailCache) set(projectID string, detail *RemoteRepoDetail) {
	if c == nil || detail == nil {
		return
	}
	c.mu.Lock()
	c.items[projectID] = *detail
	c.mu.Unlock()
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
	ArchiveRemoteRepo(ctx context.Context, projectID string) error
	UnarchiveRemoteRepo(ctx context.Context, projectID string) error
	GetRemoteRepoDetail(ctx context.Context, projectID string) (*RemoteRepoDetail, error)
	UpdateRemoteRepoSecurity(ctx context.Context, projectID string, payload RepoSecurityUpdatePayload) error
	GetRemoteMrSetting(ctx context.Context, projectID string) (*RemoteMrSetting, error)
	UpdateRemoteMrSetting(ctx context.Context, projectID string, patch map[string]interface{}) error
	GetRemoteProtectedBranches(ctx context.Context, projectID string) ([]RemoteProtectedBranch, error)
	GetRemoteVerifyServices(ctx context.Context, projectID string) ([]RemoteVerifyService, error)
	CreateRemoteVerifyService(ctx context.Context, projectID string, input VerifyServicePayload) (*RemoteVerifyService, error)
	UpdateRemoteVerifyService(ctx context.Context, projectID string, serviceID uint, input VerifyServicePayload) (*RemoteVerifyService, error)
	DeleteRemoteVerifyService(ctx context.Context, projectID string, serviceID uint) error
	CreateRemoteBranch(ctx context.Context, projectID, branchName, ref string) error
	DeleteRemoteBranch(ctx context.Context, projectID, branchName string) error
	ConfigureBranchProtection(ctx context.Context, projectID, branchPattern string) error
	CreateEmptyProtectedBranch(ctx context.Context, projectID, branchName string) error
	UpdateProtectedBranch(ctx context.Context, projectID string, req UpdateProtectedBranchInput) error
	GetRemoteProjectBranchCount(ctx context.Context, projectID string) (int, error)
	GetRemoteBranchesDetail(ctx context.Context, projectID string, branchCount int) ([]RemoteBranchDetail, error)
	GetRemoteGroupDetails(ctx context.Context, fullPath string) (uint, error)
	GetRemoteSubgroups(ctx context.Context, groupID uint) ([]RemoteSubgroup, error)
	GetRemoteProjects(ctx context.Context, groupID uint) ([]RemoteProject, error)
	ConfigureRemoteACL(ctx context.Context, targetType, targetID, principalType, principalID string, accessLevel int) error
	GetRemoteRepoMembers(ctx context.Context, projectID string) ([]RemoteRepoMember, error)
	CheckWebhookRegistered(ctx context.Context, projectID string, extraHeaders map[string]string) (bool, error)
	RegisterWebhook(ctx context.Context, projectID string, extraHeaders map[string]string) error
	UpdateRepoSettings(ctx context.Context, projectID string, extraHeaders map[string]string) error
}

// IdentityClientProvider 由支持按调用者身份派生客户端的实现（用于以用户 OAuth 身份调用 CodeHub）。
// 返回的客户端与原实例共享限流器；原实例不受影响。
type IdentityClientProvider interface {
	WithExtraHeaders(extra map[string]string) Client
	WithBaseURL(baseURL string) Client
}

// WithBaseURL 返回覆盖 BaseURL 的新客户端实例（用于用户身份走独立 user_api_base_url）；
// baseURL 为空或与当前相同时返回原实例。限流器与底层 HTTP 客户端共享。
func (c *HTTPClient) WithBaseURL(baseURL string) Client {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" || trimmed == strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/") {
		return c
	}
	cp := *c
	cp.cfg = c.cfg
	cp.cfg.BaseURL = trimmed
	return &cp
}

// WithExtraHeaders 返回以 extra 覆盖/删除默认请求头的新客户端实例：
//   - extra 值非空 → 覆盖同名（大小写不敏感）默认头；
//   - extra 值为空白 → 从默认头中删除该键（例如以 "private-token": "" 移除服务 token，确保用户身份唯一）。
//
// 限流器与底层 HTTP 客户端与原实例共享。
func (c *HTTPClient) WithExtraHeaders(extra map[string]string) Client {
	if len(extra) == 0 {
		return c
	}
	merged := make(map[string]string, len(c.cfg.Headers)+len(extra))
	lowerKeys := make(map[string]string, len(c.cfg.Headers)+len(extra))
	for k, v := range c.cfg.Headers {
		setHeaderCaseInsensitive(merged, lowerKeys, k, v)
	}
	for k, v := range extra {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "" {
			continue
		}
		if strings.TrimSpace(v) == "" {
			if prev, ok := lowerKeys[lk]; ok {
				delete(merged, prev)
				delete(lowerKeys, lk)
			}
			continue
		}
		setHeaderCaseInsensitive(merged, lowerKeys, k, v)
	}
	cp := *c
	cp.cfg = c.cfg
	cp.cfg.Headers = merged
	return &cp
}

// HTTPClient 为 CodeHub 平台客户端的默认 HTTP 实现
type HTTPClient struct {
	cfg         models.CodeHubConfig
	httpClient  *http.Client
	rateLimiter *utils.RateLimiter
}

// NewHTTPClient 构造注入 CodeHubConfig 与 *http.Client 的客户端实例
func NewHTTPClient(cfg models.CodeHubConfig, httpClient *http.Client) *HTTPClient {
	return &HTTPClient{
		cfg:        cfg,
		httpClient: httpClient,
		rateLimiter: utils.NewRateLimiter(utils.RateLimiterOptions{
			PerMinute: cfg.RateLimitPerMinute,
			PerHour:   cfg.RateLimitPerHour,
			HourBurst: cfg.RateLimitHourBurst,
		}),
	}
}

// SetRateLimiter 允许外部注入或与其他客户端共享统一的令牌桶限流器
func (c *HTTPClient) SetRateLimiter(limiter *utils.RateLimiter) {
	c.rateLimiter = limiter
}

// RateLimiter 返回当前客户端使用的令牌桶限流器（未启用时为 nil）
func (c *HTTPClient) RateLimiter() *utils.RateLimiter {
	return c.rateLimiter
}

func (c *HTTPClient) baseURL() (string, error) {
	base := strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/")
	if base == "" {
		return "", fmt.Errorf("codehub.base_url is not configured")
	}
	return base, nil
}

func setHeaderCaseInsensitive(headers, lowerKeyMap map[string]string, key, value string) {
	lk := strings.ToLower(strings.TrimSpace(key))
	if lk == "" {
		return
	}
	if prevKey, exists := lowerKeyMap[lk]; exists && prevKey != key {
		delete(headers, prevKey)
	}
	lowerKeyMap[lk] = key
	headers[key] = value
}

func (c *HTTPClient) buildHeaders(withJSONContentType bool, extra map[string]string) map[string]string {
	reqHeaders := make(map[string]string, len(c.cfg.Headers)+len(extra)+2)
	lowerKeyMap := make(map[string]string, len(c.cfg.Headers)+len(extra)+2)
	for k, v := range c.cfg.Headers {
		setHeaderCaseInsensitive(reqHeaders, lowerKeyMap, k, v)
	}
	setHeaderCaseInsensitive(reqHeaders, lowerKeyMap, "Accept", "application/json")
	if withJSONContentType {
		setHeaderCaseInsensitive(reqHeaders, lowerKeyMap, "Content-Type", "application/json")
	}
	for k, v := range extra {
		if strings.TrimSpace(v) == "" {
			continue
		}
		setHeaderCaseInsensitive(reqHeaders, lowerKeyMap, k, v)
	}
	return reqHeaders
}

func (c *HTTPClient) sendRequest(ctx context.Context, method, rawURL string, payload interface{}, opt utils.HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, error) {
	body, _, err := c.sendRequestWithMeta(ctx, method, rawURL, payload, opt, expectedStatuses, contextMsg)
	return body, err
}

func (c *HTTPClient) sendRequestWithMeta(ctx context.Context, method, rawURL string, payload interface{}, opt utils.HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, http.Header, error) {
	if ExecBudgetExhausted(ctx) {
		return nil, nil, context.DeadlineExceeded
	}
	if c.rateLimiter != nil {
		if err := c.rateLimiter.Wait(ctx); err != nil {
			return nil, nil, err
		}
	}
	reqCtx := ctx
	var cancelReq context.CancelFunc
	budget := execBudgetFromContext(ctx)
	if budget != nil {
		rem := budget.remainingDuration()
		if rem <= 0 {
			return nil, nil, context.DeadlineExceeded
		}
		reqCtx, cancelReq = context.WithTimeout(ctx, rem)
	}
	started := time.Now()
	body, headers, err := utils.SendHTTPRequestWithMeta(reqCtx, c.httpClient, method, rawURL, payload, opt, expectedStatuses, contextMsg)
	if cancelReq != nil {
		reqTimedOut := errors.Is(reqCtx.Err(), context.DeadlineExceeded)
		cancelReq()
		if reqTimedOut {
			budget.exhaust()
		} else {
			budget.consume(time.Since(started))
		}
	}
	if err != nil {
		if c.rateLimiter != nil && utils.IsHTTPStatus(err, http.StatusTooManyRequests) {
			c.rateLimiter.NotifyRateLimited(utils.ParseRetryAfter(headers, time.Now()))
		}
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
