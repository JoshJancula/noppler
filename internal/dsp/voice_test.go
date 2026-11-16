package dsp

import (
	"math"
	"math/rand/v2"
	"testing"
)

// harmonicTone renders a harmonic stack whose pitch is f0(t), with a little
// broadband noise.
func harmonicTone(rate int, secs float64, f0 func(t float64) float64, seed uint64) []float64 {
	rng := rand.New(rand.NewPCG(seed, 9))
	n := int(secs * float64(rate))
	s := make([]float64, n)
	phase := 0.0
	for i := range s {
		t := float64(i) / float64(rate)
		f := f0(t)
		phase += 2 * math.Pi * f / float64(rate)
		for k := 1; float64(k)*f < 3000; k++ {
			s[i] += 0.05 * math.Sin(float64(k)*phase) / float64(k)
		}
		s[i] += 0.002 * rng.NormFloat64()
	}
	return s
}

func voicedSeconds(spans []timeSpan) float64 {
	v := 0.0
	for _, s := range spans {
		v += s.to - s.from
	}
	return v
}

func TestVoiceMaskMarksSpeech(t *testing.T) {
	for seed := uint64(1); seed <= 3; seed++ {
		sp := naturalSpeech(48000, 10, 0.3, seed)
		if v := voicedSeconds(voiceSpans(sp.Samples, 48000)); v < 3 {
			t.Errorf("seed %d: only %.1f s of 10 s speech marked", seed, v)
		}
	}
}

func TestVoiceMaskLeavesEnginesAndHorns(t *testing.T) {
	rng := rand.New(rand.NewPCG(4, 4))
	wobble := make([]float64, 200)
	for i := range wobble {
		wobble[i] = 0.02 * rng.NormFloat64()
	}
	engine := func(t float64) float64 { return 110 * (1 + wobble[int(t*10)%len(wobble)]) }
	pass := dopGuess{beta: 25 / speedOfSound, tau: 0.4, t0: 5}
	horn := func(t float64) float64 { return 420 * pass.scale(t) }
	for name, f0 := range map[string]func(float64) float64{"engine": engine, "passing horn": horn} {
		if sp := voiceSpans(harmonicTone(48000, 10, f0, 1), 48000); len(sp) > 0 {
			t.Errorf("%s marked as voice: %+v", name, sp)
		}
	}
}
