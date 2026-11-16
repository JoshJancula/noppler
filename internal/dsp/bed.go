package dsp

import (
	"math"
	"sort"
)

// The noise bed (opt-in: StripOptions.Bed).
//
// Removal refills a pass's curve from other moments of the recording, and
// the refill can still sit a little above or below its surroundings, or
// leave the faint top of a harmonic it did not reach. The bed adds steady
// random noise over the whole kept band, shaped like the recording's own
// quiet level at each frequency, so such a residue sinks into it. It is the
// same at every moment of the clip: anything shaped by the removed curves
// would trace them again.

const (
	// bedPercentile is the share of moments quieter than the level taken as
	// a frequency's floor. A median would follow speech, which fills the
	// speech band much of the time.
	bedPercentile = 0.2
	// bedMaxFrames bounds the frames sampled for the floor, so a long clip
	// costs no more memory than a few minutes.
	bedMaxFrames = 2000
	// bedSmoothHz is the half-width of the running median that shapes the
	// bed. A source sounding through most of the clip (a distant aircraft)
	// lifts the quiet level at its own harmonics, and a bed following each
	// bin repainted faint copies of its lines: the slow analyst's score
	// along its curve stood 0.6-0.75 dB over the scene without it.
	bedSmoothHz = 190.0
	// bedOverlapGain makes up for overlap-adding independent random frames,
	// which averages them down: measured, a bed set to the floor raised the
	// floor of speech over noise 0.7 dB without it (the bed some 7.6 dB under
	// the floor), 3 dB with it.
	bedOverlapGain = 2.4
)

// bedLevels returns, for bins lo..hi, the pct quantile (0-1) of src's
// spectrum magnitude over the clip, sampling at most bedMaxFrames frames.
func bedLevels(src []float64, fftSize, hop, lo, hi int, pct float64) []float64 {
	return quantileLevels(src, fftSize, hop, lo, hi, pct)
}

// bedShape is bedLevels at bedPercentile under a running median of
// bedSmoothHz either side, at rate.
func bedShape(src []float64, fftSize, hop, lo, hi, rate int) []float64 {
	l := quantileLevels(src, fftSize, hop, lo, hi, bedPercentile)
	half := max(1, int(bedSmoothHz*float64(fftSize)/float64(rate)))
	out := make([]float64, len(l))
	w := make([]float64, 0, 2*half+1)
	for i := range l {
		w = append(w[:0], l[max(0, i-half):min(len(l), i+half+1)]...)
		sort.Float64s(w)
		out[i] = w[len(w)/2]
	}
	return out
}

func quantileLevels(src []float64, fftSize, hop, lo, hi int, pct float64) []float64 {
	frames := frameCount(len(src), fftSize, hop)
	every := max(1, (frames+bedMaxFrames-1)/bedMaxFrames)
	cols := make([][]float64, hi-lo+1)
	stftAnalyze(src, fftSize, hop, func(f int, spec []complex128) {
		if f%every != 0 {
			return
		}
		for b := lo; b <= hi; b++ {
			cols[b-lo] = append(cols[b-lo], math.Hypot(real(spec[b]), imag(spec[b])))
		}
	})
	out := make([]float64, len(cols))
	for i, c := range cols {
		if len(c) == 0 {
			continue
		}
		sort.Float64s(c)
		out[i] = c[int(pct*float64(len(c)-1))]
	}
	return out
}

// addBed adds the bed to spec's bins lo..hi (levels from bedLevels) at gain.
func addBed(spec []complex128, levels []float64, lo int, gain float64, rng source) {
	for i, l := range levels {
		b := lo + i
		if b <= 0 || b >= len(spec)/2 {
			continue
		}
		v := complex(gain*l*rng.rayleigh()/medianRayleigh, 0) * rng.phasor()
		spec[b] += v
		spec[len(spec)-b] += complex(real(v), -imag(v))
	}
}

// bedGain converts a level in dB against the floor to a linear gain.
func bedGain(db float64) float64 { return bedOverlapGain * math.Pow(10, db/20) }
