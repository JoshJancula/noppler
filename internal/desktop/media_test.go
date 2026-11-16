package desktop

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewMediaServesRanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(t.TempDir(), Dependencies{})
	m, err := s.PreviewMedia(path)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Video || !strings.HasPrefix(m.URL, MediaPrefix) || !strings.HasSuffix(m.URL, "/clip.mp4") {
		t.Fatalf("preview = %+v", m)
	}
	again, _ := s.PreviewMedia(path)
	if again.URL != m.URL {
		t.Fatalf("same file got a new URL: %s vs %s", again.URL, m.URL)
	}

	h := MediaHandler(s)
	req := httptest.NewRequest(http.MethodGet, m.URL, nil)
	req.Header.Set("Range", "bytes=2-5")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "2345" {
		t.Fatalf("range: %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("content type %q", ct)
	}
}

func TestMediaHandlerRefusesUnknown(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.wav")
	if err := os.WriteFile(path, []byte("RIFF"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(t.TempDir(), Dependencies{})
	m, err := s.PreviewMedia(path)
	if err != nil || m.Video {
		t.Fatalf("audio preview = %+v, %v", m, err)
	}
	h := MediaHandler(s)
	for _, tc := range []struct {
		method, url string
		want        int
	}{
		{http.MethodGet, MediaPrefix + "deadbeef/a.wav", http.StatusNotFound},
		{http.MethodGet, "/etc/passwd", http.StatusNotFound},
		{http.MethodPost, m.URL, http.StatusMethodNotAllowed},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.url, nil))
		if rec.Code != tc.want {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.url, rec.Code, tc.want)
		}
	}

	txt := filepath.Join(dir, "notes.txt")
	_ = os.WriteFile(txt, []byte("x"), 0o600)
	if _, err := s.PreviewMedia(txt); err == nil {
		t.Error("previewed a non-media file")
	}
	if _, err := s.PreviewMedia(filepath.Join(dir, "missing.mp4")); err == nil {
		t.Error("previewed a missing file")
	}
}
