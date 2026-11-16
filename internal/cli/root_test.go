package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	t.Setenv("NOPPLER_STATE_DIR", t.TempDir())
	var out, errBuf bytes.Buffer
	cmd := NewCommand("test-ver", bytes.NewReader(nil), &out, &errBuf)
	cmd.SetArgs([]string{"version"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "noppler test-ver") {
		t.Fatalf("out=%q err=%q", out.String(), errBuf.String())
	}
}

func TestProcessRequiresInput(t *testing.T) {
	t.Setenv("NOPPLER_STATE_DIR", t.TempDir())
	var out, errBuf bytes.Buffer
	cmd := NewCommand("dev", bytes.NewReader(nil), &out, &errBuf)
	cmd.SetArgs([]string{"process", "--mode", "strip"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error")
	}
}

func TestLogsExport(t *testing.T) {
	state := t.TempDir()
	t.Setenv("NOPPLER_STATE_DIR", state)
	logDir := filepath.Join(state, "logs")
	if err := os.MkdirAll(logDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "noppler.log"), []byte("line\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "logs.zip")
	var out, errBuf bytes.Buffer
	cmd := NewCommand("dev", bytes.NewReader(nil), &out, &errBuf)
	cmd.SetArgs([]string{"logs", "export", "-o", dest})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v errBuf=%q", err, errBuf.String())
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatal(err)
	}
}

func TestParseLevel(t *testing.T) {
	if _, err := parseLevel("nope"); err == nil {
		t.Fatal("expected error")
	}
}

func TestTailLines(t *testing.T) {
	s := "a\nb\nc\nd\n"
	got := tailLines(s, 2)
	if got != "c\nd\n" {
		t.Fatalf("got %q", got)
	}
}
