package dsp

import (
	"math"
	"math/cmplx"
	"sort"
)

// Fine-resolution line removal.
//
// The main STFT (2048 points: ~43 ms and ~23 Hz bins at 48 kHz) spreads a
// faint steady line across a wide bin, where it may never clear the tracker's
// threshold. An analyst is free to use a longer window, where the same line
// stands far above the floor. This pass uses a ~0.35 s window (bins ~8x
// narrower) and, before the main pass runs:
//
//   - removes long lines the main pass would miss,
//   - completes harmonic families: when several lines share a fundamental,
//     every multiple of it in the band is cleared too, even where it is too
//     faint to detect (an engine's upper harmonics fall off gradually and an
//     analyst integrating over the clip finds them),
//   - clears lines that stand out in the spectrum averaged over ~10 s, which
//     catches steady lines that hover at the threshold in every single frame
//     (a tone between two bins loses energy to both),
//   - clears the mains-hum comb (50 or 60 Hz and multiples) when the
//     file-wide spectrum shows it. Mains frequency drifts with grid load, and
//     that drift can be matched against grid logs to place and date a
//     recording, so faint harmonics matter.

const (
	fineWindowSec = 0.35
	// familyMinLines is how many detected lines must share a fundamental.
	familyMinLines = 3
	familyMinF0    = 30.0
	familyMaxF0    = 500.0
	familyMaxK     = 24
	// familyTolBins is how far (in fine bins) a line may sit from k*f0.
	familyTolBins = 1.5
	// mainsPresentDB is the file-averaged prominence at which a mains harmonic
	// counts as present; mainsMinCount such harmonics mark the grid as present,
	// after which harmonics above mainsWeakDB are cleared as well.
	mainsPresentDB = 2.0
	mainsWeakDB    = 1.0
	mainsMinCount  = 3
	mainsMaxHz     = 4000.0
	// mainsDevHz is how far a harmonic's fundamental may stray from nominal.
	mainsDevHz = 0.1
	// steadySegSec is the averaging segment for steady lines; segments
	// overlap by half.
	steadySegSec = 10.0
	// A steady line rises steadyStrongDB over its flanks in a segment's
	// average and holds a tone (steadyPresent over the floor, with the phase
	// advance of a fixed frequency) in steadyStrongShare of its frames. A
	// voice that keeps returning to one pitch makes an average peak too, but
	// is absent from many frames.
	steadyStrongDB    = 6.0
	steadyStrongShare = 0.75
	// Weaker peaks are cleared only as harmonics of a family that at least
	// familyMinLines steady lines confirm.
	steadyWeakDB    = 3.0
	steadyWeakShare = 0.6
	steadyPresent   = 1.5
	// familyEvidenceDB is the least averaged prominence at which a missing
	// family member is cleared.
	familyEvidenceDB = 1.5
)

// fineGeometry returns the fine pass window and hop for a sample rate.
func fineGeometry(rate int) (int, int) {
	n := nextPow2(int(fineWindowSec * float64(rate)))
	if n < 2048 {
		n = 2048
	}
	return n, n / 4
}

// cleanFine removes faint lines, harmonic families and the mains comb in
// [loHz, hiHz] from src, in place. Where voices (nil for none) hears only a
// voice, only the mains comb is removed.
func cleanFine(src []float64, rate int, loHz, hiHz, minSeconds float64, voices *voiceVeto, rng source) {
	fftSize, hop := fineGeometry(rate)
	nbins := fftSize/2 + 1
	lo := max(freqToBin(loHz, fftSize, rate), 2)
	hi := min(freqToBin(hiHz, fftSize, rate), nbins-3)
	if hi <= lo || len(src) < fftSize {
		return
	}
	st := newSegStats(len(src), rate, fftSize, hop, lo, hi)
	tm := detectTonalObserve(src, rate, fftSize, hop, lo, hi, minSeconds, fineRules, st.observe)
	completeHarmonics(tm, fftSize, rate, lo, hi, st.evidence)
	// After family completion: averaged peaks of a voice that keeps
	// returning to one pitch can look like a family, and completing it would
	// cut the voice.
	st.addSteadyLines(tm, float64(rate)/float64(fftSize))
	mains := mainsBins(tm.avg, rate, fftSize, lo, hi)
	voices.spare(tm, fftSize, hop, rate)
	if len(tm.frames) == 0 && len(mains) == 0 {
		return
	}
	touch := func(f int) bool { return len(mains) > 0 || len(tm.frames[f]) > 0 }
	// In place is safe: stftProcess writes a sample only after every frame
	// that reads it has been analysed.
	stftProcessSome(src, src, 0, 1, fftSize, hop, touch, func(spec []complex128, f int) {
		bins := tm.bins(f)
		if len(mains) > 0 {
			bins = mergeBins(bins, mains)
		}
		fillTonal(spec, bins, hop, rng)
	})
}

// segStats holds, for overlapping ~10 s segments, the average spectrum and
// how many frames held a steady tone in each bin.
type segStats struct {
	sums    [][]float64
	present [][]int32
	counts  []int
	seg     int
	step    int
	total   int
	lo, hi  int
	// observe takes each analysed frame in order.
	observe func(f int, spec []complex128)
}

func newSegStats(n, rate, fftSize, hop, lo, hi int) *segStats {
	nbins := fftSize/2 + 1
	total := frameCount(n, fftSize, hop)
	seg := max(1, int(steadySegSec*float64(rate)/float64(hop)))
	step := max(1, seg/2)
	nseg := max(1, (total-seg+step-1)/step+1)
	st := &segStats{
		sums: make([][]float64, nseg), present: make([][]int32, nseg), counts: make([]int, nseg),
		seg: seg, step: step, total: total, lo: lo, hi: hi,
	}
	for i := range st.sums {
		st.sums[i] = make([]float64, nbins)
		st.present[i] = make([]int32, nbins)
	}
	pre := make([]float64, nbins+1)
	mags := make([]float64, nbins)
	prev := make([]complex128, nbins)
	steady := make([]bool, nbins)
	// rot[b] undoes the phase a fixed frequency at bin b advances per hop.
	rot := make([]complex128, nbins)
	advance := 2 * math.Pi * float64(hop) / float64(fftSize)
	for b := range rot {
		rot[b] = cmplx.Rect(1, -advance*float64(b))
	}
	minCos := math.Cos(coherentBins * advance)
	st.observe = func(f int, spec []complex128) {
		prefixMags(pre, spec, nbins)
		for k := range mags {
			mags[k] = pre[k+1] - pre[k]
		}
		for k := lo; k <= hi; k++ {
			steady[k] = f > 0 && steadyAt(spec, prev, rot, mags, pre, k, nbins, minCos)
		}
		a, b := st.segsOf(f)
		for i := a; i <= b; i++ {
			st.counts[i]++
			row, pr := st.sums[i], st.present[i]
			for k := max(0, lo-12); k <= hi+12 && k < nbins; k++ {
				row[k] += mags[k]
			}
			for k := lo; k <= hi; k++ {
				if steady[k] {
					pr[k]++
				}
			}
		}
		copy(prev, spec[:nbins])
	}
	return st
}

// segsOf returns the first and last segment that contain frame f.
func (st *segStats) segsOf(f int) (int, int) {
	first := 0
	if f >= st.seg {
		first = (f-st.seg)/st.step + 1
	}
	return first, min(len(st.sums)-1, f/st.step)
}

// evidence reports whether bin b (or a neighbour) peaks at least
// familyEvidenceDB in the average of a segment containing frame f.
func (st *segStats) evidence(f, b int) bool {
	a, z := st.segsOf(f)
	for i := a; i <= z; i++ {
		avg := st.sums[i]
		for k := b - 1; k <= b+1; k++ {
			if k-steadyGap-steadyWidth < 0 || k+steadyGap+steadyWidth >= len(avg) {
				continue
			}
			if avg[k] >= avg[k-1] && avg[k] >= avg[k+1] && peakDB(avg, k) >= familyEvidenceDB {
				return true
			}
		}
	}
	return false
}

// addSteadyLines adds to tm, for every frame, the lines that stand out in the
// average spectrum of the segments covering that frame.
func (st *segStats) addSteadyLines(tm *tonalMap, binHz float64) {
	lines := make([][]int, len(st.sums))
	for i := range st.sums {
		if st.counts[i] > 0 {
			lines[i] = segmentLines(st.sums[i], st.present[i], st.counts[i], st.lo, st.hi, binHz)
		}
	}
	for f := 0; f < st.total; f++ {
		a, b := st.segsOf(f)
		var add []int
		for i := a; i <= b; i++ {
			add = mergeBins(add, lines[i])
		}
		if len(add) > 0 {
			tm.frames[f] = mergeBins(tm.frames[f], add)
		}
	}
}

// segmentLines picks one segment's steady lines: strong ones on their own,
// weak ones only as members of a family the strong ones confirm.
func segmentLines(avg []float64, present []int32, frames, lo, hi int, binHz float64) []int {
	// A segment's average of Rayleigh noise varies by about 4.5 dB over
	// sqrt(frames); short segments need more prominence.
	noise := 27 / math.Sqrt(float64(frames))
	share := func(k int) float64 { return float64(present[k]) / float64(frames) }
	var strong, weak []int
	for _, k := range steadyPeaks(avg, lo, hi, math.Max(steadyWeakDB, noise)) {
		switch db := peakDB(avg, k); {
		case db >= math.Max(steadyStrongDB, noise) && share(k) >= steadyStrongShare:
			strong = append(strong, k)
		case share(k) >= steadyWeakShare:
			weak = append(weak, k)
		}
	}
	if len(strong) < familyMinLines {
		return strong
	}
	f0, _, ok := familyFundamental(strong, binHz)
	if !ok {
		return strong
	}
	out := strong
	for _, k := range weak {
		fk := float64(k) * binHz
		if m := math.Round(fk / f0); m >= 1 && math.Abs(fk-m*f0) <= familyTolBins*binHz {
			out = append(out, k)
		}
	}
	sort.Ints(out)
	return out
}

// steadyAt reports whether bin k (or the louder neighbour, for a tone between
// two bins) holds a tone this frame: above the floor, with the phase advance
// a fixed frequency gives (within coherentBins, tested as a cosine). Speech
// sweeping through the bin fails the phase.
func steadyAt(spec, prev, rot []complex128, mags, pre []float64, k, nbins int, minCos float64) bool {
	b := k
	if mags[k-1] > mags[b] {
		b = k - 1
	}
	if mags[k+1] > mags[b] {
		b = k + 1
	}
	if mags[b] < steadyPresent*floorAround(pre, b, nbins) {
		return false
	}
	p := prev[b]
	d := spec[b] * complex(real(p), -imag(p)) * rot[b]
	m := math.Hypot(real(d), imag(d))
	return m > 0 && real(d) >= minCos*m
}

// steadyFlank is the gap and width of the flanks a steady peak is measured
// against, in bins.
const steadyGap, steadyWidth = tonalNotchBins + 2, 6

// peakDB is how far avg[b] rises over the quieter of its flanks, in dB.
// Broad humps (speech, music formants) lift their flanks too and score low.
func peakDB(avg []float64, b int) float64 {
	var l, r float64
	for k := steadyGap; k < steadyGap+steadyWidth; k++ {
		l += avg[b-k]
		r += avg[b+k]
	}
	floor := math.Min(l, r) / steadyWidth
	if floor <= 0 || avg[b] <= 0 {
		return 0
	}
	return 20 * math.Log10(avg[b]/floor)
}

// steadyPeaks returns the local maxima of avg in [lo, hi] at least minDB
// over their flanks.
func steadyPeaks(avg []float64, lo, hi int, minDB float64) []int {
	var out []int
	for b := max(lo, steadyGap+steadyWidth); b <= hi && b+steadyGap+steadyWidth < len(avg); b++ {
		if avg[b] < avg[b-1] || avg[b] <= avg[b+1] {
			continue
		}
		if peakDB(avg, b) >= minDB {
			out = append(out, b)
		}
	}
	return out
}

// mergeBins returns the sorted union of two ascending bin lists.
func mergeBins(a, b []int) []int {
	out := make([]int, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case j >= len(b) || (i < len(a) && a[i] < b[j]):
			out = append(out, a[i])
			i++
		case i >= len(a) || b[j] < a[i]:
			out = append(out, b[j])
			j++
		default:
			out = append(out, a[i])
			i++
			j++
		}
	}
	return out
}

// completeHarmonics adds, per frame, the missing multiples in [lo, hi] of a
// fundamental that at least familyMinLines detected lines share, where the
// averaged spectrum shows a hint of them (evidence). Clearing every multiple
// blindly would cut a voice whose syllables were taken for lines.
func completeHarmonics(tm *tonalMap, fftSize, rate, lo, hi int, evidence func(f, b int) bool) {
	binHz := float64(rate) / float64(fftSize)
	for f, bins := range tm.frames {
		if len(bins) < familyMinLines {
			continue
		}
		f0, _, ok := familyFundamental(bins, binHz)
		if !ok {
			continue
		}
		have := map[int]bool{}
		for _, b := range bins {
			for d := -tonalNotchBins; d <= tonalNotchBins; d++ {
				have[b+d] = true
			}
		}
		for k := 1; ; k++ {
			b := int(math.Round(float64(k) * f0 / binHz))
			if b > hi {
				break
			}
			if b < lo || have[b] || !evidence(f, b) {
				continue
			}
			bins = append(bins, b)
		}
		sort.Ints(bins)
		tm.frames[f] = bins
	}
}

// familyFundamental finds the fundamental that the most lines are multiples
// of, refined by least squares. It returns the highest matched harmonic
// number too. A low fundamental matches many unrelated lines by chance, so
// the match count must beat that chance by a margin.
func familyFundamental(bins []int, binHz float64) (float64, int, bool) {
	match := func(f0 float64) (n, top int, num, den float64) {
		for _, c := range bins {
			fc := float64(c) * binHz
			m := math.Round(fc / f0)
			if m < 1 || m > familyMaxK || math.Abs(fc-m*f0) > familyTolBins*binHz {
				continue
			}
			n++
			top = max(top, int(m))
			num += fc * m
			den += m * m
		}
		return
	}
	bestF0, bestTop, bestN := 0.0, 0, 0
	for _, b := range bins {
		fb := float64(b) * binHz
		for k := 1; k <= familyMaxK; k++ {
			f0 := fb / float64(k)
			if f0 < familyMinF0 {
				break
			}
			if f0 > familyMaxF0 {
				continue
			}
			n, top, num, den := match(f0)
			chance := float64(len(bins)) * 2 * familyTolBins * binHz / f0
			if n < familyMinLines || float64(n) < chance+2 {
				continue
			}
			// Prefer more matches, then the higher fundamental (a
			// subharmonic of the true one matches the same lines).
			if n > bestN || (n == bestN && f0 > bestF0) {
				bestF0, bestTop, bestN = num/den, top, n
			}
		}
	}
	return bestF0, bestTop, bestN > 0
}

// mainsBins returns the fine bins of the mains comb (50 or 60 Hz, whichever
// is stronger) when the file-averaged spectrum avg shows at least
// mainsMinCount harmonics; nil otherwise.
func mainsBins(avg []float64, rate, fftSize, lo, hi int) []int {
	return mainsComb(avg, rate, fftSize, lo, hi).bins
}

// mainsResult is the grid comb mainsComb found: the nominal frequency (0 if
// none), how many harmonics reach mainsPresentDB, their mean prominence and
// the bins to clear.
// mainsScore is how far the strongest bin within the grid's drift of hz
// (harmonic m) rises over the quieter of its two flanks in avg, in dB, and
// that bin. A narrow line scores high; a broad hump (speech, music) lifts its
// flanks too and scores low.
func mainsScore(avg []float64, binHz float64, lo, hi int, hz float64, m int) (float64, int, bool) {
	c := int(math.Round(hz / binHz))
	dev := max(1, int(math.Ceil(float64(m)*mainsDevHz/binHz)))
	gap, width := dev+tonalNotchBins+1, 6
	if c-gap-width < lo || c+gap+width > hi {
		return 0, 0, false
	}
	peak, at := 0.0, c
	for b := c - dev; b <= c+dev; b++ {
		if avg[b] > peak {
			peak, at = avg[b], b
		}
	}
	var l, r float64
	for k := gap; k < gap+width; k++ {
		l += avg[c-k]
		r += avg[c+k]
	}
	floor := math.Min(l, r) / float64(width)
	if floor <= 0 || peak <= 0 {
		return 0, 0, false
	}
	return 20 * math.Log10(peak/floor), at, true
}

type mainsResult struct {
	grid   float64
	count  int
	meanDB float64
	bins   []int
}

func mainsComb(avg []float64, rate, fftSize, lo, hi int) mainsResult {
	if len(avg) != fftSize/2+1 {
		return mainsResult{}
	}
	binHz := float64(rate) / float64(fftSize)
	topHz := math.Min(float64(hi)*binHz, mainsMaxHz)
	score := func(hz float64, m int) (float64, int, bool) { return mainsScore(avg, binHz, lo, hi, hz, m) }
	var best mainsResult
	for _, grid := range []float64{50, 60} {
		var bins []int
		on, off := 0, 0
		var sum float64
		for m := 1; float64(m)*grid <= topHz; m++ {
			if db, at, ok := score(float64(m)*grid, m); ok {
				if db >= mainsPresentDB {
					on++
					sum += db
				}
				if db >= mainsWeakDB {
					bins = append(bins, at)
				}
			}
			// Control: the same test halfway between harmonics, where a
			// grid puts nothing.
			if db, _, ok := score((float64(m)+0.5)*grid, m); ok && db >= mainsPresentDB {
				off++
			}
		}
		if on >= mainsMinCount && on >= 2*off+2 && on > best.count {
			best = mainsResult{grid: grid, count: on, meanDB: sum / float64(on), bins: bins}
		}
	}
	return best
}
