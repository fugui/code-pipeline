package repo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services/clients/codehub"
)

func TestGormBranchAuditor_SkipsHiddenReposAndPersistsAuthorEmail(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "branch_audit_hidden_email")

	db.Create(&models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"})
	db.Create(&models.ManagedRepository{ID: 201, ManagedGroupID: 1, Name: "visible-repo", IsActive: true, IsArchived: false, IsHidden: false})
	db.Create(&models.ManagedRepository{ID: 202, ManagedGroupID: 1, Name: "hidden-repo", IsActive: true, IsArchived: false, IsHidden: true})
	// 显式确保 IsHidden=true（规避 GORM bool default 问题）
	db.Model(&models.ManagedRepository{}).Where("id = ?", 202).Update("is_hidden", true)

	var mu sync.Mutex
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requested = append(requested, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/projects/201":
			_, _ = w.Write([]byte(`{"id":201,"branch_count":1}`))
		case "/projects/201/repository/branches":
			_, _ = w.Write([]byte(`[{"name":"feat/old","merged":false,"protected":false,"commit":{"id":"h1","committed_date":"2026-10-01T00:00:00Z","author_name":"Bob","author_email":"bob@example.com"}}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	ch := codehub.NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL, RateLimitPerMinute: -1, RateLimitPerHour: -1}, server.Client())
	auditor := NewBranchAuditor(db, ch)
	auditor.AuditAllReposBranches(context.Background())

	mu.Lock()
	defer mu.Unlock()
	for _, p := range requested {
		if p == "/projects/202" || p == "/projects/202/repository/branches" {
			t.Fatalf("expected hidden repo 202 to be skipped, but requested %q", p)
		}
	}

	var mon models.ManagedBranchMonitor
	if err := db.Where("managed_repository_id = ? AND branch_name = ?", 201, "feat/old").First(&mon).Error; err != nil {
		t.Fatalf("expected branch monitor created: %v", err)
	}
	if mon.LastAuthorEmail != "bob@example.com" || mon.LastAuthor != "Bob" || mon.Status != "unmerged_stale" {
		t.Fatalf("unexpected branch monitor: %+v", mon)
	}
	if mon.UpdatedAt.Before(time.Now().Add(-1 * time.Minute)) {
		t.Fatalf("expected updated_at refreshed, got %v", mon.UpdatedAt)
	}
}
