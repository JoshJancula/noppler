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
	save, logs string
	scrubFiles []string
	// savePhoto answers SavePhoto.
	savePhoto func(defaultPath, format string) string
	// openPhoto answers OpenPhoto; nil is a dismissed dialog.
	openPhoto func() string
	// saveVideo answers SaveVideo; nil is a dismissed dialog.
	saveVideo func(defaultPath string) string
}

func (f fakeDialogs) OpenPhoto(context.Context, string) (string, error) {
	if f.openPhoto == nil {
		return "", nil
	}
	return f.openPhoto(), nil
}

func (f fakeDialogs) SaveVideo(_ context.Context, _, def string) (string, error) {
	if f.saveVideo == nil {
		return "", nil
	}
	return f.saveVideo(def), nil
}

func (f fakeDialogs) OpenScrubFiles(context.Context, string) ([]string, error) {
	return f.scrubFiles, nil
}
func (f fakeDialogs) SaveMedia(context.Context, string, string) (string, error) {
	return f.save, nil
}
func (f fakeDialogs) SaveLogs(context.Context, string, string) (string, error) { return f.logs, nil }
func (f fakeDialogs) SavePhoto(_ context.Context, _, def, format string) (string, error) {
	if f.savePhoto == nil {
		return "", nil
	}
	return f.savePhoto(def, format), nil
}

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

func TestServiceInfo(t *testing.T) {
	t.Setenv("NOPPLER_STATE_DIR", t.TempDir())
	s := newTestService(t, Dependencies{Events: &fakeEvents{}, Version: "test"})
	if s.GetVersion() != "test" {
		t.Fatal(s.GetVersion())
	}
	if s.Platform() == "" {
		t.Fatal("platform")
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
	writeFile(t, good, png)
	ev := &fakeEvents{}
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{good, bad}}, Events: ev})
	inspect := RunRequest{Inspect: true, KeepOrientation: true}
	if _, err := s.Run(inspect); err == nil {
		t.Fatal("expected error before files are chosen")
	}
	if _, err := s.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	out, err := s.Run(inspect)
	res := out.ScrubResults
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
	out, err = s.Run(RunRequest{Scrub: true, KeepOrientation: true})
	res = out.ScrubResults
	if err != nil || !res[0].Verified || res[0].Output != filepath.Join(dir, "p_clean.png") {
		t.Fatalf("%v %+v", err, res)
	}
	if ev.n == 0 {
		t.Fatal("no progress events")
	}
}

func TestRunValidation(t *testing.T) {
	dir := t.TempDir()
	img := writeFile(t, filepath.Join(dir, "p.png"), []byte("\x89PNG\r\n\x1a\n"))
	wav := writeFile(t, filepath.Join(dir, "a.wav"), []byte("RIFF"))
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{img, wav}}})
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

	s2 := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{img}}})
	if _, err := s2.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Run(RunRequest{Doppler: true, Mode: "strip"}); err == nil {
		t.Fatal("expected non-media doppler rejection")
	}
	s3 := newTestService(t, Dependencies{
		Dialogs: fakeDialogs{
			scrubFiles: []string{wav},
			save:       filepath.Join(dir, "out_noppler.wav"),
		},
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
		writeFile(t, p, []byte("\x89PNG\r\n\x1a\n"))
	}
	outB := filepath.Join(dir, "custom_b.png")
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{a, b, c}, save: outB}})
	items, err := s.SelectFiles()
	if err != nil || len(items) != 3 {
		t.Fatalf("%v %+v", err, items)
	}
	left, err := s.RemoveFile(1)
	if err != nil || len(left) != 2 || left[0].Input != a || left[1].Input != c {
		t.Fatalf("remove middle: %v %+v", err, left)
	}
	// Re-select full set, set output on index 1, scrub honors it.
	s = newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{a, b}, save: outB}})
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
	writeFile(t, a, png)
	writeFile(t, b, png)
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
	s := New(Dependencies{Getenv: os.Getenv})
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
	if key := validateRun(RunRequest{Doppler: true, Strength: 1.5}, []fileItem{{input: "a.mp4"}}); key != "error.strength" {
		t.Fatalf("out-of-range strength: got %q", key)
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

func TestMapProgress(t *testing.T) {
	cases := []struct {
		local, lo, hi, want int
	}{
		{0, 0, 100, 0},
		{100, 0, 100, 100},
		{50, 20, 75, 47},
		{0, 20, 75, 20},
		{100, 20, 75, 75},
		{100, 75, 100, 100},
		{0, 70, 80, 70},
		{100, 70, 80, 80},
		{150, 0, 100, 100},
		{-10, 0, 100, 0},
		{50, 80, 20, 50}, // swapped bounds
	}
	for _, c := range cases {
		if got := mapProgress(c.local, c.lo, c.hi); got != c.want {
			t.Fatalf("mapProgress(%d,%d,%d)=%d want %d", c.local, c.lo, c.hi, got, c.want)
		}
	}
}

func TestProgressSpanSlice(t *testing.T) {
	sp := progressSpan{25, 100}
	if got := sp.slice(0, 2); got != (progressSpan{25, 62}) {
		t.Fatalf("file 0: %+v", got)
	}
	if got := sp.slice(1, 2); got != (progressSpan{62, 100}) {
		t.Fatalf("file 1: %+v", got)
	}
	if got := (progressSpan{}).orFull(); got != (progressSpan{0, 100}) {
		t.Fatalf("orFull: %+v", got)
	}
}

func TestProgressSpanPct(t *testing.T) {
	sp := progressSpan{0, 50}
	if got := sp.pct(0, 20); got != (progressSpan{0, 10}) {
		t.Fatalf("pct 0-20: %+v", got)
	}
	if got := sp.pct(20, 75); got != (progressSpan{10, 37}) {
		t.Fatalf("pct 20-75: %+v", got)
	}
	if got := sp.pct(75, 100); got != (progressSpan{37, 50}) {
		t.Fatalf("pct 75-100: %+v", got)
	}
}

// writeFile writes body to path and returns path.
func writeFile(t *testing.T, path string, body []byte) string {
	t.Helper()
	if err := os.WriteFile(path, body, 0o640); err != nil {
		t.Fatal(err)
	}
	return path
}

// newTestService is a Service with the process environment and its own
// history file.
func newTestService(t *testing.T, deps Dependencies) *Service {
	t.Helper()
	deps.Getenv = os.Getenv
	deps.History = history.New(filepath.Join(t.TempDir(), "history.json"))
	return New(deps)
}

func TestScrubToDTOCoords(t *testing.T) {
	dto := scrubToDTO("/a/p.jpg", scrub.Result{Found: []scrub.Finding{
		{Container: "exif", Category: scrub.CatLocation, Detail: "GPS", Value: "1.000000 N, 2.000000 E", Coord: &scrub.Coord{Lat: 1, Lon: 2}},
		{Container: "tag", Category: scrub.CatLocation, Detail: "location", Value: "33.856800 S, 151.215300 E"},
		{Container: "tag", Category: scrub.CatLocation, Detail: "place", Value: "Sydney"},
		{Container: "exif", Category: scrub.CatDevice, Detail: "camera model", Value: "1.000000 N, 2.000000 E"},
	}}, nil)
	got := map[string]ScrubItem{}
	for _, g := range dto.Groups {
		for _, it := range g.Items {
			got[it.Label] = it
		}
	}
	if it := got["GPS"]; it.Lat == nil || *it.Lat != 1 || *it.Lon != 2 {
		t.Errorf("structured coord: %+v", it)
	}
	if it := got["location"]; it.Lat == nil || *it.Lat != -33.8568 || *it.Lon != 151.2153 {
		t.Errorf("coord parsed from the value: %+v", it)
	}
	if p := got["location"].Place; p == nil || p.Name != "Sydney" || p.Country != "Australia" {
		t.Errorf("nearest place: %+v", p)
	}
	if got["GPS"].Place != nil {
		t.Errorf("a place for 1 N, 2 E, in the sea: %+v", got["GPS"].Place)
	}
	if got["place"].Lat != nil || got["camera model"].Lat != nil {
		t.Error("coords on an item that is not a position")
	}
	b, _ := json.Marshal(got["place"])
	if strings.Contains(string(b), "Lat") {
		t.Errorf("empty coords serialised: %s", b)
	}
}
