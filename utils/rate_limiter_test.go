package utils

import (
	"context"
	"errors"
	"net/http"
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

func TestRateLimiter_DualBucketAndEffectiveRate(t *testing.T) {
	t.Parallel()

	// 默认 300/min + 4800/h：burst=600, refill=4200/h => 稳态 70/min
	effDefault := EffectiveSustainedRatePerMinute(RateLimiterOptions{
		PerMinute: 300,
		PerHour:   4800,
	})
	if effDefault != 70 {
		t.Fatalf("expected EffectiveSustainedRatePerMinute(300/min, 4800/h) = 70, got %v", effDefault)
	}

	// 单开分钟桶
	if got := EffectiveSustainedRatePerMinute(RateLimiterOptions{PerMinute: 120}); got != 120 {
		t.Fatalf("expected minute-only rate = 120, got %v", got)
	}

	// 单开小时桶：perHour=600, burst=100 => refill=500/h
	if got := EffectiveSustainedRatePerMinute(RateLimiterOptions{PerHour: 600, HourBurst: 100}); got != 500.0/60.0 {
		t.Fatalf("expected hour-only rate = 500/60, got %v", got)
	}

	// 双关返回 0
	if got := EffectiveSustainedRatePerMinute(RateLimiterOptions{PerMinute: -1, PerHour: -1}); got != 0 {
		t.Fatalf("expected disabled rate = 0, got %v", got)
	}

	// HourBurst >= PerHour 应夹紧到 PerHour-1，保证 burst + refill == PerHour
	clamped := NewRateLimiter(RateLimiterOptions{PerHour: 10, HourBurst: 99})
	if clamped.HourBurst() != 9 || clamped.PerHour() != 10 {
		t.Fatalf("expected clamped HourBurst=9, PerHour=10, got burst=%d perHour=%d", clamped.HourBurst(), clamped.PerHour())
	}

	// 突发池耗尽后平滑降速到小时稳态速率：
	// perHour=36200, hourBurst=200 => refill=36000/h = 10 req/s (每 100ms 1 个)，初始设 2 个令牌
	initTwo := 2.0
	lim := NewRateLimiter(RateLimiterOptions{
		PerMinute:         6000, // 100/s，不构成瓶颈
		PerHour:           36200,
		HourBurst:         200,
		HourInitialTokens: &initTwo,
	})
	// 前 2 次直接消耗初始小时突发令牌，应几乎无阻塞；第 3 次需等待 ~100ms
	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := lim.Wait(context.Background()); err != nil {
			t.Fatalf("Wait %d failed: %v", i, err)
		}
	}
	if elapsed := time.Since(start); elapsed < 80*time.Millisecond {
		t.Fatalf("expected 3rd call after burst exhaustion to wait >= 80ms, took %s", elapsed)
	}
}

func TestRateLimiter_InteractivePriorityAndReserveFloor(t *testing.T) {
	t.Parallel()

	// HourBurst=1 时 backgroundReserveTokens 必须夹紧为 0，不能导致后台任务死锁
	initOne := 1.0
	smallLim := NewRateLimiter(RateLimiterOptions{
		PerHour:           60,
		HourBurst:         1,
		HourInitialTokens: &initOne,
	})
	ctxShort, cancelShort := context.WithTimeout(WithRateLimitPriority(context.Background(), RateLimitPriorityBackground), 500*time.Millisecond)
	defer cancelShort()
	if err := smallLim.Wait(ctxShort); err != nil {
		t.Fatalf("background Wait with HourBurst=1 should not deadlock, got %v", err)
	}

	// 预留水位验证：HourBurst=20, ReserveRatio=0.25 => reserve=5；初始给 5 个令牌
	// 此时处于预留水位内：交互请求立刻放行，后台请求必须等待令牌回升到 6（>5）
	initFive := 5.0
	lim := NewRateLimiter(RateLimiterOptions{
		PerHour:                36000 + 20, // refill=36000/h = 10/s (100ms/token)
		HourBurst:              20,
		HourInitialTokens:      &initFive,
		BackgroundReserveRatio: 0.25,
	})

	bgCtx, bgCancel := context.WithTimeout(WithRateLimitPriority(context.Background(), RateLimitPriorityBackground), 40*time.Millisecond)
	defer bgCancel()
	if err := lim.Wait(bgCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected background Wait at reserve floor to block and time out, got %v", err)
	}

	// 同一时刻交互请求应立即放行（消费预留水位）
	interStart := time.Now()
	if err := lim.Wait(context.Background()); err != nil {
		t.Fatalf("interactive Wait failed: %v", err)
	}
	if elapsed := time.Since(interStart); elapsed >= 30*time.Millisecond {
		t.Fatalf("expected interactive Wait to pass immediately from reserve, took %s", elapsed)
	}
}

func TestRateLimiter_CooldownAndParseRetryAfter(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC)
	if d := ParseRetryAfter(http.Header{"Retry-After": []string{"45"}}, now); d != 45*time.Second {
		t.Fatalf("expected 45s from numeric Retry-After, got %s", d)
	}
	future := now.Add(20 * time.Second).UTC().Format(http.TimeFormat)
	if d := ParseRetryAfter(http.Header{"Retry-After": []string{future}}, now); d != 20*time.Second {
		t.Fatalf("expected 20s from HTTP-date Retry-After, got %s", d)
	}
	past := now.Add(-10 * time.Second).UTC().Format(http.TimeFormat)
	if d := ParseRetryAfter(http.Header{"Retry-After": []string{past}}, now); d != 0 {
		t.Fatalf("expected 0 from past HTTP-date, got %s", d)
	}
	if d := ParseRetryAfter(http.Header{"Retry-After": []string{"invalid"}}, now); d != 0 {
		t.Fatalf("expected 0 from invalid Retry-After, got %s", d)
	}

	lim := NewRateLimiter(RateLimiterOptions{
		PerMinute:       6000,
		DefaultCooldown: 80 * time.Millisecond,
		MaxCooldown:     150 * time.Millisecond,
	})
	// 超过 MaxCooldown 应被夹紧
	rem := lim.NotifyRateLimited(10 * time.Second)
	if rem > 150*time.Millisecond || rem <= 0 {
		t.Fatalf("expected clamped cooldown in (0, 150ms], got %s", rem)
	}

	// 触发默认冷却并验证 WaitCooldown 与 Wait 均受冷却阻塞、结束后放行
	lim2 := NewRateLimiter(RateLimiterOptions{
		PerMinute:       6000,
		DefaultCooldown: 70 * time.Millisecond,
		MaxCooldown:     200 * time.Millisecond,
	})
	lim2.NotifyRateLimited(0)

	start := time.Now()
	if err := lim2.WaitCooldown(context.Background()); err != nil {
		t.Fatalf("WaitCooldown failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 55*time.Millisecond {
		t.Fatalf("expected WaitCooldown to wait >= 55ms, took %s", elapsed)
	}

	// 取消冷却等待
	lim2.NotifyRateLimited(200 * time.Millisecond)
	cancelCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := lim2.Wait(cancelCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected Wait during cooldown to return DeadlineExceeded, got %v", err)
	}
}
