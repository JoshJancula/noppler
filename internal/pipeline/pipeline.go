// Package pipeline orchestrates extract → DSP → remux for noppler processing.
package pipeline

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/paths"
)

// Mode selects the immunization transform.
type Mode string

const (
	ModeStrip   Mode = "strip"
	ModeDestroy Mode = "destroy"
)

// Progress reports a processing stage.
type Progress struct {
	Stage   string
	Percent int
	Message string
}

// Media is the ffmpeg seam used by Process (real client or test fake).
type Media interface {
	Probe(ctx context.Context, mediaPath string) (ffmpeg.Info, error)
	ExtractWAV(ctx context.Context, inputMedia, outputWAV string) error
	Remux(ctx context.Context, mediaIn, audioWAV, outputMedia, videoCodec string) error
	EncodeAudio(ctx context.Context, audioWAV, outputMedia string) error
	Local() bool
}

// Options configures a single Process run.
type Options struct {
	Input    string
	Output   string
	Mode     Mode
	Strategy dsp.DestroyStrategy
	Image    string
	// Seed 0 (default) uses fresh crypto/rand randomness per run. Non-zero is
	// for reproducible tests only; never log or persist it.
	Seed     int64
	Strength float64
	// Decoy adds false Doppler passes (both modes).
	Decoy bool
	// Mono averages channels first, removing inter-channel bearing cues.
	Mono bool
	// ReplaceOriginal overwrites the input after staging work in WorkDir.
	ReplaceOriginal bool
	WorkDir         string // optional; empty creates a temp dir
	Media           Media  // optional; constructed when nil
	Logger          *slog.Logger
	OnProgress      func(Progress)
}

// Result is returned after a successful Process.
type Result struct {
	Output   string
	WorkDir  string
	Duration time.Duration
	Info     ffmpeg.Info
}

// Process runs validate → probe → extract → dsp → remux.
func Process(ctx context.Context, opt Options) (Result, error) {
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
		log.Info("pipeline", "stage", stage, "percent", pct, "msg", msg)
	}

	report("validate", 5, "checking inputs")
	if opt.Input == "" {
		return Result{}, fmt.Errorf("pipeline: input is required")
	}
	inAbs, err := filepath.Abs(opt.Input)
	if err != nil {
		return Result{}, err
	}
	if st, err := os.Stat(inAbs); err != nil || st.IsDir() {
		return Result{}, fmt.Errorf("pipeline: input not found: %s", opt.Input)
	}
	outAbs := opt.Output
	if opt.ReplaceOriginal {
		outAbs = inAbs
	} else if outAbs == "" {
		outAbs = defaultOutputPath(inAbs)
	} else {
		outAbs, err = filepath.Abs(outAbs)
		if err != nil {
			return Result{}, err
		}
	}
	if !opt.ReplaceOriginal {
		if outAbs == inAbs {
			return Result{}, fmt.Errorf("pipeline: output must differ from input")
		}
		outAbs = paths.Unused(outAbs)
	}
	switch opt.Mode {
	case ModeStrip, ModeDestroy:
	default:
		return Result{}, fmt.Errorf("pipeline: unknown mode %q", opt.Mode)
	}
	if opt.Mode == ModeDestroy {
		if opt.Strategy == "" {
			opt.Strategy = dsp.StrategyAuto
		}
		if opt.Strategy != dsp.StrategyNoise && opt.Strategy != dsp.StrategyWarp && opt.Strategy != dsp.StrategyAuto {
			return Result{}, fmt.Errorf("pipeline: unknown strategy %q", opt.Strategy)
		}
	}

	workDir := opt.WorkDir
	ownedWork := false
	if workDir == "" {
		workDir, err = os.MkdirTemp("", "noppler-*")
		if err != nil {
			return Result{}, err
		}
		ownedWork = true
	} else if err := os.MkdirAll(workDir, 0o750); err != nil {
		return Result{}, err
	}
	cleanup := func() {
		if ownedWork {
			_ = os.RemoveAll(workDir)
		}
	}

	media := opt.Media
	if media == nil {
		ffOpts := ffmpeg.Options{Image: opt.Image, WorkDir: workDir}
		client, err := ffmpeg.New(ffOpts)
		if err != nil {
			cleanup()
			return Result{}, err
		}
		media = client
	}

	stagedIn := filepath.Join(workDir, "input"+ext(inAbs))
	if err := copyFile(inAbs, stagedIn); err != nil {
		cleanup()
		return Result{}, fmt.Errorf("pipeline: stage input: %w", err)
	}
	rawWAV := filepath.Join(workDir, "audio.wav")
	procWAV := filepath.Join(workDir, "audio_processed.wav")
	stagedOut := filepath.Join(workDir, "output"+ext(outAbs))

	report("probe", 15, "probing media")
	info, err := media.Probe(ctx, stagedIn)
	if err != nil {
		cleanup()
		return Result{}, err
	}
	log.Info("probe", "duration_sec", info.DurationSec, "rate", info.SampleRate, "channels", info.Channels)

	report("extract", 30, "extracting audio")
	if err := media.ExtractWAV(ctx, stagedIn, rawWAV); err != nil {
		cleanup()
		return Result{}, err
	}

	report("dsp", 55, "applying "+string(opt.Mode))
	pcm, err := readWAV(rawWAV)
	if err != nil {
		cleanup()
		return Result{}, err
	}
	var processed dsp.PCM
	switch opt.Mode {
	case ModeStrip:
		processed, err = dsp.Strip(pcm, dsp.StripOptions{Downmix: opt.Mono, Seed: opt.Seed, Decoy: opt.Decoy})
	case ModeDestroy:
		processed, err = dsp.Destroy(pcm, dsp.DestroyOptions{
			Strategy: opt.Strategy,
			Seed:     opt.Seed,
			Strength: opt.Strength,
			Decoy:    opt.Decoy,
			Downmix:  opt.Mono,
		})
	}
	if err != nil {
		cleanup()
		return Result{}, err
	}
	if err := writeWAV(procWAV, processed); err != nil {
		cleanup()
		return Result{}, err
	}

	if info.HasVideo {
		report("remux", 80, "remuxing video")
		if err := media.Remux(ctx, stagedIn, procWAV, stagedOut, info.VideoCodec); err != nil {
			cleanup()
			return Result{}, err
		}
	} else {
		report("encode", 80, "encoding audio")
		if err := media.EncodeAudio(ctx, procWAV, stagedOut); err != nil {
			cleanup()
			return Result{}, err
		}
	}

	if err := os.MkdirAll(filepath.Dir(outAbs), 0o750); err != nil {
		cleanup()
		return Result{}, err
	}
	if opt.ReplaceOriginal {
		// Stage beside the original, then rename over it so a failed copy never
		// truncates the input mid-write.
		tmpFinal := filepath.Join(filepath.Dir(outAbs), ".noppler-replace-"+filepath.Base(outAbs))
		_ = os.Remove(tmpFinal)
		if err := copyFile(stagedOut, tmpFinal); err != nil {
			cleanup()
			return Result{}, fmt.Errorf("pipeline: write output: %w", err)
		}
		if err := os.Rename(tmpFinal, outAbs); err != nil {
			_ = os.Remove(outAbs)
			if err2 := os.Rename(tmpFinal, outAbs); err2 != nil {
				_ = os.Remove(tmpFinal)
				cleanup()
				return Result{}, fmt.Errorf("pipeline: replace original: %w", err2)
			}
		}
	} else if err := copyFile(stagedOut, outAbs); err != nil {
		cleanup()
		return Result{}, fmt.Errorf("pipeline: write output: %w", err)
	}

	report("done", 100, "wrote "+outAbs)
	cleanup()
	return Result{
		Output:   outAbs,
		WorkDir:  workDir,
		Duration: time.Since(start),
		Info:     info,
	}, nil
}

func defaultOutputPath(input string) string {
	ext := filepath.Ext(input)
	base := strings.TrimSuffix(input, ext)
	if ext == "" {
		ext = ".mp4"
	}
	return base + "_noppler" + ext
}

func ext(path string) string {
	e := filepath.Ext(path)
	if e == "" {
		return ".mp4"
	}
	return e
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}
