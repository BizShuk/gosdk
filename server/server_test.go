package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang/snappy"
	"github.com/spf13/viper"
)

// metricBodies captures remote-write posts so server tests never hit
// the default VictoriaMetrics endpoint.
var metricBodies struct {
	mu  sync.Mutex
	raw [][]byte
	url string
}

func TestMain(m *testing.M) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		metricBodies.mu.Lock()
		metricBodies.raw = append(metricBodies.raw, body)
		metricBodies.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	metricBodies.url = ts.URL
	viper.Set("METRIC_URL", ts.URL)
	code := m.Run()
	ts.Close()
	os.Exit(code)
}

func metricCount() int {
	metricBodies.mu.Lock()
	defer metricBodies.mu.Unlock()
	return len(metricBodies.raw)
}

func metricBody(i int) []byte {
	metricBodies.mu.Lock()
	defer metricBodies.mu.Unlock()
	return metricBodies.raw[i]
}

func TestAssembleEngine_Ping(t *testing.T) {
	engine := mustEngine(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/ping/", nil)
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: want 200, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body["message"] != "pong" {
		t.Errorf("ping body: want pong, got %q", body["message"])
	}
}

func TestAssembleEngine_Health(t *testing.T) {
	engine := mustEngine(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: want 200, got %d", rec.Code)
	}
}

func TestAssembleEngine_Stats(t *testing.T) {
	engine := mustEngine(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/stats", nil)
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: want 200, got %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	if body["status"] != "OK" {
		t.Errorf("stats status field: want OK, got %v", body["status"])
	}
}

func TestAssembleEngine_NotFound(t *testing.T) {
	engine := mustEngine(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/this-does-not-exist", nil)
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status: want 404, got %d", rec.Code)
	}
}

func TestAssembleEngine_NotFoundEmitsMetric(t *testing.T) {
	viper.Set("APP_NAME", "pay-demo")
	t.Cleanup(func() { viper.Set("APP_NAME", "") })

	before := metricCount()
	engine := mustEngine(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/missing?token=secret", nil)
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status: want 404, got %d", rec.Code)
	}
	if metricCount() != before+1 {
		t.Fatalf("metrics: want %d, got %d", before+1, metricCount())
	}
	decompressed, err := snappy.Decode(nil, metricBody(before))
	if err != nil {
		t.Fatalf("snappy decode: %v", err)
	}
	for _, want := range []string{"http_requests", "pay-demo", "unmatched", "404", "GET"} {
		if !bytes.Contains(decompressed, []byte(want)) {
			t.Errorf("metric missing %q", want)
		}
	}
	if bytes.Contains(decompressed, []byte("/missing")) || bytes.Contains(decompressed, []byte("secret")) {
		t.Errorf("metric recorded the raw URL or query")
	}
}

func TestNew_ServesGinEngineWithDefaultTimeouts(t *testing.T) {
	engine := gin.New()
	srv := New("127.0.0.1:8080", engine)
	if srv.Addr != "127.0.0.1:8080" {
		t.Errorf("Addr: want 127.0.0.1:8080, got %q", srv.Addr)
	}
	if srv.Handler != engine {
		t.Errorf("Handler: want the gin engine")
	}
	if srv.ReadHeaderTimeout != 10*time.Second || srv.ReadTimeout != 30*time.Second || srv.IdleTimeout != time.Minute {
		t.Errorf("timeouts: header %v read %v idle %v", srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout: want 0, got %v", srv.WriteTimeout)
	}
}

func TestDefault_SetsReadAndIdleTimeoutsLeavesWriteZero(t *testing.T) {
	srv := &http.Server{WriteTimeout: 99 * time.Second}
	Default(srv)
	if srv.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("ReadHeaderTimeout: want 10s, got %v", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 30*time.Second {
		t.Errorf("ReadTimeout: want 30s, got %v", srv.ReadTimeout)
	}
	if srv.IdleTimeout != time.Minute {
		t.Errorf("IdleTimeout: want 1m, got %v", srv.IdleTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout: want 0, got %v", srv.WriteTimeout)
	}
}

func TestRun_GracefulShutdown(t *testing.T) {
	// Pick an ephemeral port via :0 isn't directly supported by Run
	// (which reads server.port from viper), so we use 127.0.0.1:0 trick
	// indirectly: configure viper to a high random port and rely on Run
	// binding it. Since Run uses viper, we exercise Run against a
	// dedicated high port here.
	viper.Set("server.host", "127.0.0.1")
	viper.Set("server.port", 18080)
	t.Cleanup(func() {
		viper.Set("server.port", 8080)
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() { done <- Run(ctx) }()

	// Give the listener time to bind.
	time.Sleep(150 * time.Millisecond)

	start := time.Now()
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run returned error: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("shutdown took too long: %v", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return within 2s of ctx cancellation")
	}
}

func mustEngine(t *testing.T) *gin.Engine {
	t.Helper()
	engine, err := assembleEngine()
	if err != nil {
		t.Fatalf("assembleEngine: %v", err)
	}
	return engine
}

func clientIP(t *testing.T, remote, realIP string) string {
	t.Helper()
	engine := mustEngine(t)
	engine.GET("/__ip", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/__ip", nil)
	req.RemoteAddr = remote + ":1234"
	req.Header.Set("X-Real-IP", realIP)
	engine.ServeHTTP(rec, req)
	return rec.Body.String()
}

func TestTrustedProxies_DefaultTrustsLAN(t *testing.T) {
	viper.Reset()
	viper.Set("METRIC_URL", metricBodies.url)
	t.Cleanup(viper.Reset)
	for _, remote := range []string{"127.0.0.1", "192.168.1.200", "172.18.0.5", "10.1.2.3"} {
		if got := clientIP(t, remote, "203.0.113.9"); got != "203.0.113.9" {
			t.Errorf("remote %s: want header IP, got %q", remote, got)
		}
	}
	if got := clientIP(t, "198.51.100.7", "203.0.113.9"); got != "198.51.100.7" {
		t.Errorf("public remote: header must be ignored, got %q", got)
	}
}

func TestTrustedProxies_Override(t *testing.T) {
	viper.Reset()
	viper.Set("METRIC_URL", metricBodies.url)
	t.Cleanup(viper.Reset)
	viper.Set(KEY_TRUSTED_PROXIES, "127.0.0.1/32, ::1/128")
	if got := clientIP(t, "192.168.1.200", "203.0.113.9"); got != "192.168.1.200" {
		t.Errorf("LAN not trusted after override: got %q", got)
	}
	if got := clientIP(t, "127.0.0.1", "203.0.113.9"); got != "203.0.113.9" {
		t.Errorf("loopback trusted: got %q", got)
	}
}

func TestTrustedProxies_EmptyTrustsNone(t *testing.T) {
	viper.Reset()
	viper.Set("METRIC_URL", metricBodies.url)
	t.Cleanup(viper.Reset)
	viper.Set(KEY_TRUSTED_PROXIES, "")
	if got := clientIP(t, "127.0.0.1", "203.0.113.9"); got != "127.0.0.1" {
		t.Errorf("empty must trust none: got %q", got)
	}
}
