package repo

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services/clients/bench"
	"code-pipeline/services/clients/codehub"
)

func TestSyncGroupRecursiveSkipHidden(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "pipeline_group_sync_hidden")

	t1 := time.Now()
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
	db.Create(&hiddenGroup)

	chClient := codehub.NewHTTPClient(models.CodeHubConfig{}, &http.Client{Timeout: 5 * time.Second})
	q := NewGroupSyncQueue(db, chClient, nil, nil, 1*time.Millisecond)
	if err := q.syncGroupRecursive(context.Background(), 999, 1); err != nil {
		t.Fatalf("syncGroupRecursive returned error: %v", err)
	}
}

func TestSyncGroupRecursiveUpdatesSubgroupTime(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "pipeline_group_sync_sub")

	parentID := uint(9001)
	g1 := models.ManagedGroup{ID: 9001, Name: "infra", Path: "infra", FullPath: "infra", CreatedAt: time.Now()}
	g2 := models.ManagedGroup{ID: 9002, Name: "sub", Path: "sub", FullPath: "infra/sub", ParentID: &parentID, CreatedAt: time.Now()}
	db.Create(&g1)
	db.Create(&g2)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/groups/9001/subgroups":
			_, _ = w.Write([]byte(`[{"id":9002,"name":"sub","path":"sub","full_path":"infra/sub"}]`))
		case "/api/v1/groups/9001/projects":
			_, _ = w.Write([]byte(`{"status":"success","result":[]}`))
		case "/api/v1/groups/9002/subgroups":
			_, _ = w.Write([]byte(`[]`))
		case "/api/v1/groups/9002/projects":
			_, _ = w.Write([]byte(`{"status":"success","result":[]}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	chClient := codehub.NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL + "/api/v1"}, server.Client())
	q := NewGroupSyncQueue(db, chClient, nil, nil, 1*time.Millisecond)
	if err := q.syncGroupRecursive(context.Background(), 9001, 1); err != nil {
		t.Fatalf("syncGroupRecursive returned error: %v", err)
	}

	var res1, res2 models.ManagedGroup
	db.First(&res1, 9001)
	db.First(&res2, 9002)
	if res1.SyncedAt == nil {
		t.Error("Expected root group synced_at to be non-nil")
	}
	if res2.SyncedAt == nil {
		t.Error("Expected subgroup synced_at to be non-nil")
	}
}

func TestGroupSyncIncrementalPush(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "pipeline_group_sync_inc")

	grp := models.ManagedGroup{ID: 9501, Name: "inc", Path: "inc", FullPath: "org/inc"}
	db.Create(&grp)

	repoA := models.ManagedRepository{ID: 9601, ManagedGroupID: grp.ID, Name: "repo-a", SSHURL: "git@example.com:org/inc/repo-a.git", HTTPURL: "https://example.com/org/inc/repo-a.git", IsActive: true}
	repoB := models.ManagedRepository{ID: 9602, ManagedGroupID: grp.ID, Name: "repo-b", SSHURL: "git@example.com:org/inc/repo-b.git", HTTPURL: "https://example.com/org/inc/repo-b.git", IsActive: true}
	repoC := models.ManagedRepository{ID: 9603, ManagedGroupID: grp.ID, Name: "repo-c", SSHURL: "git@example.com:org/inc/repo-c.git", HTTPURL: "https://example.com/org/inc/repo-c.git", IsActive: true}
	repoD := models.ManagedRepository{ID: 9604, ManagedGroupID: grp.ID, Name: "repo-d", SSHURL: "git@example.com:org/inc/repo-d.git", HTTPURL: "https://example.com/org/inc/repo-d.git", IsActive: true}
	db.Create(&repoA)
	db.Create(&repoB)
	db.Create(&repoC)
	db.Create(&repoD)
	// 以 CodeBench 活跃台账为唯一事实源：9601/9602/9604 在管，9603 未纳管
	db.Create(&models.Repository{Name: "repo-a", ProjectID: "9601", URL: repoA.SSHURL, HTTPURL: repoA.HTTPURL, IsActive: true, SourceType: "managed"})
	db.Create(&models.Repository{Name: "repo-b", ProjectID: "9602", URL: repoB.SSHURL, HTTPURL: repoB.HTTPURL, IsActive: true, SourceType: "managed"})
	db.Create(&models.Repository{Name: "repo-d", ProjectID: "9604", URL: repoD.SSHURL, HTTPURL: repoD.HTTPURL, IsActive: true, SourceType: "managed"})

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

	chClient := codehub.NewHTTPClient(models.CodeHubConfig{BaseURL: gitSrv.URL + "/api/v1"}, gitSrv.Client())
	benchClient := bench.NewBenchSyncClient(
		models.BenchSyncConfig{BaseURL: benchSrv.URL, Timeout: 3 * time.Second},
		models.AuthConfig{JWTSecret: "group-sync-inc-secret"},
		bench.NewGormBenchSyncStore(db),
		benchSrv.Client(),
	)

	q := NewGroupSyncQueue(db, chClient, benchClient, nil, 1*time.Millisecond)
	if err := q.syncSingleGroupDirect(context.Background(), 9501, 1); err != nil {
		t.Fatalf("syncSingleGroupDirect failed: %v", err)
	}

	if len(pushedIDs) != 1 || pushedIDs[0] != "9601" {
		t.Fatalf("expected only changed managed repo 9601 pushed, got %+v", pushedIDs)
	}
	if len(deactivatedIDs) != 1 || deactivatedIDs[0] != "9604" {
		t.Fatalf("expected deleted managed repo 9604 deactivated, got %+v", deactivatedIDs)
	}
}

func TestGroupSyncQueue_GracefulShutdown(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "pipeline_group_sync_shutdown")

	grp := models.ManagedGroup{ID: 9701, Name: "shutdown-grp", Path: "shutdown-grp", FullPath: "org/shutdown-grp"}
	if err := db.Create(&grp).Error; err != nil {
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

	chClient := codehub.NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL + "/api/v1"}, server.Client())
	q := NewGroupSyncQueue(db, chClient, nil, nil, 1*time.Millisecond)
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
