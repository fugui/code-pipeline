package pipeline

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMRService_IgnoredNonMRWebhookLogAggregation(t *testing.T) {
	svc := NewMRService(nil, nil, nil)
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
