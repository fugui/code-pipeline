package pipeline

import (
	"context"
	"net/http"
	"strings"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// TokenProvider 提供 APIG 鉴权 Token 获取与 401 失效清缓存能力
type TokenProvider interface {
	GetToken(ctx context.Context) (string, error)
	ResetTokenCache()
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
}

// HTTPClient 为三方流水线系统的默认 HTTP 实现
type HTTPClient struct {
	cfg            models.PipelineSystemConfig
	tokenProvider  TokenProvider
	store          Store
	httpClient     *http.Client
	apigHTTPClient *http.Client
}

// NewHTTPClient 构造可注入配置、TokenProvider、Store 与 *http.Client 的流水线客户端
func NewHTTPClient(cfg models.PipelineSystemConfig, tokenProvider TokenProvider, store Store, httpClient *http.Client) *HTTPClient {
	return &HTTPClient{
		cfg:            cfg,
		tokenProvider:  tokenProvider,
		store:          store,
		httpClient:     httpClient,
		apigHTTPClient: httpClient,
	}
}

// SetAPIGHTTPClient 为 APIG 通道设置独立的 *http.Client（与旧通道 http_timeout 解耦）
func (c *HTTPClient) SetAPIGHTTPClient(client *http.Client) {
	c.apigHTTPClient = client
}

func (c *HTTPClient) effectiveAPIGHTTPClient() *http.Client {
	if c.apigHTTPClient != nil {
		return c.apigHTTPClient
	}
	return c.httpClient
}

func (c *HTTPClient) sendRequest(ctx context.Context, method, rawURL string, payload interface{}, opt utils.HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, error) {
	return utils.SendHTTPRequestWithClient(ctx, c.httpClient, method, rawURL, payload, opt, expectedStatuses, contextMsg)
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

func (c *HTTPClient) lookupPipelineOwnerID(localPipelineID uint) string {
	if c.store == nil || localPipelineID == 0 {
		return ""
	}
	p, err := c.store.FindPipelineByID(localPipelineID, false)
	if err != nil || p == nil {
		return ""
	}
	return p.OwnerID
}

func getHeaderCaseInsensitive(headers map[string]string, target string) string {
	for k, v := range headers {
		if strings.EqualFold(k, target) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func schemeNameForLog(scheme *models.ExecutionScheme) string {
	if scheme == nil {
		return ""
	}
	return scheme.Name
}
