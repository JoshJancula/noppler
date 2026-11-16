package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"os"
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
	log := opt.Logger
	if log == nil {
		log = slog.Default()
	}
	progress := opt.OnProgress
	if progress == nil {
		progress = func(Progress) {}
	}
	report := func(stage string, pct int, msg string) {
		progress(Progress{Stage: stage, Percent: pct, Message: msg})
		log.Info("analyze", "stage", stage, "percent", pct, "msg", msg)
	}

	report("validate", 5, "checking input")
	if opt.Input == "" {
		return AnalyzeResult{}, fmt.Errorf("analyze: input is required")
	}
	inAbs, err := filepath.Abs(opt.Input)
	if err != nil {
		return AnalyzeResult{}, err
	}
	if st, err := os.Stat(inAbs); err != nil || st.IsDir() {
		return AnalyzeResult{}, fmt.Errorf("analyze: input not found: %s", opt.Input)
	}

	workDir := opt.WorkDir
	if workDir == "" {
		workDir, err = os.MkdirTemp("", "noppler-analyze-*")
		if err != nil {
			return AnalyzeResult{}, err
		}
		defer os.RemoveAll(workDir)
	} else if err := os.MkdirAll(workDir, 0o750); err != nil {
		return AnalyzeResult{}, err
	}

	media := opt.Media
	if media == nil {
		client, err := ffmpeg.New(ffmpeg.Options{Image: opt.Image, WorkDir: workDir})
		if err != nil {
			return AnalyzeResult{}, err
		}
		media = client
	}

	staged := filepath.Join(workDir, "input"+ext(inAbs))
	if err := copyFile(inAbs, staged); err != nil {
		return AnalyzeResult{}, fmt.Errorf("analyze: stage input: %w", err)
	}
	report("probe", 15, "probing media")
	info, err := media.Probe(ctx, staged)
	if err != nil {
		return AnalyzeResult{}, err
	}
	if !info.HasAudio {
		return AnalyzeResult{}, fmt.Errorf("analyze: %s has no audio stream", filepath.Base(inAbs))
	}

	report("extract", 30, "extracting audio")
	wav := filepath.Join(workDir, "audio.wav")
	if err := media.ExtractWAV(ctx, staged, wav); err != nil {
		return AnalyzeResult{}, err
	}
	pcm, err := readWAV(wav)
	if err != nil {
		return AnalyzeResult{}, err
	}

	report("analyze", 50, "measuring audio cues")
	audio, err := dsp.AnalyzeProgress(ctx, pcm, func(pct int) {
		if pct < 50 {
			pct = 50
		}
		report("analyze", pct, "measuring audio cues")
	})
	if err != nil {
		return AnalyzeResult{}, err
	}
	report("done", 100, "analysis complete")
	return AnalyzeResult{Input: inAbs, Info: info, Audio: audio, Duration: time.Since(start)}, nil
}
