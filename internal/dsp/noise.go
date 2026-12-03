package dsp

import (
	"math"
	"slices"
	"sort"
)

// Engine noise without a pitch to follow: tyres, exhaust roar, a jet's broad
// rumble. Two detectors, both tuned on labelled recordings (AeroSonicDB and
// FSD50K; local/planning/2026-11-12-real-clips.md).
//
// A swell is a passing source heard up close: the level rises and falls over
// a second or more each side, steadily (wind, rain, speech and handling
// flicker), with some tonal content (surf and running water have none),
// weighted to the low and middle bands (crowds are middle-heavy) and losing
// its highs. Measured with the Doppler search: cars 39 -> 59 % of clips found,
// jets 74 -> 83 %, trains 28 -> 36 %; false finds on controls rose at most
// 1.6 points, and the swell alone fired on 10 % of surf, 7 % of appliances,
// 5 % of music.
//
// A rumble is the slow version: the low band standing over the clip's quiet
// level for seconds to minutes as an aircraft passes far off, often already
// loud when recording starts or still rising when it stops, so it is measured
// against the clip's quietest stretch rather than the level either side. On
// AeroSonicDB (same microphones) it fired on 47-72 % of aircraft clips and
// none of 178 without aircraft, and caught the distant planes in the user's
// own clips; on FSD50K it also fired on 30-43 % of speech, wind, rain, crowd
// and appliance clips and nearly all thunder. The report lists it only as
// possible.
//
// A distant rumble is one shaped like an aircraft miles off: the air has
// absorbed the highs, so the low band stands far over the middle one, the
// middle falls to the highs less steeply than thunder or rain, and the level
// is not gusty like wind. Measured (rumbles of 1138 labelled clips and the
// user's five): it marked 3 of the user's 5 clips, 2 % of FSD50K clips
// without vehicles (0.1 a minute; rain, wind, thunder) and none of
// AeroSonicDB's background. Near aircraft rarely qualify (6-7 %), being loud
// in every band; the swell and the Doppler search cover them. Five clips are
// the only distant aircraft measured, so it stays possible.
//
// A plane audible for the whole recording leaves no quiet stretch to rise
// from, so no rumble is found. When no distant rumble is, the whole clip is
// tested for the same shape on its own: it marked four recorded clips with a
// plane, not one with cars only, and 2.2 % of labelled clips without
// vehicles (fan, rain, appliance, thunder, wind; 0.11 a minute of FSD50K).
// 5077 clears the low-over-middle bar by only 0.5 dB.
const (
	swellSmoothSec = 0.25 // half-width of the level's moving average
	swellSideSec   = 6.0  // how far each side the level must fall back
	swellMinDB     = 6.0
	swellMinSec    = 0.4 // half-level to peak, each side
	swellMaxFlick  = 0.8 // mean frame-to-frame step, dB
	swellMinTonal  = 1.5 // tonal peaks per frame, 60-1000 Hz
	swellMinLowMid = -5.0
	swellMinRollDB = 2.0 // middle over high band

	rumbleQuantSec = 1.5 // half-width of the quantile window that drops talk
	rumbleSmooth   = 1.0
	// The clip's quiet level is the low band's rumbleQuietShare quantile.
	rumbleQuietShare = 0.1
	rumbleMinDB      = 5.0
	rumbleMinSec     = 5.0
	// Over the rumble, mean low-minus-middle and middle-minus-high band
	// levels (dB) and the low band's mean frame-to-frame step (dB).
	distantMinLowMid  = 14.0
	distantMaxMidHigh = 11.0
	distantMaxFlick   = 2.0
	// The whole-clip test: mean low-minus-middle and middle-minus-high over
	// every frame; the flick bar is distantMaxFlick.
	wholeMinLowMid  = 12.0
	wholeMaxMidHigh = 8.0

	noiseLowHz, noiseMidHz, noiseHighHz, noiseTopHz = 60.0, 500.0, 2000.0, 8000.0
	noiseTonalTopHz                                 = 1000.0
)

// NoiseFinding is a stretch of engine-like noise. Slow marks a rumble, which
// the report lists as possible.
type NoiseFinding struct {
	FromSec, ToSec, PeakSec float64
	// RiseDB is how far the level rose over the quieter stretch around it.
	RiseDB float64
	Slow   bool
	// Distant marks a rumble shaped like an aircraft miles off: low-heavy,
	// highs absorbed, not gusty. Still possible, not confirmed.
	Distant bool
	// Whole marks a Distant finding that spans the recording: the clip as a
	// whole has the shape, with no quieter stretch to measure a rise from
	// (RiseDB is 0).
	Whole bool
}

type noiseFrame struct {
	low, mid, high float64 // dB
	tonal          float64
}

func noiseFrames(src []float64, rate int) ([]noiseFrame, float64) {
	fftSize := 1
	for fftSize < int(0.085*float64(rate)) {
		fftSize *= 2
	}
	hop := fftSize / 4
	n := frameCount(len(src), fftSize, hop)
	binHz := float64(rate) / float64(fftSize)
	if n == 0 || float64(rate)/2-100 < noiseTopHz {
		return nil, 0
	}
	const half = 12 // tonal peaks stand 8 dB over the median of +-half bins
	band := func(p []float64, lo, hi float64) float64 {
		v := 0.0
		for k := int(lo / binHz); k <= int(hi/binHz); k++ {
			v += p[k]
		}
		return 10 * math.Log10(v+1e-12)
	}
	out := make([]noiseFrame, n)
	stftAnalyzeParallel(src, fftSize, hop, func(_, f int, spec []complex128) {
		p := make([]float64, int(noiseTopHz/binHz)+1)
		for k := range p {
			p[k] = real(spec[k])*real(spec[k]) + imag(spec[k])*imag(spec[k])
		}
		fr := noiseFrame{low: band(p, noiseLowHz, noiseMidHz), mid: band(p, noiseMidHz, noiseHighHz), high: band(p, noiseHighHz, noiseTopHz)}
		w := make([]float64, 2*half+1)
		for k := max(half+1, int(noiseLowHz/binHz)); k <= int(noiseTonalTopHz/binHz); k++ {
			copy(w, p[k-half:k+half+1])
			sort.Float64s(w)
			if p[k] > 6.3*w[half] && p[k] >= p[k-1] && p[k] >= p[k+1] {
				fr.tonal++
			}
		}
		out[f] = fr
	})
	return out, float64(hop) / float64(rate)
}

// noiseEvents finds swells and rumbles in src, in time order.
func noiseEvents(src []float64, rate int) []NoiseFinding {
	fr, fs := noiseFrames(src, rate)
	// fs is 0 when there are no frames; converting the resulting +Inf to int
	// differs by CPU, so stop before dividing.
	if len(fr) == 0 || len(fr) < int(2/fs) {
		return nil
	}
	rs := rumbles(fr, fs)
	out := append(swells(fr, fs), rs...)
	if !slices.ContainsFunc(rs, func(e NoiseFinding) bool { return e.Distant }) && wholeShape(fr) {
		total := float64(len(src)) / float64(rate)
		out = append(out, NoiseFinding{ToSec: total, PeakSec: total / 2, Slow: true, Distant: true, Whole: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PeakSec < out[j].PeakSec })
	return out
}

func movingMean(v []float64, half int) []float64 {
	out := make([]float64, len(v))
	sum := make([]float64, len(v)+1)
	for i, x := range v {
		sum[i+1] = sum[i] + x
	}
	for i := range v {
		a, b := max(0, i-half), min(len(v)-1, i+half)
		out[i] = (sum[b+1] - sum[a]) / float64(b-a+1)
	}
	return out
}

func swells(fr []noiseFrame, fs float64) []NoiseFinding {
	n := len(fr)
	tot := make([]float64, n)
	for i, v := range fr {
		tot[i] = 10 * math.Log10(math.Pow(10, v.low/10)+math.Pow(10, v.mid/10)+math.Pow(10, v.high/10))
	}
	env := movingMean(tot, int(swellSmoothSec/fs))
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return env[order[a]] > env[order[b]] })
	used := make([]bool, n)
	side := int(swellSideSec / fs)
	var out []NoiseFinding
	for _, pk := range order {
		if used[pk] {
			continue
		}
		li, ri := pk, pk
		for i := pk; i >= max(0, pk-side); i-- {
			if env[i] < env[li] {
				li = i
			}
		}
		for i := pk; i <= min(n-1, pk+side); i++ {
			if env[i] < env[ri] {
				ri = i
			}
		}
		for i := li; i <= ri; i++ {
			used[i] = true
		}
		prom := env[pk] - math.Max(env[li], env[ri])
		if prom < swellMinDB {
			continue
		}
		halfLevel := env[pk] - prom/2
		from, to := li, ri
		for i := pk; i >= li; i-- {
			if env[i] < halfLevel {
				from = i
				break
			}
		}
		for i := pk; i <= ri; i++ {
			if env[i] < halfLevel {
				to = i
				break
			}
		}
		rise, fall := float64(pk-from)*fs, float64(to-pk)*fs
		if rise < swellMinSec || fall < swellMinSec {
			continue
		}
		d := int(math.Max(0.3, math.Min(rise, fall)) / fs)
		var flick, tonal, lowMid, roll float64
		c := 0
		for i := max(0, pk-d); i <= min(n-1, pk+d); i++ {
			if i > 0 {
				flick += math.Abs(tot[i] - tot[i-1])
			}
			tonal += fr[i].tonal
			lowMid += fr[i].low - fr[i].mid
			roll += fr[i].mid - fr[i].high
			c++
		}
		cf := float64(c)
		if flick/cf > swellMaxFlick || tonal/cf < swellMinTonal || lowMid/cf < swellMinLowMid || roll/cf < swellMinRollDB {
			continue
		}
		out = append(out, NoiseFinding{FromSec: float64(from) * fs, ToSec: float64(to) * fs, PeakSec: float64(pk) * fs, RiseDB: prom})
	}
	return out
}

func rumbles(fr []noiseFrame, fs float64) []NoiseFinding {
	n := len(fr)
	low := make([]float64, n)
	for i, v := range fr {
		low[i] = v.low
	}
	// The lower quartile over a few seconds keeps the floor that talk,
	// footsteps and handling sit on.
	q := int(rumbleQuantSec / fs)
	lq := make([]float64, n)
	w := make([]float64, 0, 2*q+1)
	for i := range low {
		w = append(w[:0], low[max(0, i-q):min(n, i+q+1)]...)
		sort.Float64s(w)
		lq[i] = w[len(w)/4]
	}
	lev := movingMean(lq, int(rumbleSmooth/fs))
	sorted := append([]float64(nil), lev...)
	sort.Float64s(sorted)
	quiet := sorted[int(rumbleQuietShare*float64(n-1))]
	var out []NoiseFinding
	for i := 0; i < n; {
		if lev[i]-quiet < rumbleMinDB {
			i++
			continue
		}
		j, pk := i, i
		for j < n && lev[j]-quiet >= rumbleMinDB {
			if lev[j] > lev[pk] {
				pk = j
			}
			j++
		}
		if float64(j-i)*fs >= rumbleMinSec {
			out = append(out, NoiseFinding{FromSec: float64(i) * fs, ToSec: float64(j-1) * fs, PeakSec: float64(pk) * fs, RiseDB: lev[pk] - quiet, Slow: true, Distant: distantShape(fr[i:j])})
		}
		i = j
	}
	return out
}

// distantShape reports whether a rumble's frames look like an aircraft miles
// off (see the distant constants).
func distantShape(fr []noiseFrame) bool {
	lowMid, midHigh, flick := shapeMeans(fr)
	return lowMid >= distantMinLowMid && midHigh <= distantMaxMidHigh && flick <= distantMaxFlick
}

func wholeShape(fr []noiseFrame) bool {
	lowMid, midHigh, flick := shapeMeans(fr)
	return lowMid >= wholeMinLowMid && midHigh <= wholeMaxMidHigh && flick <= distantMaxFlick
}

// shapeMeans returns the mean low-minus-middle and middle-minus-high levels
// and the low band's mean frame-to-frame step, all in dB.
func shapeMeans(fr []noiseFrame) (lowMid, midHigh, flick float64) {
	for k, v := range fr {
		lowMid += v.low - v.mid
		midHigh += v.mid - v.high
		if k > 0 {
			flick += math.Abs(v.low - fr[k-1].low)
		}
	}
	n := float64(len(fr))
	return lowMid / n, midHigh / n, flick / n
}
