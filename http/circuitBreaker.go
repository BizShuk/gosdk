package http

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/spf13/viper"
)

// Default circuit breaker settings.
const (
	DEFAULT_CIRCUIT_WINDOW        = 60 * time.Second
	DEFAULT_CIRCUIT_RESET_TIMEOUT = 30 * time.Second
	DEFAULT_CIRCUIT_FAILURE_RATE  = 0.30
	DEFAULT_CIRCUIT_MIN_REQUESTS  = 10
)

// ErrCircuitOpen is returned when the circuit breaker rejects a request in the Open state.
var ErrCircuitOpen = errors.New("http: circuit breaker is open")

// CircuitState represents the state of a CircuitBreaker.
type CircuitState int

const (
	StateClosed CircuitState = iota
	StateOpen
	StateHalfOpen
)

func (s CircuitState) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateOpen:
		return "open"
	case StateHalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

type circuitGroupContextKey struct{}

// WithCircuitGroup returns a context carrying a normalized logical breaker
// group. Blank groups leave ctx unchanged.
func WithCircuitGroup(ctx context.Context, group string) context.Context {
	group = normalizeCircuitGroup(group)
	if group == "" {
		return ctx
	}
	return context.WithValue(ctx, circuitGroupContextKey{}, group)
}

// CircuitGroupFromContext extracts the logical circuit group from ctx.
func CircuitGroupFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	group, _ := ctx.Value(circuitGroupContextKey{}).(string)
	return normalizeCircuitGroup(group)
}

func normalizeCircuitGroup(group string) string {
	return strings.ToLower(strings.TrimSpace(group))
}

type circuitOutcomeKind uint8

const (
	circuitOutcomeNeutral circuitOutcomeKind = iota
	circuitOutcomeSuccess
	circuitOutcomeFailure
)

type circuitOutcome struct {
	at     time.Time
	failed bool
}

type circuitBreakerOptions struct {
	window               time.Duration
	failureThreshold     int
	failureRateThreshold float64
	minimumRequests      int
	resetTimeout         time.Duration
	now                  func() time.Time
}

// CircuitBreakerOption configures NewCircuitBreaker.
type CircuitBreakerOption func(*circuitBreakerOptions)

// WithCircuitWindow sets the rolling retention window for recorded outcomes.
func WithCircuitWindow(d time.Duration) CircuitBreakerOption {
	return func(o *circuitBreakerOptions) { o.window = d }
}

// WithFailureThreshold enables count-based tripping after n failures in window.
func WithFailureThreshold(n int) CircuitBreakerOption {
	return func(o *circuitBreakerOptions) { o.failureThreshold = n }
}

// WithFailureRate configures rolling failure-rate tripping when count threshold is 0.
func WithFailureRate(rate float64, minimumRequests int) CircuitBreakerOption {
	return func(o *circuitBreakerOptions) {
		o.failureRateThreshold = rate
		o.minimumRequests = minimumRequests
	}
}

// WithResetTimeout sets how long an Open breaker waits before allowing a HalfOpen probe.
func WithResetTimeout(d time.Duration) CircuitBreakerOption {
	return func(o *circuitBreakerOptions) { o.resetTimeout = d }
}

func withCircuitClock(now func() time.Time) CircuitBreakerOption {
	return func(o *circuitBreakerOptions) { o.now = now }
}

// CircuitBreaker implements count-based and rolling failure-rate circuit breaking.
type CircuitBreaker struct {
	window               time.Duration
	failureThreshold     int
	failureRateThreshold float64
	minimumRequests      int
	resetTimeout         time.Duration

	state         CircuitState
	outcomes      []circuitOutcome
	openedAt      time.Time
	probeInFlight bool
	now           func() time.Time
	mu            sync.Mutex
}

// NewCircuitBreaker constructs a CircuitBreaker configured via options.
// Implicit viper overrides: gosdk.circuit_breaker.window,
// gosdk.circuit_breaker.failure_threshold, gosdk.circuit_breaker.failure_rate,
// gosdk.circuit_breaker.minimum_requests, gosdk.circuit_breaker.reset_timeout.
func NewCircuitBreaker(opts ...CircuitBreakerOption) *CircuitBreaker {
	cfg := circuitBreakerOptions{
		window:               DEFAULT_CIRCUIT_WINDOW,
		failureRateThreshold: DEFAULT_CIRCUIT_FAILURE_RATE,
		minimumRequests:      DEFAULT_CIRCUIT_MIN_REQUESTS,
		resetTimeout:         DEFAULT_CIRCUIT_RESET_TIMEOUT,
		now:                  time.Now,
	}
	if viper.IsSet("gosdk.circuit_breaker.window") {
		cfg.window = viper.GetDuration("gosdk.circuit_breaker.window")
	}
	if viper.IsSet("gosdk.circuit_breaker.failure_threshold") {
		cfg.failureThreshold = viper.GetInt("gosdk.circuit_breaker.failure_threshold")
	}
	if viper.IsSet("gosdk.circuit_breaker.failure_rate") {
		cfg.failureRateThreshold = viper.GetFloat64("gosdk.circuit_breaker.failure_rate")
	}
	if viper.IsSet("gosdk.circuit_breaker.minimum_requests") {
		cfg.minimumRequests = viper.GetInt("gosdk.circuit_breaker.minimum_requests")
	}
	if viper.IsSet("gosdk.circuit_breaker.reset_timeout") {
		cfg.resetTimeout = viper.GetDuration("gosdk.circuit_breaker.reset_timeout")
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.window <= 0 {
		cfg.window = DEFAULT_CIRCUIT_WINDOW
	}
	if cfg.resetTimeout <= 0 {
		cfg.resetTimeout = DEFAULT_CIRCUIT_RESET_TIMEOUT
	}
	if cfg.failureThreshold <= 0 {
		if cfg.failureRateThreshold <= 0 {
			cfg.failureRateThreshold = DEFAULT_CIRCUIT_FAILURE_RATE
		}
		if cfg.minimumRequests <= 0 {
			cfg.minimumRequests = DEFAULT_CIRCUIT_MIN_REQUESTS
		}
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}

	return &CircuitBreaker{
		window:               cfg.window,
		failureThreshold:     cfg.failureThreshold,
		failureRateThreshold: cfg.failureRateThreshold,
		minimumRequests:      cfg.minimumRequests,
		resetTimeout:         cfg.resetTimeout,
		state:                StateClosed,
		now:                  cfg.now,
	}
}

// Allow reports whether a request may proceed. After resetTimeout, an Open
// breaker grants exactly one HalfOpen probe.
func (cb *CircuitBreaker) Allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	now := cb.now()
	switch cb.state {
	case StateClosed:
		cb.pruneLocked(now)
		return true
	case StateOpen:
		if now.Sub(cb.openedAt) < cb.resetTimeout {
			return false
		}
		cb.state = StateHalfOpen
		cb.probeInFlight = true
		return true
	case StateHalfOpen:
		if cb.probeInFlight {
			return false
		}
		cb.probeInFlight = true
		return true
	default:
		return false
	}
}

// RecordSuccess records one logical request as an availability success.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.record(circuitOutcomeSuccess)
}

// RecordFailure records one logical request as an availability failure.
func (cb *CircuitBreaker) RecordFailure() {
	cb.record(circuitOutcomeFailure)
}

// RecordNeutral records a neutral outcome (e.g. caller cancellation) so any
// half-open probe slot is released without penalizing a closed breaker.
func (cb *CircuitBreaker) RecordNeutral() {
	cb.record(circuitOutcomeNeutral)
}

func (cb *CircuitBreaker) record(kind circuitOutcomeKind) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	now := cb.now()
	cb.pruneLocked(now)

	switch cb.state {
	case StateHalfOpen:
		cb.probeInFlight = false
		if kind == circuitOutcomeSuccess {
			cb.state = StateClosed
			cb.outcomes = nil
			cb.openedAt = time.Time{}
			return
		}
		if kind == circuitOutcomeFailure {
			cb.outcomes = append(cb.outcomes, circuitOutcome{at: now, failed: true})
		}
		cb.state = StateOpen
		cb.openedAt = now
	case StateOpen:
		return
	case StateClosed:
		if kind == circuitOutcomeNeutral {
			return
		}
		cb.outcomes = append(cb.outcomes, circuitOutcome{
			at:     now,
			failed: kind == circuitOutcomeFailure,
		})
		if cb.shouldOpenLocked() {
			cb.state = StateOpen
			cb.openedAt = now
		}
	}
}

func (cb *CircuitBreaker) pruneLocked(now time.Time) {
	if cb.window <= 0 || len(cb.outcomes) == 0 {
		return
	}
	cutoff := now.Add(-cb.window)
	firstActive := 0
	for firstActive < len(cb.outcomes) && cb.outcomes[firstActive].at.Before(cutoff) {
		firstActive++
	}
	if firstActive == 0 {
		return
	}
	copy(cb.outcomes, cb.outcomes[firstActive:])
	cb.outcomes = cb.outcomes[:len(cb.outcomes)-firstActive]
}

func (cb *CircuitBreaker) shouldOpenLocked() bool {
	failures := cb.failuresLocked()
	if cb.failureThreshold > 0 {
		return failures >= cb.failureThreshold
	}
	if cb.minimumRequests <= 0 || len(cb.outcomes) < cb.minimumRequests {
		return false
	}
	return float64(failures)/float64(len(cb.outcomes)) >= cb.failureRateThreshold
}

func (cb *CircuitBreaker) failuresLocked() int {
	failures := 0
	for _, outcome := range cb.outcomes {
		if outcome.failed {
			failures++
		}
	}
	return failures
}

// State returns the current breaker state.
func (cb *CircuitBreaker) State() CircuitState {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	return cb.state
}

// Failures returns the active-window failure count.
func (cb *CircuitBreaker) Failures() int {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.pruneLocked(cb.now())
	return cb.failuresLocked()
}

// Samples returns the active-window outcome count.
func (cb *CircuitBreaker) Samples() int {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.pruneLocked(cb.now())
	return len(cb.outcomes)
}

type circuitBreakerMiddlewareOptions struct {
	breakerOpts []CircuitBreakerOption
	keyFn       func(*http.Request) string
	isFailure   func(*http.Response, error) bool
	onRejected  func(*http.Request)
	onOutcome   func(req *http.Request, resp *http.Response, err error, failed bool)
}

// CircuitBreakerMiddlewareOption configures NewCircuitBreakerMiddleware.
type CircuitBreakerMiddlewareOption func(*circuitBreakerMiddlewareOptions)

// WithBreakerOptions forwards CircuitBreakerOption values to each created breaker.
func WithBreakerOptions(opts ...CircuitBreakerOption) CircuitBreakerMiddlewareOption {
	return func(o *circuitBreakerMiddlewareOptions) {
		o.breakerOpts = append(o.breakerOpts, opts...)
	}
}

// WithBreakerKey overrides how requests map to breaker instances. Defaults to
// normalized authority + optional CircuitGroupFromContext.
func WithBreakerKey(fn func(*http.Request) string) CircuitBreakerMiddlewareOption {
	return func(o *circuitBreakerMiddlewareOptions) { o.keyFn = fn }
}

// WithIsFailure overrides how responses/errors are classified as availability
// failures. Defaults to transport errors or 429 / 5xx status codes.
func WithIsFailure(fn func(*http.Response, error) bool) CircuitBreakerMiddlewareOption {
	return func(o *circuitBreakerMiddlewareOptions) { o.isFailure = fn }
}

// WithOnBreakerRejected registers a hook invoked when a request is rejected by an open breaker.
func WithOnBreakerRejected(fn func(*http.Request)) CircuitBreakerMiddlewareOption {
	return func(o *circuitBreakerMiddlewareOptions) { o.onRejected = fn }
}

// WithOnBreakerOutcome registers a hook invoked after a permitted request completes.
func WithOnBreakerOutcome(fn func(req *http.Request, resp *http.Response, err error, failed bool)) CircuitBreakerMiddlewareOption {
	return func(o *circuitBreakerMiddlewareOptions) { o.onOutcome = fn }
}

// NewCircuitBreakerMiddleware returns a RoundTripper middleware enforcing
// per-key circuit breaking (isolated by authority + optional context group).
func NewCircuitBreakerMiddleware(opts ...CircuitBreakerMiddlewareOption) Middleware {
	cfg := circuitBreakerMiddlewareOptions{
		keyFn:     defaultBreakerKey,
		isFailure: defaultIsBreakerFailure,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.keyFn == nil {
		cfg.keyFn = defaultBreakerKey
	}
	if cfg.isFailure == nil {
		cfg.isFailure = defaultIsBreakerFailure
	}

	var mu sync.Mutex
	breakers := make(map[string]*CircuitBreaker)
	breakerFor := func(key string) *CircuitBreaker {
		mu.Lock()
		defer mu.Unlock()
		if b, ok := breakers[key]; ok {
			return b
		}
		b := NewCircuitBreaker(cfg.breakerOpts...)
		breakers[key] = b
		return b
	}

	return func(next http.RoundTripper) http.RoundTripper {
		return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			breaker := breakerFor(cfg.keyFn(req))
			if !breaker.Allow() {
				if cfg.onRejected != nil {
					cfg.onRejected(req)
				}
				return nil, ErrCircuitOpen
			}

			resp, err := next.RoundTrip(req)
			// Caller-initiated cancellations stay neutral for closed breakers,
			// while half-open probes still need to release probeInFlight.
			if err != nil && req.Context().Err() != nil {
				breaker.record(circuitOutcomeNeutral)
				if cfg.onOutcome != nil {
					cfg.onOutcome(req, resp, err, false)
				}
				return resp, err
			}

			failed := cfg.isFailure(resp, err)
			if failed {
				breaker.RecordFailure()
			} else {
				breaker.RecordSuccess()
			}
			if cfg.onOutcome != nil {
				cfg.onOutcome(req, resp, err, failed)
			}
			return resp, err
		})
	}
}

func defaultBreakerKey(req *http.Request) string {
	if req == nil || req.URL == nil {
		return ""
	}
	authority := strings.ToLower(strings.TrimSpace(req.URL.Host))
	group := CircuitGroupFromContext(req.Context())
	if group == "" {
		return authority
	}
	return authority + "|" + group
}

func defaultIsBreakerFailure(resp *http.Response, err error) bool {
	if err != nil {
		return true
	}
	if resp == nil {
		return true
	}
	return IsRetryableStatus(resp.StatusCode)
}
