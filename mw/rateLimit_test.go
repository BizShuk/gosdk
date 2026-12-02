package mw

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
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
