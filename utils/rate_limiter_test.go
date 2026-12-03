package utils

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestRateLimiter_NilAndDisabled(t *testing.T) {
	t.Parallel()

	if lim := NewRateLimiterPerMinute(0, 1); lim != nil {
		t.Fatalf("expected nil limiter for perMinute=0, got %+v", lim)
	}
	if lim := NewRateLimiterPerMinute(-1, 1); lim != nil {
		t.Fatalf("expected nil limiter for perMinute=-1, got %+v", lim)
	}

	var nilLim *RateLimiter
	if nilLim.PerMinute() != 0 {
		t.Fatalf("expected PerMinute=0 on nil limiter, got %d", nilLim.PerMinute())
	}
	if err := nilLim.Wait(context.Background()); err != nil {
		t.Fatalf("expected nil Wait to succeed, got %v", err)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := nilLim.Wait(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on nil limiter with canceled ctx, got %v", err)
	}
}

func TestRateLimiter_EnforcesPerMinuteRate(t *testing.T) {
	t.Parallel()

	// 6000/min = 100 req/s => 每 10ms 放行 1 个令牌；burst=1 时 6 次请求至少需要 5 个间隔（~50ms）
	lim := NewRateLimiterPerMinute(6000, 1)
	if lim == nil || lim.PerMinute() != 6000 {
		t.Fatalf("unexpected limiter: %+v", lim)
	}

	const calls = 6
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	start := time.Now()
	for i := 0; i < calls; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := lim.Wait(context.Background()); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)

	if len(errs) > 0 {
		t.Fatalf("unexpected Wait errors: %v", errs)
	}
	if elapsed < 45*time.Millisecond {
		t.Fatalf("expected 6 calls at 6000/min (burst=1) to take >= 45ms, took %s", elapsed)
	}
}

func TestRateLimiter_ContextCancelRefundsToken(t *testing.T) {
	t.Parallel()

	// 60/min = 1 req/s
	lim := NewRateLimiterPerMinute(60, 1)

	// 第 1 次使用初始令牌立即放行
	if err := lim.Wait(context.Background()); err != nil {
		t.Fatalf("first Wait failed: %v", err)
	}

	// 第 2 次短超时取消，应返回 DeadlineExceeded 并归还预扣令牌
	ctxShort, cancelShort := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancelShort()
	if err := lim.Wait(ctxShort); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}

	// 第 3 次等待不应多等一个完整周期（总耗时应在 1.4s 以内）
	start := time.Now()
	ctxThird, cancelThird := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancelThird()
	if err := lim.Wait(ctxThird); err != nil {
		t.Fatalf("third Wait failed (token may not have been refunded): %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 1400*time.Millisecond {
		t.Fatalf("expected third Wait to finish within 1.4s after token refund, took %s", elapsed)
	}
}
