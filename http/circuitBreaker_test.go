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

func TestCircuitBreakerCountModeLifecycle(t *testing.T) {
	now := time.Unix(2000, 0)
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

	cb := NewCircuitBreaker(
		WithCircuitWindow(10*time.Second),
		WithFailureThreshold(2),
		WithResetTimeout(5*time.Second),
		withCircuitClock(clock),
	)

	if cb.State() != StateClosed || !cb.Allow() {
		t.Fatal("expected initial closed state allowing requests")
	}

	cb.RecordFailure()
	if cb.State() != StateClosed {
		t.Fatalf("state after 1 failure = %v, want closed", cb.State())
	}

	cb.RecordFailure()
	if cb.State() != StateOpen {
		t.Fatalf("state after 2 failures = %v, want open", cb.State())
	}
	if cb.Allow() {
		t.Fatal("expected open breaker to reject before resetTimeout")
	}

	advance(5 * time.Second)
	if !cb.Allow() {
		t.Fatal("expected one half-open probe after resetTimeout")
	}
	if cb.State() != StateHalfOpen {
		t.Fatalf("state = %v, want half-open", cb.State())
	}
	if cb.Allow() {
		t.Fatal("expected concurrent second probe to be rejected while probe in flight")
	}

	cb.RecordSuccess()
	if cb.State() != StateClosed {
		t.Fatalf("state after probe success = %v, want closed", cb.State())
	}
}

func TestCircuitBreakerFailureRateMode(t *testing.T) {
	cb := NewCircuitBreaker(
		WithCircuitWindow(time.Minute),
		WithFailureRate(0.5, 4),
		WithResetTimeout(time.Second),
	)

	cb.RecordFailure()
	cb.RecordFailure()
	if cb.State() != StateClosed {
		t.Fatalf("expected closed before minimumRequests=4, got %v", cb.State())
	}
	cb.RecordSuccess()
	cb.RecordSuccess()
	if cb.State() != StateOpen {
		t.Fatalf("expected open at 2/4 = 0.5 failure rate, got %v", cb.State())
	}
}

func TestCircuitBreakerMiddlewareIsolatesGroupsAndIgnoresCancel(t *testing.T) {
	var rejectCount int
	var statusToReturn int = http.StatusServiceUnavailable

	base := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		return &http.Response{
			StatusCode: statusToReturn,
			Body:       io.NopCloser(strings.NewReader("err")),
		}, nil
	})

	rt := Chain(base, NewCircuitBreakerMiddleware(
		WithBreakerOptions(
			WithFailureThreshold(1),
			WithResetTimeout(time.Minute),
		),
		WithOnBreakerRejected(func(*http.Request) {
			rejectCount++
		}),
	))

	// Cancelled context must remain neutral on closed breaker.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	reqCancel, _ := http.NewRequestWithContext(cctx, http.MethodGet, "https://api.example.com/x", nil)
	if _, err := rt.RoundTrip(reqCancel); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}

	// Group "auth" trips on 503.
	authCtx := WithCircuitGroup(context.Background(), "auth")
	reqAuth1, _ := http.NewRequestWithContext(authCtx, http.MethodGet, "https://api.example.com/auth", nil)
	resp, err := rt.RoundTrip(reqAuth1)
	if err != nil {
		t.Fatalf("unexpected error on tripping request: %v", err)
	}
	_ = resp.Body.Close()

	// Next request in group "auth" is rejected with ErrCircuitOpen.
	reqAuth2, _ := http.NewRequestWithContext(authCtx, http.MethodGet, "https://api.example.com/auth", nil)
	if _, err := rt.RoundTrip(reqAuth2); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("err = %v, want ErrCircuitOpen", err)
	}
	if rejectCount != 1 {
		t.Fatalf("rejectCount = %d, want 1", rejectCount)
	}

	// Different logical group on the same host stays healthy.
	statusToReturn = http.StatusOK
	chartCtx := WithCircuitGroup(context.Background(), "chart")
	reqChart, _ := http.NewRequestWithContext(chartCtx, http.MethodGet, "https://api.example.com/chart", nil)
	resp, err = rt.RoundTrip(reqChart)
	if err != nil {
		t.Fatalf("chart group should remain isolated and succeed, got %v", err)
	}
	_ = resp.Body.Close()
}

func TestCircuitBreakerReadsViperAndAllowsOptionOverride(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	viper.Set("gosdk.circuit_breaker.failure_threshold", 1)
	viper.Set("gosdk.circuit_breaker.reset_timeout", "45s")

	cb := NewCircuitBreaker()
	cb.RecordFailure()
	if cb.State() != StateOpen {
		t.Fatalf("expected viper failure_threshold=1 to open breaker, got %v", cb.State())
	}

	cbOverride := NewCircuitBreaker(WithFailureThreshold(2))
	cbOverride.RecordFailure()
	if cbOverride.State() != StateClosed {
		t.Fatalf("expected explicit WithFailureThreshold(2) to stay closed after 1 failure")
	}
}
