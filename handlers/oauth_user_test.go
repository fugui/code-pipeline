package handlers

import (
	"context"
	"encoding/json"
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
	"code-pipeline/services"
	"code-pipeline/utils"

	"github.com/gin-gonic/gin"
)

type memoryOAuthRepo struct {
	mu   sync.Mutex
	recs map[uint]*models.UserOAuthToken
}

func newMemoryOAuthRepo() *memoryOAuthRepo {
	return &memoryOAuthRepo{recs: make(map[uint]*models.UserOAuthToken)}
}

func (m *memoryOAuthRepo) FindByUser(_ context.Context, userID uint, _ string) (*models.UserOAuthToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[userID]
	if !ok {
		return nil, repositories.ErrNotFound
	}
	cp := *r
	return &cp, nil
}

func (m *memoryOAuthRepo) Upsert(_ context.Context, token *models.UserOAuthToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.recs[token.UserID]; ok {
		token.ID = existing.ID
	} else {
		token.ID = uint(len(m.recs) + 1)
	}
	cp := *token
	m.recs[token.UserID] = &cp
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

func (m *memoryOAuthRepo) Delete(_ context.Context, userID uint, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.recs, userID)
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

	var mgr *services.OAuthTokenManager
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
		mgr = services.NewOAuthTokenManager(oauthCfg, repo, tokenSrv.Client())
	}

	svc := &services.Container{
		Cfg:               &cfg,
		OAuthTokenManager: mgr,
	}
	h := New(svc, &cfg, nil)
	r := gin.New()
	r.Use(commonAudit.Middleware("pipeline"))
	RegisterRoutes(r, h)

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
