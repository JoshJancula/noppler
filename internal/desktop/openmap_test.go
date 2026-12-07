package desktop

import (
	"math"
	"strings"
	"testing"
)

func TestOpenMap(t *testing.T) {
	var opened []string
	s := New(Dependencies{Getenv: func(string) string { return "" }, OpenURL: func(u string) error { opened = append(opened, u); return nil }})
	if err := s.OpenMap(-33.8568, 151.2153); err != nil {
		t.Fatal(err)
	}
	want := "https://www.openstreetmap.org/?mlat=-33.856800&mlon=151.215300#map=16/-33.856800/151.215300"
	if len(opened) != 1 || opened[0] != want {
		t.Fatalf("opened %q, want %q", opened, want)
	}
	for _, p := range [][2]float64{{91, 0}, {0, -181}, {math.NaN(), 0}, {0, math.Inf(1)}} {
		if err := s.OpenMap(p[0], p[1]); err == nil {
			t.Errorf("opened a map at %v", p)
		}
	}
	if len(opened) != 1 {
		t.Errorf("bad positions reached the browser: %q", opened[1:])
	}
}

// The policy allows one third-party host, only for fetching, and keeps
// frames, forms and scripts closed to everything else.
func TestContentSecurityPolicy(t *testing.T) {
	dirs := map[string]string{}
	for _, d := range strings.Split(ContentSecurityPolicy, ";") {
		f := strings.Fields(d)
		if len(f) > 0 {
			dirs[f[0]] = strings.Join(f[1:], " ")
		}
	}
	want := map[string]string{
		"default-src":     "'none'",
		"script-src":      "'self'",
		"connect-src":     "'self' https://tiles.openfreemap.org",
		"worker-src":      "'self' blob:",
		"img-src":         "'self' data: blob:",
		"frame-src":       "'none'",
		"frame-ancestors": "'none'",
		"form-action":     "'none'",
		"object-src":      "'none'",
	}
	for k, v := range want {
		if dirs[k] != v {
			t.Errorf("%s = %q, want %q", k, dirs[k], v)
		}
	}
	for k, v := range dirs {
		if k != "connect-src" && strings.Contains(v, "https:") {
			t.Errorf("%s allows a remote origin: %q", k, v)
		}
	}
}
