package dsp

import (
	"math"
	"math/cmplx"
	"sort"
)

// Tonal-line removal.
//
// A Doppler locator needs narrow spectral lines that persist for seconds
// (propeller, rotor, turbine and mains-hum harmonics). Speech does not hold a
// harmonic still for a second. So lines are found by tracking spectral peaks
// frame to frame, and every peak on a track that lasts long enough is replaced
// with noise at the surrounding floor level. Harmonics can sit anywhere, so
// this runs over the whole analysed range, not just the low band.
//
// Detection is statistical: a line whose per-bin level never rises about 8 dB
// above the local floor in a given frame is not detected by one pass. The
// fine-resolution pass (fine.go) runs the same tracker with a window about
// eight times longer, where a faint steady line stands much higher.

const (
	tonalNotchBins  = 2    // bins cleared either side of a line (Hann main lobe)
	tonalAbsFloor   = 2e-3 // ignore peaks below this magnitude at 2048 points (int16 noise)
	tonalDefaultSec = 1.0
	// tonalFillGain sets refill noise so a removed steady line leaves neither
	// a bump nor a dip in a long-window average.
	tonalFillGain = 0.8
)

// trackRules tune the peak tracker for one STFT resolution.
type trackRules struct {
	peakRatio float64 // peak must exceed this multiple of the local floor
	driftBins int     // max bins a line may move between frames
	maxMiss   int     // frames a line may vanish and still be one line
	// maxGapSec, when longer than maxMiss frames, lets a line vanish for that
	// long (masked by a gust, or a pulsing source) and stay one line.
	maxGapSec float64
	// minDensity is the share of a bridged track's frames that must hold the
	// line, so bridging cannot chain recurring short events (the top of each
	// swing of a vibrato) into one long line.
	minDensity float64
	// coherent requires most of a track's peaks to advance in phase from the
	// previous frame as a steady sinusoid at that bin would. A real line does;
	// the ripple peaks inside a gliding voice or broadband noise land at
	// random phases. It is judged per track, not per peak, because a line
	// that switches on or off mid-window shifts its phase in that frame.
	coherent bool
}

const (
	// coherentBins is how far (in bins) the phase-derived frequency of a peak
	// may sit from the bin centre and still count as a steady sinusoid.
	coherentBins = 0.6
	// coherentShare is the share of a track's peaks that must be coherent.
	coherentShare = 0.5
)

// shortRules suit the main 2048-point pass. Speech harmonics glide by about a
// bin per frame here and syllables are short, so gaps are not bridged.
var shortRules = trackRules{peakRatio: 2.5, driftBins: 2, maxMiss: 2}

// fineRules suit the ~0.35 s pass. Bins are narrow, so a steady line moves
// at most a bin a frame while a gliding voice smears across many; gaps up to
// 0.3 s are bridged so a line that drops out every half second is still
// long enough to be removed.
var fineRules = trackRules{peakRatio: 3, driftBins: 1, maxMiss: 2, maxGapSec: 0.3, minDensity: 0.9, coherent: true}

// tonalMap lists, per STFT frame, the bin indexes belonging to long lines.
type tonalMap struct {
	frames map[int][]int
	// avg is the per-bin magnitude averaged over every analysed frame, kept
	// so callers that need the long-term spectrum skip another pass.
	avg []float64
}

func (m *tonalMap) bins(frame int) []int {
	if m == nil {
		return nil
	}
	return m.frames[frame]
}

type trackPoint struct {
	frame, bin int
	mag        float64
	coherent   bool // the phase advanced like a steady sinusoid's
}

type track struct {
	pts      []trackPoint
	lastBin  int
	lastSeen int
}

// floorAround returns the mean magnitude on the quieter side of bin b,
// skipping the bins nearest to b (the line's own main lobe and skirts).
func floorAround(pre []float64, b, nbins int) float64 {
	const gap, span = 4, 6
	side := func(lo, hi int) (float64, bool) {
		if lo < 1 {
			lo = 1
		}
		if hi > nbins-1 {
			hi = nbins - 1
		}
		if hi < lo {
			return 0, false
		}
		return (pre[hi+1] - pre[lo]) / float64(hi-lo+1), true
	}
	l, lok := side(b-gap-span, b-gap)
	r, rok := side(b+gap, b+gap+span)
	switch {
	case lok && rok:
		return math.Min(l, r)
	case lok:
		return l
	case rok:
		return r
	}
	return 0
}

// prefixMags fills pre[i+1] = sum of mags[0..i].
func prefixMags(pre []float64, spec []complex128, nbins int) {
	pre[0] = 0
	for i := 0; i < nbins; i++ {
		pre[i+1] = pre[i] + math.Hypot(real(spec[i]), imag(spec[i]))
	}
}

// detectTonal tracks spectral peaks in [loBin, hiBin] and returns those that
// belong to lines lasting at least minSeconds.
func detectTonal(mono []float64, rate, fftSize, hop int, loBin, hiBin int, minSeconds float64, rules trackRules) *tonalMap {
	return detectTonalObserve(mono, rate, fftSize, hop, loBin, hiBin, minSeconds, rules, nil)
}

// detectTonalObserve is detectTonal that also hands every analysed frame to
// observe, so other per-frame statistics need no second transform.
func detectTonalObserve(mono []float64, rate, fftSize, hop int, loBin, hiBin int, minSeconds float64, rules trackRules, observe func(f int, spec []complex128)) *tonalMap {
	fftSize, hop = stftGeometry(fftSize, hop)
	nbins := fftSize/2 + 1
	if loBin < 2 {
		loBin = 2
	}
	if hiBin > nbins-3 {
		hiBin = nbins - 3
	}
	if minSeconds <= 0 {
		minSeconds = tonalDefaultSec
	}
	minFrames := int(math.Ceil(minSeconds * float64(rate) / float64(hop)))
	maxMiss := max(rules.maxMiss, int(math.Ceil(rules.maxGapSec*float64(rate)/float64(hop))))
	// Noise magnitude grows with the square root of the window length.
	absFloor := tonalAbsFloor * math.Sqrt(float64(fftSize)/2048)
	out := &tonalMap{frames: map[int][]int{}}
	totalFrames := frameCount(len(mono), fftSize, hop)
	if hiBin <= loBin || totalFrames < minFrames {
		return out
	}

	pre := make([]float64, nbins+1)
	mags := make([]float64, nbins)
	sum := make([]float64, nbins)
	var prev []complex128
	if rules.coherent {
		prev = make([]complex128, nbins)
	}
	advance := 2 * math.Pi * float64(hop) / float64(fftSize) // expected phase step per bin index
	var active []*track
	accept := func(pts []trackPoint) {
		span := pts[len(pts)-1].frame - pts[0].frame + 1
		if span < minFrames || float64(len(pts)) < rules.minDensity*float64(span) {
			return
		}
		if rules.coherent {
			n := 0
			for _, p := range pts {
				if p.coherent {
					n++
				}
			}
			if float64(n) < coherentShare*float64(len(pts)) {
				return
			}
		}
		for _, p := range pts {
			out.frames[p.frame] = append(out.frames[p.frame], p.bin)
		}
		// The frames on either side still hold part of the line (it fades
		// in and out under the window, and edge frames are mostly padding),
		// too weak there to be picked as a peak but not too weak to hear.
		first, last := pts[0], pts[len(pts)-1]
		if first.frame > 0 {
			out.frames[first.frame-1] = append(out.frames[first.frame-1], first.bin)
		}
		if last.frame+1 < totalFrames {
			out.frames[last.frame+1] = append(out.frames[last.frame+1], last.bin)
		}
	}
	flag := func(t *track) {
		for _, run := range splitAtDips(t.pts) {
			accept(run)
		}
	}

	stftAnalyze(mono, fftSize, hop, func(f int, spec []complex128) {
		if observe != nil {
			observe(f, spec)
		}
		prefixMags(pre, spec, nbins)
		for i := 0; i < nbins; i++ {
			mags[i] = pre[i+1] - pre[i]
			sum[i] += mags[i]
		}
		var peaks []int
		var coh []bool
		for b := loBin; b <= hiBin; b++ {
			m := mags[b]
			if m < absFloor || m < mags[b-1] || m <= mags[b+1] {
				continue
			}
			if fl := floorAround(pre, b, nbins); m < rules.peakRatio*fl {
				continue
			}
			c := true
			if rules.coherent && f > 0 {
				d := math.Remainder(cmplx.Phase(spec[b])-cmplx.Phase(prev[b])-advance*float64(b), 2*math.Pi)
				c = math.Abs(d)/advance <= coherentBins
			}
			peaks = append(peaks, b)
			coh = append(coh, c)
		}
		if rules.coherent {
			copy(prev, spec[:nbins])
		}
		used := make([]bool, len(peaks))
		kept := active[:0]
		for _, t := range active {
			// After a gap the line may have moved further, but only a little:
			// a wide allowance would let a track jump to an unrelated peak.
			allow := rules.driftBins + min(f-t.lastSeen-1, rules.driftBins)
			best, bd := -1, allow+1
			// peaks is ascending, so only the few around lastBin can match.
			for i := sort.SearchInts(peaks, t.lastBin-allow); i < len(peaks) && peaks[i] <= t.lastBin+allow; i++ {
				if used[i] {
					continue
				}
				d := peaks[i] - t.lastBin
				if d < 0 {
					d = -d
				}
				if d < bd {
					best, bd = i, d
				}
			}
			if best >= 0 {
				used[best] = true
				t.pts = append(t.pts, trackPoint{f, peaks[best], mags[peaks[best]], coh[best]})
				t.lastBin, t.lastSeen = peaks[best], f
				kept = append(kept, t)
			} else if f-t.lastSeen <= maxMiss {
				kept = append(kept, t)
			} else {
				flag(t)
			}
		}
		active = kept
		for i, p := range peaks {
			if !used[i] {
				active = append(active, &track{pts: []trackPoint{{f, p, mags[p], coh[i]}}, lastBin: p, lastSeen: f})
			}
		}
	})
	for _, t := range active {
		flag(t)
	}
	for i := range sum {
		sum[i] /= float64(totalFrames)
	}
	out.avg = sum
	for f, bs := range out.frames {
		sort.Ints(bs)
		out.frames[f] = bs
	}
	return out
}

// splitAtDips cuts a track wherever its level falls below dipRatio of the
// track's median. Engines and rotors change loudness over seconds; a voice
// falls almost silent between syllables, and a track that chains syllables
// at similar pitches is speech, not a line.
func splitAtDips(pts []trackPoint) [][]trackPoint {
	const dipRatio = 0.15 // about -16 dB
	m := make([]float64, len(pts))
	for i, p := range pts {
		m[i] = p.mag
	}
	sort.Float64s(m)
	cut := dipRatio * m[len(m)/2]
	var runs [][]trackPoint
	start := 0
	for i, p := range pts {
		if p.mag < cut {
			if i > start {
				runs = append(runs, pts[start:i])
			}
			start = i + 1
		}
	}
	if start < len(pts) {
		runs = append(runs, pts[start:])
	}
	return runs
}

// robustFloor estimates the noise floor around bin b from the quieter part of
// a wide neighbourhood (excluding the line's own main lobe). A low percentile
// is used because window skirts and neighbouring lines only inflate the upper
// values; 1.65 converts the 25th percentile of Rayleigh noise to its mean.
func robustFloor(mags []float64, b int, scratch []float64) float64 {
	const reach, near = 96, 3
	vals := scratch[:0]
	for k := b - reach; k <= b+reach; k++ {
		if k < 1 || k >= len(mags)-1 || (k >= b-near && k <= b+near) {
			continue
		}
		vals = append(vals, mags[k])
	}
	if len(vals) == 0 {
		return 0
	}
	return nthSmallest(vals, len(vals)/4) * 1.65
}

// nthSmallest returns the k-th smallest value of v (0-based), reordering v.
func nthSmallest(v []float64, k int) float64 {
	lo, hi := 0, len(v)-1
	for lo < hi {
		p := v[(lo+hi)/2]
		i, j := lo, hi
		for i <= j {
			for v[i] < p {
				i++
			}
			for v[j] > p {
				j--
			}
			if i <= j {
				v[i], v[j] = v[j], v[i]
				i++
				j--
			}
		}
		switch {
		case k <= j:
			hi = j
		case k >= i:
			lo = i
		default:
			return v[k]
		}
	}
	return v[k]
}

// lineSpans widens each flagged bin outward while the magnitude is still well
// above the local floor, so a loud line's window skirts are cleared too, not
// just its main lobe. A Hann skirt falls steadily away from the line, so
// widening stops where the spectrum rises again: that is other content (a
// voice under the line), not skirt. mags holds the frame's bin magnitudes.
func lineSpans(mags []float64, bins []int) ([][2]int, []float64) {
	const widen = 1.5 // keep extending while above widen × floor
	const rise = 1.25 // ...and not rising by more than this going outward
	const maxReach = 32
	nbins := len(mags)
	scratch := make([]float64, 0, 200)
	var spans [][2]int
	var floors []float64
	for _, b := range bins {
		fl := robustFloor(mags, b, scratch)
		lo, hi := b-tonalNotchBins, b+tonalNotchBins
		for lo > 1 && b-lo < maxReach && mags[lo-1] > widen*fl && mags[lo-1] <= rise*mags[lo] {
			lo--
		}
		for hi < nbins-2 && hi-b < maxReach && mags[hi+1] > widen*fl && mags[hi+1] <= rise*mags[hi] {
			hi++
		}
		if lo < 1 {
			lo = 1
		}
		if hi > nbins-2 {
			hi = nbins - 2
		}
		if n := len(spans); n > 0 && lo <= spans[n-1][1]+1 {
			if hi > spans[n-1][1] {
				spans[n-1][1] = hi
			}
			floors[n-1] = math.Max(floors[n-1], fl)
			continue
		}
		spans = append(spans, [2]int{lo, hi})
		floors = append(floors, fl)
	}
	return spans, floors
}

func binMags(spec []complex128, nbins int) []float64 {
	m := make([]float64, nbins)
	for i := range m {
		m[i] = math.Hypot(real(spec[i]), imag(spec[i]))
	}
	return m
}

// fillTonal replaces every flagged line in spec with noise at the local floor.
// Magnitudes are read from a snapshot so neighbouring lines do not feed each
// other's floor estimate.
//
// Random-phase fill in overlapping frames adds incoherently on overlap-add,
// while the noise it replaces added coherently, so the fill would come out
// fftSize/hop times weaker in power (6 dB at 75 % overlap): a dip an analyst
// could read as "a line was removed here". The fill is scaled to match.
func fillTonal(spec []complex128, bins []int, hop int, rng source) {
	fillTonalGain(spec, bins, hop, rng, tonalFillGain)
}

// fillTonalGain is fillTonal with the refill level (relative to the local
// floor, before the overlap-add correction) given.
func fillTonalGain(spec []complex128, bins []int, hop int, rng source, gain float64) {
	if len(bins) == 0 {
		return
	}
	ola := math.Sqrt(float64(len(spec)) / float64(hop))
	spans, floors := lineSpans(binMags(spec, len(spec)/2+1), bins)
	for i, sp := range spans {
		for k := sp[0]; k <= sp[1]; k++ {
			v := complex(floors[i]*ola*rng.rayleigh()*gain, 0) * rng.phasor()
			spec[k] = v
			spec[len(spec)-k] = complex(real(v), -imag(v))
		}
	}
}
