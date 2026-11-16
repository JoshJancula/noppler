package applog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRotateIfNeeded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, defaultFileName)
	policy := DefaultPolicy()
	big := make([]byte, policy.RotateBytes())
	if err := os.WriteFile(path, big, 0o640); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	if err := RotateIfNeeded(dir, now, policy); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("active log should have rotated: %v", err)
	}
	rotated := filepath.Join(dir, "noppler-20261107-120000.log")
	if _, err := os.Stat(rotated); err != nil {
		t.Fatal(err)
	}
}

func TestPurge(t *testing.T) {
	dir := t.TempDir()
	active := filepath.Join(dir, defaultFileName)
	rotated := filepath.Join(dir, "noppler-20261107-120000.log")
	other := filepath.Join(dir, "readme.txt")
	for path, body := range map[string]string{
		active:  "live log lines\n",
		rotated: "old rotated\n",
		other:   "keep me\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := Purge(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(rotated); !os.IsNotExist(err) {
		t.Fatal("rotated log should be removed")
	}
	got, err := os.ReadFile(active)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("active log should be empty, got %q", got)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("non-log files must stay")
	}
}

func TestPruneByAge(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	policy := DefaultPolicy()
	old := filepath.Join(dir, "noppler-old.log")
	fresh := filepath.Join(dir, "noppler-fresh.log")
	active := filepath.Join(dir, defaultFileName)
	for _, p := range []string{old, fresh, active} {
		if err := os.WriteFile(p, []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := now.AddDate(0, 0, -(policy.RetainDays + 2))
	_ = os.Chtimes(old, oldTime, oldTime)
	_ = os.Chtimes(fresh, now.AddDate(0, 0, -1), now.AddDate(0, 0, -1))
	if err := Prune(dir, now, policy); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old log should be removed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatal(err)
	}
}

func TestPolicyClamp(t *testing.T) {
	p := Policy{RetainDays: 5000, MaxTotalBytes: 100 << 20}.Clamp()
	if p.RetainDays != MaxRetainDays {
		t.Fatalf("days %d", p.RetainDays)
	}
	if p.MaxTotalMB() != MaxTotalMBLimit {
		t.Fatalf("mb %d", p.MaxTotalMB())
	}
	p = Policy{RetainDays: 0, MaxTotalBytes: 0}.Clamp()
	if p.RetainDays != MinRetainDays || p.MaxTotalMB() != MinTotalMB {
		t.Fatalf("mins %+v", p)
	}
}

func TestLoadSavePolicy(t *testing.T) {
	dir := t.TempDir()
	want := Policy{RetainDays: 30, MaxTotalBytes: 10 << 20}
	if err := SavePolicy(dir, want); err != nil {
		t.Fatal(err)
	}
	got := LoadPolicy(dir)
	if got.RetainDays != 30 || got.MaxTotalMB() != 10 {
		t.Fatalf("got %+v", got)
	}
}

func TestReadTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, defaultFileName)
	body := "one\ntwo\nthree\nfour\n"
	if err := os.WriteFile(path, []byte(body), 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ReadTail(dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got == "" || got == body {
		t.Fatalf("expected truncated tail, got %q", got)
	}
	full, err := ReadTail(dir, 1024)
	if err != nil || full != body {
		t.Fatalf("full read: %q %v", full, err)
	}
}
