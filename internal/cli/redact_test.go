package cli

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/desktop"
	"github.com/JoshJancula/noppler/internal/history"
	"github.com/JoshJancula/noppler/internal/redact"
)

func runCLI(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	t.Setenv("NOPPLER_STATE_DIR", t.TempDir())
	var out, errBuf bytes.Buffer
	cmd := NewCommand("dev", bytes.NewReader(nil), &out, &errBuf)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errBuf.String(), err
}

// writeTestPhoto writes a w by h photo with varied pixels as PNG or JPEG.
func writeTestPhoto(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x * 7), uint8(y * 5), uint8(x ^ y), 255})
		}
	}
	var buf bytes.Buffer
	var err error
	if filepath.Ext(path) == ".png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestParseBoxes(t *testing.T) {
	got, err := parseBoxes([]string{"1,2,3,4", " 10, 20 ,30,40"})
	if err != nil || len(got) != 2 || got[1] != (redact.Rect{X: 10, Y: 20, Width: 30, Height: 40}) {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"1,2,3", "1,2,3,4,5", "1,2,x,4", "1.5,2,3,4"} {
		if _, err := parseBoxes([]string{bad}); err == nil {
			t.Fatalf("%q should be rejected", bad)
		}
	}
}

func TestRedactWritesWithBoxes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my photos")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "shot one.png")
	writeTestPhoto(t, in, 64, 48)
	stdout, stderr, err := runCLI(t, "redact", "--no-detect", "--box", "0,0,10,10", in)
	if err != nil {
		t.Fatalf("%v %s", err, stderr)
	}
	want := filepath.Join(dir, "shot one_redacted.png")
	if stdout != want+"\n" {
		t.Fatalf("stdout %q", stdout)
	}
	link := filepath.ToSlash(strings.ReplaceAll(want, " ", "%20"))
	if !strings.HasPrefix(link, "/") {
		link = "/" + link // Windows drive paths: file:///C:/...
	}
	if !strings.Contains(stderr, "file://"+link) {
		t.Fatalf("stderr has no escaped file link: %q", stderr)
	}
	if !strings.Contains(stderr, "Check the file before you share it.") {
		t.Fatal("reminder missing")
	}
	// A second run never replaces the first output.
	stdout, _, err = runCLI(t, "redact", "--no-detect", "--box", "0,0,10,10", in)
	if err != nil || stdout != filepath.Join(dir, "shot one_redacted-1.png")+"\n" {
		t.Fatalf("second run: %q %v", stdout, err)
	}
}

func TestRedactRelativeOutputIsPrintedAbsolute(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "a.png")
	writeTestPhoto(t, in, 16, 16)
	t.Chdir(dir)
	stdout, stderr, err := runCLI(t, "redact", "--no-detect", "--box", "0,0,4,4", "-o", "out", in)
	want := filepath.Join(dir, "out.png")
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		want = filepath.Join(real, "out.png") // macOS temp dirs sit behind /var -> /private/var
	}
	if err != nil || (stdout != want+"\n" && stdout != filepath.Join(dir, "out.png")+"\n") {
		t.Fatalf("stdout %q err %v", stdout, err)
	}
	if !strings.Contains(stderr, "file:///") {
		t.Fatalf("stderr %q", stderr)
	}
}

func TestRedactRefusesWithoutBoxes(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "a.png")
	writeTestPhoto(t, in, 32, 32)
	_, _, err := runCLI(t, "redact", "--no-detect", in)
	if err == nil || !strings.Contains(err.Error(), "--list") {
		t.Fatalf("got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("wrote files: %v", entries)
	}
}

func TestRedactRejectsBadBoxesAndExtensions(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "a.jpg")
	writeTestPhoto(t, in, 32, 32)
	if _, _, err := runCLI(t, "redact", "--no-detect", "--box", "30,30,5,5", in); err == nil {
		t.Fatal("a box outside the photo must be rejected")
	}
	if _, _, err := runCLI(t, "redact", "--no-detect", "--box", "0,0,5,5", "-o", filepath.Join(dir, "out.png"), in); err == nil ||
		!strings.Contains(err.Error(), ".jpg") {
		t.Fatalf("wrong extension: %v", err)
	}
	stdout, _, err := runCLI(t, "redact", "--no-detect", "--box", "0,0,5,5", "-o", filepath.Join(dir, "out"), in)
	if err != nil || stdout != filepath.Join(dir, "out.jpg")+"\n" {
		t.Fatalf("missing extension: %q %v", stdout, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("unexpected files: %v", entries)
	}
}

func TestRedactListWritesNothing(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "a.png")
	writeTestPhoto(t, in, 40, 30)
	stdout, _, err := runCLI(t, "redact", "--list", in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "a.png: 40x30, saves as png") || !strings.Contains(stdout, "detection: none") {
		t.Fatalf("stdout %q", stdout)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("--list wrote files: %v", entries)
	}
}

func TestRedactDetectionUnavailable(t *testing.T) {
	real := suggest
	t.Cleanup(func() { suggest = real })
	suggest = func(*redact.Snapshot, redact.DetectParams) ([]redact.Rect, redact.Status) {
		return nil, redact.StatusUnavailable
	}
	in := filepath.Join(t.TempDir(), "a.png")
	writeTestPhoto(t, in, 20, 20)
	_, stderr, err := runCLI(t, "redact", "--box", "0,0,4,4", in)
	if err != nil || !strings.Contains(stderr, "Face detection could not run") || !strings.Contains(stderr, "--box") {
		t.Fatalf("%v %q", err, stderr)
	}
}

func TestFileURL(t *testing.T) {
	if got := fileURL("/a b/c#d.png"); got != "file:///a%20b/c%23d.png" {
		t.Fatalf("got %q", got)
	}
	if got := fileURL(`C:\Users\a b\c.jpg`); filepath.Separator == '\\' && got != "file:///C:/Users/a%20b/c.jpg" {
		t.Fatalf("got %q", got)
	}
}

// photoDialogs answers the desktop save dialog with a fixed path.
type photoDialogs struct{ files []string }

func (d photoDialogs) OpenScrubFiles(context.Context, string) ([]string, error) { return d.files, nil }
func (photoDialogs) SaveMedia(context.Context, string, string) (string, error)  { return "", nil }
func (photoDialogs) SaveLogs(context.Context, string, string) (string, error)   { return "", nil }
func (photoDialogs) SaveVideo(context.Context, string, string) (string, error)  { return "", nil }
func (photoDialogs) OpenPhoto(context.Context, string) (string, error)          { return "", nil }
func (photoDialogs) SavePhoto(_ context.Context, _, def, _ string) (string, error) {
	return strings.Replace(def, "_redacted", "_desktop", 1), nil
}

func TestRedactMatchesDesktopExport(t *testing.T) {
	for _, name := range []string{"p.png", "p.jpg"} {
		dir := t.TempDir()
		in := filepath.Join(dir, name)
		writeTestPhoto(t, in, 70, 50)
		stdout, _, err := runCLI(t, "redact", "--no-detect", "--box", "3,4,20,10", "--box", "40,30,9,9", in)
		if err != nil {
			t.Fatal(err)
		}
		cliOut, _ := os.ReadFile(strings.TrimSpace(stdout))

		svc := desktop.New(desktop.Dependencies{
			Dialogs: photoDialogs{files: []string{in}},
			Getenv:  os.Getenv,
			History: history.New(filepath.Join(t.TempDir(), "history.json")),
		})
		if _, err := svc.SelectFiles(); err != nil {
			t.Fatal(err)
		}
		opened, err := svc.OpenRedaction(0)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := svc.ExportRedaction(opened.SessionID, []desktop.RedactBox{{X: 3, Y: 4, Width: 20, Height: 10, Style: "box", Opacity: 1}, {X: 40, Y: 30, Width: 9, Height: 9, Style: "box", Opacity: 1}})
		if err != nil {
			t.Fatal(err)
		}
		deskOut, _ := os.ReadFile(saved.Path)
		if len(cliOut) == 0 || !bytes.Equal(cliOut, deskOut) {
			t.Fatalf("%s: CLI and desktop exports differ (%d vs %d bytes)", name, len(cliOut), len(deskOut))
		}
	}
}

func TestRedactStylesAndWarnings(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "a.png")
	writeTestPhoto(t, in, 60, 60)
	_, stderr, err := runCLI(t, "redact", "--no-detect", "--box", "10,10,40,40", "--style", "blur", in)
	if err != nil || strings.Contains(stderr, "Warning:") {
		t.Fatalf("default blur: %v %q", err, stderr)
	}
	_, stderr, err = runCLI(t, "redact", "--no-detect", "--box", "10,10,40,40", "--style", "blur", "--blur", "0.05", in)
	if err != nil || !strings.Contains(stderr, "below the measured minimum") {
		t.Fatalf("weak blur: %v %q", err, stderr)
	}
	_, stderr, err = runCLI(t, "redact", "--no-detect", "--box", "10,10,40,40", "--opacity", "0.5", in)
	if err != nil || !strings.Contains(stderr, "below full opacity") {
		t.Fatalf("see-through box: %v %q", err, stderr)
	}
	if _, _, err := runCLI(t, "redact", "--no-detect", "--box", "10,10,40,40", "--style", "mosaic", in); err == nil {
		t.Fatal("an unknown style must be refused")
	}
	if _, _, err := runCLI(t, "redact", "--no-detect", "--box", "10,10,40,40", "--level", "strong", in); err == nil || !strings.Contains(err.Error(), "only to --style cloak") {
		t.Fatalf("--level on a box style: %v", err)
	}
	if _, _, err := runCLI(t, "redact", "--no-detect", "--box", "10,10,40,40", "--style", "cloak", "--level", "extreme", in); err == nil {
		t.Fatal("an unknown cloak level must be refused")
	}
	if _, _, err := runCLI(t, "redact", "--no-detect", "--box", "10,10,40,40", "--opacity", "0", in); err == nil {
		t.Fatal("zero opacity must be refused")
	}
}

func TestRedactCloakNoFace(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "a.png")
	writeTestPhoto(t, in, 60, 60)
	_, _, err := runCLI(t, "redact", "--no-detect", "--box", "10,10,40,40", "--style", "cloak", in)
	if err == nil || !strings.Contains(err.Error(), "box 1: no face was found for the cloak") {
		t.Fatalf("cloak without a face: %v", err)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "*_redacted*")); len(matches) != 0 {
		t.Fatalf("a failed cloak wrote %v", matches)
	}
}

func TestRedactCloakProgressAndCheck(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "a.png")
	writeTestPhoto(t, in, 80, 60)
	realSave, realCheck := saveRedaction, checkSaved
	t.Cleanup(func() { saveRedaction, checkSaved = realSave, realCheck })
	var got []redact.Mask
	saveRedaction = func(s *redact.Snapshot, ctx context.Context, dest string, masks []redact.Mask, progress func(redact.CloakProgress)) (string, error) {
		got = masks
		rects := make([]redact.Rect, len(masks))
		for i, m := range masks {
			rects[i] = m.Rect
			for step := 0; step <= 20; step++ {
				progress(redact.CloakProgress{Face: i + 1, Faces: len(masks), Step: step, Steps: 20})
			}
		}
		return realSave(s, ctx, dest, redact.Boxes(rects...), nil)
	}
	checkSaved = func(*redact.Snapshot, image.Image) ([]redact.Face, []redact.FaceEffect, error) {
		return []redact.Face{{X: 10, Y: 10, Width: 20, Height: 20}, {X: 60, Y: 40, Width: 10, Height: 10}},
			[]redact.FaceEffect{{Found: true, Similarity: 0.031}, {Found: true, Similarity: 0.58, Match: true}}, nil
	}
	stdout, stderr, err := runCLI(t, "redact", "--no-detect", "--box", "5,5,30,30", "--box", "40,5,30,30",
		"--style", "cloak", "--level", "strong", "--faint-blur", in)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Style != redact.StyleCloak || got[0].Level != redact.CloakStrong || !got[1].FaintBlur {
		t.Fatalf("masks: %+v", got)
	}
	if strings.TrimSpace(stdout) == "" {
		t.Fatal("no output path on stdout")
	}
	if n := strings.Count(stderr, "] cloak: face"); n < 4 || n > 24 {
		t.Fatalf("%d progress lines:\n%s", n, stderr)
	}
	for _, want := range []string{
		"[  0%] cloak: face 1 of 2", "[100%] cloak: face 2 of 2",
		"face 1 at 10,10,20,20: 3% match, not recognised as the same person",
		"face 2 at 60,40,10,10 (not covered by a box): 58% match, still recognised as the same person",
		"36.4%",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if _, stderr, err = runCLI(t, "redact", "--no-detect", "--box", "5,5,30,30", "--style", "cloak", "--no-check", in); err != nil || strings.Contains(stderr, "Recognition check") {
		t.Fatalf("--no-check: %v\n%s", err, stderr)
	}
}
