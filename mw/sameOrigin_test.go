package mw

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSameOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(SameOrigin())
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	r.GET("/items", ok)
	r.HEAD("/items", ok)
	r.OPTIONS("/items", ok)
	r.POST("/items", ok)
	r.DELETE("/items", ok)

	tests := []struct {
		name   string
		method string
		host   string
		origin string
		want   int
	}{
		{name: "get without origin", method: http.MethodGet, host: "example.com", want: http.StatusOK},
		{name: "head without origin", method: http.MethodHead, host: "example.com", want: http.StatusOK},
		{name: "options without origin", method: http.MethodOptions, host: "example.com", want: http.StatusOK},
		{name: "post missing origin", method: http.MethodPost, host: "example.com", want: http.StatusForbidden},
		{name: "post cross origin", method: http.MethodPost, host: "example.com", origin: "https://evil.com", want: http.StatusForbidden},
		{name: "post relative origin", method: http.MethodPost, host: "example.com", origin: "/items", want: http.StatusForbidden},
		{name: "post null origin", method: http.MethodPost, host: "example.com", origin: "null", want: http.StatusForbidden},
		{name: "post same origin", method: http.MethodPost, host: "example.com", origin: "https://example.com", want: http.StatusOK},
		{name: "post same origin case insensitive", method: http.MethodPost, host: "Example.COM", origin: "https://example.com", want: http.StatusOK},
		{name: "delete same origin with port", method: http.MethodDelete, host: "127.0.0.1:8508", origin: "http://127.0.0.1:8508", want: http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/items", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}
