package pipeline

import (
	"context"
	"net/http"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// TokenProvider 提供 APIG 鉴权请求头
type TokenProvider interface {
	GetAPIGHeaders(ctx context.Context) (map[string]string, error)
}

// Store 封装流水线外部客户端所需的持久层读写回调，避免客户端直接依赖全局 DB
type Store interface {
	FindUserForOperator(uid uint, email, username string) (*models.User, error)
	FindPipelineByID(id uint, unscoped bool) (*models.Pipeline, error)
	FindRepositoryByID(id uint) (*models.Repository, error)
	FindSchemeCheckerByRepoID(repoID uint) (taskID, taskName string, err error)
	UpdateRepoCheckerTask(repoID uint, taskID, taskName string) error
	ResetRepoCheckerTaskByTaskID(taskID string) error
	CountRemainingSchemesForCheckerTask(taskID string, excludeSchemeID uint) (int64, error)
	UpdateSchemeFields(schemeID uint, fields map[string]interface{}) error
}

// Client 定义三方流水线与代码检查平台客户端契约
type Client interface {
	ResolveOperatorIdentifier(ctx context.Context) string
	FetchRemotePipelineInfo(ctx context.Context, pipelineID string, headers map[string]string) (*models.Pipeline, error)
	FetchRemoteExecutionSchemes(ctx context.Context, pipelineBusinessID string, headers map[string]string) ([]models.RemoteExecutionScheme, error)
	FetchRemoteExecutionPlans(ctx context.Context, pipelineBusinessID string, headers map[string]string) ([]models.RemoteExecutionPlan, error)
	BuildCheckerTaskPayloadMap(repoURL, branch, languages, taskName string) (map[string]interface{}, error)
	CreateCheckerTaskStep(ctx context.Context, repoURL, branch, languages, taskName string, headers map[string]string) (string, error)
	SyncUpdateCheckerTaskRemote(ctx context.Context, taskID, taskName, repoURL, branch, languages string, headers map[string]string) (string, error)
	QueryCheckerTaskInfo(ctx context.Context, taskName string, headers map[string]string) ([]models.CheckerTaskInfo, error)
	GetCheckerTaskName(ctx context.Context, searchName, taskID string, headers map[string]string) (string, error)
	CreateMRBindingStep(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID, repoURL string, headers map[string]string) (string, error)
	SyncUpdateMRBindingRemote(ctx context.Context, scheme *models.ExecutionScheme, repoURL string, headers map[string]string) error
	SyncUpdateExecutionSchemeRemote(ctx context.Context, scheme *models.ExecutionScheme, repoURL string, headers map[string]string) error
	CreateExecutionPlanStep(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID string, headers map[string]string) (string, error)
	SyncCreateExecutionSchemeRemote(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, headers map[string]string) (string, error)
	SyncDeleteExecutionPlanRemote(ctx context.Context, planID string, headers map[string]string) error
	SyncDeleteCheckerTaskRemote(ctx context.Context, taskID string, headers map[string]string) error
	SyncDeleteExecutionSchemeRemote(ctx context.Context, scheme models.ExecutionScheme, headers map[string]string) error
	SyncDeleteMRBindingRemote(ctx context.Context, scheme *models.ExecutionScheme, headers map[string]string) error
	CheckRepoAuthorized(ctx context.Context, repository string, headers map[string]string) (string, error)
	FetchRemoteMRBindings(ctx context.Context, pipelineBusinessID string, headers map[string]string) ([]models.MRBinding, error)
	GetRepoBranchesRemote(ctx context.Context, repository, authID string, headers map[string]string) ([]string, error)
	SyncRunExecutionSchemeRemote(ctx context.Context, scheme models.ExecutionScheme, headers map[string]string) (string, error)
	CheckWebhookRegistered(ctx context.Context, projectID string, headers map[string]string) (bool, error)
	RegisterWebhook(ctx context.Context, projectID string, headers map[string]string) error
	UpdateRepoSettings(ctx context.Context, projectID string, headers map[string]string) error
}

// HTTPClient 为三方流水线系统的默认 HTTP 实现
type HTTPClient struct {
	cfg            models.PipelineSystemConfig
	tokenProvider  TokenProvider
	store          Store
	httpClient     *http.Client
	codehubLimiter *utils.RateLimiter
	codehubHeaders map[string]string
}

// NewHTTPClient 构造可注入配置、TokenProvider、Store 与 *http.Client 的流水线客户端
func NewHTTPClient(cfg models.PipelineSystemConfig, tokenProvider TokenProvider, store Store, httpClient *http.Client) *HTTPClient {
	return &HTTPClient{
		cfg:           cfg,
		tokenProvider: tokenProvider,
		store:         store,
		httpClient:    httpClient,
	}
}

// SetCodeHubRateLimiter 注入与 CodeHub 客户端共享的托管平台请求限流器（用于 Webhook 与仓设置接口）
func (c *HTTPClient) SetCodeHubRateLimiter(limiter *utils.RateLimiter) {
	c.codehubLimiter = limiter
}

// SetCodeHubHeaders 注入 CodeHub APIG 网关鉴权头（X-Apig-AppCode + private-token），
// 作为 Webhook/仓设置等 CodeHub 接口的默认鉴权基底
func (c *HTTPClient) SetCodeHubHeaders(headers map[string]string) {
	if len(headers) == 0 {
		c.codehubHeaders = nil
		return
	}
	copied := make(map[string]string, len(headers))
	for k, v := range headers {
		copied[k] = v
	}
	c.codehubHeaders = copied
}

// resolveCodeHubHeaders 以注入的 CodeHub 鉴权头为基底，合并调用方显式传入的非空白请求头；
// 即使调用方传入了 Cookie / x-requested-with 等透传头，仍保留 APIG 鉴权头并按小写键去重覆盖。
func (c *HTTPClient) resolveCodeHubHeaders(headers map[string]string) map[string]string {
	if len(c.codehubHeaders) == 0 {
		return headers
	}
	merged := make(map[string]string, len(c.codehubHeaders)+len(headers))
	lowerKeyMap := make(map[string]string, len(c.codehubHeaders)+len(headers))
	for k, v := range c.codehubHeaders {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "" {
			continue
		}
		if prevKey, exists := lowerKeyMap[lk]; exists && prevKey != k {
			delete(merged, prevKey)
		}
		lowerKeyMap[lk] = k
		merged[k] = v
	}
	for k, v := range headers {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "" || strings.TrimSpace(v) == "" {
			continue
		}
		if prevKey, exists := lowerKeyMap[lk]; exists && prevKey != k {
			delete(merged, prevKey)
		}
		lowerKeyMap[lk] = k
		merged[k] = v
	}
	return merged
}

func (c *HTTPClient) waitCodeHubRateLimit(ctx context.Context) error {
	if c.codehubLimiter == nil {
		return nil
	}
	return c.codehubLimiter.Wait(ctx)
}

func (c *HTTPClient) sendRequest(ctx context.Context, method, rawURL string, payload interface{}, opt utils.HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, error) {
	return utils.SendHTTPRequestWithClient(ctx, c.httpClient, method, rawURL, payload, opt, expectedStatuses, contextMsg)
}

func (c *HTTPClient) sendRequestWithMeta(ctx context.Context, method, rawURL string, payload interface{}, opt utils.HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, http.Header, error) {
	return utils.SendHTTPRequestWithMeta(ctx, c.httpClient, method, rawURL, payload, opt, expectedStatuses, contextMsg)
}

func (c *HTTPClient) sendCodeHubRequestWithMeta(ctx context.Context, method, rawURL string, payload interface{}, opt utils.HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, http.Header, error) {
	if err := c.waitCodeHubRateLimit(ctx); err != nil {
		return nil, nil, err
	}
	body, headers, err := c.sendRequestWithMeta(ctx, method, rawURL, payload, opt, expectedStatuses, contextMsg)
	if err != nil && c.codehubLimiter != nil && utils.IsHTTPStatus(err, http.StatusTooManyRequests) {
		c.codehubLimiter.NotifyRateLimited(utils.ParseRetryAfter(headers, time.Now()))
	}
	return body, headers, err
}

func (c *HTTPClient) lookupPipelineBusinessID(localPipelineID uint, allowUnscoped bool) string {
	if c.store == nil || localPipelineID == 0 {
		return ""
	}
	p, err := c.store.FindPipelineByID(localPipelineID, allowUnscoped)
	if err != nil || p == nil {
		return ""
	}
	return p.PipelineID
}
