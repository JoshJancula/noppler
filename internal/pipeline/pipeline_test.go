package pipeline

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/ffmpeg"
)

type fakeMedia struct {
	probe ffmpeg.Info
	t     *testing.T
}

func (f fakeMedia) Local() bool { return true }

func (f fakeMedia) Probe(context.Context, string) (ffmpeg.Info, error) {
	return f.probe, nil
}

func (f fakeMedia) ExtractWAV(_ context.Context, _, outputWAV string) error {
	rate, chans := 8000, 1
	n := rate // 1 second
	samples := make([]float64, n)
	for i := range samples {
		// Mix speech-band tone + hum tone.
		samples[i] = 0.3*math.Sin(2*math.Pi*1000*float64(i)/float64(rate)) +
			0.3*math.Sin(2*math.Pi*100*float64(i)/float64(rate))
	}
	return writeWAV(outputWAV, dsp.PCM{SampleRate: rate, Channels: chans, Samples: samples})
}

func (f fakeMedia) Remux(_ context.Context, _, _, outputMedia, _ string) error {
	return os.WriteFile(outputMedia, []byte("fake-mp4"), 0o640)
}

func (f fakeMedia) EncodeAudio(_ context.Context, _, outputMedia string) error {
	return os.WriteFile(outputMedia, []byte("fake-audio"), 0o640)
}

func TestProcessStrip(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.mp4")
	out := filepath.Join(dir, "out.mp4")
	if err := os.WriteFile(in, []byte("video"), 0o640); err != nil {
		t.Fatal(err)
	}
	var stages []string
	res, err := Process(context.Background(), Options{
		Input:  in,
		Output: out,
		Mode:   ModeStrip,
		Media: fakeMedia{probe: ffmpeg.Info{
			HasAudio: true, HasVideo: true, SampleRate: 8000, Channels: 1, DurationSec: 1,
		}},
		OnProgress: func(p Progress) { stages = append(stages, p.Stage) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != out {
		t.Fatalf("output %q", res.Output)
	}
	b, err := os.ReadFile(out)
	if err != nil || string(b) != "fake-mp4" {
		t.Fatalf("bad output file: %v %q", err, b)
	}
	for _, need := range []string{"validate", "probe", "extract", "dsp", "remux", "done"} {
		if !containsStage(stages, need) {
			t.Fatalf("missing stage %s in %v", need, stages)
		}
	}
}

func TestProcessAudioOnly(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "clip.wav")
	out := filepath.Join(dir, "clip_out.wav")
	if err := os.WriteFile(in, []byte("audio"), 0o640); err != nil {
		t.Fatal(err)
	}
	var stages []string
	res, err := Process(context.Background(), Options{
		Input:  in,
		Output: out,
		Mode:   ModeStrip,
		Media: fakeMedia{probe: ffmpeg.Info{
			HasAudio: true, HasVideo: false, SampleRate: 8000, Channels: 1,
		}},
		OnProgress: func(p Progress) { stages = append(stages, p.Stage) },
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(res.Output)
	if err != nil || string(b) != "fake-audio" {
		t.Fatalf("bad output: %v %q", err, b)
	}
	if !containsStage(stages, "encode") || containsStage(stages, "remux") {
		t.Fatalf("stages %v", stages)
	}
}

func TestProcessDestroy(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.mov")
	if err := os.WriteFile(in, []byte("video"), 0o640); err != nil {
		t.Fatal(err)
	}
	res, err := Process(context.Background(), Options{
		Input:    in,
		Mode:     ModeDestroy,
		Strategy: dsp.StrategyNoise,
		Seed:     1,
		Media: fakeMedia{probe: ffmpeg.Info{
			HasAudio: true, HasVideo: true, SampleRate: 8000, Channels: 1,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(res.Output); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Output) != "in_noppler.mov" {
		t.Fatalf("default output %q", res.Output)
	}
}

func TestProcessRejectsSamePath(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.mp4")
	_ = os.WriteFile(in, []byte("x"), 0o640)
	_, err := Process(context.Background(), Options{
		Input:  in,
		Output: in,
		Mode:   ModeStrip,
		Media:  fakeMedia{probe: ffmpeg.Info{HasAudio: true, SampleRate: 8000, Channels: 1}},
	})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestProcessReplaceOriginal(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.mp4")
	if err := os.WriteFile(in, []byte("video"), 0o640); err != nil {
		t.Fatal(err)
	}
	res, err := Process(context.Background(), Options{
		Input:           in,
		Mode:            ModeStrip,
		ReplaceOriginal: true,
		Media:           fakeMedia{probe: ffmpeg.Info{HasAudio: true, SampleRate: 8000, Channels: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != in {
		t.Fatalf("output %q want %q", res.Output, in)
	}
	got, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "fake-audio" && string(got) != "fake-mp4" {
		t.Fatalf("unexpected replaced content %q", got)
	}
}

func containsStage(stages []string, want string) bool {
	for _, s := range stages {
		if s == want {
			return true
		}
	}
	return false
}
