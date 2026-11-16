package desktop

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"

	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/history"
	"github.com/JoshJancula/noppler/internal/pipeline"
)

// AnalyzePassDTO is one Doppler pass found in a file's audio.
type AnalyzePassDTO struct {
	ClosestSec                float64
	SpeedMS                   float64
	DistanceM                 float64
	SpeedLoMS, SpeedHiMS      float64
	DistanceLoM, DistanceHiM  float64
	SpeedClear, DistanceClear bool
	BendSec, PitchDrop        float64
	Possible                  bool
	Faint                     bool
	Voice                     bool
	Weak                      bool
	Partial                   bool
	Slow                      bool
	Harmonics                 int
	FundamentalHz             float64
	Z                         float64
	DenseComb                 bool
	Kind                      dsp.PassKind
	KindLikely                bool
	Lines                     []float64
	CurveFromSec              float64
	CurveToSec                float64
	Scale                     []float64
	Detail                    *dsp.PassDetail
}

// AnalyzeSpectrumDTO is the clip-averaged spectrum on a log-frequency axis
// (dB relative to the speech band's typical level).
type AnalyzeSpectrumDTO struct {
	LoHz, HiHz float64
	DB         []float64
}

// AnalyzeSpectrogramDTO is level over time and log frequency. Levels is
// row-major (row 0 lowest), one byte per cell; JSON carries it as base64.
// TopDB is level 255 on the Spectrum's dB scale.
type AnalyzeSpectrogramDTO struct {
	LoHz, HiHz, Seconds float64
	Rows, Cols          int
	RangeDB             float64
	TopDB               float64
	Levels              []byte
}

// AnalyzeLineDTO is one steady tone.
type AnalyzeLineDTO struct {
	Hz       float64
	DB       float64
	Segments int
	Of       int
}

// AnalyzeNoiseDTO is engine-like noise without a pitch to follow; Slow marks
// a rumble the report lists as possible, Distant one shaped like an aircraft
// miles off, Whole a Distant finding that spans the recording (RiseDB 0).
type AnalyzeNoiseDTO struct {
	FromSec, ToSec, PeakSec float64
	RiseDB                  float64
	Slow                    bool
	Distant                 bool
	Whole                   bool
}

// AnalyzeSoundDTO is a stretch the sound classifier hears as an aircraft
// (possible only); Traffic marks a peak that also sounds like road traffic.
type AnalyzeSoundDTO struct {
	FromSec, ToSec, PeakSec float64
	Score                   float64
	Traffic                 bool
}

// AnalyzeResultDTO is the audio cue report for one file. Band levels are in
// dB relative to the speech band; SilentDB stands for a silent band (JSON has
// no infinity).
type AnalyzeResultDTO struct {
	Input         string
	Error         string
	Seconds       float64
	SampleRate    int
	Channels      int
	Passes        []AnalyzePassDTO
	Noise         []AnalyzeNoiseDTO
	Aircraft      []AnalyzeSoundDTO
	Lines         []AnalyzeLineDTO
	MainsHz       float64
	MainsExcessDB float64
	Below40DB     float64
	Low60to250DB  float64
	AboveSpeechDB float64
	// Stereo is false for a single channel; then the fields below are unset.
	Stereo          bool
	StereoIdentical bool
	Correlation     float64
	LevelDiffDB     float64
	LagSpreadUS     float64
	Spectrum        AnalyzeSpectrumDTO
	Spectrogram     AnalyzeSpectrogramDTO
}

// SilentDB is the floor reported for a band with no energy.
const SilentDB = -120.0

func finiteDB(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < SilentDB {
		return SilentDB
	}
	return v
}

func analyzeDTO(input string, a dsp.Analysis) AnalyzeResultDTO {
	dto := AnalyzeResultDTO{
		Input: input, Seconds: a.Seconds, SampleRate: a.SampleRate, Channels: a.Channels,
		MainsHz: a.Mains.GridHz, MainsExcessDB: a.Mains.ExcessDB,
		Below40DB:     finiteDB(a.Bands.Below40DB),
		Low60to250DB:  finiteDB(a.Bands.Low60to250DB),
		AboveSpeechDB: finiteDB(a.Bands.AboveSpeechDB),
		Passes:        []AnalyzePassDTO{},
		Noise:         []AnalyzeNoiseDTO{},
		Aircraft:      []AnalyzeSoundDTO{},
		Lines:         []AnalyzeLineDTO{},
		Spectrum:      AnalyzeSpectrumDTO(a.Spectrum),
		Spectrogram:   AnalyzeSpectrogramDTO(a.Spectrogram),
	}
	for i, v := range dto.Spectrum.DB {
		dto.Spectrum.DB[i] = finiteDB(v)
	}
	for _, p := range a.Passes {
		dto.Passes = append(dto.Passes, AnalyzePassDTO(p))
	}
	for _, e := range a.Noise {
		dto.Noise = append(dto.Noise, AnalyzeNoiseDTO(e))
	}
	for _, s := range a.Aircraft {
		dto.Aircraft = append(dto.Aircraft, AnalyzeSoundDTO(s))
	}
	for _, l := range a.Lines {
		dto.Lines = append(dto.Lines, AnalyzeLineDTO(l))
	}
	if s := a.Stereo; s != nil {
		dto.Stereo = true
		dto.StereoIdentical = s.Identical
		dto.Correlation = s.Correlation
		dto.LevelDiffDB = finiteDB(s.LevelDiffDB)
		dto.LagSpreadUS = s.LagSpreadUS
	}
	return dto
}

// AnalyzePath analyzes one file (a history entry's input or output) without
// changing it.
func (s *Service) AnalyzePath(path string) (AnalyzeResultDTO, error) {
	if path == "" {
		return AnalyzeResultDTO{}, fmt.Errorf("path is empty")
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return AnalyzeResultDTO{}, fmt.Errorf("file not found")
	}
	if !isMediaPath(path) {
		return AnalyzeResultDTO{}, fmt.Errorf("analyze needs a video or audio file")
	}
	ctx, done, err := s.begin()
	if err != nil {
		return AnalyzeResultDTO{}, err
	}
	defer done()
	results, err := s.analyzeFiles(ctx, []fileItem{{input: path}}, true, progressSpan{0, 100}, "")
	if err != nil {
		return AnalyzeResultDTO{}, err
	}
	if results[0].Error != "" {
		return results[0], fmt.Errorf("%s", results[0].Error)
	}
	return results[0], nil
}

// AnalyzeCompareDTO is one processed file's audio cues before and after.
type AnalyzeCompareDTO struct {
	Input  string
	Output string
	Before AnalyzeResultDTO
	After  AnalyzeResultDTO
}

func (s *Service) runProcess(ctx context.Context, opt pipeline.Options) (pipeline.Result, error) {
	if s.process != nil {
		return s.process(ctx, opt)
	}
	return pipeline.Process(ctx, opt)
}

// analyzeBefore reads a media file's cues before processing, while the
// original still exists (processing may replace it). It returns nil for a
// file that is not media; an analysis failure is carried in the result, not
// returned, so it never blocks processing.
func (s *Service) analyzeBefore(ctx context.Context, input string, sp progressSpan, label string) (*AnalyzeResultDTO, error) {
	if !isMediaPath(input) {
		return nil, nil
	}
	res, err := s.analyzeFiles(ctx, []fileItem{{input: input}}, false, sp, label)
	if err != nil {
		return nil, err
	}
	return &res[0], nil
}

// analyzeAfter pairs the processed output's cues with the original's.
func (s *Service) analyzeAfter(ctx context.Context, input, output string, before *AnalyzeResultDTO, sp progressSpan, label string) ([]AnalyzeCompareDTO, error) {
	if before == nil || output == "" {
		return nil, nil
	}
	res, err := s.analyzeFiles(ctx, []fileItem{{input: output}}, false, sp, label)
	if err != nil {
		return nil, err
	}
	return []AnalyzeCompareDTO{{Input: input, Output: output, Before: *before, After: res[0]}}, nil
}

// analyzeFiles analyzes each file in turn; a failure is reported on that
// file and the rest still run. It returns early only when cancelled. record
// adds a history entry per file; analyses made as part of processing do not.
// sp is the overall progress window for this batch of files.
// label, when set, is attached to every progress event (e.g. "1/3 clip.mov").
func (s *Service) analyzeFiles(ctx context.Context, items []fileItem, record bool, sp progressSpan, label string) ([]AnalyzeResultDTO, error) {
	run := s.analyze
	if run == nil {
		run = pipeline.Analyze
	}
	out := make([]AnalyzeResultDTO, 0, len(items))
	for i, it := range items {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		fileSpan := sp.slice(i, len(items))
		msg := label
		if msg == "" && len(items) > 1 {
			msg = fmt.Sprintf("%d/%d %s", i+1, len(items), filepath.Base(it.input))
		}
		res, err := run(ctx, pipeline.AnalyzeOptions{
			Input:      it.input,
			Logger:     slog.Default(),
			OnProgress: s.progressCBMsg(fileSpan, msg),
		})
		if err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			out = append(out, AnalyzeResultDTO{Input: it.input, Error: err.Error(), Passes: []AnalyzePassDTO{}, Noise: []AnalyzeNoiseDTO{}, Aircraft: []AnalyzeSoundDTO{}, Lines: []AnalyzeLineDTO{}})
			continue
		}
		out = append(out, analyzeDTO(it.input, res.Audio))
		if !record {
			continue
		}
		kind := "audio"
		if res.Info.HasVideo {
			kind = "video"
		}
		_ = s.hist.Add(history.Entry{
			Input:      it.input,
			Action:     history.ActionAnalyze,
			Kind:       kind,
			DurationMs: res.Duration.Milliseconds(),
			Items:      confirmedPasses(res.Audio.Passes),
		})
	}
	return out, nil
}

// confirmedPasses counts the passes the report counts as vehicles.
func confirmedPasses(ps []dsp.PassFinding) int {
	n := 0
	for _, p := range ps {
		if !p.Possible {
			n++
		}
	}
	return n
}
