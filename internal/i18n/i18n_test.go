package i18n

import (
	"os"
	"path/filepath"
	"testing"
)

func TestT(t *testing.T) {
	if got := T("en", "app.name", nil); got != "noppler" {
		t.Fatalf("%q", got)
	}
	if got := T("en", "process.done", map[string]string{"path": "/x"}); got != "Wrote /x" {
		t.Fatalf("%q", got)
	}
}

func TestSyncDir(t *testing.T) {
	dir := t.TempDir()
	if err := SyncDir(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "en.json"))
	if err != nil || len(b) < 10 {
		t.Fatalf("%v %d", err, len(b))
	}
}
