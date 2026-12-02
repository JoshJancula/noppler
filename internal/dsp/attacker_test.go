package dsp

import (
	"math"
	"math/rand/v2"
	"sort"
	"testing"
)

// This file is an attacker harness. It builds a synthetic aircraft flyover
// with a known speed, closest approach and rotor fundamental, mixes it with
// speech-like audio and noise, runs the defence, and then runs a Doppler
// curve-fit attacker (a matched filter over a grid of flyover parameters).
// A defence passes when the attacker does no better than on a control file
// that never had a flyover in it.

const (
	atkRate = 16000
	atkSecs = 6.0
	atkFFT  = 2048
	atkHop  = 512
)

type flyParams struct{ f0, v, d, t0 float64 }

func (p flyParams) freq(k int, t float64) float64 {
	u := p.v * (t - p.t0)
	vr := -p.v * u / math.Sqrt(p.d*p.d+u*u)
	return float64(k) * p.f0 / (1 - vr/speedOfSound)
}

// scene builds speech + noise, plus the flyover when fly is non-nil.
func scene(fly *flyParams, seed uint64) PCM {
	rng := rand.New(rand.NewPCG(seed, 7))
	mix := speechLike(atkRate, atkSecs, 0.15, seed)
	n := len(mix.Samples)
	for i := range mix.Samples {
		mix.Samples[i] += 0.02 * rng.NormFloat64()
	}
	if fly == nil {
		return mix
	}
	for k := 1; k <= 12; k++ {
		phase := rng.Float64() * 2 * math.Pi
		acc := 0.0
		for i := 0; i < n; i++ {
			t := float64(i) / atkRate
			acc += 2 * math.Pi * fly.freq(k, t) / atkRate
			u := fly.v * (t - fly.t0)
			atten := fly.d / math.Sqrt(fly.d*fly.d+u*u)
			mix.Samples[i] += 0.012 * atten * math.Sin(acc+phase)
		}
	}
	return mix
}

// zmap is the attacker's view: log magnitude relative to the local median.
func zmap(p PCM) [][]float64 {
	var z [][]float64
	stftAnalyze(channel(p, 0), atkFFT, atkHop, func(_ int, spec []complex128) {
		nb := atkFFT/2 + 1
		row := make([]float64, nb)
		for b := range row {
			row[b] = math.Log(math.Hypot(real(spec[b]), imag(spec[b])) + 1e-9)
		}
		med := make([]float64, nb)
		for b := range med {
			lo, hi := max(0, b-30), min(nb, b+31)
			w := append([]float64(nil), row[lo:hi]...)
			sort.Float64s(w)
			med[b] = w[len(w)/2]
		}
		for b := range row {
			row[b] -= med[b]
		}
		z = append(z, row)
	})
	return z
}

// fit scores one parameter set: mean z along the predicted harmonic tracks.
func fit(z [][]float64, p flyParams) float64 {
	off := frameOffset(atkFFT, atkHop)
	var sum float64
	var cnt int
	for f, row := range z {
		t := float64(f*atkHop-off+atkFFT/2) / atkRate
		if t < 0 || t > atkSecs {
			continue
		}
		for k := 1; k <= 8; k++ {
			b := int(math.Round(p.freq(k, t) * atkFFT / atkRate))
			if b >= 1 && b < len(row)-1 {
				sum += math.Max(row[b-1], math.Max(row[b], row[b+1]))
				cnt++
			}
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

// attack returns the best parameters and score over the whole grid.
func attack(z [][]float64) (flyParams, float64) {
	best, bs := flyParams{}, math.Inf(-1)
	for f0 := 70.0; f0 <= 170; f0 += 4 {
		for v := 15.0; v <= 70; v += 5 {
			for _, d := range []float64{30, 60, 120} {
				for t0 := 1.0; t0 <= 5; t0 += 0.5 {
					p := flyParams{f0, v, d, t0}
					if s := fit(z, p); s > bs {
						best, bs = p, s
					}
				}
			}
		}
	}
	return best, bs
}

var truth = flyParams{f0: 110, v: 45, d: 60, t0: 3}

func TestAttackerFindsFlyoverInUnprotectedAudio(t *testing.T) {
	_, sig := attack(zmap(scene(&truth, 1)))
	_, null := attack(zmap(scene(nil, 1)))
	if sig < null+0.5 {
		t.Fatalf("harness is not sensitive: with flyover %.2f, without %.2f", sig, null)
	}
	got, _ := attack(zmap(scene(&truth, 1)))
	if math.Abs(got.f0-truth.f0) > 8 || math.Abs(got.v-truth.v) > 15 {
		t.Fatalf("attacker should recover the unprotected flyover, got %+v", got)
	}
}

func TestDefencesDefeatDopplerFit(t *testing.T) {
	if testing.Short() {
		t.Skip("scene-level attack skipped in -short")
	}
	defences := map[string]func(PCM) PCM{
		"strip": func(p PCM) PCM { o, _ := Strip(p, StripOptions{Seed: 21}); return o },
		"destroy-noise": func(p PCM) PCM {
			o, _ := Destroy(p, DestroyOptions{Strategy: StrategyNoise, Seed: 22})
			return o
		},
		"destroy-warp": func(p PCM) PCM {
			o, _ := Destroy(p, DestroyOptions{Strategy: StrategyWarp, Seed: 23})
			return o
		},
	}
	_, nullOrig := attack(zmap(scene(nil, 1)))
	_, sigOrig := attack(zmap(scene(&truth, 1)))
	for name, def := range defences {
		t.Run(name, func(t *testing.T) {
			got, sig := attack(zmap(def(scene(&truth, 1))))
			_, null := attack(zmap(def(scene(nil, 1))))
			trueFit := fit(zmap(def(scene(&truth, 1))), truth)
			t.Logf("unprotected: signal %.2f vs none %.2f | after %s: signal %.2f vs none %.2f, fit at truth %.2f, attacker picks %+v",
				sigOrig, nullOrig, name, sig, null, trueFit, got)
			// The attacker must not do meaningfully better with the flyover
			// than without one…
			if sig > null+0.25 {
				t.Errorf("flyover still detectable after %s: %.2f vs %.2f for a flyover-free control", name, sig, null)
			}
			// …and the true parameters must no longer stand out.
			if trueFit > null+0.25 {
				t.Errorf("true parameters still score %.2f after %s (control best %.2f)", trueFit, name, null)
			}
		})
	}
}

func TestFrameAveragingDoesNotRestoreRidge(t *testing.T) {
	// Averaging the spectrogram over time (what a patient analyst would do)
	// must not bring back a stable line, for several seeds.
	for seed := int64(30); seed < 33; seed++ {
		out, _ := Destroy(scene(&truth, 1), DestroyOptions{Seed: seed})
		avg := make([]float64, atkFFT/2+1)
		stftAnalyze(channel(out, 0), atkFFT, atkHop, func(_ int, spec []complex128) {
			for b := range avg {
				avg[b] += math.Hypot(real(spec[b]), imag(spec[b]))
			}
		})
		for b := 8; b < 60; b++ { // 62–470 Hz
			nb := append([]float64(nil), avg[max(1, b-12):b+13]...)
			sort.Float64s(nb)
			if avg[b] > 2.0*nb[len(nb)/2] {
				t.Fatalf("seed %d: a persistent line remains at bin %d (%.0f Hz)", seed, b, float64(b)*atkRate/atkFFT)
			}
		}
	}
}

func TestDecoyMisleadsTheAttacker(t *testing.T) {
	in := scene(&truth, 1)
	out, err := Destroy(in, DestroyOptions{Seed: 41, Decoy: true})
	if err != nil {
		t.Fatal(err)
	}
	got, sig := attack(zmap(out))
	_, null := attack(zmap(func() PCM { o, _ := Destroy(scene(nil, 1), DestroyOptions{Seed: 41}); return o }()))
	t.Logf("with decoy: best fit %+v score %.2f vs %.2f without decoy", got, sig, null)
	if sig < null+0.25 {
		t.Fatalf("decoy should present a plausible flyover to an attacker: %.2f vs %.2f", sig, null)
	}
	if math.Abs(got.f0-truth.f0) <= 4 && math.Abs(got.v-truth.v) <= 5 && math.Abs(got.t0-truth.t0) <= 0.5 {
		t.Fatalf("the attacker's best fit matches the real flyover: %+v", got)
	}
}

func TestHarnessCatchesMissingTonalRemoval(t *testing.T) {
	// Guards the harness itself: strip without line removal (the old
	// behaviour) leaves harmonics
	// above 300 Hz and must be caught.
	leaky := StripOptions{KeepTonal: true}
	out, _ := Strip(scene(&truth, 1), leaky)
	_, sig := attack(zmap(out))
	ctl, _ := Strip(scene(nil, 1), leaky)
	_, null := attack(zmap(ctl))
	if sig < null+0.25 {
		t.Fatalf("harness failed to notice an obviously leaky defence: %.2f vs %.2f", sig, null)
	}
}
