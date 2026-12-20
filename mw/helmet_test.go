package mw

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestHelmet(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("default CSP", func(t *testing.T) {
		r := gin.New()
		r.Use(Helmet())
		r.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if got := rec.Header().Get("Content-Security-Policy"); got != DEFAULT_CSP {
			t.Fatalf("CSP = %q, want %q", got, DEFAULT_CSP)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Fatalf("X-Frame-Options = %q, want DENY", got)
		}
	})

	t.Run("WithCSP override", func(t *testing.T) {
		custom := "default-src 'self'; script-src 'self' 'unsafe-inline'"
		r := gin.New()
		r.Use(Helmet(WithCSP(custom)))
		r.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if got := rec.Header().Get("Content-Security-Policy"); got != custom {
			t.Fatalf("CSP = %q, want %q", got, custom)
		}
	})

	t.Run("WithCSP empty keeps default", func(t *testing.T) {
		r := gin.New()
		r.Use(Helmet(WithCSP("")))
		r.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if got := rec.Header().Get("Content-Security-Policy"); got != DEFAULT_CSP {
			t.Fatalf("CSP = %q, want %q", got, DEFAULT_CSP)
		}
	})
}
