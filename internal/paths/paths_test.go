package paths

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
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

func TestWriteAtomic(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "sub", "out.bin")
	for _, body := range []string{"old", "new"} {
		if err := WriteAtomic(dest, 0o640, strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
	st, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", st.Mode())
	}
	if err := WriteAtomic(dest, 0o640, iotest.ErrReader(errors.New("boom"))); err == nil {
		t.Fatal("expected the failed write to fail")
	}
	if b, _ := os.ReadFile(dest); string(b) != "new" {
		t.Fatalf("content %q, want the last good write", b)
	}
	if entries, _ := os.ReadDir(filepath.Dir(dest)); len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}
