package mw

import (
	"context"

	"github.com/gin-gonic/gin"
	uuid "github.com/satori/go.uuid"
)

const (
	CorrelationHeader = "X-Correlation-Id"
)

type correlationIDKey struct{}

// NewCorrelationID generates a new UUID v4 correlation ID.
func NewCorrelationID() string {
	return uuid.NewV4().String()
}

// WithCorrelationID stores id on ctx. An empty id leaves ctx unchanged.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, correlationIDKey{}, id)
}

// CorrelationIDFromContext returns the correlation ID stored on ctx, or "".
func CorrelationIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if id, ok := ctx.Value(correlationIDKey{}).(string); ok {
		return id
	}
	return ""
}

// CorrelationID keeps an inbound X-Correlation-Id only when it is a canonical
// UUID (36 hex chars with hyphens). Anything else is replaced with a new UUID
// so the value that reaches logs and the response cannot carry control
// characters or an unbounded string. The chosen id is written back on the
// request, the response, and the request context.
func CorrelationID() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		cid, ok := canonicalCorrelationID(ctx.Request.Header.Get(CorrelationHeader))
		if !ok {
			cid = NewCorrelationID()
		}
		ctx.Request.Header.Set(CorrelationHeader, cid)
		ctx.Header(CorrelationHeader, cid)
		ctx.Request = ctx.Request.WithContext(WithCorrelationID(ctx.Request.Context(), cid))
		ctx.Next()
	}
}

// canonicalCorrelationID accepts only the 8-4-4-4-12 form and returns it in
// lowercase. Braced, URN, and hyphen-less forms are rejected.
func canonicalCorrelationID(raw string) (string, bool) {
	if len(raw) != 36 {
		return "", false
	}
	id, err := uuid.FromString(raw)
	if err != nil {
		return "", false
	}
	return id.String(), true
}

func GetCorrelationID(ctx *gin.Context) string {
	return ctx.Request.Header.Get(CorrelationHeader)
}
