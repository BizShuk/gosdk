package http

import (
	"net/http"
	"net/http/cookiejar"
	"time"

	"github.com/spf13/viper"
)

// DEFAULT_CLIENT_TIMEOUT is the fallback HTTP request timeout used by NewClient.
const DEFAULT_CLIENT_TIMEOUT = 30 * time.Second

// Middleware wraps an http.RoundTripper to add cross-cutting transport behavior
// such as rate limiting, circuit breaking, or response decompression.
type Middleware func(http.RoundTripper) http.RoundTripper

// roundTripperFunc adapts a function into an http.RoundTripper.
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Chain wraps base with mws so mws[0] runs outermost (first on request, last on
// response). Nil middlewares are skipped; a nil base falls back to
// http.DefaultTransport.
func Chain(base http.RoundTripper, mws ...Middleware) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	rt := base
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] == nil {
			continue
		}
		rt = mws[i](rt)
	}
	return rt
}

type clientOptions struct {
	timeout     time.Duration
	base        http.RoundTripper
	middlewares []Middleware
	jar         http.CookieJar
	enableJar   bool
}

// ClientOption configures NewClient.
type ClientOption func(*clientOptions)

// WithClientTimeout sets the request timeout on the constructed *http.Client.
func WithClientTimeout(d time.Duration) ClientOption {
	return func(o *clientOptions) { o.timeout = d }
}

// WithBaseTransport sets the innermost RoundTripper wrapped by middlewares.
func WithBaseTransport(rt http.RoundTripper) ClientOption {
	return func(o *clientOptions) { o.base = rt }
}

// WithMiddlewares appends transport middlewares applied via Chain.
func WithMiddlewares(mws ...Middleware) ClientOption {
	return func(o *clientOptions) { o.middlewares = append(o.middlewares, mws...) }
}

// WithCookieJar enables or overrides the http.CookieJar on the client. Passing
// nil creates a default in-memory cookiejar.Jar.
func WithCookieJar(jar http.CookieJar) ClientOption {
	return func(o *clientOptions) {
		o.jar = jar
		o.enableJar = true
	}
}

// NewClient constructs a *http.Client configured via functional options and
// wrapped with any registered transport middlewares.
// Implicit viper override: gosdk.client.timeout.
func NewClient(opts ...ClientOption) *http.Client {
	cfg := clientOptions{
		timeout: DEFAULT_CLIENT_TIMEOUT,
		base:    http.DefaultTransport,
	}
	if viper.IsSet("gosdk.client.timeout") {
		cfg.timeout = viper.GetDuration("gosdk.client.timeout")
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	jar := cfg.jar
	if cfg.enableJar && jar == nil {
		jar, _ = cookiejar.New(nil)
	}

	return &http.Client{
		Timeout:   cfg.timeout,
		Transport: Chain(cfg.base, cfg.middlewares...),
		Jar:       jar,
	}
}
