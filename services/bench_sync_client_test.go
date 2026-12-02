package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
)

func TestBenchSyncClient_TokenPassthroughAndServiceJWT(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_bench_sync_tok", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated db must not be nil")
	}

	var lastAuthHeader string
	var callCount int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&callCount, 1)
		lastAuthHeader = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"project_id":"101","bench_repo_id":11,"action":"created"}]}`))
	}))
	defer srv.Close()

	grp := models.ManagedGroup{ID: 1, Name: "infra", Path: "infra", FullPath: "infra"}
	if err := db.Create(&grp).Error; err != nil {
		t.Fatalf("create group failed: %v", err)
	}
	repo := models.ManagedRepository{
		ID:             101,
		ManagedGroupID: grp.ID,
		Name:           "repo-auth",
		SSHURL:         "git@example.com:infra/repo-auth.git",
		SyncToBench:    true,
	}
	if err := db.Create(&repo).Error; err != nil {
		t.Fatalf("create repo failed: %v", err)
	}

	store := NewGormBenchSyncStore(db)
	authCfg := models.AuthConfig{
		JWTSecret:    "shared-jwt-secret-123456",
		SystemUserID: 77,
	}

	// 1. BaseURL 为空时优雅跳过
	skipClient := NewBenchSyncClient(models.BenchSyncConfig{BaseURL: ""}, authCfg, store, srv.Client())
	resSkip, err := skipClient.SyncManagedReposToBench(context.Background(), []models.ManagedRepository{repo}, "caller-tok")
	if err != nil {
		t.Fatalf("expected nil err when base_url empty, got %v", err)
	}
	if resSkip != nil || atomic.LoadInt32(&callCount) != 0 {
		t.Fatalf("expected no HTTP calls when base_url empty, calls=%d", atomic.LoadInt32(&callCount))
	}

	// 2. 传入 callerToken 时原样透传
	client := NewBenchSyncClient(models.BenchSyncConfig{
		BaseURL:    srv.URL,
		Timeout:    3 * time.Second,
		RetryCount: 1,
	}, authCfg, store, srv.Client())

	_, err = client.SyncManagedReposToBench(context.Background(), []models.ManagedRepository{repo}, "user-caller-token-123")
	if err != nil {
		t.Fatalf("sync with callerToken failed: %v", err)
	}
	if lastAuthHeader != "Bearer user-caller-token-123" {
		t.Fatalf("expected passthrough token, got %q", lastAuthHeader)
	}

	// 3. callerToken 为空时签发服务 JWT（含 pipeline_admin）
	_, err = client.SyncManagedReposToBench(context.Background(), []models.ManagedRepository{repo}, "")
	if err != nil {
		t.Fatalf("sync with service JWT failed: %v", err)
	}
	if !strings.HasPrefix(lastAuthHeader, "Bearer ") {
		t.Fatalf("expected Bearer JWT, got %q", lastAuthHeader)
	}
	rawJWT := strings.TrimPrefix(lastAuthHeader, "Bearer ")
	claims, err := commonAuth.ParseToken(rawJWT, "shared-jwt-secret-123456")
	if err != nil {
		t.Fatalf("failed to parse service JWT: %v", err)
	}
	if claims.UserID != 77 {
		t.Fatalf("expected SystemUserID=77, got %d", claims.UserID)
	}
	hasRole := false
	for _, role := range claims.Roles {
		if role == commonAuth.RolePipelineAdmin {
			hasRole = true
		}
	}
	if !hasRole {
		t.Fatalf("expected RolePipelineAdmin in JWT roles, got %+v", claims.Roles)
	}
}

func TestBenchSyncClient_SyncAndRetryAndStateWriteback(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_bench_sync_retry", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated db must not be nil")
	}

	grp := models.ManagedGroup{ID: 2, Name: "core", Path: "core", FullPath: "tech/core"}
	if err := db.Create(&grp).Error; err != nil {
		t.Fatalf("create group failed: %v", err)
	}

	repoOK := models.ManagedRepository{
		ID:             201,
		ManagedGroupID: grp.ID,
		Name:           "repo-ok",
		SSHURL:         "git@example.com:tech/core/repo-ok.git",
		HTTPURL:        "https://example.com/tech/core/repo-ok.git",
		DefaultBranch:  "main",
		SyncToBench:    true,
	}
	repoConflict := models.ManagedRepository{
		ID:             202,
		ManagedGroupID: grp.ID,
		Name:           "repo-conflict",
		SSHURL:         "git@example.com:tech/core/repo-conflict.git",
		SyncToBench:    true,
	}
	_ = db.Create(&repoOK).Error
	_ = db.Create(&repoConflict).Error

	var attempts int32
	var capturedPayloads []map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		body, _ := io.ReadAll(r.Body)
		var parsed map[string]interface{}
		_ = json.Unmarshal(body, &parsed)
		capturedPayloads = append(capturedPayloads, parsed)

		if n == 1 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"upstream timeout"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results":[
				{"project_id":"201","bench_repo_id":88,"action":"updated"},
				{"project_id":"202","action":"conflict","error":"代码仓名称冲突"}
			]
		}`))
	}))
	defer srv.Close()

	store := NewGormBenchSyncStore(db)
	authCfg := models.AuthConfig{JWTSecret: "shared-jwt-secret-retry", SystemUserID: 1}
	client := NewBenchSyncClient(models.BenchSyncConfig{
		BaseURL:    srv.URL,
		Timeout:    3 * time.Second,
		RetryCount: 2,
	}, authCfg, store, srv.Client())

	results, err := client.SyncManagedRepoIDsToBench(context.Background(), []uint{201, 202}, "tok-1")
	if err != nil {
		t.Fatalf("expected retry success, got err: %v", err)
	}
	if atomic.LoadInt32(&attempts) != 2 {
		t.Fatalf("expected 2 attempts (1 retry), got %d", atomic.LoadInt32(&attempts))
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}

	itemsRaw, ok := capturedPayloads[0]["items"].([]interface{})
	if !ok || len(itemsRaw) != 2 {
		t.Fatalf("unexpected items payload: %+v", capturedPayloads[0])
	}
	firstItem := itemsRaw[0].(map[string]interface{})
	if firstItem["department_id"] != float64(0) || firstItem["subsystem_id"] != float64(0) {
		t.Fatalf("expected department_id=0 and subsystem_id=0 sentinel for nil pointers, got %+v", firstItem)
	}
	if rm, ok := firstItem["related_members"].([]interface{}); !ok || len(rm) != 0 {
		t.Fatalf("expected empty slice [] for related_members, got %#v", firstItem["related_members"])
	}
	if firstItem["managed_group_path"] != "tech/core" {
		t.Fatalf("expected managed_group_path=tech/core, got %v", firstItem["managed_group_path"])
	}

	var r201, r202 models.ManagedRepository
	db.First(&r201, 201)
	db.First(&r202, 202)
	if r201.BenchSyncStatus != "synced" || r201.BenchSyncError != "" || r201.BenchSyncedAt == nil {
		t.Fatalf("expected r201 synced, got %+v", r201)
	}
	if r202.BenchSyncStatus != "failed" || !strings.Contains(r202.BenchSyncError, "代码仓名称冲突") {
		t.Fatalf("expected r202 failed with conflict error, got %+v", r202)
	}

	// 4xx 不重试（仅 1 次请求）
	var count4xx int32
	srv400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&count4xx, 1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad request"}`))
	}))
	defer srv400.Close()
	client400 := NewBenchSyncClient(models.BenchSyncConfig{
		BaseURL:    srv400.URL,
		RetryCount: 2,
	}, authCfg, store, srv400.Client())
	if _, err := client400.SyncManagedRepoIDsToBench(context.Background(), []uint{201}, "tok-1"); err == nil {
		t.Fatal("expected error on 400")
	}
	if atomic.LoadInt32(&count4xx) != 1 {
		t.Fatalf("expected 4xx not retried (1 attempt), got %d", atomic.LoadInt32(&count4xx))
	}

	// 持续 500 失败测试
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"internal error"}`))
	}))
	defer srv500.Close()
	client500 := NewBenchSyncClient(models.BenchSyncConfig{
		BaseURL:    srv500.URL,
		RetryCount: 1,
	}, authCfg, store, srv500.Client())

	_, err = client500.SyncManagedRepoIDsToBench(context.Background(), []uint{201}, "tok-1")
	if err == nil {
		t.Fatalf("expected error on persistent 500")
	}
	db.First(&r201, 201)
	if r201.BenchSyncStatus != "failed" || r201.BenchSyncError == "" {
		t.Fatalf("expected r201 marked failed on 500, got %+v", r201)
	}
}

func TestBenchSyncClient_DeactivateRepos(t *testing.T) {
	t.Parallel()

	var capturedPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"project_id":"301","bench_repo_id":55,"affected_arch_count":3,"action":"deactivated"}]}`))
	}))
	defer srv.Close()

	client := NewBenchSyncClient(models.BenchSyncConfig{BaseURL: srv.URL}, models.AuthConfig{
		JWTSecret:    "shared-jwt-secret-deact",
		SystemUserID: 1,
	}, nil, srv.Client())

	res, err := client.DeactivateManagedRepoProjectIDsInBench(context.Background(), []string{"301"}, "offboard test", "tok-deact")
	if err != nil {
		t.Fatalf("deactivate failed: %v", err)
	}
	if capturedPath != "/api/repos/deactivate-from-managed" {
		t.Fatalf("unexpected path: %s", capturedPath)
	}
	if len(res) != 1 || res[0].AffectedArchCount != 3 || res[0].Action != "deactivated" {
		t.Fatalf("unexpected deactivate results: %+v", res)
	}
}
