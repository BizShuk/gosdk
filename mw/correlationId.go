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

// r.Use(CorrelationID())
func CorrelationID() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		cid := ctx.Request.Header.Get(CorrelationHeader)
		if len(cid) == 0 {
			cid = NewCorrelationID()
			ctx.Request.Header.Set(CorrelationHeader, cid)
		}
		ctx.Request = ctx.Request.WithContext(WithCorrelationID(ctx.Request.Context(), cid))
		ctx.Next()
	}
}

func GetCorrelationID(ctx *gin.Context) string {
	return ctx.Request.Header.Get(CorrelationHeader)
}
