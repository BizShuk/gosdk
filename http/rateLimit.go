package http

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/spf13/viper"
)

// Default token-bucket rate limiter settings.
const (
	DEFAULT_RATE_LIMIT_QPS   = 10.0
	DEFAULT_RATE_LIMIT_BURST = 1
)

type rateLimiterOptions struct {
	qps   float64
	burst int
	now   func() time.Time
}

// RateLimiterOption configures NewRateLimiter.
type RateLimiterOption func(*rateLimiterOptions)

// WithQPS sets the sustained token refill rate in requests per second.
func WithQPS(qps float64) RateLimiterOption {
	return func(o *rateLimiterOptions) { o.qps = qps }
}

// WithBurst sets the maximum token bucket capacity.
func WithBurst(burst int) RateLimiterOption {
	return func(o *rateLimiterOptions) { o.burst = burst }
}

func withLimiterClock(now func() time.Time) RateLimiterOption {
	return func(o *rateLimiterOptions) { o.now = now }
}

// RateLimiter implements a thread-safe token-bucket rate limiter supporting
// fractional QPS and concurrent reservation.
type RateLimiter struct {
	tokens   float64
	capacity float64
	rate     float64
	lastTime time.Time
	now      func() time.Time
	mu       sync.Mutex
}

// NewRateLimiter builds a RateLimiter configured via options. Defaults to
// DEFAULT_RATE_LIMIT_QPS and DEFAULT_RATE_LIMIT_BURST.
// Implicit viper overrides: gosdk.rate_limiter.qps, gosdk.rate_limiter.burst.
func NewRateLimiter(opts ...RateLimiterOption) (*RateLimiter, error) {
	cfg := rateLimiterOptions{
		qps:   DEFAULT_RATE_LIMIT_QPS,
		burst: DEFAULT_RATE_LIMIT_BURST,
		now:   time.Now,
	}
	if viper.IsSet("gosdk.rate_limiter.qps") {
		cfg.qps = viper.GetFloat64("gosdk.rate_limiter.qps")
	}
	if viper.IsSet("gosdk.rate_limiter.burst") {
		cfg.burst = viper.GetInt("gosdk.rate_limiter.burst")
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.qps <= 0 {
		return nil, fmt.Errorf("http: rate limit qps must be greater than zero (got %v)", cfg.qps)
	}
	if cfg.burst <= 0 {
		return nil, fmt.Errorf("http: rate limit burst must be greater than zero (got %d)", cfg.burst)
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	return &RateLimiter{
		tokens:   float64(cfg.burst),
		capacity: float64(cfg.burst),
		rate:     cfg.qps,
		lastTime: cfg.now(),
		now:      cfg.now,
	}, nil
}

func (r *RateLimiter) refillLocked(now time.Time) {
	if now.After(r.lastTime) {
		elapsed := now.Sub(r.lastTime)
		r.tokens += r.rate * elapsed.Seconds()
		if r.tokens > r.capacity {
			r.tokens = r.capacity
		}
		r.lastTime = now
	}
}

// Allow consumes one token if immediately available without blocking.
func (r *RateLimiter) Allow() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.refillLocked(r.now())
	if r.tokens < 1.0 {
		return false
	}
	r.tokens -= 1.0
	return true
}

// Wait blocks until a token is available or ctx is cancelled. Concurrent waiters
// reserve consecutive slots in FIFO time order so bursts cannot wake together
// and exceed the configured QPS.
func (r *RateLimiter) Wait(ctx context.Context) error {
	r.mu.Lock()

	now := r.now()
	r.refillLocked(now)

	if r.tokens >= 1.0 {
		r.tokens -= 1.0
		r.mu.Unlock()
		return nil
	}

	base := now
	deficit := 1.0 - r.tokens
	if r.lastTime.After(now) {
		base = r.lastTime
		deficit = 1.0
	}
	delay := time.Duration(math.Ceil(deficit / r.rate * float64(time.Second)))
	readyAt := base.Add(delay)
	waitTime := readyAt.Sub(now)
	r.tokens = 0
	r.lastTime = readyAt
	r.mu.Unlock()

	timer := time.NewTimer(waitTime)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type hostRateOverride struct {
	qps   float64
	burst int
}

type rateLimitMiddlewareOptions struct {
	qps         float64
	burst       int
	keyFn       func(*http.Request) string
	hostLimits  map[string]hostRateOverride
	onWaitError func(*http.Request, error)
	now         func() time.Time
}

// RateLimitOption configures NewRateLimitMiddleware.
type RateLimitOption func(*rateLimitMiddlewareOptions)

// WithRateLimitQPS sets the default QPS applied to each rate-limit key.
func WithRateLimitQPS(qps float64) RateLimitOption {
	return func(o *rateLimitMiddlewareOptions) { o.qps = qps }
}

// WithRateLimitBurst sets the default burst capacity per rate-limit key.
func WithRateLimitBurst(burst int) RateLimitOption {
	return func(o *rateLimitMiddlewareOptions) { o.burst = burst }
}

// WithRateLimitKey overrides how requests map to rate-limit buckets. By
// default requests are bucketed per normalized hostname.
func WithRateLimitKey(fn func(*http.Request) string) RateLimitOption {
	return func(o *rateLimitMiddlewareOptions) { o.keyFn = fn }
}

// WithGlobalRateLimit shares a single bucket across all requests regardless of host.
func WithGlobalRateLimit() RateLimitOption {
	return func(o *rateLimitMiddlewareOptions) {
		o.keyFn = func(*http.Request) string { return "" }
	}
}

// WithHostRateLimit registers a host-specific QPS and burst override.
func WithHostRateLimit(host string, qps float64, burst int) RateLimitOption {
	return func(o *rateLimitMiddlewareOptions) {
		if norm := normalizeHost(host); norm != "" && qps > 0 && burst > 0 {
			o.hostLimits[norm] = hostRateOverride{qps: qps, burst: burst}
		}
	}
}

// WithOnRateLimitWaitError registers a hook invoked if Wait fails (e.g. context cancellation).
func WithOnRateLimitWaitError(fn func(*http.Request, error)) RateLimitOption {
	return func(o *rateLimitMiddlewareOptions) { o.onWaitError = fn }
}

func withMiddlewareLimiterClock(now func() time.Time) RateLimitOption {
	return func(o *rateLimitMiddlewareOptions) { o.now = now }
}

// NewRateLimitMiddleware returns a RoundTripper middleware that enforces
// token-bucket rate limits (per normalized host by default).
// Implicit viper overrides: gosdk.http_rate_limit.qps,
// gosdk.http_rate_limit.burst, gosdk.http_rate_limit.global.
func NewRateLimitMiddleware(opts ...RateLimitOption) Middleware {
	cfg := rateLimitMiddlewareOptions{
		qps:        DEFAULT_RATE_LIMIT_QPS,
		burst:      DEFAULT_RATE_LIMIT_BURST,
		keyFn:      defaultHostKey,
		hostLimits: make(map[string]hostRateOverride),
		now:        time.Now,
	}
	if viper.IsSet("gosdk.http_rate_limit.qps") {
		cfg.qps = viper.GetFloat64("gosdk.http_rate_limit.qps")
	}
	if viper.IsSet("gosdk.http_rate_limit.burst") {
		cfg.burst = viper.GetInt("gosdk.http_rate_limit.burst")
	}
	if viper.IsSet("gosdk.http_rate_limit.global") && viper.GetBool("gosdk.http_rate_limit.global") {
		cfg.keyFn = func(*http.Request) string { return "" }
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.qps <= 0 {
		cfg.qps = DEFAULT_RATE_LIMIT_QPS
	}
	if cfg.burst <= 0 {
		cfg.burst = DEFAULT_RATE_LIMIT_BURST
	}
	if cfg.keyFn == nil {
		cfg.keyFn = defaultHostKey
	}

	registry := &rateLimiterRegistry{
		defaultQPS:   cfg.qps,
		defaultBurst: cfg.burst,
		overrides:    cfg.hostLimits,
		limiters:     make(map[string]*RateLimiter),
		now:          cfg.now,
	}

	return func(next http.RoundTripper) http.RoundTripper {
		return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			limiter := registry.forKey(cfg.keyFn(req))
			if err := limiter.Wait(req.Context()); err != nil {
				if cfg.onWaitError != nil {
					cfg.onWaitError(req, err)
				}
				return nil, fmt.Errorf("http: rate limiter: %w", err)
			}
			return next.RoundTrip(req)
		})
	}
}

type rateLimiterRegistry struct {
	mu           sync.Mutex
	defaultQPS   float64
	defaultBurst int
	overrides    map[string]hostRateOverride
	limiters     map[string]*RateLimiter
	now          func() time.Time
}

func (r *rateLimiterRegistry) forKey(key string) *RateLimiter {
	r.mu.Lock()
	defer r.mu.Unlock()

	if limiter, ok := r.limiters[key]; ok {
		return limiter
	}
	qps, burst := r.defaultQPS, r.defaultBurst
	if ov, ok := r.overrides[key]; ok {
		qps, burst = ov.qps, ov.burst
	}
	limiter, _ := NewRateLimiter(WithQPS(qps), WithBurst(burst), withLimiterClock(r.now))
	r.limiters[key] = limiter
	return limiter
}

func defaultHostKey(req *http.Request) string {
	if req == nil || req.URL == nil {
		return ""
	}
	if norm := normalizeHost(req.URL.Hostname()); norm != "" {
		return norm
	}
	return strings.ToLower(strings.TrimSpace(req.URL.Host))
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" || strings.Contains(host, "://") {
		return ""
	}
	u, err := url.Parse("//" + host)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
}
