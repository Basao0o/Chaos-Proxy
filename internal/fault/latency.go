package fault

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
)

// ApplyLatency computes target delay (including symmetric random jitter) and blocks until
// either the timer expires or ctx is canceled.
func ApplyLatency(ctx context.Context, cfg *config.LatencyFault, randFloat func() float64) (time.Duration, error) {
	d := ComputeDelay(cfg, randFloat)
	if d <= 0 {
		return 0, nil
	}
	return SleepContext(ctx, d)
}

// ComputeDelay calculates delay + uniform jitter in [-jitter, +jitter], clamped to >= 0.
func ComputeDelay(cfg *config.LatencyFault, randFloat func() float64) time.Duration {
	if cfg == nil {
		return 0
	}
	delay := cfg.Delay
	if cfg.Jitter > 0 {
		if randFloat == nil {
			randFloat = rand.Float64
		}
		// Map [0.0, 1.0) -> [-1.0, +1.0)
		offset := (randFloat()*2.0 - 1.0) * float64(cfg.Jitter)
		delay += time.Duration(offset)
	}
	if delay < 0 {
		return 0
	}
	return delay
}

// SleepContext pauses execution for d while respecting context cancellation without leaking timers.
func SleepContext(ctx context.Context, d time.Duration) (time.Duration, error) {
	start := time.Now()
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-timer.C:
		return time.Since(start), nil
	case <-ctx.Done():
		return time.Since(start), ctx.Err()
	}
}
