package redact

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/JoshJancula/noppler/internal/scrub"
)

func TestOutputNames(t *testing.T) {
	jpg := decode(t, encodeJPEG(t, letterImage(16), 90))
	pngSnap := decode(t, encodePNG(t, letterImage(2)))
	heic := &Snapshot{img: jpg.img, source: scrub.FormatHEIF}
	defaults := []struct {
		s          *Snapshot
		src, want string
	}{
		{jpg, "/p/IMG_1.JPEG", "/p/IMG_1_redacted.JPEG"},
		{jpg, "/p/a.jpg", "/p/a_redacted.jpg"},
		{jpg, "/p/mislabelled.png", "/p/mislabelled_redacted.jpg"},
		{pngSnap, "/p/shot.png", "/p/shot_redacted.png"},
		{heic, "/p/IMG_2.HEIC", "/p/IMG_2_redacted.jpg"},
	}
	for _, c := range defaults {
		if got := c.s.DefaultOutput(c.src); got != c.want {
			t.Fatalf("%s: got %s, want %s", c.src, got, c.want)
		}
	}
	paths := []struct {
		s         *Snapshot
		in, want  string
		wrongWant string
	}{
		{jpg, "/p/out", "/p/out.jpg", ""},
		{jpg, "/p/out.JPG", "/p/out.JPG", ""},
		{heic, "/p/out.jpeg", "/p/out.jpeg", ""},
		{jpg, "/p/out.png", "", ".jpg"},
		{heic, "/p/out.heic", "", ".jpg"},
		{pngSnap, "/p/out.jpg", "", ".png"},
		{pngSnap, "/p/out", "/p/out.png", ""},
	}
	for _, c := range paths {
		got, err := c.s.OutputPath(c.in)
		var ext *ExtensionError
		if c.wrongWant != "" {
			if !errors.As(err, &ext) || ext.Want != c.wrongWant {
				t.Fatalf("%s: got %q %v, want extension error %s", c.in, got, err, c.wrongWant)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("%s: got %q %v", c.in, got, err)
		}
	}
}

func TestSaveNeverReplaces(t *testing.T) {
	dir := t.TempDir()
	s := decode(t, encodePNG(t, noise(40, 30, false)))
	dest := filepath.Join(dir, "photo_redacted.png")
	if err := os.WriteFile(dest, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.Save(dest, Boxes(Rect{0, 0, 10, 10}))
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(dir, "photo_redacted-1.png") {
		t.Fatalf("wrote %s", got)
	}
	if b, _ := os.ReadFile(dest); string(b) != "existing" {
		t.Fatal("an existing file was replaced")
	}
	written, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(written); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("staged file left behind: %v", entries)
	}
}

func TestSaveRejectsBadMasks(t *testing.T) {
	dir := t.TempDir()
	s := decode(t, encodePNG(t, noise(10, 10, false)))
	if _, err := s.Save(filepath.Join(dir, "x.png"), Boxes(Rect{5, 5, 10, 10})); !errors.Is(err, ErrMasks) {
		t.Fatalf("got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("wrote %v", entries)
	}
}

func TestPreview(t *testing.T) {
	big := &Snapshot{img: image.NewRGBA(image.Rect(0, 0, 3000, 1000))}
	data, w, h, err := big.Preview()
	if err != nil || w != 2560 || h != 853 {
		t.Fatalf("%dx%d %v", w, h, err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != w || cfg.Height != h {
		t.Fatalf("preview decodes as %+v %v", cfg, err)
	}
	small := decode(t, encodePNG(t, noise(64, 48, true)))
	if _, w, h, _ := small.Preview(); w != 64 || h != 48 {
		t.Fatalf("small photo previewed at %dx%d", w, h)
	}
}

func TestScaledAveragesAndKeeps16BitHighBytes(t *testing.T) {
	img := image.NewNRGBA64(image.Rect(0, 0, 4, 2))
	for i := 0; i < len(img.Pix); i += 8 {
		copy(img.Pix[i:], []byte{0x10, 0xFF, 0x20, 0xFF, 0x30, 0xFF, 0xFF, 0xFF})
	}
	img.Pix[0] = 0x50 // one pixel's red high byte
	out := (&Snapshot{img: img}).scaled(2)
	if out.Rect.Dx() != 2 || out.Rect.Dy() != 1 {
		t.Fatalf("scaled to %v", out.Rect)
	}
	// Left cell: reds 0x50, 0x10, 0x10, 0x10 average to 0x20.
	if got := out.Pix[:4]; !bytes.Equal(got, []byte{0x20, 0x20, 0x30, 0xFF}) {
		t.Fatalf("left cell %v", got)
	}
}

func TestSaveRetriesWhenTheNameIsTakenMeanwhile(t *testing.T) {
	dir := t.TempDir()
	s := decode(t, encodePNG(t, noise(10, 10, false)))
	dest := filepath.Join(dir, "x.png")
	real := writeNew
	t.Cleanup(func() { writeNew = real })
	taken := false
	writeNew = func(d string, perm os.FileMode, r io.Reader, check func(string) error) error {
		if !taken {
			taken = true
			if err := os.WriteFile(d, []byte("other program"), 0o600); err != nil {
				return err
			}
		}
		return real(d, perm, r, check)
	}
	got, err := s.Save(dest, Boxes(Rect{0, 0, 2, 2}))
	if err != nil || got != filepath.Join(dir, "x-1.png") {
		t.Fatalf("wrote %s %v", got, err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "other program" {
		t.Fatal("the other program's file was replaced")
	}
}
