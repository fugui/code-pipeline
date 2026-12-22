package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"

	"golang.org/x/sync/singleflight"
)

// OAuthProvider 与模型的 provider 取值保持一致
const OAuthProvider = models.OAuthProviderCodeHub

// oauthStateTTL 定义授权 state 一次性票据的有效期
const oauthStateTTL = 10 * time.Minute

// oauthMaxRefreshFailures 定义连续刷新失败多少次后置 invalid 并停止自动刷新
const oauthMaxRefreshFailures = 3

// oauthTokenFetchPath 定义 CodeHub OAuth token 端点相对 TokenURL 的路径
const oauthTokenFetchPath = "/oauth/token"

// ErrOAuthUnavailable 表示用户未授权、凭证已失效或刷新失败，调用方应回落服务 token。
var ErrOAuthUnavailable = svcerr.ErrOAuthUnavailable

// ErrInvalidOAuthResources 表示授权仓库级资源列表超出长度限制或格式非法。
var ErrInvalidOAuthResources = errors.New("invalid codehub oauth resources")

// OAuthAuthorizeOptions 封装生成 CodeHub 授权跳转地址的可选参数。
type OAuthAuthorizeOptions struct {
	ReturnTo  string
	Resources []string
	Popup     bool
}

// OAuthCallbackResult 封装 OAuth 回调换发结果（含安全回跳路径、已授权仓库清单与弹窗模式标记）。
type OAuthCallbackResult struct {
	UserID           uint
	ReturnTo         string
	GrantedResources []string
	Popup            bool
}

// oauthStateEntry 授权流程中的 state 一次性票据
type oauthStateEntry struct {
	UserID    uint
	ReturnTo  string
	Resources string // 本次授权申请的仓库 path（逗号分隔，空=未申请仓库级授权）
	Popup     bool   // true=弹窗模式，回调返回同源通知 HTML 并自动关闭
	ExpiresAt time.Time
}

// oauthTokenResponse 兼容 CodeHub oauth/token 的两种响应形态：
// 平铺字段（标准 OAuth2）与 {status, result:{...}} 包裹（对齐 APIGTokenResponse 先例）。
type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Status       string `json:"status"`
	Result       *struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
	} `json:"result"`
}

func (r *oauthTokenResponse) normalized() (access, refresh, tokenType string, expiresIn int64) {
	if r.Result != nil && r.AccessToken == "" {
		return r.Result.AccessToken, r.Result.RefreshToken, r.Result.TokenType, r.Result.ExpiresIn
	}
	return r.AccessToken, r.RefreshToken, r.TokenType, r.ExpiresIn
}

// OAuthTokenManager 管理用户 CodeHub OAuth 凭证：授权换发、AES-GCM 加密存储、按需与后台刷新、CI token 换发。
// 是全平台用户 CodeHub 凭证的唯一持有者；code-bench/code-shield 只允许接触按任务换发的短期 CI token。
type OAuthTokenManager struct {
	cfg        models.CodeHubOAuthConfig
	repo       repositories.OAuthTokenRepository
	httpClient *http.Client
	now        func() time.Time

	mu       sync.Mutex
	states   map[string]oauthStateEntry
	failures map[uint]int

	g singleflight.Group

	stopCh   chan struct{}
	stopOnce sync.Once
	stopDone chan struct{}
	bgMu     sync.Mutex
	started  bool
}

// NewOAuthTokenManager 构造注入配置、仓储与 HTTP 客户端的 OAuthTokenManager
func NewOAuthTokenManager(cfg models.CodeHubOAuthConfig, repo repositories.OAuthTokenRepository, httpClient *http.Client) *OAuthTokenManager {
	return &OAuthTokenManager{
		cfg:        cfg,
		repo:       repo,
		httpClient: httpClient,
		now:        time.Now,
		states:     make(map[string]oauthStateEntry),
		failures:   make(map[uint]int),
		stopCh:     make(chan struct{}),
		stopDone:   make(chan struct{}),
	}
}

// Enabled 返回 OAuth 功能是否可用（配置开关开启且仓储就绪）
func (m *OAuthTokenManager) Enabled() bool {
	return m != nil && m.cfg.Enabled && m.repo != nil
}

// StartBackground 启动后台 token 刷新协程（nil/未启用时为空操作，多次调用幂等）
func (m *OAuthTokenManager) StartBackground(ctx context.Context) {
	if !m.Enabled() {
		return
	}
	m.bgMu.Lock()
	if m.started {
		m.bgMu.Unlock()
		return
	}
	select {
	case <-m.stopCh:
		m.bgMu.Unlock()
		return
	default:
	}
	m.started = true
	m.bgMu.Unlock()
	go m.refreshLoop(ctx)
}

// Stop 通知后台刷新协程退出并等待结束（未启用、未启动或重复调用均安全且不死锁）
func (m *OAuthTokenManager) Stop() {
	if m == nil {
		return
	}
	m.bgMu.Lock()
	started := m.started
	m.bgMu.Unlock()
	m.stopOnce.Do(func() { close(m.stopCh) })
	if started {
		<-m.stopDone
	}
}

// sanitizeReturnTo 校验回调回跳路径，仅允许单个 '/' 开头的站内相对路径，防止开放重定向与头部注入。
func sanitizeReturnTo(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 512 {
		return ""
	}
	if strings.ContainsAny(trimmed, "\r\n\x00\\") {
		return ""
	}
	if !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return ""
	}
	return u.RequestURI()
}

// BuildAuthorizeURL 生成带一次性 state 的 CodeHub 授权跳转地址
func (m *OAuthTokenManager) BuildAuthorizeURL(ctx context.Context, userID uint) (string, error) {
	return m.BuildAuthorizeURLWithReturnTo(ctx, userID, "")
}

// BuildAuthorizeURLWithReturnTo 生成带一次性 state（可选绑定站内回跳路径）的 CodeHub 授权跳转地址。
// 仓库级授权资源取配置 codehub_oauth.resources（见 BuildAuthorizeURLWithResources）。
func (m *OAuthTokenManager) BuildAuthorizeURLWithReturnTo(ctx context.Context, userID uint, returnTo string) (string, error) {
	return m.BuildAuthorizeURLWithResources(ctx, userID, returnTo, nil)
}

// sanitizeGrantResources 规范化仓库 path 清单：去空白、去重、按统一规则拦截非法字符与路径穿越。
func sanitizeGrantResources(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		r = strings.TrimSpace(r)
		if !models.IsValidCodeHubOAuthResource(r) {
			continue
		}
		if _, dup := seen[r]; dup {
			continue
		}
		seen[r] = struct{}{}
		out = append(out, r)
	}
	return out
}

// grantResourceType 返回仓库级授权的 resource_type（配置缺省时取 CodeHub 固定值 project）
func (m *OAuthTokenManager) grantResourceType() string {
	if t := strings.TrimSpace(m.cfg.ResourceType); t != "" {
		return t
	}
	return models.DefaultCodeHubOAuthResourceType
}

// BuildAuthorizeURLWithResources 生成授权跳转地址；resources 非空时申请仓库级授权
// （authorize URL 携带 resource_type/resources，token 关联仓库信息后才能用于 ci_tokens 换发）。
// resources 传 nil 时回落配置 codehub_oauth.resources；传空切片表示显式不申请仓库级授权。
func (m *OAuthTokenManager) BuildAuthorizeURLWithResources(ctx context.Context, userID uint, returnTo string, resources []string) (string, error) {
	return m.BuildAuthorizeURLWithOptions(ctx, userID, OAuthAuthorizeOptions{
		ReturnTo:  returnTo,
		Resources: resources,
	})
}

// BuildAuthorizeURLWithOptions 按选项生成带一次性 state 的 CodeHub 授权跳转地址（支持弹窗模式与仓库级资源覆盖）。
func (m *OAuthTokenManager) BuildAuthorizeURLWithOptions(_ context.Context, userID uint, opts OAuthAuthorizeOptions) (string, error) {
	if !m.Enabled() {
		return "", ErrOAuthUnavailable
	}
	resources := opts.Resources
	if resources == nil {
		resources = m.cfg.Resources
	}
	grantResources := sanitizeGrantResources(resources)
	grantJoined := strings.Join(grantResources, ",")
	if len(grantJoined) > models.MaxCodeHubOAuthGrantedResourcesLen {
		return "", fmt.Errorf("%w: total length %d exceeds limit %d", ErrInvalidOAuthResources, len(grantJoined), models.MaxCodeHubOAuthGrantedResourcesLen)
	}

	stateBytes := make([]byte, 16)
	if _, err := rand.Read(stateBytes); err != nil {
		return "", fmt.Errorf("failed to generate state: %w", err)
	}
	state := hex.EncodeToString(stateBytes)
	safeReturnTo := sanitizeReturnTo(opts.ReturnTo)

	m.mu.Lock()
	// 顺带清理过期 state，防止 map 无界增长
	now := m.now()
	for k, e := range m.states {
		if now.After(e.ExpiresAt) {
			delete(m.states, k)
		}
	}
	m.states[state] = oauthStateEntry{
		UserID:    userID,
		ReturnTo:  safeReturnTo,
		Resources: grantJoined,
		Popup:     opts.Popup,
		ExpiresAt: now.Add(oauthStateTTL),
	}
	m.mu.Unlock()

	q := url.Values{}
	q.Set("client_id", m.cfg.ClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", m.cfg.RedirectURL)
	q.Set("state", state)
	if len(grantResources) > 0 {
		q.Set("resource_type", m.grantResourceType())
		q.Set("resources", grantJoined)
	}
	sep := "?"
	if strings.Contains(m.cfg.AuthorizeURL, "?") {
		sep = "&"
	}
	return m.cfg.AuthorizeURL + sep + q.Encode(), nil
}

// ConsumeStateDetailed 原子消费一次性 state 票据，返回完整绑定上下文（含回跳路径、仓库清单与弹窗模式标记）。
func (m *OAuthTokenManager) ConsumeStateDetailed(state string) (*OAuthCallbackResult, bool) {
	if m == nil {
		return nil, false
	}
	userID, returnTo, resources, popup, ok := m.consumeStateEntry(state)
	if !ok {
		return nil, false
	}
	return &OAuthCallbackResult{
		UserID:           userID,
		ReturnTo:         returnTo,
		GrantedResources: models.ParseCodeHubOAuthResources(resources),
		Popup:            popup,
	}, true
}

// ConsumeState 原子消费一次性 state 票据，返回绑定的用户 ID 与可选安全回跳路径。
func (m *OAuthTokenManager) ConsumeState(state string) (uint, string, bool) {
	res, ok := m.ConsumeStateDetailed(state)
	if !ok {
		return 0, "", false
	}
	return res.UserID, res.ReturnTo, true
}

// ExchangeCallback 校验 state 并以授权码换发 token，加密落库后返回授权用户 ID。
// state 仅消费一次；无效/过期一律返回错误且不区分原因细节。
func (m *OAuthTokenManager) ExchangeCallback(ctx context.Context, code, state string) (uint, error) {
	userID, _, err := m.ExchangeCallbackWithReturnTo(ctx, code, state)
	return userID, err
}

// ExchangeCallbackWithReturnTo 校验 state 并以授权码换发 token，加密落库后返回授权用户 ID 与安全回跳路径。
// 落库 GrantedResources 记录 state 绑定的仓库级授权资源清单（审计与 ci_tokens 前置校验依据）。
func (m *OAuthTokenManager) ExchangeCallbackWithReturnTo(ctx context.Context, code, state string) (uint, string, error) {
	res, err := m.ExchangeCallbackDetailed(ctx, code, state)
	if err != nil {
		if res != nil {
			return 0, res.ReturnTo, err
		}
		return 0, "", err
	}
	return res.UserID, res.ReturnTo, nil
}

// ExchangeCallbackDetailed 校验 state 并以授权码换发 token，加密落库后返回完整回调结果（含安全回跳路径与已授权仓库清单）。
func (m *OAuthTokenManager) ExchangeCallbackDetailed(ctx context.Context, code, state string) (*OAuthCallbackResult, error) {
	if !m.Enabled() {
		return nil, ErrOAuthUnavailable
	}
	userID, returnTo, grantedResources, popup, ok := m.consumeStateEntry(state)
	if !ok {
		return nil, fmt.Errorf("invalid oauth state")
	}
	res := &OAuthCallbackResult{
		UserID:           userID,
		ReturnTo:         returnTo,
		GrantedResources: models.ParseCodeHubOAuthResources(grantedResources),
		Popup:            popup,
	}
	if strings.TrimSpace(code) == "" {
		return res, fmt.Errorf("missing oauth code")
	}

	tokenResp, err := m.requestToken(ctx, map[string]string{
		"grant_type":    "authorization_code",
		"code":          code,
		"client_id":     m.cfg.ClientID,
		"client_secret": m.cfg.ClientSecret,
		"redirect_uri":  m.cfg.RedirectURL,
	})
	if err != nil {
		return res, err
	}

	if err := m.persistTokens(ctx, userID, tokenResp, grantedResources); err != nil {
		return res, err
	}
	return res, nil
}

// ResolveAccessToken 返回用户可用的 CodeHub access_token。
// source ∈ {"cache","refreshed"}；未授权/失效返回 ErrOAuthUnavailable（调用方回落服务 token）。
func (m *OAuthTokenManager) ResolveAccessToken(ctx context.Context, userID uint) (token, source string, err error) {
	if !m.Enabled() {
		return "", "", ErrOAuthUnavailable
	}
	rec, rErr := m.repo.FindByUser(ctx, userID, OAuthProvider)
	if rErr != nil {
		if errors.Is(rErr, repositories.ErrNotFound) {
			return "", "", ErrOAuthUnavailable
		}
		return "", "", fmt.Errorf("failed to query oauth token: %w", rErr)
	}
	if rec.Status != models.OAuthTokenStatusActive {
		return "", "", ErrOAuthUnavailable
	}

	now := m.now()
	if now.Add(m.cfg.RefreshBefore).Before(rec.ExpiresAt) {
		plain, dErr := utils.DecryptAESGCM(rec.AccessTokenEnc, m.cfg.EncKey)
		if dErr != nil {
			// 解密失败属于永久性错误（密钥轮换/密文损坏），立即置 invalid 便于用户重新授权
			if uErr := m.repo.UpdateStatus(ctx, rec.ID, models.OAuthTokenStatusInvalid, "decrypt failed"); uErr != nil {
				log.Printf("[OAuthTokenManager] Failed to mark token invalid after decrypt error for user %d: %v", userID, uErr)
			}
			return "", "", fmt.Errorf("failed to decrypt access token: %w", dErr)
		}
		return plain, "cache", nil
	}

	// 进入刷新窗口或已过期：singleflight 防并发重复刷新；脱离单次请求取消以防连带拖垮同用户并发请求
	v, vErr, _ := m.g.Do(fmt.Sprintf("oauth-refresh-%d", userID), func() (interface{}, error) {
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return m.refreshRecord(refreshCtx, rec)
	})
	if vErr != nil {
		// 解密失败属于永久性错误（密钥轮换/密文损坏），计入失败以尽快置 invalid
		if strings.Contains(vErr.Error(), "failed to decrypt") {
			m.mu.Lock()
			m.failures[userID] = oauthMaxRefreshFailures
			m.mu.Unlock()
			if uErr := m.repo.UpdateStatus(ctx, rec.ID, models.OAuthTokenStatusInvalid, "decrypt failed"); uErr != nil {
				log.Printf("[OAuthTokenManager] Failed to mark token invalid after decrypt error for user %d: %v", userID, uErr)
			}
			m.mu.Lock()
			delete(m.failures, userID)
			m.mu.Unlock()
		}
		return "", "", vErr
	}
	fresh := v.(*models.UserOAuthToken)
	plain, dErr := utils.DecryptAESGCM(fresh.AccessTokenEnc, m.cfg.EncKey)
	if dErr != nil {
		return "", "", fmt.Errorf("failed to decrypt access token: %w", dErr)
	}
	return plain, "refreshed", nil
}

// Status 返回用户授权状态视图（不含任何 token）
func (m *OAuthTokenManager) Status(ctx context.Context, userID uint) models.UserOAuthStatus {
	view := models.UserOAuthStatus{Enabled: m.Enabled()}
	if !m.Enabled() || userID == 0 {
		return view
	}
	rec, err := m.repo.FindByUser(ctx, userID, OAuthProvider)
	if err != nil {
		return view
	}
	view.Authorized = rec.Status == models.OAuthTokenStatusActive
	view.Status = rec.Status
	view.ExpiresAt = &rec.ExpiresAt
	view.LastRefreshedAt = rec.LastRefreshedAt
	view.LastRefreshError = rec.LastRefreshError
	view.GrantedResources = models.ParseCodeHubOAuthResources(rec.GrantedResources)
	return view
}

// HasGrantedResource 查询用户有效凭证是否包含指定仓库路径的仓库级授权（精确匹配 path）。
func (m *OAuthTokenManager) HasGrantedResource(ctx context.Context, userID uint, resourcePath string) (bool, error) {
	if !m.Enabled() || userID == 0 {
		return false, nil
	}
	target := strings.TrimSpace(resourcePath)
	if target == "" {
		return false, nil
	}
	rec, err := m.repo.FindByUser(ctx, userID, OAuthProvider)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if rec.Status != models.OAuthTokenStatusActive {
		return false, nil
	}
	for _, r := range models.ParseCodeHubOAuthResources(rec.GrantedResources) {
		if r == target {
			return true, nil
		}
	}
	return false, nil
}

// Revoke 用户自助解除授权：删除本地凭证记录（CodeHub 侧撤销需用户自行操作）
func (m *OAuthTokenManager) Revoke(ctx context.Context, userID uint) error {
	if !m.Enabled() {
		return ErrOAuthUnavailable
	}
	m.mu.Lock()
	delete(m.failures, userID)
	m.mu.Unlock()
	return m.repo.Delete(ctx, userID, OAuthProvider)
}

// CreateCIToken 以用户身份为指定仓库换发 30 分钟仓级 CI token（供 code-bench/code-shield 克隆代码）。
// 依赖安全认证中心注册的 enc_str（V3 验证项）。
func (m *OAuthTokenManager) CreateCIToken(ctx context.Context, userID uint, projectID string) (token string, expiresAt time.Time, err error) {
	if !m.Enabled() {
		return "", time.Time{}, ErrOAuthUnavailable
	}
	trimmedProjectID := strings.TrimSpace(projectID)
	if trimmedProjectID == "" {
		return "", time.Time{}, fmt.Errorf("project_id is required")
	}
	if strings.TrimSpace(m.cfg.EncStr) == "" {
		return "", time.Time{}, fmt.Errorf("codehub_oauth.enc_str is not configured (register with security auth center first)")
	}
	access, _, aErr := m.ResolveAccessToken(ctx, userID)
	if aErr != nil {
		return "", time.Time{}, aErr
	}

	base := strings.TrimRight(strings.TrimSpace(m.cfg.UserAPIBaseURL), "/")
	if base == "" {
		return "", time.Time{}, fmt.Errorf("user api base url is not configured")
	}
	endpoint := fmt.Sprintf("%s/projects/%s/ci_tokens", base, url.PathEscape(trimmedProjectID))
	payload := map[string]interface{}{
		"enc_str": m.cfg.EncStr,
		"ttl":     int(m.cfg.CITokenTTL.Seconds()),
	}
	headers := mergeOAuthTokenHeaders(m.cfg)
	for k := range headers {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "private-token" || lk == "authorization" {
			delete(headers, k)
		}
	}
	headers["Authorization"] = "Bearer " + access
	body, reqErr := utils.SendHTTPRequestWithClient(ctx, m.httpClient, http.MethodPost, endpoint, payload,
		utils.HTTPOptions{
			Headers:         headers,
			SuppressBodyLog: true,
		},
		[]int{http.StatusOK, http.StatusCreated}, "CodeHubCreateCIToken")
	if reqErr != nil {
		if rec, rErr := m.repo.FindByUser(ctx, userID, OAuthProvider); rErr == nil && rec != nil && strings.TrimSpace(rec.GrantedResources) == "" {
			return "", time.Time{}, fmt.Errorf("failed to create CI token (hint: user OAuth token has no repository-level granted_resources; re-authorize with resource_type=project and resources): %w", reqErr)
		}
		return "", time.Time{}, fmt.Errorf("failed to create CI token: %w", reqErr)
	}

	var resp struct {
		Token     string `json:"token"`
		ExpiresIn int64  `json:"expires_in"`
		Status    string `json:"status"`
		Result    *struct {
			Token     string `json:"token"`
			ExpiresIn int64  `json:"expires_in"`
		} `json:"result"`
	}
	if jErr := json.Unmarshal(body, &resp); jErr != nil {
		return "", time.Time{}, fmt.Errorf("invalid CI token response: %w", jErr)
	}
	if resp.Result != nil && resp.Token == "" {
		resp.Token = resp.Result.Token
		resp.ExpiresIn = resp.Result.ExpiresIn
	}
	if resp.Token == "" {
		return "", time.Time{}, fmt.Errorf("CI token response has empty token")
	}
	ttl := time.Duration(resp.ExpiresIn) * time.Second
	if ttl <= 0 || ttl > m.cfg.CITokenTTL {
		ttl = m.cfg.CITokenTTL
	}
	return resp.Token, m.now().Add(ttl), nil
}

// consumeStateEntry 原子消费一次性 state 票据，返回绑定的用户 ID、回跳路径、仓库级授权资源清单与弹窗标记
func (m *OAuthTokenManager) consumeStateEntry(state string) (uint, string, string, bool, bool) {
	if strings.TrimSpace(state) == "" {
		return 0, "", "", false, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.states[state]
	if !ok || m.now().After(entry.ExpiresAt) {
		if ok {
			delete(m.states, state)
		}
		return 0, "", "", false, false
	}
	delete(m.states, state)
	return entry.UserID, entry.ReturnTo, entry.Resources, entry.Popup, true
}

// persistTokens 将换发/刷新结果加密落库
func (m *OAuthTokenManager) persistTokens(ctx context.Context, userID uint, resp *oauthTokenResponse, grantedResources string) error {
	access, refresh, tokenType, expiresIn := resp.normalized()
	if strings.TrimSpace(access) == "" {
		return fmt.Errorf("oauth token response has empty access_token")
	}
	if strings.TrimSpace(refresh) == "" {
		return fmt.Errorf("oauth token response has empty refresh_token")
	}
	if expiresIn <= 0 {
		expiresIn = int64((90 * 24 * time.Hour).Seconds()) // 文档默认：access token 有效期 3 个月
	}
	if strings.TrimSpace(tokenType) == "" {
		tokenType = "Bearer"
	}

	accessEnc, err := utils.EncryptAESGCM(access, m.cfg.EncKey)
	if err != nil {
		return fmt.Errorf("failed to encrypt access token: %w", err)
	}
	refreshEnc, err := utils.EncryptAESGCM(refresh, m.cfg.EncKey)
	if err != nil {
		return fmt.Errorf("failed to encrypt refresh token: %w", err)
	}
	now := m.now()
	rec := &models.UserOAuthToken{
		UserID:           userID,
		Provider:         OAuthProvider,
		AccessTokenEnc:   accessEnc,
		RefreshTokenEnc:  refreshEnc,
		TokenType:        tokenType,
		ExpiresAt:        now.Add(time.Duration(expiresIn) * time.Second),
		GrantedResources: grantedResources,
		Status:           models.OAuthTokenStatusActive,
		LastRefreshedAt:  &now,
	}
	if err := m.repo.Upsert(ctx, rec); err != nil {
		return fmt.Errorf("failed to persist oauth token: %w", err)
	}
	m.mu.Lock()
	delete(m.failures, userID)
	m.mu.Unlock()
	if grantedResources != "" {
		log.Printf("[OAuthTokenManager] Stored CodeHub OAuth credential for user %d, granted_resources=%q, expires at %s", userID, grantedResources, rec.ExpiresAt.Format(time.RFC3339))
	} else {
		log.Printf("[OAuthTokenManager] Stored CodeHub OAuth credential for user %d, expires at %s", userID, rec.ExpiresAt.Format(time.RFC3339))
	}
	return nil
}

// requestToken 调用 {token_url}/oauth/token（JSON 请求体，文档样例即 JSON），双形态解析响应。
// 配置了 enc_str 时随请求携带（文档参数列表包含 enc_str：app id 的加密密钥串）。
func (m *OAuthTokenManager) requestToken(ctx context.Context, form map[string]string) (*oauthTokenResponse, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(m.cfg.TokenURL), "/") + oauthTokenFetchPath
	payload := make(map[string]interface{}, len(form)+1)
	for k, v := range form {
		payload[k] = v
	}
	if strings.TrimSpace(m.cfg.EncStr) != "" {
		payload["enc_str"] = m.cfg.EncStr
	}
	body, err := utils.SendHTTPRequestWithClient(ctx, m.httpClient, http.MethodPost, endpoint, payload,
		utils.HTTPOptions{
			Headers:         mergeOAuthTokenHeaders(m.cfg),
			SuppressBodyLog: true,
		},
		[]int{http.StatusOK}, "CodeHubOAuthToken")
	if err != nil {
		return nil, fmt.Errorf("oauth token request failed: %w", err)
	}

	var resp oauthTokenResponse
	if jErr := json.Unmarshal(body, &resp); jErr != nil {
		log.Printf("[OAuthTokenManager] Invalid token response format: %v", jErr)
		return nil, fmt.Errorf("invalid oauth token response format")
	}
	return &resp, nil
}

// mergeOAuthTokenHeaders 组装 oauth/token 请求头：JSON Content-Type + 配置的网关头（如 X-Apig-AppCode）
func mergeOAuthTokenHeaders(cfg models.CodeHubOAuthConfig) map[string]string {
	headers := make(map[string]string, len(cfg.TokenHeaders)+1)
	for k, v := range cfg.TokenHeaders {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			headers[k] = v
		}
	}
	headers["Content-Type"] = "application/json"
	return headers
}

// refreshRecord 用 refresh_token 续期并落库；连续失败 3 次置 invalid
func (m *OAuthTokenManager) refreshRecord(ctx context.Context, rec *models.UserOAuthToken) (*models.UserOAuthToken, error) {
	refreshPlain, err := utils.DecryptAESGCM(rec.RefreshTokenEnc, m.cfg.EncKey)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt refresh token: %w", err)
	}

	resp, reqErr := m.requestToken(ctx, map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": refreshPlain,
		"client_id":     m.cfg.ClientID,
		"client_secret": m.cfg.ClientSecret,
	})
	if reqErr != nil {
		m.recordRefreshFailure(ctx, rec, reqErr)
		return nil, reqErr
	}
	access, refresh, _, expiresIn := resp.normalized()
	if strings.TrimSpace(access) == "" {
		err := fmt.Errorf("refresh response missing access_token")
		m.recordRefreshFailure(ctx, rec, err)
		return nil, err
	}
	// 刷新可能轮换 refresh_token；未返回时保留旧值
	if strings.TrimSpace(refresh) == "" {
		refresh = refreshPlain
	}

	accessEnc, encErr := utils.EncryptAESGCM(access, m.cfg.EncKey)
	if encErr != nil {
		return nil, fmt.Errorf("failed to encrypt access token: %w", encErr)
	}
	refreshEnc, encErr := utils.EncryptAESGCM(refresh, m.cfg.EncKey)
	if encErr != nil {
		return nil, fmt.Errorf("failed to encrypt refresh token: %w", encErr)
	}
	now := m.now()
	expiresAt := now.Add(time.Duration(expiresIn) * time.Second)
	if expiresIn <= 0 {
		expiresAt = now.Add(90 * 24 * time.Hour)
	}
	if uErr := m.repo.UpdateRefreshed(ctx, rec.ID, accessEnc, refreshEnc, expiresAt, now); uErr != nil {
		return nil, fmt.Errorf("failed to persist refreshed token: %w", uErr)
	}
	m.mu.Lock()
	delete(m.failures, rec.UserID)
	m.mu.Unlock()
	log.Printf("[OAuthTokenManager] Refreshed CodeHub OAuth credential for user %d, expires at %s", rec.UserID, expiresAt.Format(time.RFC3339))

	fresh, err := m.repo.FindByUser(ctx, rec.UserID, OAuthProvider)
	if err != nil {
		// 落库成功但回读失败时返回内存副本，保证本次调用可用
		cp := *rec
		cp.AccessTokenEnc = accessEnc
		cp.RefreshTokenEnc = refreshEnc
		cp.ExpiresAt = expiresAt
		return &cp, nil
	}
	return fresh, nil
}

func (m *OAuthTokenManager) recordRefreshFailure(ctx context.Context, rec *models.UserOAuthToken, cause error) {
	m.mu.Lock()
	m.failures[rec.UserID]++
	count := m.failures[rec.UserID]
	m.mu.Unlock()
	log.Printf("[OAuthTokenManager] Refresh failed for user %d (%d/%d): %v", rec.UserID, count, oauthMaxRefreshFailures, cause)
	if count >= oauthMaxRefreshFailures {
		reason := cause.Error()
		if len(reason) > 512 {
			reason = reason[:512]
		}
		if uErr := m.repo.UpdateStatus(ctx, rec.ID, models.OAuthTokenStatusInvalid, reason); uErr != nil {
			log.Printf("[OAuthTokenManager] Failed to mark token invalid for user %d: %v", rec.UserID, uErr)
		}
		m.mu.Lock()
		delete(m.failures, rec.UserID)
		m.mu.Unlock()
	}
}

// refreshLoop 每小时批量刷新进入刷新窗口的凭证
func (m *OAuthTokenManager) refreshLoop(ctx context.Context) {
	defer close(m.stopDone)
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.refreshExpiring(ctx)
		}
	}
}

func (m *OAuthTokenManager) refreshExpiring(ctx context.Context) {
	if !m.Enabled() {
		return
	}
	deadline := m.now().Add(m.cfg.RefreshBefore)
	recs, err := m.repo.ListExpiring(ctx, deadline)
	if err != nil {
		log.Printf("[OAuthTokenManager] Failed to list expiring tokens: %v", err)
		return
	}
	for i := range recs {
		rec := &recs[i]
		// 单用户 singleflight，避免与请求路径的按需刷新重复
		_, _, _ = m.g.Do(fmt.Sprintf("oauth-refresh-%d", rec.UserID), func() (interface{}, error) {
			fresh, err := m.refreshRecord(ctx, rec)
			if err != nil {
				return nil, err
			}
			return fresh, nil
		})
	}
}
