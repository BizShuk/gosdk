# Layers (MVC)

Gin is the default HTTP framework. A web service uses this layout and no other:

```tree
main.go                  # cmd.Execute() only
cmd/
  root.go
  web.go                 # WebCmd — the trigger: wire concretes, build the engine, serve
  serve.go               # ServeCmd — the trigger instead of web.go when the backend is its own server (see Trigger)
  web/                   # only when `web` has subcommands, one file per verb
    routes.go            #   RoutesCmd — print the route table
handler/
  route/
    route.go             # package route — backend router: New(Handlers) *gin.Engine; the only file that knows URLs
  web/                   # package web — frontend source + the server that serves its build
    web.go               #   //go:embed dist; Register(r) mounts assets + SPA fallback
    package.json         #   frontend toolchain (vite); `npm run build` → dist/
    src/                 #   frontend source
    dist/                #   build output, embedded into the binary
  middleware/
    auth.go              # package middleware — project gin.HandlerFunc
  user/                  # package user — one directory per domain
    handler.go           #   Handler, New, the service interface it consumes
    get.go               #   one file per action
svc/
  user/                  # package user — domain rules + every outgoing call (gorm, upstream HTTP, queue)
    service.go
model/
  app.go                 # APP_NAME — app name, config dir, identity audience
  user.go                # package model — structs shared across layers
```

| Layer | Package | Does | Must not import |
| ----- | ------- | ---- | --------------- |
| Trigger | `cmd/web.go`, or `cmd/serve.go` for a separate backend | `db.Init`, identity verifier, construct svc → handler, `route.New`, run `http.Server` | — (the only place concretes are wired) |
| Route | `handler/route` | engine, global middleware, gosdk routers, per-group auth / plan gates, `METHOD path → handler` | `svc/`, gorm |
| Web | `handler/web` | frontend source; embed its build and serve static assets + SPA fallback | `svc/`, `handler/<domain>`, gorm |
| Middleware | `handler/middleware` | cross-cutting `gin.HandlerFunc`; deps via constructor params | `handler/<domain>`, `svc/` |
| Handler | `handler/<domain>` | bind + validate request, read claims, call svc, map error → status, render | gorm, DB drivers, viper, `http.Client` |
| Service | `svc/<domain>` | business rules, persistence, outgoing requests | gin, `handler/`, identity claims |
| Model | `model/` | structs, JSON (snake_case) + gorm tags | any project package |

Arrows point one way: `cmd → handler/route → handler/web | handler/<domain> → svc/<domain> → model`. `otelgin.Middleware(model.APP_NAME)` (`go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin`), `gosdk/mw` (`CorrelationID`, `Helmet`), and `gosdk/router` (`/robots.txt`, `/healthz`, `/ping`, `/stats`) are used as-is from `route`; `handler/middleware` holds only what the project adds. `model` stays one package unless >30 types, then split by domain.

## Middleware — auth via identity

Who is calling is answered by `github.com/bizshuk/identity/sdk/client-go` (skill `identity-sdk`): tokens are verified **locally** against cached JWKS, never by calling identity per request.

- API-only service (callers send `Authorization: Bearer`): use `ginmw.RequireAuth(verifier)` directly in `route` — **no** file in `handler/middleware`.
- Service that also serves browsers (the `identity_token` cookie on `.shuks.dev`): `ginmw.RequireAuth` reads only the header, so the project adds this:

```go
// handler/middleware/auth.go
package middleware

// Auth verifies the caller whether the token arrives as a bearer header or
// as the identity cookie. Claims go under ginmw's key, so ginmw.ClaimsFrom,
// RequirePlanOn and RequireFreshAuth chain after it unchanged.
func Auth(verifier *identity.Verifier) gin.HandlerFunc {
    return func(c *gin.Context) {
        claims, err := verifier.Verify(c.Request.Context(), identity.TokenFromRequest(c.Request))
        switch {
        case errors.Is(err, identity.ErrInsufficientAssurance):
            // a 401 without a challenge leaves the client retrying the same token forever
            c.Header("WWW-Authenticate", identity.StepUpChallenge(verifier.Requires(), 0))
            c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "insufficient_user_authentication"})
        case errors.Is(err, identity.ErrRevoked):
            c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "token revoked"})
        case err != nil:
            c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid token"})
        default:
            c.Set(ginmw.CLAIMS_CONTEXT_KEY, claims)
            c.Next()
        }
    }
}
```

The middleware only verifies. Plan / role / fresh-auth gates are `ginmw.RequirePlanOn` / `RequireRoleOf` / `RequireFreshAuth` attached in `route`; `403` (valid identity, not entitled) comes from those, never from here. Browser renewal (`identity_hint` → `/auth/refresh`) and start-up reconciliation against `/.well-known/identity-configuration`: `identity-sdk`.

## Handler

The interface lives **where consumed**; sentinels live in the owning `svc`. Identity comes from the claims the middleware stored — never from a raw header — and reaches svc as a plain uid:

```go
// handler/user/handler.go
package user

type service interface {
    Get(ctx context.Context, id string) (*model.User, error)
}

type Handler struct{ svc service }

func New(svc service) *Handler { return &Handler{svc: svc} }

// handler/user/get.go
func (h *Handler) Me(c *gin.Context) {
    claims, ok := ginmw.ClaimsFrom(c)
    if !ok {
        c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthenticated"})
        return
    }
    u, err := h.svc.Get(c.Request.Context(), claims.UID())
    switch {
    case errors.Is(err, usersvc.ErrNotFound):
        c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
    case err != nil:
        slog.ErrorContext(c, "get user", "uid", claims.UID(), "correlation_id", mw.GetCorrelationID(c), "err", err)
        c.JSON(http.StatusInternalServerError, gin.H{"error": "internal"})
    default:
        c.JSON(http.StatusOK, u)
    }
}
```

Request structs: `c.ShouldBindJSON` then `Validate()` built on `gosdk/validator`. HTTP status mapping and error logging happen **only** in the handler. Every error path that returns `5xx` (or unexpected `err`) **must** log via `slog.ErrorContext(c, ..., "correlation_id", mw.GetCorrelationID(c), "err", err)` before responding with a generic error body (never swallow `err` into `{"error": "internal"}` silently).

## Service

```go
// svc/user/service.go
package user

var ErrNotFound = errors.New("user not found")

type Service struct {
    db     *gorm.DB
    client *http.Client // one per upstream, see http.md
}

func New(db *gorm.DB, client *http.Client) *Service { return &Service{db: db, client: client} }
```

Takes `*gorm.DB`, never calls `db.Init()`. Takes a uid, never `*model.Claims` — svc stays callable from CLI and jobs where no token exists. Wrap at the boundary (`fmt.Errorf("user.Get: %w", err)`). `ctx` is the first I/O param; never store it on a struct.

## Route

```go
// handler/route/route.go
package route

type Handlers struct {
    Auth gin.HandlerFunc
    User *user.Handler
}

func New(h Handlers) (*gin.Engine, error) {
    r := gin.New() // not gin.Default — its logger bypasses slog
    // client IP: TRUSTED_PROXIES (default loopback + LAN) via gosdk/server
    if err := r.SetTrustedProxies(server.TrustedProxies()); err != nil {
        return nil, fmt.Errorf("trusted proxies: %w", err)
    }
    r.RemoteIPHeaders = []string{"X-Real-IP", "X-Forwarded-For"}
    r.Use(gin.Recovery(), otelgin.Middleware(model.APP_NAME), mw.CorrelationID(), mw.Helmet())
    if err := router.Robots(r,
        router.UserAgent("*"),
        router.Disallow("/"),
    ); err != nil {
        return nil, err
    }
    router.HealthRouterGroup(r) // public
    router.PingRouterGroup(r)

    api := r.Group("/api/v1", h.Auth)
    api.GET("/me", h.User.Me)
    api.POST("/export", ginmw.RequirePlanOn(model.APP_NAME, "pro"), h.User.Export)

    web.Register(r) // frontend last: NoRoute fallback
    return r, nil
}
```

`router.Robots` answers `GET` and `HEAD /robots.txt` with `text/plain; charset=utf-8`. Each option is one line, in order: `Comment`, `UserAgent`, `Allow`, `Disallow`, `Sitemap`. `Allow` and `Disallow` belong to the latest `UserAgent`. The next `UserAgent`, `Comment`, or `Sitemap` after a rule starts a new block. `Sitemap` is an absolute `http` or `https` URL. No options, a rule before any `UserAgent`, or a sitemap that is not absolute returns an error and registers nothing. Register it before auth and before `web.Register`. A new service stays closed with `UserAgent("*")` and `Disallow("/")`. To open paths:

```go
router.Robots(r,
    router.UserAgent("*"),
    router.Disallow("/admin/"),
    router.Disallow("/private/"),
    router.Allow("/admin/public-info.html"),
    router.UserAgent("Googlebot"),
    router.Disallow("/temp/"),
    router.Sitemap("https://<service>.shuks.dev/sitemap.xml"),
)
```

`TRUSTED_PROXIES` defaults to loopback + private ranges (RFC 1918, `fc00::/7`), so same-host Nginx, LAN proxies and Docker bridges yield the real `c.ClientIP()` with no config. Narrow it with comma-separated CIDRs; `""` trusts none. Never hand-roll the list — read it through `server.TrustedProxies()`. Nginx must overwrite the header (`proxy_set_header X-Real-IP $remote_addr;`), or clients spoof it.

## Web — frontend and its server

`handler/web` owns the frontend end to end: source, toolchain, and the Go code that serves the build. The frontend talks to the backend only through `/api/v1` — it never shares Go types or reaches into `handler/<domain>`.

```go
// handler/web/web.go
package web

//go:embed all:dist
var dist embed.FS

// Register serves the built frontend; unknown non-API paths fall back to index.html.
func Register(r *gin.Engine) {
    files, _ := fs.Sub(dist, "dist")
    static := http.FileServer(http.FS(files))
    r.NoRoute(func(c *gin.Context) {
        if strings.HasPrefix(c.Request.URL.Path, "/api/") {
            c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
            return
        }
        if _, err := fs.Stat(files, strings.TrimPrefix(c.Request.URL.Path, "/")); err != nil {
            c.Request.URL.Path = "/" // SPA route → index.html
        }
        static.ServeHTTP(c.Writer, c.Request)
    })
}
```

`route.New` calls `web.Register(r)` last, after every API group. Build order: `npm --prefix handler/web run build` before `go build` (embed fails on a missing `dist/`); commit a placeholder `dist/index.html` or build it in the Dockerfile's node stage. Dev: run vite with `server.proxy['/api']` pointing at the Go port, so there is no CORS.

## Trigger

Which command starts what:

| Servers | `cmd/serve.go` (`ServeCmd`) | `cmd/web.go` (`WebCmd`) |
| ------- | --------------------------- | ----------------------- |
| One process, API + embedded pages | — | everything below |
| API only | everything below | — |
| Backend and frontend run separately | backend: everything below | frontend only: serves the build, forwards `/api/` to the backend |

A backend started as `dev:api` is always `serve`, even if it also embeds the frontend build. With both commands, `cmd/web.go` opens no database and builds no svc; each server has its own port:

```go
// cmd/web.go — frontend server, only when cmd/serve.go runs the backend
RunE: func(c *cobra.Command, args []string) error {
    backend, err := url.Parse(viper.GetString("api_base_url"))
    if err != nil {
        return err
    }
    r := gin.New()
    r.Use(gin.Recovery())
    if err := router.Robots(r, router.UserAgent("*"), router.Disallow("/")); err != nil {
        return err
    }
    r.Any("/api/*path", gin.WrapH(httputil.NewSingleHostReverseProxy(backend)))
    web.Register(r)
    // same http.Server + shutdown as below, on web_port
}
```

The full trigger, shown as `web`; for a separate backend the same body goes in `cmd/serve.go` with `Use: "serve"`:

```go
// cmd/web.go
const IDENTITY_BASE = "https://identity.shuks.dev"

var WebCmd = &cobra.Command{
    Use: "web", Short: "Start the HTTP server",
    RunE: func(c *cobra.Command, args []string) error {
        ctx, stop := signal.NotifyContext(c.Context(), os.Interrupt, syscall.SIGTERM)
        defer stop()

        if err := db.Init(); err != nil {
            return err
        }

        // tracing: no-op when OTEL_EXPORTER_OTLP_TRACES_ENDPOINT is unset
        shutdownTrace, err := initTracer(ctx, model.APP_NAME)
        if err != nil {
            return err
        }
        defer shutdownTrace(context.Background())

        // process-wide: one verifier, one JWKS cache, one revocation feed
        outbound := client.New(client.WithUserAgent(model.APP_NAME + "/1"))
        revocations := identity.NewRevocationCache(IDENTITY_BASE+"/v1/revocations", outbound)
        go revocations.Watch(ctx)
        keys := identity.NewRemoteKeySource(IDENTITY_BASE+"/.well-known/jwks.json", outbound)
        verifier := identity.NewVerifier(keys, IDENTITY_BASE, model.APP_NAME).WithRevocations(revocations)

        users := usersvc.New(db.Default.DB(), &http.Client{Timeout: 10 * time.Second})
        engine, err := route.New(route.Handlers{
            Auth: middleware.Auth(verifier),
            User: user.New(users),
        })
        if err != nil {
            return err
        }

        srv := server.New(fmt.Sprintf(":%d", viper.GetInt("port")), engine)
        go func() { <-ctx.Done(); srv.Shutdown(context.Background()) }()
        if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
            return err
        }
        return nil
    },
}
```

`server.New` returns the `*http.Server` for that gin engine.
`server.Default` sets `ReadHeaderTimeout` 10s, `ReadTimeout` 30s
and `IdleTimeout` 1m, and leaves `WriteTimeout` at 0 so image
downloads are not cut off. See [http.md](http.md).

`model.APP_NAME` (also passed to `config.WithAppName`) is the identity **audience** — it must match the service's entry in identity's `SERVICES`, or every token fails as `invalid token`. A verifier per request refetches JWKS every call; build it here once. Without `revocations.Watch` a suspended user keeps access for a full token TTL.

`handler/user` and `svc/user` are both `package user`: import the handler side bare, alias the service side `<domain>svc` (`usersvc`). `web` only serves — migrations, seed, and route listing are subcommands under `cmd/web/` (two-layer rule in [cli.md](cli.md)). `RoutesCmd` builds the same engine with `route.New` and prints `engine.Routes()`.

≤4 deps: constructor params; 5+: options struct; many knobs: `...Option`.

## Tests

Same package `_test.go`. Handler — fake `service`, put claims on the context with `c.Set(ginmw.CLAIMS_CONTEXT_KEY, &idmodel.Claims{…})` (`idmodel` = `identity/model`), drive it with `httptest.NewRecorder`; never mint real tokens for handler tests. Middleware — a verifier over a static key source, pinning the five rejections `identity-sdk` lists (expired, foreign key, wrong audience, revoked, insufficient assurance) plus bearer-vs-cookie. Service — sqlite `:memory:` `*gorm.DB`, `httptest.Server` for upstreams. Validation — table-driven.
