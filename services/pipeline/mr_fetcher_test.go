package pipeline

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/services/clients/codehub"
)

type mockBoundedMRFetcher struct {
	delay       time.Duration
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
}

func (m *mockBoundedMRFetcher) GetMrListFromGitRemote(ctx context.Context, projectID, repoName string, contextHeaders map[string]string) ([]codehub.GitMr, error) {
	cur := m.inFlight.Add(1)
	for {
		prev := m.maxInFlight.Load()
		if cur <= prev || m.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer m.inFlight.Add(-1)

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(m.delay):
	}

	return []codehub.GitMr{
		{
			ID:        1,
			Title:     fmt.Sprintf("MR-%s", projectID),
			UpdatedAt: fmt.Sprintf("2026-12-01T10:00:%02sZ", projectID),
		},
	}, nil
}

func TestFetchReposMRsConcurrently_BoundedSemaphore(t *testing.T) {
	t.Parallel()

	repos := make([]models.Repository, 0, 30)
	for i := 1; i <= 30; i++ {
		repos = append(repos, models.Repository{
			Name:      fmt.Sprintf("repo-%02d", i),
			ProjectID: fmt.Sprintf("%02d", i),
		})
	}

	fetcher := &mockBoundedMRFetcher{delay: 15 * time.Millisecond}
	got := FetchReposMRsConcurrently(context.Background(), repos, nil, fetcher, DefaultMRMaxConcurrency)

	if len(got) != 30 {
		t.Fatalf("expected 30 MRs, got %d", len(got))
	}

	peak := fetcher.maxInFlight.Load()
	if peak > DefaultMRMaxConcurrency {
		t.Fatalf("expected maxInFlight <= %d, got %d", DefaultMRMaxConcurrency, peak)
	}
	if peak <= 1 {
		t.Fatalf("expected concurrent execution with maxInFlight > 1, got %d", peak)
	}

	for i := 1; i < len(got); i++ {
		if got[i-1].UpdatedAt < got[i].UpdatedAt {
			t.Fatalf("expected descending UpdatedAt order, got %s before %s at index %d", got[i-1].UpdatedAt, got[i].UpdatedAt, i)
		}
	}
}
