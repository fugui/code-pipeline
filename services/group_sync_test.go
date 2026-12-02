package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"code-common/backend/testdb"
	"code-pipeline/database"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
)

func setupGroupSyncTestDB(t *testing.T) {
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })

	db := testdb.SetupIsolatedDB(t, "pipeline_group_sync", testutil.PipelineModels()...)
	if db == nil {
		return
	}
	database.DB = db
}

func TestSyncGroupRecursiveSkipHidden(t *testing.T) {
	setupGroupSyncTestDB(t)

	// 1. 在本地数据库存入一个 is_hidden = true 的分组
	t1 := time.Now()
	// 先删除旧数据以防主键冲突
	database.DB.Exec("DELETE FROM managed_groups WHERE id = 999")

	hiddenGroup := models.ManagedGroup{
		ID:        999,
		Name:      "HiddenGroup",
		Path:      "HiddenGroup",
		FullPath:  "HiddenGroup",
		ParentID:  nil,
		SyncedAt:  &t1,
		IsHidden:  true,
		CreatedAt: t1,
	}
	database.DB.Create(&hiddenGroup)

	// 2. 尝试对其执行 syncGroupRecursive（通过 DI 构造队列）
	q := NewGroupSyncQueue(database.DB, DefaultCodeHubClient(), nil, nil, 1*time.Millisecond)
	ctx := context.Background()
	err := q.syncGroupRecursive(ctx, 999, 1)

	// 3. 断言返回值应该为 nil 且没有任何网络请求或报错
	if err != nil {
		t.Fatalf("syncGroupRecursive returned error: %v", err)
	}

	// 4. 清理测试数据
	database.DB.Delete(&hiddenGroup)
	t.Log("syncGroupRecursive skipped hidden group successfully.")
}

func TestSyncGroupRecursiveUpdatesSubgroupTime(t *testing.T) {
	setupGroupSyncTestDB(t)

	// 1. 本地数据库中创建测试组
	database.DB.Exec("DELETE FROM managed_groups WHERE id IN (9001, 9002)")

	parentID := uint(9001)
	g1 := models.ManagedGroup{
		ID:        9001,
		Name:      "infra",
		Path:      "infra",
		FullPath:  "infra",
		ParentID:  nil,
		SyncedAt:  nil,
		IsHidden:  false,
		CreatedAt: time.Now(),
	}
	g2 := models.ManagedGroup{
		ID:        9002,
		Name:      "sub",
		Path:      "sub",
		FullPath:  "infra/sub",
		ParentID:  &parentID,
		SyncedAt:  nil,
		IsHidden:  false,
		CreatedAt: time.Now(),
	}
	database.DB.Create(&g1)
	database.DB.Create(&g2)

	// 2. Mock 接口返回
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if r.Method == "GET" && path == "/api/v1/groups/9001/subgroups" {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`[{"id":9002,"name":"sub","path":"sub","full_path":"infra/sub"}]`))
			return
		}
		if r.Method == "GET" && path == "/api/v1/groups/9001/projects" {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","result":[]}`))
			return
		}
		if r.Method == "GET" && path == "/api/v1/groups/9002/subgroups" {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`[]`))
			return
		}
		if r.Method == "GET" && path == "/api/v1/groups/9002/projects" {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success","result":[]}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	origBaseURL := GitPlatformBaseURL
	GitPlatformBaseURL = server.URL + "/api/v1"
	defer func() {
		GitPlatformBaseURL = origBaseURL
	}()

	// 3. 执行同步
	q := NewGroupSyncQueue(database.DB, DefaultCodeHubClient(), nil, nil, 1*time.Millisecond)
	ctx := context.Background()
	err := q.syncGroupRecursive(ctx, 9001, 1)
	if err != nil {
		t.Fatalf("syncGroupRecursive returned error: %v", err)
	}

	// 4. 断言父组和子组的 synced_at 均已被更新
	var res1 models.ManagedGroup
	var res2 models.ManagedGroup
	database.DB.First(&res1, 9001)
	database.DB.First(&res2, 9002)

	if res1.SyncedAt == nil {
		t.Error("Expected root group synced_at to be non-nil")
	}
	if res2.SyncedAt == nil {
		t.Error("Expected subgroup synced_at to be non-nil")
	}

	// 5. 清理测试数据
	database.DB.Delete(&g1)
	database.DB.Delete(&g2)
}

func TestGroupSyncIncrementalPush(t *testing.T) {
	setupGroupSyncTestDB(t)
	if database.DB == nil {
		return
	}

	oldGit := GitPlatformBaseURL
	oldBench := models.AppConfig.BenchSync
	oldSecret := models.AppConfig.Auth.JWTSecret
	t.Cleanup(func() {
		GitPlatformBaseURL = oldGit
		models.AppConfig.BenchSync = oldBench
		models.AppConfig.Auth.JWTSecret = oldSecret
	})

	models.AppConfig.Auth.JWTSecret = "group-sync-inc-secret"

	grp := models.ManagedGroup{ID: 9501, Name: "inc", Path: "inc", FullPath: "org/inc"}
	database.DB.Create(&grp)

	// A: sync_to_bench=true，远端改名+归档
	// B: sync_to_bench=true，无变化
	// C: sync_to_bench=false，远端改名
	// D: sync_to_bench=true，远端已删除
	repoA := models.ManagedRepository{ID: 9601, ManagedGroupID: grp.ID, Name: "repo-a", SSHURL: "git@example.com:org/inc/repo-a.git", HTTPURL: "https://example.com/org/inc/repo-a.git", SyncToBench: true, IsActive: true}
	repoB := models.ManagedRepository{ID: 9602, ManagedGroupID: grp.ID, Name: "repo-b", SSHURL: "git@example.com:org/inc/repo-b.git", HTTPURL: "https://example.com/org/inc/repo-b.git", SyncToBench: true, IsActive: true}
	repoC := models.ManagedRepository{ID: 9603, ManagedGroupID: grp.ID, Name: "repo-c", SSHURL: "git@example.com:org/inc/repo-c.git", HTTPURL: "https://example.com/org/inc/repo-c.git", SyncToBench: false, IsActive: true}
	repoD := models.ManagedRepository{ID: 9604, ManagedGroupID: grp.ID, Name: "repo-d", SSHURL: "git@example.com:org/inc/repo-d.git", HTTPURL: "https://example.com/org/inc/repo-d.git", SyncToBench: true, IsActive: true}
	database.DB.Create(&repoA)
	database.DB.Create(&repoB)
	database.DB.Create(&repoC)
	database.DB.Create(&repoD)

	gitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/groups/9501/projects" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","result":[
				{"id":9601,"name":"repo-a-renamed","ssh_url_to_repo":"git@example.com:org/inc/repo-a-renamed.git","http_url_to_repo":"https://example.com/org/inc/repo-a-renamed.git","archived":true},
				{"id":9602,"name":"repo-b","ssh_url_to_repo":"git@example.com:org/inc/repo-b.git","http_url_to_repo":"https://example.com/org/inc/repo-b.git","archived":false},
				{"id":9603,"name":"repo-c-renamed","ssh_url_to_repo":"git@example.com:org/inc/repo-c-renamed.git","http_url_to_repo":"https://example.com/org/inc/repo-c-renamed.git","archived":false}
			]}`))
			return
		}
		if r.URL.Path == "/api/v1/groups/9501/subgroups" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer gitSrv.Close()
	GitPlatformBaseURL = gitSrv.URL + "/api/v1"

	var mu sync.Mutex
	var pushedIDs []string
	var deactivatedIDs []string
	benchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/api/repos/sync-from-managed" {
			var req struct {
				Items []struct {
					ProjectID string `json:"project_id"`
				} `json:"items"`
			}
			_ = json.Unmarshal(b, &req)
			var res []map[string]interface{}
			for _, it := range req.Items {
				pushedIDs = append(pushedIDs, it.ProjectID)
				res = append(res, map[string]interface{}{"project_id": it.ProjectID, "bench_repo_id": 1, "action": "updated"})
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": res})
			return
		}
		if r.URL.Path == "/api/repos/deactivate-from-managed" {
			var req struct {
				ProjectIDs []string `json:"project_ids"`
			}
			_ = json.Unmarshal(b, &req)
			deactivatedIDs = append(deactivatedIDs, req.ProjectIDs...)
			var res []map[string]interface{}
			for _, pid := range req.ProjectIDs {
				res = append(res, map[string]interface{}{"project_id": pid, "bench_repo_id": 1, "affected_arch_count": 0, "action": "deactivated"})
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": res})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer benchSrv.Close()
	models.AppConfig.BenchSync.BaseURL = benchSrv.URL
	models.AppConfig.BenchSync.Timeout = 3 * time.Second

	q := NewGroupSyncQueue(database.DB, DefaultCodeHubClient(), DefaultBenchSyncClient(), nil, 1*time.Millisecond)
	if err := q.syncSingleGroupDirect(context.Background(), 9501, 1); err != nil {
		t.Fatalf("syncSingleGroupDirect failed: %v", err)
	}

	if len(pushedIDs) != 1 || pushedIDs[0] != "9601" {
		t.Fatalf("expected only changed sync_to_bench=true repo 9601 pushed, got %+v", pushedIDs)
	}
	if len(deactivatedIDs) != 1 || deactivatedIDs[0] != "9604" {
		t.Fatalf("expected deleted sync_to_bench=true repo 9604 deactivated, got %+v", deactivatedIDs)
	}
}

func TestGroupSyncQueue_GracefulShutdown(t *testing.T) {
	setupGroupSyncTestDB(t)
	if database.DB == nil {
		return
	}

	grp := models.ManagedGroup{ID: 9701, Name: "shutdown-grp", Path: "shutdown-grp", FullPath: "org/shutdown-grp"}
	if err := database.DB.Create(&grp).Error; err != nil {
		t.Fatalf("create group failed: %v", err)
	}

	requestStarted := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(requestStarted) })
		select {
		case <-r.Context().Done():
			w.WriteHeader(http.StatusRequestTimeout)
		case <-time.After(5 * time.Second):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":[]}`))
		}
	}))
	defer server.Close()

	oldGit := GitPlatformBaseURL
	GitPlatformBaseURL = server.URL + "/api/v1"
	t.Cleanup(func() { GitPlatformBaseURL = oldGit })

	q := NewGroupSyncQueue(database.DB, DefaultCodeHubClient(), nil, nil, 1*time.Millisecond)
	q.Start(context.Background())

	if err := q.Enqueue(grp.ID, 1); err != nil {
		t.Fatalf("Enqueue failed: %v", err)
	}

	select {
	case <-requestStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for sync worker to begin remote request")
	}

	q.Stop()

	done := make(chan struct{})
	go func() {
		q.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("GroupSyncQueue Wait() did not return promptly after Stop()")
	}
}
