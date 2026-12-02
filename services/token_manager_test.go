package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code-pipeline/models"
)

func TestTokenManager_GetTokenAndHeaders(t *testing.T) {
	t.Parallel()

	var requestCount int32
	var mu sync.Mutex
	var receivedHeaders http.Header

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requestCount, 1)
		mu.Lock()
		receivedHeaders = r.Header.Clone()
		mu.Unlock()

		var reqBody map[string]string
		_ = json.NewDecoder(r.Body).Decode(&reqBody)

		if reqBody["account"] != "test_account" || reqBody["password"] != "test_password" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":"error"}`))
			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok","result":{"token":"mock_apig_token_123456"}}`))
	}))
	defer server.Close()

	cfg := models.APIGConfig{
		TokenURL:      server.URL,
		TokenAccount:  "test_account",
		TokenPassword: "test_password",
		TokenHeaders: map[string]string{
			"x-apig-appcode": "test_appcode_999",
		},
		MRBindingURL: "http://192.168.56.18:9080/api/v1/apig/mr-bindings",
		ServiceHeaders: map[string]string{
			"X-Custom-Client": "TestClient",
		},
	}

	tm := NewTokenManager(cfg, server.Client())
	ctx := context.Background()

	headers, err := tm.GetAPIGHeaders(ctx)
	if err != nil {
		t.Fatalf("GetAPIGHeaders failed: %v", err)
	}
	if atomic.LoadInt32(&requestCount) != 1 {
		t.Errorf("Expected 1 HTTP request to token URL, got %d", atomic.LoadInt32(&requestCount))
	}
	if gotAppCode := receivedHeaders.Get("x-apig-appcode"); gotAppCode != "test_appcode_999" {
		t.Errorf("Expected x-apig-appcode 'test_appcode_999', got '%s'", gotAppCode)
	}
	if headers["x-auth-token"] != "mock_apig_token_123456" {
		t.Errorf("Expected x-auth-token 'mock_apig_token_123456', got '%s'", headers["x-auth-token"])
	}
	if headers["X-Custom-Client"] != "TestClient" {
		t.Errorf("Expected X-Custom-Client 'TestClient', got '%s'", headers["X-Custom-Client"])
	}

	headers2, err := tm.GetAPIGHeaders(ctx)
	if err != nil {
		t.Fatalf("GetAPIGHeaders (cached) failed: %v", err)
	}
	if atomic.LoadInt32(&requestCount) != 1 {
		t.Errorf("Expected requestCount to stay 1 due to cache, got %d", atomic.LoadInt32(&requestCount))
	}
	if headers2["x-auth-token"] != "mock_apig_token_123456" {
		t.Errorf("Expected cached token 'mock_apig_token_123456', got '%s'", headers2["x-auth-token"])
	}
}

func TestTokenManager_ConcurrencyAndErrorBranches(t *testing.T) {
	t.Parallel()

	t.Run("Concurrency single flight", func(t *testing.T) {
		t.Parallel()
		var requestCount int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(10 * time.Millisecond)
			atomic.AddInt32(&requestCount, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok","result":{"token":"concurrent_token"}}`))
		}))
		defer server.Close()

		tm := NewTokenManager(models.APIGConfig{
			TokenURL:      server.URL,
			TokenAccount:  "test_account",
			TokenPassword: "test_password",
		}, server.Client())

		var wg sync.WaitGroup
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				tok, err := tm.GetToken(context.Background())
				if err != nil || tok != "concurrent_token" {
					t.Errorf("Concurrent GetToken failed: err=%v, tok=%s", err, tok)
				}
			}()
		}
		wg.Wait()

		if atomic.LoadInt32(&requestCount) != 1 {
			t.Errorf("Expected 1 HTTP request under concurrency, got %d", atomic.LoadInt32(&requestCount))
		}
	})

	t.Run("Missing TokenURL returns error", func(t *testing.T) {
		t.Parallel()
		tm := NewTokenManager(models.APIGConfig{}, nil)
		if _, err := tm.GetToken(context.Background()); err == nil {
			t.Fatal("expected error when TokenURL is empty")
		}
	})

	t.Run("Remote 500 returns error", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		tm := NewTokenManager(models.APIGConfig{TokenURL: srv.URL}, srv.Client())
		if _, err := tm.GetToken(context.Background()); err == nil {
			t.Fatal("expected error on 500 response")
		}
	})
}
