package dsp

import (
	"math"
	"testing"
)

func TestResampleKeepsToneAndDropsAlias(t *testing.T) {
	const from, to = 48000, 16000
	tone := func(hz float64) []float64 {
		x := make([]float64, from)
		for i := range x {
			x[i] = math.Sin(2 * math.Pi * hz * float64(i) / from)
		}
		return x
	}
	rms := func(x []float64) float64 {
		var s float64
		for _, v := range x[1000 : len(x)-1000] {
			s += v * v
		}
		return math.Sqrt(s / float64(len(x)-2000))
	}
	if got := resampleTo(tone(1000), from, to); len(got) != to || math.Abs(rms(got)-1/math.Sqrt2) > 0.01 {
		t.Fatalf("1 kHz: len %d rms %.3f", len(got), rms(got))
	}
	// 12 kHz would fold to 4 kHz at 16 kHz.
	if r := rms(resampleTo(tone(12000), from, to)); r > 0.01 {
		t.Fatalf("12 kHz leaked through at rms %.4f", r)
	}
}

func TestAircraftSoundsQuietOnSilenceAndTone(t *testing.T) {
	const rate = 48000
	silent := make([]float64, 5*rate)
	tone := make([]float64, 5*rate)
	for i := range tone {
		tone[i] = 0.3 * math.Sin(2*math.Pi*1000*float64(i)/rate)
	}
	for name, x := range map[string][]float64{"silence": silent, "tone": tone} {
		if got := aircraftSounds(x, rate); len(got) != 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
