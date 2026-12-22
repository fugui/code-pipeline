package models

import (
	commonModels "code-common/backend/models"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type DatabaseConfig = commonModels.DatabaseConfig

// DefaultAPIGTimeout 定义 APIG 通道及 Token 获取的默认单次 HTTP 超时时间（对齐 ADR-04 D2）
const DefaultAPIGTimeout = 60 * time.Second

// APIG 路由 key 常量（供 APIGConfig.Routes 可选覆写及默认路径派生使用）
const (
	APIGRoutePipelineDetail     = "pipeline_detail"
	APIGRouteExecutionScheme    = "execution_scheme"
	APIGRouteRunExecutionScheme = "run_execution_scheme"
	APIGRouteExecutionPlan      = "execution_plan"
	APIGRouteMRBinding          = "mr_binding"
	APIGRouteCheckerTask        = "checker_task"
	APIGRouteQueryCheckerTask   = "query_checker_task"
	APIGRouteDeleteCheckerTask  = "delete_checker_task"
)

var defaultAPIGRoutePaths = map[string]string{
	APIGRoutePipelineDetail:     "/cd-cloud-pipeline-cache/v2/pipelinecache/pipelineDetail",
	APIGRouteExecutionScheme:    "/cd-cloud-pipeline-exeplan/v2/exescheme",
	APIGRouteRunExecutionScheme: "/cd-cloud-pipeline-exeplan/v2/schemes/execution",
	APIGRouteExecutionPlan:      "/cd-cloud-pipeline-exeplan/v2/exeplan",
	APIGRouteMRBinding:          "/cd-cloud-pipeline-trigger/v2/config/mr",
	APIGRouteCheckerTask:        "/codecheck-portalservice-fusion/rest/v2/pipelineTask",
	APIGRouteQueryCheckerTask:   "/codecheck-portalservice-fusion/rest/v1/tasks",
	APIGRouteDeleteCheckerTask:  "/codecheck-portalservice-fusion/v4/tasks/batch",
}

type APIGConfig struct {
	BaseURL            string            `yaml:"base_url"` // APIG 网关单一事实源基地址（如 https://api-codeartsx.example.com）；未单独覆写时自动派生各路由
	Timeout            time.Duration     `yaml:"timeout"`  // APIG 通道及 Token 获取独立超时时间（默认 60s，与旧通道 http_timeout 隔离）
	TokenURL           string            `yaml:"token_url"`
	TokenAccount       string            `yaml:"token_account"`
	TokenPassword      string            `yaml:"token_password"`
	TokenHeaders       map[string]string `yaml:"token_headers"`
	MRBindingURL       string            `yaml:"mr_binding_url"` // 可选覆写（兼容老配置）；留空基于 base_url 派生
	ServiceHeaders     map[string]string `yaml:"service_headers"`
	CheckerTaskURL     string            `yaml:"checker_task_url"` // 可选覆写（兼容老配置）；留空基于 base_url 派生
	CheckerTaskHeaders map[string]string `yaml:"checker_task_headers"`
	Routes             map[string]string `yaml:"routes"` // 可选路由覆写映射（key 见 APIGRoute* 常量，值支持完整 URL 或以 / 开头的相对路径）
}

// EffectiveTimeout 返回归一化后的 APIG 通道独立超时时间（默认 60s）
func (a APIGConfig) EffectiveTimeout() time.Duration {
	if a.Timeout <= 0 {
		return DefaultAPIGTimeout
	}
	return a.Timeout
}

// EffectiveBaseURL 返回归一化后的 APIG 网关基地址（去除尾斜杠）；
// 若未显式配置 base_url，则向后兼容尝试从带标准 APIG 路径后缀的 mr_binding_url / checker_task_url 反推基地址。
func (a APIGConfig) EffectiveBaseURL() string {
	if base := strings.TrimRight(strings.TrimSpace(a.BaseURL), "/"); base != "" {
		return base
	}
	if raw := strings.TrimRight(strings.TrimSpace(a.MRBindingURL), "/"); raw != "" {
		suffix := defaultAPIGRoutePaths[APIGRouteMRBinding]
		if strings.HasSuffix(raw, suffix) {
			return strings.TrimRight(strings.TrimSuffix(raw, suffix), "/")
		}
	}
	if raw := strings.TrimRight(strings.TrimSpace(a.CheckerTaskURL), "/"); raw != "" {
		suffix := defaultAPIGRoutePaths[APIGRouteCheckerTask]
		if strings.HasSuffix(raw, suffix) {
			return strings.TrimRight(strings.TrimSuffix(raw, suffix), "/")
		}
	}
	return ""
}

// ResolveRouteURL 按「routes 显式覆写 > 兼容老字段（mr_binding_url/checker_task_url）> base_url 自动派生」解析目标 APIG 路由。
func (a APIGConfig) ResolveRouteURL(routeKey string) string {
	if override := strings.TrimSpace(a.Routes[routeKey]); override != "" {
		lower := strings.ToLower(override)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			return strings.TrimRight(override, "/")
		}
		if base := a.EffectiveBaseURL(); base != "" {
			if strings.HasPrefix(override, "/") {
				return base + override
			}
			return base + "/" + override
		}
		return override
	}
	switch routeKey {
	case APIGRouteMRBinding:
		if raw := strings.TrimSpace(a.MRBindingURL); raw != "" {
			return strings.TrimRight(raw, "/")
		}
	case APIGRouteCheckerTask:
		if raw := strings.TrimSpace(a.CheckerTaskURL); raw != "" {
			return strings.TrimRight(raw, "/")
		}
	}
	defaultPath, ok := defaultAPIGRoutePaths[routeKey]
	if !ok {
		return ""
	}
	base := a.EffectiveBaseURL()
	if base == "" {
		return ""
	}
	return base + defaultPath
}

// BenchSyncConfig 配置向 code-bench 单向同步代码的内部 HTTP 客户端参数。
type BenchSyncConfig struct {
	BaseURL    string        `yaml:"base_url"`
	Timeout    time.Duration `yaml:"timeout"`
	RetryCount int           `yaml:"retry_count"`
}

type ServerConfig struct {
	Port            string        `yaml:"port"`
	GinLog          bool          `yaml:"gin_log"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	WriteTimeout    time.Duration `yaml:"write_timeout"`
	WorkerCount     int           `yaml:"worker_count"`
	SandboxDir      string        `yaml:"sandbox_dir"`
	ExecutionLogDir string        `yaml:"execution_log_dir"`
	AutoMigrate     *bool         `yaml:"auto_migrate"`
}

// ShouldAutoMigrate 返回是否在服务启动时自动执行 GORM AutoMigrate（未配置时默认 true）
func (s ServerConfig) ShouldAutoMigrate() bool {
	if s.AutoMigrate == nil {
		return true
	}
	return *s.AutoMigrate
}

type AuthConfig struct {
	StandaloneMode       bool                      `yaml:"standalone_mode"`
	JWTSecret            string                    `yaml:"jwt_secret"`
	PasswordLoginEnabled bool                      `yaml:"password_login_enabled"`
	SystemUserID         uint                      `yaml:"system_user_id"`
	OAuth2               commonModels.OAuth2Config `yaml:"oauth2"`
}

// DefaultPipelineSystemHTTPTimeout 定义三方流水线/APIG 客户端默认 HTTP 超时时间
const DefaultPipelineSystemHTTPTimeout = 60 * time.Second

type PipelineSystemConfig struct {
	EnableAPIGAuth            bool              `yaml:"enable_apig_auth"`
	HTTPTimeout               time.Duration     `yaml:"http_timeout"`
	APIG                      APIGConfig        `yaml:"apig"`
	GetPipelineURL            string            `yaml:"get_pipeline_url"`
	GetExecutionSchemeURL     string            `yaml:"get_execution_scheme_url"`
	CreateExecutionSchemeURL  string            `yaml:"create_execution_scheme_url"`
	CreateExecutionSchemeBody string            `yaml:"create_execution_scheme_body"`
	GetMRBindingsURL          string            `yaml:"get_mr_bindings_url"`
	CreateCheckerTaskURL      string            `yaml:"create_checker_task_url"`
	CreateCheckerTaskBody     string            `yaml:"create_checker_task_body"`
	RepoAuthCheckURL          string            `yaml:"repo_auth_check_url"`
	GetBranchesURL            string            `yaml:"get_branches_url"`
	CreateMRBindingURL        string            `yaml:"create_mr_binding_url"`
	CreateMRBindingBody       string            `yaml:"create_mr_binding_body"`
	QueryCheckerTaskURL       string            `yaml:"query_checker_task_url"`
	DeleteCheckerTaskURL      string            `yaml:"delete_checker_task_url"`
	RunExecutionSchemeURL     string            `yaml:"run_execution_scheme_url"`
	CreateExecutionPlanURL    string            `yaml:"create_execution_plan_url"`
	CreateExecutionPlanBody   string            `yaml:"create_execution_plan_body"`
	GetExecutionPlanURL       string            `yaml:"get_execution_plan_url"`
	RuleSets                  map[string]string `yaml:"rule_sets"`
	PipelineLinkTemplate      string            `yaml:"pipeline_link_template"`
	LinkCheckerTaskURL        string            `yaml:"link_checker_task_url"`
	GetWebhooksURL            string            `yaml:"get_webhooks_url"`          // [兼容别名，已迁至 codehub.get_webhooks_url]
	CreateWebhookURL          string            `yaml:"create_webhook_url"`        // [兼容别名，已迁至 codehub.create_webhook_url]
	CreateWebhookBody         string            `yaml:"create_webhook_body"`       // [兼容别名，已迁至 codehub.create_webhook_body]
	WebhookCallbackURL        string            `yaml:"webhook_callback_url"`      // [兼容别名，已迁至 codehub.webhook_callback_url]
	UpdateRepoSettingsURL     string            `yaml:"update_repo_settings_url"`  // [兼容别名，已迁至 codehub.update_repo_settings_url]
	UpdateRepoSettingsBody    string            `yaml:"update_repo_settings_body"` // [兼容别名，已迁至 codehub.update_repo_settings_body]
	MergeGateCallbackURL      string            `yaml:"merge_gate_callback_url"`
}

// EffectiveHTTPTimeout 返回归一化后的三方流水线 HTTP 客户端超时时间（默认 60s）
func (p PipelineSystemConfig) EffectiveHTTPTimeout() time.Duration {
	if p.HTTPTimeout <= 0 {
		return DefaultPipelineSystemHTTPTimeout
	}
	return p.HTTPTimeout
}

// DefaultCodeHubRateLimitPerMinute 定义 CodeHub 远端接口默认全局调用速率上限（次/分钟）
const DefaultCodeHubRateLimitPerMinute = 300

// DefaultCodeHubRateLimitPerHour 定义 CodeHub 远端接口默认每小时严格调用上限（次/小时，约为单用户 6000 次/小时配额的 80%）
const DefaultCodeHubRateLimitPerHour = 4800

type CodeHubConfig struct {
	BaseURL                 string            `yaml:"base_url"`
	GetMRsURL               string            `yaml:"get_mrs_url"`
	GetMembersURL           string            `yaml:"get_members_url"`
	GetWebhooksURL          string            `yaml:"get_webhooks_url"`          // 可选覆写；留空默认基于 base_url 派生 /projects/{REPO_ID}/hooks
	CreateWebhookURL        string            `yaml:"create_webhook_url"`        // 可选覆写；留空默认基于 base_url 派生 /projects/{REPO_ID}/hooks
	CreateWebhookBody       string            `yaml:"create_webhook_body"`       // 创建 Webhook 的请求 Body 模板
	WebhookCallbackURL      string            `yaml:"webhook_callback_url"`      // 本平台接收 Webhook 事件的回调 URL
	UpdateRepoSettingsURL   string            `yaml:"update_repo_settings_url"`  // 可选覆写；留空默认基于 base_url 派生 /projects/{REPO_ID}/merge_requests/setting
	UpdateRepoSettingsBody  string            `yaml:"update_repo_settings_body"` // 可选；修改代码仓设置的请求 Body 模板
	Headers                 map[string]string `yaml:"headers"`
	CreateRepoBody          string            `yaml:"create_repo_body"`
	CreateBranchBody        string            `yaml:"create_branch_body"`
	ConfigureProtectionBody string            `yaml:"configure_protection_body"`
	ConfigureACLBody        string            `yaml:"configure_acl_body"`
	StorageSizeUnit         string            `yaml:"storage_size_unit"`
	ProtectPushLevels       string            `yaml:"protect_push_levels"`
	ProtectMergeLevels      string            `yaml:"protect_merge_levels"`
	ServiceAccountName      string            `yaml:"service_account_name"`
	RateLimitPerMinute      int               `yaml:"rate_limit_per_minute"`
	RateLimitPerHour        int               `yaml:"rate_limit_per_hour"`
	RateLimitHourBurst      int               `yaml:"rate_limit_hour_burst"`
}

// DefaultCodeHubOAuthRefreshBefore 定义 access_token 过期前多久触发主动刷新（默认 7 天）
const DefaultCodeHubOAuthRefreshBefore = 168 * time.Hour

// DefaultCodeHubOAuthCITokenTTL 定义换发 CodeHub CI token 的期望有效期（服务端上限 30 分钟）
const DefaultCodeHubOAuthCITokenTTL = 30 * time.Minute

// CodeHubOAuthConfig 配置 CodeHub OAuth2 用户授权（授权码模式）与用户身份调用。
// 仅在 enabled=true 且必填项齐备时启用；否则全部调用回落 codehub.headers 服务 token（现状）。
type CodeHubOAuthConfig struct {
	Enabled          bool              `yaml:"enabled"`
	ClientID         string            `yaml:"client_id"`                      // CodeHub 应用注册后的 Application ID
	ClientSecret     string            `yaml:"client_secret"`                  // 仅服务端保存，严禁出参/入库
	AuthorizeURL     string            `yaml:"authorize_url"`                  // 浏览器可达的 CodeHub web 域授权端点
	TokenURL         string            `yaml:"token_url"`                      // token 端点基地址，实际请求 {token_url}/oauth/token
	RedirectURL      string            `yaml:"redirect_url"`                   // 回调地址，必须与应用注册值逐字一致
	EncKey           string            `yaml:"enc_key"`                        // 32 字节 base64，凭证加密密钥（openssl rand -base64 32）
	RefreshBefore    time.Duration     `yaml:"refresh_before"`                 // 过期前多久触发主动刷新
	CITokenTTL       time.Duration     `yaml:"ci_token_ttl"`                   // CI token 期望有效期（上限 30m）
	UserAPIBaseURL   string            `yaml:"user_api_base_url"`              // 可选：用户身份调用的 API 基地址；空=与 codehub.base_url 相同
	EncStr           string            `yaml:"enc_str"`                        // CI token 换发所需（安全认证中心注册获取）
	ResourceType     string            `yaml:"resource_type"`                  // 仓库级授权资源类型（CodeHub 文档固定 project；配置 resources 后缺省即 project）
	Resources        []string          `yaml:"resources"`                      // 仓库级授权仓库 path 清单（如 CMC/demo1）；配置后 authorize 携带 resource_type/resources，token 才能用于 ci_tokens
	KeepServiceToken bool              `yaml:"keep_service_token_with_bearer"` // true=Bearer 与 private-token 并存（V1 验证用）
	TokenHeaders     map[string]string `yaml:"token_headers"`                  // oauth/token 请求的额外网关头（APIG 通道需 X-Apig-AppCode）
}

// ComplianceConfig 配置合规巡检并发、快照保留周期与定时调度窗口。
type ComplianceConfig struct {
	AuditConcurrency      int    `yaml:"audit_concurrency"`
	SnapshotRetentionDays int    `yaml:"snapshot_retention_days"`
	SchedulerEnabled      bool   `yaml:"scheduler_enabled"`
	ScheduleTime          string `yaml:"schedule_time"`
}

// DefaultMrEventRetentionDays 定义 MR 实时事件流默认后台自动保留天数。
const DefaultMrEventRetentionDays = 15

// DefaultExemptRepoTags 返回系统默认的公共/工具/验证仓标准豁免标签列表（每次返回新切片防止外部篡改）。
func DefaultExemptRepoTags() []string {
	return []string{
		"tool", "verify", "validation", "demo", "sandbox", "common", "infra",
		"工具仓", "验证仓", "构建", "公共", "接口", "文档",
	}
}

// EffectiveExemptRepoTags 返回生效的标准豁免标签列表（nil receiver 安全）。
func (c *Config) EffectiveExemptRepoTags() []string {
	if c != nil && len(c.Governance.ExemptRepoTags) > 0 {
		out := make([]string, len(c.Governance.ExemptRepoTags))
		copy(out, c.Governance.ExemptRepoTags)
		return out
	}
	return DefaultExemptRepoTags()
}

// GovernanceConfig 配置代码仓治理专项的灰度开关、豁免标签、分支清理白名单与生命周期阈值。
type GovernanceConfig struct {
	RemoteArchiveEnabled           bool     `yaml:"remote_archive_enabled"`
	ExemptRepoTags                 []string `yaml:"exempt_repo_tags"`
	BranchCleanupWhitelist         []string `yaml:"branch_cleanup_whitelist"`
	BranchCleanupConcurrency       int      `yaml:"branch_cleanup_concurrency"`
	UnmergedCandidateDays          int      `yaml:"unmerged_candidate_days"`
	OverdueEscalationCooldownHours int      `yaml:"overdue_escalation_cooldown_hours"`
	ExemptionRemindDays            []int    `yaml:"exemption_remind_days"`
	DailySnapshotRetentionDays     int      `yaml:"daily_snapshot_retention_days"`
	MrEventRetentionDays           int      `yaml:"mr_event_retention_days"`
}

// EffectiveMrEventRetentionDays 返回 MR 实时事件流后台自动保留天数（nil 或 0 回退默认 15 天；负数表示显式关闭返回 0）。
func (c *Config) EffectiveMrEventRetentionDays() int {
	if c == nil || c.Governance.MrEventRetentionDays == 0 {
		return DefaultMrEventRetentionDays
	}
	if c.Governance.MrEventRetentionDays < 0 {
		return 0
	}
	return c.Governance.MrEventRetentionDays
}

// NotificationConfig 配置站内通知的可插拔外部 Webhook 推送通道。
type NotificationConfig struct {
	WebhookEnabled bool              `yaml:"webhook_enabled"`
	WebhookURL     string            `yaml:"webhook_url"`
	WebhookTimeout time.Duration     `yaml:"webhook_timeout"`
	WebhookHeaders map[string]string `yaml:"webhook_headers"`
}

type StarSmartSheetConfig struct {
	QueryURL      string `yaml:"query_url"`       // Star smartSheet 查询 API (含 {PAGE_SIZE}/{PAGE_NUMBER} 占位符)
	ApplicationID string `yaml:"application_id"`  // Star smartSheet 应用 ID
	BusinessID    string `yaml:"business_id"`     // 业务 ID
	TableDefineID string `yaml:"table_define_id"` // 表单定义 ID
	PageSize      int    `yaml:"page_size"`       // 每页条数
}

type Config struct {
	Server         ServerConfig         `yaml:"server"`
	Database       DatabaseConfig       `yaml:"database"`
	Auth           AuthConfig           `yaml:"auth"`
	PipelineSystem PipelineSystemConfig `yaml:"pipeline_system"`
	CodeHub        CodeHubConfig        `yaml:"codehub"`
	StarSmartSheet StarSmartSheetConfig `yaml:"star_smart_sheet"`
	BenchSync      BenchSyncConfig      `yaml:"bench_sync"`
	Compliance     ComplianceConfig     `yaml:"compliance"`
	Governance     GovernanceConfig     `yaml:"governance"`
	Notification   NotificationConfig   `yaml:"notification"`
	CodeHubOAuth   CodeHubOAuthConfig   `yaml:"codehub_oauth"`
}

// EffectiveCodeHubConfig 返回归一化后的 CodeHub 配置副本，并向后兼容老的 pipeline_system.* Webhook/仓设置配置项。
func (c *Config) EffectiveCodeHubConfig() CodeHubConfig {
	if c == nil {
		return CodeHubConfig{}
	}
	ch := c.CodeHub
	if strings.TrimSpace(ch.GetWebhooksURL) == "" {
		ch.GetWebhooksURL = c.PipelineSystem.GetWebhooksURL
	}
	if strings.TrimSpace(ch.CreateWebhookURL) == "" {
		ch.CreateWebhookURL = c.PipelineSystem.CreateWebhookURL
	}
	if strings.TrimSpace(ch.CreateWebhookBody) == "" {
		ch.CreateWebhookBody = c.PipelineSystem.CreateWebhookBody
	}
	if strings.TrimSpace(ch.WebhookCallbackURL) == "" {
		ch.WebhookCallbackURL = c.PipelineSystem.WebhookCallbackURL
	}
	if strings.TrimSpace(ch.UpdateRepoSettingsURL) == "" {
		ch.UpdateRepoSettingsURL = c.PipelineSystem.UpdateRepoSettingsURL
	}
	if strings.TrimSpace(ch.UpdateRepoSettingsBody) == "" {
		ch.UpdateRepoSettingsBody = c.PipelineSystem.UpdateRepoSettingsBody
	}
	return ch
}

// EffectiveCodeHubOAuthConfig 返回归一化后的 CodeHub OAuth 配置副本：
// UserAPIBaseURL 为空时自动回落至 EffectiveCodeHubConfig().BaseURL，并补齐默认周期阈值。
func (c *Config) EffectiveCodeHubOAuthConfig() CodeHubOAuthConfig {
	if c == nil {
		return CodeHubOAuthConfig{
			RefreshBefore: DefaultCodeHubOAuthRefreshBefore,
			CITokenTTL:    DefaultCodeHubOAuthCITokenTTL,
			ResourceType:  DefaultCodeHubOAuthResourceType,
		}
	}
	oauthCfg := c.CodeHubOAuth
	if strings.TrimSpace(oauthCfg.UserAPIBaseURL) == "" {
		oauthCfg.UserAPIBaseURL = strings.TrimSpace(c.EffectiveCodeHubConfig().BaseURL)
	}
	if oauthCfg.RefreshBefore <= 0 {
		oauthCfg.RefreshBefore = DefaultCodeHubOAuthRefreshBefore
	}
	if oauthCfg.CITokenTTL <= 0 {
		oauthCfg.CITokenTTL = DefaultCodeHubOAuthCITokenTTL
	}
	oauthCfg.ResourceType = strings.TrimSpace(oauthCfg.ResourceType)
	if oauthCfg.ResourceType == "" {
		oauthCfg.ResourceType = DefaultCodeHubOAuthResourceType
	}
	if len(c.CodeHubOAuth.Resources) > 0 {
		copied := make([]string, len(c.CodeHubOAuth.Resources))
		copy(copied, c.CodeHubOAuth.Resources)
		oauthCfg.Resources = copied
	}
	if len(c.CodeHubOAuth.TokenHeaders) > 0 {
		copied := make(map[string]string, len(c.CodeHubOAuth.TokenHeaders))
		for k, v := range c.CodeHubOAuth.TokenHeaders {
			copied[k] = v
		}
		oauthCfg.TokenHeaders = copied
	}
	return oauthCfg
}

var AppConfig Config

func LoadConfig(filename string) error {
	data, err := os.ReadFile(filename)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(data, &AppConfig); err != nil {
		return err
	}

	applyDefaults()

	if AppConfig.PipelineSystem.CreateMRBindingURL == "" &&
		(!AppConfig.PipelineSystem.EnableAPIGAuth || AppConfig.PipelineSystem.APIG.ResolveRouteURL(APIGRouteMRBinding) == "") {
		return fmt.Errorf("pipeline_system.create_mr_binding_url is required")
	}
	if AppConfig.PipelineSystem.CreateMRBindingBody == "" {
		return fmt.Errorf("pipeline_system.create_mr_binding_body is required")
	}
	if AppConfig.PipelineSystem.CreateExecutionSchemeURL == "" &&
		(!AppConfig.PipelineSystem.EnableAPIGAuth || AppConfig.PipelineSystem.APIG.ResolveRouteURL(APIGRouteExecutionScheme) == "") {
		return fmt.Errorf("pipeline_system.create_execution_scheme_url is required")
	}
	if AppConfig.PipelineSystem.CreateExecutionSchemeBody == "" {
		return fmt.Errorf("pipeline_system.create_execution_scheme_body is required")
	}
	if AppConfig.PipelineSystem.CreateExecutionPlanURL == "" {
		return fmt.Errorf("pipeline_system.create_execution_plan_url is required")
	}
	if AppConfig.PipelineSystem.CreateExecutionPlanBody == "" {
		return fmt.Errorf("pipeline_system.create_execution_plan_body is required")
	}
	if AppConfig.PipelineSystem.GetExecutionPlanURL == "" {
		return fmt.Errorf("pipeline_system.get_execution_plan_url is required")
	}
	if AppConfig.CodeHub.BaseURL == "" {
		return fmt.Errorf("codehub.base_url is required")
	}
	if AppConfig.CodeHub.CreateRepoBody == "" {
		return fmt.Errorf("codehub.create_repo_body is required")
	}
	if AppConfig.CodeHub.CreateBranchBody == "" {
		return fmt.Errorf("codehub.create_branch_body is required")
	}
	if AppConfig.CodeHub.ConfigureACLBody == "" {
		return fmt.Errorf("codehub.configure_acl_body is required")
	}

	if err := validateCodeHubOAuth(&AppConfig.CodeHubOAuth); err != nil {
		return err
	}

	return nil
}

// validateCodeHubOAuth 在启用 OAuth 用户身份时校验必填配置、密钥格式与端点 URL 合法性（fail-fast）。
func validateCodeHubOAuth(cfg *CodeHubOAuthConfig) error {
	if !cfg.Enabled {
		return nil
	}
	missing := make([]string, 0, 6)
	if strings.TrimSpace(cfg.ClientID) == "" {
		missing = append(missing, "client_id")
	}
	if strings.TrimSpace(cfg.ClientSecret) == "" {
		missing = append(missing, "client_secret")
	}
	if strings.TrimSpace(cfg.AuthorizeURL) == "" {
		missing = append(missing, "authorize_url")
	}
	if strings.TrimSpace(cfg.TokenURL) == "" {
		missing = append(missing, "token_url")
	}
	if strings.TrimSpace(cfg.RedirectURL) == "" {
		missing = append(missing, "redirect_url")
	}
	if strings.TrimSpace(cfg.EncKey) == "" {
		missing = append(missing, "enc_key")
	}
	if len(missing) > 0 {
		return fmt.Errorf("codehub_oauth.enabled=true but missing required fields: %s", strings.Join(missing, ", "))
	}

	rawKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cfg.EncKey))
	if err != nil || len(rawKey) != 32 {
		return fmt.Errorf("codehub_oauth.enc_key must be base64-encoded 32 bytes")
	}

	for _, ep := range []struct {
		name string
		raw  string
	}{
		{"authorize_url", cfg.AuthorizeURL},
		{"token_url", cfg.TokenURL},
		{"redirect_url", cfg.RedirectURL},
	} {
		if err := validateHTTPURL(ep.raw); err != nil {
			return fmt.Errorf("codehub_oauth.%s is invalid: %w", ep.name, err)
		}
	}
	if strings.TrimSpace(cfg.UserAPIBaseURL) != "" {
		if err := validateHTTPURL(cfg.UserAPIBaseURL); err != nil {
			return fmt.Errorf("codehub_oauth.user_api_base_url is invalid: %w", err)
		}
	}
	if strings.TrimSpace(cfg.ResourceType) != "" && !IsValidCodeHubOAuthResourceType(cfg.ResourceType) {
		return fmt.Errorf("codehub_oauth.resource_type is invalid: must contain only letters, digits, '-' or '_' (max 64 chars)")
	}
	if len(cfg.Resources) > 0 {
		seen := make(map[string]struct{}, len(cfg.Resources))
		totalLen := 0
		uniqueCount := 0
		for i, raw := range cfg.Resources {
			if !IsValidCodeHubOAuthResource(raw) {
				return fmt.Errorf("codehub_oauth.resources[%d] (%q) is invalid", i, raw)
			}
			item := strings.TrimSpace(raw)
			if _, dup := seen[item]; dup {
				continue
			}
			seen[item] = struct{}{}
			if uniqueCount > 0 {
				totalLen++ // 逗号分隔符
			}
			totalLen += len(item)
			uniqueCount++
		}
		if totalLen > MaxCodeHubOAuthGrantedResourcesLen {
			return fmt.Errorf("codehub_oauth.resources total length exceeds %d", MaxCodeHubOAuthGrantedResourcesLen)
		}
	}
	return nil
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return fmt.Errorf("must be a valid http:// or https:// URL")
	}
	return nil
}

func applyDefaults() {
	if AppConfig.Server.Port == "" {
		AppConfig.Server.Port = ":8082"
	}
	if AppConfig.Server.ReadTimeout == 0 {
		AppConfig.Server.ReadTimeout = 120 * time.Second
	}
	if AppConfig.Server.WriteTimeout == 0 {
		AppConfig.Server.WriteTimeout = 120 * time.Second
	}
	if AppConfig.Server.WorkerCount <= 0 {
		AppConfig.Server.WorkerCount = 4
	}
	if AppConfig.Server.SandboxDir == "" {
		AppConfig.Server.SandboxDir = "./workspace"
	}
	if AppConfig.Server.ExecutionLogDir == "" {
		AppConfig.Server.ExecutionLogDir = "logs"
	}
	if AppConfig.Auth.SystemUserID == 0 {
		AppConfig.Auth.SystemUserID = 1
	}
	if AppConfig.Auth.JWTSecret == "" {
		randomBytes := make([]byte, 32)
		if _, err := rand.Read(randomBytes); err != nil {
			log.Fatalf("Failed to generate random JWT secret: %v", err)
		}
		AppConfig.Auth.JWTSecret = hex.EncodeToString(randomBytes)
		log.Println("[Auth] WARNING: jwt_secret not configured. Using ephemeral random secret.")
	}
	AppConfig.CodeHub = AppConfig.EffectiveCodeHubConfig()
	if strings.TrimSpace(AppConfig.CodeHub.GetMRsURL) == "" {
		if base := strings.TrimRight(strings.TrimSpace(AppConfig.CodeHub.BaseURL), "/"); base != "" {
			AppConfig.CodeHub.GetMRsURL = base + "/projects/{REPO_ID}/merge_requests"
		} else {
			AppConfig.CodeHub.GetMRsURL = "http://192.168.56.18:9080/api/v1/projects/{REPO_ID}/merge_requests"
		}
	}
	if AppConfig.CodeHub.Headers == nil {
		AppConfig.CodeHub.Headers = map[string]string{
			"Accept":       "application/json",
			"Content-Type": "application/json",
		}
	}
	if AppConfig.StarSmartSheet.PageSize <= 0 {
		AppConfig.StarSmartSheet.PageSize = 50
	}
	if AppConfig.BenchSync.Timeout <= 0 {
		AppConfig.BenchSync.Timeout = 10 * time.Second
	}
	if AppConfig.BenchSync.RetryCount <= 0 {
		AppConfig.BenchSync.RetryCount = 2
	}
	if AppConfig.CodeHub.StorageSizeUnit == "" {
		AppConfig.CodeHub.StorageSizeUnit = "mb"
	}
	if AppConfig.CodeHub.ProtectMergeLevels == "" {
		AppConfig.CodeHub.ProtectMergeLevels = "35,40,50"
	}
	if AppConfig.CodeHub.RateLimitPerMinute == 0 {
		AppConfig.CodeHub.RateLimitPerMinute = DefaultCodeHubRateLimitPerMinute
	}
	if AppConfig.CodeHub.RateLimitPerHour == 0 {
		AppConfig.CodeHub.RateLimitPerHour = DefaultCodeHubRateLimitPerHour
	}
	if AppConfig.Compliance.AuditConcurrency <= 0 {
		AppConfig.Compliance.AuditConcurrency = 10
	}
	if AppConfig.Compliance.SnapshotRetentionDays <= 0 {
		AppConfig.Compliance.SnapshotRetentionDays = 90
	}
	if AppConfig.Compliance.ScheduleTime == "" {
		AppConfig.Compliance.ScheduleTime = "02:00"
	}
	if len(AppConfig.Governance.ExemptRepoTags) == 0 {
		AppConfig.Governance.ExemptRepoTags = DefaultExemptRepoTags()
	}
	if len(AppConfig.Governance.BranchCleanupWhitelist) == 0 {
		AppConfig.Governance.BranchCleanupWhitelist = []string{"master", "main", "develop", "release/*", "hotfix/*"}
	}
	if AppConfig.Governance.BranchCleanupConcurrency <= 0 {
		AppConfig.Governance.BranchCleanupConcurrency = 5
	}
	if AppConfig.Governance.UnmergedCandidateDays <= 0 {
		AppConfig.Governance.UnmergedCandidateDays = 365
	}
	if AppConfig.Governance.OverdueEscalationCooldownHours <= 0 {
		AppConfig.Governance.OverdueEscalationCooldownHours = 72
	}
	if len(AppConfig.Governance.ExemptionRemindDays) == 0 {
		AppConfig.Governance.ExemptionRemindDays = []int{7, 3}
	}
	if AppConfig.Governance.DailySnapshotRetentionDays <= 0 {
		AppConfig.Governance.DailySnapshotRetentionDays = 180
	}
	if AppConfig.Governance.MrEventRetentionDays == 0 {
		AppConfig.Governance.MrEventRetentionDays = DefaultMrEventRetentionDays
	}
	if AppConfig.Notification.WebhookTimeout <= 0 {
		AppConfig.Notification.WebhookTimeout = 5 * time.Second
	}
	if AppConfig.CodeHubOAuth.RefreshBefore <= 0 {
		AppConfig.CodeHubOAuth.RefreshBefore = DefaultCodeHubOAuthRefreshBefore
	}
	if AppConfig.CodeHubOAuth.CITokenTTL <= 0 {
		AppConfig.CodeHubOAuth.CITokenTTL = DefaultCodeHubOAuthCITokenTTL
	}
	if strings.TrimSpace(AppConfig.CodeHubOAuth.ResourceType) == "" {
		AppConfig.CodeHubOAuth.ResourceType = DefaultCodeHubOAuthResourceType
	}
}
