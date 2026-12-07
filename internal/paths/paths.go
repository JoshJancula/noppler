// Package paths resolves noppler config, state and output paths, and writes
// files without leaving partial results behind.
package paths

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// StateDir is $NOPPLER_STATE_DIR, else XDG/Windows/macOS conventional state home.
func StateDir(getenv func(string) string, goos string) string {
	if d := getenv("NOPPLER_STATE_DIR"); d != "" {
		return d
	}
	if d := getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "noppler")
	}
	if goos == "" {
		goos = runtime.GOOS
	}
	switch goos {
	case "darwin":
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, "Library", "Application Support", "noppler")
		}
	case "windows":
		if d := getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "noppler")
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".local", "state", "noppler")
	}
	return ""
}

// ConfigDir is $NOPPLER_CONFIG_DIR, else the user config dir under noppler.
func ConfigDir(getenv func(string) string) string {
	if d := getenv("NOPPLER_CONFIG_DIR"); d != "" {
		return d
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "noppler")
	}
	return ""
}

// LogDir is <state>/logs.
func LogDir(getenv func(string) string, goos string) string {
	return filepath.Join(StateDir(getenv, goos), "logs")
}

// Unused returns path when it does not exist, otherwise <name>-1<ext>,
// <name>-2<ext>, and so on. Used so re-runs never fail by colliding with a
// previous output (and so macOS Desktop renames do not need to replace a file).
func Unused(path string) string {
	if path == "" {
		return path
	}
	if _, err := os.Stat(path); err != nil {
		return path
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for i := 1; i < 10_000; i++ {
		cand := fmt.Sprintf("%s-%d%s", base, i, ext)
		if _, err := os.Stat(cand); err != nil {
			return cand
		}
	}
	return fmt.Sprintf("%s-%d%s", base, time.Now().Unix(), ext)
}

// WithSuffix inserts suffix before the extension: clip.mov becomes clip_clean.mov.
func WithSuffix(path, suffix string) string {
	ext := filepath.Ext(path)
	return strings.TrimSuffix(path, ext) + suffix + ext
}

// Output resolves where a run on the absolute input path writes. With replace
// it is out, or input when out is empty. Otherwise it is out, or def when out
// is empty, moved to an unused sibling and never input itself.
func Output(input, out, def string, replace bool) (string, error) {
	if replace && out == "" {
		return input, nil
	}
	abs, err := filepath.Abs(cmp.Or(out, def))
	if err != nil || replace {
		return abs, err
	}
	if abs == input {
		return "", errors.New("output must differ from input")
	}
	return Unused(abs), nil
}

// CopyFile copies src to dst, creating or truncating dst with mode 0640.
func CopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// WriteAtomic writes r to a temp file in dest's directory with mode perm, then
// renames it over dest, so a failed write never leaves a partial file or
// truncates an existing one. The new file carries no xattrs from a source.
func WriteAtomic(dest string, perm os.FileMode, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".noppler-*"+filepath.Ext(dest))
	if err != nil {
		return err
	}
	_, err = io.Copy(tmp, r)
	if err == nil {
		err = tmp.Chmod(perm)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		// Windows cannot rename over an existing file; remove it and retry.
		if err = os.Rename(tmp.Name(), dest); err != nil && os.Remove(dest) == nil {
			err = os.Rename(tmp.Name(), dest)
		}
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// link is os.Link; tests replace it to simulate a volume without hard links.
var link = os.Link

// WriteNew writes r to dest without ever replacing a file. It stages a temp
// file beside dest with mode perm, runs check on the staged path when check
// is set, then hard-links the staged file to dest, which fails if dest
// exists. Where the volume has no hard links it creates dest exclusively and
// copies, removing dest if the copy fails. The staged file is always
// removed. When dest exists the error wraps fs.ErrExist.
func WriteNew(dest string, perm os.FileMode, r io.Reader, check func(staged string) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".noppler-*"+filepath.Ext(dest))
	if err != nil {
		return err
	}
	staged := tmp.Name()
	defer func() { _ = os.Remove(staged) }()
	_, err = io.Copy(tmp, r)
	if err == nil {
		err = tmp.Chmod(perm)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil && check != nil {
		err = check(staged)
	}
	if err != nil {
		return err
	}
	return PlaceNew(staged, dest, perm)
}

// PlaceNew puts the finished file staged at dest without replacing anything
// there: fs.ErrExist if dest exists. staged should be in dest's folder, so
// this is a hard link; elsewhere the file is copied. The caller removes
// staged.
func PlaceNew(staged, dest string, perm os.FileMode) error {
	if err := link(staged, dest); err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	return copyNew(staged, dest, perm)
}

// copyNew copies src to a dest that must not exist yet.
func copyNew(src, dest string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(dest)
	}
	return err
}
