package mw

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/spf13/viper"
)

func TestNewRateLimitEnforcesBurstPerKey(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(NewRateLimit(
		WithQPS(1),
		WithBurst(1),
		WithKeyFunc(func(c *gin.Context) string { return c.GetHeader("X-Client") }),
	))
	r.GET("/ping", func(c *gin.Context) {
		c.String(http.StatusOK, "pong")
	})

	doReq := func(clientID string, ctx context.Context) *httptest.ResponseRecorder {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/ping", nil)
		req.Header.Set("X-Client", clientID)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	if w := doReq("alice", context.Background()); w.Code != http.StatusOK {
		t.Fatalf("alice 1st status = %d, want 200", w.Code)
	}
	if w := doReq("alice", context.Background()); w.Code != http.StatusTooManyRequests {
		t.Fatalf("alice 2nd status = %d, want 429", w.Code)
	}
	if w := doReq("bob", context.Background()); w.Code != http.StatusOK {
		t.Fatalf("bob 1st status = %d, want 200 (separate bucket)", w.Code)
	}
}

func TestNewRateLimitWaitAndCustomRejected(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(NewRateLimit(
		WithQPS(1),
		WithBurst(1),
		WithWait(true),
		WithOnRejected(func(c *gin.Context) {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"custom": true})
		}),
	))
	r.GET("/ping", func(c *gin.Context) {
		c.String(http.StatusOK, "pong")
	})

	req1, _ := http.NewRequest(http.MethodGet, "/ping", nil)
	req1.RemoteAddr = "10.0.0.1:1234"
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("1st status = %d, want 200", w1.Code)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/ping", nil)
	req2.RemoteAddr = "10.0.0.1:1234"
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusServiceUnavailable {
		t.Fatalf("2nd status = %d, want 503 from custom OnRejected", w2.Code)
	}
}

func TestNewRateLimitReadsViperAndAllowsOptionOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)
	viper.Reset()
	t.Cleanup(viper.Reset)

	viper.Set("gosdk.mw_rate_limit.qps", 1.0)
	viper.Set("gosdk.mw_rate_limit.burst", 2)

	r := gin.New()
	r.Use(NewRateLimit())
	r.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })

	for i := 0; i < 2; i++ {
		req, _ := http.NewRequest(http.MethodGet, "/ping", nil)
		req.RemoteAddr = "10.0.0.2:1234"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("call %d status = %d, want 200 (viper burst=2)", i+1, w.Code)
		}
	}
	req3, _ := http.NewRequest(http.MethodGet, "/ping", nil)
	req3.RemoteAddr = "10.0.0.2:1234"
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, req3)
	if w3.Code != http.StatusTooManyRequests {
		t.Fatalf("call 3 status = %d, want 429", w3.Code)
	}

	// Explicit option overrides viper.
	rOverride := gin.New()
	rOverride.Use(NewRateLimit(WithBurst(1)))
	rOverride.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })
	for i, want := range []int{http.StatusOK, http.StatusTooManyRequests} {
		req, _ := http.NewRequest(http.MethodGet, "/ping", nil)
		req.RemoteAddr = "10.0.0.3:1234"
		w := httptest.NewRecorder()
		rOverride.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("override call %d status = %d, want %d", i+1, w.Code, want)
		}
	}
}
