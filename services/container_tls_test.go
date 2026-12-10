package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/services/clients/bench"
	"code-pipeline/services/clients/star"
)

func TestNewContainer_DefaultClientSkipTLSVerify(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"pageVO":{"totalRows":0,"curPage":1,"pageSize":50,"totalPages":1},"result":[]}}`))
	}))
	defer srv.Close()

	cfg := &models.Config{
		StarSmartSheet: models.StarSmartSheetConfig{
			QueryURL: srv.URL + "/query/{PAGE_SIZE}/{PAGE_NUMBER}",
		},
	}

	container := NewContainer(nil, cfg, nil)
	resp, err := container.StarClient.QueryCommitterList(context.Background(), 1, 50, nil)
	if err != nil {
		t.Fatalf("expected container default HTTP client to skip TLS verification, got: %v", err)
	}
	if resp == nil || resp.Code != 0 {
		t.Fatalf("unexpected StarQueryResponse: %#v", resp)
	}
	var _ *star.StarQueryResponse = resp
}

func TestNewBenchSyncClient_NilClientSkipTLSVerify(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"project_id":"101","bench_repo_id":11,"action":"created"}]}`))
	}))
	defer srv.Close()

	client := bench.NewBenchSyncClient(
		models.BenchSyncConfig{
			BaseURL:    srv.URL,
			Timeout:    5 * time.Second,
			RetryCount: 0,
		},
		models.AuthConfig{
			JWTSecret:    "unit-test-jwt-secret-123456",
			SystemUserID: 1,
		},
		nil,
		nil,
	)

	results, err := client.SyncManagedReposToBench(context.Background(), []models.ManagedRepository{
		{
			ID:          101,
			Name:        "tls-repo",
			SSHURL:      "git@example.com:group/tls-repo.git",
			SyncToBench: true,
		},
	}, "")
	if err != nil {
		t.Fatalf("expected BenchSync fallback client to skip TLS verification, got: %v", err)
	}
	if len(results) != 1 || results[0].Action != "created" {
		t.Fatalf("unexpected bench sync results: %#v", results)
	}
}
