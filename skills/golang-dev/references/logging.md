# Logging

```go
config.Default(config.WithAppName("myapp"))
log.Init() // stdout/stderr, and <config>/logs/YYYY-MM-DD.log kept 7 days
slog.Info("server started", "port", 8080)
slog.Error("query failed", "err", err)
```

| Key | Values | Default |
| --- | ------ | ------- |
| `LOG_LEVEL` | `debug` / `info` / `warn` / `error` | `info` |
| `LOG_FORMAT` | `text` / `json` | `text` |

Package-level `slog.*` with `"k", v` pairs. No `log.Info` / `log.Errorf` wrappers, no printf, no zap. Re-call `log.Init()` after config reload. Child logger: `slog.With("request_id", id)`.

Every HTTP error handler returning `5xx` (or any unexpected `err`) **must** log before writing the response:

```go
slog.ErrorContext(c, "<op>", "correlation_id", mw.GetCorrelationID(c), "err", err)
c.JSON(http.StatusInternalServerError, gin.H{"error": "internal"})
```

Do not swallow `err` silently into a generic `{"error": "internal"}` response.
