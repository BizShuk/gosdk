// Package server hosts the default HTTP server entry point for gosdk.
// The Run function is designed to be invokable from any host application
// (including external Go projects that import this module) and supports
// graceful shutdown via the supplied context.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bizshuk/gosdk/v2/mw"
	"github.com/bizshuk/gosdk/v2/router"
	"github.com/gin-gonic/gin"
	"github.com/spf13/viper"
)

const (
	defaultShutdownTimeout = 10 * time.Second
	defaultServerPort      = 8080

	// DEFAULT_READ_HEADER_TIMEOUT is the slow-loris bound: how long the
	// server waits for request headers.
	DEFAULT_READ_HEADER_TIMEOUT = 10 * time.Second
	// DEFAULT_READ_TIMEOUT bounds reading the whole request, including the body.
	DEFAULT_READ_TIMEOUT = 30 * time.Second
	// DEFAULT_IDLE_TIMEOUT bounds keep-alive wait between requests.
	// A zero IdleTimeout would reuse ReadTimeout instead.
	DEFAULT_IDLE_TIMEOUT = time.Minute

	// KEY_TRUSTED_PROXIES lists the CIDRs whose X-Real-IP / X-Forwarded-For
	// headers c.ClientIP() believes. Comma-separated string or list.
	// Unset falls back to DEFAULT_TRUSTED_PROXIES; set-but-empty trusts none.
	KEY_TRUSTED_PROXIES = "TRUSTED_PROXIES"
)

// DEFAULT_TRUSTED_PROXIES covers loopback plus the private LAN ranges, so a
// reverse proxy on the same host, the LAN, or a Docker bridge network works
// without configuration. Any LAN host can therefore spoof the client IP;
// narrow TRUSTED_PROXIES where that matters.
var DEFAULT_TRUSTED_PROXIES = []string{
	"127.0.0.0/8", "::1/128", // loopback
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", // RFC 1918
	"fc00::/7", // IPv6 unique local
}

// Run starts the default HTTP server and blocks until the supplied context
// is cancelled. On cancellation it triggers a graceful shutdown with a
// 10-second deadline. The returned error is non-nil if the listener
// fails to bind, returns a non-ErrServerClosed error, or shutdown itself
// fails.
func Run(ctx context.Context) error {
	engine, err := assembleEngine()
	if err != nil {
		return err
	}

	addr := fmt.Sprintf("%s:%d",
		viper.GetString("server.host"),
		serverPort(),
	)

	srv := New(addr, engine)

	listenErr := make(chan error, 1)
	go func() {
		slog.Debug("Server starting", "addr", addr)
		err := srv.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			listenErr <- err
			return
		}
		listenErr <- nil
	}()

	select {
	case err := <-listenErr:
		// Listener exited before ctx cancellation (e.g. port already in
		// use). Nothing to shut down.
		if err != nil {
			return fmt.Errorf("server listener: %w", err)
		}
		return nil
	case <-ctx.Done():
		slog.Debug("Server shutdown requested", "reason", ctx.Err())
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("server shutdown: %w", err)
	}

	// Drain the listener goroutine result (always nil at this point).
	<-listenErr
	slog.Debug("Server stopped")
	return nil
}

// assembleEngine builds the gin.Engine with the standard middleware stack
// and the documented router groups (/stats, /healthz, /ping).
//
// Kept package-private so external callers cannot depend on the specific
// Engine layout; tests use the same package to access it.
func assembleEngine() (*gin.Engine, error) {
	s := gin.Default()
	if err := s.SetTrustedProxies(TrustedProxies()); err != nil {
		return nil, fmt.Errorf("set trusted proxies: %w", err)
	}
	s.RemoteIPHeaders = []string{"X-Real-IP", "X-Forwarded-For"}
	// Engine-level Use covers unmatched routes, so a 404 still emits
	// http_requests{route="unmatched",status="404"} before the body is written.
	service := viper.GetString("APP_NAME")
	if service == "" {
		service = "gosdk"
	}
	s.Use(mw.RequestMetric(service))
	s.Use(mw.CorrelationID())
	s.Use(mw.Helmet())

	router.Default(s)
	router.HealthRouterGroup(s)
	router.PingRouterGroup(s)

	return s, nil
}

// New returns a net/http server for a gin engine with Default timeouts.
// Handler is engine.Handler(), so UseH2C still wraps the engine.
func New(addr string, engine *gin.Engine) *http.Server {
	srv := &http.Server{
		Addr:    addr,
		Handler: engine.Handler(),
	}
	Default(srv)
	return srv
}

// Default sets the default read and idle timeouts on a native http.Server.
// WriteTimeout stays 0: net/http starts it when the request headers finish
// and it covers the handler plus the response body, so a non-zero value
// cuts off image downloads and other long writes. Set a custom write
// deadline after Default, or per request via http.ResponseController.
func Default(srv *http.Server) {
	srv.ReadHeaderTimeout = DEFAULT_READ_HEADER_TIMEOUT
	srv.ReadTimeout = DEFAULT_READ_TIMEOUT
	srv.IdleTimeout = DEFAULT_IDLE_TIMEOUT
	srv.WriteTimeout = 0
}

// TrustedProxies returns the CIDRs from KEY_TRUSTED_PROXIES, or
// DEFAULT_TRUSTED_PROXIES when unset; a comma-separated string (the .env /
// OS env form) is split. Services building their own gin.Engine pass it to
// SetTrustedProxies so every engine shares one default.
func TrustedProxies() []string {
	if !viper.IsSet(KEY_TRUSTED_PROXIES) {
		return DEFAULT_TRUSTED_PROXIES
	}
	var out []string
	for _, v := range viper.GetStringSlice(KEY_TRUSTED_PROXIES) {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func serverPort() int {
	port := viper.GetInt("server.port")
	if port == 0 {
		return defaultServerPort
	}
	return port
}
