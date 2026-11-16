package dsp

import (
	"math"
	"testing"
)

func TestDopplerSearchFindsPass(t *testing.T) {
	cfg := sceneCfg{rate: 48000, secs: 12, seed: 4}
	for _, e := range []emitter{carEmitter, propEmitter} {
		in := buildScene(sceneSpec{speech: 0.15, emitters: []emitter{e}}, cfg, -1)
		found := findPasses(channel(in, 0), cfg.rate, 300, 3400)
		if len(found) == 0 {
			t.Fatalf("%s: pass not found", e.name)
		}
		g := found[0]
		beta, tau := e.v/speedOfSound, e.d/e.v
		if math.Abs(g.beta/beta-1) > 0.25 || math.Abs(g.tau/tau-1) > 0.4 || math.Abs(g.t0-e.at*cfg.secs) > 0.5 {
			t.Errorf("%s: found beta %.3f tau %.2f t0 %.1f, want %.3f %.2f %.1f", e.name, g.beta, g.tau, g.t0, beta, tau, e.at*cfg.secs)
		}
	}
}

// An engine easing off as it passes lowers its own pitch on top of the
// Doppler drop, so no steady-rate guess fits it; the pitch follower proposes
// one with drift. Each case was missed in every seed before.
func TestDopplerSearchFollowsEngineDrift(t *testing.T) {
	cfg := sceneCfg{rate: 48000, secs: 30, seed: 9}
	for _, tc := range []struct {
		name         string
		accel, drift float64
	}{
		{"easing off", 0, -0.04},
		{"braking and easing off", -2, -0.04},
	} {
		e := carEmitter
		e.accel, e.drift = tc.accel, tc.drift
		in := buildScene(sceneSpec{speech: 0.15, emitters: []emitter{e}}, cfg, -1)
		var hit bool
		for _, g := range findPasses(in.Samples, cfg.rate, 300, 3400) {
			if math.Abs(g.t0-15) <= 1.5 && math.Abs(g.beta*speedOfSound/e.v-1) <= 0.35 {
				hit = true
				if g.drift > -0.01 {
					t.Errorf("%s: drift %.3f, want about %.2f", tc.name, g.drift, tc.drift)
				}
			}
		}
		if !hit {
			t.Errorf("%s: pass not found", tc.name)
		}
	}
}

// Machines that run for only part of a clip (a fridge cycling, a fan switched
// on) once hid every pass: the edges of their lines scored under many guesses
// and raised the search's noise floor.
func TestDopplerSearchSeesPastPartTimeTones(t *testing.T) {
	cfg := sceneCfg{rate: 48000, secs: 30, seed: 4}
	for _, e := range []emitter{carEmitter, propEmitter} {
		in := buildScene(sceneSpec{speech: 0.15, emitters: []emitter{e}}, cfg, -1)
		addPartTime(in.Samples, cfg.rate, 61, 0, 11)
		addPartTime(in.Samples, cfg.rate, 97, 18, 30)
		addPartTime(in.Samples, cfg.rate, 143, 8, 21)
		var hit bool
		for _, g := range findPasses(in.Samples, cfg.rate, 300, 3400) {
			if math.Abs(g.t0-15) <= 1.5 && math.Abs(g.beta*speedOfSound/e.v-1) <= 0.3 {
				hit = true
			} else {
				t.Errorf("%s: false pass at %.1f s, %.0f m/s", e.name, g.t0, g.beta*speedOfSound)
			}
		}
		if !hit {
			t.Errorf("%s: pass hidden by part-time tones", e.name)
		}
	}
}

// addPartTime adds a steady harmonic comb (harmonics 3-30 of f0) that runs
// only from from to to seconds, with 50 ms ramps.
func addPartTime(s []float64, rate int, f0, from, to float64) {
	for i := range s {
		t := float64(i) / float64(rate)
		if t < from || t > to {
			continue
		}
		g := math.Min(1, math.Min(t-from, to-t)/0.05)
		for k := 3; k <= 30; k++ {
			s[i] += g * 0.02 * math.Pow(0.92, float64(k)) * math.Sin(2*math.Pi*f0*float64(k)*t)
		}
	}
}

func TestDopplerSearchIgnoresSpeechAndSteadyNoise(t *testing.T) {
	for seed := uint64(1); seed <= 3; seed++ {
		sp := speechLike(48000, 30, 0.2, seed)
		r := covNoise(30, 0.02, seed)
		for i := range sp.Samples {
			sp.Samples[i] += r[i]
		}
		if found := findPasses(sp.Samples, 48000, 300, 3400); len(found) > 0 {
			t.Errorf("seed %d: speech taken for a pass: %+v", seed, found[0])
		}
	}
}

func TestDenseCombClassified(t *testing.T) {
	// A helicopter's rotor harmonics (17 Hz apart) clear as one solid band
	// that follows the pass; a car's (45 Hz) clear as separate curves.
	heli := dopGuess{combF0: 17}
	if !heli.denseComb() {
		t.Error("17 Hz comb should count as dense")
	}
	// Lines that show only every other harmonic suggest double the rate;
	// the comb fundamental decides.
	heli.lines = []float64{34 * 12, 34 * 13, 34 * 14}
	if !heli.denseComb() {
		t.Error("comb fundamental should override the lines' apparent rate")
	}
	car := dopGuess{lines: []float64{45 * 9, 45 * 11, 45 * 13, 45 * 15}}
	if car.denseComb() {
		t.Error("45 Hz comb should be removed curve by curve")
	}
}
