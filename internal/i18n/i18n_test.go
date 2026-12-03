package i18n

import (
	"cmp"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestT(t *testing.T) {
	if got := T("en", "app.name", nil); got != "Noppler" {
		t.Fatalf("%q", got)
	}
	if got := T("en", "process.done", map[string]string{"path": "/x"}); got != "Wrote /x" {
		t.Fatalf("%q", got)
	}
	if got := T("xx", "app.name", nil); got != "Noppler" {
		t.Fatalf("unknown language should fall back to English, got %q", got)
	}
}

var (
	placeholder = regexp.MustCompile(`\{\{\w+\}\}`)
	pluralForm  = regexp.MustCompile(`\.(zero|one|two|few|many|other)$`)
)

// TestCatalogsMatchEnglish checks every locale against en.json. A plural group
// is a key with .one and .other forms in English; other languages may add
// .few, .many and so on, so groups are compared by base key, and their
// placeholders against the English .other form.
func TestCatalogsMatchEnglish(t *testing.T) {
	en := readCatalog(t, "en.json")
	plurals := pluralBases(en)
	entries, err := locales.ReadDir("locales")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		cat := readCatalog(t, name)
		if got, want := baseKeys(cat, plurals), baseKeys(en, plurals); !slices.Equal(got, want) {
			t.Errorf("%s: keys differ from en.json\n missing: %v\n extra: %v", name, diff(want, got), diff(got, want))
		}
		for key, text := range cat {
			if strings.TrimSpace(text) == "" {
				t.Errorf("%s: %s is empty", name, key)
			}
			ref, inEnglish := en[key]
			form := ""
			if base := pluralBase(key, plurals); base != "" {
				ref, inEnglish = en[base+".other"], true
				form = key[len(base)+1:]
			}
			if !inEnglish {
				continue // reported as an extra key above
			}
			want, got := placeholders(ref), placeholders(text)
			// A .one form may spell the number out, so it only must not add any.
			if form == "one" {
				if extra := diff(got, want); len(extra) > 0 {
					t.Errorf("%s: %s has placeholders %v that English does not", name, key, extra)
				}
			} else if !slices.Equal(got, want) {
				t.Errorf("%s: %s placeholders %v, want %v", name, key, got, want)
			}
		}
		for base := range plurals {
			if _, ok := cat[base+".other"]; !ok {
				t.Errorf("%s: plural %s has no .other form", name, base)
			}
		}
	}
}

func readCatalog(t *testing.T, name string) map[string]string {
	t.Helper()
	raw, err := locales.ReadFile("locales/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

// pluralBases returns the base keys that have both .one and .other forms.
func pluralBases(cat map[string]string) map[string]bool {
	out := map[string]bool{}
	for key := range cat {
		if base, ok := strings.CutSuffix(key, ".one"); ok {
			if _, other := cat[base+".other"]; other {
				out[base] = true
			}
		}
	}
	return out
}

// pluralBase returns the plural group key belongs to, or "".
func pluralBase(key string, plurals map[string]bool) string {
	if !pluralForm.MatchString(key) {
		return ""
	}
	base := pluralForm.ReplaceAllString(key, "")
	if plurals[base] {
		return base
	}
	return ""
}

// baseKeys lists the keys with plural forms collapsed to their base key.
func baseKeys(cat map[string]string, plurals map[string]bool) []string {
	set := map[string]bool{}
	for key := range cat {
		set[cmp.Or(pluralBase(key, plurals), key)] = true
	}
	return slices.Sorted(maps.Keys(set))
}

func placeholders(s string) []string {
	return slices.Compact(slices.Sorted(slices.Values(placeholder.FindAllString(s, -1))))
}

// diff returns the items of a that are not in b.
func diff(a, b []string) []string {
	var out []string
	for _, s := range a {
		if !slices.Contains(b, s) {
			out = append(out, s)
		}
	}
	return out
}
