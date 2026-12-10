package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
)

type fakePipelineStore struct {
	mu        sync.Mutex
	users     map[uint]models.User
	pipelines map[uint]models.Pipeline
	repos     map[uint]models.Repository
	schemes   map[uint]models.ExecutionScheme
}

func newFakePipelineStore() *fakePipelineStore {
	return &fakePipelineStore{
		users:     make(map[uint]models.User),
		pipelines: make(map[uint]models.Pipeline),
		repos:     make(map[uint]models.Repository),
		schemes:   make(map[uint]models.ExecutionScheme),
	}
}

func (s *fakePipelineStore) FindUserForOperator(uid uint, email, username string) (*models.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if uid > 0 {
		if u, ok := s.users[uid]; ok {
			copyU := u
			return &copyU, nil
		}
	}
	for _, u := range s.users {
		if email != "" && strings.EqualFold(u.Email, email) {
			copyU := u
			return &copyU, nil
		}
		if username != "" && strings.EqualFold(u.Username, username) {
			copyU := u
			return &copyU, nil
		}
	}
	return nil, errors.New("user not found")
}

func (s *fakePipelineStore) FindPipelineByID(id uint, _ bool) (*models.Pipeline, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.pipelines[id]; ok {
		copyP := p
		return &copyP, nil
	}
	return nil, errors.New("pipeline not found")
}

func (s *fakePipelineStore) FindRepositoryByID(id uint) (*models.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.repos[id]; ok {
		copyR := r
		return &copyR, nil
	}
	return nil, errors.New("repo not found")
}

func (s *fakePipelineStore) FindSchemeCheckerByRepoID(repoID uint) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sc := range s.schemes {
		if sc.RepositoryID == repoID && sc.CodeCheckerTaskID != "" {
			return sc.CodeCheckerTaskID, sc.CodeCheckerTaskName, nil
		}
	}
	return "", "", errors.New("not found")
}

func (s *fakePipelineStore) UpdateRepoCheckerTask(repoID uint, taskID, taskName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.repos[repoID]
	if !ok {
		return errors.New("repo not found")
	}
	r.CodeCheckerTaskID = taskID
	r.CodeCheckerTaskName = taskName
	s.repos[repoID] = r
	return nil
}

func (s *fakePipelineStore) ResetRepoCheckerTaskByTaskID(taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range s.repos {
		if r.CodeCheckerTaskID == taskID {
			r.CodeCheckerTaskID = ""
			r.CodeCheckerTaskName = ""
			s.repos[id] = r
		}
	}
	return nil
}

func (s *fakePipelineStore) CountRemainingSchemesForCheckerTask(taskID string, excludeSchemeID uint) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var count int64
	for id, sc := range s.schemes {
		if sc.CodeCheckerTaskID == taskID && id != excludeSchemeID {
			count++
		}
	}
	return count, nil
}

func (s *fakePipelineStore) UpdateSchemeFields(schemeID uint, fields map[string]interface{}) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc, ok := s.schemes[schemeID]
	if !ok {
		return nil
	}
	if v, ok := fields["execution_scheme_id"].(string); ok {
		sc.ExecutionSchemeID = v
	}
	if v, ok := fields["mr_binding_id"].(string); ok {
		sc.MRBindingID = v
	}
	if v, ok := fields["mr_binding_name"].(string); ok {
		sc.MRBindingName = v
	}
	if v, ok := fields["mr_trigger"].(bool); ok {
		sc.MRTrigger = v
	}
	s.schemes[schemeID] = sc
	return nil
}

func TestCheckRepoAuthorized(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		mockStatus     int
		mockBody       string
		expectedAuthID string
		expectedHasErr bool
	}{
		{
			name:           "Authorized string ID",
			mockStatus:     http.StatusOK,
			mockBody:       `{"status": "success", "count": 1, "entities": [{"id": "auth-12345"}]}`,
			expectedAuthID: "auth-12345",
			expectedHasErr: false,
		},
		{
			name:           "Unauthorized",
			mockStatus:     http.StatusOK,
			mockBody:       `{"status": "success", "count": 0, "entities": []}`,
			expectedAuthID: "",
			expectedHasErr: false,
		},
		{
			name:           "API returns status error",
			mockStatus:     http.StatusOK,
			mockBody:       `{"status": "error", "entities": [{"id": "123"}]}`,
			expectedAuthID: "",
			expectedHasErr: true,
		},
		{
			name:           "HTTP status not 200",
			mockStatus:     http.StatusInternalServerError,
			mockBody:       `{}`,
			expectedAuthID: "",
			expectedHasErr: true,
		},
		{
			name:           "Invalid JSON body",
			mockStatus:     http.StatusOK,
			mockBody:       `{invalid-json}`,
			expectedAuthID: "",
			expectedHasErr: true,
		},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fuzzyMatch := r.URL.Query().Get("fuzzyMatch")
				if fuzzyMatch != "my-org/my-target-repo" {
					t.Errorf("Expected fuzzyMatch query param, got %q", fuzzyMatch)
				}
				w.WriteHeader(tc.mockStatus)
				_, _ = w.Write([]byte(tc.mockBody))
			}))
			defer server.Close()

			client := NewHTTPClient(models.PipelineSystemConfig{RepoAuthCheckURL: server.URL}, nil, nil, server.Client())
			authID, err := client.CheckRepoAuthorized(context.Background(), "git@github.com:my-org/my-target-repo.git", nil)
			if (err != nil) != tc.expectedHasErr {
				t.Fatalf("Expected error: %v, got: %v", tc.expectedHasErr, err)
			}
			if authID != tc.expectedAuthID {
				t.Errorf("Expected authID: %q, got: %q", tc.expectedAuthID, authID)
			}
		})
	}
}

func TestCreateCheckerTaskStep(t *testing.T) {
	t.Parallel()

	var receivedBody []byte
	var receivedMethodCreate string
	var receivedMethodQuery string
	var receivedQueryName string

	var created bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			created = true
			receivedMethodCreate = r.Method
			body, err := io.ReadAll(r.Body)
			if err == nil {
				receivedBody = body
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "success"}`))
			return
		}
		if r.Method == "GET" {
			receivedMethodQuery = r.Method
			receivedQueryName = r.URL.Query().Get("search")
			w.WriteHeader(http.StatusOK)
			if !created {
				_, _ = w.Write([]byte(`{"status": "success", "result": {"info": []}}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"status": "success",
				"result": {
					"info": [
						{"id": "test-task-123", "name": "mock-task-name"}
					]
				}
			}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL: server.URL,
		QueryCheckerTaskURL:  server.URL,
		CreateCheckerTaskBody: `{
			"ruleSets": {RULE_SETS},
			"branch": "{REPO_BRANCH}"
		}`,
		RuleSets: map[string]string{
			"GO":     "go_rule_1",
			"PYTHON": "py_rule_1",
		},
	}

	client := NewHTTPClient(cfg, nil, nil, server.Client())
	taskID, err := client.CreateCheckerTaskStep(context.Background(), "https://github.com/test/repo.git", "main,develop", "Go,Python", "mock-task-name", nil)
	if err != nil {
		t.Fatalf("CreateCheckerTaskStep failed: %v", err)
	}
	if taskID != "test-task-123" {
		t.Errorf("expected taskID 'test-task-123', got '%s'", taskID)
	}
	if receivedMethodCreate != "POST" || receivedMethodQuery != "GET" || receivedQueryName == "" {
		t.Errorf("unexpected HTTP interactions: create=%q query=%q search=%q", receivedMethodCreate, receivedMethodQuery, receivedQueryName)
	}

	var reqPayload struct {
		Branch   string `json:"branch"`
		RuleSets []struct {
			Language  string `json:"language"`
			RuleSetID string `json:"ruleSetId"`
		} `json:"ruleSets"`
	}
	if err := json.Unmarshal(receivedBody, &reqPayload); err != nil {
		t.Fatalf("failed to unmarshal request body: %v", err)
	}
	if reqPayload.Branch != "main" || len(reqPayload.RuleSets) != 2 {
		t.Fatalf("unexpected payload: %+v", reqPayload)
	}
	if reqPayload.RuleSets[0].Language != "GO" || reqPayload.RuleSets[1].Language != "PYTHON" {
		t.Errorf("unexpected ruleSets: %+v", reqPayload.RuleSets)
	}
}

func TestQueryCheckerTaskInfo(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Query().Get("search") == "my-checker-task" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"status": "success",
				"result": {
					"info": [
						{
							"id": "checker-99",
							"name": "my-checker-task",
							"repoURL": "https://example.com/repo.git",
							"branchName": "main",
							"configTemplateId": "tmpl-777"
						}
					]
				}
			}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	client := NewHTTPClient(models.PipelineSystemConfig{QueryCheckerTaskURL: server.URL}, nil, nil, server.Client())
	infos, err := client.QueryCheckerTaskInfo(context.Background(), "my-checker-task", nil)
	if err != nil {
		t.Fatalf("QueryCheckerTaskInfo failed: %v", err)
	}
	if len(infos) != 1 || infos[0].ID != "checker-99" || infos[0].ConfigTemplateID != "tmpl-777" {
		t.Fatalf("unexpected info result: %+v", infos)
	}
}

func TestSyncUpdateCheckerTaskRemote(t *testing.T) {
	t.Parallel()

	var receivedPutMethod string
	var receivedPutBody map[string]interface{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"status": "success",
				"result": {
					"info": [
						{
							"id": "checker-task-8891",
							"name": "update-task-test",
							"repoURL": "https://example.com/repo.git",
							"branchName": "main",
							"configTemplateId": "tmpl-config-555"
						}
					]
				}
			}`))
			return
		}
		if r.Method == "PUT" {
			receivedPutMethod = r.Method
			bodyBytes, err := io.ReadAll(r.Body)
			if err == nil {
				_ = json.Unmarshal(bodyBytes, &receivedPutBody)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "success"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL: server.URL,
		QueryCheckerTaskURL:  server.URL,
		CreateCheckerTaskBody: `{
			"ruleSets": {RULE_SETS},
			"languages": {LANGUAGES},
			"id": "{TEMPLATE_ID}",
			"branch": "{REPO_BRANCH}"
		}`,
		RuleSets: map[string]string{"GO": "go_rule_1"},
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())
	usedID, err := client.SyncUpdateCheckerTaskRemote(context.Background(), "checker-task-8891", "update-task-test", "https://example.com/repo.git", "main", "Go", nil)
	if err != nil {
		t.Fatalf("SyncUpdateCheckerTaskRemote failed: %v", err)
	}
	if usedID != "checker-task-8891" || receivedPutMethod != "PUT" {
		t.Fatalf("unexpected result: usedID=%q method=%q", usedID, receivedPutMethod)
	}
	cfgTmpl, ok := receivedPutBody["configTemplate"].(map[string]interface{})
	if !ok || cfgTmpl["id"] != "tmpl-config-555" {
		t.Errorf("expected configTemplate.id 'tmpl-config-555', got %v", cfgTmpl)
	}
}

func TestSyncUpdateCheckerTaskRemoteStaleID(t *testing.T) {
	t.Parallel()

	var putCount int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"status": "success",
				"result": {
					"info": [
						{
							"id": "checker-task-RECREATED",
							"name": "stale-id-task",
							"repoURL": "https://example.com/repo.git",
							"branchName": "main",
							"configTemplateId": "tmpl-new-1"
						}
					]
				}
			}`))
			return
		}
		if r.Method == "PUT" {
			putCount++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "success"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL: server.URL,
		QueryCheckerTaskURL:  server.URL,
		CreateCheckerTaskBody: `{
			"id": "{TEMPLATE_ID}",
			"name": "{NAME}",
			"languages": {LANGUAGES}
		}`,
		RuleSets: map[string]string{"GO": "go_rule_1"},
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())
	usedID, err := client.SyncUpdateCheckerTaskRemote(context.Background(), "checker-task-OLD", "stale-id-task", "https://example.com/repo.git", "main", "Go", nil)
	if err != nil {
		t.Fatalf("stale ID upsert should succeed, got: %v", err)
	}
	if putCount != 1 || usedID != "checker-task-RECREATED" {
		t.Fatalf("unexpected putCount=%d usedID=%q", putCount, usedID)
	}
}

func TestSyncUpdateCheckerTaskRemoteAmbiguous(t *testing.T) {
	t.Parallel()

	var putCount int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"status": "success",
				"result": {
					"info": [
						{"id": "task-A", "name": "Daily-Build", "configTemplateId": "tmpl-a"},
						{"id": "task-B", "name": "Daily-Build-2", "configTemplateId": "tmpl-b"}
					]
				}
			}`))
			return
		}
		if r.Method == "PUT" {
			putCount++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "success"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL,
		QueryCheckerTaskURL:   server.URL,
		CreateCheckerTaskBody: `{"id":"{TEMPLATE_ID}","name":"{NAME}"}`,
		RuleSets:              map[string]string{"GO": "go_rule_1"},
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())
	if _, err := client.SyncUpdateCheckerTaskRemote(context.Background(), "task-X", "Nightly-Build", "https://example.com/repo.git", "main", "Go", nil); err == nil {
		t.Fatal("ambiguous result should abort with error")
	}
	if putCount != 0 {
		t.Errorf("expected no PUT on ambiguous result, got %d", putCount)
	}
}

func TestSyncUpdateCheckerTaskRemoteCachedIDMiss(t *testing.T) {
	t.Parallel()

	var postCount, putCount int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "success", "result": {"info": []}}`))
			return
		}
		if r.Method == "POST" {
			postCount++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "success"}`))
			return
		}
		if r.Method == "PUT" {
			putCount++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "success"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:  server.URL,
		QueryCheckerTaskURL:   server.URL,
		CreateCheckerTaskBody: `{"id":"{TEMPLATE_ID}","name":"{NAME}"}`,
		RuleSets:              map[string]string{"GO": "go_rule_1"},
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())
	if _, err := client.SyncUpdateCheckerTaskRemote(context.Background(), "checker-task-CACHED", "renamed-scheme", "https://example.com/repo.git", "main", "Go", nil); err == nil {
		t.Fatal("cached-ID miss should abort with error")
	}
	if postCount != 0 || putCount != 0 {
		t.Errorf("expected no POST/PUT on cached-ID miss, got postCount=%d putCount=%d", postCount, putCount)
	}
}

func TestSyncDeleteExecutionScheme_LastSchemeDeletesCheckerTask(t *testing.T) {
	t.Parallel()

	var checkerTaskDeleted bool
	var deletedTaskIDs []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" && r.URL.Path == "/delete-checker-task" {
			checkerTaskDeleted = true
			bodyBytes, _ := io.ReadAll(r.Body)
			var payload map[string][]string
			_ = json.Unmarshal(bodyBytes, &payload)
			deletedTaskIDs = payload["taskIds"]
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		if r.Method == "DELETE" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	store := newFakePipelineStore()
	store.repos[9991] = models.Repository{
		ID:                  9991,
		Name:                "test-repo-delete-checker",
		CodeCheckerTaskID:   "checker-task-9991",
		CodeCheckerTaskName: "test-repo-delete-checker",
	}
	scheme1 := models.ExecutionScheme{
		ID:                9991,
		Name:              "scheme-1",
		RepositoryID:      9991,
		ExecutionSchemeID: "ext-scheme-1",
		CodeCheckerTaskID: "checker-task-9991",
	}
	scheme2 := models.ExecutionScheme{
		ID:                9992,
		Name:              "scheme-2",
		RepositoryID:      9991,
		ExecutionSchemeID: "ext-scheme-2",
		CodeCheckerTaskID: "checker-task-9991",
	}
	store.schemes[9991] = scheme1
	store.schemes[9992] = scheme2

	cfg := models.PipelineSystemConfig{
		DeleteCheckerTaskURL:  server.URL + "/delete-checker-task",
		GetExecutionSchemeURL: server.URL + "/schemes/get",
	}
	client := NewHTTPClient(cfg, nil, store, server.Client())

	// 1. 删除 Scheme 1（仓库仍有 Scheme 2，不应触发删除代码检查任务）
	if err := client.SyncDeleteExecutionSchemeRemote(context.Background(), scheme1, nil); err != nil {
		t.Fatalf("SyncDeleteExecutionSchemeRemote for scheme1 failed: %v", err)
	}
	if checkerTaskDeleted {
		t.Errorf("Expected checker task NOT to be deleted when other scheme exists")
	}
	delete(store.schemes, 9991)

	// 2. 删除 Scheme 2（最后一个执行方案，必须触发删除代码检查任务并清理 Repo 缓存）
	if err := client.SyncDeleteExecutionSchemeRemote(context.Background(), scheme2, nil); err != nil {
		t.Fatalf("SyncDeleteExecutionSchemeRemote for scheme2 failed: %v", err)
	}
	if !checkerTaskDeleted {
		t.Errorf("Expected checker task to be deleted for last scheme of repository")
	}
	if len(deletedTaskIDs) != 1 || deletedTaskIDs[0] != "checker-task-9991" {
		t.Errorf("Expected deleted taskIds ['checker-task-9991'], got %v", deletedTaskIDs)
	}

	updatedRepo := store.repos[9991]
	if updatedRepo.CodeCheckerTaskID != "" || updatedRepo.CodeCheckerTaskName != "" {
		t.Errorf("Expected repo CodeCheckerTaskID/Name cleared, got ID=%q Name=%q", updatedRepo.CodeCheckerTaskID, updatedRepo.CodeCheckerTaskName)
	}
}

func TestBuildCheckerTaskPayloadMap_EmptyTaskNameFallback(t *testing.T) {
	t.Parallel()

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskBody: `{
			"name": "{TASK_NAME}",
			"alias_name": "{NAME}",
			"taskname_alias": "{TASKNAME}",
			"checker_alias": "{CHECKER_TASK_NAME}",
			"branch": "{REPO_BRANCH}"
		}`,
	}
	client := NewHTTPClient(cfg, nil, nil, nil)

	payloadMap, err := client.BuildCheckerTaskPayloadMap("https://github.com/org/my-awesome-repo.git", "master", "Go", "")
	if err != nil {
		t.Fatalf("BuildCheckerTaskPayloadMap failed: %v", err)
	}
	for _, key := range []string{"name", "alias_name", "taskname_alias", "checker_alias"} {
		if payloadMap[key] != "my-awesome-repo" {
			t.Errorf("expected %s to fallback to 'my-awesome-repo', got %v", key, payloadMap[key])
		}
	}

	payloadMapExplicit, err := client.BuildCheckerTaskPayloadMap("https://github.com/org/my-awesome-repo.git", "master", "Go", "custom_task_name")
	if err != nil {
		t.Fatalf("BuildCheckerTaskPayloadMap with explicit name failed: %v", err)
	}
	if payloadMapExplicit["name"] != "custom_task_name" {
		t.Errorf("expected name 'custom_task_name', got %v", payloadMapExplicit["name"])
	}
}

func TestSyncCreateExecutionSchemeRemote_ReuseFromExistingScheme(t *testing.T) {
	t.Parallel()

	checkerTaskCreated := false
	schemeCreated := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "create-checker-task") {
			checkerTaskCreated = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":"ok"}`))
			return
		}
		if strings.Contains(r.URL.Path, "query-checker-task") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":{"info":[{"id":"existing-checker-9992","name":"existing-checker-name"}]}}`))
			return
		}
		if strings.Contains(r.URL.Path, "create-scheme") {
			schemeCreated = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":"success","message":"created"}`))
			return
		}
		if strings.Contains(r.URL.Path, "get-schemes") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"entities":[{"id":"new-ext-scheme-9992","name":"test_scheme_reuse"}]}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"result":"ok","status":"success"}`))
	}))
	defer server.Close()

	store := newFakePipelineStore()
	store.repos[9992] = models.Repository{
		ID:      9992,
		Name:    "test-repo-reuse",
		HTTPURL: "https://github.com/org/test-repo-reuse.git",
	}
	store.schemes[99921] = models.ExecutionScheme{
		ID:                  99921,
		RepositoryID:        9992,
		Name:                "scheme_old",
		CodeCheckerTaskID:   "existing-checker-9992",
		CodeCheckerTaskName: "existing-checker-name",
		Languages:           "Go",
	}

	cfg := models.PipelineSystemConfig{
		CreateCheckerTaskURL:      server.URL + "/create-checker-task",
		QueryCheckerTaskURL:       server.URL + "/query-checker-task",
		CreateExecutionSchemeURL:  server.URL + "/create-scheme",
		GetExecutionSchemeURL:     server.URL + "/get-schemes",
		CreateExecutionSchemeBody: `{"name":"{NAME}","pipeline_id":"{PIPELINE_ID}"}`,
		CreateCheckerTaskBody:     `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, store, server.Client())

	newScheme := models.ExecutionScheme{
		RepositoryID: 9992,
		Name:         "test_scheme_reuse",
		Branch:       "master",
		Languages:    "Go",
	}

	extID, err := client.SyncCreateExecutionSchemeRemote(context.Background(), "pipeline-test-9992", &newScheme, nil)
	if err != nil {
		t.Fatalf("SyncCreateExecutionSchemeRemote failed: %v", err)
	}
	if extID != "new-ext-scheme-9992" {
		t.Errorf("expected extID 'new-ext-scheme-9992', got %q", extID)
	}
	if checkerTaskCreated {
		t.Errorf("Expected checker task reused from existing scheme")
	}
	if newScheme.CodeCheckerTaskID != "existing-checker-9992" || newScheme.CodeCheckerTaskName != "existing-checker-name" {
		t.Errorf("unexpected checker task fields: %+v", newScheme)
	}
	updatedRepo := store.repos[9992]
	if updatedRepo.CodeCheckerTaskID != "existing-checker-9992" || updatedRepo.CodeCheckerTaskName != "existing-checker-name" {
		t.Errorf("expected repo self-healed, got %+v", updatedRepo)
	}
	if !schemeCreated {
		t.Errorf("expected execution scheme created")
	}
}

func TestCreateMRBindingStep_BranchFuzzy(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		branch        string
		expectedFuzzy bool
	}{
		{name: "Exact branch master", branch: "master", expectedFuzzy: false},
		{name: "Exact branch develop,release/1.0", branch: "develop,release/1.0", expectedFuzzy: false},
		{name: "Wildcard asterisk feature/*", branch: "feature/*", expectedFuzzy: true},
		{name: "Wildcard question mark release-v?", branch: "release-v?", expectedFuzzy: true},
		{name: "Multiple branches with wildcard", branch: "master, feature/*", expectedFuzzy: true},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var receivedPayload map[string]interface{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "auth-check") {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"status":"success","count":1,"entities":[{"id":"cred-123"}]}`))
					return
				}
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &receivedPayload)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","id":"mr-binding-888"}`))
			}))
			defer server.Close()

			cfg := models.PipelineSystemConfig{
				RepoAuthCheckURL:   server.URL + "/auth-check",
				CreateMRBindingURL: server.URL + "/mr-binding",
				CreateMRBindingBody: `{
					"pipeline_id": "{PIPELINE_ID}",
					"scheme_id": "{SCHEME_ID}",
					"code_url": "{REPO_URL}",
					"branches": "{BRANCHES}",
					"branch_fuzzy": {BRANCH_FUZZY},
					"credential_id": "{CREDENTIAL_ID}",
					"custom_attributes": "{CUSTOM_ATTRIBUTES}"
				}`,
			}
			client := NewHTTPClient(cfg, nil, nil, server.Client())

			scheme := &models.ExecutionScheme{Name: "test-scheme", Branch: tc.branch}
			bindingID, err := client.CreateMRBindingStep(context.Background(), "pipeline-1", scheme, "scheme-1", "https://github.com/org/repo", nil)
			if err != nil {
				t.Fatalf("CreateMRBindingStep failed: %v", err)
			}
			if bindingID != "mr-binding-888" {
				t.Errorf("expected bindingID 'mr-binding-888', got %q", bindingID)
			}
			fuzzyVal, ok := receivedPayload["branch_fuzzy"].(bool)
			if !ok || fuzzyVal != tc.expectedFuzzy {
				t.Errorf("expected branch_fuzzy=%v, got %v", tc.expectedFuzzy, receivedPayload["branch_fuzzy"])
			}
		})
	}
}

func TestSyncUpdateMRBinding_BranchFuzzy(t *testing.T) {
	t.Parallel()

	store := newFakePipelineStore()
	store.pipelines[7788] = models.Pipeline{
		ID:         7788,
		PipelineID: "pipeline-test-7788",
		Name:       "Test Pipeline 7788",
	}

	var receivedPayload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "auth-check") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","count":1,"entities":[{"id":"cred-123"}]}`))
			return
		}
		if strings.Contains(r.URL.Path, "get-mr") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":[{"id":"mr-binding-999","scheme_id":"ext-scheme-123"}]}`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &receivedPayload)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success"}`))
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		RepoAuthCheckURL:   server.URL + "/auth-check",
		GetMRBindingsURL:   server.URL + "/get-mr",
		CreateMRBindingURL: server.URL + "/mr-binding",
		CreateMRBindingBody: `{
			"pipeline_id": "{PIPELINE_ID}",
			"scheme_id": "{SCHEME_ID}",
			"code_url": "{REPO_URL}",
			"branches": "{BRANCHES}",
			"branch_fuzzy": {BRANCH_FUZZY},
			"credential_id": "{CREDENTIAL_ID}",
			"custom_attributes": "{CUSTOM_ATTRIBUTES}"
		}`,
	}
	client := NewHTTPClient(cfg, nil, store, server.Client())

	scheme := &models.ExecutionScheme{
		LocalPipelineID:   7788,
		Name:              "test-scheme-fuzzy",
		Branch:            "hotfix/*",
		ExecutionSchemeID: "ext-scheme-123",
		MRBindingID:       "mr-binding-999",
	}

	if err := client.SyncUpdateMRBindingRemote(context.Background(), scheme, "https://github.com/org/repo", nil); err != nil {
		t.Fatalf("SyncUpdateMRBindingRemote failed: %v", err)
	}
	fuzzyVal, ok := receivedPayload["branch_fuzzy"].(bool)
	if !ok || !fuzzyVal {
		t.Errorf("expected branch_fuzzy=true, got %v", receivedPayload["branch_fuzzy"])
	}
}

func TestResolveOperatorIdentifier(t *testing.T) {
	t.Parallel()

	store := newFakePipelineStore()
	store.users[8881] = models.User{
		ID:         8881,
		Email:      "tester8881@example.com",
		Username:   "tester8881",
		Name:       "Test User",
		EmployeeID: "tester 008881",
	}
	store.users[8882] = models.User{
		ID:         8882,
		Email:      "alice@example.com",
		Username:   "alice",
		Name:       "Alice",
		EmployeeID: "",
	}

	client := NewHTTPClient(models.PipelineSystemConfig{}, nil, store, nil)

	if res := client.ResolveOperatorIdentifier(context.TODO()); res != "system" {
		t.Errorf("expected 'system', got %q", res)
	}
	// nolint:staticcheck // compatibility with legacy string context keys
	ctx1 := context.WithValue(context.Background(), "employeeID", "fugui 008163")
	if res := client.ResolveOperatorIdentifier(ctx1); res != "f008163" {
		t.Errorf("expected 'f008163', got %q", res)
	}
	ctx2 := context.WithValue(context.Background(), commonAuth.ContextEmployeeID, "admin 12345")
	if res := client.ResolveOperatorIdentifier(ctx2); res != "a12345" {
		t.Errorf("expected 'a12345', got %q", res)
	}
	// nolint:staticcheck // compatibility with legacy string context keys
	ctx3 := context.WithValue(context.Background(), "userID", uint(8881))
	if res := client.ResolveOperatorIdentifier(ctx3); res != "t008881" {
		t.Errorf("expected 't008881', got %q", res)
	}
	ctx4 := context.WithValue(context.Background(), commonAuth.ContextUserID, uint(8882))
	if res := client.ResolveOperatorIdentifier(ctx4); res != "alice" {
		t.Errorf("expected 'alice', got %q", res)
	}
	// nolint:staticcheck // compatibility with legacy string context keys
	ctx5 := context.WithValue(context.Background(), "email", "bob@corp.com")
	if res := client.ResolveOperatorIdentifier(ctx5); res != "bob" {
		t.Errorf("expected 'bob', got %q", res)
	}
	if res := client.ResolveOperatorIdentifier(context.Background()); res != "system" {
		t.Errorf("expected 'system', got %q", res)
	}
}

func TestSyncUpdateMRBindingRemote_AbortsOnListFetchFailure(t *testing.T) {
	t.Parallel()

	var postCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "get-mr") {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"status":"error"}`))
			return
		}
		if r.Method == http.MethodPost {
			atomic.AddInt32(&postCalls, 1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	store := newFakePipelineStore()
	store.pipelines[7789] = models.Pipeline{ID: 7789, PipelineID: "pipe-7789"}

	cfg := models.PipelineSystemConfig{
		GetMRBindingsURL:    server.URL + "/get-mr",
		CreateMRBindingURL:  server.URL + "/mr-binding",
		CreateMRBindingBody: `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, store, server.Client())
	err := client.SyncUpdateMRBindingRemote(context.Background(), &models.ExecutionScheme{
		LocalPipelineID:   7789,
		Name:              "scheme-fail-list",
		ExecutionSchemeID: "ext-1",
		MRBindingID:       "bind-1",
		Branch:            "master",
	}, "https://example.com/org/repo.git", nil)
	if err == nil {
		t.Fatal("expected error when FetchRemoteMRBindings fails")
	}
	if got := atomic.LoadInt32(&postCalls); got != 0 {
		t.Fatalf("expected 0 POST calls on FetchRemoteMRBindings failure, got %d", got)
	}
}

func TestExecutionPlan_DedupRandomTimeAnd404Idempotent(t *testing.T) {
	t.Parallel()

	t.Run("CreateExecutionPlanStep pre-POST dedup reuses APIG FetchRemoteExecutionPlans and skips POST", func(t *testing.T) {
		t.Parallel()
		var postCalls int32
		var apigGetCalls int32

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/cd-cloud-pipeline-exeplan/v2/exeplan" {
				atomic.AddInt32(&apigGetCalls, 1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"entities":[{"id":"existing-plan-42","scheduleName":"daily-s1","pfkSchemeId":"ext-scheme-42"}]}`))
				return
			}
			if r.Method == http.MethodPost {
				atomic.AddInt32(&postCalls, 1)
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		store := newFakePipelineStore()
		store.pipelines[1] = models.Pipeline{ID: 1, PipelineID: "pipe-1", Name: "P1", ServiceID: "svc-1", WorkspaceID: "ws-1"}

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth:          true,
			CreateExecutionPlanURL:  server.URL + "/bff/exeplan/post",
			CreateExecutionPlanBody: `{"name":"{NAME}","time":"{DAILY_BUILD_TIME}","stop":"{STOP_TIME}"}`,
			APIG:                    models.APIGConfig{BaseURL: server.URL},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{token: "tok"}, store, server.Client())
		planID, err := client.CreateExecutionPlanStep(context.Background(), "pipe-1", &models.ExecutionScheme{
			LocalPipelineID: 1,
			Name:            "daily-s1",
		}, "ext-scheme-42", map[string]string{"Cookie": "sess=1"})
		if err != nil {
			t.Fatalf("CreateExecutionPlanStep dedup failed: %v", err)
		}
		if planID != "existing-plan-42" {
			t.Fatalf("expected existing-plan-42, got %q", planID)
		}
		if atomic.LoadInt32(&postCalls) != 0 || atomic.LoadInt32(&apigGetCalls) != 1 {
			t.Fatalf("expected 0 POST and 1 APIG GET, got post=%d get=%d", atomic.LoadInt32(&postCalls), atomic.LoadInt32(&apigGetCalls))
		}
	})

	t.Run("CreateExecutionPlanStep fills random DAILY_BUILD_TIME when empty and uses APIG for post-create query-back", func(t *testing.T) {
		t.Parallel()
		var created int32
		var postedPayload map[string]interface{}
		var postGotCookie string
		var queryBackGotToken string

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/cd-cloud-pipeline-exeplan/v2/exeplan":
				queryBackGotToken = r.Header.Get("x-auth-token")
				w.WriteHeader(http.StatusOK)
				if atomic.LoadInt32(&created) == 0 {
					_, _ = w.Write([]byte(`{"entities":[]}`))
				} else {
					_, _ = w.Write([]byte(`{"entities":[{"id":"new-plan-99","scheduleName":"daily-s2","pfkSchemeId":"ext-scheme-99"}]}`))
				}
			case r.Method == http.MethodPost && r.URL.Path == "/bff/exeplan/post":
				postGotCookie = r.Header.Get("Cookie")
				raw, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(raw, &postedPayload)
				atomic.StoreInt32(&created, 1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"result":"success"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		store := newFakePipelineStore()
		store.pipelines[2] = models.Pipeline{ID: 2, PipelineID: "pipe-2", Name: "P2", ServiceID: "svc-2", WorkspaceID: "ws-2"}

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth:          true,
			CreateExecutionPlanURL:  server.URL + "/bff/exeplan/post",
			CreateExecutionPlanBody: `{"name":"{NAME}","time":"{DAILY_BUILD_TIME}","stop":"{STOP_TIME}"}`,
			APIG:                    models.APIGConfig{BaseURL: server.URL},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{token: "apig-plan-tok"}, store, server.Client())
		planID, err := client.CreateExecutionPlanStep(context.Background(), "pipe-2", &models.ExecutionScheme{
			LocalPipelineID: 2,
			Name:            "daily-s2",
			DailyBuildTime:  "", // 空值应使用随机生成时间渲染 DAILY_BUILD_TIME
		}, "ext-scheme-99", map[string]string{"Cookie": "uid=1"})
		if err != nil {
			t.Fatalf("CreateExecutionPlanStep failed: %v", err)
		}
		if planID != "new-plan-99" {
			t.Fatalf("expected new-plan-99, got %q", planID)
		}
		dailyTime, _ := postedPayload["time"].(string)
		stopTime, _ := postedPayload["stop"].(string)
		if dailyTime == "" || stopTime == "" || dailyTime == stopTime {
			t.Fatalf("expected non-empty DAILY_BUILD_TIME and STOP_TIME (+2h), got payload=%v", postedPayload)
		}
		if postGotCookie != "uid=1" || queryBackGotToken != "apig-plan-tok" {
			t.Fatalf("expected Web BFF POST with Cookie and APIG GET with token, got cookie=%q token=%q", postGotCookie, queryBackGotToken)
		}
	})

	t.Run("SyncDeleteExecutionPlanRemote treats 404 as idempotent success", func(t *testing.T) {
		t.Parallel()
		var gotPath, gotScheduleID string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotScheduleID = r.URL.Query().Get("scheduleId")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"not found"}`))
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			GetExecutionPlanURL: server.URL + "/exeplan/get",
		}
		client := NewHTTPClient(cfg, nil, nil, server.Client())
		if err := client.SyncDeleteExecutionPlanRemote(context.Background(), "plan-404", map[string]string{"Cookie": "uid=1"}); err != nil {
			t.Fatalf("expected 404 delete to succeed idempotently, got %v", err)
		}
		if gotPath != "/exeplan/delete" || gotScheduleID != "plan-404" {
			t.Fatalf("unexpected delete request: path=%q scheduleId=%q", gotPath, gotScheduleID)
		}
	})
}

func TestSensitiveHeadersNotLoggedInMRBindingAndPlan(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "auth-check"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","count":1,"entities":[{"id":"cred-1"}]}`))
		case strings.Contains(r.URL.Path, "exeplan/get"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"entities":[{"id":"plan-1","scheduleName":"s-log","pfkSchemeId":"ext-1"}]}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","id":"mr-1"}`))
		}
	}))
	defer server.Close()

	store := newFakePipelineStore()
	store.pipelines[1] = models.Pipeline{ID: 1, PipelineID: "pipe-1", Name: "P1"}

	cfg := models.PipelineSystemConfig{
		RepoAuthCheckURL:        server.URL + "/auth-check",
		CreateMRBindingURL:      server.URL + "/mr",
		CreateMRBindingBody:     `{"name":"{NAME}"}`,
		GetExecutionPlanURL:     server.URL + "/exeplan/get",
		CreateExecutionPlanURL:  server.URL + "/exeplan/post",
		CreateExecutionPlanBody: `{"name":"{NAME}"}`,
	}
	client := NewHTTPClient(cfg, nil, store, server.Client())
	secretHeaders := map[string]string{
		"Cookie": "prod_J_SESSION_ID=SUPER_SECRET_COOKIE_VAL",
		"cftk":   "SUPER_SECRET_CFTK_VAL",
	}

	_, _ = client.CreateMRBindingStep(context.Background(), "pipe-1", &models.ExecutionScheme{Name: "s-log", Branch: "master"}, "ext-1", "https://example.com/org/repo.git", secretHeaders)
	_, _ = client.CreateExecutionPlanStep(context.Background(), "pipe-1", &models.ExecutionScheme{LocalPipelineID: 1, Name: "s-log"}, "ext-1", secretHeaders)

	logs := logBuf.String()
	if strings.Contains(logs, "SUPER_SECRET_COOKIE_VAL") || strings.Contains(logs, "SUPER_SECRET_CFTK_VAL") {
		t.Fatalf("detected sensitive Cookie/cftk leaked in logs:\n%s", logs)
	}
	if !strings.Contains(logs, "headersCount=2") {
		t.Fatalf("expected headersCount=2 in logs, got:\n%s", logs)
	}
}
