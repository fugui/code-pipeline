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
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	"code-pipeline/utils"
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

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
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
			_, _ = w.Write([]byte(`{
				"status": "success",
				"result": {
					"info": [
						{"id": "test-task-123", "name": "matching-task"}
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

func TestRegisterWebhook(t *testing.T) {
	t.Parallel()

	var receivedPostMethod, receivedPostPath, receivedPostPayload string
	var receivedPutMethod, receivedPutPath, receivedPutPayload string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method == "POST" {
			receivedPostMethod = r.Method
			receivedPostPath = r.URL.Path
			receivedPostPayload = string(body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		if r.Method == "PUT" {
			receivedPutMethod = r.Method
			receivedPutPath = r.URL.Path
			receivedPutPayload = string(body)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		CreateWebhookURL:       server.URL + "/projects/{REPO_ID}/hooks",
		CreateWebhookBody:      `{"url":"{WEBHOOK_URL}","repo_id":"{REPO_ID}"}`,
		WebhookCallbackURL:     "http://callback.local",
		UpdateRepoSettingsURL:  server.URL + "/projects/{REPO_ID}/settings",
		UpdateRepoSettingsBody: `{"project_id":"{PROJECT_ID}","enabled":true}`,
	}

	client := NewHTTPClient(cfg, nil, nil, server.Client())
	if err := client.RegisterWebhook(context.Background(), "project-123", nil); err != nil {
		t.Fatalf("RegisterWebhook failed: %v", err)
	}
	if receivedPostMethod != "POST" || receivedPostPath != "/projects/project-123/hooks" {
		t.Errorf("unexpected POST: %s %s", receivedPostMethod, receivedPostPath)
	}
	if receivedPostPayload != `{"repo_id":"project-123","url":"http://callback.local"}` {
		t.Errorf("unexpected POST body: %q", receivedPostPayload)
	}
	if receivedPutMethod != "PUT" || receivedPutPath != "/projects/project-123/settings" {
		t.Errorf("unexpected PUT: %s %s", receivedPutMethod, receivedPutPath)
	}
	if receivedPutPayload != `{"enabled":true,"project_id":"project-123"}` {
		t.Errorf("unexpected PUT body: %q", receivedPutPayload)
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

func TestCheckWebhookRegistered_PaginationAndNoTokenLeak(t *testing.T) {
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	defer log.SetOutput(os.Stderr)

	var requestedPages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		requestedPages = append(requestedPages, page)
		if page == "1" {
			w.Header().Set("x-next-page", "2")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1,"url":"https://other.local/hook","token":"super-secret-token-p1"}]`))
			return
		}
		if page == "2" {
			w.Header().Set("x-next-page", "")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":2,"url":"http://pipeline.local:8082/api/webhook","token":"super-secret-token-p2"}]`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		GetWebhooksURL:     server.URL + "/projects/{REPO_ID}/hooks?page=1",
		WebhookCallbackURL: "http://pipeline.local:8082/api/webhook",
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())

	registered, err := client.CheckWebhookRegistered(context.Background(), "101", nil)
	if err != nil {
		t.Fatalf("CheckWebhookRegistered failed: %v", err)
	}
	if !registered {
		t.Fatalf("expected webhook to be found on page 2")
	}
	if strings.Join(requestedPages, ",") != "1,2" {
		t.Fatalf("expected serial page traversal 1,2, got %v", requestedPages)
	}
	if strings.Contains(logBuf.String(), "super-secret-token") {
		t.Fatalf("webhook secret token must not be leaked to logs")
	}

	// 验证未配置 WebhookCallbackURL 时返回错误，不误判 true
	emptyCfgClient := NewHTTPClient(models.PipelineSystemConfig{GetWebhooksURL: server.URL + "/hooks"}, nil, nil, server.Client())
	if _, err := emptyCfgClient.CheckWebhookRegistered(context.Background(), "101", nil); err == nil {
		t.Fatal("expected error when webhook_callback_url is empty")
	}

	// 验证 500 报错时不泄漏响应中的明文 token
	errServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"token":"super-secret-token-err"}`))
	}))
	defer errServer.Close()
	errClient := NewHTTPClient(models.PipelineSystemConfig{
		GetWebhooksURL:     errServer.URL + "/hooks",
		WebhookCallbackURL: "http://pipeline.local:8082/api/webhook",
	}, nil, nil, errServer.Client())
	if _, err := errClient.CheckWebhookRegistered(context.Background(), "101", nil); err == nil {
		t.Fatal("expected error on 500 response")
	}
	if strings.Contains(logBuf.String(), "super-secret-token-err") {
		t.Fatalf("webhook error response secret token must not be leaked to logs")
	}
}

func TestHTTPClient_SharedCodeHubRateLimiter(t *testing.T) {
	t.Parallel()

	var hitCount int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hitCount, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[{"id":1,"url":"http://pipeline.local:8082/api/webhook"}]`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.PipelineSystemConfig{
		GetWebhooksURL:     server.URL + "/projects/{REPO_ID}/hooks",
		WebhookCallbackURL: "http://pipeline.local:8082/api/webhook",
	}, nil, nil, server.Client())
	client.SetCodeHubRateLimiter(utils.NewRateLimiterPerMinute(6000, 1))

	start := time.Now()
	for i := 0; i < 3; i++ {
		ok, err := client.CheckWebhookRegistered(context.Background(), "101", nil)
		if err != nil || !ok {
			t.Fatalf("CheckWebhookRegistered call %d failed: ok=%v err=%v", i, ok, err)
		}
	}
	if elapsed := time.Since(start); elapsed < 18*time.Millisecond {
		t.Fatalf("expected 3 calls at 6000/min to take >= 18ms, took %s", elapsed)
	}
	if got := atomic.LoadInt32(&hitCount); got != 3 {
		t.Fatalf("expected 3 remote calls, got %d", got)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.CheckWebhookRegistered(canceledCtx, "101", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if got := atomic.LoadInt32(&hitCount); got != 3 {
		t.Fatalf("expected canceled request not to hit remote server, got %d hits", got)
	}
}

func TestHTTPClient_Webhook429TriggersSharedCooldown(t *testing.T) {
	t.Parallel()

	var hitCount int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&hitCount, 1)
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limit"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[{"id":1,"url":"http://pipeline.local:8082/api/webhook"}]`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.PipelineSystemConfig{
		GetWebhooksURL:     server.URL + "/projects/{REPO_ID}/hooks",
		WebhookCallbackURL: "http://pipeline.local:8082/api/webhook",
	}, nil, nil, server.Client())
	client.SetCodeHubRateLimiter(utils.NewRateLimiter(utils.RateLimiterOptions{
		PerMinute:       6000,
		DefaultCooldown: 50 * time.Millisecond,
		MaxCooldown:     120 * time.Millisecond,
	}))

	if _, err := client.CheckWebhookRegistered(context.Background(), "101", nil); !utils.IsHTTPStatus(err, http.StatusTooManyRequests) {
		t.Fatalf("expected 429 error on first webhook check, got %v", err)
	}

	shortCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := client.CheckWebhookRegistered(shortCtx, "101", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected second webhook check during cooldown to time out, got %v", err)
	}
	if got := atomic.LoadInt32(&hitCount); got != 1 {
		t.Fatalf("expected cooldown to prevent second hit, got %d", got)
	}
}

func TestCodeHubHeadersResolution(t *testing.T) {
	t.Parallel()

	type capturedHeaders struct {
		method string
		path   string
		header http.Header
	}
	var calls []capturedHeaders

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, capturedHeaders{
			method: r.Method,
			path:   r.URL.Path,
			header: r.Header.Clone(),
		})
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/hooks":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1,"url":"http://callback.local/api/webhook"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/projects/101/hooks":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":2}`))
		case r.Method == http.MethodPut && r.URL.Path == "/projects/101/merge_requests/setting":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	cfg := models.PipelineSystemConfig{
		GetWebhooksURL:         server.URL + "/projects/{REPO_ID}/hooks",
		CreateWebhookURL:       server.URL + "/projects/{REPO_ID}/hooks",
		CreateWebhookBody:      `{"url":"{WEBHOOK_URL}"}`,
		WebhookCallbackURL:     "http://callback.local/api/webhook",
		UpdateRepoSettingsURL:  server.URL + "/projects/{REPO_ID}/merge_requests/setting",
		UpdateRepoSettingsBody: `{"merge_requests_enabled":true}`,
	}
	baseHeaders := map[string]string{
		"X-Apig-AppCode": "appcode-secret",
		"private-token":  "svc-token-001",
	}
	client := NewHTTPClient(cfg, nil, nil, server.Client())
	client.SetCodeHubHeaders(baseHeaders)

	// 修改原 map 不应影响客户端内部注入的鉴权头
	baseHeaders["private-token"] = "mutated-outside"

	// 1) 调用方传 nil：CheckWebhookRegistered 与 RegisterWebhook（含 UpdateRepoSettings）均携带默认 APIG 鉴权头
	ok, err := client.CheckWebhookRegistered(context.Background(), "101", nil)
	if err != nil || !ok {
		t.Fatalf("CheckWebhookRegistered(nil) failed: ok=%v err=%v", ok, err)
	}
	if err := client.RegisterWebhook(context.Background(), "101", nil); err != nil {
		t.Fatalf("RegisterWebhook(nil) failed: %v", err)
	}

	// 2) 调用方传 prepareRequestHeaders 风格非空 map：必须保留 APIG 鉴权头并合并透传头
	uiHeaders := map[string]string{
		"Cookie":           "prod_session=abc",
		"x-requested-with": "XMLHttpRequest",
	}
	ok, err = client.CheckWebhookRegistered(context.Background(), "101", uiHeaders)
	if err != nil || !ok {
		t.Fatalf("CheckWebhookRegistered(uiHeaders) failed: ok=%v err=%v", ok, err)
	}
	if err := client.RegisterWebhook(context.Background(), "101", uiHeaders); err != nil {
		t.Fatalf("RegisterWebhook(uiHeaders) failed: %v", err)
	}

	// 3) 调用方显式传大小写不同同名键与空白值：仅非空白值按小写去重覆盖，不污染原注入配置
	overrideHeaders := map[string]string{
		"Private-Token":  "caller-override-token",
		"X-Apig-AppCode": "   ",
	}
	if err := client.UpdateRepoSettings(context.Background(), "101", overrideHeaders); err != nil {
		t.Fatalf("UpdateRepoSettings(overrideHeaders) failed: %v", err)
	}

	if len(calls) != 7 {
		t.Fatalf("expected 7 HTTP calls, got %d", len(calls))
	}
	for i := 0; i < 6; i++ {
		if got := calls[i].header.Get("X-Apig-AppCode"); got != "appcode-secret" {
			t.Fatalf("call %d (%s %s) missing X-Apig-AppCode, got %q", i, calls[i].method, calls[i].path, got)
		}
		if got := calls[i].header.Get("private-token"); got != "svc-token-001" {
			t.Fatalf("call %d (%s %s) expected private-token=svc-token-001, got %q", i, calls[i].method, calls[i].path, got)
		}
	}
	for i := 3; i < 6; i++ {
		if got := calls[i].header.Get("Cookie"); got != "prod_session=abc" {
			t.Fatalf("call %d expected merged Cookie header, got %q", i, got)
		}
		if got := calls[i].header.Get("x-requested-with"); got != "XMLHttpRequest" {
			t.Fatalf("call %d expected merged x-requested-with header, got %q", i, got)
		}
	}
	if got := calls[6].header.Get("private-token"); got != "caller-override-token" {
		t.Fatalf("expected case-insensitive override private-token=caller-override-token, got %q", got)
	}
	if got := calls[6].header.Get("X-Apig-AppCode"); got != "appcode-secret" {
		t.Fatalf("blank caller override must not erase X-Apig-AppCode, got %q", got)
	}
	if _, leaked := uiHeaders["X-Apig-AppCode"]; leaked {
		t.Fatalf("resolveCodeHubHeaders must not mutate caller map: %#v", uiHeaders)
	}
}
