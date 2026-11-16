// Package paths resolves noppler config and state directories.
package paths

import (
	"fmt"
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
