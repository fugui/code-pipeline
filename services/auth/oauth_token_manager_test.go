package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/utils"
)

// fakeOAuthTokenRepo 内存版多仓 OAuth 凭证仓储
type fakeOAuthTokenRepo struct {
	mu             sync.Mutex
	recs           map[string]*models.UserOAuthToken
	nextID         uint
	seq            uint
	notFoundOnList bool
}

func newFakeOAuthTokenRepo() *fakeOAuthTokenRepo {
	return &fakeOAuthTokenRepo{recs: make(map[string]*models.UserOAuthToken)}
}

func fakeOAuthKey(userID uint, provider, resourceKey string) string {
	return fmt.Sprintf("%d|%s|%s", userID, provider, resourceKey)
}

func (f *fakeOAuthTokenRepo) FindByUser(_ context.Context, userID uint, provider string) (*models.UserOAuthToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var best *models.UserOAuthToken
	for _, rec := range f.recs {
		if rec.UserID == userID && (provider == "" || rec.Provider == provider) {
			if best == nil || rec.UpdatedAt.After(best.UpdatedAt) || (rec.UpdatedAt.Equal(best.UpdatedAt) && rec.ID > best.ID) {
				best = rec
			}
		}
	}
	if best == nil {
		return nil, repositories.ErrNotFound
	}
	cp := *best
	return &cp, nil
}

func (f *fakeOAuthTokenRepo) ListByUser(_ context.Context, userID uint, provider string) ([]models.UserOAuthToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []models.UserOAuthToken
	for _, rec := range f.recs {
		if rec.UserID == userID && (provider == "" || rec.Provider == provider) {
			out = append(out, *rec)
		}
	}
	// 按 UpdatedAt DESC, ID DESC
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].UpdatedAt.After(out[i].UpdatedAt) || (out[j].UpdatedAt.Equal(out[i].UpdatedAt) && out[j].ID > out[i].ID) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (f *fakeOAuthTokenRepo) FindByID(_ context.Context, id uint) (*models.UserOAuthToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, rec := range f.recs {
		if rec.ID == id {
			cp := *rec
			return &cp, nil
		}
	}
	return nil, repositories.ErrNotFound
}

func (f *fakeOAuthTokenRepo) ListActiveByProvider(_ context.Context, provider string) ([]models.UserOAuthToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []models.UserOAuthToken
	for _, rec := range f.recs {
		if (provider == "" || rec.Provider == provider) && rec.Status == models.OAuthTokenStatusActive {
			out = append(out, *rec)
		}
	}
	return out, nil
}

func (f *fakeOAuthTokenRepo) Upsert(_ context.Context, token *models.UserOAuthToken) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if token.ResourceKey == "" && strings.TrimSpace(token.GrantedResources) != "" {
		token.ResourceKey = models.NormalizeCodeHubOAuthResourceKey(token.GrantedResources)
	}
	key := fakeOAuthKey(token.UserID, token.Provider, token.ResourceKey)
	if existing, ok := f.recs[key]; ok {
		token.ID = existing.ID
	} else {
		f.nextID++
		token.ID = f.nextID
	}
	if token.UpdatedAt.IsZero() {
		f.seq++
		token.UpdatedAt = time.Unix(1700000000+int64(f.seq), 0)
	}
	cp := *token
	f.recs[key] = &cp
	return nil
}

func (f *fakeOAuthTokenRepo) UpdateRefreshed(_ context.Context, id uint, accessEnc, refreshEnc string, expiresAt, refreshedAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, rec := range f.recs {
		if rec.ID == id {
			rec.AccessTokenEnc = accessEnc
			rec.RefreshTokenEnc = refreshEnc
			rec.ExpiresAt = expiresAt
			rec.Status = models.OAuthTokenStatusActive
			rec.LastRefreshedAt = &refreshedAt
			rec.LastRefreshError = ""
			return nil
		}
	}
	return repositories.ErrNotFound
}

func (f *fakeOAuthTokenRepo) UpdateStatus(_ context.Context, id uint, status, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, rec := range f.recs {
		if rec.ID == id {
			rec.Status = status
			rec.LastRefreshError = lastErr
			return nil
		}
	}
	return repositories.ErrNotFound
}

func (f *fakeOAuthTokenRepo) Delete(_ context.Context, userID uint, provider string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, rec := range f.recs {
		if rec.UserID == userID && (provider == "" || rec.Provider == provider) {
			delete(f.recs, k)
		}
	}
	return nil
}

func (f *fakeOAuthTokenRepo) DeleteByResource(_ context.Context, userID uint, provider, resourceKey string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.recs, fakeOAuthKey(userID, provider, resourceKey))
	return nil
}

func (f *fakeOAuthTokenRepo) ListExpiring(_ context.Context, before time.Time) ([]models.UserOAuthToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.notFoundOnList {
		return nil, errors.New("db down")
	}
	var out []models.UserOAuthToken
	for _, rec := range f.recs {
		if rec.Status == models.OAuthTokenStatusActive && rec.ExpiresAt.Before(before) {
			out = append(out, *rec)
		}
	}
	return out, nil
}

func newTestOAuthConfig(tokenServerURL string) models.CodeHubOAuthConfig {
	return models.CodeHubOAuthConfig{
		Enabled:        true,
		ClientID:       "client-id-1",
		ClientSecret:   "client-secret-1",
		AuthorizeURL:   "https://codehub.example.com/oauth/authorize",
		TokenURL:       tokenServerURL,
		RedirectURL:    "http://platform.example.com/api/codehub/oauth/callback",
		EncKey:         sharedTestKey(),
		RefreshBefore:  24 * time.Hour,
		CITokenTTL:     30 * time.Minute,
		UserAPIBaseURL: tokenServerURL,
	}
}

// sharedTestKey 全测试共享一把密钥，保证跨管理器/重建后密文仍可解密
var (
	testKeyOnce sync.Once
	testKeyVal  string
)

func sharedTestKey() string {
	testKeyOnce.Do(func() {
		key, err := utils.GenerateAESKeyBase64()
		if err != nil {
			panic(err)
		}
		testKeyVal = key
	})
	return testKeyVal
}

// newTestOAuthManager 构造带假 CodeHub token 服务的管理器，返回管理器与请求计数
func newTestOAuthManager(t *testing.T, handler http.HandlerFunc) (*OAuthTokenManager, *fakeOAuthTokenRepo, *int64) {
	t.Helper()
	repo := newFakeOAuthTokenRepo()
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	mgr := NewOAuthTokenManager(newTestOAuthConfig(srv.URL), repo, srv.Client())
	return mgr, repo, &hits
}

// seedOAuthCredential 用假 token 服务为 userID 落一条初始凭证
func seedOAuthCredential(t *testing.T, mgr *OAuthTokenManager, userID uint) {
	t.Helper()
	redirect, err := mgr.BuildAuthorizeURL(context.Background(), userID)
	if err != nil {
		t.Fatalf("BuildAuthorizeURL: %v", err)
	}
	state := redirect[strings.Index(redirect, "state=")+len("state="):]
	if _, err := mgr.ExchangeCallback(context.Background(), "any-code", state); err != nil {
		t.Fatalf("ExchangeCallback: %v", err)
	}
}

func TestOAuthTokenManager_BuildAuthorizeURLAndStateOneShot(t *testing.T) {
	mgr, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","expires_in":7200}`))
	})

	redirect, err := mgr.BuildAuthorizeURL(context.Background(), 42)
	if err != nil {
		t.Fatalf("BuildAuthorizeURL: %v", err)
	}
	if !strings.Contains(redirect, "client_id=client-id-1") ||
		!strings.Contains(redirect, "response_type=code") ||
		!strings.Contains(redirect, "state=") ||
		!strings.Contains(redirect, "redirect_uri=") {
		t.Fatalf("unexpected redirect url: %s", redirect)
	}

	// 提取 state
	idx := strings.Index(redirect, "state=")
	state := redirect[idx+len("state="):]

	// state 只能消费一次
	userID, err := mgr.ExchangeCallback(context.Background(), "the-code", state)
	if err != nil {
		t.Fatalf("first ExchangeCallback: %v", err)
	}
	if userID != 42 {
		t.Fatalf("expected user 42, got %d", userID)
	}
	if _, err := mgr.ExchangeCallback(context.Background(), "the-code", state); err == nil {
		t.Fatal("expected second use of same state to fail")
	}
	if _, err := mgr.ExchangeCallback(context.Background(), "the-code", "bogus-state"); err == nil {
		t.Fatal("expected invalid state to fail")
	}
}

func TestOAuthTokenManager_ExchangeFlatAndWrappedResponse(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"flat", `{"access_token":"at-1","refresh_token":"rt-1","token_type":"Bearer","expires_in":7776000}`},
		{"wrapped", `{"status":"ok","result":{"access_token":"at-1","refresh_token":"rt-1","expires_in":7776000}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr, repo, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/oauth/token" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
					t.Errorf("expected json content type, got %s", ct)
				}
				var reqBody map[string]interface{}
				_ = json.NewDecoder(r.Body).Decode(&reqBody)
				if reqBody["grant_type"] != "authorization_code" {
					t.Errorf("expected json body with grant_type, got %v", reqBody)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.payload))
			})
			redirect, _ := mgr.BuildAuthorizeURL(context.Background(), 7)
			state := redirect[strings.Index(redirect, "state=")+len("state="):]
			if _, err := mgr.ExchangeCallback(context.Background(), "code", state); err != nil {
				t.Fatalf("ExchangeCallback: %v", err)
			}

			// 落库为密文且可解密
			rec, err := repo.FindByUser(context.Background(), 7, OAuthProvider)
			if err != nil {
				t.Fatalf("FindByUser: %v", err)
			}
			if rec.AccessTokenEnc == "at-1" || strings.Contains(rec.AccessTokenEnc, "at-1") {
				t.Fatal("access token must be stored encrypted")
			}
			plain, err := utils.DecryptAESGCM(rec.AccessTokenEnc, mgr.cfg.EncKey)
			if err != nil || plain != "at-1" {
				t.Fatalf("decrypt round trip failed: %v %q", err, plain)
			}
			if rec.ExpiresAt.Before(time.Now().Add(80 * 24 * time.Hour)) {
				t.Fatalf("expected ~90d expiry from expires_in, got %v", rec.ExpiresAt)
			}
		})
	}
}

func TestOAuthTokenManager_ResolveThreeStates(t *testing.T) {
	mgr, repo, hits := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-new","refresh_token":"rt-new","expires_in":7776000}`))
	})
	ctx := context.Background()

	// 1) 未授权 → ErrOAuthUnavailable
	if _, _, err := mgr.ResolveAccessToken(ctx, 1); !errors.Is(err, ErrOAuthUnavailable) {
		t.Fatalf("expected ErrOAuthUnavailable, got %v", err)
	}

	// 授权
	seedOAuthCredential(t, mgr, 1)

	// 2) 未进刷新窗口 → cache
	tok, source, err := mgr.ResolveAccessToken(ctx, 1)
	if err != nil || source != "cache" || tok != "at-new" {
		t.Fatalf("expected cache hit, got tok=%q source=%q err=%v", tok, source, err)
	}

	// 3) 进入刷新窗口 → refreshed（access_token 距过期 < refresh_before）
	repo.mu.Lock()
	repo.recs[fakeOAuthKey(1, OAuthProvider, "")].ExpiresAt = time.Now().Add(2 * time.Hour) // < refresh_before(24h)
	repo.mu.Unlock()

	tok, source, err = mgr.ResolveAccessToken(ctx, 1)
	if err != nil || source != "refreshed" || tok != "at-new" {
		t.Fatalf("expected refreshed, got tok=%q source=%q err=%v", tok, source, err)
	}
	if *hits < 1 {
		t.Fatal("expected token endpoint to be called for refresh")
	}

	// 4) 状态非 active → 不可用
	repo.mu.Lock()
	repo.recs[fakeOAuthKey(1, OAuthProvider, "")].Status = models.OAuthTokenStatusRevoked
	repo.mu.Unlock()
	if _, _, err := mgr.ResolveAccessToken(ctx, 1); !errors.Is(err, ErrOAuthUnavailable) {
		t.Fatalf("expected ErrOAuthUnavailable for revoked, got %v", err)
	}
}

func TestOAuthTokenManager_RefreshFailureMarksInvalidAfterThree(t *testing.T) {
	ctx := context.Background()

	// 先用成功服务器落一条凭证
	mgrOK, repoOK, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-x","refresh_token":"rt-x","expires_in":7200}`))
	})
	seedOAuthCredential(t, mgrOK, 5)

	// 换成持续失败的服务器（共享 repo，重建管理器）
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"server error"}`))
	}))
	defer failSrv.Close()
	mgrFail := NewOAuthTokenManager(newTestOAuthConfig(failSrv.URL), repoOK, failSrv.Client())

	// 连续失败 3 次 → invalid
	for i := 0; i < 3; i++ {
		if _, _, err := mgrFail.ResolveAccessToken(ctx, 5); err == nil {
			t.Fatalf("iteration %d: expected error", i)
		}
	}
	rec, err := repoOK.FindByUser(ctx, 5, OAuthProvider)
	if err != nil {
		t.Fatalf("FindByUser: %v", err)
	}
	if rec.Status != models.OAuthTokenStatusInvalid {
		t.Fatalf("expected status invalid after 3 failures, got %q", rec.Status)
	}
}

func TestOAuthTokenManager_SingleflightConcurrentRefresh(t *testing.T) {
	var calls int64
	release := make(chan struct{})
	repoShared := newFakeOAuthTokenRepo()

	// 共享 repo：先用成功服务器落凭证
	mgrSeed, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-seed","refresh_token":"rt-seed","expires_in":7200}`))
	})
	// 用共享 repo 的管理器落库
	mgrSeedShared := NewOAuthTokenManager(newTestOAuthConfig(mgrSeed.cfg.TokenURL), repoShared, mgrSeed.httpClient)
	seedOAuthCredential(t, mgrSeedShared, 9)

	// 阻塞式刷新服务器
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&calls, 1)
		<-release // 阻塞第一个请求，制造并发窗口
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-conc","refresh_token":"rt-conc","expires_in":7200}`))
	}))
	defer srv.Close()
	mgr := NewOAuthTokenManager(newTestOAuthConfig(srv.URL), repoShared, srv.Client())

	ctx := context.Background()
	// 把到期时间调进刷新窗口
	repoShared.mu.Lock()
	repoShared.recs[fakeOAuthKey(9, OAuthProvider, "")].ExpiresAt = time.Now().Add(time.Hour)
	repoShared.mu.Unlock()

	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _, errs[idx] = mgr.ResolveAccessToken(ctx, 9)
		}(i)
	}
	time.Sleep(200 * time.Millisecond) // 等并发请求都到达阻塞点
	close(release)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
	if n := atomic.LoadInt64(&calls); n != 1 {
		t.Fatalf("expected singleflight to collapse refresh into 1 call, got %d", n)
	}
}

func TestOAuthTokenManager_RefreshLoopRefreshesExpiring(t *testing.T) {
	mgr, repo, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-loop","refresh_token":"rt-loop","expires_in":7776000}`))
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 授权后把到期时间调进刷新窗口
	seedOAuthCredential(t, mgr, 11)
	repo.mu.Lock()
	repo.recs[fakeOAuthKey(11, OAuthProvider, "")].ExpiresAt = time.Now().Add(time.Hour)
	repo.mu.Unlock()

	// 直接触发批量刷新（不等待 1h ticker）
	mgr.refreshExpiring(ctx)

	rec, err := repo.FindByUser(ctx, 11, OAuthProvider)
	if err != nil {
		t.Fatalf("FindByUser: %v", err)
	}
	plain, err := utils.DecryptAESGCM(rec.AccessTokenEnc, mgr.cfg.EncKey)
	if err != nil || plain != "at-loop" {
		t.Fatalf("expected refreshed token persisted, got %q err=%v", plain, err)
	}
	if !rec.ExpiresAt.After(time.Now().Add(80 * 24 * time.Hour)) {
		t.Fatalf("expected expiry reset to ~90d, got %v", rec.ExpiresAt)
	}
}

func TestOAuthTokenManager_DisabledManager(t *testing.T) {
	repo := newFakeOAuthTokenRepo()
	mgr := NewOAuthTokenManager(models.CodeHubOAuthConfig{Enabled: false}, repo, http.DefaultClient)
	if mgr.Enabled() {
		t.Fatal("expected disabled")
	}
	if _, _, err := mgr.ResolveAccessToken(context.Background(), 1); !errors.Is(err, ErrOAuthUnavailable) {
		t.Fatalf("expected ErrOAuthUnavailable, got %v", err)
	}
	// nil 安全
	var nilMgr *OAuthTokenManager
	nilMgr.StartBackground(context.Background())
	nilMgr.Stop()
}

func TestOAuthTokenManager_StatusAndRevoke(t *testing.T) {
	mgr, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-s","refresh_token":"rt-s","expires_in":7200}`))
	})
	ctx := context.Background()

	// 未授权
	st := mgr.Status(ctx, 3)
	if st.Authorized {
		t.Fatal("expected not authorized")
	}

	redirect, _ := mgr.BuildAuthorizeURL(ctx, 3)
	state := redirect[strings.Index(redirect, "state=")+len("state="):]
	if _, err := mgr.ExchangeCallback(ctx, "code", state); err != nil {
		t.Fatalf("ExchangeCallback: %v", err)
	}
	st = mgr.Status(ctx, 3)
	if !st.Authorized || st.Status != models.OAuthTokenStatusActive {
		t.Fatalf("unexpected status: %+v", st)
	}
	// 状态视图绝不能带 token 字段
	if strings.Contains(fmt.Sprintf("%+v", st), "at-s") {
		t.Fatal("status view must not contain token")
	}

	if err := mgr.Revoke(ctx, 3); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if st := mgr.Status(ctx, 3); st.Authorized {
		t.Fatal("expected revoked to clear authorization")
	}
}

func TestOAuthTokenManager_LifecycleStopSafety(t *testing.T) {
	// 1. disabled manager: StartBackground + Stop 不死锁
	disabled := NewOAuthTokenManager(models.CodeHubOAuthConfig{Enabled: false}, newFakeOAuthTokenRepo(), http.DefaultClient)
	disabled.StartBackground(context.Background())
	disabled.Stop()
	disabled.Stop()

	// 2. enabled manager 未调用 StartBackground 时 Stop 不死锁
	enabledIdle, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"a","refresh_token":"r","expires_in":7200}`))
	})
	done := make(chan struct{})
	go func() {
		enabledIdle.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Stop() deadlocked when StartBackground was not called")
	}

	// 3. enabled manager 多次 StartBackground 与多次 Stop 不 panic 且正常退出
	enabledActive, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"a","refresh_token":"r","expires_in":7200}`))
	})
	enabledActive.StartBackground(context.Background())
	enabledActive.StartBackground(context.Background())
	enabledActive.Stop()
	enabledActive.Stop()
}

func TestOAuthTokenManager_StatusInvalidAndCacheDecryptFailure(t *testing.T) {
	mgr, repo, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","expires_in":7776000}`))
	})
	ctx := context.Background()
	seedOAuthCredential(t, mgr, 8)

	// 破坏密文，触发缓存命中路径的解密失败
	repo.mu.Lock()
	repo.recs[fakeOAuthKey(8, OAuthProvider, "")].AccessTokenEnc = "corrupted-ciphertext"
	repo.mu.Unlock()

	if _, _, err := mgr.ResolveAccessToken(ctx, 8); err == nil {
		t.Fatal("expected decrypt error")
	}
	st := mgr.Status(ctx, 8)
	if st.Authorized {
		t.Fatal("expected Authorized=false when token status is invalid")
	}
	if st.Status != models.OAuthTokenStatusInvalid {
		t.Fatalf("expected status=invalid, got %q", st.Status)
	}
}

func TestOAuthTokenManager_CreateCIToken(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"flat", `{"token":"ci-tok-1","expires_in":1800}`},
		{"wrapped", `{"status":"ok","result":{"token":"ci-tok-1","expires_in":900}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotAuth, gotAppCode, gotPath string
			var gotBody map[string]interface{}
			mgr, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/oauth/token" {
					_, _ = w.Write([]byte(`{"access_token":"user-at-99","refresh_token":"rt-99","expires_in":7776000}`))
					return
				}
				gotPath = r.URL.Path
				gotAuth = r.Header.Get("Authorization")
				gotAppCode = r.Header.Get("X-Apig-AppCode")
				_ = json.NewDecoder(r.Body).Decode(&gotBody)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(tc.payload))
			})
			mgr.cfg.EncStr = "enc-str-secret"
			mgr.cfg.TokenHeaders = map[string]string{"X-Apig-AppCode": "apig-code-1"}

			seedOAuthCredential(t, mgr, 15)
			tok, exp, err := mgr.CreateCIToken(context.Background(), 15, "101")
			if err != nil {
				t.Fatalf("CreateCIToken: %v", err)
			}
			if tok != "ci-tok-1" || !exp.After(time.Now()) {
				t.Fatalf("unexpected ci token result: tok=%q exp=%v", tok, exp)
			}
			if gotPath != "/projects/101/ci_tokens" || gotAuth != "Bearer user-at-99" || gotAppCode != "apig-code-1" {
				t.Fatalf("unexpected request: path=%q auth=%q appcode=%q", gotPath, gotAuth, gotAppCode)
			}
			if gotBody["enc_str"] != "enc-str-secret" {
				t.Fatalf("expected enc_str in payload, got %+v", gotBody)
			}
		})
	}

	// 空 projectID 与缺 enc_str 拦截
	mgrNoEnc, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {})
	if _, _, err := mgrNoEnc.CreateCIToken(context.Background(), 1, ""); err == nil {
		t.Fatal("expected error for empty projectID")
	}
	if _, _, err := mgrNoEnc.CreateCIToken(context.Background(), 1, "101"); err == nil || !strings.Contains(err.Error(), "enc_str") {
		t.Fatalf("expected enc_str error, got %v", err)
	}
}

func TestSanitizeReturnToAndReturnToExchange(t *testing.T) {
	badPaths := []string{
		"",
		"https://evil.com/phish",
		"//evil.com/phish",
		"/\\evil.com",
		"relative/path",
		"/bad\r\nheader",
		"/" + strings.Repeat("a", 600),
	}
	for _, p := range badPaths {
		if got := sanitizeReturnTo(p); got != "" {
			t.Fatalf("sanitizeReturnTo(%q) = %q, want empty", p, got)
		}
	}
	if got := sanitizeReturnTo("/pipeline/managed-repos?tab=compliance"); got != "/pipeline/managed-repos?tab=compliance" {
		t.Fatalf("expected safe relative path preserved, got %q", got)
	}

	mgr, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-r","refresh_token":"rt-r","expires_in":7200}`))
	})
	redirect, err := mgr.BuildAuthorizeURLWithReturnTo(context.Background(), 22, "/managed-repos?group=1")
	if err != nil {
		t.Fatalf("BuildAuthorizeURLWithReturnTo: %v", err)
	}
	state := redirect[strings.Index(redirect, "state=")+len("state="):]
	uid, rt, err := mgr.ExchangeCallbackWithReturnTo(context.Background(), "code-1", state)
	if err != nil || uid != 22 || rt != "/managed-repos?group=1" {
		t.Fatalf("unexpected exchange result: uid=%d rt=%q err=%v", uid, rt, err)
	}
}

func extractQueryState(t *testing.T, rawURL string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", rawURL, err)
	}
	state := u.Query().Get("state")
	if state == "" {
		t.Fatalf("missing state query param in %q", rawURL)
	}
	return state
}

func TestOAuthTokenManager_GrantResourcesAuthorizeAndPersist(t *testing.T) {
	mgr, repo, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-res","refresh_token":"rt-res","expires_in":7200}`))
	})
	// 配置仓库级授权资源
	mgr.cfg.ResourceType = ""
	mgr.cfg.Resources = []string{"CMC/demo1", " CMC/demo1 ", "bad,repo", ""}

	redirect, err := mgr.BuildAuthorizeURL(context.Background(), 9)
	if err != nil {
		t.Fatalf("BuildAuthorizeURL: %v", err)
	}
	u1, err := url.Parse(redirect)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	if u1.Query().Get("resource_type") != "project" {
		t.Fatalf("expected resource_type=project in authorize url: %s", redirect)
	}
	if u1.Query().Get("resources") != "CMC/demo1" {
		t.Fatalf("expected sanitized resources in authorize url: %s", redirect)
	}
	if strings.Contains(redirect, "bad") {
		t.Fatalf("expected invalid resource entries dropped: %s", redirect)
	}
	state := extractQueryState(t, redirect)
	if _, err := mgr.ExchangeCallback(context.Background(), "code-res", state); err != nil {
		t.Fatalf("ExchangeCallback: %v", err)
	}
	rec, err := repo.FindByUser(context.Background(), 9, OAuthProvider)
	if err != nil {
		t.Fatalf("FindByUser: %v", err)
	}
	if rec.GrantedResources != "CMC/demo1" {
		t.Fatalf("expected granted_resources=CMC/demo1, got %q", rec.GrantedResources)
	}

	// Status 回显 GrantedResources 且 HasGrantedResource 精确匹配
	st := mgr.Status(context.Background(), 9)
	if len(st.GrantedResources) != 1 || st.GrantedResources[0] != "CMC/demo1" {
		t.Fatalf("expected status granted_resources=[CMC/demo1], got %+v", st.GrantedResources)
	}
	if ok, err := mgr.HasGrantedResource(context.Background(), 9, "CMC/demo1"); err != nil || !ok {
		t.Fatalf("expected HasGrantedResource(CMC/demo1)=true, got ok=%v err=%v", ok, err)
	}
	if ok, err := mgr.HasGrantedResource(context.Background(), 9, "CMC/other"); err != nil || ok {
		t.Fatalf("expected HasGrantedResource(CMC/other)=false, got ok=%v err=%v", ok, err)
	}

	// 无资源配置时不携带 resource 参数，granted_resources 落空串
	mgr2, repo2, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-p","refresh_token":"rt-p","expires_in":7200}`))
	})
	redirect2, _ := mgr2.BuildAuthorizeURL(context.Background(), 10)
	u2, _ := url.Parse(redirect2)
	if u2.Query().Get("resource_type") != "" || u2.Query().Get("resources") != "" {
		t.Fatalf("expected no resource params without config: %s", redirect2)
	}
	state2 := extractQueryState(t, redirect2)
	if _, err := mgr2.ExchangeCallback(context.Background(), "code-p", state2); err != nil {
		t.Fatalf("ExchangeCallback 2: %v", err)
	}
	rec2, err := repo2.FindByUser(context.Background(), 10, OAuthProvider)
	if err != nil {
		t.Fatalf("FindByUser 2: %v", err)
	}
	if rec2.GrantedResources != "" {
		t.Fatalf("expected empty granted_resources, got %q", rec2.GrantedResources)
	}
	if st2 := mgr2.Status(context.Background(), 10); st2.GrantedResources != nil {
		t.Fatalf("expected nil granted_resources when empty, got %+v", st2.GrantedResources)
	}

	// 显式 override 优先于配置；显式空切片抑制配置回落
	mgr3, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-o","refresh_token":"rt-o","expires_in":7200}`))
	})
	mgr3.cfg.Resources = []string{"CMC/demo1"}
	redirect3, _ := mgr3.BuildAuthorizeURLWithResources(context.Background(), 11, "", []string{"GRP/other"})
	if !strings.Contains(redirect3, "resources=GRP%2Fother") || strings.Contains(redirect3, "CMC") {
		t.Fatalf("expected explicit override resources, got: %s", redirect3)
	}
	redirectEmpty, _ := mgr3.BuildAuthorizeURLWithResources(context.Background(), 12, "", []string{})
	uEmpty, _ := url.Parse(redirectEmpty)
	if uEmpty.Query().Get("resource_type") != "" || uEmpty.Query().Get("resources") != "" {
		t.Fatalf("expected empty slice to suppress config fallback, got: %s", redirectEmpty)
	}
}

func TestOAuthTokenManager_GrantResourcesSanitizationLimitsRefreshAndDiagnostics(t *testing.T) {
	// 1. sanitizeGrantResources 拦截路径穿越、首尾斜杠、控制符、协议字符
	sanitized := sanitizeGrantResources([]string{
		" CMC/repo1 ",
		"CMC/repo1",
		"../secret",
		"CMC/./repo",
		"/leading/slash",
		"trailing/slash/",
		"bad//slash",
		"bad\\backslash",
		"bad?query",
		"bad#frag",
		"bad&amp",
		"bad\nline",
		"bad\x00null",
		"GRP/repo2",
	})
	if strings.Join(sanitized, ",") != "CMC/repo1,GRP/repo2" {
		t.Fatalf("unexpected sanitized resources: %+v", sanitized)
	}

	// 2. 总长度超过 MaxCodeHubOAuthGrantedResourcesLen 返回 ErrInvalidOAuthResources
	mgr, repo, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth/token" {
			_, _ = w.Write([]byte(`{"access_token":"at-new","refresh_token":"rt-new","expires_in":7200}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"forbidden"}`))
	})
	mgr.cfg.EncStr = "enc-str-test"
	var oversized []string
	for i := 0; i < 30; i++ {
		oversized = append(oversized, fmt.Sprintf("org/group-name-%02d/%s", i, strings.Repeat("r", 80)))
	}
	if _, err := mgr.BuildAuthorizeURLWithResources(context.Background(), 1, "", oversized); !errors.Is(err, ErrInvalidOAuthResources) {
		t.Fatalf("expected ErrInvalidOAuthResources, got %v", err)
	}

	// 3. 刷新后 GrantedResources 保持不变；非 active 凭证 HasGrantedResource 返回 false
	redirect, err := mgr.BuildAuthorizeURLWithResources(context.Background(), 20, "/repos", []string{"CMC/demo1", "CMC/demo2"})
	if err != nil {
		t.Fatalf("BuildAuthorizeURLWithResources: %v", err)
	}
	state := extractQueryState(t, redirect)
	res, err := mgr.ExchangeCallbackDetailed(context.Background(), "code-20", state)
	if err != nil || res.UserID != 20 || len(res.GrantedResources) != 2 {
		t.Fatalf("unexpected detailed callback result: res=%+v err=%v", res, err)
	}
	// 伪造接近过期触发刷新
	rec, _ := repo.FindByUser(context.Background(), 20, OAuthProvider)
	rec.ExpiresAt = mgr.now().Add(time.Minute)
	_ = repo.Upsert(context.Background(), rec)
	if _, src, err := mgr.ResolveAccessToken(context.Background(), 20); err != nil || src != "refreshed" {
		t.Fatalf("expected refreshed token, got src=%q err=%v", src, err)
	}
	recAfter, _ := repo.FindByUser(context.Background(), 20, OAuthProvider)
	if recAfter.GrantedResources != "CMC/demo1,CMC/demo2" {
		t.Fatalf("expected GrantedResources preserved after refresh, got %q", recAfter.GrantedResources)
	}

	// 4. CreateCIToken 失败诊断提示：未带 granted_resources 的凭证提示重授权，已带则不误导
	if _, _, err := mgr.CreateCIToken(context.Background(), 20, "CMC/demo1"); err == nil || strings.Contains(err.Error(), "no repository-level granted_resources") {
		t.Fatalf("expected 403 error without missing-granted-resources hint, got %v", err)
	}
	seedOAuthCredential(t, mgr, 21)
	if _, _, err := mgr.CreateCIToken(context.Background(), 21, "CMC/demo1"); err == nil || !strings.Contains(err.Error(), "no repository-level granted_resources") {
		t.Fatalf("expected missing-granted-resources diagnostic hint, got %v", err)
	}
	if ok, err := mgr.HasGrantedResource(context.Background(), 21, "CMC/demo1"); err != nil || ok {
		t.Fatalf("expected false for empty granted_resources, got ok=%v err=%v", ok, err)
	}
	// 失效状态凭证 HasGrantedResource 返回 false
	_ = repo.UpdateStatus(context.Background(), recAfter.ID, models.OAuthTokenStatusInvalid, "expired")
	if ok, err := mgr.HasGrantedResource(context.Background(), 20, "CMC/demo1"); err != nil || ok {
		t.Fatalf("expected false for invalid token, got ok=%v err=%v", ok, err)
	}
}

func TestOAuthTokenManager_PopupModeStateLifecycle(t *testing.T) {
	mgr, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-pop","refresh_token":"rt-pop","expires_in":3600}`))
	})

	// 1. Popup=true 成功换发路径准确还原 Popup 与 GrantedResources，且 state 仅能消费一次
	authURL, err := mgr.BuildAuthorizeURLWithOptions(context.Background(), 30, OAuthAuthorizeOptions{
		ReturnTo:  "/pipeline/managed-repos/hub?repo_id=1&tab=compliance",
		Resources: []string{"CMC/demo1"},
		Popup:     true,
	})
	if err != nil {
		t.Fatalf("BuildAuthorizeURLWithOptions: %v", err)
	}
	parsed, _ := url.Parse(authURL)
	state := parsed.Query().Get("state")
	res, err := mgr.ExchangeCallbackDetailed(context.Background(), "code-pop", state)
	if err != nil {
		t.Fatalf("ExchangeCallbackDetailed: %v", err)
	}
	if !res.Popup || res.UserID != 30 || len(res.GrantedResources) != 1 || res.GrantedResources[0] != "CMC/demo1" {
		t.Fatalf("unexpected popup callback result: %+v", res)
	}
	if _, ok := mgr.ConsumeStateDetailed(state); ok {
		t.Fatalf("expected state to be consumed once")
	}

	// 2. ConsumeStateDetailed 供回调拒绝/错误场景读取 Popup 标记
	authURL2, err := mgr.BuildAuthorizeURLWithOptions(context.Background(), 31, OAuthAuthorizeOptions{
		Resources: []string{"CMC/demo2"},
		Popup:     true,
	})
	if err != nil {
		t.Fatalf("BuildAuthorizeURLWithOptions #2: %v", err)
	}
	parsed2, _ := url.Parse(authURL2)
	state2 := parsed2.Query().Get("state")
	st, ok := mgr.ConsumeStateDetailed(state2)
	if !ok || st == nil || !st.Popup || st.UserID != 31 {
		t.Fatalf("unexpected ConsumeStateDetailed result: ok=%v st=%+v", ok, st)
	}
	if _, okAgain := mgr.ConsumeStateDetailed(state2); okAgain {
		t.Fatalf("expected state2 to be consumed once")
	}
}

func TestOAuthTokenManager_MultiRepoCoexistenceAndRevokeSingle(t *testing.T) {
	seq := 0
	mgr, _, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		seq++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fmt.Sprintf(`{"access_token":"at-%d","refresh_token":"rt-%d","expires_in":604800}`, seq, seq)))
	})
	ctx := context.Background()

	// 同一用户先后授权 repo-a 与 repo-b
	for _, res := range []string{"CMC/repo-a", "CMC/repo-b"} {
		authURL, err := mgr.BuildAuthorizeURLWithResources(ctx, 50, "", []string{res})
		if err != nil {
			t.Fatalf("BuildAuthorizeURLWithResources(%s): %v", res, err)
		}
		u, _ := url.Parse(authURL)
		if _, err := mgr.ExchangeCallbackDetailed(ctx, "code-"+res, u.Query().Get("state")); err != nil {
			t.Fatalf("ExchangeCallbackDetailed(%s): %v", res, err)
		}
	}

	// 两个仓库均精准命中各自的 token，互不覆盖
	tokA, _, err := mgr.ResolveAccessTokenForRepo(ctx, 50, "CMC/repo-a")
	if err != nil || tokA != "at-1" {
		t.Fatalf("expected repo-a token at-1, got %q err=%v", tokA, err)
	}
	tokB, _, err := mgr.ResolveAccessTokenForRepo(ctx, 50, "CMC/repo-b")
	if err != nil || tokB != "at-2" {
		t.Fatalf("expected repo-b token at-2, got %q err=%v", tokB, err)
	}
	if _, _, err := mgr.ResolveAccessTokenForRepo(ctx, 50, "CMC/repo-c"); !errors.Is(err, ErrOAuthUnavailable) {
		t.Fatalf("expected ErrOAuthUnavailable for unauthorized repo-c, got %v", err)
	}

	st := mgr.StatusForRepo(ctx, 50, "CMC/repo-a")
	if !st.Authorized || len(st.GrantedResources) != 2 || st.HasGlobalGrant {
		t.Fatalf("unexpected aggregated status: %+v", st)
	}

	// 仅解除 repo-a，repo-b 仍保持有效
	if err := mgr.RevokeResource(ctx, 50, "CMC/repo-a"); err != nil {
		t.Fatalf("RevokeResource: %v", err)
	}
	if _, _, err := mgr.ResolveAccessTokenForRepo(ctx, 50, "CMC/repo-a"); !errors.Is(err, ErrOAuthUnavailable) {
		t.Fatalf("expected repo-a revoked, got %v", err)
	}
	if tokB2, _, err := mgr.ResolveAccessTokenForRepo(ctx, 50, "CMC/repo-b"); err != nil || tokB2 != "at-2" {
		t.Fatalf("expected repo-b still valid at-2, got %q err=%v", tokB2, err)
	}
}

func TestOAuthTokenManager_ResolveDelegatedTokensPriority(t *testing.T) {
	mgr, repo, _ := newTestOAuthManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	ctx := context.Background()
	baseTime := time.Now()
	seed := func(userID uint, granted, plainToken string, refreshedAt time.Time) {
		enc, _ := utils.EncryptAESGCM(plainToken, mgr.cfg.EncKey)
		_ = repo.Upsert(ctx, &models.UserOAuthToken{
			UserID:           userID,
			Provider:         OAuthProvider,
			ResourceKey:      models.NormalizeCodeHubOAuthResourceKey(granted),
			AccessTokenEnc:   enc,
			RefreshTokenEnc:  enc,
			ExpiresAt:        baseTime.Add(72 * time.Hour),
			GrantedResources: granted,
			Status:           models.OAuthTokenStatusActive,
			LastRefreshedAt:  &refreshedAt,
			UpdatedAt:        refreshedAt,
		})
	}

	// Owner=10（较早刷新，但应排第 1）；user=20 精确授权最新；user=30 精确授权较早；user=40 通用授权；user=50 错仓不应出现
	seed(10, "CMC/target", "tok-owner", baseTime.Add(-10*time.Hour))
	seed(20, "CMC/target", "tok-20", baseTime.Add(-1*time.Hour))
	seed(30, "CMC/target", "tok-30", baseTime.Add(-3*time.Hour))
	seed(40, "", "tok-global", baseTime)
	seed(50, "CMC/other", "tok-other", baseTime)
	// user=60/70/80 测试最多 5 个候选上限
	seed(60, "CMC/target", "tok-60", baseTime.Add(-2*time.Hour))
	seed(70, "CMC/target", "tok-70", baseTime.Add(-4*time.Hour))
	seed(80, "CMC/target", "tok-80", baseTime.Add(-5*time.Hour))
	// user=90 坏密文，跳过且不阻塞后续
	_ = repo.Upsert(ctx, &models.UserOAuthToken{
		UserID:           90,
		Provider:         OAuthProvider,
		ResourceKey:      "CMC/target",
		AccessTokenEnc:   "corrupted-cipher",
		RefreshTokenEnc:  "corrupted-cipher",
		ExpiresAt:        baseTime.Add(72 * time.Hour),
		GrantedResources: "CMC/target",
		Status:           models.OAuthTokenStatusActive,
		LastRefreshedAt:  &baseTime,
		UpdatedAt:        baseTime,
	})

	cands := mgr.ResolveDelegatedTokensForRepo(ctx, "CMC/target", 10)
	if len(cands) != 5 {
		t.Fatalf("expected 5 delegated candidates capped, got %d: %+v", len(cands), cands)
	}
	wantUsers := []uint{10, 20, 60, 30, 70}
	for i, want := range wantUsers {
		if cands[i].UserID != want {
			t.Fatalf("candidate[%d]: expected user %d, got %d (all=%+v)", i, want, cands[i].UserID, cands)
		}
	}
}
