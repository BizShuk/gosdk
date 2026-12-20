package mw

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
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

	t.Run("preserves incoming header", func(t *testing.T) {
		r := gin.New()
		r.Use(CorrelationID())
		var headerID, ctxID string
		r.GET("/ping", func(c *gin.Context) {
			headerID = GetCorrelationID(c)
			ctxID = CorrelationIDFromContext(c.Request.Context())
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.Header.Set(CorrelationHeader, "incoming-42")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if headerID != "incoming-42" || ctxID != "incoming-42" {
			t.Fatalf("got header=%q ctx=%q, want incoming-42", headerID, ctxID)
		}
	})
}
