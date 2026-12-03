package pipeline

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/ffmpeg"
)

type fakeMedia struct {
	probe ffmpeg.Info
}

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
	writeFile(t, in, []byte("video"))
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
		if !slices.Contains(stages, need) {
			t.Fatalf("missing stage %s in %v", need, stages)
		}
	}
}

func TestProcessAudioOnly(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "clip.wav")
	out := filepath.Join(dir, "clip_out.wav")
	writeFile(t, in, []byte("audio"))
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
	if !slices.Contains(stages, "encode") || slices.Contains(stages, "remux") {
		t.Fatalf("stages %v", stages)
	}
}

func TestProcessDestroy(t *testing.T) {
	dir := t.TempDir()
	in := writeFile(t, filepath.Join(dir, "in.mov"), []byte("video"))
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
	in := writeFile(t, filepath.Join(dir, "in.mp4"), []byte("video"))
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

func TestAnalyzeReadsAudioAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	in := writeFile(t, filepath.Join(dir, "in.mp4"), []byte("video"))
	res, err := Analyze(context.Background(), AnalyzeOptions{
		Input: in,
		Media: fakeMedia{probe: ffmpeg.Info{HasAudio: true, HasVideo: true, SampleRate: 8000, Channels: 1, DurationSec: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Audio.SampleRate != 8000 || res.Audio.Channels != 1 || res.Audio.Stereo != nil {
		t.Fatalf("unexpected analysis: %+v", res.Audio)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("analyze wrote beside the input: %v", entries)
	}
}

func TestAnalyzeRejectsNoAudio(t *testing.T) {
	dir := t.TempDir()
	in := writeFile(t, filepath.Join(dir, "in.mp4"), []byte("video"))
	_, err := Analyze(context.Background(), AnalyzeOptions{
		Input: in,
		Media: fakeMedia{probe: ffmpeg.Info{HasVideo: true}},
	})
	if err == nil || !strings.Contains(err.Error(), "no audio") {
		t.Fatalf("want a no-audio error, got %v", err)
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
