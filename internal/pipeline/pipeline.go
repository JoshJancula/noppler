// Package pipeline orchestrates extract → DSP → remux for noppler processing.
package pipeline

import (
	"cmp"
	"context"
	"fmt"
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
	// Item and Items place a stage inside a list of like work, such as face
	// 2 of 3 while cloaking; Item counts from 1. Both are 0 when unused.
	Item  int
	Items int
}

// Media is the ffmpeg seam used by Process (real client or test fake).
type Media interface {
	Probe(ctx context.Context, mediaPath string) (ffmpeg.Info, error)
	ExtractWAV(ctx context.Context, inputMedia, outputWAV string) error
	Remux(ctx context.Context, mediaIn, audioWAV, outputMedia, videoCodec string) error
	EncodeAudio(ctx context.Context, audioWAV, outputMedia string) error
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
	// ReplaceOriginal writes over Output, or the input when Output is empty,
	// instead of an unused sibling.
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
	j, err := newJob("pipeline", opt.Input, opt.Logger, opt.OnProgress)
	if err != nil {
		return Result{}, err
	}
	outAbs, err := paths.Output(j.input, opt.Output, defaultOutputPath(j.input), opt.ReplaceOriginal)
	if err != nil {
		return Result{}, fmt.Errorf("pipeline: %w", err)
	}
	switch opt.Mode {
	case ModeStrip, ModeDestroy:
	default:
		return Result{}, fmt.Errorf("pipeline: unknown mode %q", opt.Mode)
	}
	if opt.Mode == ModeDestroy {
		opt.Strategy = cmp.Or(opt.Strategy, dsp.StrategyAuto)
		if opt.Strategy != dsp.StrategyNoise && opt.Strategy != dsp.StrategyWarp && opt.Strategy != dsp.StrategyAuto {
			return Result{}, fmt.Errorf("pipeline: unknown strategy %q", opt.Strategy)
		}
	}

	defer j.close()
	if err := j.stage(opt.WorkDir, opt.Image, opt.Media); err != nil {
		return Result{}, err
	}
	rawWAV := filepath.Join(j.work, "audio.wav")
	procWAV := filepath.Join(j.work, "audio_processed.wav")
	stagedOut := filepath.Join(j.work, "output"+ext(outAbs))

	j.report("probe", 15, "probing media")
	info, err := j.media.Probe(ctx, j.staged)
	if err != nil {
		return Result{}, err
	}
	j.log.Info("probe", "duration_sec", info.DurationSec, "rate", info.SampleRate, "channels", info.Channels)

	j.report("extract", 30, "extracting audio")
	if err := j.media.ExtractWAV(ctx, j.staged, rawWAV); err != nil {
		return Result{}, err
	}

	j.report("dsp", 55, "applying "+string(opt.Mode))
	pcm, err := readWAV(rawWAV)
	if err != nil {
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
		return Result{}, err
	}
	if err := writeWAV(procWAV, processed); err != nil {
		return Result{}, err
	}

	if info.HasVideo {
		j.report("remux", 80, "remuxing video")
		err = j.media.Remux(ctx, j.staged, procWAV, stagedOut, info.VideoCodec)
	} else {
		j.report("encode", 80, "encoding audio")
		err = j.media.EncodeAudio(ctx, procWAV, stagedOut)
	}
	if err != nil {
		return Result{}, err
	}

	f, err := os.Open(stagedOut)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = f.Close() }()
	if err := paths.WriteAtomic(outAbs, 0o640, f); err != nil {
		return Result{}, fmt.Errorf("pipeline: write output: %w", err)
	}

	j.report("done", 100, "wrote "+outAbs)
	return Result{
		Output:   outAbs,
		WorkDir:  j.work,
		Duration: time.Since(start),
		Info:     info,
	}, nil
}

// job is the setup Process and Analyze share: logging, progress, a work
// directory, the media client and a staged copy of the input.
type job struct {
	name   string
	log    *slog.Logger
	report func(stage string, pct int, msg string)
	input  string
	work   string
	owned  bool
	staged string
	media  Media
}

func newJob(name, input string, logger *slog.Logger, onProgress func(Progress)) (*job, error) {
	j := &job{name: name, log: cmp.Or(logger, slog.Default())}
	j.report = func(stage string, pct int, msg string) {
		if onProgress != nil {
			onProgress(Progress{Stage: stage, Percent: pct, Message: msg})
		}
		j.log.Info(name, "stage", stage, "percent", pct, "msg", msg)
	}
	j.report("validate", 5, "checking input")
	if input == "" {
		return nil, fmt.Errorf("%s: input is required", name)
	}
	abs, err := filepath.Abs(input)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(abs); err != nil || st.IsDir() {
		return nil, fmt.Errorf("%s: input not found: %s", name, input)
	}
	j.input = abs
	return j, nil
}

// stage creates the work directory (a temp one when workDir is empty, which
// close removes), the media client when media is nil, and the staged input.
func (j *job) stage(workDir, image string, media Media) error {
	j.work = workDir
	if workDir == "" {
		dir, err := os.MkdirTemp("", "noppler-*")
		if err != nil {
			return err
		}
		j.work, j.owned = dir, true
	} else if err := os.MkdirAll(workDir, 0o750); err != nil {
		return err
	}
	j.media = media
	if media == nil {
		client, err := ffmpeg.New(ffmpeg.Options{Image: image, WorkDir: j.work})
		if err != nil {
			return err
		}
		j.media = client
	}
	j.staged = filepath.Join(j.work, "input"+ext(j.input))
	if err := paths.CopyFile(j.input, j.staged); err != nil {
		return fmt.Errorf("%s: stage input: %w", j.name, err)
	}
	return nil
}

func (j *job) close() {
	if j.owned {
		_ = os.RemoveAll(j.work)
	}
}

func defaultOutputPath(input string) string {
	return strings.TrimSuffix(input, filepath.Ext(input)) + "_noppler" + ext(input)
}

func ext(path string) string {
	return cmp.Or(filepath.Ext(path), ".mp4")
}
