package dsp

import (
	"math"
	"math/cmplx"
	"slices"
	"sort"
)

// Refilling a removed Doppler curve.
//
// Each cleared bin is refilled with the same bin of the recording at another
// moment, when no found source sounds there, never with synthetic noise. The
// refill then has the texture an analyst compares the curve with: speech that
// comes and goes within one window, room noise, steady sounds at that pitch.
// Noise at a fixed level relative to the frame stands out in the gaps between
// syllables and hides under them, so its right level depended on the scene
// and left a bump or a trough along the curve.
//
// The offset to the borrowed moment is kept per harmonic for as long as it
// stays clean. Content borrowed with one offset is a time-shifted copy of the
// recording and overlap-adds like the background it replaces; offsets that
// change from frame to frame would add incoherently and come out quieter, a
// trough along the curve.

const (
	// dopBorrowMaxSec bounds how far from a cleared frame the refill is taken.
	dopBorrowMaxSec = 15.0
	// dopBorrowLongSec is the reach for a slow pass, whose lines move a bin
	// or two in 15 s: within that reach almost nothing is clean, the refill
	// falls back to shifted bins and leaves a staircase of brighter and
	// darker blocks along the curve, and a trough on it. Reaching further is
	// only safe while the fit is right: a distant pass's neighbouring
	// harmonic sits on the bins being refilled some 100 s away, and a fit a
	// few bins off does not guard it (120 s let the analyst recover a
	// 180 s pass; 60 s did not, measured over three scenes).
	dopBorrowLongSec = 60.0
	// dopBorrowRunSec: a new offset is the nearest that stays clean this long
	// (or the longest-lasting one), so splices between offsets are few.
	dopBorrowRunSec = 2.0
	// dopPresentDB: beyond the analyst's reach of closest approach a found
	// pass counts as sounding in a frame when its harmonics stand this far
	// over the floor (passLevel). How long a source stays audible depends on
	// how loud it was (a car at 10 m is still well over the floor 20 dB
	// down), so it is measured, not assumed from the geometry.
	dopPresentDB = 6.0
	// dopPresentContrastDB: and this far over the bins between them
	// (passLevel).
	dopPresentContrastDB = 3.0
	// dopPresentSec is how far either side of a frame its presence is judged,
	// every dopPresentStep frames (soundingAround).
	dopPresentSec  = 1.0
	dopPresentStep = 4
	// The guard grows by a bin per dopSkirtDBPerBin of level above
	// dopSkirtFromDB, up to dopSkirtMaxBins: a Hann window's skirt falls
	// gradually, so a loud line still spills a few bins past its main lobe.
	dopSkirtFromDB   = 20.0
	dopSkirtDBPerBin = 6.0
	dopSkirtMaxBins  = 8
	// dopGapFillHz: a near pass whose harmonics sit at most this far apart
	// has the whole band along its curve refilled, gaps between harmonics
	// included. Its loud lines and broadband noise leave the gaps along the
	// curve emptier than elsewhere (a whitening analyst sees -0.07..-0.10
	// beside a car's harmonics before any removal), and clearing only the
	// lines left that shadow for the emptiest-curve fit to recover the car
	// (3 of 6 car scenes in strip, 1 in destroy; none with the gaps
	// filled). A 110 Hz propeller showed the same in an overlap scene.
	dopGapFillHz = 150.0
	// dopBorrowGuard is the margin, in bins, kept between a borrowed span
	// and any found line's predicted range.
	dopBorrowGuard = 3
	// dopShiftCap: a bin moved in by the shifted-bins fallback that stands
	// more than this many times over the floor where it lands is brought down
	// to the floor. Next to the curve can sit a tone no pass explains: an
	// appliance's 2048 Hz beep, moved 400 Hz up at full level, became a new
	// curve a third-party detector reported (33 dB) on a clip with no
	// vehicle. Clipped to the cap instead, a steady tone left a plateau over
	// the background along the curve. At 3x it also cut speech harmonics and
	// a distant aircraft's curve rose over TestDistantFlyoverRemoved's limit
	// (strip 1.09 dB, 0.93 without the cap; 0.95 at 10x).
	dopShiftCap = 10.0
)

type borrower struct {
	live              []dopGuess // the passes being removed, also avoided when borrowing
	fftSize, hop, off int
	rate, frames, nb  int
	binHz, win, dur   float64
	maxShift, run     int
	longShift         int
	orig              []float64 // src before removal, from sample copyFrom
	copyFrom          int
	window            []float64
	plan              *realPlan
	frame             []float64
	specScratch       []complex128
	levelCache        map[[2]int][2]float64
	magCache          map[int][]float64
	scratch           []float64
	specCache         map[int][]complex128
	shifts            map[[2]int]int // (pass, line) -> frame offset
	fshifts           map[[2]int]int // (pass, line) -> bin offset (fallback)
	hiBin             int
	pre               []complex128 // the current frame before refilling
	gapF0             []float64    // per pass: fundamental whose gaps are filled too, or 0
	hasF0             []bool       // per pass: its lines share a fundamental
	famF0             []float64    // per pass, strip only (familyBins); nil in destroy
	shared            map[[2]int][2]int
	aroundCache       map[[2]int]bool
}

// removePasses clears the curves of the passes live (found by findPasses) up
// to hiHz from src in place, refilling them from the recording itself. lowFamily
// turns on familyBins for the shifted-bins fallback; only strip uses it.
func removePasses(src []float64, rate int, hiHz float64, live []dopGuess, lowFamily bool) {
	fftSize, hop := dopGeometry(rate)
	if len(live) == 0 {
		return
	}
	b := &borrower{
		live:    live,
		fftSize: fftSize, hop: hop, off: frameOffset(fftSize, hop),
		rate: rate, frames: frameCount(len(src), fftSize, hop), nb: fftSize/2 + 1,
		binHz: float64(rate) / float64(fftSize), win: float64(fftSize) / float64(rate),
		dur:         float64(len(src)) / float64(rate),
		maxShift:    int(dopBorrowMaxSec * float64(rate) / float64(hop)),
		longShift:   int(dopBorrowLongSec * float64(rate) / float64(hop)),
		run:         int(math.Ceil(dopBorrowRunSec * float64(rate) / float64(hop))),
		window:      hann(fftSize),
		plan:        newRealPlan(fftSize),
		frame:       make([]float64, fftSize),
		specScratch: make([]complex128, fftSize),
		levelCache:  map[[2]int][2]float64{},
		magCache:    map[int][]float64{},
		scratch:     make([]float64, 0, 256),
		specCache:   map[int][]complex128{},
		shifts:      map[[2]int]int{},
		fshifts:     map[[2]int]int{},
		aroundCache: map[[2]int]bool{},
	}
	first, last := b.frames, -1
	for f := range b.frames {
		for _, p := range live {
			if b.reaching(p, b.at(f)) {
				first, last = min(first, f), max(last, f)
			}
		}
	}
	if last < 0 {
		return
	}
	// Borrowed frames are read from a copy: behind the current frame src is
	// already rewritten.
	reach := b.maxShift
	if slices.ContainsFunc(live, func(p dopGuess) bool { return p.long }) {
		reach = b.longShift
	}
	b.copyFrom = max(0, (first-reach)*hop-b.off)
	copyTo := min(len(src), (last+reach)*hop-b.off+fftSize)
	b.orig = append([]float64(nil), src[b.copyFrom:copyTo]...)
	b.hiBin = min(int(hiHz/b.binHz)+3, fftSize/2-2)
	b.pre = make([]complex128, fftSize)
	b.gapF0 = make([]float64, len(live))
	b.hasF0 = make([]bool, len(live))
	for i, p := range live {
		f0, ok := familyF0(p.lines)
		b.hasF0[i] = ok
		if ok && !p.long && f0 <= dopGapFillHz {
			b.gapF0[i] = f0
		}
	}
	if lowFamily {
		b.famF0 = make([]float64, len(live))
		for i, p := range live {
			if p.combF0 > 0 {
				b.famF0[i] = p.combF0
			} else if f0, ok := familyF0(p.lines); ok {
				b.famF0[i] = f0
			}
		}
	}
	b.shared = sharedLines(live, b.binHz)
	stftProcess(src, src, 0, 1, fftSize, hop, b.refill)
}

// lineJob is one refill: a line (or the lines sharing it) of one pass in one
// frame, as the spans of bins it clears. narrow, when set, is the lines alone
// within the wider gap-filling spans. A joined band (see group) has line -1
// and its per-harmonic jobs as parts.
type lineJob struct {
	key           [2]int // (pass, line)
	spans, narrow [][2]int
	parts         []lineJob
}

// refill clears and refills every live curve crossing frame f of spec.
func (b *borrower) refill(spec []complex128, f int) {
	t := b.at(f)
	jobs := b.jobs(spec, t)
	if len(jobs) == 0 {
		return
	}
	clear(b.specCache)
	copy(b.pre, spec)
	jobs, offsets := b.offsets(f, jobs)
	var cleared [][2]int
	for _, j := range jobs {
		cleared = append(cleared, j.spans...)
	}
	var preMags []float64
	var onFamily []bool
	for n, j := range jobs {
		s := offsets[n]
		if s == 0 && b.live[j.key[0]].denseComb() {
			// Neighbouring bins of a rotor's comb are its own other
			// harmonics: shifted in, they paste a copy of the comb onto
			// the curve (the matrix helicopter's fit rose to 0.78 against
			// 0.32 on the control). Without a clean moment it stays.
			continue
		}
		if s == 0 {
			if preMags == nil {
				preMags = binMags(b.pre, b.nb)
				if b.famF0 != nil {
					onFamily = b.familyBins(t)
				}
			}
			b.shiftBins(spec, j, cleared, preMags, onFamily)
			continue
		}
		other := b.spectrum(f + s)
		for _, sp := range j.spans {
			for k := sp[0]; k <= sp[1]; k++ {
				setBin(spec, k, other[k])
			}
		}
	}
}

// jobs lists the refills the live passes need in the frame at t; lines one
// pass repeats are merged into one job.
func (b *borrower) jobs(spec []complex128, t float64) []lineJob {
	var jobs []lineJob
	var mags []float64
	jobAt := map[[2]int]int{}
	for i, p := range b.live {
		if !b.removing(p, t) {
			continue
		}
		for li, hz := range p.lines {
			lo, hi := b.lineRange(p, hz, t)
			lo, hi = max(lo, 2), min(hi, b.hiBin)
			if lo > hi {
				continue
			}
			if mags == nil {
				mags = binMags(spec, b.nb)
			}
			bins := make([]int, 0, hi-lo+1)
			for k := lo; k <= hi; k++ {
				bins = append(bins, k)
			}
			spans, _ := lineSpans(mags, bins)
			j := lineJob{key: [2]int{i, li}, spans: spans}
			if f0 := b.gapF0[i]; f0 > 0 {
				c := hz * p.scale(t) / b.binHz
				h := f0 * p.scale(t) / b.binHz / 2
				glo, ghi := max(2, int(math.Floor(c-h))), min(b.hiBin, int(math.Ceil(c+h)))
				j.narrow = spans
				j.spans = [][2]int{{min(glo, spans[0][0]), max(ghi, spans[len(spans)-1][1])}}
			}
			if ck, ok := b.shared[j.key]; ok {
				if n, ok := jobAt[ck]; ok {
					jobs[n].spans = unionSpans(jobs[n].spans, j.spans)
					if jobs[n].narrow != nil && j.narrow != nil {
						jobs[n].narrow = unionSpans(jobs[n].narrow, j.narrow)
					} else {
						jobs[n].narrow = nil
					}
					continue
				}
				j.key = ck
			}
			jobAt[j.key] = len(jobs)
			jobs = append(jobs, j)
		}
	}
	return b.group(jobs)
}

// group joins the whole-band jobs of each pass into one, keeping them as
// parts for when no single moment is clean across all of them. Each
// harmonic's band borrowed from its own moment left a seam halfway between
// harmonics, where two unrelated moments met, and a curve fit at a
// fundamental a few percent off followed the seams to the true closest
// approach (overlap scene, auto: two of six seeds, at no more than the
// control's score). The joined band is one span from the lowest line to the
// highest: where a pass lists every third harmonic, the union alone
// alternated borrowed bins with original ones, all at the one moment's level,
// a peaked ripple the ground-reflection fit read as a curve (1.82 against
// 1.31 on the control). Falling back from the joined band straight to the
// lines alone left a steady line in the overlap scene. Strip keeps the bands
// apart: there only a car's harmonics from about the tenth up remain, and
// joined they put the emptiest-curve fit on its true curve at the control's
// level (two of six seeds).
func (b *borrower) group(jobs []lineJob) []lineJob {
	if b.famF0 != nil {
		return jobs
	}
	at := map[int]int{}
	out := jobs[:0:0]
	for _, j := range jobs {
		i := j.key[0]
		if j.narrow == nil || b.gapF0[i] == 0 {
			out = append(out, j)
			continue
		}
		n, ok := at[i]
		if !ok {
			at[i] = len(out)
			out = append(out, lineJob{key: [2]int{i, -1}, spans: j.spans, narrow: j.narrow, parts: []lineJob{j}})
			continue
		}
		out[n].spans = unionSpans(out[n].spans, j.spans)
		out[n].narrow = unionSpans(out[n].narrow, j.narrow)
		out[n].parts = append(out[n].parts, j)
	}
	for n := range out {
		j := &out[n]
		if len(j.parts) == 1 {
			*j = j.parts[0]
		} else if j.parts != nil {
			j.spans = [][2]int{{j.spans[0][0], j.spans[len(j.spans)-1][1]}}
		}
	}
	return out
}

// offsets picks, for each job, the frame offset of the clean moment it is
// refilled from (0: none within reach). A joined band with no moment splits
// into its parts; a part whose wider gap spans find none falls back to its
// lines alone. It returns the jobs as split.
func (b *borrower) offsets(f int, jobs []lineJob) ([]lineJob, []int) {
	offsets := make([]int, 0, len(jobs))
	// Parts of a split band take the moment an earlier part took wherever it
	// is clean for them too: each seam between two moments is one the
	// ground-reflection fit can follow to closest approach.
	splitEnd, sib := 0, 0
	for n := 0; n < len(jobs); n++ {
		j := &jobs[n]
		p := b.live[j.key[0]]
		li := j.key[1]
		if j.parts != nil {
			li = j.parts[0].key[1]
		}
		for {
			s, ok := b.shifts[j.key]
			if n < splitEnd && sib != 0 && j.narrow != nil && b.usable(f+sib, j.spans) {
				s = sib
				b.shifts[j.key] = s
			} else if !ok || s == 0 || !b.usable(f+s, j.spans) {
				s = b.pick(f, p, p.lines[li], j.spans, j.narrow != nil)
				b.shifts[j.key] = s
			}
			if s == 0 && j.parts != nil {
				splitEnd, sib = n+len(j.parts), 0
				jobs = slices.Replace(jobs, n, n+1, j.parts...)
				n--
				break
			}
			if n < splitEnd && sib == 0 && s != 0 && j.narrow != nil {
				sib = s
			}
			// The whole band rarely has a clean moment in a short clip,
			// and shifted bins cannot fill it either: fall back to the
			// lines alone.
			if s == 0 && j.narrow != nil {
				j.spans, j.narrow = j.narrow, nil
				continue
			}
			offsets = append(offsets, s)
			break
		}
	}
	return jobs, offsets
}

// shiftBins is the fallback when nothing clean is within reach (a short
// clip, or a slow pass whose line barely moves): it takes neighbouring bins
// of this frame instead, moved by the same offset for as long as it stays
// clear, for the same coherence reason.
func (b *borrower) shiftBins(spec []complex128, j lineJob, cleared [][2]int, preMags []float64, onFamily []bool) {
	for _, sp := range j.spans {
		d := b.fshifts[j.key]
		if d == 0 || !shiftClear(sp, d, cleared, b.nb) {
			d = shiftFor(sp, cleared, b.nb)
			b.fshifts[j.key] = d
		}
		for k := sp[0]; k <= sp[1]; k++ {
			v := b.pre[k+d]
			fl, m := robustFloor(preMags, k, b.scratch), cmplx.Abs(v)
			// With no clear shift (d == 0) the span keeps its own
			// bins. Bringing them to the floor instead drew a
			// level track along a slow distant pass that the
			// long-window fit recovered (TestDistantFlyoverRemoved
			// 60 s strip: 1.19 dB, 0.95 kept).
			if fl > 0 && m > fl && ((onFamily != nil && onFamily[k+d]) || m > dopShiftCap*fl) {
				v *= complex(fl/m, 0)
			}
			setBin(spec, k, v)
		}
	}
}

// familyBins marks, for the frame at t, the bins on the harmonics of a pass
// being removed there that lie below its lowest listed line: the search starts
// above the band's foot, so these were never listed. The shifted-bins fallback
// brings what it moves from them down to the floor. A car's 5th harmonic moved
// 176 Hz up onto its 9th, and its other low ones the same way, made a comb no
// longer harmonic that the curve fit took for a second, slower pass (strip car
// scene: 0.46 against 0.34 on the control). Only below: the floor is one
// level, and flooring what moved onto the listed harmonics too drew a level
// track along the pass's curve that a third-party detector reported at medium
// confidence. Strip only: in destroy, even below the lowest line, that track
// along a cleared harmonic was fitted to the real pass (high confidence;
// destroy's car scenes pass without the mask).
func (b *borrower) familyBins(t float64) []bool {
	on := make([]bool, b.nb)
	famF0 := b.famF0
	for i, p := range b.live {
		if famF0[i] <= 0 || !b.removing(p, t) {
			continue
		}
		low := p.lines[0]
		for _, l := range p.lines {
			low = min(low, l)
		}
		for k := 1; float64(k)*famF0[i] <= low-famF0[i]/2; k++ {
			lo, hi := b.lineRange(p, float64(k)*famF0[i], t)
			if lo > b.nb-2 {
				break
			}
			for x := max(1, lo-1); x <= min(b.nb-1, hi+1); x++ {
				on[x] = true
			}
		}
	}
	return on
}

// sharedLines maps each line that repeats an earlier one of the same pass to
// that line, so both are refilled as one job from one moment. A line repeats
// another when it lies within a bin or dupLineShare of it (at most a quarter
// of the family's fundamental) and its guess is alike (mergeOnce: closest
// approach within 1.5 s, speed within 30 %, same search) or the same. The
// search lists one harmonic twice (an overlap scene's car: 405.0 and 406.1
// Hz) or finds a pass twice (its propeller, lines 0.4-0.7 % apart), and two
// near-identical lines refilled separately borrow the same bins from
// different moments, switching frame to frame: the mix adds up quieter and
// the emptiest-curve fit found the propeller's true pass in that trough.
// A dense comb's lines all share its first line's job: their spans
// overlap. Each line keeps its own span, though: merging the guesses into the
// stronger one's curve missed a 12 s car's receding 10th harmonic that the
// two curves together cleared.
func sharedLines(live []dopGuess, binHz float64) map[[2]int][2]int {
	out := map[[2]int][2]int{}
	for i, p := range live {
		capHz := math.Inf(1)
		if f0, ok := familyF0(p.lines); ok {
			capHz = f0 / 4
		}
		for li, hz := range p.lines {
			if p.denseComb() && li > 0 {
				out[[2]int{i, li}] = canonLine(out, [2]int{i, 0})
				continue
			}
			near := math.Min(math.Max(binHz, dupLineShare*hz), capHz)
		find:
			for i0 := 0; i0 <= i; i0++ {
				q := live[i0]
				if i0 < i && (math.Abs(p.t0-q.t0) >= 1.5 || math.Abs(math.Log(p.beta/q.beta)) >= 0.3 || p.long != q.long || p.denseComb() != q.denseComb()) {
					continue
				}
				for l0, hz0 := range q.lines {
					if i0 == i && l0 >= li {
						break
					}
					if math.Abs(hz-hz0) < near {
						out[[2]int{i, li}] = canonLine(out, [2]int{i0, l0})
						break find
					}
				}
			}
		}
	}
	return out
}

const dupLineShare = 0.01

func canonLine(m map[[2]int][2]int, k [2]int) [2]int {
	if c, ok := m[k]; ok {
		return c
	}
	return k
}

// unionSpans merges two sorted span lists into one sorted list, joining
// spans that overlap or touch.
func unionSpans(a, b [][2]int) [][2]int {
	all := append(append([][2]int(nil), a...), b...)
	slices.SortFunc(all, func(x, y [2]int) int { return x[0] - y[0] })
	var out [][2]int
	for _, sp := range all {
		if n := len(out); n > 0 && sp[0] <= out[n-1][1]+1 {
			out[n-1][1] = max(out[n-1][1], sp[1])
			continue
		}
		out = append(out, sp)
	}
	return out
}

func setBin(spec []complex128, k int, v complex128) {
	spec[k] = v
	spec[len(spec)-k] = complex(real(v), -imag(v))
}

func (b *borrower) at(f int) float64 {
	return float64(f*b.hop-b.off+b.fftSize/2) / float64(b.rate)
}

// removing reports whether the frame at t is inside p's own removal window,
// where the search saw the source and every line is cleared.
func (b *borrower) removing(p dopGuess, t float64) bool {
	return math.Abs(t-p.t0) <= p.halfSpan()+dopRemoveMarginSec
}

// reaching reports whether the frame at t is within as far either side of
// closest approach as an analyst fitting the curve looks (dopHalfSpan). The
// source is taken as sounding there when choosing what to borrow: any of its
// energy carried into a cleared span lands exactly on the removed curve,
// since the span is the curve. Clearing out that far as well was measured
// and rejected: in a 12 s clip it leaves no clean background to refill from.
func (b *borrower) reaching(p dopGuess, t float64) bool {
	return math.Abs(t-p.t0) <= math.Max(p.halfSpan(), dopHalfSpan)+dopRemoveMarginSec
}

// lineRange is the bin range a line sweeps through during the frame at t,
// widened by the main lobe.
func (b *borrower) lineRange(p dopGuess, hz, t float64) (int, int) {
	x, y := p.scale(t-b.win/2), p.scale(t+b.win/2)
	return int(math.Floor(hz*math.Min(x, y)/b.binHz)) - tonalNotchBins,
		int(math.Ceil(hz*math.Max(x, y)/b.binHz)) + tonalNotchBins
}

// passLevel is how far pass i's harmonics stand over the floor in the
// original frame g, in dB: the median over its lines of the peak in each
// line's predicted bins against that frame's floor. The median over every
// harmonic is what decides, never the bins about to be borrowed: rejecting a
// moment because those bins are loud (a syllable there) would draw the refill
// from quiet moments only and leave the curve emptier than its surroundings,
// a trough the emptiest-curve fit finds exactly.
//
// contrast is the median over lines of that peak against the peaks halfway
// to the neighbouring lines (+Inf when the lines are too close for that). A
// voice's harmonics land in both alike; a source still sounding stands over
// its gaps. Voiced speech put the lines 6 dB over the floor on its own, the
// voiced moments counted as the pass sounding, and the refill came from the
// pauses: a propeller's receding curve 1-3 dB under the control and the
// emptiest-curve fit on its true pass (0.24 against 0.30). Cached.
func (b *borrower) passLevel(i, g int) (level, contrast float64) {
	key := [2]int{i, g}
	if v, ok := b.levelCache[key]; ok {
		return v[0], v[1]
	}
	p := b.live[i]
	m := b.mags(g)
	t := b.at(g)
	peakDB := func(lo, hi int) (float64, bool) {
		lo, hi = max(lo, 1), min(hi, len(m)-2)
		if lo > hi {
			return 0, false
		}
		peak, at := 0.0, lo
		for k := lo; k <= hi; k++ {
			if m[k] > peak {
				peak, at = m[k], k
			}
		}
		fl := robustFloor(m, at, b.scratch)
		if fl <= 0 || peak <= 0 {
			return 0, false
		}
		return 20 * math.Log10(peak/fl), true
	}
	dbs := make([]float64, 0, len(p.lines))
	cs := make([]float64, 0, len(p.lines))
	for li, hz := range p.lines {
		lo, hi := b.lineRange(p, hz, t)
		on, ok := peakDB(lo, hi)
		if !ok {
			continue
		}
		dbs = append(dbs, on)
		near := math.Inf(1)
		for lj, o := range p.lines {
			if lj != li && o != hz {
				near = math.Min(near, math.Abs(o-hz))
			}
		}
		sh := int(math.Round(0.5 * near * p.scale(t) / b.binHz))
		if math.IsInf(near, 1) || sh < hi-lo+1 {
			continue
		}
		var off float64
		var n int
		for _, d := range []int{-sh, sh} {
			if v, ok := peakDB(lo+d, hi+d); ok {
				off += v
				n++
			}
		}
		if n > 0 {
			cs = append(cs, on-off/float64(n))
		}
	}
	level, contrast = math.Inf(-1), math.Inf(1)
	if len(dbs) > 0 {
		sort.Float64s(dbs)
		level = dbs[len(dbs)/2]
	}
	if len(cs) > 0 {
		sort.Float64s(cs)
		contrast = cs[len(cs)/2]
	}
	if len(b.levelCache) > 64*b.maxShift {
		clear(b.levelCache)
	}
	b.levelCache[key] = [2]float64{level, contrast}
	return level, contrast
}

// soundingAround reports whether pass i stands out (dopPresentDB over the
// floor and dopPresentContrastDB over its gaps) in at least half the frames
// within dopPresentSec of g. Judged frame by frame, a faint source flickered
// in and out with the noise in its bins, and the frames where it read absent
// were those where its bins happened to be quiet: refills drawn from them came
// out up to 10 dB under the control (a propeller crossing a distant car's
// harmonic). Only an engine family is judged this way; a dense comb, a slow
// pass and a few lines with no fundamental are judged frame by frame. A
// helicopter's comb, and the stray lines the search found on its harmonics,
// taken as sounding through most of the scene left it no clean moment, and
// its comb stayed (strip curve fit 0.52 against 0.28). Cached.
func (b *borrower) soundingAround(i, g int) bool {
	if p := b.live[i]; p.denseComb() || p.long || !b.hasF0[i] {
		level, contrast := b.passLevel(i, g)
		return level >= dopPresentDB && contrast >= dopPresentContrastDB
	}
	key := [2]int{i, g}
	if v, ok := b.aroundCache[key]; ok {
		return v
	}
	w := int(dopPresentSec * float64(b.rate) / float64(b.hop))
	n, yes := 0, 0
	for h := max(0, g-w); h <= min(b.frames-1, g+w); h += dopPresentStep {
		n++
		if level, contrast := b.passLevel(i, h); level >= dopPresentDB && contrast >= dopPresentContrastDB {
			yes++
		}
	}
	v := n > 0 && 2*yes >= n
	if len(b.aroundCache) > 64*b.maxShift {
		clear(b.aroundCache)
	}
	b.aroundCache[key] = v
	return v
}

// guardAt is the margin, in bins, kept around pass i's predicted lines in
// frame g, or -1 when the pass is not sounding there. Within the analyst's
// reach of closest approach the source is always taken as sounding; beyond,
// when soundingAround. A louder line's window skirt reaches further, so the
// margin grows with the pass's level.
func (b *borrower) guardAt(i, g int) int {
	p := b.live[i]
	if !b.reaching(p, b.at(g)) && !b.soundingAround(i, g) {
		return -1
	}
	level, _ := b.passLevel(i, g)
	extra := 0
	if level > dopSkirtFromDB {
		extra = min(dopSkirtMaxBins, int((level-dopSkirtFromDB)/dopSkirtDBPerBin))
	}
	return dopBorrowGuard + extra
}

// mags is the original frame g's magnitude spectrum, cached.
func (b *borrower) mags(g int) []float64 {
	if m, ok := b.magCache[g]; ok {
		return m
	}
	b.load(g)
	b.plan.forward(b.frame, b.specScratch)
	m := binMags(b.specScratch, b.nb)
	if len(b.magCache) > 4*b.maxShift {
		clear(b.magCache)
	}
	b.magCache[g] = m
	return m
}

// free reports whether frame g lies in the copy and the clip, and no found
// pass's lines that sound there come within the guard of [lo, hi].
func (b *borrower) free(g, lo, hi int) bool {
	t := b.at(g)
	if g < 0 || g >= b.frames || t-b.win/2 < 0 || t+b.win/2 > b.dur {
		return false
	}
	if s := g*b.hop - b.off; s < b.copyFrom || s+b.fftSize > b.copyFrom+len(b.orig) {
		return false
	}
	for i, p := range b.live {
		guard := -1
		for _, hz := range p.lines {
			x, y := b.lineRange(p, hz, t)
			if x-dopBorrowGuard-dopSkirtMaxBins > hi || y+dopBorrowGuard+dopSkirtMaxBins < lo {
				continue
			}
			if guard < 0 {
				if guard = b.guardAt(i, g); guard < 0 {
					break
				}
			}
			if x-guard <= hi && y+guard >= lo {
				return false
			}
		}
	}
	return true
}

// usable is free for every span.
func (b *borrower) usable(g int, spans [][2]int) bool {
	for _, sp := range spans {
		if !b.free(g, sp[0], sp[1]) {
			return false
		}
	}
	return true
}

// pick chooses the offset for line hz of p from frame f: the nearest that
// stays clean for b.run frames as the line moves on, or else the one that
// stays clean longest. It returns 0 when none is usable now, and with full
// when none stays clean for half of b.run frames: a whole-band refill then
// falls back to the lines alone. Requiring all of b.run sent a third of a
// car's refills there next to a propeller's receding tail, and the gaps left
// between its harmonics read as a trough on its true curve (0.24 against
// 0.32 on the control; 0.28-0.29 at half). When the only clean audio within reach ends just
// past a pass's edge (a 60 s clip with a propeller and a car), the
// longest-lasting offset lasts a frame, is picked again every frame and
// points at the same few frames: their content is frozen across the curve
// and the changing offsets add up quieter. The overlap scene's emptiest-curve
// fit found that band (destroy-warp car 0.06 against 0.16 on the control,
// 0.11 with this fallback and sharedLines).
func (b *borrower) pick(f int, p dopGuess, hz float64, spans [][2]int, full bool) int {
	lo, hi := spans[0][0], spans[len(spans)-1][1]
	// Spans widen the predicted range by the line's skirt; later frames are
	// predicted with the same widening.
	plo, phi := b.lineRange(p, hz, b.at(f))
	padLo, padHi := max(0, plo-lo), max(0, hi-phi)
	lasts := func(d int) int {
		n := 0
		for j := 0; j < b.run; j++ {
			x, y := b.lineRange(p, hz, b.at(f+j))
			if !b.free(f+j+d, x-padLo, y+padHi) {
				break
			}
			n++
		}
		return n
	}
	reach := b.maxShift
	if p.long {
		reach = b.longShift
	}
	best, bestRun := 0, 0
	for m := 1; m <= reach; m++ {
		for _, d := range []int{m, -m} {
			n := lasts(d)
			if n <= bestRun || !b.usable(f+d, spans) {
				continue
			}
			best, bestRun = d, n
			if n == b.run {
				return d
			}
		}
	}
	if full && bestRun < b.run/2 {
		return 0
	}
	return best
}

// spectrum is the original frame g's spectrum, cached for the current frame.
func (b *borrower) spectrum(g int) []complex128 {
	if s, ok := b.specCache[g]; ok {
		return s
	}
	b.load(g)
	s := make([]complex128, b.fftSize)
	b.plan.forward(b.frame, s)
	b.specCache[g] = s
	return s
}

// load fills b.frame with the original frame g, windowed, zero-padded
// outside the copy as the STFT pads outside the clip.
func (b *borrower) load(g int) {
	start := g*b.hop - b.off - b.copyFrom
	for i := range b.frame {
		var v float64
		if j := start + i; j >= 0 && j < len(b.orig) {
			v = b.orig[j]
		}
		b.frame[i] = v * b.window[i]
	}
}

// shiftFor returns the nearest offset, in multiples of 4 bins, at which the
// span lands clear of every span being cleared (0 if none). With the hop a
// quarter of the window, content moved by a multiple of 4 bins advances its
// phase from frame to frame as the bins it replaces would, so it still
// overlap-adds as one continuous signal.
func shiftFor(sp [2]int, cleared [][2]int, nb int) int {
	for m := 1; m < 64; m++ {
		for _, d := range []int{4 * m, -4 * m} {
			if shiftClear(sp, d, cleared, nb) {
				return d
			}
		}
	}
	return 0
}

// shiftClear reports whether the span moved by d bins stays in range and
// clear of every span being cleared.
func shiftClear(sp [2]int, d int, cleared [][2]int, nb int) bool {
	lo, hi := sp[0]+d, sp[1]+d
	if lo < 1 || hi > nb-2 {
		return false
	}
	for _, o := range cleared {
		if o[0]-dopBorrowGuard <= hi && o[1]+dopBorrowGuard >= lo {
			return false
		}
	}
	return true
}
