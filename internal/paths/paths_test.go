package paths

import (
	"errors"
	"io/fs"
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

func TestWriteNew(t *testing.T) {
	noLinks := func(string, string) error { return &os.LinkError{Op: "link", Err: errors.ErrUnsupported} }
	for _, c := range []struct {
		name string
		link func(string, string) error
	}{{"hard link", os.Link}, {"no hard links", noLinks}} {
		t.Run(c.name, func(t *testing.T) {
			link = c.link
			t.Cleanup(func() { link = os.Link })
			dir := t.TempDir()
			dest := filepath.Join(dir, "out.jpg")
			var checked string
			check := func(staged string) error {
				b, err := os.ReadFile(staged)
				checked = string(b)
				return err
			}
			if err := WriteNew(dest, 0o644, strings.NewReader("first"), check); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(dest); string(b) != "first" || checked != "first" {
				t.Fatalf("dest %q, checked %q", b, checked)
			}
			err := WriteNew(dest, 0o644, strings.NewReader("second"), nil)
			if !errors.Is(err, fs.ErrExist) {
				t.Fatalf("existing dest: %v", err)
			}
			if b, _ := os.ReadFile(dest); string(b) != "first" {
				t.Fatal("an existing file was replaced")
			}
			assertOnly(t, dir, "out.jpg")
		})
	}
}

func TestWriteNewFailures(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out.png")
	if err := WriteNew(dest, 0o644, iotest.ErrReader(errors.New("boom")), nil); err == nil {
		t.Fatal("expected read error")
	}
	bad := errors.New("verify failed")
	if err := WriteNew(dest, 0o644, strings.NewReader("x"), func(string) error { return bad }); !errors.Is(err, bad) {
		t.Fatalf("got %v", err)
	}
	assertOnly(t, dir)
}

// assertOnly fails unless dir holds exactly the named files, so no staged
// file is left behind.
func assertOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, ",") != strings.Join(names, ",") {
		t.Fatalf("dir holds %v, want %v", got, names)
	}
}
