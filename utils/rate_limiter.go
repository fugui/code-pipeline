package utils

import (
	"context"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultHourBackgroundReserveRatio = 0.15
	defaultRateLimitCooldown          = 30 * time.Second
	maxRateLimitCooldown              = 5 * time.Minute
	tokenEpsilon                      = 1e-9
)

// RateLimitPriority 表示请求在共享限流器中的调度优先级。
type RateLimitPriority int

const (
	// RateLimitPriorityInteractive 表示人工交互请求（默认优先级，可动用预留突发额度并优先放行）。
	RateLimitPriorityInteractive RateLimitPriority = iota
	// RateLimitPriorityBackground 表示批量后台巡检/同步请求（触及预留水位时主动减速让行）。
	RateLimitPriorityBackground
)

type rateLimitPriorityCtxKey struct{}

// WithRateLimitPriority 返回附带指定限流优先级的子上下文。
func WithRateLimitPriority(ctx context.Context, priority RateLimitPriority) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, rateLimitPriorityCtxKey{}, priority)
}

// RateLimitPriorityFromContext 从上下文读取限流优先级，未设置或为 nil 时默认返回交互优先级。
func RateLimitPriorityFromContext(ctx context.Context) RateLimitPriority {
	if ctx == nil {
		return RateLimitPriorityInteractive
	}
	if p, ok := ctx.Value(rateLimitPriorityCtxKey{}).(RateLimitPriority); ok {
		return p
	}
	return RateLimitPriorityInteractive
}

// ParseRetryAfter 从 HTTP 响应头解析 Retry-After（支持正整数秒或 HTTP-date），无效或已过期时返回 0。
func ParseRetryAfter(headers http.Header, now time.Time) time.Duration {
	if len(headers) == 0 {
		return 0
	}
	raw := strings.TrimSpace(headers.Get("Retry-After"))
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		if now.IsZero() {
			now = time.Now()
		}
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// RateLimiterOptions 配置分钟+小时双层令牌桶与冷却参数。
type RateLimiterOptions struct {
	PerMinute              int
	MinuteBurst            int
	PerHour                int
	HourBurst              int
	HourInitialTokens      *float64
	BackgroundReserveRatio float64
	DefaultCooldown        time.Duration
	MaxCooldown            time.Duration
}

// RateLimiter 基于纯标准库实现分钟+小时双层平滑控速、前后台优先级隔离与 429 全局冷却的并发安全令牌桶限流器。
type RateLimiter struct {
	perMinute  int
	perHour    int
	hourBurstN int

	minuteBurst      float64
	minuteRatePerSec float64

	hourBurst               float64
	hourRefillPerHour       float64
	hourRatePerSec          float64
	backgroundReserveTokens float64

	defaultCooldown time.Duration
	maxCooldown     time.Duration

	mu                 sync.Mutex
	minuteTokens       float64
	hourTokens         float64
	last               time.Time
	cooldownUntil      time.Time
	interactiveWaiters int
}

// resolveHourBucketParams 将 PerHour 拆分为小时突发容量与稳态补充速率，确保 burst + refill == perHour。
func resolveHourBucketParams(perMinute, perHour, hourBurst int) (burst int, refillPerHour float64) {
	if perHour <= 0 {
		return 0, 0
	}
	if perHour == 1 {
		return 1, 1
	}
	if hourBurst <= 0 {
		burst = perHour / 8
		if perMinute > 0 && burst > perMinute*2 {
			burst = perMinute * 2
		}
		if burst < 1 {
			burst = 1
		}
		if burst >= perHour {
			burst = perHour - 1
		}
	} else {
		burst = hourBurst
		if burst >= perHour {
			burst = perHour - 1
		}
	}
	refillPerHour = float64(perHour - burst)
	return burst, refillPerHour
}

// EffectiveSustainedRatePerMinute 返回已启用桶的最小稳态每分钟速率；全部关闭时返回 0。
func EffectiveSustainedRatePerMinute(opts RateLimiterOptions) float64 {
	var minRate float64
	if opts.PerMinute > 0 {
		minRate = float64(opts.PerMinute)
	}
	if opts.PerHour > 0 {
		_, refillPerHour := resolveHourBucketParams(opts.PerMinute, opts.PerHour, opts.HourBurst)
		hourPerMin := refillPerHour / 60.0
		if hourPerMin > 0 && (minRate == 0 || hourPerMin < minRate) {
			minRate = hourPerMin
		}
	}
	return minRate
}

// NewRateLimiter 根据选项构造双层令牌桶限流器；当 PerMinute <= 0 且 PerHour <= 0 时返回 nil（表示不限流）。
func NewRateLimiter(opts RateLimiterOptions) *RateLimiter {
	if opts.PerMinute <= 0 && opts.PerHour <= 0 {
		return nil
	}

	minuteBurst := opts.MinuteBurst
	if minuteBurst <= 0 {
		minuteBurst = 1
	}

	defaultCooldown := opts.DefaultCooldown
	if defaultCooldown <= 0 {
		defaultCooldown = defaultRateLimitCooldown
	}
	maxCooldown := opts.MaxCooldown
	if maxCooldown <= 0 {
		maxCooldown = maxRateLimitCooldown
	}
	if defaultCooldown > maxCooldown {
		defaultCooldown = maxCooldown
	}

	lim := &RateLimiter{
		perMinute:       opts.PerMinute,
		perHour:         opts.PerHour,
		defaultCooldown: defaultCooldown,
		maxCooldown:     maxCooldown,
	}

	if opts.PerMinute > 0 {
		lim.minuteBurst = float64(minuteBurst)
		lim.minuteRatePerSec = float64(opts.PerMinute) / 60.0
		lim.minuteTokens = float64(minuteBurst)
	}

	if opts.PerHour > 0 {
		hBurst, hRefill := resolveHourBucketParams(opts.PerMinute, opts.PerHour, opts.HourBurst)
		lim.hourBurstN = hBurst
		lim.hourBurst = float64(hBurst)
		lim.hourRefillPerHour = hRefill
		lim.hourRatePerSec = hRefill / 3600.0

		var initTokens float64
		if opts.HourInitialTokens != nil {
			initTokens = *opts.HourInitialTokens
		} else if opts.PerMinute > 0 {
			initTokens = math.Min(lim.hourBurst, float64(opts.PerMinute))
		} else {
			initTokens = math.Max(1, lim.hourBurst/2)
		}
		if initTokens < 1 {
			initTokens = 1
		}
		if initTokens > lim.hourBurst {
			initTokens = lim.hourBurst
		}
		lim.hourTokens = initTokens

		reserveRatio := defaultHourBackgroundReserveRatio
		if opts.BackgroundReserveRatio < 0 {
			reserveRatio = 0
		} else if opts.BackgroundReserveRatio > 0 {
			reserveRatio = opts.BackgroundReserveRatio
		}
		reserve := math.Floor(lim.hourBurst * reserveRatio)
		if maxReserve := math.Max(0, lim.hourBurst-1); reserve > maxReserve {
			reserve = maxReserve
		}
		lim.backgroundReserveTokens = reserve
	}

	return lim
}

// NewRateLimiterPerMinute 构造每分钟最多放行 perMinute 次请求的令牌桶限流器（不启用小时桶）。
// 当 perMinute <= 0 时返回 nil（表示不限流）；burst <= 0 时默认取 1 以实现平滑节流。
func NewRateLimiterPerMinute(perMinute int, burst int) *RateLimiter {
	return NewRateLimiter(RateLimiterOptions{
		PerMinute:   perMinute,
		MinuteBurst: burst,
	})
}

// PerMinute 返回配置的每分钟配额；限流器为 nil 或未启用分钟桶时返回 0。
func (l *RateLimiter) PerMinute() int {
	if l == nil || l.perMinute <= 0 {
		return 0
	}
	return l.perMinute
}

// PerHour 返回配置的每小时严格上限；限流器为 nil 或未启用小时桶时返回 0。
func (l *RateLimiter) PerHour() int {
	if l == nil || l.perHour <= 0 {
		return 0
	}
	return l.perHour
}

// HourBurst 返回解析后的小时突发容量；限流器为 nil 或未启用小时桶时返回 0。
func (l *RateLimiter) HourBurst() int {
	if l == nil || l.perHour <= 0 {
		return 0
	}
	return l.hourBurstN
}

// EffectiveSustainedPerMinute 返回当前限流器已启用桶的最小稳态每分钟速率；未启用任何限流时返回 0。
func (l *RateLimiter) EffectiveSustainedPerMinute() float64 {
	if l == nil {
		return 0
	}
	var minRate float64
	if l.perMinute > 0 {
		minRate = float64(l.perMinute)
	}
	if l.perHour > 0 {
		hourPerMin := l.hourRefillPerHour / 60.0
		if hourPerMin > 0 && (minRate == 0 || hourPerMin < minRate) {
			minRate = hourPerMin
		}
	}
	return minRate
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
	if elapsed <= 0 {
		return
	}
	if l.perMinute > 0 {
		l.minuteTokens += elapsed * l.minuteRatePerSec
		if l.minuteTokens > l.minuteBurst {
			l.minuteTokens = l.minuteBurst
		}
	}
	if l.perHour > 0 {
		l.hourTokens += elapsed * l.hourRatePerSec
		if l.hourTokens > l.hourBurst {
			l.hourTokens = l.hourBurst
		}
	}
	l.last = now
}

func durationForTokens(deficit, ratePerSec float64) time.Duration {
	if deficit <= 0 || ratePerSec <= 0 {
		return 0
	}
	return time.Duration(math.Ceil((deficit / ratePerSec) * float64(time.Second)))
}

func (l *RateLimiter) interactiveYieldDuration() time.Duration {
	if l.perMinute > 0 && l.minuteRatePerSec > 0 {
		d := time.Duration(math.Ceil(float64(time.Second) / l.minuteRatePerSec))
		if d < 10*time.Millisecond {
			return 10 * time.Millisecond
		}
		if d > 200*time.Millisecond {
			return 200 * time.Millisecond
		}
		return d
	}
	return 25 * time.Millisecond
}

// Wait 阻塞等待直到满足全局冷却、分钟与小时双层令牌配额或 ctx 被取消。
func (l *RateLimiter) Wait(ctx context.Context) error {
	if l == nil || (l.perMinute <= 0 && l.perHour <= 0) {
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

	priority := RateLimitPriorityFromContext(ctx)
	if priority == RateLimitPriorityInteractive {
		l.mu.Lock()
		l.interactiveWaiters++
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			if l.interactiveWaiters > 0 {
				l.interactiveWaiters--
			}
			l.mu.Unlock()
		}()
	}

	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		l.mu.Lock()
		now := time.Now()
		l.advanceLocked(now)

		var waitDur time.Duration
		if now.Before(l.cooldownUntil) {
			if d := l.cooldownUntil.Sub(now); d > waitDur {
				waitDur = d
			}
		}
		if l.perMinute > 0 && l.minuteTokens+tokenEpsilon < 1.0 {
			if d := durationForTokens(1.0-l.minuteTokens, l.minuteRatePerSec); d > waitDur {
				waitDur = d
			}
		}
		if l.perHour > 0 {
			needed := 1.0
			if priority == RateLimitPriorityBackground {
				needed = 1.0 + l.backgroundReserveTokens
			}
			if l.hourTokens+tokenEpsilon < needed {
				if d := durationForTokens(needed-l.hourTokens, l.hourRatePerSec); d > waitDur {
					waitDur = d
				}
			}
		}
		if waitDur <= 0 && priority == RateLimitPriorityBackground && l.interactiveWaiters > 0 {
			waitDur = l.interactiveYieldDuration()
		}

		if waitDur <= 0 {
			if l.perMinute > 0 {
				l.minuteTokens = math.Max(0, l.minuteTokens-1.0)
			}
			if l.perHour > 0 {
				l.hourTokens = math.Max(0, l.hourTokens-1.0)
			}
			l.mu.Unlock()
			return nil
		}
		l.mu.Unlock()

		timer := time.NewTimer(waitDur)
		if ctx == nil {
			<-timer.C
			timer.Stop()
			continue
		}

		select {
		case <-timer.C:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

// NotifyRateLimited 在远端返回 429 时触发全局冷却并清空当前突发余量，返回实际生效的剩余冷却时长。
func (l *RateLimiter) NotifyRateLimited(retryAfter time.Duration) time.Duration {
	if l == nil {
		return 0
	}
	if retryAfter <= 0 {
		retryAfter = l.defaultCooldown
	}
	if l.maxCooldown > 0 && retryAfter > l.maxCooldown {
		retryAfter = l.maxCooldown
	}

	l.mu.Lock()
	now := time.Now()
	l.advanceLocked(now)
	if l.perMinute > 0 {
		l.minuteTokens = 0
	}
	if l.perHour > 0 {
		l.hourTokens = 0
	}
	until := now.Add(retryAfter)
	if until.After(l.cooldownUntil) {
		l.cooldownUntil = until
		log.Printf("[RateLimiter] 远端触发 429 限流，进入全局冷却 %s（解封时间: %s）", retryAfter.Round(time.Millisecond), until.Format(time.RFC3339))
	}
	remaining := l.cooldownUntil.Sub(now)
	l.mu.Unlock()
	if remaining < 0 {
		return 0
	}
	return remaining
}

// WaitCooldown 等待当前全局 429 冷却窗口结束；无冷却时立即返回 nil，可被 ctx 取消。
func (l *RateLimiter) WaitCooldown(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if l == nil {
		return nil
	}

	for {
		l.mu.Lock()
		now := time.Now()
		var waitDur time.Duration
		if now.Before(l.cooldownUntil) {
			waitDur = l.cooldownUntil.Sub(now)
		}
		l.mu.Unlock()

		if waitDur <= 0 {
			return nil
		}

		timer := time.NewTimer(waitDur)
		if ctx == nil {
			<-timer.C
			timer.Stop()
			continue
		}

		select {
		case <-timer.C:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}
