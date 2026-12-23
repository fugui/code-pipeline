package codehub

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"code-pipeline/models"
	"code-pipeline/services/svcerr"
)

type fakeOAuthResolver struct {
	enabled bool
	status  models.UserOAuthStatus
	token   string
	source  string
	err     error
}

func (f *fakeOAuthResolver) Enabled() bool { return f.enabled }
func (f *fakeOAuthResolver) ResolveAccessToken(_ context.Context, _ uint) (string, string, error) {
	return f.token, f.source, f.err
}
func (f *fakeOAuthResolver) Status(_ context.Context, _ uint) models.UserOAuthStatus {
	return f.status
}

func TestOAuthUserIDContext(t *testing.T) {
	if got := OAuthUserIDFromContext(context.Background()); got != 0 {
		t.Fatalf("expected 0, got %d", got)
	}
	if got := OAuthUserIDFromContext(WithOAuthUserID(context.Background(), 0)); got != 0 {
		t.Fatalf("expected 0 for zero userID, got %d", got)
	}
	ctx := WithOAuthUserID(context.Background(), 42)
	if got := OAuthUserIDFromContext(ctx); got != 42 {
		t.Fatalf("expected 42, got %d", got)
	}
}

func TestResolveRepoResourcePath(t *testing.T) {
	if got := ResolveRepoResourcePath(nil, "grp"); got != "" {
		t.Fatalf("expected empty for nil repo, got %q", got)
	}
	repoFromURL := &models.ManagedRepository{
		Name:    "demo",
		HTTPURL: "https://codehub.example.com/CMC/team/demo.git",
	}
	if got := ResolveRepoResourcePath(repoFromURL, ""); got != "CMC/team/demo" {
		t.Fatalf("expected CMC/team/demo, got %q", got)
	}
	repoFallback := &models.ManagedRepository{
		Name: "demo2",
		ManagedGroup: models.ManagedGroup{
			FullPath: "ORG/sub",
		},
	}
	if got := ResolveRepoResourcePath(repoFallback, ""); got != "ORG/sub/demo2" {
		t.Fatalf("expected ORG/sub/demo2, got %q", got)
	}
	repoExplicitGroup := &models.ManagedRepository{Name: "demo3"}
	if got := ResolveRepoResourcePath(repoExplicitGroup, "EX/grp"); got != "EX/grp/demo3" {
		t.Fatalf("expected EX/grp/demo3, got %q", got)
	}
}

func TestResolveIdentityClient(t *testing.T) {
	base := NewHTTPClient(models.CodeHubConfig{
		BaseURL: "https://api.example.com/v4",
		Headers: map[string]string{
			"PRIVATE-TOKEN": "svc-secret",
			"Accept":        "application/json",
		},
	}, http.DefaultClient)

	t.Run("nil base client", func(t *testing.T) {
		c, id := ResolveIdentityClient(context.Background(), nil, nil, nil, 1, "a/b")
		if c != nil || id != "service" {
			t.Fatalf("unexpected result: client=%v id=%s", c, id)
		}
	})

	t.Run("authorized and covered repo strips private-token and switches baseURL", func(t *testing.T) {
		resolver := &fakeOAuthResolver{
			enabled: true,
			status:  models.UserOAuthStatus{Enabled: true, Authorized: true, GrantedResources: []string{"CMC/demo"}},
			token:   "usr-tok-123",
			source:  "cache",
		}
		cfg := &models.Config{
			CodeHubOAuth: models.CodeHubOAuthConfig{
				UserAPIBaseURL: "https://user-api.example.com/v4",
			},
		}
		c, id := ResolveIdentityClient(context.Background(), base, resolver, cfg, 7, "CMC/demo")
		if !IsUserIdentity(id) || id != "user:7(cache)" {
			t.Fatalf("unexpected identity: %s", id)
		}
		hc := c.(*HTTPClient)
		if hc.cfg.BaseURL != "https://user-api.example.com/v4" {
			t.Fatalf("unexpected base URL: %s", hc.cfg.BaseURL)
		}
		if hc.cfg.Headers["Authorization"] != "Bearer usr-tok-123" {
			t.Fatalf("missing bearer token: %#v", hc.cfg.Headers)
		}
		if _, exists := hc.cfg.Headers["PRIVATE-TOKEN"]; exists {
			t.Fatalf("expected private-token to be stripped: %#v", hc.cfg.Headers)
		}
	})

	t.Run("keep service token when configured", func(t *testing.T) {
		resolver := &fakeOAuthResolver{
			enabled: true,
			status:  models.UserOAuthStatus{Enabled: true, Authorized: true},
			token:   "usr-tok-456",
			source:  "refreshed",
		}
		cfg := &models.Config{
			CodeHubOAuth: models.CodeHubOAuthConfig{KeepServiceToken: true},
		}
		c, id := ResolveIdentityClient(context.Background(), base, resolver, cfg, 9, "CMC/demo")
		if id != "user:9(refreshed)" {
			t.Fatalf("unexpected identity: %s", id)
		}
		hc := c.(*HTTPClient)
		if hc.cfg.Headers["PRIVATE-TOKEN"] != "svc-secret" {
			t.Fatalf("expected private-token preserved: %#v", hc.cfg.Headers)
		}
	})

	t.Run("resource mismatch falls back to service", func(t *testing.T) {
		resolver := &fakeOAuthResolver{
			enabled: true,
			status:  models.UserOAuthStatus{Enabled: true, Authorized: true, GrantedResources: []string{"CMC/other"}},
			token:   "usr-tok-789",
			source:  "cache",
		}
		c, id := ResolveIdentityClient(context.Background(), base, resolver, nil, 7, "CMC/demo")
		if c != base || id != "service(fallback:resource_mismatch)" {
			t.Fatalf("unexpected fallback: client=%v id=%s", c, id)
		}
	})

	t.Run("unavailable and decrypt error fallback reasons", func(t *testing.T) {
		r1 := &fakeOAuthResolver{enabled: true, err: svcerr.ErrOAuthUnavailable}
		if _, id := ResolveIdentityClient(context.Background(), base, r1, nil, 7, "CMC/demo"); id != "service(fallback:no_token)" {
			t.Fatalf("expected no_token, got %s", id)
		}
		r2 := &fakeOAuthResolver{enabled: true, err: errors.New("failed to decrypt access token")}
		if _, id := ResolveIdentityClient(context.Background(), base, r2, nil, 7, "CMC/demo"); id != "service(fallback:decrypt_error)" {
			t.Fatalf("expected decrypt_error, got %s", id)
		}
		r3 := &fakeOAuthResolver{enabled: true, err: errors.New("network timeout")}
		if _, id := ResolveIdentityClient(context.Background(), base, r3, nil, 7, "CMC/demo"); id != "service(fallback:resolve_error)" {
			t.Fatalf("expected resolve_error, got %s", id)
		}
	})
}

type fakeRepoScopedOAuthResolver struct {
	fakeOAuthResolver
	byRepo map[string]string
	errMap map[string]error
}

func (f *fakeRepoScopedOAuthResolver) ResolveAccessTokenForRepo(_ context.Context, _ uint, repoPath string) (string, string, error) {
	if err, ok := f.errMap[repoPath]; ok {
		return "", "", err
	}
	if tok, ok := f.byRepo[repoPath]; ok {
		return tok, "cache", nil
	}
	return "", "", svcerr.ErrOAuthUnavailable
}

func TestResolveIdentityClient_RepoScopedResolver(t *testing.T) {
	base := NewHTTPClient(models.CodeHubConfig{
		BaseURL: "https://api.example.com/v4",
		Headers: map[string]string{"private-token": "svc"},
	}, http.DefaultClient)

	scoped := &fakeRepoScopedOAuthResolver{
		fakeOAuthResolver: fakeOAuthResolver{
			enabled: true,
			status: models.UserOAuthStatus{
				Enabled:          true,
				Authorized:       true,
				GrantedResources: []string{"CMC/a", "CMC/b"},
			},
		},
		byRepo: map[string]string{
			"CMC/a": "tok-a",
			"CMC/b": "tok-b",
		},
	}

	cA, idA := ResolveIdentityClient(context.Background(), base, scoped, nil, 10, "CMC/a")
	if idA != "user:10(cache)" || cA.(*HTTPClient).cfg.Headers["Authorization"] != "Bearer tok-a" {
		t.Fatalf("expected tok-a, got id=%s headers=%#v", idA, cA.(*HTTPClient).cfg.Headers)
	}
	cB, idB := ResolveIdentityClient(context.Background(), base, scoped, nil, 10, "CMC/b")
	if idB != "user:10(cache)" || cB.(*HTTPClient).cfg.Headers["Authorization"] != "Bearer tok-b" {
		t.Fatalf("expected tok-b, got id=%s headers=%#v", idB, cB.(*HTTPClient).cfg.Headers)
	}
	cC, idC := ResolveIdentityClient(context.Background(), base, scoped, nil, 10, "CMC/c")
	if cC != base || idC != "service(fallback:resource_mismatch)" {
		t.Fatalf("expected resource_mismatch fallback for CMC/c, got %s", idC)
	}
}

func TestNormalizeCodeHubOAuthResourceKey(t *testing.T) {
	if got := models.NormalizeCodeHubOAuthResourceKey(""); got != "" {
		t.Fatalf("expected empty key, got %q", got)
	}
	if got := models.NormalizeCodeHubOAuthResourceKey(" /CMC/demo/ "); got != "CMC/demo" {
		t.Fatalf("expected CMC/demo, got %q", got)
	}
	if got := models.NormalizeCodeHubOAuthResourceKey("CMC/b, CMC/a/, CMC/a"); got != "CMC/a,CMC/b" {
		t.Fatalf("expected sorted dedup key CMC/a,CMC/b, got %q", got)
	}
}
