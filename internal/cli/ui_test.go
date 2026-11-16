package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopExecutableDarwinHomeApplications(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "Applications", "noppler.app", "Contents", "MacOS")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	desk := filepath.Join(bin, "noppler-desktop")
	if err := os.WriteFile(desk, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := desktopExecutable("/no/cli/here", home, "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if got != desk {
		t.Fatalf("got %q want %q", got, desk)
	}
}

func TestDesktopExecutableBesideCLI(t *testing.T) {
	dir := t.TempDir()
	desk := filepath.Join(dir, "noppler-desktop")
	if err := os.WriteFile(desk, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := desktopExecutable(dir, t.TempDir(), "linux")
	if err != nil {
		t.Fatal(err)
	}
	if got != desk {
		t.Fatalf("got %q want %q", got, desk)
	}
}

func TestDesktopExecutableMissing(t *testing.T) {
	_, err := desktopExecutable(t.TempDir(), t.TempDir(), "darwin")
	if err == nil {
		t.Fatal("expected error")
	}
}
