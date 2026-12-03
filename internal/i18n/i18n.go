// Package i18n loads canonical locale JSON for Go-facing strings.
package i18n

import (
	_ "embed"
	"encoding/json"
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
