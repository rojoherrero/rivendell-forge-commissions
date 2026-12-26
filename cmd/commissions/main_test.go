package main

import (
	stdhttp "net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDailyFileWriterRotation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 24, 23, 59, 0, 0, time.UTC)

	w, err := newDailyFileWriterWithClock(dir, "commissions", func() time.Time { return now })
	if err != nil {
		t.Fatalf("newDailyFileWriterWithClock: %v", err)
	}
	if _, err := w.Write([]byte("line1\n")); err != nil {
		t.Fatalf("write day 1: %v", err)
	}

	now = now.Add(2 * time.Minute) // rolls to 2026-12-25
	if _, err := w.Write([]byte("line2\n")); err != nil {
		t.Fatalf("write day 2: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "commissions-2026-12-24.log")); err != nil {
		t.Fatalf("expected day 1 log file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "commissions-2026-12-25.log")); err != nil {
		t.Fatalf("expected day 2 log file: %v", err)
	}

	w2, err := newDailyFileWriter(t.TempDir(), "commissions")
	if err != nil {
		t.Fatalf("newDailyFileWriter: %v", err)
	}
	_ = w2.Close()
	_ = w2.Close()

	// Creating writer against a regular file path fails MkdirAll cleanly.
	blockingFile := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocking file: %v", err)
	}
	if _, err := newDailyFileWriterWithClock(blockingFile, "commissions", func() time.Time { return now }); err == nil {
		t.Fatal("expected error when log dir is a file")
	}
}

func TestHealthcheck(t *testing.T) {
	okSrv := httptest.NewServer(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
		w.WriteHeader(stdhttp.StatusOK)
	}))
	defer okSrv.Close()
	if err := runHealthcheckURL(okSrv.URL); err != nil {
		t.Fatalf("expected healthy check, got %v", err)
	}

	badSrv := httptest.NewServer(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
		w.WriteHeader(stdhttp.StatusServiceUnavailable)
	}))
	defer badSrv.Close()
	if err := runHealthcheckURL(badSrv.URL); err == nil {
		t.Fatal("expected error for 503 readyz")
	}

	if err := runHealthcheck(1); err == nil {
		t.Fatal("expected error for unreachable healthcheck port")
	}
}
