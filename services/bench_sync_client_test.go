package services

import (
	"context"
	"encoding/json"
	"errors"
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

func TestBenchSyncClient_SyncUserDepartmentsInBench(t *testing.T) {
	t.Parallel()

	authCfg := models.AuthConfig{
		JWTSecret:    "shared-jwt-secret-dept",
		SystemUserID: 9,
	}

	// 1. BaseURL 为空时跳过
	skipClient := NewBenchSyncClient(models.BenchSyncConfig{BaseURL: ""}, authCfg, nil, nil)
	skipResp, err := skipClient.SyncUserDepartmentsInBench(context.Background(), []uint{1, 2}, 24)
	if err != nil || skipResp == nil || skipResp.Enabled {
		t.Fatalf("expected skipped disabled response when BaseURL empty, got resp=%+v err=%v", skipResp, err)
	}

	// 2. 分批 (20/批) + 内部 pipeline_admin JWT + 聚合统计
	var batchSizes []int
	var authTokens []string
	var batchCall int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/users/sync-departments" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		authTokens = append(authTokens, r.Header.Get("Authorization"))
		var req BenchUserDeptSyncRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode req: %v", err)
		}
		if req.StaleAfterHours != 24 {
			t.Fatalf("expected stale_after_hours=24, got %d", req.StaleAfterHours)
		}
		batchSizes = append(batchSizes, len(req.UserIDs))
		call := atomic.AddInt32(&batchCall, 1)

		results := make([]BenchUserDeptSyncItemResult, 0, len(req.UserIDs))
		for _, uid := range req.UserIDs {
			results = append(results, BenchUserDeptSyncItemResult{UserID: uid, Synced: true})
		}
		resp := BenchUserDeptSyncResponse{
			Enabled: true,
			Total:   len(req.UserIDs),
			Results: results,
		}
		if call == 1 {
			resp.Synced = 18
			resp.Skipped = 2
		} else {
			resp.Synced = 4
			resp.Failed = 1
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	client := NewBenchSyncClient(models.BenchSyncConfig{BaseURL: srv.URL}, authCfg, nil, srv.Client())
	// 传 25 个唯一 ID + 重复项 + 0
	ids := make([]uint, 0, 27)
	for i := uint(1); i <= 25; i++ {
		ids = append(ids, i)
	}
	ids = append(ids, 1, 0)

	agg, err := client.SyncUserDepartmentsInBench(context.Background(), ids, 24)
	if err != nil {
		t.Fatalf("SyncUserDepartmentsInBench failed: %v", err)
	}
	if len(batchSizes) != 2 || batchSizes[0] != 20 || batchSizes[1] != 5 {
		t.Fatalf("expected batches [20, 5], got %v", batchSizes)
	}
	if !agg.Enabled || agg.Total != 25 || agg.Synced != 22 || agg.Skipped != 2 || agg.Failed != 1 || len(agg.Results) != 25 {
		t.Fatalf("unexpected aggregated response: %+v", agg)
	}
	for _, tok := range authTokens {
		rawTok := strings.TrimPrefix(tok, "Bearer ")
		claims, parseErr := commonAuth.ParseToken(rawTok, authCfg.JWTSecret)
		if parseErr != nil {
			t.Fatalf("invalid internal service JWT: %v", parseErr)
		}
		hasPipelineAdmin := false
		for _, role := range claims.Roles {
			if role == commonAuth.RolePipelineAdmin {
				hasPipelineAdmin = true
			}
		}
		if !hasPipelineAdmin {
			t.Fatalf("expected pipeline_admin role in internal JWT, got %v", claims.Roles)
		}
	}

	// 3. enabled=false 早停
	var disabledCalls int32
	srvDisabled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&disabledCalls, 1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(BenchUserDeptSyncResponse{
			Enabled: false,
			Total:   20,
			Skipped: 20,
		})
	}))
	defer srvDisabled.Close()
	clientDisabled := NewBenchSyncClient(models.BenchSyncConfig{BaseURL: srvDisabled.URL}, authCfg, nil, srvDisabled.Client())
	disResp, err := clientDisabled.SyncUserDepartmentsInBench(context.Background(), ids, 24)
	if err != nil {
		t.Fatalf("unexpected error on disabled bench: %v", err)
	}
	if disResp.Enabled || disResp.Total != 25 || disResp.Skipped != 25 {
		t.Fatalf("expected early stop disabled summary total=25 skipped=25, got %+v", disResp)
	}
	if atomic.LoadInt32(&disabledCalls) != 1 {
		t.Fatalf("expected 1 batch call before early stop, got %d", atomic.LoadInt32(&disabledCalls))
	}
}

type mockBenchSyncStore struct {
	repos      []models.ManagedRepository
	groupPaths map[uint]string
}

func (m *mockBenchSyncStore) LoadManagedReposByIDs(ids []uint) ([]models.ManagedRepository, error) {
	return m.repos, nil
}
func (m *mockBenchSyncStore) FindGroupFullPaths(groupIDs []uint) (map[uint]string, error) {
	return m.groupPaths, nil
}
func (m *mockBenchSyncStore) MarkReposSyncFailed(repoIDs []uint, errMsg string) {}
func (m *mockBenchSyncStore) WritebackSyncResults(results []BenchSyncResult)    {}

func TestBenchSyncClient_SyncManagedRepoWithArchToBench_CloneToken(t *testing.T) {
	var seenCloneToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Items []BenchSyncItem `json:"items"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Items) == 1 {
			seenCloneToken = body.Items[0].CloneToken
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(BenchSyncResponse{
			Results: []BenchSyncResult{{ProjectID: "101", BenchRepoID: 901, Action: "created"}},
		})
	}))
	defer srv.Close()

	store := &mockBenchSyncStore{
		repos:      []models.ManagedRepository{{ID: 101, Name: "r1", ManagedGroupID: 1}},
		groupPaths: map[uint]string{1: "org/app"},
	}
	client := NewBenchSyncClient(models.BenchSyncConfig{BaseURL: srv.URL}, models.AuthConfig{JWTSecret: "secret-1"}, store, srv.Client())

	// 1. 正常换发 clone_token
	client.SetCloneTokenIssuer(func(_ context.Context, userID uint, projectID string) (string, error) {
		if userID != 42 || projectID != "101" {
			t.Fatalf("unexpected issuer args: user=%d project=%s", userID, projectID)
		}
		return "ci-clone-tok-xyz", nil
	})
	if _, err := client.SyncManagedRepoWithArchToBench(context.Background(), 101, nil, 42); err != nil {
		t.Fatalf("SyncManagedRepoWithArchToBench: %v", err)
	}
	if seenCloneToken != "ci-clone-tok-xyz" {
		t.Fatalf("expected clone_token='ci-clone-tok-xyz', got %q", seenCloneToken)
	}

	// 2. actorUserID=0 或 issuer 失败均优雅降级为空 clone_token，不阻断同步
	seenCloneToken = "stale"
	if _, err := client.SyncManagedRepoWithArchToBench(context.Background(), 101, nil, 0); err != nil {
		t.Fatalf("actorUserID=0 call failed: %v", err)
	}
	if seenCloneToken != "" {
		t.Fatalf("expected empty clone_token for actorUserID=0, got %q", seenCloneToken)
	}

	client.SetCloneTokenIssuer(func(_ context.Context, _ uint, _ string) (string, error) {
		return "", errors.New("ci_tokens 500")
	})
	if _, err := client.SyncManagedRepoWithArchToBench(context.Background(), 101, nil, 42); err != nil {
		t.Fatalf("issuer error should not block sync: %v", err)
	}
	if seenCloneToken != "" {
		t.Fatalf("expected empty clone_token when issuer fails, got %q", seenCloneToken)
	}
}
