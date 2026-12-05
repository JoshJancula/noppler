package redact

import (
	"context"
	"image/color"
	"os"
	"testing"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/scrub"
)

// TestTiledHEICWithFFmpeg decodes a generated 1200x800 grid HEIC (3x2 tiles
// of 512) with the ffmpeg this machine would use. It skips when that ffmpeg
// is missing or older than 9, which is the normal case without
// NOPPLER_FFMPEG_DIR pointing at a build-ffmpeg.sh output.
func TestTiledHEICWithFFmpeg(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ffmpeg")
	}
	c, err := ffmpeg.New(ffmpeg.Options{WorkDir: t.TempDir()})
	if err != nil {
		t.Skip(err)
	}
	if err := checkFFmpeg(c.Doctor(context.Background())); err != nil {
		t.Skip(err)
	}
	data, err := os.ReadFile("testdata/tiled.heic")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Decode(context.Background(), data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Width() != 1200 || s.Height() != 800 {
		t.Fatalf("decoded %dx%d, want the whole 1200x800 grid", s.Width(), s.Height())
	}
	near := func(c color.Color, r, g, b uint8) bool {
		n := color.NRGBAModel.Convert(c).(color.NRGBA)
		return diff(n.R, r) < 24 && diff(n.G, g) < 24 && diff(n.B, b) < 24
	}
	if !near(s.img.At(100, 100), 230, 20, 20) || !near(s.img.At(1100, 780), 20, 20, 230) {
		t.Fatalf("pattern is not upright: top-left %v, bottom-right %v", s.img.At(100, 100), s.img.At(1100, 780))
	}
	out, err := s.Render(Boxes(Rect{0, 0, 300, 200}))
	if err != nil {
		t.Fatal(err)
	}
	if scrub.Detect(out) != scrub.FormatJPEG {
		t.Fatal("HEIC export should be JPEG")
	}
}
