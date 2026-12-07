package pipeline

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

	"code-pipeline/models"
)

type fakeTokenProvider struct {
	headers map[string]string
	err     error
}

func (f *fakeTokenProvider) GetAPIGHeaders(_ context.Context) (map[string]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make(map[string]string, len(f.headers))
	for k, v := range f.headers {
		out[k] = v
	}
	return out, nil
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
			jsonBody: `{"result":[{"id":"4905d72ada95452abba895d293dd61ba","codeUrl":"https://repo-git.com/test.git"}],"message":"save_success","status":"success"}`,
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
		var gotAuthToken string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "auth-check") {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","count":1,"entities":[{"id":"cred-1"}]}`))
				return
			}
			gotAuthToken = r.Header.Get("x-auth-token")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":[{"id":"apig-binding-1"}]}`))
		}))
		defer server.Close()

		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth:      true,
			RepoAuthCheckURL:    server.URL + "/auth-check",
			CreateMRBindingBody: `{"name":"{NAME}","branches":"{BRANCHES}","branch_fuzzy":{BRANCH_FUZZY}}`,
			APIG: models.APIGConfig{
				MRBindingURL: server.URL + "/apig/mr-bindings",
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{headers: map[string]string{"x-auth-token": "apig-tok"}}, nil, server.Client())
		id, err := client.CreateMRBindingStep(context.Background(), "pipe-1", &models.ExecutionScheme{Name: "s1", Branch: "master"}, "ext-1", "https://example.com/org/repo.git", nil)
		if err != nil {
			t.Fatalf("CreateMRBindingStep via APIG failed: %v", err)
		}
		if id != "apig-binding-1" || gotAuthToken != "apig-tok" {
			t.Fatalf("unexpected id=%q gotAuthToken=%q", id, gotAuthToken)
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

	t.Run("UpdateCheckerTaskAPIG sends ruleSets", func(t *testing.T) {
		t.Parallel()
		var gotBody map[string]interface{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				CheckerTaskURL:     server.URL + "/tasks",
				CheckerTaskHeaders: map[string]string{"x-apig-appcode": "code1"},
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{headers: map[string]string{"x-auth-token": "tok"}}, nil, server.Client())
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
	})
}

func TestSyncUpdateMRBindingRemoteAPIG_RetryOnceOnTimeoutAndNoRetryOnCancel(t *testing.T) {
	t.Parallel()

	t.Run("retries once on HTTP client timeout and succeeds", func(t *testing.T) {
		t.Parallel()
		var putCalls int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.Contains(r.URL.Path, "mr-bindings-list"):
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":[{"id":"bind-1","schemeId":"ext-1"}]}`))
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
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success"}`))
			}
		}))
		defer server.Close()

		httpClient := &http.Client{Timeout: 80 * time.Millisecond}
		cfg := models.PipelineSystemConfig{
			EnableAPIGAuth:      true,
			GetMRBindingsURL:    server.URL + "/mr-bindings-list",
			RepoAuthCheckURL:    server.URL + "/auth-check",
			CreateMRBindingBody: `{"name":"{NAME}","branches":"{BRANCHES}","branch_fuzzy":{BRANCH_FUZZY}}`,
			APIG: models.APIGConfig{
				MRBindingURL: server.URL + "/apig/mr-bindings",
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{headers: map[string]string{"x-auth-token": "tok"}}, nil, httpClient)
		err := client.SyncUpdateMRBindingRemoteAPIG(context.Background(), "pipe-1", &models.ExecutionScheme{
			Name:              "s1",
			ExecutionSchemeID: "ext-1",
			MRBindingID:       "bind-1",
			Branch:            "master",
		}, "https://example.com/org/repo.git", nil)
		if err != nil {
			t.Fatalf("expected PUT retry on timeout to succeed, got %v", err)
		}
		if got := atomic.LoadInt32(&putCalls); got != 2 {
			t.Fatalf("expected 2 PUT calls (1 timeout + 1 retry), got %d", got)
		}
	})

	t.Run("does not retry when caller context is canceled", func(t *testing.T) {
		t.Parallel()
		var putCalls int32
		started := make(chan struct{})
		releaseCh := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.Contains(r.URL.Path, "mr-bindings-list"):
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","result":[{"id":"bind-1","schemeId":"ext-1"}]}`))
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
			GetMRBindingsURL:    server.URL + "/mr-bindings-list",
			RepoAuthCheckURL:    server.URL + "/auth-check",
			CreateMRBindingBody: `{"name":"{NAME}","branches":"{BRANCHES}","branch_fuzzy":{BRANCH_FUZZY}}`,
			APIG: models.APIGConfig{
				MRBindingURL: server.URL + "/apig/mr-bindings",
			},
		}
		client := NewHTTPClient(cfg, &fakeTokenProvider{headers: map[string]string{"x-auth-token": "tok"}}, nil, server.Client())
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
}
