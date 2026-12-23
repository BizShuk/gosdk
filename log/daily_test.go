package log

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bizshuk/gosdk/v2/config"
)

func TestDailyFileRotatesAndPrunes(t *testing.T) {
	dir := t.TempDir()
	prev := now
	t.Cleanup(func() { now = prev })

	day := time.Date(2026, 12, 24, 15, 0, 0, 0, time.Local)
	now = func() time.Time { return day }

	w := &dailyFile{dir: dir}
	t.Cleanup(func() { _ = w.Close() })

	old := time.Date(2026, 12, 17, 0, 0, 0, 0, time.Local) // 第 8 天, 應刪
	keep := time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local)
	for _, stamp := range []time.Time{old, keep} {
		path := filepath.Join(dir, stamp.Format(dayLayout)+".log")
		if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := w.Write([]byte("today\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-12-17.log")); !os.IsNotExist(err) {
		t.Fatalf("2026-12-17.log still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-12-18.log")); err != nil {
		t.Fatalf("2026-12-18.log: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Fatalf("notes.txt: %v", err)
	}

	day = day.AddDate(0, 0, 1)
	if _, err := w.Write([]byte("next\n")); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "2026-12-25.log"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "next\n" {
		t.Fatalf("next day file = %q", body)
	}
	today, err := os.ReadFile(filepath.Join(dir, "2026-12-24.log"))
	if err != nil {
		t.Fatal(err)
	}
	if string(today) != "today\n" {
		t.Fatalf("today file = %q", today)
	}
}

func TestInitWritesAppLogsDir(t *testing.T) {
	dir := t.TempDir()
	prevDir := config.GetConfigDir()
	prevNow := now
	t.Cleanup(func() {
		config.SetConfigDir(prevDir)
		now = prevNow
		configure(nil)
	})
	config.SetConfigDir(dir)
	now = func() time.Time { return time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC) }

	Init()
	slog.Info("landed-in-file", "k", "v")

	body, err := os.ReadFile(filepath.Join(dir, "logs", "2026-12-24.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "landed-in-file") {
		t.Fatalf("file log = %q", body)
	}
}
