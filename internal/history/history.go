// Package history persists recent desktop runs for the UI.
package history

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/JoshJancula/noppler/internal/paths"
)

const maxEntries = 50

// Actions recorded in history.
const (
	ActionInspect = "inspect"
	ActionScrub   = "scrub"
	ActionDoppler = "doppler"
	ActionBoth    = "both"
	// ActionAnalyze is a read-only audio cue report; Items holds the number
	// of Doppler passes found.
	ActionAnalyze = "analyze"
	// ActionRedact is a photo saved with boxes over faces. Box positions are
	// never stored.
	ActionRedact = "redact"
)

// Entry is one finished job. Metadata summaries store counts only — never values.
type Entry struct {
	ID         string `json:"id"`
	Input      string `json:"input"`
	Output     string `json:"output,omitempty"`
	Action     string `json:"action"` // inspect | scrub | doppler | both | analyze | redact
	Mode       string `json:"mode,omitempty"`
	Strategy   string `json:"strategy,omitempty"`
	Kind       string `json:"kind,omitempty"` // image | audio | video
	FinishedAt string `json:"finished_at"`
	DurationMs int64  `json:"duration_ms"`
	Items      int    `json:"items,omitempty"`
	Location   int    `json:"location,omitempty"`
	Device     int    `json:"device,omitempty"`
	Time       int    `json:"time,omitempty"`
	Other      int    `json:"other,omitempty"`
}

// Store is a JSON file under the state directory.
type Store struct {
	path string
	mu   sync.Mutex
}

// New opens (or creates) a store at path.
func New(path string) *Store {
	return &Store{path: path}
}

// DefaultPath is <stateDir>/history.json.
func DefaultPath(stateDir string) string {
	return filepath.Join(stateDir, "history.json")
}

// List returns newest-first entries.
func (s *Store) List() ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked()
}

// Add prepends an entry and trims to maxEntries.
func (s *Store) Add(e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.ID == "" {
		// Not the clock: on Windows two quick adds can read the same time.
		e.ID = rand.Text()
	}
	if e.FinishedAt == "" {
		e.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if e.Action == "" {
		e.Action = ActionDoppler
	}
	cur, err := s.readLocked()
	if err != nil {
		return err
	}
	cur = append([]Entry{e}, cur...)
	return s.writeLocked(cur[:min(len(cur), maxEntries)])
}

// Clear removes all entries.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeLocked(nil)
}

// Delete removes one entry by ID.
func (s *Store) Delete(id string) error {
	if id == "" {
		return fmt.Errorf("history: empty id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.readLocked()
	if err != nil {
		return err
	}
	next := slices.DeleteFunc(cur, func(e Entry) bool { return e.ID == id })
	if len(next) == len(cur) {
		return fmt.Errorf("history: entry not found")
	}
	return s.writeLocked(next)
}

func (s *Store) readLocked() ([]Entry, error) {
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(b) == 0 {
		return nil, nil
	}
	var entries []Entry
	if err := json.Unmarshal(b, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *Store) writeLocked(entries []Entry) error {
	if entries == nil {
		entries = []Entry{}
	}
	b, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	return paths.WriteAtomic(s.path, 0o640, bytes.NewReader(b))
}
