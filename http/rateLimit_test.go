package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/viper"
)

func TestNewRateLimiterValidation(t *testing.T) {
	if _, err := NewRateLimiter(WithQPS(0)); err == nil {
		t.Fatal("expected error for zero QPS")
	}
	if _, err := NewRateLimiter(WithBurst(0)); err == nil {
		t.Fatal("expected error for zero Burst")
	}
	rl, err := NewRateLimiter()
	if err != nil {
		t.Fatalf("default NewRateLimiter error: %v", err)
	}
	if !rl.Allow() {
		t.Fatal("first Allow() with default burst=1 should succeed")
	}
	if rl.Allow() {
		t.Fatal("second immediate Allow() with burst=1 should fail")
	}
}

func TestRateLimiterAllowRefillsOverTime(t *testing.T) {
	now := time.Unix(1000, 0)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	rl, err := NewRateLimiter(WithQPS(2), WithBurst(2), withLimiterClock(clock))
	if err != nil {
		t.Fatalf("NewRateLimiter error: %v", err)
	}
	if !rl.Allow() || !rl.Allow() {
		t.Fatal("expected burst of 2 to succeed")
	}
	if rl.Allow() {
		t.Fatal("expected 3rd Allow() to be rejected")
	}

	advance(500 * time.Millisecond)
	if !rl.Allow() {
		t.Fatal("expected 1 token refilled after 500ms at 2 QPS")
	}
	if rl.Allow() {
		t.Fatal("expected no extra token left")
	}
}

func TestRateLimitMiddlewareIsolatesPerHostAndSupportsOverrides(t *testing.T) {
	base := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	})

	var waitErrCount int
	rt := Chain(base, NewRateLimitMiddleware(
		WithRateLimitQPS(100),
		WithRateLimitBurst(1),
		WithHostRateLimit("slow.example.com", 1, 1),
		WithOnRateLimitWaitError(func(*http.Request, error) {
			waitErrCount++
		}),
	))

	// First call on slow host uses its initial burst token.
	reqSlow1, _ := http.NewRequest(http.MethodGet, "https://slow.example.com/a", nil)
	resp, err := rt.RoundTrip(reqSlow1)
	if err != nil {
		t.Fatalf("slow1 error: %v", err)
	}
	_ = resp.Body.Close()

	// Fast host has an independent bucket and is not blocked by slow host.
	reqFast, _ := http.NewRequest(http.MethodGet, "https://fast.example.com/b", nil)
	resp, err = rt.RoundTrip(reqFast)
	if err != nil {
		t.Fatalf("fast error: %v", err)
	}
	_ = resp.Body.Close()

	// Second immediate call on slow host with cancelled ctx triggers Wait error hook.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reqSlow2, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://slow.example.com/c", nil)
	_, err = rt.RoundTrip(reqSlow2)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if waitErrCount != 1 {
		t.Fatalf("waitErrCount = %d, want 1", waitErrCount)
	}
}

func TestRateLimitMiddlewareGlobalBucketSharesQuota(t *testing.T) {
	base := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	})

	rt := Chain(base, NewRateLimitMiddleware(
		WithRateLimitQPS(1),
		WithRateLimitBurst(1),
		WithGlobalRateLimit(),
	))

	req1, _ := http.NewRequest(http.MethodGet, "https://a.example.com/", nil)
	if resp, err := rt.RoundTrip(req1); err != nil {
		t.Fatalf("req1 error: %v", err)
	} else {
		_ = resp.Body.Close()
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://b.example.com/", nil)
	if _, err := rt.RoundTrip(req2); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected global bucket to require wait and fail on cancelled ctx, got %v", err)
	}
}

func TestRateLimitViperOverridesAndPrecedence(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	viper.Set("gosdk.rate_limiter.qps", 2.5)
	viper.Set("gosdk.rate_limiter.burst", 2)
	rl, err := NewRateLimiter()
	if err != nil {
		t.Fatalf("NewRateLimiter error: %v", err)
	}
	if !rl.Allow() || !rl.Allow() || rl.Allow() {
		t.Fatal("expected burst=2 from viper")
	}

	rlOverride, err := NewRateLimiter(WithBurst(1))
	if err != nil {
		t.Fatalf("NewRateLimiter override error: %v", err)
	}
	if !rlOverride.Allow() || rlOverride.Allow() {
		t.Fatal("expected explicit WithBurst(1) to override viper")
	}

	viper.Set("gosdk.http_rate_limit.qps", 1.0)
	viper.Set("gosdk.http_rate_limit.burst", 1)
	viper.Set("gosdk.http_rate_limit.global", true)
	base := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})
	rt := Chain(base, NewRateLimitMiddleware())
	req1, _ := http.NewRequest(http.MethodGet, "https://x.example.com/", nil)
	resp, err := rt.RoundTrip(req1)
	if err != nil {
		t.Fatalf("req1 error: %v", err)
	}
	_ = resp.Body.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://y.example.com/", nil)
	if _, err := rt.RoundTrip(req2); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected viper global rate limit to block different host, got %v", err)
	}
}
