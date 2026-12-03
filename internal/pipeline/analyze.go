package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/ffmpeg"
)

// AnalyzeOptions configures a read-only Analyze run.
type AnalyzeOptions struct {
	Input      string
	Image      string
	WorkDir    string // optional; empty creates a temp dir
	Media      Media  // optional; constructed when nil
	Logger     *slog.Logger
	OnProgress func(Progress)
}

// AnalyzeResult is the audio analysis of one file.
type AnalyzeResult struct {
	Input    string
	Info     ffmpeg.Info
	Audio    dsp.Analysis
	Duration time.Duration
}

// Analyze extracts a file's audio and measures the location cues noppler's
// detectors find in it. It writes nothing beside the input.
func Analyze(ctx context.Context, opt AnalyzeOptions) (AnalyzeResult, error) {
	start := time.Now()
	j, err := newJob("analyze", opt.Input, opt.Logger, opt.OnProgress)
	if err != nil {
		return AnalyzeResult{}, err
	}
	defer j.close()
	if err := j.stage(opt.WorkDir, opt.Image, opt.Media); err != nil {
		return AnalyzeResult{}, err
	}
	j.report("probe", 15, "probing media")
	info, err := j.media.Probe(ctx, j.staged)
	if err != nil {
		return AnalyzeResult{}, err
	}
	if !info.HasAudio {
		return AnalyzeResult{}, fmt.Errorf("analyze: %s has no audio stream", filepath.Base(j.input))
	}

	j.report("extract", 30, "extracting audio")
	wav := filepath.Join(j.work, "audio.wav")
	if err := j.media.ExtractWAV(ctx, j.staged, wav); err != nil {
		return AnalyzeResult{}, err
	}
	pcm, err := readWAV(wav)
	if err != nil {
		return AnalyzeResult{}, err
	}

	j.report("analyze", 50, "measuring audio cues")
	audio, err := dsp.AnalyzeProgress(ctx, pcm, func(pct int) {
		j.report("analyze", max(pct, 50), "measuring audio cues")
	})
	if err != nil {
		return AnalyzeResult{}, err
	}
	j.report("done", 100, "analysis complete")
	return AnalyzeResult{Input: j.input, Info: info, Audio: audio, Duration: time.Since(start)}, nil
}
