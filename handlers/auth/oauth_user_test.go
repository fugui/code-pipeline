package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	"code-pipeline/repositories"
	authsvc "code-pipeline/services/auth"
	"code-pipeline/utils"

	"github.com/gin-gonic/gin"
)

type memoryOAuthRepo struct {
	mu     sync.Mutex
	recs   map[string]*models.UserOAuthToken
	nextID uint
	seq    uint
}

func newMemoryOAuthRepo() *memoryOAuthRepo {
	return &memoryOAuthRepo{recs: make(map[string]*models.UserOAuthToken)}
}

func memoryOAuthKey(userID uint, provider, resourceKey string) string {
	return fmt.Sprintf("%d|%s|%s", userID, provider, resourceKey)
}

func (m *memoryOAuthRepo) FindByUser(_ context.Context, userID uint, provider string) (*models.UserOAuthToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *models.UserOAuthToken
	for _, r := range m.recs {
		if r.UserID == userID && (provider == "" || r.Provider == provider) {
			if best == nil || r.UpdatedAt.After(best.UpdatedAt) || (r.UpdatedAt.Equal(best.UpdatedAt) && r.ID > best.ID) {
				best = r
			}
		}
	}
	if best == nil {
		return nil, repositories.ErrNotFound
	}
	cp := *best
	return &cp, nil
}

func (m *memoryOAuthRepo) ListByUser(_ context.Context, userID uint, provider string) ([]models.UserOAuthToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []models.UserOAuthToken
	for _, r := range m.recs {
		if r.UserID == userID && (provider == "" || r.Provider == provider) {
			out = append(out, *r)
		}
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].UpdatedAt.After(out[i].UpdatedAt) || (out[j].UpdatedAt.Equal(out[i].UpdatedAt) && out[j].ID > out[i].ID) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (m *memoryOAuthRepo) FindByID(_ context.Context, id uint) (*models.UserOAuthToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.recs {
		if r.ID == id {
			cp := *r
			return &cp, nil
		}
	}
	return nil, repositories.ErrNotFound
}

func (m *memoryOAuthRepo) ListActiveByProvider(_ context.Context, provider string) ([]models.UserOAuthToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []models.UserOAuthToken
	for _, r := range m.recs {
		if (provider == "" || r.Provider == provider) && r.Status == models.OAuthTokenStatusActive {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (m *memoryOAuthRepo) Upsert(_ context.Context, token *models.UserOAuthToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if token.ResourceKey == "" && strings.TrimSpace(token.GrantedResources) != "" {
		token.ResourceKey = models.NormalizeCodeHubOAuthResourceKey(token.GrantedResources)
	}
	key := memoryOAuthKey(token.UserID, token.Provider, token.ResourceKey)
	if existing, ok := m.recs[key]; ok {
		token.ID = existing.ID
	} else {
		m.nextID++
		token.ID = m.nextID
	}
	if token.UpdatedAt.IsZero() {
		m.seq++
		token.UpdatedAt = time.Unix(1700000000+int64(m.seq), 0)
	}
	cp := *token
	m.recs[key] = &cp
	return nil
}

func (m *memoryOAuthRepo) UpdateRefreshed(_ context.Context, id uint, accessEnc, refreshEnc string, expiresAt, refreshedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.recs {
		if r.ID == id {
			r.AccessTokenEnc = accessEnc
			r.RefreshTokenEnc = refreshEnc
			r.ExpiresAt = expiresAt
			r.Status = models.OAuthTokenStatusActive
			r.LastRefreshedAt = &refreshedAt
			r.LastRefreshError = ""
			return nil
		}
	}
	return repositories.ErrNotFound
}

func (m *memoryOAuthRepo) UpdateStatus(_ context.Context, id uint, status, lastErr string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.recs {
		if r.ID == id {
			r.Status = status
			r.LastRefreshError = lastErr
			return nil
		}
	}
	return repositories.ErrNotFound
}

func (m *memoryOAuthRepo) Delete(_ context.Context, userID uint, provider string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, r := range m.recs {
		if r.UserID == userID && (provider == "" || r.Provider == provider) {
			delete(m.recs, k)
		}
	}
	return nil
}

func (m *memoryOAuthRepo) DeleteByResource(_ context.Context, userID uint, provider, resourceKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.recs, memoryOAuthKey(userID, provider, resourceKey))
	return nil
}

func (m *memoryOAuthRepo) ListExpiring(_ context.Context, before time.Time) ([]models.UserOAuthToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []models.UserOAuthToken
	for _, r := range m.recs {
		if r.Status == models.OAuthTokenStatusActive && r.ExpiresAt.Before(before) {
			out = append(out, *r)
		}
	}
	return out, nil
}

func setupOAuthHandlerRouter(t *testing.T, enabled bool) (*gin.Engine, string, *memoryOAuthRepo) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	cfg := models.Config{
		Auth: models.AuthConfig{
			JWTSecret: "oauth-handler-test-secret-123456",
		},
	}

	var mgr *authsvc.OAuthTokenManager
	repo := newMemoryOAuthRepo()
	if enabled {
		tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"secret-access-token-999","refresh_token":"secret-refresh-token-888","expires_in":7776000}`))
		}))
		t.Cleanup(tokenSrv.Close)

		key, err := utils.GenerateAESKeyBase64()
		if err != nil {
			t.Fatalf("GenerateAESKeyBase64: %v", err)
		}
		oauthCfg := models.CodeHubOAuthConfig{
			Enabled:       true,
			ClientID:      "cid-1",
			ClientSecret:  "csec-1",
			AuthorizeURL:  "https://codehub.example.com/oauth/authorize",
			TokenURL:      tokenSrv.URL,
			RedirectURL:   "http://platform.example.com/api/codehub/oauth/callback",
			EncKey:        key,
			RefreshBefore: 24 * time.Hour,
			CITokenTTL:    30 * time.Minute,
		}
		cfg.CodeHubOAuth = oauthCfg
		mgr = authsvc.NewOAuthTokenManager(oauthCfg, repo, tokenSrv.Client())
	}

	h := NewHandler(nil, nil, mgr, &cfg)
	r := gin.New()
	r.Use(commonAudit.Middleware("pipeline"))
	pub := r.Group("/api")
	authed := r.Group("/api")
	authed.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
		JWTSecretGetter: func() string { return cfg.Auth.JWTSecret },
		MergeDBRoles:    true,
		OnUserNotFound:  ProvisionPipelineUser,
		OnUserSynced:    SyncPipelineUser,
	}))
	admin := authed.Group("")
	admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))
	h.RegisterRoutes(pub, authed, admin)

	userTok, err := commonAuth.GenerateToken(42, "dev_alice", "alice@example.com", "Alice", false, []string{"user"}, cfg.Auth.JWTSecret, time.Hour)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	return r, userTok, repo
}

func TestCodeHubOAuthHTTP_DisabledBehaviorAndAuth(t *testing.T) {
	r, userTok, _ := setupOAuthHandlerRouter(t, false)

	// 未登录访问受保护接口返回 401
	wUnauth := httptest.NewRecorder()
	reqUnauth, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/status", nil)
	r.ServeHTTP(wUnauth, reqUnauth)
	if wUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated status, got %d", wUnauth.Code)
	}

	// 功能未启用时 status 返回 200 enabled=false
	wStatus := httptest.NewRecorder()
	reqStatus, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/status", nil)
	reqStatus.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wStatus, reqStatus)
	if wStatus.Code != http.StatusOK || !strings.Contains(wStatus.Body.String(), `"enabled":false`) {
		t.Fatalf("expected 200 enabled=false, got %d %s", wStatus.Code, wStatus.Body.String())
	}

	// authorize / callback / delete 返回 404
	for _, ep := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/codehub/oauth/authorize"},
		{http.MethodGet, "/api/codehub/oauth/callback?code=c&state=s"},
		{http.MethodDelete, "/api/codehub/oauth"},
	} {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(ep.method, ep.path, nil)
		req.Header.Set("Authorization", "Bearer "+userTok)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s %s expected 404 when disabled, got %d", ep.method, ep.path, w.Code)
		}
	}
}

func TestCodeHubOAuthHTTP_AuthorizeCallbackStatusRevokeFlow(t *testing.T) {
	r, userTok, _ := setupOAuthHandlerRouter(t, true)

	// 1. format=json 返回 authorize_url（含安全 return_to）
	wAuthJSON := httptest.NewRecorder()
	reqAuthJSON, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json&return_to=%2Fmanaged-repos%3Fgroup%3D3", nil)
	reqAuthJSON.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wAuthJSON, reqAuthJSON)
	if wAuthJSON.Code != http.StatusOK {
		t.Fatalf("expected 200 for format=json, got %d body=%s", wAuthJSON.Code, wAuthJSON.Body.String())
	}
	var authBody struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	if err := json.Unmarshal(wAuthJSON.Body.Bytes(), &authBody); err != nil {
		t.Fatalf("unmarshal authorize_url failed: %v", err)
	}
	parsedAuth, err := url.Parse(authBody.AuthorizeURL)
	if err != nil {
		t.Fatalf("parse authorize_url failed: %v", err)
	}
	state := parsedAuth.Query().Get("state")
	if state == "" {
		t.Fatalf("expected non-empty state in authorize_url: %s", authBody.AuthorizeURL)
	}

	// 2. callback 携带有效 code+state → 302 跳回安全 return_to?codehub_oauth=success
	wCb := httptest.NewRecorder()
	reqCb, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/callback?code=auth-code-1&state="+url.QueryEscape(state), nil)
	r.ServeHTTP(wCb, reqCb)
	if wCb.Code != http.StatusFound {
		t.Fatalf("expected 302 redirect back to return_to, got %d body=%s", wCb.Code, wCb.Body.String())
	}
	loc := wCb.Header().Get("Location")
	if loc != "/managed-repos?codehub_oauth=success&group=3" && loc != "/managed-repos?group=3&codehub_oauth=success" {
		t.Fatalf("unexpected callback redirect Location: %q", loc)
	}

	// 3. state 重放必须被拒绝
	wReplay := httptest.NewRecorder()
	reqReplay, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/callback?code=auth-code-1&state="+url.QueryEscape(state), nil)
	r.ServeHTTP(wReplay, reqReplay)
	if wReplay.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on replayed state, got %d", wReplay.Code)
	}

	// 4. 查询状态：authorized=true 且绝不泄露明文 token
	wStatus := httptest.NewRecorder()
	reqStatus, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/status", nil)
	reqStatus.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wStatus, reqStatus)
	if wStatus.Code != http.StatusOK {
		t.Fatalf("expected 200 status, got %d", wStatus.Code)
	}
	if !strings.Contains(wStatus.Body.String(), `"authorized":true`) {
		t.Fatalf("expected authorized=true, got %s", wStatus.Body.String())
	}
	if strings.Contains(wStatus.Body.String(), "secret-access-token") || strings.Contains(wStatus.Body.String(), "secret-refresh-token") {
		t.Fatalf("status response leaked plaintext token: %s", wStatus.Body.String())
	}

	// 5. 默认不传 format=json 时 302 直跳 CodeHub，且非法 return_to 被拒绝回跳
	wAuth302 := httptest.NewRecorder()
	reqAuth302, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?return_to=https://evil.com/steal", nil)
	reqAuth302.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wAuth302, reqAuth302)
	if wAuth302.Code != http.StatusFound {
		t.Fatalf("expected 302 redirect to CodeHub, got %d", wAuth302.Code)
	}
	parsed302, _ := url.Parse(wAuth302.Header().Get("Location"))
	state2 := parsed302.Query().Get("state")

	// IdP 返回 error=access_denied → 消费 state 并返回 400（不跳转到 evil.com）
	wDenied := httptest.NewRecorder()
	reqDenied, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/callback?error=access_denied&state="+url.QueryEscape(state2), nil)
	r.ServeHTTP(wDenied, reqDenied)
	if wDenied.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on IdP error without safe return_to, got %d loc=%q", wDenied.Code, wDenied.Header().Get("Location"))
	}

	// 6. 解除授权
	wDel := httptest.NewRecorder()
	reqDel, _ := http.NewRequest(http.MethodDelete, "/api/codehub/oauth", nil)
	reqDel.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("expected 200 on DELETE /api/codehub/oauth, got %d body=%s", wDel.Code, wDel.Body.String())
	}

	wStatusAfter := httptest.NewRecorder()
	reqStatusAfter, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/status", nil)
	reqStatusAfter.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wStatusAfter, reqStatusAfter)
	if !strings.Contains(wStatusAfter.Body.String(), `"authorized":false`) {
		t.Fatalf("expected authorized=false after revoke, got %s", wStatusAfter.Body.String())
	}
}

func TestCodeHubOAuthHTTP_AuthorizeResourcesOverrideAndConfigFallback(t *testing.T) {
	r, userTok, repo := setupOAuthHandlerRouter(t, true)

	// 1. 未配置 resources 且未传 ?resources= → authorize_url 不携带 resource 参数
	w1 := httptest.NewRecorder()
	req1, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json", nil)
	req1.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w1.Code)
	}
	var body1 struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &body1)
	if u, _ := url.Parse(body1.AuthorizeURL); u.Query().Get("resource_type") != "" || u.Query().Get("resources") != "" {
		t.Fatalf("expected no resource params, got %s", body1.AuthorizeURL)
	}

	// 2. ?resources= 显式覆盖 → authorize_url 携带 resource_type/resources，
	//    且回调落库 granted_resources（审计与 ci_tokens 前置条件）
	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json&resources=CMC%2Fdemo1", nil)
	req2.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w2.Code)
	}
	var body2 struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &body2)
	q2, _ := url.Parse(body2.AuthorizeURL)
	qv := q2.Query()
	if qv.Get("resource_type") != "project" || qv.Get("resources") != "CMC/demo1" {
		t.Fatalf("expected resource params in authorize url, got %s", body2.AuthorizeURL)
	}
	state := qv.Get("state")
	wCb := httptest.NewRecorder()
	reqCb, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/callback?code=code-res-1&state="+url.QueryEscape(state), nil)
	r.ServeHTTP(wCb, reqCb)
	if wCb.Code != http.StatusOK {
		t.Fatalf("expected 200 on callback (no return_to), got %d body=%s", wCb.Code, wCb.Body.String())
	}
	rec, err := repo.FindByUser(context.Background(), 42, "codehub")
	if err != nil {
		t.Fatalf("FindByUser: %v", err)
	}
	if rec.GrantedResources != "CMC/demo1" {
		t.Fatalf("expected granted_resources=CMC/demo1, got %q", rec.GrantedResources)
	}

	// 3. GET /status 应回显 granted_resources
	wStatus := httptest.NewRecorder()
	reqStatus, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/status", nil)
	reqStatus.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wStatus, reqStatus)
	if wStatus.Code != http.StatusOK {
		t.Fatalf("expected 200 status, got %d", wStatus.Code)
	}
	var stBody models.UserOAuthStatus
	if err := json.Unmarshal(wStatus.Body.Bytes(), &stBody); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if len(stBody.GrantedResources) != 1 || stBody.GrantedResources[0] != "CMC/demo1" {
		t.Fatalf("expected status granted_resources=[CMC/demo1], got %+v", stBody.GrantedResources)
	}

	// 4. 多值查询参数 ?resources=CMC/demo1&resources=GRP/repo2,GRP/repo3 去重拼接并落库
	wMulti := httptest.NewRecorder()
	reqMulti, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json&resources=CMC%2Fdemo1&resources=GRP%2Frepo2,GRP%2Frepo3,CMC%2Fdemo1", nil)
	reqMulti.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wMulti, reqMulti)
	if wMulti.Code != http.StatusOK {
		t.Fatalf("expected 200 for multi-value resources, got %d body=%s", wMulti.Code, wMulti.Body.String())
	}
	var bodyMulti struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	_ = json.Unmarshal(wMulti.Body.Bytes(), &bodyMulti)
	qMulti, _ := url.Parse(bodyMulti.AuthorizeURL)
	if got := qMulti.Query().Get("resources"); got != "CMC/demo1,GRP/repo2,GRP/repo3" {
		t.Fatalf("expected deduplicated multi-value resources, got %q", got)
	}

	// 5. 超长 resources 返回 HTTP 400
	var longParts []string
	for i := 0; i < 25; i++ {
		longParts = append(longParts, "org/team-"+string(rune('a'+i))+"/"+strings.Repeat("x", 90))
	}
	wOver := httptest.NewRecorder()
	reqOver, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json&resources="+url.QueryEscape(strings.Join(longParts, ",")), nil)
	reqOver.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wOver, reqOver)
	if wOver.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized resources, got %d body=%s", wOver.Code, wOver.Body.String())
	}

	// 6. 配置了 codehub_oauth.resources 后不传 ?resources= 时自动回落配置
	rCfg, userTokCfg, _ := setupOAuthHandlerRouterWithResources(t, []string{"CFG/repoA", "CFG/repoB"})
	wCfg := httptest.NewRecorder()
	reqCfg, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json", nil)
	reqCfg.Header.Set("Authorization", "Bearer "+userTokCfg)
	rCfg.ServeHTTP(wCfg, reqCfg)
	if wCfg.Code != http.StatusOK {
		t.Fatalf("expected 200 on config fallback, got %d", wCfg.Code)
	}
	var bodyCfg struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	_ = json.Unmarshal(wCfg.Body.Bytes(), &bodyCfg)
	qCfg, _ := url.Parse(bodyCfg.AuthorizeURL)
	if got := qCfg.Query().Get("resources"); got != "CFG/repoA,CFG/repoB" {
		t.Fatalf("expected fallback resources CFG/repoA,CFG/repoB, got %q", got)
	}
}

func setupOAuthHandlerRouterWithResources(t *testing.T, resources []string) (*gin.Engine, string, *memoryOAuthRepo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	key, err := utils.GenerateAESKeyBase64()
	if err != nil {
		t.Fatalf("GenerateAESKeyBase64: %v", err)
	}
	oauthCfg := models.CodeHubOAuthConfig{
		Enabled:       true,
		ClientID:      "cid-cfg",
		ClientSecret:  "csec-cfg",
		AuthorizeURL:  "https://codehub.example.com/oauth/authorize",
		TokenURL:      "https://codehub.example.com",
		RedirectURL:   "http://platform.example.com/api/codehub/oauth/callback",
		EncKey:        key,
		RefreshBefore: 24 * time.Hour,
		CITokenTTL:    30 * time.Minute,
		Resources:     resources,
	}
	cfg := models.Config{
		Auth:         models.AuthConfig{JWTSecret: "oauth-handler-test-secret-cfg-123"},
		CodeHubOAuth: oauthCfg,
	}
	repo := newMemoryOAuthRepo()
	mgr := authsvc.NewOAuthTokenManager(oauthCfg, repo, http.DefaultClient)
	h := NewHandler(nil, nil, mgr, &cfg)
	r := gin.New()
	r.Use(commonAudit.Middleware("pipeline"))
	pub := r.Group("/api")
	authed := r.Group("/api")
	authed.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
		JWTSecretGetter: func() string { return cfg.Auth.JWTSecret },
		MergeDBRoles:    true,
		OnUserNotFound:  ProvisionPipelineUser,
		OnUserSynced:    SyncPipelineUser,
	}))
	admin := authed.Group("")
	admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))
	h.RegisterRoutes(pub, authed, admin)
	userTok, err := commonAuth.GenerateToken(43, "dev_bob", "bob@example.com", "Bob", false, []string{"user"}, cfg.Auth.JWTSecret, time.Hour)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	return r, userTok, repo
}

func TestCodeHubOAuthHTTP_PopupModeCallbackHTML(t *testing.T) {
	r, userTok, _ := setupOAuthHandlerRouter(t, true)

	// 1. mode=popup 成功回调返回 200 text/html + 双通道通知 + 自动关窗，且不做 302 重定向
	wAuth := httptest.NewRecorder()
	reqAuth, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json&mode=popup&resources=CMC%2Fdemo1", nil)
	reqAuth.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wAuth, reqAuth)
	if wAuth.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", wAuth.Code, wAuth.Body.String())
	}
	var authBody struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	if err := json.Unmarshal(wAuth.Body.Bytes(), &authBody); err != nil {
		t.Fatalf("unmarshal authorize body: %v", err)
	}
	u, _ := url.Parse(authBody.AuthorizeURL)
	state := u.Query().Get("state")

	wCb := httptest.NewRecorder()
	reqCb, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/callback?code=code-popup-ok&state="+url.QueryEscape(state), nil)
	r.ServeHTTP(wCb, reqCb)
	if wCb.Code != http.StatusOK {
		t.Fatalf("expected 200 html, got %d body=%s", wCb.Code, wCb.Body.String())
	}
	if ct := wCb.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("expected text/html content-type, got %q", ct)
	}
	if cc := wCb.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", cc)
	}
	body := wCb.Body.String()
	for _, needle := range []string{
		`BroadcastChannel('codehub_oauth')`,
		`window.opener.postMessage`,
		`window.close()`,
		`"type":"codehub_oauth_result"`,
		`"status":"success"`,
		`"CMC/demo1"`,
	} {
		if !strings.Contains(body, needle) {
			t.Fatalf("expected popup success html to contain %q, got:\n%s", needle, body)
		}
	}

	// 2. mode=popup 拒绝授权回调返回 error HTML，且不将恶意 error_description 注入脚本
	wAuthErr := httptest.NewRecorder()
	reqAuthErr, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json&mode=popup&resources=CMC%2Fdemo2", nil)
	reqAuthErr.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wAuthErr, reqAuthErr)
	var authErrBody struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	_ = json.Unmarshal(wAuthErr.Body.Bytes(), &authErrBody)
	uErr, _ := url.Parse(authErrBody.AuthorizeURL)
	stateErr := uErr.Query().Get("state")

	wCbErr := httptest.NewRecorder()
	reqCbErr, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/callback?error=access_denied&error_description="+url.QueryEscape("</script><script>alert(1)</script>")+"&state="+url.QueryEscape(stateErr), nil)
	r.ServeHTTP(wCbErr, reqCbErr)
	if wCbErr.Code != http.StatusOK {
		t.Fatalf("expected 200 html on denied popup callback, got %d", wCbErr.Code)
	}
	bodyErr := wCbErr.Body.String()
	if !strings.Contains(bodyErr, `"status":"error"`) {
		t.Fatalf("expected error status payload, got:\n%s", bodyErr)
	}
	if strings.Contains(bodyErr, "alert(1)") {
		t.Fatalf("expected untrusted error_description not to be echoed into popup HTML:\n%s", bodyErr)
	}

	// 3. mode=popup 缺失 code 导致换发失败时，同样返回 error HTML 而非 302 重定向
	wAuthFail := httptest.NewRecorder()
	reqAuthFail, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json&mode=popup", nil)
	reqAuthFail.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wAuthFail, reqAuthFail)
	var authFailBody struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	_ = json.Unmarshal(wAuthFail.Body.Bytes(), &authFailBody)
	uFail, _ := url.Parse(authFailBody.AuthorizeURL)
	stateFail := uFail.Query().Get("state")

	wCbFail := httptest.NewRecorder()
	reqCbFail, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/callback?state="+url.QueryEscape(stateFail), nil)
	r.ServeHTTP(wCbFail, reqCbFail)
	if wCbFail.Code != http.StatusOK || !strings.Contains(wCbFail.Body.String(), `"status":"error"`) {
		t.Fatalf("expected 200 error html when code is missing in popup mode, got code=%d body=%s", wCbFail.Code, wCbFail.Body.String())
	}
}

func TestCodeHubOAuthHTTP_StatusAndRevokeByResource(t *testing.T) {
	r, userTok, _ := setupOAuthHandlerRouter(t, true)

	// 为同一用户依次授权两个仓库
	for _, res := range []string{"CMC/repo-a", "CMC/repo-b"} {
		wAuth := httptest.NewRecorder()
		reqAuth, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/authorize?format=json&resources="+url.QueryEscape(res), nil)
		reqAuth.Header.Set("Authorization", "Bearer "+userTok)
		r.ServeHTTP(wAuth, reqAuth)
		var authBody struct {
			AuthorizeURL string `json:"authorize_url"`
		}
		if err := json.Unmarshal(wAuth.Body.Bytes(), &authBody); err != nil {
			t.Fatalf("unmarshal authorize: %v", err)
		}
		u, _ := url.Parse(authBody.AuthorizeURL)
		state := u.Query().Get("state")

		wCb := httptest.NewRecorder()
		reqCb, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/callback?code=c-"+url.QueryEscape(res)+"&state="+url.QueryEscape(state), nil)
		r.ServeHTTP(wCb, reqCb)
		if wCb.Code != http.StatusOK && wCb.Code != http.StatusFound {
			t.Fatalf("callback(%s) failed: %d %s", res, wCb.Code, wCb.Body.String())
		}
	}

	// 查询状态返回两个已授权仓库
	wSt := httptest.NewRecorder()
	reqSt, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/status?resource=CMC%2Frepo-a", nil)
	reqSt.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wSt, reqSt)
	var st models.UserOAuthStatus
	_ = json.Unmarshal(wSt.Body.Bytes(), &st)
	if !st.Authorized || len(st.GrantedResources) != 2 {
		t.Fatalf("expected 2 granted resources, got %+v", st)
	}

	// 仅删除 CMC/repo-a
	wDel := httptest.NewRecorder()
	reqDel, _ := http.NewRequest(http.MethodDelete, "/api/codehub/oauth?resource=CMC%2Frepo-a", nil)
	reqDel.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("delete single resource failed: %d %s", wDel.Code, wDel.Body.String())
	}

	// 验证 CMC/repo-b 仍保留
	wSt2 := httptest.NewRecorder()
	reqSt2, _ := http.NewRequest(http.MethodGet, "/api/codehub/oauth/status?resource=CMC%2Frepo-b", nil)
	reqSt2.Header.Set("Authorization", "Bearer "+userTok)
	r.ServeHTTP(wSt2, reqSt2)
	var st2 models.UserOAuthStatus
	_ = json.Unmarshal(wSt2.Body.Bytes(), &st2)
	if !st2.Authorized || len(st2.GrantedResources) != 1 || st2.GrantedResources[0] != "CMC/repo-b" {
		t.Fatalf("expected only CMC/repo-b remaining, got %+v", st2)
	}
}
