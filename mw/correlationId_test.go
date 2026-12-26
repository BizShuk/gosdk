package mw

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	uuid "github.com/satori/go.uuid"
)

func TestCorrelationIDContextHelpers(t *testing.T) {
	if got := CorrelationIDFromContext(context.Background()); got != "" {
		t.Fatalf("empty context got %q, want empty", got)
	}
	ctx := WithCorrelationID(context.Background(), "cid-123")
	if got := CorrelationIDFromContext(ctx); got != "cid-123" {
		t.Fatalf("got %q, want %q", got, "cid-123")
	}
	unchanged := WithCorrelationID(ctx, "")
	if got := CorrelationIDFromContext(unchanged); got != "cid-123" {
		t.Fatalf("empty id overwrote context: got %q, want %q", got, "cid-123")
	}
}

func TestCorrelationIDMiddlewareSetsHeaderAndContext(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("generates when missing", func(t *testing.T) {
		r := gin.New()
		r.Use(CorrelationID())
		var headerID, ctxID string
		r.GET("/ping", func(c *gin.Context) {
			headerID = GetCorrelationID(c)
			ctxID = CorrelationIDFromContext(c.Request.Context())
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if headerID == "" {
			t.Fatal("expected generated correlation id in header")
		}
		if ctxID != headerID {
			t.Fatalf("context id %q != header id %q", ctxID, headerID)
		}
	})

	t.Run("preserves canonical uuid", func(t *testing.T) {
		const want = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
		r := gin.New()
		r.Use(CorrelationID())
		var headerID, ctxID string
		r.GET("/ping", func(c *gin.Context) {
			headerID = GetCorrelationID(c)
			ctxID = CorrelationIDFromContext(c.Request.Context())
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.Header.Set(CorrelationHeader, "6BA7B810-9DAD-11D1-80B4-00C04FD430C8")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if headerID != want || ctxID != want {
			t.Fatalf("got header=%q ctx=%q, want %s", headerID, ctxID, want)
		}
		if got := rec.Header().Get(CorrelationHeader); got != want {
			t.Fatalf("response header %q, want %s", got, want)
		}
	})

	t.Run("replaces non uuid", func(t *testing.T) {
		cases := []string{
			"",
			"incoming-42",
			"6ba7b8109dad11d180b400c04fd430c8",
			"{6ba7b810-9dad-11d1-80b4-00c04fd430c8}",
			"urn:uuid:6ba7b810-9dad-11d1-80b4-00c04fd430c8",
			"6ba7b810-9dad-11d1-80b4-00c04fd430c8\r\nX-Injected: yes",
		}
		for _, raw := range cases {
			r := gin.New()
			r.Use(CorrelationID())
			var headerID, ctxID string
			r.GET("/ping", func(c *gin.Context) {
				headerID = GetCorrelationID(c)
				ctxID = CorrelationIDFromContext(c.Request.Context())
				c.Status(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			if raw != "" {
				req.Header.Set(CorrelationHeader, raw)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if headerID == raw || headerID == "" || ctxID != headerID {
				t.Fatalf("raw %q: header=%q ctx=%q, want a server uuid", raw, headerID, ctxID)
			}
			if _, err := uuid.FromString(headerID); err != nil || len(headerID) != 36 {
				t.Fatalf("raw %q: got %q, want canonical uuid", raw, headerID)
			}
			if got := rec.Header().Get(CorrelationHeader); got != headerID {
				t.Fatalf("raw %q: response %q, want %q", raw, got, headerID)
			}
		}
	})
}
