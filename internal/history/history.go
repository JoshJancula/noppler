// Package history persists recent desktop runs for the UI.
package history

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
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
)

// Entry is one finished job. Metadata summaries store counts only — never values.
type Entry struct {
	ID         string `json:"id"`
	Input      string `json:"input"`
	Output     string `json:"output,omitempty"`
	Action     string `json:"action"` // inspect | scrub | doppler | both | analyze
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
		e.ID = fmt.Sprintf("%d", time.Now().UnixNano())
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
	if len(cur) > maxEntries {
		cur = cur[:maxEntries]
	}
	return s.writeLocked(cur)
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
	next := make([]Entry, 0, len(cur))
	found := false
	for _, e := range cur {
		if e.ID == id {
			found = true
			continue
		}
		next = append(next, e)
	}
	if !found {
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
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return err
	}
	if entries == nil {
		entries = []Entry{}
	}
	b, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
