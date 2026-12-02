package mw

import (
	"net/http"
	"sync"

	gohttp "github.com/bizshuk/gosdk/v2/http"
	"github.com/gin-gonic/gin"
	"github.com/spf13/viper"
)

type rateLimitOptions struct {
	qps        float64
	burst      int
	keyFn      func(*gin.Context) string
	wait       bool
	onRejected func(*gin.Context)
}

// RateLimitOption configures NewRateLimit.
type RateLimitOption func(*rateLimitOptions)

// WithQPS sets the sustained token refill rate per key.
func WithQPS(qps float64) RateLimitOption {
	return func(o *rateLimitOptions) { o.qps = qps }
}

// WithBurst sets the maximum token burst capacity per key.
func WithBurst(burst int) RateLimitOption {
	return func(o *rateLimitOptions) { o.burst = burst }
}

// WithKeyFunc overrides how incoming Gin requests map to rate-limit buckets.
// Defaults to c.ClientIP().
func WithKeyFunc(fn func(*gin.Context) string) RateLimitOption {
	return func(o *rateLimitOptions) { o.keyFn = fn }
}

// WithWait switches from immediate 429 rejection (false, default) to waiting
// until a token becomes available or the request context is cancelled.
func WithWait(wait bool) RateLimitOption {
	return func(o *rateLimitOptions) { o.wait = wait }
}

// WithOnRejected overrides the handler called when a request exceeds the limit.
func WithOnRejected(fn func(*gin.Context)) RateLimitOption {
	return func(o *rateLimitOptions) { o.onRejected = fn }
}

// NewRateLimit returns a Gin middleware enforcing token-bucket rate limits via
// gohttp.RateLimiter, configured using functional options.
// Implicit viper overrides: gosdk.mw_rate_limit.qps,
// gosdk.mw_rate_limit.burst, gosdk.mw_rate_limit.wait.
func NewRateLimit(opts ...RateLimitOption) gin.HandlerFunc {
	cfg := rateLimitOptions{
		qps:        gohttp.DEFAULT_RATE_LIMIT_QPS,
		burst:      gohttp.DEFAULT_RATE_LIMIT_BURST,
		keyFn:      func(c *gin.Context) string { return c.ClientIP() },
		onRejected: defaultRateLimitRejected,
	}
	if viper.IsSet("gosdk.mw_rate_limit.qps") {
		cfg.qps = viper.GetFloat64("gosdk.mw_rate_limit.qps")
	}
	if viper.IsSet("gosdk.mw_rate_limit.burst") {
		cfg.burst = viper.GetInt("gosdk.mw_rate_limit.burst")
	}
	if viper.IsSet("gosdk.mw_rate_limit.wait") {
		cfg.wait = viper.GetBool("gosdk.mw_rate_limit.wait")
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.qps <= 0 {
		cfg.qps = gohttp.DEFAULT_RATE_LIMIT_QPS
	}
	if cfg.burst <= 0 {
		cfg.burst = gohttp.DEFAULT_RATE_LIMIT_BURST
	}
	if cfg.keyFn == nil {
		cfg.keyFn = func(c *gin.Context) string { return c.ClientIP() }
	}
	if cfg.onRejected == nil {
		cfg.onRejected = defaultRateLimitRejected
	}

	var mu sync.Mutex
	limiters := make(map[string]*gohttp.RateLimiter)
	limiterFor := func(key string) *gohttp.RateLimiter {
		mu.Lock()
		defer mu.Unlock()
		if l, ok := limiters[key]; ok {
			return l
		}
		l, _ := gohttp.NewRateLimiter(gohttp.WithQPS(cfg.qps), gohttp.WithBurst(cfg.burst))
		limiters[key] = l
		return l
	}

	return func(c *gin.Context) {
		limiter := limiterFor(cfg.keyFn(c))
		if cfg.wait {
			if err := limiter.Wait(c.Request.Context()); err != nil {
				cfg.onRejected(c)
				return
			}
			c.Next()
			return
		}
		if !limiter.Allow() {
			cfg.onRejected(c)
			return
		}
		c.Next()
	}
}

func defaultRateLimitRejected(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "rate limit exceeded"})
}
