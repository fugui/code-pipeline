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
	"code-pipeline/database"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
)

func setupBenchSyncTestDB(t *testing.T) {
	t.Helper()
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })

	db := testdb.SetupIsolatedDB(t, "pipeline_bench_sync", testutil.PipelineModels()...)
	if db == nil {
		return
	}
	database.DB = db
}

func saveBenchSyncConfig(t *testing.T) {
	t.Helper()
	oldCfg := models.AppConfig.BenchSync
	oldSecret := models.AppConfig.Auth.JWTSecret
	oldSysID := models.AppConfig.Auth.SystemUserID
	t.Cleanup(func() {
		models.AppConfig.BenchSync = oldCfg
		models.AppConfig.Auth.JWTSecret = oldSecret
		models.AppConfig.Auth.SystemUserID = oldSysID
	})
}

func TestBenchSyncClient_TokenPassthroughAndServiceJWT(t *testing.T) {
	setupBenchSyncTestDB(t)
	if database.DB == nil {
		return
	}
	saveBenchSyncConfig(t)

	models.AppConfig.Auth.JWTSecret = "shared-jwt-secret-123456"
	models.AppConfig.Auth.SystemUserID = 77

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
	database.DB.Create(&grp)
	repo := models.ManagedRepository{
		ID:             101,
		ManagedGroupID: grp.ID,
		Name:           "repo-auth",
		SSHURL:         "git@example.com:infra/repo-auth.git",
		SyncToBench:    true,
	}
	database.DB.Create(&repo)

	// 1. BaseURL 为空时优雅跳过
	models.AppConfig.BenchSync.BaseURL = ""
	resSkip, err := SyncManagedReposToBench(context.Background(), []models.ManagedRepository{repo}, "caller-tok")
	if err != nil {
		t.Fatalf("expected nil err when base_url empty, got %v", err)
	}
	if resSkip != nil || atomic.LoadInt32(&callCount) != 0 {
		t.Fatalf("expected no HTTP calls when base_url empty, calls=%d", atomic.LoadInt32(&callCount))
	}

	// 2. 传入 callerToken 时原样透传
	models.AppConfig.BenchSync.BaseURL = srv.URL
	models.AppConfig.BenchSync.Timeout = 3 * time.Second
	models.AppConfig.BenchSync.RetryCount = 1

	_, err = SyncManagedReposToBench(context.Background(), []models.ManagedRepository{repo}, "user-caller-token-123")
	if err != nil {
		t.Fatalf("sync with callerToken failed: %v", err)
	}
	if lastAuthHeader != "Bearer user-caller-token-123" {
		t.Fatalf("expected passthrough token, got %q", lastAuthHeader)
	}

	// 3. callerToken 为空时签发服务 JWT（含 pipeline_admin）
	_, err = SyncManagedReposToBench(context.Background(), []models.ManagedRepository{repo}, "")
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
	setupBenchSyncTestDB(t)
	if database.DB == nil {
		return
	}
	saveBenchSyncConfig(t)

	models.AppConfig.Auth.JWTSecret = "shared-jwt-secret-retry"
	models.AppConfig.Auth.SystemUserID = 1

	grp := models.ManagedGroup{ID: 2, Name: "core", Path: "core", FullPath: "tech/core"}
	database.DB.Create(&grp)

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
	database.DB.Create(&repoOK)
	database.DB.Create(&repoConflict)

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

	models.AppConfig.BenchSync.BaseURL = srv.URL
	models.AppConfig.BenchSync.Timeout = 3 * time.Second
	models.AppConfig.BenchSync.RetryCount = 2

	results, err := SyncManagedRepoIDsToBench(context.Background(), []uint{201, 202}, "tok-1")
	if err != nil {
		t.Fatalf("expected retry success, got err: %v", err)
	}
	if atomic.LoadInt32(&attempts) != 2 {
		t.Fatalf("expected 2 attempts (1 retry), got %d", atomic.LoadInt32(&attempts))
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}

	// 验证清空 DepartmentID/SubsystemID/RelatedMembers 发送哨兵值 0 / []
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

	// 验证数据库状态回写
	var r201, r202 models.ManagedRepository
	database.DB.First(&r201, 201)
	database.DB.First(&r202, 202)
	if r201.BenchSyncStatus != "synced" || r201.BenchSyncError != "" || r201.BenchSyncedAt == nil {
		t.Fatalf("expected r201 synced, got %+v", r201)
	}
	if r202.BenchSyncStatus != "failed" || !strings.Contains(r202.BenchSyncError, "代码仓名称冲突") {
		t.Fatalf("expected r202 failed with conflict error, got %+v", r202)
	}

	// 持续 500 失败测试
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"internal error"}`))
	}))
	defer srv500.Close()
	models.AppConfig.BenchSync.BaseURL = srv500.URL
	models.AppConfig.BenchSync.RetryCount = 1

	_, err = SyncManagedRepoIDsToBench(context.Background(), []uint{201}, "tok-1")
	if err == nil {
		t.Fatalf("expected error on persistent 500")
	}
	database.DB.First(&r201, 201)
	if r201.BenchSyncStatus != "failed" || r201.BenchSyncError == "" {
		t.Fatalf("expected r201 marked failed on 500, got %+v", r201)
	}
}

func TestBenchSyncClient_DeactivateRepos(t *testing.T) {
	setupBenchSyncTestDB(t)
	if database.DB == nil {
		return
	}
	saveBenchSyncConfig(t)

	models.AppConfig.Auth.JWTSecret = "shared-jwt-secret-deact"
	models.AppConfig.Auth.SystemUserID = 1

	var capturedPath string
	var capturedBody map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &capturedBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"project_id":"301","bench_repo_id":55,"affected_arch_count":3,"action":"deactivated"}]}`))
	}))
	defer srv.Close()

	models.AppConfig.BenchSync.BaseURL = srv.URL
	res, err := DeactivateManagedRepoProjectIDsInBench(context.Background(), []string{"301"}, "offboard test", "tok-deact")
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
