package mw

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bizshuk/gosdk/v2/metric"
	"github.com/gin-gonic/gin"
)

func TestRequestMetricSendsServiceName(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var got []metric.Metric
	r := gin.New()
	r.Use(requestMetric("vid-note", func(metrics []metric.Metric) error {
		got = append(got, metrics...)
		return nil
	}))
	r.GET("/ping", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/ping?access_token=secret", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("metrics = %d, want 1", len(got))
	}
	m := got[0]
	if m.Name != HTTP_REQUEST_METRIC {
		t.Fatalf("name = %q, want %q", m.Name, HTTP_REQUEST_METRIC)
	}
	if m.Value != 1 {
		t.Fatalf("value = %v, want 1", m.Value)
	}
	want := map[string]string{
		"service": "vid-note",
		"method":  "GET",
		"route":   "/ping",
		"status":  "204",
	}
	for k, v := range want {
		if m.Tags[k] != v {
			t.Fatalf("tag %s = %q, want %q", k, m.Tags[k], v)
		}
	}
	for k, v := range m.Tags {
		if v == "secret-token" || v == "secret" || k == "authorization" || k == "token" {
			t.Fatalf("metric recorded credential material: %s=%s", k, v)
		}
	}
}

func TestRequestMetricUnmatchedRouteOmitsRawPath(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var got []metric.Metric
	r := gin.New()
	r.Use(requestMetric("payment", func(metrics []metric.Metric) error {
		got = append(got, metrics...)
		return nil
	}))

	req := httptest.NewRequest(http.MethodPost, "/nope?token=secret", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if len(got) != 1 {
		t.Fatalf("metrics = %d, want 1", len(got))
	}
	if got[0].Tags["route"] != "unmatched" {
		t.Fatalf("route = %q, want unmatched", got[0].Tags["route"])
	}
	if got[0].Tags["status"] != "404" {
		t.Fatalf("status tag = %q, want 404", got[0].Tags["status"])
	}
	if got[0].Tags["method"] != http.MethodPost {
		t.Fatalf("method = %q, want POST", got[0].Tags["method"])
	}
	if got[0].Tags["service"] != "payment" {
		t.Fatalf("service = %q, want payment", got[0].Tags["service"])
	}
	for k, v := range got[0].Tags {
		if v == "secret" || strings.Contains(v, "/nope") {
			t.Fatalf("metric recorded raw request: %s=%s", k, v)
		}
	}
}

func TestRequestMetricSendErrorDoesNotChangeStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(requestMetric("vid-note", func([]metric.Metric) error {
		return http.ErrServerClosed
	}))
	r.GET("/ping", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
}
