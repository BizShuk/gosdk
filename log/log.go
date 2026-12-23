package log

import (
	"context"
	"io"
	"log/slog"
	"os"

	"github.com/bizshuk/gosdk/v2/config"
)

// init 在套件載入時依 LOG_LEVEL / LOG_FORMAT 把 slog 預設 logger 接到
// stdout 與 stderr. 此時還沒有 app config dir, 所以還沒有檔案.
func init() {
	configure(nil)
}

// Init 在 config.Default 之後重設 slog. stdout / stderr 分流維持不變,
// 另外把每一筆 log 追加到 <app config>/logs/YYYY-MM-DD.log.
// 沒有 app config dir (沒設 app name 也沒 WithConfigDir) 時只留 stdout / stderr.
// 呼叫端在換日後的第一筆寫入會開新檔, 並刪除早於 7 個日曆日的 YYYY-MM-DD.log.
func Init() {
	var w io.Writer
	if dir := config.GetAppConfigDir(); dir != "" {
		if currentFile != nil {
			_ = currentFile.Close()
		}
		currentFile = &dailyFile{dir: config.GetAppLogsDir()}
		w = currentFile
	}
	configure(w)
}

func configure(file io.Writer) {
	level := GetLogLevel()
	format := parseFormat(os.Getenv("LOG_FORMAT"))
	opts := &slog.HandlerOptions{Level: level}

	stdoutH, stderrH := newPair(os.Stdout, os.Stderr, format, opts)
	console := &LevelSplitHandler{stdoutHandler: stdoutH, stderrHandler: stderrH}
	if file == nil {
		slog.SetDefault(slog.New(console))
		return
	}
	fileH, _ := newPair(file, file, format, opts)
	slog.SetDefault(slog.New(&fanout{handlers: []slog.Handler{console, fileH}}))
}

func newPair(stdout, stderr io.Writer, format string, opts *slog.HandlerOptions) (slog.Handler, slog.Handler) {
	if format == "json" {
		return slog.NewJSONHandler(stdout, opts), slog.NewJSONHandler(stderr, opts)
	}
	return slog.NewTextHandler(stdout, opts), slog.NewTextHandler(stderr, opts)
}

// fanout 把同一筆 record 交給每個 handler. 任一失敗不擋其餘 handler.
type fanout struct {
	handlers []slog.Handler
}

func (h *fanout) Enabled(ctx context.Context, level slog.Level) bool {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (h *fanout) Handle(ctx context.Context, r slog.Record) error {
	var first error
	for i, handler := range h.handlers {
		rec := r
		if i < len(h.handlers)-1 {
			rec = r.Clone()
		}
		if err := handler.Handle(ctx, rec); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (h *fanout) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		next[i] = handler.WithAttrs(attrs)
	}
	return &fanout{handlers: next}
}

func (h *fanout) WithGroup(name string) slog.Handler {
	next := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		next[i] = handler.WithGroup(name)
	}
	return &fanout{handlers: next}
}
