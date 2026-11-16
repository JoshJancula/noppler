package dsp

import (
	"math"
	"testing"
)

// The bed at 0 dB matches the recording's quiet level, which raises that
// level about 3 dB.
func TestBedRaisesQuietLevel(t *testing.T) {
	sp := speechLike(48000, 20, 0.2, 3)
	r := covNoise(20, 0.01, 3)
	for i := range sp.Samples {
		sp.Samples[i] += r[i]
	}
	floor := func(s []float64) float64 {
		l := bedLevels(s, 2048, 512, freqToBin(800, 2048, 48000), freqToBin(3000, 2048, 48000), bedPercentile)
		var sum float64
		for _, v := range l {
			sum += 20 * math.Log10(v+1e-12)
		}
		return sum / float64(len(l))
	}
	level := func(opt StripOptions) float64 {
		opt.Seed = 5
		out, err := Strip(sp, opt)
		if err != nil {
			t.Fatal(err)
		}
		return floor(out.Samples)
	}
	off, on := level(StripOptions{}), level(StripOptions{Bed: true})
	if rise := on - off; rise < 2 || rise > 4 {
		t.Errorf("bed raised the quiet level %.1f dB, want about 3", rise)
	}
}
