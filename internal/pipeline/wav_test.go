package pipeline

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/JoshJancula/noppler/internal/dsp"
)

func TestWAVRoundTrip(t *testing.T) {
	rate, chans := 8000, 1
	n := rate / 10
	samples := make([]float64, n)
	for i := range samples {
		samples[i] = 0.25 * math.Sin(2*math.Pi*440*float64(i)/float64(rate))
	}
	in := dsp.PCM{SampleRate: rate, Channels: chans, Samples: samples}
	path := filepath.Join(t.TempDir(), "t.wav")
	if err := writeWAV(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := readWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.SampleRate != rate || out.Channels != chans || len(out.Samples) != len(samples) {
		t.Fatalf("%+v", out)
	}
}

func TestDefaultOutputPath(t *testing.T) {
	got := defaultOutputPath("/a/b/clip.mp4")
	if got != "/a/b/clip_noppler.mp4" {
		t.Fatalf("%q", got)
	}
}
