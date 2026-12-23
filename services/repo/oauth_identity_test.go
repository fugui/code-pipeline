package repo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/svcerr"
)

type repoTestOAuthResolver struct {
	enabled   bool
	tokens    map[uint]string
	resources map[uint][]string
}

func (f *repoTestOAuthResolver) Enabled() bool { return f.enabled }
func (f *repoTestOAuthResolver) ResolveAccessToken(_ context.Context, userID uint) (string, string, error) {
	if tok, ok := f.tokens[userID]; ok && tok != "" {
		return tok, "cache", nil
	}
	return "", "", svcerr.ErrOAuthUnavailable
}
func (f *repoTestOAuthResolver) Status(_ context.Context, userID uint) models.UserOAuthStatus {
	tok := f.tokens[userID]
	return models.UserOAuthStatus{
		Enabled:          f.enabled,
		Authorized:       tok != "",
		GrantedResources: f.resources[userID],
	}
}

func TestRepoServiceAndBranchAuditor_PreferUserOAuth(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "repo_user_oauth")
	store := repositories.NewStore(db)

	db.Create(&models.ManagedGroup{ID: 1, Name: "CMC", Path: "CMC", FullPath: "CMC"})
	db.Create(&models.ManagedRepository{
		ID:             301,
		ManagedGroupID: 1,
		Name:           "demo-oauth",
		DefaultBranch:  "master",
		IsActive:       true,
	})

	var (
		mu       sync.Mutex
		svcHits  int
		userHits []string
		userPriv []string
	)
	svcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		svcHits++
		mu.Unlock()
		switch r.URL.Path {
		case "/projects/301/members/all":
			_, _ = w.Write([]byte(`[{"id":1,"username":"svc-member","access_level":30}]`))
		default:
			_, _ = w.Write([]byte(`{"id":301,"branch_count":0}`))
		}
	}))
	defer svcSrv.Close()

	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		userHits = append(userHits, r.Method+" "+r.URL.Path+"|"+r.Header.Get("Authorization"))
		userPriv = append(userPriv, r.Header.Get("private-token"))
		mu.Unlock()
		switch r.URL.Path {
		case "/projects/301/members/all":
			_, _ = w.Write([]byte(`[{"id":2,"username":"user-member","access_level":40}]`))
		case "/projects/301":
			_, _ = w.Write([]byte(`{"id":301,"branch_count":1}`))
		case "/projects/301/repository/branches":
			_, _ = w.Write([]byte(`[{"name":"feature-a","merged":false,"protected":false,"commit":{"id":"h1","committed_date":"2026-12-20T00:00:00Z","author_name":"Alice","author_email":"a@example.com"}}]`))
		default:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer userSrv.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = svcSrv.URL
	cfg.CodeHub.Headers = map[string]string{"private-token": "svc-secret"}
	cfg.CodeHubOAuth.Enabled = true
	cfg.CodeHubOAuth.UserAPIBaseURL = userSrv.URL

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), svcSrv.Client())
	resolver := &repoTestOAuthResolver{
		enabled:   true,
		tokens:    map[uint]string{10: "usr-tok-repo"},
		resources: map[uint][]string{10: {"CMC/demo-oauth"}},
	}

	auditor := NewBranchAuditor(db, chClient)
	auditor.SetOAuthTokenResolver(resolver, cfg)

	svc := NewRepoService(store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, chClient, nil, auditor)
	svc.SetConfig(cfg)
	svc.SetOAuthTokenResolver(resolver)

	userCtx := codehub.WithOAuthUserID(context.Background(), 10)

	// 1. GetRemoteMembers 使用用户 OAuth（覆盖当前仓）
	members, err := svc.GetRemoteMembers(userCtx, 301)
	if err != nil {
		t.Fatalf("GetRemoteMembers failed: %v", err)
	}
	if members.Summary.Total != 1 || members.Items[0].Username != "user-member" {
		t.Fatalf("expected user-member from user server, got %+v", members)
	}

	// 2. CreateBranch 使用用户 OAuth
	if _, err := svc.CreateBranch(userCtx, 301, "feature-new", "master"); err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}

	// 3. CleanupBranches 及后续自动触发的分支审计均使用用户 OAuth
	if _, err := svc.CleanupBranches(userCtx, 301, []string{"feature-a"}); err != nil {
		t.Fatalf("CleanupBranches failed: %v", err)
	}

	mu.Lock()
	if svcHits != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 service hits when user authorized, got %d", svcHits)
	}
	if len(userHits) < 4 {
		mu.Unlock()
		t.Fatalf("expected >= 4 user server requests, got %v", userHits)
	}
	for i, priv := range userPriv {
		if priv != "" {
			mu.Unlock()
			t.Fatalf("expected private-token stripped on req %d, got %q", i, priv)
		}
	}
	mu.Unlock()

	// 4. 跨仓授权不匹配时回落公共服务账号
	resolver.resources[10] = []string{"CMC/other-repo"}
	membersFallback, err := svc.GetRemoteMembers(userCtx, 301)
	if err != nil {
		t.Fatalf("fallback GetRemoteMembers failed: %v", err)
	}
	if membersFallback.Items[0].Username != "svc-member" {
		t.Fatalf("expected svc-member on mismatch fallback, got %+v", membersFallback)
	}
	mu.Lock()
	if svcHits == 0 {
		mu.Unlock()
		t.Fatalf("expected service hit on fallback")
	}
	mu.Unlock()
}

type repoDelegatedOAuthResolver struct {
	repoTestOAuthResolver
	candidates []codehub.DelegatedTokenCandidate
}

func (f *repoDelegatedOAuthResolver) ResolveDelegatedTokensForRepo(_ context.Context, _ string, _ uint) []codehub.DelegatedTokenCandidate {
	return f.candidates
}

func TestGormBranchAuditor_BackgroundDelegatedFallback(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "branch_audit_delegated")
	db.Create(&models.ManagedGroup{ID: 1, Name: "CMC", Path: "CMC", FullPath: "CMC"})
	db.Create(&models.ManagedRepository{
		ID: 401, ManagedGroupID: 1, Name: "bg-branch-repo", OwnerID: 10, DefaultBranch: "master", IsActive: true,
	})

	svcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error_code":"CH.00401008","error_msg":"svc forbidden"}`))
	}))
	defer svcSrv.Close()

	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer expired-owner" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code":"CH.00401008"}`))
			return
		}
		switch r.URL.Path {
		case "/projects/401":
			_, _ = w.Write([]byte(`{"id":401,"branch_count":1}`))
		case "/projects/401/repository/branches":
			_, _ = w.Write([]byte(`[{"name":"feat/bg","merged":false,"protected":false,"commit":{"id":"h2","committed_date":"2026-12-20T00:00:00Z","author_name":"Bob","author_email":"b@example.com"}}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer userSrv.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = svcSrv.URL
	cfg.CodeHubOAuth.Enabled = true
	cfg.CodeHubOAuth.UserAPIBaseURL = userSrv.URL

	ch := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), svcSrv.Client())
	auditor := NewBranchAuditor(db, ch)
	auditor.SetOAuthTokenResolver(&repoDelegatedOAuthResolver{
		repoTestOAuthResolver: repoTestOAuthResolver{enabled: true},
		candidates: []codehub.DelegatedTokenCandidate{
			{UserID: 10, TokenID: 1, Token: "expired-owner", Source: "cache"},
			{UserID: 20, TokenID: 2, Token: "valid-member", Source: "cache"},
		},
	}, cfg)

	if err := auditor.AuditSingleRepoBranches(context.Background(), 401); err != nil {
		t.Fatalf("AuditSingleRepoBranches with delegated fallback failed: %v", err)
	}
	var mon models.ManagedBranchMonitor
	if err := db.Where("managed_repository_id = ? AND branch_name = ?", 401, "feat/bg").First(&mon).Error; err != nil {
		t.Fatalf("expected branch monitor created via delegated token: %v", err)
	}
}
