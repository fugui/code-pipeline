package pipeline

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"code-pipeline/models"
)

func TestCreateCheckerTaskStep_DuplicateCodeReuseExactMatch(t *testing.T) {
	t.Parallel()

	var getCalls int32
	var postCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			n := atomic.AddInt32(&getCalls, 1)
			if n == 1 {
				// 模拟预查重阶段短暂失败或未命中，触发 POST 并由远端返回 CC.10010203.400
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"status": "success",
				"result": {
					"info": [
						{"id": "task-other-1", "name": "dcdaa_bak"},
						{"id": "task-other-2", "name": "dcdaa_v2"},
						{"id": "task-dcdaa-real", "name": "DCDAA"}
					]
				}
			}`))
		case http.MethodPost:
			atomic.AddInt32(&postCalls, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"error": {
					"code": "CC.10010203.400",
					"message": "已存在相同任务名(不区分大小写)，请重新输入!"
				},
				"status": "error"
			}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL + "/create",
		QueryCheckerTaskURL:   server.URL + "/query",
		CreateCheckerTaskBody: `{"name":"{NAME}","branch":"{REPO_BRANCH}"}`,
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	taskID, err := client.CreateCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "master", "Go", "dcdaa", nil)
	if err != nil {
		t.Fatalf("expected duplicate task name to reuse existing task, got err: %v", err)
	}
	if taskID != "task-dcdaa-real" {
		t.Fatalf("expected exact match taskID 'task-dcdaa-real', got %q", taskID)
	}
	if atomic.LoadInt32(&postCalls) != 1 {
		t.Fatalf("expected 1 POST call, got %d", atomic.LoadInt32(&postCalls))
	}
	if atomic.LoadInt32(&getCalls) != 2 {
		t.Fatalf("expected 2 GET calls (pre-check + fallback query), got %d", atomic.LoadInt32(&getCalls))
	}
}

func TestCreateCheckerTaskStep_DuplicateMessageFallback(t *testing.T) {
	t.Parallel()

	var getCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			if atomic.AddInt32(&getCalls, 1) == 1 {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"task-msg-reuse","name":"my-repo"}]}}`))
			return
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"error","error":{"code":"CC.99999999.400","message":"已存在相同任务名，请修改"}}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL + "/create",
		QueryCheckerTaskURL:   server.URL + "/query",
		CreateCheckerTaskBody: `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	taskID, err := client.CreateCheckerTaskStep(context.Background(), "https://example.com/org/my-repo.git", "master", "Go", "my-repo", nil)
	if err != nil {
		t.Fatalf("expected message fallback duplicate reuse to succeed, got err: %v", err)
	}
	if taskID != "task-msg-reuse" {
		t.Fatalf("expected 'task-msg-reuse', got %q", taskID)
	}
}

func TestCreateCheckerTaskStep_DuplicateHTTP400Reuse(t *testing.T) {
	t.Parallel()

	var getCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			if atomic.AddInt32(&getCalls, 1) == 1 {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"task-400-reuse","name":"dcdaa"}]}}`))
			return
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"status":"error","error":{"code":"CC.10010203.400","message":"已存在相同任务名(不区分大小写)"}}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL + "/create",
		QueryCheckerTaskURL:   server.URL + "/query",
		CreateCheckerTaskBody: `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	taskID, err := client.CreateCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "master", "Go", "dcdaa", nil)
	if err != nil {
		t.Fatalf("expected HTTP 400 duplicate error to reuse existing task, got err: %v", err)
	}
	if taskID != "task-400-reuse" {
		t.Fatalf("expected 'task-400-reuse', got %q", taskID)
	}
}

func TestCreateCheckerTaskStep_PrePostDedupSkipsPost(t *testing.T) {
	t.Parallel()

	t.Run("exact match found before POST skips POST", func(t *testing.T) {
		t.Parallel()
		var postCalls int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"other","name":"dcdaa_other"},{"id":"pre-hit-1","name":"DCDAA"}]}}`))
				return
			}
			atomic.AddInt32(&postCalls, 1)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			CreateCheckerTaskURL:  server.URL + "/create",
			QueryCheckerTaskURL:   server.URL + "/query",
			CreateCheckerTaskBody: `{"name":"{NAME}"}`,
		}
		client := NewHTTPClient(cfg, nil, nil, server.Client())
		taskID, err := client.CreateCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "master", "Go", "dcdaa", nil)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if taskID != "pre-hit-1" {
			t.Fatalf("expected 'pre-hit-1', got %q", taskID)
		}
		if atomic.LoadInt32(&postCalls) != 0 {
			t.Fatalf("expected 0 POST calls when pre-POST dedup matches, got %d", atomic.LoadInt32(&postCalls))
		}
	})

	t.Run("similar prefix only before POST does not falsely reuse", func(t *testing.T) {
		t.Parallel()
		var postCalls int32
		var created bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusOK)
				if !created {
					_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"other","name":"dcdaa_other"}]}}`))
					return
				}
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"other","name":"dcdaa_other"},{"id":"new-dcdaa","name":"dcdaa"}]}}`))
				return
			}
			if r.Method == http.MethodPost {
				atomic.AddInt32(&postCalls, 1)
				created = true
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":{"taskId":"new-dcdaa"}}`))
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			CreateCheckerTaskURL:  server.URL + "/create",
			QueryCheckerTaskURL:   server.URL + "/query",
			CreateCheckerTaskBody: `{"name":"{NAME}"}`,
		}
		client := NewHTTPClient(cfg, nil, nil, server.Client())
		taskID, err := client.CreateCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "master", "Go", "dcdaa", nil)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if taskID != "new-dcdaa" {
			t.Fatalf("expected 'new-dcdaa', got %q", taskID)
		}
		if atomic.LoadInt32(&postCalls) != 1 {
			t.Fatalf("expected 1 POST call when only similar prefix existed, got %d", atomic.LoadInt32(&postCalls))
		}
	})
}

func TestCreateCheckerTaskStep_NoExactMatchReturnsError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"wrong-id-0","name":"dcdaa_other"},{"id":"wrong-id-1","name":"dcdaa-fork"}]}}`))
			return
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"error","error":{"code":"CC.10010203.400","message":"已存在相同任务名"}}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL + "/create",
		QueryCheckerTaskURL:   server.URL + "/query",
		CreateCheckerTaskBody: `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	_, err := client.CreateCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "master", "Go", "dcdaa", nil)
	if err == nil {
		t.Fatal("expected error when no exact task name matches")
	}
	if !strings.Contains(err.Error(), "dcdaa") {
		t.Fatalf("expected error message to include task name 'dcdaa', got: %v", err)
	}
}

func TestCreateCheckerTaskStep_OtherErrorSurfacesEnvelopeMessage(t *testing.T) {
	t.Parallel()

	t.Run("non-duplicate error code surfaces error.code and error.message", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
				return
			}
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"error","error":{"code":"CC.10010226.403","message":"操作权限不足,请在项目内的设置-成员管理确认成员角色"}}`))
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			CreateCheckerTaskURL:  server.URL + "/create",
			QueryCheckerTaskURL:   server.URL + "/query",
			CreateCheckerTaskBody: `{"name":"{NAME}"}`,
		}
		client := NewHTTPClient(cfg, nil, nil, server.Client())

		_, err := client.CreateCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "master", "Go", "dcdaa", nil)
		if err == nil {
			t.Fatal("expected error for CC.10010226.403")
		}
		if !strings.Contains(err.Error(), "CC.10010226.403") || !strings.Contains(err.Error(), "操作权限不足") {
			t.Fatalf("expected error to surface code and error.message, got: %v", err)
		}
	})

	t.Run("legacy result string error still surfaces", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
				return
			}
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"error","result":"legacy failure reason"}`))
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			CreateCheckerTaskURL:  server.URL + "/create",
			QueryCheckerTaskURL:   server.URL + "/query",
			CreateCheckerTaskBody: `{"name":"{NAME}"}`,
		}
		client := NewHTTPClient(cfg, nil, nil, server.Client())

		_, err := client.CreateCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "master", "Go", "dcdaa", nil)
		if err == nil || !strings.Contains(err.Error(), "legacy failure reason") {
			t.Fatalf("expected legacy result message in error, got: %v", err)
		}
	})
}

func TestSyncUpdateCheckerTaskRemote_ErrorEnvelope(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"status": "success",
				"result": {
					"info": [
						{"id": "checker-1", "name": "dcdaa", "configTemplateId": "tmpl-1"}
					]
				}
			}`))
			return
		}
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"error","error":{"code":"CC.10010204.400","message":"任务不存在"}}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL,
		QueryCheckerTaskURL:   server.URL,
		CreateCheckerTaskBody: `{"id":"{TEMPLATE_ID}","name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	_, err := client.SyncUpdateCheckerTaskRemote(context.Background(), "checker-1", "dcdaa", "https://example.com/org/dcdaa.git", "master", "Go", nil)
	if err == nil {
		t.Fatal("expected error from PUT error envelope")
	}
	if !strings.Contains(err.Error(), "CC.10010204.400") || !strings.Contains(err.Error(), "任务不存在") {
		t.Fatalf("expected PUT error to surface code and message, got: %v", err)
	}
}

func TestSyncCreateExecutionSchemeRemote_DuplicateSelfHeal(t *testing.T) {
	t.Parallel()

	var getCheckerCalls int32
	var postCheckerCalls int32
	var createdSchemePayload map[string]interface{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "query-checker-task"):
			if atomic.AddInt32(&getCheckerCalls, 1) == 1 {
				// 预查重模拟未命中（例如短暂空列表或未触发），让 POST 触发 CC.10010203.400 验证降级自愈闭环
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"status": "success",
				"result": {
					"info": [
						{"id": "other-id", "name": "dcdaa_prefix"},
						{"id": "dcdaa-remote-task-888", "name": "dcdaa"}
					]
				}
			}`))
		case strings.Contains(r.URL.Path, "create-checker-task"):
			atomic.AddInt32(&postCheckerCalls, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"error":{"code":"CC.10010203.400","message":"已存在相同任务名(不区分大小写)"},"status":"error"}`))
		case strings.Contains(r.URL.Path, "create-scheme"):
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &createdSchemePayload)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":"success","message":"created"}`))
		case strings.Contains(r.URL.Path, "get-schemes"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"entities":[{"id":"ext-scheme-dcdaa","name":"dcdaa"}]}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
		}
	}))
	defer server.Close()

	store := newFakePipelineStore()
	store.repos[1001] = models.Repository{
		ID:      1001,
		Name:    "dcdaa",
		HTTPURL: "https://example.com/org/dcdaa.git",
	}

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:      server.URL + "/create-checker-task",
		QueryCheckerTaskURL:       server.URL + "/query-checker-task",
		CreateExecutionSchemeURL:  server.URL + "/create-scheme",
		GetExecutionSchemeURL:     server.URL + "/get-schemes",
		CreateExecutionSchemeBody: `{"name":"{NAME}","pipeline_id":"{PIPELINE_ID}","custom_attributes":"{CUSTOM_ATTRIBUTES}"}`,
		CreateCheckerTaskBody:     `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, store, server.Client())

	scheme := models.ExecutionScheme{
		RepositoryID: 1001,
		Name:         "dcdaa",
		Branch:       "master",
		Languages:    "Go",
	}
	extID, err := client.SyncCreateExecutionSchemeRemote(context.Background(), "pipe-dcdaa", &scheme, nil)
	if err != nil {
		t.Fatalf("expected SyncCreateExecutionSchemeRemote to self-heal, got err: %v", err)
	}
	if extID != "ext-scheme-dcdaa" {
		t.Fatalf("expected 'ext-scheme-dcdaa', got %q", extID)
	}
	if atomic.LoadInt32(&postCheckerCalls) != 1 {
		t.Fatalf("expected 1 POST checker task call, got %d", atomic.LoadInt32(&postCheckerCalls))
	}
	if scheme.CodeCheckerTaskID != "dcdaa-remote-task-888" || scheme.CodeCheckerTaskName != "dcdaa" {
		t.Fatalf("unexpected scheme checker fields: %+v", scheme)
	}
	updatedRepo := store.repos[1001]
	if updatedRepo.CodeCheckerTaskID != "dcdaa-remote-task-888" || updatedRepo.CodeCheckerTaskName != "dcdaa" {
		t.Fatalf("expected repo checker task backfilled, got %+v", updatedRepo)
	}
	customAttrs, _ := createdSchemePayload["custom_attributes"].(string)
	if !strings.Contains(customAttrs, "dcdaa-remote-task-888") {
		t.Fatalf("expected execution scheme custom_attributes to carry backfilled task ID, got %q", customAttrs)
	}
}

func TestSyncCreateExecutionSchemeRemote_RollbackCleansOnlyNewlyCreatedCheckerTask(t *testing.T) {
	t.Parallel()

	t.Run("newly created checker task is deleted on Step 2 failure", func(t *testing.T) {
		t.Parallel()
		var created bool
		var deletedTaskIDs []string
		var deleteCalls int32

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.Contains(r.URL.Path, "query-checker-task"):
				w.WriteHeader(http.StatusOK)
				if !created {
					_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
					return
				}
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"new-orphan-task","name":"new-scheme"}]}}`))
			case strings.Contains(r.URL.Path, "create-checker-task"):
				created = true
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success"}`))
			case strings.Contains(r.URL.Path, "delete-checker-task"):
				atomic.AddInt32(&deleteCalls, 1)
				raw, _ := io.ReadAll(r.Body)
				var payload struct {
					TaskIDs []string `json:"taskIds"`
				}
				_ = json.Unmarshal(raw, &payload)
				deletedTaskIDs = payload.TaskIDs
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success"}`))
			case strings.Contains(r.URL.Path, "create-scheme"):
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"result":"failed","message":"step2 boom"}`))
			default:
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer server.Close()

		store := newFakePipelineStore()
		store.repos[2001] = models.Repository{
			ID:      2001,
			Name:    "new-repo",
			HTTPURL: "https://example.com/org/new-repo.git",
		}
		cfg := models.PipelineSystemConfig{
			CreateCheckerTaskURL:      server.URL + "/create-checker-task",
			QueryCheckerTaskURL:       server.URL + "/query-checker-task",
			DeleteCheckerTaskURL:      server.URL + "/delete-checker-task",
			CreateExecutionSchemeURL:  server.URL + "/create-scheme",
			GetExecutionSchemeURL:     server.URL + "/get-schemes",
			CreateExecutionSchemeBody: `{"name":"{NAME}"}`,
			CreateCheckerTaskBody:     `{"name":"{NAME}"}`,
		}
		client := NewHTTPClient(cfg, nil, store, server.Client())

		scheme := models.ExecutionScheme{
			RepositoryID: 2001,
			Name:         "new-scheme",
			Branch:       "master",
			Languages:    "Go",
		}
		if _, err := client.SyncCreateExecutionSchemeRemote(context.Background(), "pipe-2001", &scheme, nil); err == nil {
			t.Fatal("expected Step 2 failure")
		}
		if atomic.LoadInt32(&deleteCalls) != 1 {
			t.Fatalf("expected rollback to delete newly created checker task once, got %d", atomic.LoadInt32(&deleteCalls))
		}
		if len(deletedTaskIDs) != 1 || deletedTaskIDs[0] != "new-orphan-task" {
			t.Fatalf("expected deleted task ID 'new-orphan-task', got %v", deletedTaskIDs)
		}
		if store.repos[2001].CodeCheckerTaskID != "" {
			t.Fatalf("expected repo CodeCheckerTaskID reset after orphan rollback, got %q", store.repos[2001].CodeCheckerTaskID)
		}
		if scheme.CodeCheckerTaskID != "" {
			t.Fatalf("expected scheme CodeCheckerTaskID cleared after orphan rollback, got %q", scheme.CodeCheckerTaskID)
		}
	})

	t.Run("reused checker task via duplicate fallback is NOT deleted on Step 2 failure", func(t *testing.T) {
		t.Parallel()
		var getCalls int32
		var deleteCalls int32

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.Contains(r.URL.Path, "query-checker-task"):
				if atomic.AddInt32(&getCalls, 1) == 1 {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"existing-dcdaa-task","name":"dcdaa"}]}}`))
			case strings.Contains(r.URL.Path, "create-checker-task"):
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"error","error":{"code":"CC.10010203.400","message":"已存在相同任务名"}}`))
			case strings.Contains(r.URL.Path, "delete-checker-task"):
				atomic.AddInt32(&deleteCalls, 1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success"}`))
			case strings.Contains(r.URL.Path, "create-scheme"):
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"result":"failed","message":"step2 boom"}`))
			default:
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer server.Close()

		store := newFakePipelineStore()
		store.repos[2002] = models.Repository{
			ID:      2002,
			Name:    "dcdaa",
			HTTPURL: "https://example.com/org/dcdaa.git",
		}
		cfg := models.PipelineSystemConfig{
			CreateCheckerTaskURL:      server.URL + "/create-checker-task",
			QueryCheckerTaskURL:       server.URL + "/query-checker-task",
			DeleteCheckerTaskURL:      server.URL + "/delete-checker-task",
			CreateExecutionSchemeURL:  server.URL + "/create-scheme",
			GetExecutionSchemeURL:     server.URL + "/get-schemes",
			CreateExecutionSchemeBody: `{"name":"{NAME}"}`,
			CreateCheckerTaskBody:     `{"name":"{NAME}"}`,
		}
		client := NewHTTPClient(cfg, nil, store, server.Client())

		scheme := models.ExecutionScheme{
			RepositoryID: 2002,
			Name:         "dcdaa",
			Branch:       "master",
			Languages:    "Go",
		}
		if _, err := client.SyncCreateExecutionSchemeRemote(context.Background(), "pipe-2002", &scheme, nil); err == nil {
			t.Fatal("expected Step 2 failure")
		}
		if atomic.LoadInt32(&deleteCalls) != 0 {
			t.Fatalf("expected reused checker task NOT to be deleted on rollback, got %d delete calls", atomic.LoadInt32(&deleteCalls))
		}
		if store.repos[2002].CodeCheckerTaskID != "existing-dcdaa-task" {
			t.Fatalf("expected backfilled repo CodeCheckerTaskID preserved, got %q", store.repos[2002].CodeCheckerTaskID)
		}
	})
}

func TestGenerateConflictSafeName_LengthAndCharset(t *testing.T) {
	t.Parallel()

	pattern := regexp.MustCompile(`^DC_DCDAA_1b_bugfix_[0-9a-z]{4}$`)
	first := generateConflictSafeName("DC_DCDAA_1b_bugfix")
	second := generateConflictSafeName("DC_DCDAA_1b_bugfix")
	if !pattern.MatchString(first) || !pattern.MatchString(second) {
		t.Fatalf("unexpected generated name format: first=%q second=%q", first, second)
	}
	if first == second {
		t.Fatalf("expected distinct random suffixes across consecutive calls, both got %q", first)
	}

	longBase := strings.Repeat("a", 130)
	truncated := generateConflictSafeName(longBase)
	if len([]rune(truncated)) > maxRemoteNameLen {
		t.Fatalf("expected truncated length <= %d, got %d (%q)", maxRemoteNameLen, len([]rune(truncated)), truncated)
	}
	if !regexp.MustCompile(`^a+_[0-9a-z]{4}$`).MatchString(truncated) {
		t.Fatalf("unexpected truncated name: %q", truncated)
	}
}

func TestCreateCheckerTaskStep_GhostDuplicateAutoRenamesWithSuffix(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var postedNames []string
	var createdName string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			search := r.URL.Query().Get("search")
			mu.Lock()
			matched := createdName != "" && strings.EqualFold(search, createdName)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			if matched {
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"task-ghost-healed","name":"` + search + `","repoURL":"https://example.com/org/dcdaa.git"}]}}`))
				return
			}
			// 原名查询始终为空：模拟三方删不干净/幽灵占位
			_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
		case http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &payload)
			mu.Lock()
			postedNames = append(postedNames, payload.Name)
			if payload.Name == "DC_DCDAA_1b_bugfix" {
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"error":{"code":"CC.10010203.400","message":"已存在相同任务名(不区分大小写),请修改任务名后重试"},"httpStatus":"BAD_REQUEST","status":"error"}`))
				return
			}
			createdName = payload.Name
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL + "/create",
		QueryCheckerTaskURL:   server.URL + "/query",
		CreateCheckerTaskBody: `{"name":"{NAME}","branch":"{REPO_BRANCH}"}`,
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	taskID, actualName, created, err := client.createOrReuseCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "1b_bugfix", "C++", "DC_DCDAA_1b_bugfix", nil)
	if err != nil {
		t.Fatalf("expected ghost duplicate auto-rename to succeed, got err: %v", err)
	}
	if taskID != "task-ghost-healed" || !created {
		t.Fatalf("expected task-ghost-healed with created=true, got id=%q created=%v", taskID, created)
	}
	if len(postedNames) != 2 || postedNames[0] != "DC_DCDAA_1b_bugfix" {
		t.Fatalf("expected 2 POST attempts starting with base name, got %v", postedNames)
	}
	if !regexp.MustCompile(`^DC_DCDAA_1b_bugfix_[0-9a-z]{4}$`).MatchString(actualName) || actualName != postedNames[1] {
		t.Fatalf("unexpected actualName %q (posted=%v)", actualName, postedNames)
	}
}

func TestCreateCheckerTaskStep_CrossRepoDuplicateRenamesInsteadOfReusing(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var postedNames []string
	var createdName string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			search := r.URL.Query().Get("search")
			mu.Lock()
			matchedNew := createdName != "" && strings.EqualFold(search, createdName)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			if matchedNew {
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"task-new-repo","name":"` + search + `","repoURL":"https://example.com/org/dcdaa.git"}]}}`))
				return
			}
			// 同名任务归属另一个仓库
			_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"task-other-repo","name":"shared-name","repoURL":"https://example.com/other/repo.git"}]}}`))
		case http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &payload)
			mu.Lock()
			postedNames = append(postedNames, payload.Name)
			createdName = payload.Name
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL + "/create",
		QueryCheckerTaskURL:   server.URL + "/query",
		CreateCheckerTaskBody: `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	taskID, actualName, created, err := client.createOrReuseCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "master", "Go", "shared-name", nil)
	if err != nil {
		t.Fatalf("expected cross-repo duplicate to create suffixed task, got err: %v", err)
	}
	if taskID != "task-new-repo" || !created {
		t.Fatalf("expected new task-new-repo created=true, got id=%q created=%v", taskID, created)
	}
	if len(postedNames) != 1 || postedNames[0] == "shared-name" || actualName != postedNames[0] {
		t.Fatalf("expected 1 POST with suffixed name (skipping base name), got posted=%v actual=%q", postedNames, actualName)
	}
}

func TestCreateCheckerTaskStep_SameRepoDuplicateStillReuses(t *testing.T) {
	t.Parallel()

	var postCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"task-same-repo","name":"DC_DCDAA_1b_bugfix","repoURL":"git@example.com:ORG/dcdaa.git"}]}}`))
			return
		}
		atomic.AddInt32(&postCalls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL + "/create",
		QueryCheckerTaskURL:   server.URL + "/query",
		CreateCheckerTaskBody: `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	taskID, actualName, created, err := client.createOrReuseCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "1b_bugfix", "C++", "DC_DCDAA_1b_bugfix", nil)
	if err != nil {
		t.Fatalf("expected same-repo normalized URL to reuse, got err: %v", err)
	}
	if taskID != "task-same-repo" || actualName != "DC_DCDAA_1b_bugfix" || created {
		t.Fatalf("unexpected result: id=%q name=%q created=%v", taskID, actualName, created)
	}
	if atomic.LoadInt32(&postCalls) != 0 {
		t.Fatalf("expected 0 POST calls on pre-POST same-repo reuse, got %d", atomic.LoadInt32(&postCalls))
	}
}

func TestCreateCheckerTaskStep_PostSuccessNoExactMatchReturnsError(t *testing.T) {
	t.Parallel()

	var created bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			if !created {
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
				return
			}
			// 仅返回相似名称，严禁裸取 infos[0]
			_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"wrong-id","name":"dcdaa_other"}]}}`))
			return
		}
		if r.Method == http.MethodPost {
			created = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL + "/create",
		QueryCheckerTaskURL:   server.URL + "/query",
		CreateCheckerTaskBody: `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	_, err := client.CreateCheckerTaskStep(context.Background(), "https://example.com/org/dcdaa.git", "master", "Go", "dcdaa", nil)
	if err == nil || !strings.Contains(err.Error(), "dcdaa") {
		t.Fatalf("expected exact-match error containing 'dcdaa', got: %v", err)
	}
}

func TestSyncCreateExecutionSchemeRemote_GhostSchemeAndCheckerNameAutoSuffix(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var createdCheckerName string
	var createdSchemeName string
	var updatedSchemeName string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "query-checker-task"):
			search := r.URL.Query().Get("search")
			mu.Lock()
			matched := createdCheckerName != "" && strings.EqualFold(search, createdCheckerName)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			if matched {
				_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"checker-healed-1","name":"` + search + `","repoURL":"https://example.com/org/dcdaa.git"}]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"success","result":{"info":[]}}`))
		case strings.Contains(r.URL.Path, "create-checker-task"):
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &payload)
			if payload.Name == "DC_DCDAA_1b_bugfix" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"error","error":{"code":"CC.10010203.400","message":"已存在相同任务名(不区分大小写)"}}`))
				return
			}
			mu.Lock()
			createdCheckerName = payload.Name
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
		case strings.Contains(r.URL.Path, "create-scheme") && r.Method == http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &payload)
			if payload.Name == "DC_DCDAA_1b_bugfix" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"result":"failed","message":"已经有一个同名方案存在，不能同名创建"}`))
				return
			}
			mu.Lock()
			createdSchemeName = payload.Name
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":"success"}`))
		case strings.Contains(r.URL.Path, "create-scheme/put") && r.Method == http.MethodPut:
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &payload)
			mu.Lock()
			updatedSchemeName = payload.Name
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":"success"}`))
		case strings.Contains(r.URL.Path, "get-schemes"):
			mu.Lock()
			name := createdSchemeName
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			if name == "" {
				_, _ = w.Write([]byte(`{"entities":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"entities":[{"id":"ext-scheme-healed","name":"` + name + `"}]}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
		}
	}))
	defer server.Close()

	store := newFakePipelineStore()
	store.pipelines[501] = models.Pipeline{ID: 501, PipelineID: "pipe-501"}
	store.repos[3001] = models.Repository{
		ID:      3001,
		Name:    "dcdaa",
		HTTPURL: "https://example.com/org/dcdaa.git",
	}

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:      server.URL + "/create-checker-task",
		QueryCheckerTaskURL:       server.URL + "/query-checker-task",
		CreateExecutionSchemeURL:  server.URL + "/create-scheme",
		GetExecutionSchemeURL:     server.URL + "/get-schemes",
		CreateExecutionSchemeBody: `{"name":"{SCHEME_NAME}","pipeline_id":"{PIPELINE_ID}","custom_attributes":"{CUSTOM_ATTRIBUTES}"}`,
		CreateCheckerTaskBody:     `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, store, server.Client())

	scheme := models.ExecutionScheme{
		LocalPipelineID: 501,
		RepositoryID:    3001,
		Name:            "DC_DCDAA_1b_bugfix",
		Branch:          "1b_bugfix",
		Languages:       "C++",
	}
	extID, err := client.SyncCreateExecutionSchemeRemote(context.Background(), "pipe-501", &scheme, nil)
	if err != nil {
		t.Fatalf("expected SyncCreateExecutionSchemeRemote ghost recovery to succeed, got: %v", err)
	}
	if extID != "ext-scheme-healed" {
		t.Fatalf("expected extID 'ext-scheme-healed', got %q", extID)
	}
	if scheme.Name != "DC_DCDAA_1b_bugfix" {
		t.Fatalf("expected local scheme.Name preserved as 'DC_DCDAA_1b_bugfix', got %q", scheme.Name)
	}
	if scheme.CodeCheckerTaskName != createdCheckerName || store.repos[3001].CodeCheckerTaskName != createdCheckerName {
		t.Fatalf("expected checker task name backfilled to %q, got scheme=%q repo=%q", createdCheckerName, scheme.CodeCheckerTaskName, store.repos[3001].CodeCheckerTaskName)
	}
	if scheme.ExecutionSchemeName != createdSchemeName || createdSchemeName == "DC_DCDAA_1b_bugfix" {
		t.Fatalf("expected suffixed ExecutionSchemeName backfilled, got scheme=%q created=%q", scheme.ExecutionSchemeName, createdSchemeName)
	}

	if err := client.SyncUpdateExecutionSchemeRemote(context.Background(), &scheme, "https://example.com/org/dcdaa.git", nil); err != nil {
		t.Fatalf("SyncUpdateExecutionSchemeRemote failed: %v", err)
	}
	if updatedSchemeName != scheme.ExecutionSchemeName {
		t.Fatalf("expected PUT update to use ExecutionSchemeName %q, got %q", scheme.ExecutionSchemeName, updatedSchemeName)
	}
}

func TestCreateExecutionPlanStep_DuplicateNameAutoSuffix(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var createdPlanName string
	var postedNames []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "exeplan/get"):
			mu.Lock()
			name := createdPlanName
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			if name == "" {
				_, _ = w.Write([]byte(`{"entities":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"entities":[{"id":"plan-healed-1","scheduleName":"` + name + `","pfkSchemeId":"ext-scheme-1"}]}`))
		case strings.Contains(r.URL.Path, "exeplan/post"):
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &payload)
			mu.Lock()
			postedNames = append(postedNames, payload.Name)
			if payload.Name == "DC_DCDAA_1b_bugfix" {
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"result":"failed","message":"计划名称已存在"}`))
				return
			}
			createdPlanName = payload.Name
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":"success"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	store := newFakePipelineStore()
	store.pipelines[601] = models.Pipeline{ID: 601, PipelineID: "pipe-601", Name: "P601", ServiceID: "svc", WorkspaceID: "ws"}

	cfg := models.PipelineSystemConfig{
		GetExecutionPlanURL:     server.URL + "/exeplan/get",
		CreateExecutionPlanURL:  server.URL + "/exeplan/post",
		CreateExecutionPlanBody: `{"name":"{NAME}","scheme_id":"{SCHEME_ID}"}`,
	}
	client := NewHTTPClient(cfg, nil, store, server.Client())

	scheme := models.ExecutionScheme{
		LocalPipelineID: 601,
		Name:            "DC_DCDAA_1b_bugfix",
		DailyBuildTime:  "01:00",
	}
	planID, err := client.CreateExecutionPlanStep(context.Background(), "pipe-601", &scheme, "ext-scheme-1", nil)
	if err != nil {
		t.Fatalf("expected CreateExecutionPlanStep conflict auto-suffix to succeed, got err: %v", err)
	}
	if planID != "plan-healed-1" {
		t.Fatalf("expected 'plan-healed-1', got %q", planID)
	}
	if len(postedNames) != 2 || postedNames[0] != "DC_DCDAA_1b_bugfix" || scheme.ExecutionPlanName != createdPlanName {
		t.Fatalf("unexpected plan conflict recovery: posted=%v planName=%q created=%q", postedNames, scheme.ExecutionPlanName, createdPlanName)
	}
}
