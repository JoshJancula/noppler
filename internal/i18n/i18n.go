// Package i18n loads canonical locale JSON for Go-facing strings.
package i18n

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed locales/en.json
var enJSON []byte

var (
	mu      sync.RWMutex
	catalog = map[string]map[string]string{}
)

func init() {
	_ = LoadBytes("en", enJSON)
}

// LoadBytes parses a locale catalog from JSON object string values.
func LoadBytes(lang string, raw []byte) error {
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	mu.Lock()
	catalog[Normalize(lang)] = m
	mu.Unlock()
	return nil
}

// Normalize maps BCP47-ish tags to a catalog key.
func Normalize(lang string) string {
	lang = strings.TrimSpace(strings.ToLower(lang))
	if lang == "" {
		return "en"
	}
	if i := strings.IndexAny(lang, "_-"); i > 0 {
		lang = lang[:i]
	}
	return lang
}

// T looks up a key. Missing keys return the key itself.
func T(lang, key string, vars map[string]string) string {
	mu.RLock()
	m := catalog[Normalize(lang)]
	if m == nil {
		m = catalog["en"]
	}
	s := m[key]
	mu.RUnlock()
	if s == "" {
		return key
	}
	for k, v := range vars {
		s = strings.ReplaceAll(s, "{{"+k+"}}", v)
	}
	return s
}

// SyncDir copies embedded/canonical locale files into destDir (for Angular assets).
func SyncDir(destDir string) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(destDir, "en.json"), enJSON, 0o644)
}

// MustSync is SyncDir or panic — used only from tiny CLI helpers in tests.
func MustSync(destDir string) {
	if err := SyncDir(destDir); err != nil {
		panic(fmt.Sprintf("i18n sync: %v", err))
	}
}
