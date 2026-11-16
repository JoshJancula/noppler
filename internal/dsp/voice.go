package dsp

import (
	"math"
	"sort"
)

// The voice mask marks stretches that hold a voice. A voice is a harmonic
// stack on a 80-350 Hz pitch reaching well into the speech band, in
// syllables a fraction of a second long whose pitch moves; an engine or a
// propeller makes the same kind of stack but holds it steady for seconds.
// The Doppler search and the report use the mask so a voice is not taken
// for a pass.
const (
	voiceLoF0, voiceHiF0 = 80.0, 350.0
	voiceTopHz           = 2000.0
	// voiceRise is how far (natural log, power averaged over three frames)
	// a harmonic must stand over the valleys beside it;
	// voiceMinHarm of the first voiceFirstHarm must, one of them above
	// voiceHighHz. Noise passes a looser test by chance: picking the best of
	// ~150 pitches finds four strong bins in almost every frame.
	voiceRise      = 1.2
	voiceMinHarm   = 5 // of the first voiceFirstHarm
	voiceFirstHarm = 7
	voiceHighHz    = 800.0
	// A syllable is a voiced run of voiceSylMin-voiceSylMax seconds. Speech
	// strings syllables together: one counts only with a neighbour at most
	// voiceGapSec away (end to start), and when its pitch spans voiceMove
	// (relative) or differs that much from that neighbour's. A horn or an
	// engine holds one tone, even when it bends as it passes.
	voiceSylMin = 0.06
	voiceSylMax = 1.0
	voiceMove   = 0.04
	voiceGapSec = 0.5
	voicePadSec = 0.15
	// voiceDipDB is how far the level (200-2000 Hz) must fall between two
	// syllables below the quieter one's median: speech stops between
	// syllables, an engine whose harmonics wobble apart stays loud.
	voiceDipDB = 5.0
)

type timeSpan struct{ from, to float64 }

// voiceSpans returns the stretches of src (seconds) that hold a voice,
// merged and padded by voicePadSec.
func voiceSpans(src []float64, rate int) []timeSpan {
	fftSize := 1
	for fftSize < int(0.085*float64(rate)) {
		fftSize *= 2
	}
	hop := fftSize / 4
	n := frameCount(len(src), fftSize, hop)
	if n == 0 {
		return nil
	}
	binHz := float64(rate) / float64(fftSize)
	top := min(fftSize/2-1, int(voiceTopHz/binHz)+2)
	f0s := make([]float64, n) // 0 when unvoiced
	pow := make([][]float64, n)
	stftAnalyzeParallel(src, fftSize, hop, func(_, f int, spec []complex128) {
		p := make([]float64, top+1)
		for k := range p {
			p[k] = real(spec[k])*real(spec[k]) + imag(spec[k])*imag(spec[k])
		}
		pow[f] = p
	})
	parallelFor(n, func(_, f int) {
		lm := make([]float64, top+1)
		for k := range lm {
			v, c := 0.0, 0
			for g := max(0, f-1); g <= min(n-1, f+1); g++ {
				v += pow[g][k]
				c++
			}
			lm[k] = 0.5 * math.Log(v/float64(c)+1e-18)
		}
		// A harmonic's contrast is its peak over the two valleys halfway to
		// its neighbours: a flank window around it would hold the
		// neighbouring harmonics of a low voice and lift its own reference.
		contrast := func(hz, f0 float64) (float64, bool) {
			k := int(math.Round(hz / binHz))
			v := max(2, int(math.Round(f0/2/binHz)))
			if k-v < 0 || k+v > top {
				return 0, false
			}
			peak := math.Max(lm[k], math.Max(lm[k-1], lm[k+1]))
			return peak - 0.5*(lm[k-v]+lm[k+v]), true
		}
		bestScore, bestF0 := 0.0, 0.0
		for f0 := voiceLoF0; f0 <= voiceHiF0; f0 *= 1.01 {
			score, strong, high := 0.0, 0, false
			for h := 1; float64(h)*f0 <= voiceTopHz; h++ {
				r, ok := contrast(float64(h)*f0, f0)
				if !ok {
					break
				}
				score += math.Max(0, r)
				if r >= voiceRise {
					if h <= voiceFirstHarm {
						strong++
					}
					high = high || float64(h)*f0 >= voiceHighHz
				}
			}
			if strong >= voiceMinHarm && high && score > bestScore {
				bestScore, bestF0 = score, f0
			}
		}
		f0s[f] = bestF0
	})
	frameSec := float64(hop) / float64(rate)
	type syl struct {
		from, to int
		lo, hi   float64
		med      float64
	}
	lev := make([]float64, n)
	lo2 := int(200 / binHz)
	for f, p := range pow {
		v := 0.0
		for k := lo2; k <= top; k++ {
			v += p[k]
		}
		lev[f] = 10 * math.Log10(v+1e-18)
	}
	median := func(a, b int) float64 {
		s := append([]float64(nil), lev[a:b]...)
		sort.Float64s(s)
		return s[len(s)/2]
	}
	dips := func(a, b syl) bool {
		if b.from <= a.to {
			return false
		}
		low := math.Inf(1)
		for f := a.to; f < b.from; f++ {
			low = math.Min(low, lev[f])
		}
		return math.Min(median(a.from, a.to), median(b.from, b.to))-low >= voiceDipDB
	}
	var syls []syl
	for i := 0; i < n; {
		if f0s[i] == 0 {
			i++
			continue
		}
		j := i
		var run []float64
		for j < n && f0s[j] > 0 && (j == i || math.Abs(math.Log(f0s[j]/f0s[j-1])) < 0.08) {
			run = append(run, f0s[j])
			j++
		}
		d := float64(j-i) * frameSec
		if d >= voiceSylMin && d <= voiceSylMax {
			s := append([]float64(nil), run...)
			sort.Float64s(s)
			// The 10th to 90th percentile, so one stray frame does not count
			// as movement.
			syls = append(syls, syl{i, j, s[len(s)/10], s[(len(s)*9)/10], s[len(s)/2]})
		}
		i = j
	}
	var spans []timeSpan
	for k, s := range syls {
		within := math.Log(s.hi/s.lo) >= voiceMove
		ok := false
		for _, o := range []int{k - 1, k + 1} {
			if o < 0 || o >= len(syls) {
				continue
			}
			a, b := s, syls[o]
			if o < k {
				a, b = b, a
			}
			gap := float64(b.from-a.to) * frameSec
			if gap <= voiceGapSec && dips(a, b) && (within || math.Abs(math.Log(syls[o].med/s.med)) >= voiceMove) {
				ok = true
			}
		}
		if !ok {
			continue
		}
		from := math.Max(0, float64(s.from)*frameSec-voicePadSec)
		to := float64(s.to)*frameSec + float64(fftSize)/float64(rate) + voicePadSec
		if len(spans) > 0 && from <= spans[len(spans)-1].to {
			spans[len(spans)-1].to = math.Max(spans[len(spans)-1].to, to)
		} else {
			spans = append(spans, timeSpan{from, to})
		}
	}
	return spans
}
