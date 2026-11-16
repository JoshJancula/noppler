package applog

import (
	"archive/zip"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSetupAndExport(t *testing.T) {
	dir := t.TempDir()
	var stderr strings.Builder
	l, err := Setup(Options{Dir: dir, Level: slog.LevelInfo, Stderr: &stderr})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Logger().Info("hello", "k", 1)

	dest := filepath.Join(t.TempDir(), "out.zip")
	if err := ExportZip(dir, dest); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	found := false
	for _, f := range zr.File {
		if f.Name == defaultFileName {
			found = true
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			if !strings.Contains(string(b), "hello") {
				t.Fatalf("log missing hello: %s", b)
			}
		}
	}
	if !found {
		t.Fatal("zip missing noppler.log")
	}
	if !strings.Contains(stderr.String(), "hello") {
		t.Fatalf("stderr missing hello: %q", stderr.String())
	}
}

func TestExportEmpty(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(t.TempDir(), "empty.zip")
	if err := ExportZip(dir, dest); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if len(zr.File) != 1 || zr.File[0].Name != "README.txt" {
		t.Fatalf("unexpected zip contents: %+v", zr.File)
	}
}

func TestDefaultExportName(t *testing.T) {
	ts := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	got := DefaultExportName(ts)
	if got != "noppler-logs-20261107-120000.zip" {
		t.Fatalf("got %q", got)
	}
}

func TestSetupRequiresDir(t *testing.T) {
	if _, err := Setup(Options{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestSetupOnWrite(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	l, err := Setup(Options{
		Dir:     dir,
		Level:   slog.LevelInfo,
		Stderr:  io.Discard,
		OnWrite: func() { calls++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Logger().Info("ping")
	if calls == 0 {
		t.Fatal("expected OnWrite after log")
	}
}
