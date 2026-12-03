package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// MediaPrefix is the asset-server path the preview player reads from.
const MediaPrefix = "/media/"

// MediaPreviewDTO is where the window can play a local file.
type MediaPreviewDTO struct {
	URL   string
	Video bool
}

var mediaTypes = map[string]string{
	".mp4":  "video/mp4",
	".m4v":  "video/x-m4v",
	".mov":  "video/quicktime",
	".webm": "video/webm",
	".mkv":  "video/x-matroska",
	".avi":  "video/x-msvideo",
	".wav":  "audio/wav",
	".mp3":  "audio/mpeg",
	".m4a":  "audio/mp4",
	".aac":  "audio/aac",
	".flac": "audio/flac",
	".ogg":  "audio/ogg",
	".aif":  "audio/aiff",
	".aiff": "audio/aiff",
}

// mediaType is the content type of a video or audio path, or "" for others.
func mediaType(path string) string {
	return mediaTypes[strings.ToLower(filepath.Ext(path))]
}

func isMediaPath(path string) bool {
	return mediaType(path) != ""
}

// mediaTokens maps opaque tokens to files the user chose, so the window can
// only read files it was handed, never an arbitrary path.
type mediaTokens struct {
	mu     sync.Mutex
	byPath map[string]string
	byTok  map[string]string
}

func (m *mediaTokens) token(path string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byPath == nil {
		m.byPath = map[string]string{}
		m.byTok = map[string]string{}
	}
	if t, ok := m.byPath[path]; ok {
		return t, nil
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	t := hex.EncodeToString(b)
	m.byPath[path] = t
	m.byTok[t] = path
	return t, nil
}

func (m *mediaTokens) path(token string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.byTok[token]
	return p, ok
}

// PreviewMedia returns a URL the window can play the file from, alongside
// its analysis charts. The file is read in place; nothing is copied.
func (s *Service) PreviewMedia(path string) (MediaPreviewDTO, error) {
	if path == "" {
		return MediaPreviewDTO{}, fmt.Errorf("path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return MediaPreviewDTO{}, err
	}
	ct := mediaType(abs)
	if ct == "" {
		return MediaPreviewDTO{}, fmt.Errorf("preview needs a video or audio file")
	}
	if st, err := os.Stat(abs); err != nil || st.IsDir() {
		return MediaPreviewDTO{}, fmt.Errorf("file not found")
	}
	tok, err := s.media.token(abs)
	if err != nil {
		return MediaPreviewDTO{}, err
	}
	return MediaPreviewDTO{
		URL:   MediaPrefix + tok + "/" + filepath.Base(abs),
		Video: strings.HasPrefix(ct, "video/"),
	}, nil
}

// MediaHandler serves files handed out by PreviewMedia, with range requests
// so the player can seek. It is a function rather than a method so Wails
// does not bind it.
func MediaHandler(s *Service) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rest, ok := strings.CutPrefix(r.URL.Path, MediaPrefix)
		if !ok {
			http.NotFound(w, r)
			return
		}
		tok, _, _ := strings.Cut(rest, "/")
		path, ok := s.media.path(tok)
		if !ok {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", mediaType(path))
		http.ServeContent(w, r, "", st.ModTime(), f)
	})
}
