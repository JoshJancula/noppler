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
	skipShort(t, "scene analysis")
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

// The close-up should show the pass's line where its curve says: the cells
// on the drawn curve should be bright, the rest of the close-up mostly dark.
func TestPassDetailShowsTheCurve(t *testing.T) {
	cfg := sceneCfg{rate: 48000, secs: 12, seed: 4}
	in := buildScene(sceneSpec{speech: 0.15, emitters: []emitter{propEmitter}}, cfg, -1)
	g := dopGuess{beta: propEmitter.v / speedOfSound, tau: propEmitter.d / propEmitter.v, t0: 6, lines: []float64{330, 440, 550}}
	d := passDetail(channel(in, 0), cfg.rate, g)
	if d == nil {
		t.Fatal("no close-up")
	}
	if len(d.Levels) != d.Rows*d.Cols || len(d.Scale) != d.Cols || len(d.Lines) == 0 {
		t.Fatalf("shape: %d levels, %dx%d, %d scales, %d lines", len(d.Levels), d.Rows, d.Cols, len(d.Scale), len(d.Lines))
	}
	var on, all float64
	var n int
	for c := range d.Cols {
		for _, l := range d.Lines {
			r := int(math.Round((l*d.Scale[c] - d.LoHz) / (d.HiHz - d.LoHz) * float64(d.Rows)))
			if r >= 1 && r < d.Rows-1 {
				on += float64(max(d.Levels[(r-1)*d.Cols+c], d.Levels[r*d.Cols+c], d.Levels[(r+1)*d.Cols+c]))
				n++
			}
		}
	}
	for _, v := range d.Levels {
		all += float64(v)
	}
	on /= float64(n)
	all /= float64(len(d.Levels))
	if on < 3*all || on < 80 {
		t.Errorf("curve cells average %.0f, close-up %.0f: the line does not stand out", on, all)
	}
}

// The cases are the readings the detector gives for the synthetic car,
// propeller, jet and helicopter scenes, a real clip's sharp bend, and the
// unclear middle ground. Speed and distance ranges decide clarity.
func TestPassKind(t *testing.T) {
	type r = [4]float64 // speed lo, hi (m/s), distance lo, hi (m)
	for _, tc := range []struct {
		name   string
		p      PassFinding
		r      r
		kind   PassKind
		likely bool
	}{
		{"car", PassFinding{Harmonics: 10, FundamentalHz: 45, BendSec: 1.04, Lines: []float64{316, 722}}, r{21.1, 22.2, 7.9, 10.8}, PassRoad, true},
		{"propeller", PassFinding{Harmonics: 8, FundamentalHz: 110, BendSec: 3.5, Lines: []float64{550, 1321}}, r{44.9, 44.9, 59.6, 59.6}, PassPropeller, true},
		{"jet", PassFinding{Harmonics: 3, FundamentalHz: 433, BendSec: 6.6, Lines: []float64{1301, 2602, 3902}}, r{119, 119, 292, 292}, PassJet, true},
		{"helicopter", PassFinding{Harmonics: 8, FundamentalHz: 17, DenseComb: true, BendSec: 5.8, Lines: []float64{357, 510}}, r{34, 36, 74, 84}, PassHelicopter, true},
		{"jet tones, speed unclear", PassFinding{Harmonics: 2, BendSec: 3, Lines: []float64{1300, 2600}}, r{20, 120, 50, 300}, PassJet, false},
		{"close car with a prop-like tone", PassFinding{FundamentalHz: 100, BendSec: 1.2, Lines: []float64{400}}, r{24, 26, 11, 13}, PassRoad, false},
		{"sharp bend (recorded clip)", PassFinding{Harmonics: 5, FundamentalHz: 357, BendSec: 0.29, Lines: []float64{715, 1072, 1430}}, r{42.5, 131, 1.7, 9.7}, PassUnknown, false},
		{"possible pass with jet-like tones", PassFinding{Harmonics: 2, BendSec: 0.2, Possible: true, Lines: []float64{1300, 2600}}, r{100, 300, 1, 5}, PassUnknown, false},
		{"distant aircraft, part of the pass", PassFinding{Slow: true, Partial: true, Harmonics: 5, FundamentalHz: 41, BendSec: 120, Lines: []float64{83, 165, 247}}, r{150, 165, 5900, 7500}, PassAircraft, false},
		{"distant propeller, whole pass", PassFinding{Slow: true, Harmonics: 8, FundamentalHz: 90, BendSec: 116, Lines: []float64{90, 180, 270}}, r{66, 72, 2700, 3100}, PassPropeller, true},
		{"short clip, wide speed range", PassFinding{FundamentalHz: 45, BendSec: 1.3, Lines: []float64{316}}, r{22, 59, 2.3, 11}, PassUnknown, false},
		{"too fast for road, no telling tone", PassFinding{FundamentalHz: 40, BendSec: 1.5, Lines: []float64{320}}, r{50, 60, 18, 22}, PassUnknown, false},
		{"straddles the road limit", PassFinding{FundamentalHz: 40, BendSec: 1.5, Lines: []float64{320}}, r{30, 45, 10, 20}, PassUnknown, false},
	} {
		p := tc.p
		p.SpeedLoMS, p.SpeedHiMS, p.DistanceLoM, p.DistanceHiM = tc.r[0], tc.r[1], tc.r[2], tc.r[3]
		p.SpeedMS, p.DistanceM = tc.r[0], tc.r[2]
		p.SpeedClear, p.DistanceClear = passClear(p)
		kind, likely := passKind(p)
		if kind != tc.kind || likely != tc.likely {
			t.Errorf("%s: got %s (likely %v), want %s (likely %v)", tc.name, kind, likely, tc.kind, tc.likely)
		}
	}
}

func TestPassClear(t *testing.T) {
	base := PassFinding{SpeedLoMS: 21, SpeedHiMS: 23, DistanceLoM: 8, DistanceHiM: 11, BendSec: 1}
	if s, d := passClear(base); !s || !d {
		t.Errorf("narrow ranges and a slow bend: speed %v distance %v, want both clear", s, d)
	}
	sharp := base
	sharp.BendSec = 0.3
	if s, d := passClear(sharp); s || d {
		t.Error("a bend under half a second could be an engine dropping revs: speed must be unclear")
	}
	wide := base
	wide.SpeedHiMS = 60
	if s, _ := passClear(wide); s {
		t.Error("a speed range of 21-60 m/s must be unclear")
	}
	far := base
	far.DistanceHiM = 100
	if s, d := passClear(far); !s || d {
		t.Errorf("wide distance range: speed %v distance %v, want speed only", s, d)
	}
}

func TestMergePassesFoldsOneSource(t *testing.T) {
	got := mergePasses([]dopGuess{
		{t0: 9.0, beta: 45.0 / speedOfSound, z: 10, lines: []float64{332, 553}},
		{t0: 9.1, beta: 45.1 / speedOfSound, z: 33, lines: []float64{549, 1319}},
		{t0: 21.0, beta: 21.7 / speedOfSound, z: 18, lines: []float64{315}},
	}, 0, 30)
	if len(got) != 2 {
		t.Fatalf("got %d passes, want 2", len(got))
	}
	if got[0].z != 33 || len(got[0].lines) != 4 {
		t.Errorf("merged pass kept z %.0f and %d lines", got[0].z, len(got[0].lines))
	}
}
