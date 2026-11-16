package dsp

import (
	"context"
	"math"
	"slices"
	"testing"
)

func TestAnalyzeProgressTicks(t *testing.T) {
	in := PCM{SampleRate: 8000, Channels: 1, Samples: make([]float64, 8000)}
	var ticks []int
	_, err := AnalyzeProgress(context.Background(), in, func(pct int) {
		ticks = append(ticks, pct)
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []int{55, 75, 85, 90, 95}
	if !slices.Equal(ticks, want) {
		t.Fatalf("ticks %v, want %v", ticks, want)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := AnalyzeProgress(ctx, in, nil); err == nil {
		t.Fatal("cancelled context should abort analyze")
	}
}

func TestAnalyzeFindsCuesAndProcessingClearsThem(t *testing.T) {
	if testing.Short() {
		t.Skip("scene analysis skipped in -short")
	}
	var spec sceneSpec
	for _, s := range sceneSpecs {
		if s.name == "prop-indoor" {
			spec = s
		}
	}
	cfg := sceneCfg{rate: 48000, secs: 30, seed: 4, stereo: true}
	in := buildScene(spec, cfg, -1)
	truth := propEmitter.params(cfg.secs)

	before, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("before: %+v mains %+v bands %+v stereo %+v lines %d", before.Passes, before.Mains, before.Bands, *before.Stereo, len(before.Lines))
	found := false
	for _, p := range before.Passes {
		if math.Abs(p.ClosestSec-truth.t0) <= 1 && math.Abs(p.SpeedMS/truth.v-1) <= 0.3 && !p.DenseComb {
			found = true
			if p.Kind != PassPropeller {
				t.Errorf("propeller pass guessed as %s", p.Kind)
			}
		}
	}
	if !found {
		t.Errorf("pass at %.0f s, %.0f m/s not reported: %+v", truth.t0, truth.v, before.Passes)
	}
	g := before.Spectrogram
	if g.Rows != viewRows || g.Cols < 100 || len(g.Levels) != g.Rows*g.Cols || g.LoHz != analyzeLowHz {
		t.Errorf("spectrogram shape: %d x %d, %d levels, %.0f-%.0f Hz", g.Rows, g.Cols, len(g.Levels), g.LoHz, g.HiHz)
	}
	for _, p := range before.Passes {
		if len(p.Scale) != g.Cols || len(p.Lines) == 0 || p.CurveFromSec >= p.ClosestSec || p.CurveToSec <= p.ClosestSec {
			t.Errorf("pass curve not filled for drawing: %d scales, %d lines, %.1f-%.1f s", len(p.Scale), len(p.Lines), p.CurveFromSec, p.CurveToSec)
			continue
		}
		c := int(p.ClosestSec / g.Seconds * float64(g.Cols))
		if math.Abs(p.Scale[c]-1) > 0.02 {
			t.Errorf("curve at closest approach should be near the rest pitch, scale %.3f", p.Scale[c])
		}
	}
	if len(before.Spectrum.DB) != viewPoints {
		t.Errorf("spectrum has %d points", len(before.Spectrum.DB))
	}
	// The player draws spectrogram columns against the average spectrum, so
	// both must sit on one dB scale.
	if peak := slices.Max(before.Spectrum.DB); math.Abs(g.TopDB-peak) > 20 {
		t.Errorf("spectrogram top %.1f dB is off the spectrum's scale (peak %.1f dB)", g.TopDB, peak)
	}
	if before.Mains.GridHz != 60 {
		t.Errorf("60 Hz mains not reported: %+v", before.Mains)
	}
	if before.Stereo == nil || before.Stereo.Identical || before.Stereo.LagSpreadUS <= 0 {
		t.Errorf("stereo delay cue not reported: %+v", before.Stereo)
	}

	runs := map[string]func() (PCM, error){
		"strip":   func() (PCM, error) { return Strip(in, StripOptions{Seed: 41, Downmix: true}) },
		"destroy": func() (PCM, error) { return Destroy(in, DestroyOptions{Seed: 42, Downmix: true}) },
	}
	for name, run := range runs {
		out, err := run()
		if err != nil {
			t.Fatal(err)
		}
		after, err := Analyze(quantize16(out))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %+v mains %+v bands %+v stereo %+v lines %+v", name, after.Passes, after.Mains, after.Bands, *after.Stereo, after.Lines)
		// Weak curves are the search's best guesses under its bar, which
		// noise can reach; anything stronger must be gone.
		for _, p := range after.Passes {
			if !p.DenseComb && !p.Weak {
				t.Errorf("%s: pass still reported: %+v", name, p)
			}
		}
		if after.Mains.GridHz != 0 {
			t.Errorf("%s: mains still reported: %+v", name, after.Mains)
		}
		if !after.Stereo.Identical {
			t.Errorf("%s: channels differ after a mono run: %+v", name, *after.Stereo)
		}
		// Destroy refills from 50 Hz with noise, whose window skirt reaches
		// below 40 Hz in a finer analysis; only strip leaves silence.
		if name == "strip" {
			// The charts must show the cleared band as cleared.
			i := int(math.Log(150/before.Spectrum.LoHz) / math.Log(before.Spectrum.HiHz/before.Spectrum.LoHz) * viewPoints)
			if drop := before.Spectrum.DB[i] - after.Spectrum.DB[i]; drop < 30 {
				t.Errorf("strip: spectrum at 150 Hz dropped only %.1f dB", drop)
			}
			ag := after.Spectrogram
			row := int(math.Log(150/ag.LoHz) / math.Log(ag.HiHz/ag.LoHz) * float64(ag.Rows))
			var lit int
			for c := 0; c < ag.Cols; c++ {
				if ag.Levels[row*ag.Cols+c] > 64 {
					lit++
				}
			}
			if lit > ag.Cols/20 {
				t.Errorf("strip: spectrogram row at 150 Hz lit in %d of %d columns", lit, ag.Cols)
			}
		}
		if name == "strip" && (after.Bands.Below40DB > -40 || after.Bands.Low60to250DB > -40) {
			t.Errorf("strip: %.1f dB below 40 Hz, %.1f dB at 60-250 Hz (relative to speech)", after.Bands.Below40DB, after.Bands.Low60to250DB)
		}
	}
}
