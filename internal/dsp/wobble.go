package dsp

import "math"

// The wobble.
//
// A Doppler fit follows a pass's harmonics frame by frame along one smooth
// curve. The wobble bends every frequency of the output by the same slow,
// random factor (a few tenths of a second to seconds per swing, about a
// percent deep), so whatever survives removal (a harmonic's faint top, the
// edge of a refill) no longer lies on that curve. It is a slowly varying
// delay, as in a vibrato: the signal is read a little faster or slower than
// it was recorded, which scales every frequency at once without smearing
// the phase of voices, and the delay stays within a few milliseconds, so
// sound and picture stay together.
//
// It is off by default (StripOptions.Wobble). Applied after the steady-line
// pass it bent the lines left there into curves the search fits (destroy on
// 100 real vehicle clips: 12 still found, 7 without it); applied before, it
// hid steady lines from that pass; and destroy's re-check, searching wobbled
// audio, took bent voices for passes. Where it went, it helped strip at the
// pass's own time on real clips (11 against 17), so it is kept for a later
// placement that avoids all three.

const (
	// wobbleDefaultPercent is the default peak frequency deviation.
	wobbleDefaultPercent = 1.5
	wobbleComponents     = 3
)

// wobblePath is the delay, in seconds, as a sum of slow sinusoids whose
// rates of change add up to at most pct percent.
type wobblePath struct {
	amp, freq, phase [wobbleComponents]float64
}

func newWobblePath(rng source, pct float64) *wobblePath {
	w := new(wobblePath)
	for i := range w.amp {
		period := 0.3 + 2.2*rng.float() // 0.3-2.5 s
		w.freq[i] = 1 / period
		w.phase[i] = rng.float() * 2 * math.Pi
		// Each component's deviation (amp * 2*pi*freq) shares the budget.
		dev := (0.5 + 0.5*rng.float()) * pct / 100 / wobbleComponents
		w.amp[i] = dev / (2 * math.Pi * w.freq[i])
	}
	return w
}

func (w wobblePath) delay(t float64) float64 {
	var d float64
	for i := range w.amp {
		d += w.amp[i] * math.Sin(2*math.Pi*w.freq[i]*t+w.phase[i])
	}
	return d
}

// apply reads s along the path, in place.
func (w wobblePath) apply(s []float64, rate int) {
	orig := append([]float64(nil), s...)
	r := float64(rate)
	for i := range s {
		s[i] = cubicAt(orig, float64(i)-w.delay(float64(i)/r)*r)
	}
}

// undo reverses apply, in place: reading ahead by the delay instead of
// behind. The delay changes by at most a percent or so per second, so the
// first-order inverse leaves a residual bend of a few hundredths of that.
func (w wobblePath) undo(s []float64, rate int) {
	orig := append([]float64(nil), s...)
	r := float64(rate)
	for i := range s {
		s[i] = cubicAt(orig, float64(i)+w.delay(float64(i)/r)*r)
	}
}

// cubicAt is s at fractional index x by Catmull-Rom interpolation, holding
// the end samples beyond the edges.
func cubicAt(s []float64, x float64) float64 {
	i := int(math.Floor(x))
	f := x - float64(i)
	at := func(k int) float64 {
		return s[min(max(k, 0), len(s)-1)]
	}
	p0, p1, p2, p3 := at(i-1), at(i), at(i+1), at(i+2)
	return p1 + 0.5*f*(p2-p0+f*(2*p0-5*p1+4*p2-p3+f*(3*(p1-p2)+p3-p0)))
}
