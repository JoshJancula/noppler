package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/history"
	"github.com/JoshJancula/noppler/internal/pipeline"
)

func newAnalyzeService(t *testing.T) (*Service, *history.Store) {
	t.Helper()
	hist := history.New(filepath.Join(t.TempDir(), "history.json"))
	s := New(t.TempDir(), Dependencies{Events: &fakeEvents{}, Getenv: os.Getenv, History: hist})
	s.analyze = func(_ context.Context, opt pipeline.AnalyzeOptions) (pipeline.AnalyzeResult, error) {
		if strings.Contains(opt.Input, "broken") {
			return pipeline.AnalyzeResult{}, errors.New("no audio stream")
		}
		return pipeline.AnalyzeResult{
			Input: opt.Input,
			Info:  ffmpeg.Info{HasAudio: true, HasVideo: true},
			Audio: dsp.Analysis{
				Seconds: 30, SampleRate: 48000, Channels: 2,
				Passes: []dsp.PassFinding{{ClosestSec: 15, SpeedMS: 45, Harmonics: 9}},
				Bands:  dsp.BandLevels{Below40DB: math.Inf(-1)},
				Stereo: &dsp.StereoFinding{Identical: true, Correlation: 1},
			},
		}, nil
	}
	return s, hist
}

func touch(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunAnalyze(t *testing.T) {
	s, hist := newAnalyzeService(t)
	a, b := touch(t, "a.mov"), touch(t, "broken.mp4")
	s.files = []fileItem{{input: a}, {input: b}}
	res, err := s.Run(RunRequest{Analyze: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AnalyzeResults) != 2 {
		t.Fatalf("want 2 results, got %+v", res.AnalyzeResults)
	}
	ok, bad := res.AnalyzeResults[0], res.AnalyzeResults[1]
	if ok.Error != "" || len(ok.Passes) != 1 || ok.Below40DB != SilentDB || !ok.Stereo || !ok.StereoIdentical {
		t.Fatalf("unexpected result: %+v", ok)
	}
	if bad.Error == "" || bad.Passes == nil || bad.Lines == nil {
		t.Fatalf("failed file should carry its error and empty lists: %+v", bad)
	}
	if _, err := json.Marshal(res); err != nil {
		t.Fatalf("result must serialise for the bridge: %v", err)
	}
	entries, err := hist.List()
	if err != nil || len(entries) != 1 || entries[0].Action != history.ActionAnalyze || entries[0].Items != 1 {
		t.Fatalf("history: %+v %v", entries, err)
	}
}

func TestRunAnalyzeValidation(t *testing.T) {
	s, _ := newAnalyzeService(t)
	s.files = []fileItem{{input: touch(t, "a.mov")}}
	if _, err := s.Run(RunRequest{Analyze: true, Scrub: true}); err == nil {
		t.Fatal("analyze combined with scrub must be rejected")
	}
	s.files = []fileItem{{input: touch(t, "photo.jpg")}}
	if _, err := s.Run(RunRequest{Analyze: true}); err == nil {
		t.Fatal("analyze on an image only must be rejected")
	}
}

func TestRunCheckAndAnalyze(t *testing.T) {
	s, hist := newAnalyzeService(t)
	photo, clip := touch(t, "photo.jpg"), touch(t, "clip.mov")
	s.files = []fileItem{{input: photo}, {input: clip}}
	res, err := s.Run(RunRequest{Inspect: true, Analyze: true, KeepOrientation: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.InspectOnly || len(res.ScrubResults) != 2 {
		t.Fatalf("check should cover both files: %+v", res.ScrubResults)
	}
	if len(res.AnalyzeResults) != 1 || res.AnalyzeResults[0].Input != clip {
		t.Fatalf("analyze should cover the clip only: %+v", res.AnalyzeResults)
	}
	entries, _ := hist.List()
	var analyzed int
	for _, e := range entries {
		if e.Action == history.ActionAnalyze {
			analyzed++
		}
	}
	if analyzed != 1 {
		t.Fatalf("want one analyze history entry, got %+v", entries)
	}
}

func TestAnalyzePath(t *testing.T) {
	s, _ := newAnalyzeService(t)
	res, err := s.AnalyzePath(touch(t, "out_noppler.mov"))
	if err != nil || len(res.Passes) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := s.AnalyzePath(filepath.Join(t.TempDir(), "missing.mov")); err == nil {
		t.Fatal("missing file must be rejected")
	}
	if _, err := s.AnalyzePath(touch(t, "broken.mov")); err == nil {
		t.Fatal("analysis failure must surface as an error")
	}
}

func TestAntiDopplerRunComparesBeforeAndAfter(t *testing.T) {
	s, hist := newAnalyzeService(t)
	ev := s.deps.Events.(*fakeEvents)
	clip := touch(t, "clip.mov")
	out := filepath.Join(filepath.Dir(clip), "clip_noppler.mov")
	var order []string
	stub := s.analyze
	s.analyze = func(ctx context.Context, opt pipeline.AnalyzeOptions) (pipeline.AnalyzeResult, error) {
		order = append(order, "analyze "+filepath.Base(opt.Input))
		if opt.OnProgress != nil {
			opt.OnProgress(pipeline.Progress{Stage: "analyze", Percent: 50})
			opt.OnProgress(pipeline.Progress{Stage: "done", Percent: 100})
		}
		res, err := stub(ctx, opt)
		if opt.Input == out {
			res.Audio.Passes = nil
		}
		return res, err
	}
	s.process = func(_ context.Context, opt pipeline.Options) (pipeline.Result, error) {
		order = append(order, "process")
		if opt.OnProgress != nil {
			opt.OnProgress(pipeline.Progress{Stage: "validate", Percent: 5})
			opt.OnProgress(pipeline.Progress{Stage: "dsp", Percent: 55})
			opt.OnProgress(pipeline.Progress{Stage: "done", Percent: 100})
		}
		return pipeline.Result{Output: out}, os.WriteFile(out, []byte("x"), 0o640)
	}
	s.files = []fileItem{{input: clip, output: out}}
	res, err := s.Run(RunRequest{Doppler: true, Mode: "strip"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"analyze clip.mov", "process", "analyze clip_noppler.mov"}
	if strings.Join(order, ", ") != strings.Join(want, ", ") {
		t.Fatalf("order %v, want %v", order, want)
	}
	if len(res.Comparisons) != 1 {
		t.Fatalf("want one comparison, got %+v", res.Comparisons)
	}
	c := res.Comparisons[0]
	if c.Input != clip || c.Output != out || len(c.Before.Passes) != 1 || len(c.After.Passes) != 0 || c.After.Input != out {
		t.Fatalf("comparison: %+v", c)
	}
	if len(ev.progress) == 0 {
		t.Fatal("expected remapped progress events")
	}
	prev := -1
	for _, p := range ev.progress {
		if p.Percent < prev {
			t.Fatalf("progress went backwards: %+v after %d", ev.progress, prev)
		}
		prev = p.Percent
	}
	if last := ev.progress[len(ev.progress)-1]; last.Percent != 100 {
		t.Fatalf("final progress should be 100, got %+v", last)
	}
	entries, _ := hist.List()
	for _, e := range entries {
		if e.Action == history.ActionAnalyze {
			t.Fatalf("analyses made while processing must not add history: %+v", entries)
		}
	}

	// A failed analysis is reported, never blocks processing.
	broken := touch(t, "broken.mov")
	s.files = []fileItem{{input: broken, output: out}}
	order = nil
	res, err = s.Run(RunRequest{Doppler: true, Mode: "strip"})
	if err != nil || res.Output != out || len(res.Comparisons) != 1 || res.Comparisons[0].Before.Error == "" {
		t.Fatalf("broken analysis: %+v %v", res, err)
	}
}

func TestAntiDopplerRunBatch(t *testing.T) {
	s, _ := newAnalyzeService(t)
	ev := s.deps.Events.(*fakeEvents)
	dir := t.TempDir()
	a := filepath.Join(dir, "a.mov")
	b := filepath.Join(dir, "b.mov")
	outA := filepath.Join(dir, "a_noppler.mov")
	outB := filepath.Join(dir, "b_noppler.mov")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	var processed []string
	s.analyze = func(ctx context.Context, opt pipeline.AnalyzeOptions) (pipeline.AnalyzeResult, error) {
		if opt.OnProgress != nil {
			opt.OnProgress(pipeline.Progress{Stage: "analyze", Percent: 100, Message: opt.Input})
		}
		return pipeline.AnalyzeResult{}, nil
	}
	s.process = func(_ context.Context, opt pipeline.Options) (pipeline.Result, error) {
		processed = append(processed, opt.Input)
		out := outA
		if opt.Input == b {
			out = outB
		}
		if opt.OnProgress != nil {
			opt.OnProgress(pipeline.Progress{Stage: "dsp", Percent: 100})
		}
		return pipeline.Result{Output: out}, os.WriteFile(out, []byte("x"), 0o640)
	}
	s.files = []fileItem{
		{input: a, output: outA},
		{input: b, output: outB},
	}
	res, err := s.Run(RunRequest{Doppler: true, Mode: "strip"})
	if err != nil {
		t.Fatal(err)
	}
	if len(processed) != 2 || processed[0] != a || processed[1] != b {
		t.Fatalf("processed %v", processed)
	}
	if len(res.Comparisons) != 2 {
		t.Fatalf("want 2 comparisons, got %+v", res.Comparisons)
	}
	if res.Output != "" {
		t.Fatalf("multi-file Output should be empty, got %q", res.Output)
	}
	prev := -1
	for _, p := range ev.progress {
		if p.Percent < prev {
			t.Fatalf("progress went backwards: %+v", ev.progress)
		}
		prev = p.Percent
	}
	if last := ev.progress[len(ev.progress)-1]; last.Percent != 100 {
		t.Fatalf("final progress should be 100, got %+v", last)
	}
	labeled := false
	for _, p := range ev.progress {
		if strings.Contains(p.Message, "1/2") || strings.Contains(p.Message, "2/2") {
			labeled = true
			break
		}
	}
	if !labeled {
		t.Fatalf("expected i/n progress labels, got %+v", ev.progress)
	}
}
