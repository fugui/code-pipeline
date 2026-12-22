package pipeline

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
)

type fakeMrExecRepo struct {
	mu          sync.Mutex
	deletedCnt  int64
	lastCutoff  time.Time
	deleteCalls atomic.Int32
	deleteErr   error
}

func (f *fakeMrExecRepo) CreateMrEvent(context.Context, *models.MrEvent) error { return nil }
func (f *fakeMrExecRepo) ListMrEventsPaginated(context.Context, repositories.MrEventListFilter) ([]models.MrEvent, int64, error) {
	return nil, 0, nil
}
func (f *fakeMrExecRepo) FindMrEventByID(context.Context, uint) (*models.MrEvent, error) {
	return nil, repositories.ErrNotFound
}
func (f *fakeMrExecRepo) DeleteMrEventsBefore(_ context.Context, cutoff time.Time) (int64, error) {
	f.deleteCalls.Add(1)
	f.mu.Lock()
	f.lastCutoff = cutoff
	cnt := f.deletedCnt
	err := f.deleteErr
	f.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return cnt, nil
}
func (f *fakeMrExecRepo) FindExecutionReportByTaskID(context.Context, string) (*models.ExecutionReport, error) {
	return nil, repositories.ErrNotFound
}
func (f *fakeMrExecRepo) FindExecutionReportByID(context.Context, uint) (*models.ExecutionReport, error) {
	return nil, repositories.ErrNotFound
}
func (f *fakeMrExecRepo) CreateExecutionReport(context.Context, *models.ExecutionReport) error {
	return nil
}
func (f *fakeMrExecRepo) UpdateExecutionReportFields(context.Context, uint, map[string]interface{}) error {
	return nil
}
func (f *fakeMrExecRepo) GetExecutionDashboardData(context.Context) (repositories.ExecutionDashboardData, error) {
	return repositories.ExecutionDashboardData{}, nil
}

func TestMRService_IgnoredNonMRWebhookLogAggregation(t *testing.T) {
	svc := NewMRService(nil)
	svc.ignoredLogInterval = 25 * time.Millisecond

	var (
		mu   sync.Mutex
		logs []string
	)
	svc.logf = func(format string, args ...interface{}) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}

	ctx := context.Background()
	for i := 0; i < 15; i++ {
		res, err := svc.HandleWebhook(ctx, []byte(`{"object_kind":"push"}`), "")
		if err != nil {
			t.Fatalf("HandleWebhook push failed: %v", err)
		}
		if !res.Ignored {
			t.Fatalf("expected push webhook to be ignored")
		}
	}
	for i := 0; i < 5; i++ {
		res, err := svc.HandleWebhook(ctx, []byte(`{"object_kind":"tag_push"}`), "")
		if err != nil {
			t.Fatalf("HandleWebhook tag_push failed: %v", err)
		}
		if !res.Ignored {
			t.Fatalf("expected tag_push webhook to be ignored")
		}
	}

	mu.Lock()
	countBeforeWindow := len(logs)
	mu.Unlock()
	if countBeforeWindow != 1 {
		t.Fatalf("expected exactly 1 initial ignored webhook log within aggregation window, got %d: %v", countBeforeWindow, logs)
	}

	time.Sleep(35 * time.Millisecond)

	res, err := svc.HandleWebhook(ctx, []byte(`{"object_kind":"push"}`), "")
	if err != nil {
		t.Fatalf("HandleWebhook after window failed: %v", err)
	}
	if !res.Ignored {
		t.Fatalf("expected ignored=true")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(logs) != 2 {
		t.Fatalf("expected 2 total logs (initial + 1 summary), got %d: %v", len(logs), logs)
	}
	summary := logs[1]
	// 首次立即输出不计入后续窗口，后续 14 个 push + 5 个 tag_push + 窗口到期触发的 1 个 push = 20 条 (push=15, tag_push=5)
	if !strings.Contains(summary, "Ignored 20 non-MR events") || !strings.Contains(summary, "push=15") || !strings.Contains(summary, "tag_push=5") {
		t.Fatalf("unexpected aggregated summary log: %s", summary)
	}
}

func TestMRService_ClearMrEvents(t *testing.T) {
	repo := &fakeMrExecRepo{deletedCnt: 7}
	svc := NewMRService(repo)

	for _, badDays := range []int{0, -1, -30} {
		_, err := svc.ClearMrEvents(context.Background(), badDays)
		var se *svcerr.ServiceError
		if !errors.As(err, &se) || se.StatusCode != http.StatusBadRequest {
			t.Fatalf("days=%d expected 400 ServiceError, got %v", badDays, err)
		}
	}
	if repo.deleteCalls.Load() != 0 {
		t.Fatalf("expected 0 repo calls on invalid days, got %d", repo.deleteCalls.Load())
	}

	before := time.Now().AddDate(0, 0, -15)
	deleted, err := svc.ClearMrEvents(context.Background(), 15)
	after := time.Now().AddDate(0, 0, -15)
	if err != nil {
		t.Fatalf("ClearMrEvents(15) failed: %v", err)
	}
	if deleted != 7 {
		t.Fatalf("expected deleted=7, got %d", deleted)
	}
	repo.mu.Lock()
	cutoff := repo.lastCutoff
	repo.mu.Unlock()
	if cutoff.Before(before.Add(-time.Second)) || cutoff.After(after.Add(time.Second)) {
		t.Fatalf("unexpected cutoff %v, expected around 15 days ago (%v..%v)", cutoff, before, after)
	}
}

func TestMRService_CleanupExpiredMrEvents(t *testing.T) {
	t.Run("defaults to 15 days", func(t *testing.T) {
		repo := &fakeMrExecRepo{deletedCnt: 3}
		svc := NewMRService(repo)
		deleted, days, err := svc.CleanupExpiredMrEvents(context.Background())
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if deleted != 3 || days != 15 {
			t.Fatalf("expected deleted=3 days=15, got deleted=%d days=%d", deleted, days)
		}
	})

	t.Run("disabled when retention is negative", func(t *testing.T) {
		repo := &fakeMrExecRepo{deletedCnt: 3}
		svc := NewMRService(repo)
		cfg := &models.Config{}
		cfg.Governance.MrEventRetentionDays = -1
		svc.SetConfig(cfg)
		deleted, days, err := svc.CleanupExpiredMrEvents(context.Background())
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if deleted != 0 || days != 0 || repo.deleteCalls.Load() != 0 {
			t.Fatalf("expected skipped cleanup, got deleted=%d days=%d calls=%d", deleted, days, repo.deleteCalls.Load())
		}
	})

	t.Run("skipped when locker not acquired", func(t *testing.T) {
		repo := &fakeMrExecRepo{deletedCnt: 3}
		svc := NewMRService(repo)
		svc.SetCycleLocker(func(context.Context) (func(), bool, error) {
			return nil, false, nil
		})
		deleted, days, err := svc.CleanupExpiredMrEvents(context.Background())
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if deleted != 0 || days != 15 || repo.deleteCalls.Load() != 0 {
			t.Fatalf("expected skipped cleanup when lock not acquired, got deleted=%d days=%d calls=%d", deleted, days, repo.deleteCalls.Load())
		}
	})
}

func TestMRService_BackgroundCleanupLifecycle(t *testing.T) {
	repo := &fakeMrExecRepo{deletedCnt: 2}
	svc := NewMRService(repo)
	svc.SetCleanupInterval(20 * time.Millisecond)

	var mu sync.Mutex
	var logs []string
	svc.logf = func(format string, args ...interface{}) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc.StartBackground(ctx)
	svc.StartBackground(ctx) // 幂等调用

	deadline := time.Now().Add(500 * time.Millisecond)
	for repo.deleteCalls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	svc.Stop()
	svc.Stop() // 幂等调用
	svc.Wait()

	if repo.deleteCalls.Load() < 2 {
		t.Fatalf("expected background loop to execute at least twice, got %d", repo.deleteCalls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(logs) == 0 || !strings.Contains(logs[0], "自动清理 15 天前的 MR 实时事件") {
		t.Fatalf("expected retention cleanup log, got %v", logs)
	}
}
