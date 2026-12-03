// Package i18n loads canonical locale JSON for Go-facing strings.
package i18n

import (
	"embed"
	"encoding/json"
	"path"
	"strings"
	"sync"
)

//go:embed locales/*.json
var locales embed.FS

var (
	mu      sync.RWMutex
	catalog = map[string]map[string]string{}
)

func init() {
	entries, _ := locales.ReadDir("locales")
	for _, e := range entries {
		raw, err := locales.ReadFile("locales/" + e.Name())
		if err != nil {
			panic(err)
		}
		if err := LoadBytes(strings.TrimSuffix(e.Name(), path.Ext(e.Name())), raw); err != nil {
			panic("i18n: " + e.Name() + ": " + err.Error())
		}
	}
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
