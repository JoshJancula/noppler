package dsp

import (
	"math"
	"math/rand/v2"
	"testing"
)

// engineNoise is a 110 Hz harmonic stack plus broadband roar, both shaped
// by gain(t), over a quiet noise floor.
func engineNoise(rate int, secs float64, gain func(t float64) float64, seed uint64) []float64 {
	rng := rand.New(rand.NewPCG(seed, 3))
	tone := harmonicTone(rate, secs, func(float64) float64 { return 110 }, seed)
	out := make([]float64, len(tone))
	lp := 0.0
	for i := range out {
		t := float64(i) / float64(rate)
		lp += 0.1 * (rng.NormFloat64() - lp)
		out[i] = gain(t)*(tone[i]+0.05*lp) + 0.001*rng.NormFloat64()
	}
	return out
}

func TestNoiseSwellFindsPassingEngine(t *testing.T) {
	pass := func(t float64) float64 { return 0.05 + math.Exp(-math.Pow((t-6)/1.5, 2)) }
	ev := noiseEvents(engineNoise(48000, 12, pass, 1), 48000)
	var swells []NoiseFinding
	for _, e := range ev {
		if !e.Slow {
			swells = append(swells, e)
		}
	}
	if len(swells) != 1 || math.Abs(swells[0].PeakSec-6) > 0.5 || swells[0].RiseDB < 10 {
		t.Fatalf("want one swell near 6 s, got %+v", ev)
	}
}

func TestNoiseSwellSkipsSteadyAndFlickering(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 5))
	bursts := make([]float64, 400)
	for i := range bursts {
		bursts[i] = math.Exp(2 * rng.NormFloat64())
	}
	for name, gain := range map[string]func(float64) float64{
		"steady":     func(float64) float64 { return 1 },
		"flickering": func(t float64) float64 { return 0.2 * bursts[int(t*20)%len(bursts)] },
	} {
		for _, e := range noiseEvents(engineNoise(48000, 12, gain, 2), 48000) {
			if !e.Slow {
				t.Errorf("%s: swell %+v", name, e)
			}
		}
	}
}

func TestNoiseRumbleFindsSlowRise(t *testing.T) {
	far := func(t float64) float64 { return 0.1 + math.Exp(-math.Pow((t-40)/10, 2)) }
	var rumbles []NoiseFinding
	for _, e := range noiseEvents(engineNoise(48000, 80, far, 3), 48000) {
		if e.Slow {
			rumbles = append(rumbles, e)
		}
	}
	if len(rumbles) != 1 || rumbles[0].FromSec > 40 || rumbles[0].ToSec < 40 || rumbles[0].ToSec-rumbles[0].FromSec < 10 {
		t.Fatalf("want one rumble spanning 40 s, got %+v", rumbles)
	}
	// Already loud when recording starts, or still rising when it stops.
	for name, gain := range map[string]func(float64) float64{
		"fading": func(t float64) float64 { return 0.15 + math.Exp(-t/8) },
		"rising": func(t float64) float64 { return 0.15 + math.Exp((t-40)/8) },
	} {
		n := 0
		for _, e := range noiseEvents(engineNoise(48000, 40, gain, 5), 48000) {
			if e.Slow {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s: want one rumble, got %d", name, n)
		}
	}
	for _, e := range noiseEvents(engineNoise(48000, 80, func(float64) float64 { return 1 }, 4), 48000) {
		if e.Slow {
			t.Errorf("steady engine: rumble %+v", e)
		}
	}
}

func TestReportedNoiseDropsWhatPassesCover(t *testing.T) {
	ev := []NoiseFinding{
		{FromSec: 4, ToSec: 7, PeakSec: 5},
		{FromSec: 10, ToSec: 12, PeakSec: 11},
		{FromSec: 20, ToSec: 60, PeakSec: 40, Slow: true},
	}
	passes := []PassFinding{
		{ClosestSec: 5},
		{ClosestSec: 11, Possible: true},
		{ClosestSec: 30},
	}
	got := reportedNoise(ev, passes)
	if len(got) != 2 || got[0].PeakSec != 11 || !got[1].Slow {
		t.Fatalf("got %+v", got)
	}
	got = reportedNoise(ev, append(passes, PassFinding{ClosestSec: 41, Slow: true}))
	if len(got) != 1 || got[0].PeakSec != 11 {
		t.Fatalf("slow pass should cover the rumble, got %+v", got)
	}
}

func TestDistantRumbleShape(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	const rate, secs = 48000, 40
	gain := func(t float64) float64 { return 0.05 + math.Exp(-math.Pow((t-20)/6, 2)) }
	// far: only the low band reaches the microphone (the air has taken the
	// highs), over a steady broadband floor; near: the whole band rises.
	far, near := make([]float64, rate*secs), make([]float64, rate*secs)
	lp1, lp2 := 0.0, 0.0
	for i := range far {
		g := gain(float64(i) / rate)
		x := rng.NormFloat64()
		lp1 += 0.01 * (x - lp1)
		lp2 += 0.01 * (lp1 - lp2)
		floor := 0.02 * rng.NormFloat64()
		far[i] = g*lp2*20 + floor
		near[i] = g*x*0.1 + floor
	}
	for name, c := range map[string]struct {
		src  []float64
		want bool
	}{"far": {far, true}, "near": {near, false}} {
		var got []NoiseFinding
		for _, e := range noiseEvents(c.src, rate) {
			if e.Slow {
				got = append(got, e)
			}
		}
		if len(got) != 1 || got[0].Distant != c.want {
			t.Errorf("%s: want one rumble with Distant %v, got %+v", name, c.want, got)
		}
	}
}

func TestWholeClipDistantShape(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 9))
	const rate, secs = 48000, 30
	// A steady far-off drone for the whole clip, over a faint flat floor,
	// leaves no quiet stretch to rise from; broadband hiss is not low-heavy.
	far, hiss := make([]float64, rate*secs), make([]float64, rate*secs)
	lp1, lp2 := 0.0, 0.0
	for i := range far {
		x := rng.NormFloat64()
		lp1 += 0.01 * (x - lp1)
		lp2 += 0.01 * (lp1 - lp2)
		far[i] = lp2*10 + 0.03*rng.NormFloat64()
		hiss[i] = 0.1 * x
	}
	for name, c := range map[string]struct {
		src  []float64
		want bool
	}{"far": {far, true}, "hiss": {hiss, false}} {
		var whole []NoiseFinding
		for _, e := range noiseEvents(c.src, rate) {
			if e.Whole {
				whole = append(whole, e)
			}
		}
		if got := len(whole) == 1; got != c.want {
			t.Errorf("%s: want whole-clip finding %v, got %+v", name, c.want, whole)
		}
		if len(whole) == 1 && (!whole[0].Slow || !whole[0].Distant || whole[0].FromSec != 0 || math.Abs(whole[0].ToSec-secs) > 0.01) {
			t.Errorf("%s: %+v", name, whole[0])
		}
	}
}
