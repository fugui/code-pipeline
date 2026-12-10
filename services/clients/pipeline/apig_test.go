package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code-pipeline/models"
)

type fakeTokenProvider struct {
	mu         sync.Mutex
	tokens     []string
	tokenIndex int
	token      string
	err        error
	getCalls   int32
	resetCalls int32
}

func (f *fakeTokenProvider) GetToken(_ context.Context) (string, error) {
	atomic.AddInt32(&f.getCalls, 1)
	if f.err != nil {
		return "", f.err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.tokens) > 0 {
		idx := f.tokenIndex
		if idx >= len(f.tokens) {
			idx = len(f.tokens) - 1
		}
		return f.tokens[idx], nil
	}
	return f.token, nil
}

func (f *fakeTokenProvider) ResetTokenCache() {
	atomic.AddInt32(&f.resetCalls, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.tokens) > 0 && f.tokenIndex+1 < len(f.tokens) {
		f.tokenIndex++
	}
}

func TestParseMRBindingID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		jsonBody string
		expected string
	}{
		{
			name:     "Result Array Format",
			jsonBody: `{"result":[{"id":"4905d72ada95452abba895d293dd61ba","codeUrl":"https://repo-git.example.com/test.git"}],"message":"save_success","status":"success"}`,
			expected: "4905d72ada95452abba895d293dd61ba",
		},
		{
			name:     "Result Single Object Format",
			jsonBody: `{"result":{"id":"single_object_id_123"},"status":"ok"}`,
			expected: "single_object_id_123",
		},
		{
			name:     "Direct Root ID Format",
			jsonBody: `{"id":"root_id_456"}`,
			expected: "root_id_456",
		},
		{
			name:     "Direct Array Format",
			jsonBody: `[{"id":"array_id_789"}]`,
			expected: "array_id_789",
		},
		{
			name:     "Entity Format",
			jsonBody: `{"entity":{"id":"entity_id_abc"}}`,
			expected: "entity_id_abc",
		},
		{
			name:     "Failed Response Empty Result",
			jsonBody: `{"result":[],"message":"failed to add webhook in repository ,check to see if you have administrator rights in repository","status":"failed"}`,
			expected: "",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := ParseMRBindingID([]byte(tt.jsonBody))
			if got != tt.expected {
				t.Errorf("ParseMRBindingID() = %q, expected %q", got, tt.expected)
			}
		})
	}
}

func TestAPIG_CreateAndUpdateCheckerTask(t *testing.T) {
	t.Parallel()

	t.Run("CreateMRBindingAPIG injects APIG headers", func(t *testing.T) {
		t.Parallel()
		var gotAuthToken, gotAppCode string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "auth-check") {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","count":1,"entities":[{"id":"cred-1"}]}`))
				return
			}
			gotAuthToken = r.Header.Get("x-auth-token")
			gotAppCode = r.Header.Get("x-apig-appcode")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":[{"id":"apig-binding-1"}]}`))
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth:      true,
			RepoAuthCheckURL:    server.URL + "/auth-check",
			CreateMRBindingBody: `{"name":"{NAME}","branches":"{BRANCHES}","branch_fuzzy":{BRANCH_FUZZY}}`,
			APIG: models.APIGConfig{
				MRBindingURL:   server.URL + "/apig/mr-bindings",
				ServiceHeaders: map[string]string{"x-apig-appcode": "pipe-appcode"},
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{token: "apig-tok"}, nil, server.Client())
		id, err := client.CreateMRBindingStep(context.Background(), "pipe-1", &models.ExecutionScheme{Name: "s1", Branch: "master"}, "ext-1", "https://example.com/org/repo.git", nil)
		if err != nil {
			t.Fatalf("CreateMRBindingStep via APIG failed: %v", err)
		}
		if id != "apig-binding-1" || gotAuthToken != "apig-tok" || gotAppCode != "pipe-appcode" {
			t.Fatalf("unexpected id=%q gotAuthToken=%q gotAppCode=%q", id, gotAuthToken, gotAppCode)
		}
	})

	t.Run("UpdateCheckerTaskAPIG error when token provider fails", func(t *testing.T) {
		t.Parallel()
		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth: true,
			APIG: models.APIGConfig{
				CheckerTaskURL: "http://127.0.0.1:1/checker",
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{err: errors.New("token expired")}, nil, nil)
		if _, err := client.SyncUpdateCheckerTaskRemote(context.Background(), "task-1", "n", "url", "master", "Go", nil); err == nil {
			t.Fatal("expected error when token provider fails")
		}
	})

	t.Run("UpdateCheckerTaskAPIG isolates CodeCheck domain headers without ServiceHeaders leakage", func(t *testing.T) {
		t.Parallel()
		var gotBody map[string]interface{}
		var gotHeaders http.Header
		var gotHost string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotHeaders = r.Header.Clone()
			gotHost = r.Host
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth: true,
			RuleSets:       map[string]string{"GO": "rs-go"},
			APIG: models.APIGConfig{
				BaseURL: server.URL,
				ServiceHeaders: map[string]string{
					"x-apig-appcode":  "pipeline-appcode",
					"x-pipeline-only": "must-not-leak",
					"host":            "cloudpipeline01-internal.example.com",
				},
				CheckerTaskHeaders: map[string]string{
					"x-apig-appcode": "codecheck-appcode",
					"host":           "codecheck01-internal.example.com",
				},
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{token: "tok-cc"}, nil, server.Client())
		usedID, err := client.SyncUpdateCheckerTaskRemote(context.Background(), "task-9", "n", "url", "master", "Go", nil)
		if err != nil {
			t.Fatalf("SyncUpdateCheckerTaskRemote APIG failed: %v", err)
		}
		if usedID != "task-9" {
			t.Fatalf("expected task-9, got %q", usedID)
		}
		if _, ok := gotBody["ruleSets"]; !ok {
			t.Fatalf("expected ruleSets in payload: %v", gotBody)
		}
		if gotHeaders.Get("x-apig-appcode") != "codecheck-appcode" || gotHost != "codecheck01-internal.example.com" {
			t.Fatalf("unexpected CodeCheck headers: appcode=%q host=%q", gotHeaders.Get("x-apig-appcode"), gotHost)
		}
		if gotHeaders.Get("x-pipeline-only") != "" {
			t.Fatalf("expected ServiceHeaders not to leak into CodeCheck request, got x-pipeline-only=%q", gotHeaders.Get("x-pipeline-only"))
		}
	})
}

func TestSyncUpdateMRBindingRemoteAPIG_RetryOnceOnTimeoutAndNoRetryOnCancel(t *testing.T) {
	t.Parallel()

	t.Run("retries once on HTTP client timeout and succeeds", func(t *testing.T) {
		t.Parallel()
		var putCalls int32
		var listGotCookie string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/apig/mr-bindings"):
				listGotCookie = r.Header.Get("Cookie")
				w.WriteHeader(http.StatusOK)
				// APIG MR 绑定 GET 响应信封不含 status 字段
				_, _ = w.Write([]byte(`{"result":[{"id":"bind-1","schemeId":"ext-1"}]}`))
			case strings.Contains(r.URL.Path, "auth-check"):
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","count":1,"entities":[{"id":"cred-1"}]}`))
			case r.Method == http.MethodPut:
				if atomic.AddInt32(&putCalls, 1) == 1 {
					time.Sleep(180 * time.Millisecond)
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		httpClient := &http.Client{Timeout: 80 * time.Millisecond}
		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth:      true,
			RepoAuthCheckURL:    server.URL + "/auth-check",
			CreateMRBindingBody: `{"name":"{NAME}","branches":"{BRANCHES}","branch_fuzzy":{BRANCH_FUZZY}}`,
			APIG: models.APIGConfig{
				MRBindingURL: server.URL + "/apig/mr-bindings",
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{token: "tok"}, nil, httpClient)
		err := client.SyncUpdateMRBindingRemoteAPIG(context.Background(), "pipe-1", &models.ExecutionScheme{
			Name:              "s1",
			ExecutionSchemeID: "ext-1",
			MRBindingID:       "bind-1",
			Branch:            "master",
		}, "https://example.com/org/repo.git", map[string]string{"Cookie": "secret=1"})
		if err != nil {
			t.Fatalf("expected PUT retry on timeout to succeed, got %v", err)
		}
		if got := atomic.LoadInt32(&putCalls); got != 2 {
			t.Fatalf("expected 2 PUT calls (1 timeout + 1 retry), got %d", got)
		}
		if listGotCookie != "" {
			t.Fatalf("expected APIG FetchRemoteMRBindings not to forward user Cookie, got %q", listGotCookie)
		}
	})

	t.Run("does not retry when caller context is canceled", func(t *testing.T) {
		t.Parallel()
		var putCalls int32
		started := make(chan struct{})
		releaseCh := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/apig/mr-bindings"):
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"result":[{"id":"bind-1","schemeId":"ext-1"}]}`))
			case strings.Contains(r.URL.Path, "auth-check"):
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","count":1,"entities":[{"id":"cred-1"}]}`))
			case r.Method == http.MethodPut:
				atomic.AddInt32(&putCalls, 1)
				close(started)
				select {
				case <-r.Context().Done():
					w.WriteHeader(http.StatusRequestTimeout)
				case <-releaseCh:
					w.WriteHeader(http.StatusRequestTimeout)
				}
			}
		}))
		defer func() {
			close(releaseCh)
			server.Close()
		}()

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth:      true,
			RepoAuthCheckURL:    server.URL + "/auth-check",
			CreateMRBindingBody: `{"name":"{NAME}","branches":"{BRANCHES}","branch_fuzzy":{BRANCH_FUZZY}}`,
			APIG: models.APIGConfig{
				MRBindingURL: server.URL + "/apig/mr-bindings",
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{token: "tok"}, nil, server.Client())
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			<-started
			cancel()
		}()
		err := client.SyncUpdateMRBindingRemoteAPIG(ctx, "pipe-1", &models.ExecutionScheme{
			Name:              "s1",
			ExecutionSchemeID: "ext-1",
			MRBindingID:       "bind-1",
			Branch:            "master",
		}, "https://example.com/org/repo.git", nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if got := atomic.LoadInt32(&putCalls); got != 1 {
			t.Fatalf("expected no retry on canceled context (1 PUT call), got %d", got)
		}
	})

	t.Run("aborts update without POST when FetchRemoteMRBindings fails", func(t *testing.T) {
		t.Parallel()
		var postCalls int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"upstream timeout"}`))
				return
			}
			if r.Method == http.MethodPost {
				atomic.AddInt32(&postCalls, 1)
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth:      true,
			CreateMRBindingBody: `{"name":"{NAME}"}`,
			APIG: models.APIGConfig{
				BaseURL: server.URL,
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{token: "tok"}, nil, server.Client())
		err := client.SyncUpdateMRBindingRemoteAPIG(context.Background(), "pipe-1", &models.ExecutionScheme{
			Name:              "s1",
			ExecutionSchemeID: "ext-1",
			MRBindingID:       "bind-1",
			Branch:            "master",
		}, "https://example.com/org/repo.git", nil)
		if err == nil {
			t.Fatal("expected error when FetchRemoteMRBindings fails")
		}
		if got := atomic.LoadInt32(&postCalls); got != 0 {
			t.Fatalf("expected 0 POST calls on list fetch failure, got %d", got)
		}
	})
}

func TestSyncDeleteMRBindingAPIG_IdempotentNotFound(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		statusCode int
		body       string
		wantErr    bool
	}{
		{name: "404 NotFound is idempotent", statusCode: http.StatusNotFound, body: `{"message":"not found"}`, wantErr: false},
		{name: "400 not exist message is idempotent", statusCode: http.StatusBadRequest, body: `{"message":"记录不存在"}`, wantErr: false},
		{name: "500 InternalServerError returns error", statusCode: http.StatusInternalServerError, body: `{"message":"internal error"}`, wantErr: true},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodDelete || r.URL.Path != "/cd-cloud-pipeline-trigger/v2/config/mr" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			cfg := models.PipelineSystemConfig{
				EnableAPIGAuth: true,
				APIG:           models.APIGConfig{BaseURL: server.URL},
			}
			client := NewHTTPClient(cfg, &fakeTokenProvider{token: "tok"}, nil, server.Client())
			err := client.SyncDeleteMRBindingAPIG(context.Background(), "pipe-1", "mr-1")
			if (err != nil) != tc.wantErr {
				t.Fatalf("wantErr=%v, got err=%v", tc.wantErr, err)
			}
		})
	}
}

func TestAPIG_401ResetTokenCacheAndRetryPolicy(t *testing.T) {
	t.Parallel()

	t.Run("idempotent GET resets cache and retries once on HTTP 401", func(t *testing.T) {
		t.Parallel()
		var reqTokens []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tok := r.Header.Get("x-auth-token")
			reqTokens = append(reqTokens, tok)
			if tok == "stale-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error_code":"DEV.00000001","error_msg":"未识别到用户认证信息"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"entities":[{"id":"s-1","name":"scheme-1"}]}`))
		}))
		defer server.Close()

		tp := &fakeTokenProvider{tokens: []string{"stale-tok", "fresh-tok"}}
		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth: true,
			APIG:           models.APIGConfig{BaseURL: server.URL},
		}
		client := NewHTTPClient(cfg, tp, nil, server.Client())
		schemes, err := client.FetchRemoteExecutionSchemes(context.Background(), "pipe-1", nil)
		if err != nil {
			t.Fatalf("expected GET retry after 401 to succeed, got %v", err)
		}
		if len(schemes) != 1 || schemes[0].ID != "s-1" {
			t.Fatalf("unexpected schemes: %+v", schemes)
		}
		if atomic.LoadInt32(&tp.resetCalls) != 1 || len(reqTokens) != 2 || reqTokens[0] != "stale-tok" || reqTokens[1] != "fresh-tok" {
			t.Fatalf("expected 1 reset and 2 calls [stale-tok, fresh-tok], got resets=%d tokens=%v", atomic.LoadInt32(&tp.resetCalls), reqTokens)
		}
	})

	t.Run("idempotent GET resets cache and retries once on DEV.00000001 body", func(t *testing.T) {
		t.Parallel()
		var calls int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if atomic.AddInt32(&calls, 1) == 1 {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error_code":"DEV.00000001","error_msg":"invalid token"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":[{"id":"mr-1","schemeId":"s-1"}]}`))
		}))
		defer server.Close()

		tp := &fakeTokenProvider{tokens: []string{"old", "new"}}
		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth: true,
			APIG:           models.APIGConfig{BaseURL: server.URL},
		}
		client := NewHTTPClient(cfg, tp, nil, server.Client())
		bindings, err := client.FetchRemoteMRBindings(context.Background(), "pipe-1", nil)
		if err != nil {
			t.Fatalf("expected GET retry after DEV.00000001 to succeed, got %v", err)
		}
		if len(bindings) != 1 || bindings[0].ID != "mr-1" {
			t.Fatalf("unexpected bindings: %+v", bindings)
		}
		if atomic.LoadInt32(&tp.resetCalls) != 1 {
			t.Fatalf("expected 1 ResetTokenCache call, got %d", atomic.LoadInt32(&tp.resetCalls))
		}
	})

	t.Run("write operation resets cache on 401 and returns error without retry", func(t *testing.T) {
		t.Parallel()
		var calls int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error_code":"DEV.00000001","error_msg":"unauthorized"}`))
		}))
		defer server.Close()

		tp := &fakeTokenProvider{tokens: []string{"old", "new"}}
		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth: true,
			APIG:           models.APIGConfig{BaseURL: server.URL},
		}
		client := NewHTTPClient(cfg, tp, nil, server.Client())
		err := client.SyncDeleteCheckerTaskRemote(context.Background(), "task-1", nil)
		if err == nil {
			t.Fatal("expected error on 401 for DELETE")
		}
		if atomic.LoadInt32(&calls) != 1 {
			t.Fatalf("expected 1 HTTP call (no retry on write), got %d", atomic.LoadInt32(&calls))
		}
		if atomic.LoadInt32(&tp.resetCalls) != 1 {
			t.Fatalf("expected 1 ResetTokenCache call, got %d", atomic.LoadInt32(&tp.resetCalls))
		}
	})
}

func TestAPIG_Batch0NineEndpointsContracts(t *testing.T) {
	t.Parallel()

	t.Run("FetchRemotePipelineInfo uses pipeline_cache domain without x-auth-token", func(t *testing.T) {
		t.Parallel()
		var gotAuthToken, gotAppCode, gotPath, gotQuery string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuthToken = r.Header.Get("x-auth-token")
			gotAppCode = r.Header.Get("x-apig-appcode")
			gotPath = r.URL.Path
			gotQuery = r.URL.Query().Get("pipelineId")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":"success","message":null,"entity":{"result":{"id":"p-100","pipelineName":"demo-pipe","serviceId":"svc-1","serviceName":"DemoSvc","workspaceId":"ws-1","ownerId":"own-1","owner":"alice"}}}`))
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth: true,
			APIG: models.APIGConfig{
				BaseURL:        server.URL,
				ServiceHeaders: map[string]string{"x-apig-appcode": "cache-appcode"},
			},
		}
		// tokenProvider 故意传 nil，验证 pipeline_cache 域彻底免 x-auth-token
		client := NewHTTPClient(cfg, nil, nil, server.Client())
		info, err := client.FetchRemotePipelineInfo(context.Background(), "p-100", map[string]string{"Cookie": "must-not-forward"})
		if err != nil {
			t.Fatalf("FetchRemotePipelineInfo failed: %v", err)
		}
		if gotPath != "/cd-cloud-pipeline-cache/v2/pipelinecache/pipelineDetail" || gotQuery != "p-100" {
			t.Fatalf("unexpected route: path=%q query=%q", gotPath, gotQuery)
		}
		if gotAuthToken != "" || gotAppCode != "cache-appcode" {
			t.Fatalf("expected no x-auth-token and cache-appcode, got token=%q appcode=%q", gotAuthToken, gotAppCode)
		}
		if info.PipelineID != "p-100" || info.Name != "demo-pipe" {
			t.Fatalf("unexpected pipeline info: %+v", info)
		}
	})

	t.Run("ExecutionScheme CRUD and Run via APIG without implicit /put or /delete rewriting", func(t *testing.T) {
		t.Parallel()
		var mu sync.Mutex
		var paths []string
		var runHeaders http.Header

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			paths = append(paths, r.Method+" "+r.URL.Path)
			mu.Unlock()
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/cd-cloud-pipeline-exeplan/v2/exescheme":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"result":"success","message":"add exeScheme success."}`))
			case r.Method == http.MethodGet && r.URL.Path == "/cd-cloud-pipeline-exeplan/v2/exescheme":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"entities":[{"id":"ext-s-1","name":"demo-scheme"}]}`))
			case r.Method == http.MethodPut && r.URL.Path == "/cd-cloud-pipeline-exeplan/v2/exescheme":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"result":"success"}`))
			case r.Method == http.MethodDelete && r.URL.Path == "/cd-cloud-pipeline-exeplan/v2/exescheme":
				if r.URL.Query().Get("id") != "ext-s-1" {
					t.Errorf("expected id=ext-s-1, got %q", r.URL.Query().Get("id"))
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"result":"success"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/cd-cloud-pipeline-exeplan/v2/schemes/execution":
				runHeaders = r.Header.Clone()
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"result":"success","message":"start pipeline success","entities":[{"jobId":"job-9001"}]}`))
			default:
				t.Errorf("unexpected APIG request: %s %s", r.Method, r.URL.String())
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		store := newFakePipelineStore()
		store.pipelines[1] = models.Pipeline{ID: 1, PipelineID: "pipe-1", OwnerID: "owner-abc"}
		store.repos[10] = models.Repository{ID: 10, Name: "demo-repo", HTTPURL: "https://example.com/org/demo-repo.git"}

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth:            true,
			CreateExecutionSchemeBody: `{"name":"{SCHEME_NAME}","pipelineId":"{PIPELINE_ID}","customParameter":"{CUSTOM_ATTRIBUTES}"}`,
			APIG: models.APIGConfig{
				BaseURL:        server.URL,
				ServiceHeaders: map[string]string{"x-apig-appcode": "pipe-code"},
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{token: "tok-1"}, store, server.Client())

		scheme := &models.ExecutionScheme{
			LocalPipelineID: 1,
			RepositoryID:    10,
			Name:            "demo-scheme",
			Branch:          "master",
		}
		extID, actualSchemeName, err := client.createExecutionSchemeStep(context.Background(), "pipe-1", scheme, "", "https://example.com/org/demo-repo.git", nil)
		if err != nil || extID != "ext-s-1" || actualSchemeName != "demo-scheme" {
			t.Fatalf("createExecutionSchemeStep failed: extID=%q actualSchemeName=%q err=%v", extID, actualSchemeName, err)
		}
		scheme.ExecutionSchemeID = extID

		if err := client.SyncUpdateExecutionSchemeRemote(context.Background(), scheme, "https://example.com/org/demo-repo.git", nil); err != nil {
			t.Fatalf("SyncUpdateExecutionSchemeRemote failed: %v", err)
		}

		jobID, err := client.SyncRunExecutionSchemeRemote(context.Background(), *scheme, map[string]string{
			"Cookie":       "must-strip",
			"x-user-name":  "u001",
			"x-user-owner": "owner-abc",
		})
		if err != nil || jobID != "job-9001" {
			t.Fatalf("SyncRunExecutionSchemeRemote failed: jobID=%q err=%v", jobID, err)
		}
		if runHeaders.Get("x-user-name") != "u001" || runHeaders.Get("x-user-owner") != "owner-abc" || runHeaders.Get("Cookie") != "" {
			t.Fatalf("unexpected run audit headers: user=%q owner=%q cookie=%q", runHeaders.Get("x-user-name"), runHeaders.Get("x-user-owner"), runHeaders.Get("Cookie"))
		}

		if err := client.SyncDeleteExecutionSchemeRemote(context.Background(), *scheme, nil); err != nil {
			t.Fatalf("SyncDeleteExecutionSchemeRemote failed: %v", err)
		}

		wantPaths := []string{
			"POST /cd-cloud-pipeline-exeplan/v2/exescheme",
			"GET /cd-cloud-pipeline-exeplan/v2/exescheme",
			"PUT /cd-cloud-pipeline-exeplan/v2/exescheme",
			"POST /cd-cloud-pipeline-exeplan/v2/schemes/execution",
			"DELETE /cd-cloud-pipeline-exeplan/v2/exescheme",
		}
		if strings.Join(paths, ",") != strings.Join(wantPaths, ",") {
			t.Fatalf("unexpected request sequence:\n got: %v\nwant: %v", paths, wantPaths)
		}
	})

	t.Run("FetchRemoteExecutionPlans, FetchRemoteMRBindings, QueryCheckerTaskInfo and SyncDeleteCheckerTaskRemote via APIG", func(t *testing.T) {
		t.Parallel()
		var deletePayload map[string][]string
		var deleteQuery string
		var ccQueryHeaders http.Header

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/cd-cloud-pipeline-exeplan/v2/exeplan":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"entities":[{"id":"plan-1","scheduleName":"s1","pfkSchemeId":"ext-1"}]}`))
			case r.Method == http.MethodGet && r.URL.Path == "/cd-cloud-pipeline-trigger/v2/config/mr":
				w.WriteHeader(http.StatusOK)
				// APIG 信封无 status 字段
				_, _ = w.Write([]byte(`{"result":[{"id":"mr-1","schemeId":"ext-1","branches":"master"}]}`))
			case r.Method == http.MethodGet && r.URL.Path == "/codecheck-portalservice-fusion/rest/v1/tasks":
				ccQueryHeaders = r.Header.Clone()
				w.WriteHeader(http.StatusOK)
				// HTTP 200 且 status 为空
				_, _ = w.Write([]byte(`{"httpStatus":200,"result":{"info":[{"id":"cc-1","name":"task-a"}]}}`))
			case r.Method == http.MethodDelete && r.URL.Path == "/codecheck-portalservice-fusion/v4/tasks/batch":
				deleteQuery = r.URL.RawQuery
				raw, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(raw, &deletePayload)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"result":"批量删除任务成功"}`))
			default:
				t.Errorf("unexpected APIG request: %s %s", r.Method, r.URL.String())
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth: true,
			APIG: models.APIGConfig{
				BaseURL: server.URL,
				ServiceHeaders: map[string]string{
					"x-apig-appcode":  "pipe-appcode",
					"x-pipeline-only": "pipe-val",
				},
				CheckerTaskHeaders: map[string]string{
					"x-apig-appcode": "cc-appcode",
				},
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{token: "tok-all"}, nil, server.Client())

		plans, err := client.FetchRemoteExecutionPlans(context.Background(), "pipe-1", nil)
		if err != nil || len(plans) != 1 || plans[0].ID != "plan-1" {
			t.Fatalf("FetchRemoteExecutionPlans APIG failed: plans=%+v err=%v", plans, err)
		}

		bindings, err := client.FetchRemoteMRBindings(context.Background(), "pipe-1", nil)
		if err != nil || len(bindings) != 1 || bindings[0].ID != "mr-1" {
			t.Fatalf("FetchRemoteMRBindings APIG failed: bindings=%+v err=%v", bindings, err)
		}

		tasks, err := client.QueryCheckerTaskInfo(context.Background(), "task-a", nil)
		if err != nil || len(tasks) != 1 || tasks[0].ID != "cc-1" {
			t.Fatalf("QueryCheckerTaskInfo APIG failed: tasks=%+v err=%v", tasks, err)
		}
		if ccQueryHeaders.Get("x-apig-appcode") != "cc-appcode" || ccQueryHeaders.Get("x-pipeline-only") != "" {
			t.Fatalf("unexpected CodeCheck query headers: %v", ccQueryHeaders)
		}

		if err := client.SyncDeleteCheckerTaskRemote(context.Background(), "cc-1", nil); err != nil {
			t.Fatalf("SyncDeleteCheckerTaskRemote APIG failed: %v", err)
		}
		if deleteQuery != "" || len(deletePayload["taskIds"]) != 1 || deletePayload["taskIds"][0] != "cc-1" {
			t.Fatalf("expected JSON body taskIds=[cc-1] and empty query, got query=%q payload=%v", deleteQuery, deletePayload)
		}
	})
}
