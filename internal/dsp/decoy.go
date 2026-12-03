package dsp

import (
	"math"
	"slices"
)

// Decoys.
//
// A decoy is a false pass: a harmonic family that rises and falls in pitch
// as a vehicle would going by, with the level of a real one falling off
// with distance. Each is drawn from a kind (car, propeller, helicopter) with
// that kind's pitch, harmonics, speed and distance, so an analyst cannot
// tell them from real passes by their parameters; some engines change rate
// through the pass. They fall about one per decoySpacingSec at random
// moments, and one more near each pass removal took out, so the moment of a
// removed pass also holds a plausible curve. Only harmonics whose whole
// swing stays inside the band given are drawn: strip's output stays inside
// its band.

const (
	decoySpacingSec = 20.0
	decoyMaxRandom  = 16
	// decoyNearSec bounds how far from a removed pass's closest approach its
	// decoy's falls (at least 2 s, so the two curves do not coincide).
	decoyNearSec = 8.0
)

type decoyKind struct {
	f0Lo, f0Hi float64
	kLo, kHi   int // harmonics drawn: k from 1 up to a count in [kLo, kHi]
	vLo, vHi   float64
	dLo, dHi   float64
	tilt       float64 // amplitude ratio between successive harmonics
}

var decoyKinds = []decoyKind{
	{f0Lo: 25, f0Hi: 60, kLo: 8, kHi: 16, vLo: 8, vHi: 30, dLo: 6, dHi: 40, tilt: 0.9},      // car
	{f0Lo: 70, f0Hi: 140, kLo: 5, kHi: 12, vLo: 35, vHi: 75, dLo: 50, dHi: 300, tilt: 0.92}, // propeller
	{f0Lo: 12, f0Hi: 24, kLo: 15, kHi: 30, vLo: 20, vHi: 60, dLo: 60, dHi: 400, tilt: 0.93}, // helicopter
}

// decoyFloor is the band's typical level (the median per bin, quantileLevels
// over bins lo.. of an fftSize window) as the amplitude of a sinusoid
// standing at it: real passes are judged against it.
type decoyFloor struct {
	levels      []float64
	lo, fftSize int
	rate        int
}

func (f decoyFloor) at(hz float64) float64 {
	if len(f.levels) == 0 {
		return 0
	}
	i := min(max(freqToBin(hz, f.fftSize, f.rate)-f.lo, 0), len(f.levels)-1)
	return 4 * f.levels[i] / float64(f.fftSize)
}

// decoyLike describes a removed pass a decoy near it imitates.
type decoyLike struct {
	t0, f0, v, d float64
	count        int
}

// decoys returns n samples of decoy passes at rate inside [loHz, hiHz].
// Each harmonic peaks decoyRatio over floor at its own pitch, less the
// kind's tilt. near lists the passes removal took out: each gets a decoy
// close by that resembles it (pitch, speed and distance within a few tens of
// percent), so an analyst looking for that vehicle finds the decoy.
func decoys(rng source, n, rate int, loHz, hiHz float64, floor decoyFloor, near []decoyLike) []float64 {
	out := make([]float64, n)
	if n == 0 || len(floor.levels) == 0 || hiHz <= loHz {
		return out
	}
	dur := float64(n) / float64(rate)
	for range min(decoyMaxRandom, 1+int(dur/decoySpacingSec)) {
		// A tenth of the clip either side, so some passes are seen in part.
		decoyPass(out, rng, rate, (-0.1+1.2*rng.float())*dur, loHz, hiHz, floor, nil)
	}
	for _, p := range near {
		side := 1.0
		if rng.float() < 0.5 {
			side = -1
		}
		decoyPass(out, rng, rate, p.t0+side*(2+(decoyNearSec-2)*rng.float()), loHz, hiHz, floor, &p)
	}
	return out
}

func decoyPass(out []float64, rng source, rate int, t0, loHz, hiHz float64, floor decoyFloor, like *decoyLike) {
	kind := decoyKinds[int(rng.float()*float64(len(decoyKinds)))%len(decoyKinds)]
	between := func(lo, hi float64) float64 { return lo + (hi-lo)*rng.float() }
	f0 := between(kind.f0Lo, kind.f0Hi)
	v := between(kind.vLo, kind.vHi)
	d := between(kind.dLo, kind.dHi)
	count := kind.kLo + int(rng.float()*float64(kind.kHi-kind.kLo+1))
	if like != nil && like.f0 > 0 && like.v > 0 {
		f0 = like.f0 * between(0.85, 1.15)
		// A guess's speed can be far off; past the kinds' range the Doppler
		// factor runs away (strip's decoys leaked below its band).
		v = math.Min(math.Max(like.v*between(0.75, 1.25), 5), 100)
		d = math.Max(5, like.d*between(0.7, 1.4))
		count = max(like.count, 4)
	}
	// Revving or easing off: up to 1.5 % per second, in half the passes.
	drift := 0.0
	if rng.float() < 0.5 {
		drift = rng.signed() * 0.015
	}
	beta := v / speedOfSound
	var ks []int
	for k := 1; k <= count; k++ {
		f := float64(k) * f0
		// The whole swing, drift included over the audible span, stays in.
		if f/(1+beta)*(1-6*math.Abs(drift)) >= loHz && f/(1-beta)*(1+6*math.Abs(drift)) <= hiHz {
			ks = append(ks, k)
		}
	}
	if len(ks) == 0 {
		return
	}
	amps := make([]float64, len(ks))
	phase := make([]float64, len(ks))
	for i, k := range ks {
		amps[i] = math.Pow(kind.tilt, float64(k-ks[0])) * decoyRatio * floor.at(float64(k)*f0)
		phase[i] = rng.float() * 2 * math.Pi
	}
	span := 6 * d / v
	n := len(out)
	r := float64(rate)
	i0 := max(0, int((t0-span)*r))
	i1 := min(n, int((t0+span)*r))
	if i1 <= i0 {
		return
	}
	acc := 0.0
	for i := i0; i < i1; i++ {
		t := float64(i) / r
		u := v * (t - t0)
		dist := math.Hypot(d, u)
		// The rate settles 6 s either side of closest approach; a slow near
		// pass lasts far longer, and drifting on through it left the band.
		inst := f0 * (1 + drift*math.Min(math.Max(t-t0, -6), 6)) / (1 + beta*u/dist)
		acc += 2 * math.Pi * inst / r
		edge := math.Min(float64(i-i0), float64(i1-i)) / (0.5 * r)
		amp := (d / dist) * math.Min(1, edge)
		var s float64
		for j, k := range ks {
			s += amps[j] * math.Sin(float64(k)*acc+phase[j])
		}
		out[i] += amp * s
	}
}

// removedLike describes the passes in rounds for decoys to imitate, one per
// pass: guesses of one pass (within 3 s) count once.
func removedLike(rounds [][]dopGuess) []decoyLike {
	var out []decoyLike
	for _, r := range rounds {
		for _, p := range r {
			if slices.ContainsFunc(out, func(l decoyLike) bool { return math.Abs(l.t0-p.t0) < 3 }) {
				continue
			}
			f0 := p.combF0
			if f0 == 0 {
				f0, _ = familyF0(p.lines)
			}
			v := p.beta * speedOfSound
			out = append(out, decoyLike{t0: p.t0, f0: f0, v: v, d: p.tau * v, count: distinctLines(p.lines)})
		}
	}
	return out
}
