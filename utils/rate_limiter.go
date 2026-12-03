package utils

import (
	"context"
	"math"
	"sync"
	"time"
)

// RateLimiter 基于纯标准库实现按每分钟配额平滑控速的并发安全令牌桶限流器。
type RateLimiter struct {
	perMinute  int
	burst      float64
	ratePerSec float64

	mu     sync.Mutex
	tokens float64
	last   time.Time
}

// NewRateLimiterPerMinute 构造每分钟最多放行 perMinute 次请求的令牌桶限流器。
// 当 perMinute <= 0 时返回 nil（表示不限流）；burst <= 0 时默认取 1 以实现平滑节流。
func NewRateLimiterPerMinute(perMinute int, burst int) *RateLimiter {
	if perMinute <= 0 {
		return nil
	}
	if burst <= 0 {
		burst = 1
	}
	return &RateLimiter{
		perMinute:  perMinute,
		burst:      float64(burst),
		ratePerSec: float64(perMinute) / 60.0,
		tokens:     float64(burst),
	}
}

// PerMinute 返回配置的每分钟配额；限流器为 nil 时返回 0。
func (l *RateLimiter) PerMinute() int {
	if l == nil {
		return 0
	}
	return l.perMinute
}

func (l *RateLimiter) advanceLocked(now time.Time) {
	if l.last.IsZero() {
		l.last = now
		return
	}
	if now.Before(l.last) {
		return
	}
	elapsed := now.Sub(l.last).Seconds()
	if elapsed > 0 {
		l.tokens += elapsed * l.ratePerSec
		if l.tokens > l.burst {
			l.tokens = l.burst
		}
		l.last = now
	}
}

// Wait 阻塞等待直到获取一个调用令牌或 ctx 被取消。
func (l *RateLimiter) Wait(ctx context.Context) error {
	if l == nil || l.perMinute <= 0 {
		if ctx != nil {
			return ctx.Err()
		}
		return nil
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	l.mu.Lock()
	l.advanceLocked(time.Now())
	l.tokens -= 1
	var waitDur time.Duration
	if l.tokens < 0 {
		waitDur = time.Duration(math.Ceil((-l.tokens / l.ratePerSec) * float64(time.Second)))
	}
	l.mu.Unlock()

	if waitDur <= 0 {
		return nil
	}

	timer := time.NewTimer(waitDur)
	defer timer.Stop()

	if ctx == nil {
		<-timer.C
		return nil
	}

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		l.mu.Lock()
		l.advanceLocked(time.Now())
		l.tokens += 1
		if l.tokens > l.burst {
			l.tokens = l.burst
		}
		l.mu.Unlock()
		return ctx.Err()
	}
}
