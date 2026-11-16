package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
)

func TestAnalyzeReadsAudioAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.mp4")
	if err := os.WriteFile(in, []byte("video"), 0o640); err != nil {
		t.Fatal(err)
	}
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
	in := filepath.Join(dir, "in.mp4")
	if err := os.WriteFile(in, []byte("video"), 0o640); err != nil {
		t.Fatal(err)
	}
	_, err := Analyze(context.Background(), AnalyzeOptions{
		Input: in,
		Media: fakeMedia{probe: ffmpeg.Info{HasVideo: true}},
	})
	if err == nil || !strings.Contains(err.Error(), "no audio") {
		t.Fatalf("want a no-audio error, got %v", err)
	}
}
