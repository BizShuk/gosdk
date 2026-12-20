package mw

import "github.com/gin-gonic/gin"

// DEFAULT_CSP is the default Content-Security-Policy header set by Helmet.
const DEFAULT_CSP = "default-src 'self'"

type helmetOptions struct {
	csp string
}

// HelmetOption configures Helmet.
type HelmetOption func(*helmetOptions)

// WithCSP overrides the Content-Security-Policy header set by Helmet.
// An empty policy keeps DEFAULT_CSP.
func WithCSP(policy string) HelmetOption {
	return func(o *helmetOptions) {
		o.csp = policy
	}
}

// Helmet adds basic security headers to the responses.
func Helmet(opts ...HelmetOption) gin.HandlerFunc {
	cfg := helmetOptions{csp: DEFAULT_CSP}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.csp == "" {
		cfg.csp = DEFAULT_CSP
	}
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Content-Security-Policy", cfg.csp)
		c.Header("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		c.Header("Cross-Origin-Opener-Policy", "same-origin")
		c.Next()
	}
}
