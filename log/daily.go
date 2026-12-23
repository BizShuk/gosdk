package log

import (
	"os"
	"path/filepath"
	"sync"
	"time"
)

// retainDays 是 logs/ 裡 YYYY-MM-DD.log 保留的日曆日數, 含今天.
const retainDays = 7

const dayLayout = "2006-01-02"

// now 讓測試把換日與清理固定在某一天.
var now = time.Now

var currentFile *dailyFile

// dailyFile 把寫入追加到 dir/YYYY-MM-DD.log, 日期變了就換檔並清掉過期檔.
type dailyFile struct {
	dir string

	mu   sync.Mutex
	day  string
	file *os.File
}

func (d *dailyFile) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	day := now().Format(dayLayout)
	if d.file == nil || d.day != day {
		if err := d.rotate(day); err != nil {
			return 0, err
		}
	}
	return d.file.Write(p)
}

func (d *dailyFile) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.file == nil {
		return nil
	}
	err := d.file.Close()
	d.file = nil
	return err
}

func (d *dailyFile) rotate(day string) error {
	if d.file != nil {
		_ = d.file.Close()
		d.file = nil
	}
	if err := os.MkdirAll(d.dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(d.dir, day+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	d.file = f
	d.day = day
	d.prune(day)
	return nil
}

// prune 刪除檔名日期早於今天往回 retainDays 的 YYYY-MM-DD.log.
// 其他檔名留著, 這個目錄可能還有別的東西.
func (d *dailyFile) prune(today string) {
	cutoff, err := time.Parse(dayLayout, today)
	if err != nil {
		return
	}
	cutoff = cutoff.AddDate(0, 0, -(retainDays - 1))

	entries, err := os.ReadDir(d.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if len(name) != len("2006-01-02.log") || filepath.Ext(name) != ".log" {
			continue
		}
		stamp, err := time.Parse(dayLayout, name[:len(dayLayout)])
		if err != nil {
			continue
		}
		if stamp.Before(cutoff) {
			_ = os.Remove(filepath.Join(d.dir, name))
		}
	}
}
