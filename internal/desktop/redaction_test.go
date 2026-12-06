package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/history"
	"github.com/JoshJancula/noppler/internal/i18n"
)

// writePhoto writes a w by h PNG filled with c.
func writePhoto(t *testing.T, path string, w, h int, c color.NRGBA) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, buf.Bytes())
}

// exportPath exports and returns only the path written.
func exportPath(s *Service, id string, masks []RedactBox) (string, error) {
	saved, err := s.ExportRedaction(id, masks)
	return saved.Path, err
}

// openFirst remembers the dialog's files and opens the first one.
func openFirst(t *testing.T, s *Service) (RedactionDTO, error) {
	t.Helper()
	if _, err := s.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	return s.OpenRedaction(0)
}

func msg(key string, vars map[string]string) string { return i18n.T("en", key, vars) }

func wantErr(t *testing.T, err error, key string, vars map[string]string) {
	t.Helper()
	if err == nil || err.Error() != msg(key, vars) {
		t.Fatalf("got %v, want %q", err, msg(key, vars))
	}
}

// saveCalls records SavePhoto arguments and answers with answer().
type saveCalls struct {
	n           int
	def, format string
	answer      func() string
}

func (c *saveCalls) fn(def, format string) string {
	c.n++
	c.def, c.format = def, format
	return c.answer()
}

func TestOpenRedaction(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 300, 200, color.NRGBA{40, 80, 120, 255})
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}}})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	if dto.SessionID == "" || dto.Name != "photo.png" || dto.Width != 300 || dto.Height != 200 {
		t.Fatalf("%+v", dto)
	}
	if dto.Detection != "none" || dto.Masks == nil || len(dto.Masks) != 0 || dto.OutputFormat != "png" {
		t.Fatalf("detection %q masks %v format %q", dto.Detection, dto.Masks, dto.OutputFormat)
	}
	if dto.SharingEdge != 1080 {
		t.Fatalf("sharing edge %d", dto.SharingEdge)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(dto.Preview))
	if err != nil || cfg.Width != dto.PreviewWidth || cfg.Height != dto.PreviewHeight || cfg.Width != 300 {
		t.Fatalf("preview %+v %v", cfg, err)
	}
}

func TestOpenRedactionErrors(t *testing.T) {
	dir := t.TempDir()
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{}})
	if _, err := s.OpenRedaction(0); err == nil {
		t.Fatal("an index outside the file list must be refused")
	}

	text := writeFile(t, filepath.Join(dir, "notes.jpg"), []byte("not a photo at all"))
	s = newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{text}}})
	_, err := openFirst(t, s)
	wantErr(t, err, "error.redact_format", nil)

	s = newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{filepath.Join(dir, "gone.png")}}})
	_, err = openFirst(t, s)
	wantErr(t, err, "error.not_found", nil)
}

func TestExportRedaction(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 64, 48, color.NRGBA{200, 150, 100, 255})
	calls := &saveCalls{}
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}, savePhoto: calls.fn}})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	// The source changes after opening: the export must come from the snapshot.
	writePhoto(t, src, 64, 48, color.NRGBA{0, 255, 0, 255})
	box := []RedactBox{{X: 10, Y: 10, Width: 20, Height: 10, Style: "box", Opacity: 1}}

	calls.answer = func() string { return "" }
	got, err := exportPath(s, dto.SessionID, box)
	if err != nil || got != "" {
		t.Fatalf("cancelled save: %q %v", got, err)
	}
	if calls.def != filepath.Join(dir, "photo_redacted.png") || calls.format != "png" {
		t.Fatalf("save dialog got %q %q", calls.def, calls.format)
	}

	calls.answer = func() string { return filepath.Join(dir, "out") }
	got, err = exportPath(s, dto.SessionID, box)
	if err != nil || got != filepath.Join(dir, "out.png") {
		t.Fatalf("after a cancelled save the session still exports: %q %v", got, err)
	}
	img := decodePNG(t, got)
	if c := color.NRGBAModel.Convert(img.At(15, 15)).(color.NRGBA); c != (color.NRGBA{0, 0, 0, 255}) {
		t.Fatalf("box not black: %v", c)
	}
	if c := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA); c != (color.NRGBA{200, 150, 100, 255}) {
		t.Fatalf("export did not come from the snapshot: %v", c)
	}

	// An existing destination is never replaced.
	got, err = exportPath(s, dto.SessionID, box)
	if err != nil || got != filepath.Join(dir, "out-1.png") {
		t.Fatalf("second export: %q %v", got, err)
	}

	entries, _ := s.ListHistory()
	if len(entries) != 2 || entries[0].Action != history.ActionRedact || entries[0].Kind != "image" ||
		entries[0].Input != src || entries[0].Output != got {
		t.Fatalf("history %+v", entries)
	}
}

func decodePNG(t *testing.T, path string) image.Image {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestExportRedactionRejects(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 64, 48, color.NRGBA{1, 2, 3, 255})
	calls := &saveCalls{answer: func() string { return filepath.Join(dir, "out.jpg") }}
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}, savePhoto: calls.fn}})
	first, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	box := []RedactBox{{X: 0, Y: 0, Width: 5, Height: 5, Style: "box", Opacity: 1}}

	_, err = exportPath(s, first.SessionID, box)
	wantErr(t, err, "error.redact_extension", map[string]string{"ext": ".png"})

	if _, err := exportPath(s, first.SessionID, []RedactBox{{X: 60, Y: 0, Width: 5, Height: 5, Style: "box", Opacity: 1}}); err == nil {
		t.Fatal("a box outside the photo must be rejected")
	}
	_, err = exportPath(s, first.SessionID, nil)
	wantErr(t, err, "redact.save_need_box", nil)
	if calls.n != 1 {
		t.Fatalf("save dialog opened %d times; invalid requests must not reach it", calls.n)
	}

	second, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	_, err = exportPath(s, first.SessionID, box)
	wantErr(t, err, "error.redact_session", nil)
	_, err = exportPath(s, "", box)
	wantErr(t, err, "error.redact_session", nil)

	s.CloseRedaction(first.SessionID) // stale: does nothing
	calls.answer = func() string { return filepath.Join(dir, "missing-folder", "out.png") }
	if _, err := exportPath(s, second.SessionID, box); err == nil {
		t.Fatal("a write into a missing folder should fail")
	}
	calls.answer = func() string { return filepath.Join(dir, "ok.png") }
	if _, err := exportPath(s, second.SessionID, box); err != nil {
		t.Fatalf("a failed write must leave the session open: %v", err)
	}
	s.CloseRedaction(second.SessionID)
	_, err = exportPath(s, second.SessionID, box)
	wantErr(t, err, "error.redact_session", nil)

	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("unexpected files: %v", entries)
	}
}

func TestRedactionWaitsForABatchRun(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 8, 8, color.NRGBA{1, 2, 3, 255})
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}, savePhoto: func(string, string) string {
		return filepath.Join(dir, "out.png")
	}}})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	_, done, err := s.begin() // a batch run in progress
	if err != nil {
		t.Fatal(err)
	}
	_, err = openFirst(t, s)
	wantErr(t, err, "error.busy", nil)
	_, err = exportPath(s, dto.SessionID, []RedactBox{{X: 0, Y: 0, Width: 1, Height: 1, Style: "box", Opacity: 1}})
	wantErr(t, err, "error.busy", nil)
	done()
	if got, err := exportPath(s, dto.SessionID, []RedactBox{{X: 0, Y: 0, Width: 1, Height: 1, Style: "box", Opacity: 1}}); err != nil || !strings.HasSuffix(got, "out.png") {
		t.Fatalf("after the run: %q %v", got, err)
	}
}

func TestOpenRedactionByIndex(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png")
	writePhoto(t, a, 10, 10, color.NRGBA{1, 2, 3, 255})
	writePhoto(t, b, 20, 12, color.NRGBA{1, 2, 3, 255})
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{a, b}}})
	if _, err := s.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	first, err := s.OpenRedaction(1)
	if err != nil || first.Name != "b.png" || first.Width != 20 {
		t.Fatalf("%+v %v", first, err)
	}
	second, err := s.OpenRedaction(0)
	if err != nil || second.Name != "a.png" {
		t.Fatalf("%+v %v", second, err)
	}
	_, err = exportPath(s, first.SessionID, []RedactBox{{X: 0, Y: 0, Width: 1, Height: 1, Style: "box", Opacity: 1}})
	wantErr(t, err, "error.redact_session", nil)
}

func TestExportRedactionPreviewsTheWrittenFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 64, 48, color.NRGBA{200, 150, 100, 255})
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}, savePhoto: func(string, string) string {
		return filepath.Join(dir, "out.png")
	}}})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.ExportRedaction(dto.SessionID, []RedactBox{{X: 0, Y: 0, Width: 32, Height: 48, Style: "box", Opacity: 1}})
	if err != nil || saved.Path != filepath.Join(dir, "out.png") || saved.PreviewWidth != 64 || saved.PreviewHeight != 48 {
		t.Fatalf("%+v %v", saved, err)
	}
	img, err := jpeg.Decode(bytes.NewReader(saved.Preview))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := img.At(10, 20).RGBA(); r>>8 > 8 || g>>8 > 8 || b>>8 > 8 {
		t.Fatalf("preview does not show the box: %d,%d,%d", r>>8, g>>8, b>>8)
	}
	if r, _, _, _ := img.At(50, 20).RGBA(); r>>8 < 180 {
		t.Fatalf("preview does not show the photo outside the box: %d", r>>8)
	}
}
