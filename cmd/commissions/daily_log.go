package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type dailyFileWriter struct {
	dir    string
	prefix string
	now    func() time.Time

	mu          sync.Mutex
	currentDate string
	file        *os.File
}

func newDailyFileWriter(dir, prefix string) (*dailyFileWriter, error) {
	return newDailyFileWriterWithClock(dir, prefix, time.Now)
}

func newDailyFileWriterWithClock(dir, prefix string, now func() time.Time) (*dailyFileWriter, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create log dir %q: %w", dir, err)
	}
	w := &dailyFileWriter{dir: dir, prefix: prefix, now: now}
	if err := w.rotateLocked(w.todayUTC()); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *dailyFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	today := w.todayUTC()
	if w.file == nil || w.currentDate != today {
		if err := w.rotateLocked(today); err != nil {
			return 0, err
		}
	}
	return w.file.Write(p)
}

func (w *dailyFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	w.currentDate = ""
	return err
}

func (w *dailyFileWriter) todayUTC() string {
	return w.now().UTC().Format("2006-01-02")
}

func (w *dailyFileWriter) rotateLocked(date string) error {
	path := filepath.Join(w.dir, fmt.Sprintf("%s-%s.log", w.prefix, date))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open daily log file %q: %w", path, err)
	}
	if w.file != nil {
		_ = w.file.Close()
	}
	w.file = f
	w.currentDate = date
	return nil
}
