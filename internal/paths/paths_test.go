package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStateDirEnvOverride(t *testing.T) {
	got := StateDir(func(k string) string {
		if k == "NOPPLER_STATE_DIR" {
			return "/tmp/noppler-state"
		}
		return ""
	}, "linux")
	if got != "/tmp/noppler-state" {
		t.Fatalf("got %q", got)
	}
}

func TestStateDirXDG(t *testing.T) {
	got := StateDir(func(k string) string {
		if k == "XDG_STATE_HOME" {
			return "/xdg/state"
		}
		return ""
	}, "linux")
	want := filepath.Join("/xdg/state", "noppler")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestLogDir(t *testing.T) {
	got := LogDir(func(k string) string {
		if k == "NOPPLER_STATE_DIR" {
			return "/s"
		}
		return ""
	}, "linux")
	want := filepath.Join("/s", "logs")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestUnused(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "clip_noppler.mov")
	if got := Unused(base); got != base {
		t.Fatalf("missing file should keep path, got %q", got)
	}
	if err := os.WriteFile(base, []byte("a"), 0o640); err != nil {
		t.Fatal(err)
	}
	got := Unused(base)
	want := filepath.Join(dir, "clip_noppler-1.mov")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if err := os.WriteFile(want, []byte("b"), 0o640); err != nil {
		t.Fatal(err)
	}
	got = Unused(base)
	want = filepath.Join(dir, "clip_noppler-2.mov")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
