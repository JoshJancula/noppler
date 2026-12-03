package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/dsp"
)

func TestVersion(t *testing.T) {
	t.Setenv("NOPPLER_STATE_DIR", t.TempDir())
	var out, errBuf bytes.Buffer
	cmd := NewCommand("test-ver", bytes.NewReader(nil), &out, &errBuf)
	cmd.SetArgs([]string{"version"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "noppler test-ver") {
		t.Fatalf("out=%q err=%q", out.String(), errBuf.String())
	}
}

func TestProcessRequiresInput(t *testing.T) {
	t.Setenv("NOPPLER_STATE_DIR", t.TempDir())
	var out, errBuf bytes.Buffer
	cmd := NewCommand("dev", bytes.NewReader(nil), &out, &errBuf)
	cmd.SetArgs([]string{"process", "--mode", "strip"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error")
	}
}

func TestLogsExport(t *testing.T) {
	state := t.TempDir()
	t.Setenv("NOPPLER_STATE_DIR", state)
	logDir := filepath.Join(state, "logs")
	if err := os.MkdirAll(logDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "noppler.log"), []byte("line\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "logs.zip")
	var out, errBuf bytes.Buffer
	cmd := NewCommand("dev", bytes.NewReader(nil), &out, &errBuf)
	cmd.SetArgs([]string{"logs", "export", "-o", dest})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v errBuf=%q", err, errBuf.String())
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatal(err)
	}
}

func TestParseLevel(t *testing.T) {
	if _, err := parseLevel("nope"); err == nil {
		t.Fatal("expected error")
	}
}

func TestTailLines(t *testing.T) {
	s := "a\nb\nc\nd\n"
	got := tailLines(s, 2)
	if got != "c\nd\n" {
		t.Fatalf("got %q", got)
	}
}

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

func TestPrintAnalysis(t *testing.T) {
	var buf bytes.Buffer
	printAnalysis(&buf, "clip.mov", dsp.Analysis{
		Seconds: 30, SampleRate: 48000, Channels: 2,
		Passes: []dsp.PassFinding{
			{ClosestSec: 15, SpeedMS: 45, DistanceM: 60, SpeedLoMS: 45, SpeedHiMS: 45, DistanceLoM: 58, DistanceHiM: 62, SpeedClear: true, DistanceClear: true, Harmonics: 9, FundamentalHz: 110, Z: 22, Kind: dsp.PassPropeller, KindLikely: true},
			{ClosestSec: 25, SpeedMS: 49, DistanceM: 5, Possible: true, BendSec: 0.29, PitchDrop: 0.25, Harmonics: 5, Z: 14, Kind: dsp.PassUnknown},
			{ClosestSec: 28, SpeedMS: 30, DistanceM: 9, Harmonics: 3, Z: 9, Kind: dsp.PassUnknown},
		},
		Noise: []dsp.NoiseFinding{
			{FromSec: 3, ToSec: 5.5, PeakSec: 4.2, RiseDB: 14},
			{FromSec: 8, ToSec: 20, PeakSec: 12, RiseDB: 9.6, Slow: true},
		},
		Lines:  []dsp.LineFinding{{Hz: 58.6, DB: 13.5, Segments: 6, Of: 6}},
		Mains:  dsp.MainsFinding{GridHz: 60, ExcessDB: 4.9, Harmonics: 66},
		Stereo: &dsp.StereoFinding{Correlation: 0.88, LagSpreadUS: 2.2},
	})
	out := buf.String()
	for _, want := range []string{
		"clip.mov: 30.0 s, 48000 Hz, 2 channel(s)",
		"Doppler passes: 2 found, 1 possible (not confirmed, not counted)",
		"closest at 15.0 s: likely a propeller aircraft, speed about 162 km/h, distance about 60 m, 9 harmonics of 110 Hz",
		"closest at 25.0 s: possible, not confirmed, speed and distance unclear (pitch fell 25% in 0.3 s; a very fast pass, an engine dropping revs or a voice can all do that)",
		"closest at 28.0 s: source unclear, speed and distance unclear (many speeds fit the curve)",
		"Vehicle or aircraft noise: 1 found, 1 possible (not confirmed, not counted)",
		"3.0-5.5 s, loudest at 4.2 s: vehicle or aircraft noise; rose 14 dB",
		"8.0-20.0 s: possible; the low rumble stood 10 dB over the quietest part for 12 s",
		"58.6 Hz",
		"Mains hum: 60 Hz grid",
		"two microphones can give a bearing",
		"Finding nothing does not rule out other cues",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	buf.Reset()
	printAnalysis(&buf, "clean.mov", dsp.Analysis{Seconds: 30, SampleRate: 48000, Channels: 2, Stereo: &dsp.StereoFinding{Identical: true}})
	out = buf.String()
	for _, want := range []string{"Doppler passes: none found", "Vehicle or aircraft noise: none found", "Steady tones: none found", "Mains hum: none found", "channels identical"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}
