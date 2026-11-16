package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/history"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/JoshJancula/noppler/internal/scrub"
)

type fakeDialogs struct {
	open, save, logs string
	scrubFiles       []string
}

func (f fakeDialogs) OpenMedia(context.Context) (string, error) { return f.open, nil }
func (f fakeDialogs) OpenScrubFiles(context.Context) ([]string, error) {
	return f.scrubFiles, nil
}
func (f fakeDialogs) SaveMedia(context.Context, string) (string, error) {
	return f.save, nil
}
func (f fakeDialogs) SaveLogs(context.Context, string) (string, error) { return f.logs, nil }

type fakeEvents struct {
	n        int
	logs     int
	progress []pipeline.Progress
}

func (f *fakeEvents) Progress(p pipeline.Progress) {
	f.n++
	f.progress = append(f.progress, p)
}
func (f *fakeEvents) LogsUpdated(string) { f.logs++ }

func TestSelectAndDoctor(t *testing.T) {
	t.Setenv("NOPPLER_STATE_DIR", t.TempDir())
	in := filepath.Join(t.TempDir(), "in.wav")
	s := New(t.TempDir(), Dependencies{
		Dialogs: fakeDialogs{open: in, save: filepath.Join(t.TempDir(), "out.wav")},
		Events:  &fakeEvents{},
		Version: "test",
		Getenv:  os.Getenv,
		History: history.New(filepath.Join(t.TempDir(), "history.json")),
	})
	got, err := s.SelectInput()
	if err != nil || got != in {
		t.Fatalf("%q %v", got, err)
	}
	if s.GetVersion() != "test" {
		t.Fatal(s.GetVersion())
	}
	if s.Platform() == "" {
		t.Fatal("platform")
	}
	r, err := s.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	if r.LogDir == "" {
		t.Fatal("log dir")
	}
	list, err := s.ListHistory()
	if err != nil || len(list) != 0 {
		t.Fatalf("%v %+v", err, list)
	}
}

func TestScrubInspectAndClean(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "p.png")
	bad := filepath.Join(dir, "missing.png")
	// Minimal PNG: signature, IHDR, IEND, plus a tEXt chunk with a location key.
	png := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, data []byte) []byte {
		b := []byte{0, 0, 0, byte(len(data))}
		b = append(b, typ...)
		b = append(b, data...)
		return append(b, 0, 0, 0, 0)
	}
	png = append(png, chunk("IHDR", make([]byte, 13))...)
	png = append(png, chunk("tEXt", []byte("GPS\x00fixture"))...)
	png = append(png, chunk("IEND", nil)...)
	if err := os.WriteFile(good, png, 0o640); err != nil {
		t.Fatal(err)
	}
	ev := &fakeEvents{}
	s := New(t.TempDir(), Dependencies{
		Dialogs: fakeDialogs{scrubFiles: []string{good, bad}},
		Events:  ev,
		Getenv:  os.Getenv,
		History: history.New(filepath.Join(t.TempDir(), "history.json")),
	})
	if _, err := s.Scrub(true, false); err == nil {
		t.Fatal("expected error before files are chosen")
	}
	if _, err := s.SelectScrubInputs(); err != nil {
		t.Fatal(err)
	}
	res, err := s.Scrub(true, false)
	if err != nil || len(res) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	if !res[0].HasLocation || res[0].Output != "" || len(res[0].Groups) == 0 || res[0].Groups[0].Category != "location" {
		t.Fatalf("inspect result %+v", res[0])
	}
	if res[1].Error == "" {
		t.Fatal("missing file should report an error without aborting")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("inspect wrote files: %v", entries)
	}
	res, err = s.Scrub(false, false)
	if err != nil || !res[0].Verified || res[0].Output != filepath.Join(dir, "p_clean.png") {
		t.Fatalf("%v %+v", err, res)
	}
	if ev.n == 0 {
		t.Fatal("no progress events")
	}
}

func TestRunValidation(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "p.png")
	if err := os.WriteFile(img, []byte("\x89PNG\r\n\x1a\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	wav := filepath.Join(dir, "a.wav")
	if err := os.WriteFile(wav, []byte("RIFF"), 0o640); err != nil {
		t.Fatal(err)
	}
	s := New(t.TempDir(), Dependencies{
		Dialogs: fakeDialogs{scrubFiles: []string{img, wav}},
		Getenv:  os.Getenv,
		History: history.New(filepath.Join(t.TempDir(), "history.json")),
	})
	if _, err := s.Run(RunRequest{Scrub: true}); err == nil {
		t.Fatal("expected error before files are chosen")
	}
	if _, err := s.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(RunRequest{}); err == nil {
		t.Fatal("expected error with no actions")
	}
	if _, err := s.Run(RunRequest{Inspect: true, Scrub: true}); err == nil {
		t.Fatal("expected inspect/scrub conflict")
	}
	if _, err := s.Run(RunRequest{Inspect: true, Doppler: true}); err == nil {
		t.Fatal("expected inspect/doppler conflict")
	}
	if _, err := s.Run(RunRequest{Doppler: true, Mode: "strip"}); err == nil {
		t.Fatal("expected non-media (mixed) doppler rejection")
	}

	s2 := New(t.TempDir(), Dependencies{
		Dialogs: fakeDialogs{scrubFiles: []string{img}},
		Getenv:  os.Getenv,
		History: history.New(filepath.Join(t.TempDir(), "history.json")),
	})
	if _, err := s2.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Run(RunRequest{Doppler: true, Mode: "strip"}); err == nil {
		t.Fatal("expected non-media doppler rejection")
	}
	s3 := New(t.TempDir(), Dependencies{
		Dialogs: fakeDialogs{
			scrubFiles: []string{wav},
			save:       filepath.Join(dir, "out_noppler.wav"),
		},
		Getenv:  os.Getenv,
		History: history.New(filepath.Join(t.TempDir(), "history.json")),
	})
	if _, err := s3.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	got, err := s3.SelectFileOutput(0, true)
	if err != nil || got == "" {
		t.Fatalf("SelectFileOutput doppler: %q %v", got, err)
	}
	if !strings.HasSuffix(got, "out_noppler.wav") {
		t.Fatalf("unexpected save path %q", got)
	}
}

func TestRemoveFileAndPerOutput(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.png")
	b := filepath.Join(dir, "b.png")
	c := filepath.Join(dir, "c.png")
	for _, p := range []string{a, b, c} {
		if err := os.WriteFile(p, []byte("\x89PNG\r\n\x1a\n"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	outB := filepath.Join(dir, "custom_b.png")
	s := New(t.TempDir(), Dependencies{
		Dialogs: fakeDialogs{scrubFiles: []string{a, b, c}, save: outB},
		Getenv:  os.Getenv,
		History: history.New(filepath.Join(t.TempDir(), "history.json")),
	})
	items, err := s.SelectFiles()
	if err != nil || len(items) != 3 {
		t.Fatalf("%v %+v", err, items)
	}
	left, err := s.RemoveFile(1)
	if err != nil || len(left) != 2 || left[0].Input != a || left[1].Input != c {
		t.Fatalf("remove middle: %v %+v", err, left)
	}
	// Re-select full set, set output on index 1, scrub honors it.
	s = New(t.TempDir(), Dependencies{
		Dialogs: fakeDialogs{scrubFiles: []string{a, b}, save: outB},
		Getenv:  os.Getenv,
		History: history.New(filepath.Join(t.TempDir(), "history.json")),
	})
	if _, err := s.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SelectFileOutput(1, false); err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, data []byte) []byte {
		buf := []byte{0, 0, 0, byte(len(data))}
		buf = append(buf, typ...)
		buf = append(buf, data...)
		return append(buf, 0, 0, 0, 0)
	}
	png = append(png, chunk("IHDR", make([]byte, 13))...)
	png = append(png, chunk("tEXt", []byte("GPS\x00fixture"))...)
	png = append(png, chunk("IEND", nil)...)
	if err := os.WriteFile(a, png, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, png, 0o640); err != nil {
		t.Fatal(err)
	}
	res, err := s.Run(RunRequest{Scrub: true, KeepOrientation: true})
	if err != nil || len(res.ScrubResults) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	if res.ScrubResults[0].Output != filepath.Join(dir, "a_clean.png") {
		t.Fatalf("default sibling: %q", res.ScrubResults[0].Output)
	}
	if res.ScrubResults[1].Output != outB {
		t.Fatalf("custom output: %q", res.ScrubResults[1].Output)
	}
}

// Wails serializes bound return values with encoding/json and the TypeScript
// models use the Go field names, so DTOs must not carry snake_case json tags.
func TestDTOsSerializeWithGoFieldNames(t *testing.T) {
	for name, v := range map[string]any{
		"history": HistoryEntryDTO{ID: "1"},
		"doctor":  DoctorReportDTO{OK: true},
		"run":     RunResultDTO{Output: "x"},
	} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		for k := range m {
			if k == "" || k[0] < 'A' || k[0] > 'Z' || strings.Contains(k, "_") {
				t.Errorf("%s DTO key %q is not a Go-style field name", name, k)
			}
		}
	}
}

func TestDopplerOptions(t *testing.T) {
	s := New(t.TempDir(), Dependencies{Getenv: os.Getenv})
	strip, err := s.dopplerOptions(RunRequest{Mode: "strip", Mono: true, Strength: 1, Decoy: true}, "in.mp4", "out.mp4", progressSpan{0, 100}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strip.Mono || strip.Strength != 0 || !strip.Decoy {
		t.Fatalf("strip should keep mono and decoys and ignore destroy-only settings: %+v", strip)
	}
	destroy, err := s.dopplerOptions(RunRequest{Mode: "destroy", Strategy: "warp", Strength: 0.5, Decoy: true}, "in.mp4", "out.mp4", progressSpan{20, 75}, "")
	if err != nil {
		t.Fatal(err)
	}
	if destroy.Mono || destroy.Strength != 0.5 || !destroy.Decoy || destroy.Strategy != "warp" {
		t.Fatalf("destroy settings not passed through: %+v", destroy)
	}
	if err := validateRun(RunRequest{Doppler: true, Strength: 1.5}, []fileItem{{input: "a.mp4"}}); err == nil {
		t.Fatal("expected out-of-range strength to be rejected")
	}
}

func TestPreferFindings(t *testing.T) {
	pre := []scrub.Finding{{Detail: "GPS", Value: "1,2"}}
	empty := []scrub.Finding(nil)
	got := preferFindings(pre, empty)
	if len(got) != 1 || got[0].Detail != "GPS" {
		t.Fatalf("expected original findings, got %#v", got)
	}
	got = preferFindings(nil, pre)
	if len(got) != 1 {
		t.Fatalf("fallback %#v", got)
	}
}
