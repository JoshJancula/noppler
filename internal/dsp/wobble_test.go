package dsp

import (
	"math"
	"testing"
)

// A steady tone comes out swinging around its pitch by up to the wobble's
// depth, at its own level and length.
func TestWobbleBendsTone(t *testing.T) {
	const rate, hz, secs = 48000, 1000.0, 10.0
	s := make([]float64, int(rate*secs))
	for i := range s {
		s[i] = 0.5 * math.Sin(2*math.Pi*hz*float64(i)/rate)
	}
	w := newWobblePath(source{newRNG(4)}, 1.5)
	out := append([]float64(nil), s...)
	w.apply(out, rate)

	// Instantaneous frequency from zero crossings over 20 ms stretches.
	lo, hi := math.Inf(1), math.Inf(-1)
	var cross []float64
	for i := 1; i < len(out); i++ {
		if out[i-1] < 0 && out[i] >= 0 {
			cross = append(cross, float64(i-1)+out[i-1]/(out[i-1]-out[i]))
		}
	}
	for i := 20; i+20 < len(cross); i += 20 {
		f := 20 * rate / (cross[i+20] - cross[i])
		lo, hi = math.Min(lo, f), math.Max(hi, f)
	}
	if dev := math.Max(hi/hz-1, 1-lo/hz) * 100; dev < 0.5 || dev > 1.6 {
		t.Errorf("peak deviation %.2f %%, want 0.5-1.5", dev)
	}
	rms := func(x []float64) float64 {
		var e float64
		for _, v := range x {
			e += v * v
		}
		return math.Sqrt(e / float64(len(x)))
	}
	if r := rms(out) / rms(s); math.Abs(r-1) > 0.01 {
		t.Errorf("level changed by %.3f", r)
	}
	if len(out) != len(s) {
		t.Errorf("length changed")
	}
}

// undo brings a wobbled tone back to its pitch.
func TestWobbleUndo(t *testing.T) {
	const rate, hz = 48000, 1000.0
	s := make([]float64, rate*5)
	for i := range s {
		s[i] = 0.5 * math.Sin(2*math.Pi*hz*float64(i)/rate)
	}
	w := newWobblePath(source{newRNG(8)}, 1.5)
	x := append([]float64(nil), s...)
	w.apply(x, rate)
	w.undo(x, rate)
	var e, ref float64
	for i := rate / 10; i < len(s)-rate/10; i++ {
		e += (x[i] - s[i]) * (x[i] - s[i])
		ref += s[i] * s[i]
	}
	if r := math.Sqrt(e / ref); r > 0.05 {
		t.Errorf("undo left %.3f of the signal as error", r)
	}
}
