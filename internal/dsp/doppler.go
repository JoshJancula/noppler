package dsp

import (
	"math"
	"slices"
	"sort"
)

// Doppler pass removal.
//
// A source going past the microphone scales every frequency it emits by the
// same factor at each instant, s = 1 / (1 + beta*u/r), with beta = v/c, u the
// distance along the track from closest approach and r the range (both at the
// moment of emission). A guess is (beta, d/v, t0). An analyst exploits this with a matched
// filter: guess (beta, d/v, t0), follow the predicted curves, and add up the
// evidence. Lines that never stand out in any one frame still add up, so the
// line trackers in tonal.go and fine.go cannot see them, but the analyst can.
//
// This pass runs the same search on the defence's side. On a log-frequency
// axis the scaling is a shift, so for each guess the spectrogram is shifted
// back and averaged over the event: under the right guess every harmonic of
// the source collapses onto one steady line, whatever its frequency. Guesses
// that stand far above the rest of the search are taken as real sources, and
// their curves are cleared with noise at the local floor.

const (
	dopLogStep   = 0.0025 // log-frequency resolution (0.25 %)
	dopWindowSec = 0.3
	dopHalfSpan  = 6.0 // seconds either side of t0 an analyst would examine
	dopMaxPass   = 3   // sources removed per channel
	// dopDetectZ is how far (in robust standard deviations of all guesses'
	// scores) a guess with two confirmed lines must stand out to count as a
	// source; dopMinZ applies with three lines, dopManyZ with four or more,
	// dopSingleZ with one.
	dopDetectZ = 10.5
	dopMinZ    = 8.5
	dopManyZ   = 8.0
	// dopLineZ is how far a line in the realigned average must rise over the
	// average's own spread to be cleared.
	dopLineZ = 4.0
	dopTopK  = 3 // lines that make up a guess's score
	// A line counts as confirmed when it stands dopSideZ spreads out on both
	// sides of closest approach.
	dopSideZ = 3.0
	// dopSideShare of the window must lie inside the clip on each side.
	dopSideShare = 0.5
	dopSingleZ   = 10.0
	// dopFamilyZ is the hint (in spreads of the realigned average) a missing
	// family member needs to be cleared with the pass.
	dopFamilyZ = 2.5
	// dopCloseShare: guesses within this share of the best qualifying z
	// compete on how many harmonics they explain.
	dopCloseShare = 0.75
	// explore searches dopExploreSec either side of a found pass and refines
	// its dopExploreRefine best guesses.
	dopExploreSec    = 2.0
	dopExploreRefine = 30
	// Comb refinement: harmonics scored, guesses refined, and the margin by
	// which a comb guess must beat the found one.
	dopCombHarmonics = 12
	dopCombRefine    = 10
	dopCombWin       = 1.3
	dopCombMinF0     = 12.0
	// dopDenseCombHz: below this fundamental, per-frame removal spans of
	// neighbouring harmonics (about +-3 bins of ~2.8 Hz, plus the sweep within
	// a window) merge.
	dopDenseCombHz = 25.0
	dopCombMaxF0   = 500.0
	// dopRemoveMarginSec extends curve removal past the searched window.
	dopRemoveMarginSec = 1.0
	// dopMinBeta (about 5 m/s) keeps the search to sources that move enough
	// to bend their lines; slower ones are steady lines for fine.go.
	dopMinBeta = 0.015
	// dopMaxTau bounds d/v: a pass slower than this bends its lines over more
	// than a minute and is a steady line for fine.go.
	dopMaxTau = 15.0
	// dopMinSwing is the least bend a guess must put in its lines across its
	// window (6 %; a car at 40 km/h passing at 10 m bends about 6.5 %).
	// Flatter "passes" fit voices that drift slowly and steady lines that
	// fine.go already handles.
	dopMinSwing = 0.06
	// dopDestroyTopHz bounds destroy's search: engine harmonics an analyst
	// can follow sit below it.
	dopDestroyTopHz = 5000.0
	// dopSearchLowHz is where strip's rotor search starts (rotorPasses): a
	// helicopter's comb (17 Hz) stands out below the kept band; from 40 Hz
	// the search fits it (seed 1: 36 m/s, comb 17.0 Hz, true 35 and 17).
	dopSearchLowHz = 40.0
	// dopDestroyLowHz is where destroy's search starts (strip's band edge).
	// Destroy replaces the rotor's band anyway, and from 40 Hz its search
	// took a voice for passes: natural speech kept 0.86 of its level above
	// the band, against 1.00 from 300 Hz.
	dopDestroyLowHz = 300.0
	// dopRefine is how many of the best coarse guesses are refined.
	dopRefine = 50
	// dopShortlist coarse guesses are rescored at full resolution.
	dopShortlist = 3000
	// The coarse search pools dopCoarse log bins and steps t0 by at least
	// dopCoarseStepSec; dopCalib guesses measure the search's noise.
	dopCoarse        = 4
	dopCoarseStepSec = 0.25
	dopCalib         = 1500
	// dopMinCalib distant guesses are needed for a guess's own noise
	// estimate; with fewer, every calibration guess is used.
	dopMinCalib = 200
)

// The slow search looks for distant flyovers: an aircraft a few kilometres
// off bends its pitch over a minute or more, a few dB over the floor in a
// window of a second or two, and an analyst who integrates that long can fit
// it (dopplertrack does). The fast grid cannot: its window is too short to
// lift the line and its guesses end within dopMaxTau and dopHalfSpan.
const (
	slowWindowSec = 1.4
	slowHalfSpan  = 90.0
	slowMaxTau    = 150.0
	// A clip usually holds only part of a slow pass, so each side of closest
	// approach needs only slowSideSec of it to be judged.
	slowSideSec    = 5.0
	slowExploreSec = 8.0
)

// The slow search's d/v values start where the fast search's have thinned
// out; it is held to them, or it refines onto near passes the fast search
// already handles.
var slowTaus = []float64{4, 6.5, 10, 16, 25, 40, 65, 100}

var (
	// Finer at the top: at jet speeds a few percent of beta moves every line
	// by about a percent, more than refinement can bridge.
	dopBetas = []float64{0.015, 0.022, 0.032, 0.045, 0.064, 0.09, 0.13, 0.18, 0.22, 0.26, 0.3, 0.35, 0.4}
	dopTaus  = []float64{0.25, 0.4, 0.65, 1, 1.6, 2.5, 4, 6.5, 10}
)

type dopGuess struct {
	beta, tau, t0 float64
	score         float64
	lines         []float64 // rest frequencies in Hz
	// combF0 is the comb fundamental combRefine found (0 if none). The lines
	// alone can show only every other harmonic and suggest double the rate.
	combF0 float64
	z      float64 // how far the search score stood out (robust z)
	// drift is how fast the source's own rate changes (natural log per
	// second from t0): an engine revving up or easing off. Only guesses
	// proposed by the pitch follower (ridge.go) carry one.
	drift float64
	span  passSpan // set only when the caller measures it
	// long marks a guess of the slow search, examined over slowHalfSpan.
	long bool
	// lowOnly marks an Analyze pass seen only by the search below the
	// speech band (analyzeLowHz-analyzeLowTopHz).
	lowOnly bool
	// weak marks a guess the report's slack let through: under the gates
	// itself, or found only after such a guess was erased, where the
	// processing search has already stopped.
	weak bool
}

// dopGeometry returns the search window and hop: the power of two nearest
// ~0.3 s at any rate. Rounding up instead would double the window at 48 kHz,
// and a jet's harmonic sweeping ~180 Hz/s smears across the longer window.
func dopGeometry(rate int) (int, int) {
	want := dopWindowSec * float64(rate)
	n := nextPow2(int(want))
	if float64(n)/want > math.Sqrt2 {
		n /= 2
	}
	n = max(n, 2048)
	return n, n / 4
}

// halfSpan is how much of the clip either side of t0 the guess examines:
// most of the curve's bend happens within a few d/v of closest approach.
func (g dopGuess) halfSpan() float64 {
	if g.long {
		return math.Min(slowHalfSpan, 4*g.tau+1)
	}
	return math.Min(dopHalfSpan, 4*g.tau+1)
}

// sideSec is how much of the clip each side of closest approach must hold
// for the guess to be judged.
func (g dopGuess) sideSec() float64 {
	h := dopSideShare * g.halfSpan()
	if g.long {
		return math.Min(h, slowSideSec)
	}
	return h
}

// swing is how far the guess bends its lines across its window (ratio of the
// highest to the lowest scale, minus one).
func (g dopGuess) swing() float64 {
	h := g.halfSpan()
	return g.doppler(g.t0-h)/g.doppler(g.t0+h) - 1
}

// scale is the factor heard at time t: the Doppler factor times the source's
// own drift.
func (g dopGuess) scale(t float64) float64 {
	if g.drift == 0 {
		return g.doppler(t)
	}
	return g.doppler(t) * math.Exp(g.drift*(t-g.t0))
}

// doppler is the Doppler factor heard at time t. Sound from a distant source
// is old when it arrives, which skews the curve, so the source's position is
// taken at the time it emitted what is heard at t.
func (g dopGuess) doppler(t float64) float64 {
	v := g.beta * speedOfSound
	d := g.tau * v
	tau := t - d/speedOfSound
	var u, r float64
	for range 4 {
		u = v * (tau - g.t0)
		r = math.Sqrt(d*d + u*u)
		tau = t - r/speedOfSound
	}
	return 1 / (1 + g.beta*u/r)
}

// dopGrid is a log-frequency spectrogram normalised the way an analyst
// would: each frame relative to its neighbourhood, then each bin relative to
// its typical level over the clip.
type dopGrid struct {
	z [][]float32
	// The coarse search pools dopCoarse log bins two ways: the mean keeps
	// noise low and ranks multi-line sources well, the max keeps a single
	// strong line (a jet's fan tone) from being diluted.
	zMean, zMax [][]float32
	loHz        float64
	frameT      []float64
	nlog        int
	binHz       float64
	fftSize     int
	hop         int
	rate        int
	// zOf is the last search's scorer, kept to measure a found pass's range.
	zOf func(dopGuess) float64
	// long marks the slow search's grid; taus and maxTau are its guesses'
	// d/v values and bound.
	long           bool
	taus           []float64
	minTau, maxTau float64
	// ridges caches the pitch follower's proposals (ridge.go).
	ridges []dopGuess
	// slack lowers every gate by this much z: Analyze lists curves just
	// under the bar as possible, the way an analyst keeps the best few
	// curves of a clip to test against flight logs. Processing uses 0.
	slack float64
}

func newDopGrid(src []float64, rate int, loHz, hiHz float64) *dopGrid {
	return newGrid(src, rate, loHz, hiHz, false)
}

// slowGeometry is the slow search's window (the power of two nearest
// slowWindowSec) and hop.
func slowGeometry(rate int) (int, int) {
	want := slowWindowSec * float64(rate)
	n := nextPow2(int(want))
	if float64(n)/want > math.Sqrt2 {
		n /= 2
	}
	return n, n / 4
}

func newGrid(src []float64, rate int, loHz, hiHz float64, long bool) *dopGrid {
	fftSize, hop := dopGeometry(rate)
	taus, minTau, maxTau := dopTaus, 0.0, dopMaxTau
	if long {
		fftSize, hop = slowGeometry(rate)
		taus, minTau, maxTau = slowTaus, slowTaus[0], slowMaxTau
	}
	nbins := fftSize/2 + 1
	binHz := float64(rate) / float64(fftSize)
	nlog := int(math.Log(hiHz/loHz) / dopLogStep)
	g := &dopGrid{loHz: loHz, nlog: nlog, binHz: binHz, fftSize: fftSize, hop: hop, rate: rate, long: long, taus: taus, minTau: minTau, maxTau: maxTau}
	if nlog < 8 || len(src) < fftSize {
		return g
	}
	// Linear bins each log bin interpolates from.
	pos := make([]float64, nlog)
	for j := range pos {
		pos[j] = loHz * math.Exp(float64(j)*dopLogStep) / binHz
	}
	const reach = 30
	type scratch struct{ logm, pre []float64 }
	sc := make([]scratch, workerCount())
	for w := range sc {
		sc[w] = scratch{make([]float64, nbins), make([]float64, nbins+1)}
	}
	off := frameOffset(fftSize, hop)
	g.z = make([][]float32, frameCount(len(src), fftSize, hop))
	g.frameT = make([]float64, len(g.z))
	stftAnalyzeParallel(src, fftSize, hop, func(w, f int, spec []complex128) {
		logm, pre := sc[w].logm, sc[w].pre
		for b := 0; b < nbins; b++ {
			logm[b] = math.Log(math.Hypot(real(spec[b]), imag(spec[b])) + 1e-9)
			pre[b+1] = pre[b] + logm[b]
		}
		row := make([]float32, nlog)
		for j, p := range pos {
			b := int(p)
			if b < 1 || b+1 >= nbins {
				continue
			}
			fr := p - float64(b)
			v := (1-fr)*logm[b] + fr*logm[b+1]
			lo, hi := max(0, b-reach), min(nbins, b+reach+1)
			row[j] = float32(v - (pre[hi]-pre[lo])/float64(hi-lo))
		}
		g.z[f] = row
		g.frameT[f] = float64(f*hop-off+fftSize/2) / float64(rate)
	})
	if long {
		// A slow pass holds a bin for many seconds, which a local level
		// would absorb.
		subtractClipMedian(g.z)
	} else {
		subtractBaseline(g.z, g.frameT)
	}
	nc := nlog / dopCoarse
	g.zMean = make([][]float32, len(g.z))
	g.zMax = make([][]float32, len(g.z))
	for f, row := range g.z {
		mean, top := make([]float32, nc), make([]float32, nc)
		for j := range mean {
			m, x := row[j*dopCoarse], row[j*dopCoarse]
			for k := 1; k < dopCoarse; k++ {
				v := row[j*dopCoarse+k]
				m += v
				x = max(x, v)
			}
			mean[j], top[j] = m/dopCoarse, x
		}
		g.zMean[f], g.zMax[f] = mean, top
	}
	return g
}

// realign averages the grid over the guess's event window after undoing its
// Doppler shift, indexed by rest log-frequency.
func (g *dopGrid) realign(gs dopGuess, avg []float64, cnt []int) {
	realignRows(g.z, g.frameT, dopLogStep, gs, avg, cnt, 0)
}

// realignSide is realign over the approach (side < 0), the recession
// (side > 0) or both (0).
func (g *dopGrid) realignSide(gs dopGuess, avg []float64, cnt []int, side int) {
	realignRows(g.z, g.frameT, dopLogStep, gs, avg, cnt, side)
}

func realignRows(z [][]float32, frameT []float64, step float64, gs dopGuess, avg []float64, cnt []int, side int) {
	realignPair(z, nil, frameT, step, gs, avg, nil, cnt, side)
}

// realignPair realigns one or two grids of the same shape under one guess
// (zb and avgB may be nil). Only the frames inside the guess's window are
// visited, and the per-bin counts come from the range of shifts rather than
// being tallied per element.
func realignPair(za, zb [][]float32, frameT []float64, step float64, gs dopGuess, avgA, avgB []float64, cnt []int, side int) {
	nl := len(avgA)
	clear(avgA)
	if avgB != nil {
		clear(avgB)
	}
	// diff[j] accumulates +1 at the first bin a frame covers and -1 past
	// its last; a prefix sum gives the counts.
	diff := cnt
	clear(diff)
	half := gs.halfSpan()
	from, to := gs.t0-half, gs.t0+half
	if side < 0 {
		to = gs.t0
	} else if side > 0 {
		from = gs.t0
	}
	first := sort.SearchFloat64s(frameT, from)
	for f := first; f < len(frameT) && frameT[f] <= to; f++ {
		sh := int(math.Round(math.Log(gs.scale(frameT[f])) / step))
		lo, hi := max(0, -sh), min(nl, nl-sh)
		if lo >= hi {
			continue
		}
		ra := za[f][lo+sh : hi+sh]
		da := avgA[lo:hi]
		for j, v := range ra {
			da[j] += float64(v)
		}
		if zb != nil {
			rb := zb[f][lo+sh : hi+sh]
			db := avgB[lo:hi]
			for j, v := range rb {
				db[j] += float64(v)
			}
		}
		diff[lo]++
		if hi < nl {
			diff[hi]--
		}
	}
	run := 0
	for j := range diff {
		run += diff[j]
		diff[j] = run
	}
	// Sum over the square root of the count: noise then has the same spread
	// whatever the window, so short and long guesses compete fairly.
	for j, c := range cnt {
		if c > 0 {
			r := math.Sqrt(float64(c))
			avgA[j] /= r
			if avgB != nil {
				avgB[j] /= r
			}
		}
	}
}

// quickScore is topLines' score without the line list or any allocation.
func quickScore(avg []float64, cnt []int) float64 {
	const k = dopTopK
	minCnt := max(4, maxInt(cnt)/2)
	var top [dopTopK]float64
	n := 0
	for j := 1; j+1 < len(avg); j++ {
		v := avg[j]
		if cnt[j] < minCnt || v <= avg[j-1] || v < avg[j+1] {
			continue
		}
		if n < k {
			top[n] = v
			n++
		} else {
			lo := 0
			for i := 1; i < k; i++ {
				if top[i] < top[lo] {
					lo = i
				}
			}
			if v > top[lo] {
				top[lo] = v
			}
		}
	}
	if n < k {
		return 0
	}
	var s float64
	for _, v := range top[:k] {
		s += v
	}
	return s / float64(k)
}

// topLines returns the score (mean of the dopTopK highest local maxima) and
// the log bins of the maxima that rise dopLineZ spreads over the average.
func topLines(avg []float64, cnt []int, minCnt int) (float64, []int) {
	var peaks []int
	for j := 1; j+1 < len(avg); j++ {
		if cnt[j] >= minCnt && avg[j] > avg[j-1] && avg[j] >= avg[j+1] {
			peaks = append(peaks, j)
		}
	}
	if len(peaks) < dopTopK {
		return 0, nil
	}
	sort.Slice(peaks, func(a, b int) bool { return avg[peaks[a]] > avg[peaks[b]] })
	var score float64
	for _, j := range peaks[:dopTopK] {
		score += avg[j]
	}
	score /= dopTopK
	vals := make([]float64, 0, len(avg))
	for j, v := range avg {
		if cnt[j] >= minCnt {
			vals = append(vals, v)
		}
	}
	med, spread := medianSpread(vals)
	var lines []int
	for _, j := range peaks {
		if avg[j] < med+dopLineZ*spread {
			break
		}
		lines = append(lines, j)
	}
	return score, lines
}

// medianSpread returns the median and a robust standard deviation (1.4826
// times the median absolute deviation).
func medianSpread(v []float64) (float64, float64) {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	med := s[len(s)/2]
	for i := range s {
		s[i] = math.Abs(s[i] - med)
	}
	sort.Float64s(s)
	return med, 1.4826 * s[len(s)/2]
}

// search returns the best confirmed guess and the robust z of its score
// against guesses spread over the whole search. A coarse pass on a pooled
// grid finds candidates; the best are refined at full resolution, since a
// real pass rarely sits on a grid point.
func (g *dopGrid) search() (dopGuess, float64) {
	if len(g.z) == 0 || len(g.zMean) == 0 {
		return dopGuess{}, 0
	}
	evals := g.evaluators(false)
	eval := evals[0]
	frameSec := float64(g.hop) / float64(g.rate)
	first, end := g.frameT[0], g.frameT[len(g.frameT)-1]
	var coarse []dopGuess
	for _, beta := range dopBetas {
		for _, tau := range g.taus {
			// A close, fast pass bends within a fraction of a second, so
			// its closest approach needs a finer step.
			step := math.Max(frameSec, math.Min(dopCoarseStepSec, tau/3))
			if tau > 1 {
				step = math.Max(dopCoarseStepSec, tau/3)
			}
			for t0 := first; t0 <= end; t0 += step {
				gs := dopGuess{beta: beta, tau: tau, t0: t0, long: g.long}
				if gs.swing() >= dopMinSwing {
					coarse = append(coarse, gs)
				}
			}
		}
	}
	if len(coarse) == 0 {
		return dopGuess{}, 0
	}
	byMax := make([]float64, len(coarse))
	{
		nc := len(g.zMean[0])
		type scratch struct {
			avg, max []float64
			cnt      []int
		}
		sc := make([]scratch, workerCount())
		for w := range sc {
			sc[w] = scratch{make([]float64, nc), make([]float64, nc), make([]int, nc)}
		}
		parallelFor(len(coarse), func(w, i int) {
			s := sc[w]
			realignPair(g.zMean, g.zMax, g.frameT, dopLogStep*dopCoarse, coarse[i], s.avg, s.max, s.cnt, 0)
			coarse[i].score = quickScore(s.avg, s.cnt)
			byMax[i] = quickScore(s.max, s.cnt)
		})
	}
	// The noise of the search, measured at full resolution on guesses spread
	// evenly over it.
	stride := max(1, len(coarse)/dopCalib)
	var calib []dopGuess
	for i := 0; i < len(coarse); i += stride {
		calib = append(calib, coarse[i])
	}
	nullEvals := evals
	if g.long {
		nullEvals = g.evaluators(true)
	}
	parallelFor(len(calib), func(w, i int) { calib[i].score = nullEvals[w](calib[i]) })
	zOf := g.zScorer(calib)
	if zOf == nil {
		return dopGuess{}, 0
	}
	g.zOf = zOf
	// Pooling lifts noise as much as lines, so the coarse ranking is only a
	// shortlist: rescore it at full resolution, drop near-duplicates of a
	// better guess, and refine the rest.
	// The shortlist takes the best of each pooled ranking, interleaved so the
	// head of the list holds the best of both.
	meanOrder := make([]int, len(coarse))
	maxOrder := make([]int, len(coarse))
	for i := range coarse {
		meanOrder[i], maxOrder[i] = i, i
	}
	sort.Slice(meanOrder, func(a, b int) bool { return coarse[meanOrder[a]].score > coarse[meanOrder[b]].score })
	sort.Slice(maxOrder, func(a, b int) bool { return byMax[maxOrder[a]] > byMax[maxOrder[b]] })
	seen := make(map[int]bool)
	var short []dopGuess
	for i := 0; i < len(coarse) && len(short) < dopShortlist; i++ {
		for _, k := range []int{meanOrder[i], maxOrder[i]} {
			if !seen[k] {
				seen[k] = true
				short = append(short, coarse[k])
			}
		}
	}
	parallelFor(len(short), func(w, i int) { short[i].score = evals[w](short[i]) })
	// Full resolution punishes a grid point slightly off the truth, which
	// pooling forgives, so the best of the coarse and full rankings are
	// refined.
	byCoarse := append([]dopGuess(nil), short[:min(dopRefine, len(short))]...)
	head := len(byCoarse)
	for _, k := range maxOrder[:min(dopRefine/2, len(maxOrder))] {
		byCoarse = append(byCoarse, coarse[k])
	}
	parallelFor(len(byCoarse)-head, func(w, i int) { byCoarse[head+i].score = evals[w](byCoarse[head+i]) })
	sort.Slice(short, func(a, b int) bool { return short[a].score > short[b].score })
	var picked []dopGuess
	for _, c := range append(byCoarse, short...) {
		if len(picked) == 3*dopRefine {
			break
		}
		dup := false
		for _, p := range picked {
			if math.Abs(c.t0-p.t0) < 0.5*math.Min(c.tau, p.tau)+0.25 &&
				math.Abs(math.Log(c.beta/p.beta)) < 0.4 && math.Abs(math.Log(c.tau/p.tau)) < 0.5 {
				dup = true
				break
			}
		}
		if !dup {
			picked = append(picked, c)
		}
	}
	refined := make([]dopGuess, len(picked))
	parallelFor(len(picked), func(w, i int) { refined[i] = g.refine(picked[i], frameSec, evals[w]) })
	// Refining can climb from a near-duplicate into a different, wrong
	// optimum while the guess it displaced was right, so the best rescored
	// guesses compete as they are too.
	refined = append(refined, short[:min(dopRefine, len(short))]...)
	var ridges []dopGuess
	if !g.long {
		// Traced once per grid: tracing costs more than the rest of the
		// search on a long clip, and a proposal for a pass already erased
		// just scores low.
		if g.ridges == nil {
			g.ridges = g.ridgeGuesses()
			if g.ridges == nil {
				g.ridges = []dopGuess{}
			}
		}
		ridges = g.ridges
	}
	for _, c := range ridges {
		c.drift = snapDrift(c.drift)
		c.score = eval(c)
		r := g.refine(c, frameSec, eval)
		if d := snapDrift(r.drift); d != r.drift {
			r.drift = d
			r.score = eval(r)
			r = g.refine(r, frameSec, eval)
		}
		refined = append(refined, c, r)
	}
	sort.Slice(refined, func(a, b int) bool { return refined[a].score > refined[b].score })
	// Among qualifying guesses that score close to the best one, take the one
	// that explains the most separate harmonics: a guess slightly off in
	// speed can outscore the true one on a single line and would use up the
	// search while the source's other harmonics stay. Guesses under the
	// gates (the report's slack) are taken only when none clears them, so the
	// report confirms exactly what processing finds.
	pick := func(slack float64) (dopGuess, float64, int) {
		var best dopGuess
		bestZ, bestN := 0.0, 0
		topZ := math.Inf(1)
		for _, c := range refined {
			z := zOf(c)
			if z < dopManyZ-slack {
				continue
			}
			if bestN > 0 && z < dopCloseShare*topZ {
				break
			}
			lines := g.confirm(c)
			if !enoughLines(lines, z-c.extraZ()+slack) {
				continue
			}
			if bestN == 0 {
				topZ = z
			}
			if n := distinctLines(lines); n > bestN {
				c.lines = lines
				best, bestZ, bestN = c, z, n
			}
		}
		return best, bestZ, bestN
	}
	slack := 0.0
	best, bestZ, bestN := pick(0)
	if bestN == 0 && g.slack > 0 {
		slack = g.slack
		best, bestZ, bestN = pick(slack)
	}
	if bestN > 0 {
		if alt, z, ok := g.explore(best, bestN, slack, zOf, frameSec, evals); ok {
			best, bestZ = alt, z
		}
		best.weak = slack > 0
		return best, bestZ
	}
	if len(refined) > 0 {
		return dopGuess{}, zOf(refined[0])
	}
	return dopGuess{}, 0
}

// evaluators returns one full-resolution scorer per worker, each with its
// own scratch. With reversed they score the grid played backwards: the slow
// search's noise. A slow pass fills most of a short clip, so every guess
// spread over it lines up with part of the pass and the usual calibration
// takes the source for noise. Backwards, a pass rises in pitch, which no
// Doppler guess follows, while speech, wind and steady sounds look much as
// they do forwards. Measured on real clips: a plane's guess stood at z 27
// against its own reversed grid; on clips with no aircraft the best forward
// guess scored z 4.3 and 1.8, the reversed grids' own best 4.7 and 4.0.
func (g *dopGrid) evaluators(reversed bool) []func(dopGuess) float64 {
	src := g
	if reversed {
		rev := *g
		rev.z = make([][]float32, len(g.z))
		for i := range g.z {
			rev.z[i] = g.z[len(g.z)-1-i]
		}
		src = &rev
	}
	out := make([]func(dopGuess) float64, workerCount())
	for w := range out {
		avg := make([]float64, g.nlog)
		cnt := make([]int, g.nlog)
		out[w] = func(gs dopGuess) float64 {
			src.realign(gs, avg, cnt)
			return quickScore(avg, cnt)
		}
	}
	return out
}

// confirm returns the guess's lines (rest frequencies, Hz) that stand out on
// both sides of closest approach. A real source is heard approaching and
// leaving; speech that happens to line up under one guess rarely does so on
// both sides.
func (g *dopGrid) confirm(gs dopGuess) []float64 {
	// Both sides need enough of the clip to be judged: at the clip's edge one
	// side is a sliver, and a sliver of speech confirms too easily.
	if h := gs.sideSec(); len(g.frameT) == 0 ||
		gs.t0-g.frameT[0] < h || g.frameT[len(g.frameT)-1]-gs.t0 < h {
		return nil
	}
	avg := make([]float64, g.nlog)
	cnt := make([]int, g.nlog)
	g.realign(gs, avg, cnt)
	_, lines := topLines(avg, cnt, max(4, maxInt(cnt)/2))
	if len(lines) == 0 {
		return nil
	}
	strong := func(side int) func(j int) bool {
		a := make([]float64, g.nlog)
		c := make([]int, g.nlog)
		g.realignSide(gs, a, c, side)
		minCnt := max(2, maxInt(c)/2)
		var vals []float64
		for j, v := range a {
			if c[j] >= minCnt {
				vals = append(vals, v)
			}
		}
		if len(vals) == 0 {
			return func(int) bool { return false }
		}
		med, spread := medianSpread(vals)
		return func(j int) bool {
			for k := max(0, j-2); k <= min(g.nlog-1, j+2); k++ {
				if c[k] >= minCnt && a[k] >= med+dopSideZ*spread {
					return true
				}
			}
			return false
		}
	}
	before, after := strong(-1), strong(1)
	var out []float64
	for _, j := range lines {
		if before(j) && after(j) {
			out = append(out, g.loHz*math.Exp(float64(j)*dopLogStep))
		}
	}
	return out
}

// zScorer returns the robust z of a guess's score against the calibration
// guesses whose windows do not overlap its own. A strong source lifts every
// guess that overlaps it; leaving those out keeps it from raising its own
// bar. With too few distant guesses (a short clip) all are used. It returns
// nil when the calibration has no spread.
func (g *dopGrid) zScorer(calib []dopGuess) func(dopGuess) float64 {
	all := make([]float64, len(calib))
	for i, c := range calib {
		all[i] = c.score
	}
	medAll, spreadAll := medianSpread(all)
	if spreadAll == 0 {
		return nil
	}
	return func(c dopGuess) float64 {
		h := c.halfSpan()
		var far []float64
		for _, k := range calib {
			if math.Abs(k.t0-c.t0) > h+k.halfSpan() {
				far = append(far, k.score)
			}
		}
		med, spread := medAll, spreadAll
		if len(far) >= dopMinCalib {
			if m, sp := medianSpread(far); sp > 0 {
				med, spread = m, sp
			}
		}
		return (c.score - med) / spread
	}
}

// explore searches densely around a chosen pass's closest approach, over
// every speed and distance, for a guess that explains more separate
// harmonics than the chosen one (n lines) and still qualifies. Two lines of
// one source can line up under a guess slightly off in speed, outscoring
// the true guess that explains them all.
func (g *dopGrid) explore(c dopGuess, n int, slack float64, zOf func(dopGuess) float64, frameSec float64, evals []func(dopGuess) float64) (dopGuess, float64, bool) {
	// The best closest-approach time for each speed and distance, so
	// different hypotheses compete rather than near-copies of one.
	local := g.bestPerCell(c.t0, frameSec, evals)
	sort.Slice(local, func(a, b int) bool { return local[a].score > local[b].score })
	local = local[:min(dopExploreRefine, len(local))]
	refined := make([]dopGuess, len(local))
	parallelFor(len(local), func(w, i int) { refined[i] = g.refine(local[i], frameSec, evals[w]) })
	var best dopGuess
	bestZ, bestN := 0.0, n
	// Refining climbs towards the highest score, which may be the very guess
	// being second-guessed, so each candidate is also judged as it is.
	for i, l := range local {
		for _, cand := range []dopGuess{l, refined[i]} {
			z := zOf(cand)
			lines := g.confirm(cand)
			if k := distinctLines(lines); k > bestN && enoughLines(lines, z+slack) {
				cand.lines = lines
				best, bestZ, bestN = cand, z, k
			}
		}
	}
	return best, bestZ, bestN > n
}

// bestPerCell returns, for each speed and distance of the grid, the guess
// with the best closest-approach time within exploreSec of t0 (stepping by
// step), scored by evals (one per worker); cells with no guess that bends
// enough are left out.
func (g *dopGrid) bestPerCell(t0 float64, step float64, evals []func(dopGuess) float64) []dopGuess {
	type cell struct{ beta, tau float64 }
	var cells []cell
	for _, beta := range dopBetas {
		for _, tau := range g.taus {
			cells = append(cells, cell{beta, tau})
		}
	}
	tops := make([]dopGuess, len(cells))
	parallelFor(len(cells), func(w, i int) {
		top := dopGuess{score: math.Inf(-1)}
		for t := t0 - g.exploreSec(); t <= t0+g.exploreSec(); t += step {
			gs := dopGuess{beta: cells[i].beta, tau: cells[i].tau, t0: t, long: g.long}
			if gs.swing() < dopMinSwing {
				continue
			}
			if gs.score = evals[w](gs); gs.score > top.score {
				top = gs
			}
		}
		tops[i] = top
	})
	var out []dopGuess
	for _, t := range tops {
		if !math.IsInf(t.score, -1) {
			out = append(out, t)
		}
	}
	return out
}

// exploreSec is how far either side of a found closest approach the local
// searches look.
func (g *dopGrid) exploreSec() float64 {
	if g.long {
		return slowExploreSec
	}
	return dopExploreSec
}

// refine climbs from a coarse guess with shrinking steps.
func (g *dopGrid) refine(c dopGuess, frameSec float64, eval func(dopGuess) float64) dopGuess {
	bf, tf := 1.2, 1.25
	dt := math.Max(frameSec, c.tau/4)
	dd := ridgeDriftStep
	for range 4 {
		for {
			moved := false
			for _, b := range []float64{1 / bf, bf} {
				for _, tt := range []float64{1 / tf, 1, tf} {
					for _, d := range []float64{-dt, 0, dt} {
						n := dopGuess{beta: c.beta * b, tau: c.tau * tt, t0: c.t0 + d, drift: c.drift, long: c.long}
						if n.beta > 0.5 || n.beta < dopMinBeta || n.tau > g.maxTau || n.tau < g.minTau || n.swing() < dopMinSwing {
							continue
						}
						if n.score = eval(n); n.score > c.score {
							c, moved = n, true
						}
					}
				}
			}
			for _, tt := range []float64{1 / tf, tf} {
				for _, d := range []float64{-dt, 0, dt} {
					n := dopGuess{beta: c.beta, tau: c.tau * tt, t0: c.t0 + d, drift: c.drift, long: c.long}
					if n.tau > g.maxTau || n.tau < g.minTau || n.swing() < dopMinSwing {
						continue
					}
					if n.score = eval(n); n.score > c.score {
						c, moved = n, true
					}
				}
			}
			for _, d := range []float64{-dt, dt} {
				n := dopGuess{beta: c.beta, tau: c.tau, t0: c.t0 + d, drift: c.drift, long: c.long}
				if n.score = eval(n); n.score > c.score {
					c, moved = n, true
				}
			}
			if c.drift != 0 {
				for _, step := range []float64{-dd, dd} {
					n := c
					n.drift += step
					if math.Abs(n.drift) > ridgeMaxDrift {
						continue
					}
					if n.score = eval(n); n.score > c.score {
						c, moved = n, true
					}
				}
			}
			if !moved {
				break
			}
		}
		bf, tf, dt, dd = math.Sqrt(bf), math.Sqrt(tf), math.Max(frameSec/2, dt/2), dd/2
	}
	return c
}

// erase clears a found source's curves from the grid so the next search
// looks for another.
func (g *dopGrid) erase(gs dopGuess) {
	win := float64(g.fftSize) / float64(g.rate)
	for f, t := range g.frameT {
		sh := math.Log(gs.scale(t)) / dopLogStep
		// A line sweeping during the window smears over every bin it passes
		// through. On the slow grid's long window a near pass's sweep spans
		// many log bins, and the smear left after a narrow erase was fitted
		// again as slow passes about its closest approach (car scenes).
		swLo, swHi := sh, sh
		if g.long && !gs.long {
			a := math.Log(gs.scale(t-win/2)) / dopLogStep
			b := math.Log(gs.scale(t+win/2)) / dopLogStep
			swLo, swHi = math.Min(a, b), math.Max(a, b)
		}
		for _, hz := range gs.lines {
			base := math.Log(hz/g.loHz) / dopLogStep
			lo, hi := int(math.Round(base+swLo)), int(math.Round(base+swHi))
			w := 2
			if g.long {
				// The long window's main lobe (two bins either side) spans
				// several log bins at low frequencies; a narrower erase
				// leaves the pass to be found again.
				w = max(w, int(math.Ceil(2*g.binHz/(hz*gs.scale(t))/dopLogStep)))
			}
			for k := max(0, lo-w); k <= min(g.nlog-1, hi+w); k++ {
				g.z[f][k] = 0
			}
		}
	}
}

// completePassFamily adds the multiples of the fundamental the found lines
// share (when at least familyMinLines do) that show at least a hint of the
// source in the realigned average: the search only reports the harmonics that
// stood out, but an analyst can integrate the fainter ones too. Multiples
// with no sign of energy are left alone, so the speech band is not notched
// wholesale.
func (g *dopGrid) completePassFamily(gs dopGuess) []float64 {
	const unit = 2.0 // Hz per "bin" handed to familyFundamental
	bins := make([]int, len(gs.lines))
	for i, hz := range gs.lines {
		bins[i] = int(math.Round(hz / unit))
	}
	sort.Ints(bins)
	f0, _, ok := familyFundamental(bins, unit)
	if !ok {
		if f0, ok = pairFundamental(gs.lines); !ok && !gs.long {
			return gs.lines
		}
	}
	if !ok {
		// A slow pass seen on one line: take it as the fundamental.
		if len(gs.lines) == 0 {
			return gs.lines
		}
		f0 = slices.Min(gs.lines)
	}
	if gs.long {
		if gs.denseComb() {
			return gs.lines
		}
		f0 = slowFundamental(f0, gs.lines)
	}
	avg := make([]float64, g.nlog)
	cnt := make([]int, g.nlog)
	g.realign(gs, avg, cnt)
	minCnt := max(4, maxInt(cnt)/2)
	var vals []float64
	for j, v := range avg {
		if cnt[j] >= minCnt {
			vals = append(vals, v)
		}
	}
	med, spread := medianSpread(vals)
	hiHz := g.loHz * math.Exp(float64(g.nlog-1)*dopLogStep)
	// Engines' harmonics fade upward; past twice the highest found one, a
	// hint is more likely speech.
	top := 0.0
	for _, l := range gs.lines {
		top = math.Max(top, l)
	}
	hiHz = math.Min(hiHz, 2*top)
	// A slow pass is integrated over a minute or more, which lifts harmonics
	// the search could not see; every multiple up to slowFamilyTopHz goes,
	// shown or not. Measured: a 3 km flyover's harmonics 6-8 stayed hidden
	// from the search and gave the pass away to a long-window fit.
	every := 0.0
	if gs.long {
		every = slowFamilyTopHz
		hiHz = math.Max(hiHz, every)
	}
	out := append([]float64(nil), gs.lines...)
	for k := 1; float64(k)*f0 <= hiHz; k++ {
		hz := float64(k) * f0
		if hz < g.loHz {
			continue
		}
		if hz <= every {
			if !slices.ContainsFunc(gs.lines, func(l float64) bool { return math.Abs(l-hz) < 0.01*hz }) {
				out = append(out, hz)
			}
			continue
		}
		near := false
		for _, l := range gs.lines {
			if math.Abs(l-hz) < 0.01*hz {
				near = true
				break
			}
		}
		if near {
			continue
		}
		j := int(math.Round(math.Log(hz/g.loHz) / dopLogStep))
		for d := -2; d <= 2; d++ {
			if k := j + d; k >= 0 && k < g.nlog && cnt[k] >= minCnt && avg[k] >= med+dopFamilyZ*spread {
				out = append(out, hz)
				break
			}
		}
	}
	return out
}

// slowFundamental lifts a slow pass's family fundamental to a propeller's
// blade rate when a stray low line (a hum, a rumble) has pulled it down to a
// fraction of it: every multiple of f0 is removed from a slow pass, so a
// third of the true rate would clear three times the tracks. Of the
// multiples of f0 from slowMinF0 up, the one that explains the most lines
// (within 1 %) wins, the highest on a tie (it clears the fewest tracks).
func slowFundamental(f0 float64, lines []float64) float64 {
	if f0 >= slowMinF0 {
		return f0
	}
	start := math.Ceil(slowMinF0 / f0)
	best, bestN := start*f0, -1
	for m := start; m < start+4; m++ {
		c := m * f0
		n := 0
		for _, l := range lines {
			if k := math.Round(l / c); k >= 1 && math.Abs(l-k*c) < 0.01*l {
				n++
			}
		}
		if n >= bestN {
			best, bestN = c, n
		}
	}
	return best
}

// pairFundamental handles a pass with exactly two separate lines (a jet's
// fan tone and its double): when they are small multiples of one
// fundamental within 1 %, it returns that fundamental.
func pairFundamental(lines []float64) (float64, bool) {
	s := append([]float64(nil), lines...)
	sort.Float64s(s)
	if distinctLines(s) != 2 {
		return 0, false
	}
	lo, hi := s[0], s[len(s)-1]
	for m := 1; m <= 4; m++ {
		f0 := lo / float64(m)
		r := hi / f0
		if k := math.Round(r); k > float64(m) && math.Abs(r-k) <= 0.01*k {
			return f0, true
		}
	}
	return 0, false
}

// enoughLines reports whether a guess with these confirmed lines and score
// z counts as a source. More separate harmonics need less margin. Measured
// (z against guesses away from the candidate) on natural and synthetic speech
// and source-free scenes, 10 s and 30 s: one line up to z 9.0, two up to
// 10.0, three up to 7.8, four or more up to 7.2. Sources reached z 9-35.
func enoughLines(hz []float64, z float64) bool {
	return z >= gateZ(hz)
}

// gateZ is the z a guess with these confirmed lines needs.
func gateZ(hz []float64) float64 {
	switch n := distinctLines(hz); {
	case n >= 4:
		return dopManyZ
	case n == 3:
		return dopMinZ
	case n == 2:
		return dopDetectZ
	case n == 1:
		return dopSingleZ
	}
	return math.Inf(1)
}

// distinctLines counts lines more than 3 % apart: one feature often shows as
// a few split peaks, and a pass needs separate harmonics.
func distinctLines(hz []float64) int {
	s := append([]float64(nil), hz...)
	sort.Float64s(s)
	n := 0
	for i, f := range s {
		if i == 0 || f > s[i-1]*1.03 {
			n++
		}
	}
	return n
}

func maxInt(v []int) int {
	m := 0
	for _, x := range v {
		m = max(m, x)
	}
	return m
}

// findPasses searches src for up to dopMaxPass Doppler passes in [loHz, hiHz].
func findPasses(src []float64, rate int, loHz, hiHz float64) []dopGuess {
	return searchPasses(src, rate, loHz, hiHz, false)
}

// searchPasses is findPasses; with measure (the report) it also sets each
// pass's speed and distance range and keeps curves up to analyzeSlackZ under
// the gates.
func searchPasses(src []float64, rate int, loHz, hiHz float64, measure bool) []dopGuess {
	g := newGrid(src, rate, loHz, hiHz, false)
	if measure {
		g.slack = analyzeSlackZ
	}
	return gridPasses(g, measure)
}

// The slow search's band: a distant aircraft's blade rate and its first
// harmonics sit at 40-400 Hz, and those are what make its curve fit; above a
// couple of kHz the air has absorbed the rest, and the search's cost grows
// with the band. The harmonics it finds are removed in whatever band each
// mode keeps.
const (
	slowLoHz        = 40.0
	slowTopHz       = 2000.0
	slowFamilyTopHz = 1000.0
	slowMinF0       = 50.0
)

// slowPasses runs the slow search over its band, after clearing the near
// passes the fast search found (fast) from its grid: a near pass's tones run
// on as steady asymptotes long after it has gone by, and the slow search
// would otherwise fit those tails again as a distant source.
func slowPasses(src []float64, rate int, fast []dopGuess, measure bool) []dopGuess {
	top := math.Min(slowTopHz, float64(rate)/2-100)
	g := newGrid(src, rate, slowLoHz, top, true)
	for _, f := range fast {
		// A fast fit as slow as the slow search's own guesses may be a
		// partial fit of a distant pass (measured: a 3 km flyover read as
		// 26 m/s with d/v 14 s); clearing it would hide the pass. The
		// report's weak guesses are left too, as processing never sees them.
		if f.tau < slowTaus[0] && !f.weak {
			g.erase(f.withFamily(slowLoHz, top))
		}
	}
	var out []dopGuess
	for _, s := range gridPasses(g, measure) {
		// A rotor's comb sweeping fast smears across the long window wider
		// than any erase reaches; a slow pass centred inside a dense pass's
		// window is taken as that rotor. A distant aircraft at that very
		// moment is missed.
		if !slices.ContainsFunc(fast, func(f dopGuess) bool { return !f.weak && f.denseComb() && math.Abs(s.t0-f.t0) <= f.halfSpan() }) {
			out = append(out, s)
		}
	}
	return out
}

// withSlow is fast without the passes that lie on a slow pass's curve,
// followed by slow. The fast search can fit a stretch of a distant pass near
// closest approach; removing that stretch the fast way as well (spans widened
// by the frame, a 15 s borrowing reach) leaves bright and dark fragments on
// a curve the slow removal already clears.
func withSlow(fast, slow []dopGuess, dur float64) []dopGuess {
	out := make([]dopGuess, 0, len(fast)+len(slow))
	for _, f := range fast {
		if !slices.ContainsFunc(slow, func(s dopGuess) bool { return onCurve(f, s, dur) }) {
			out = append(out, f)
		}
	}
	return append(out, slow...)
}

// onCurve reports whether nearly every line of f, through f's window in the
// clip, lies on one of s's lines.
func onCurve(f, s dopGuess, dur float64) bool {
	from, to := math.Max(0, f.t0-f.halfSpan()), math.Min(dur, f.t0+f.halfSpan())
	var n, hit int
	for t := from; t <= to; t += 0.25 {
		sf, ss := f.scale(t), s.scale(t)
		for _, lf := range f.lines {
			n++
			for _, ls := range s.lines {
				if math.Abs(math.Log(lf*sf/(ls*ss))) < sourceTolerance {
					hit++
					break
				}
			}
		}
	}
	return n > 0 && float64(hit) >= onCurveShare*float64(n)
}

// onCurveShare: measured 1.00 for a fast fit of a distant pass, 0.48 for
// unrelated passes that cross its harmonics.
const onCurveShare = 0.9

// withFamily is the pass with every multiple of its lines' fundamental in
// [lo, hi] as its lines (unchanged when the lines share none).
func (g dopGuess) withFamily(lo, hi float64) dopGuess {
	f0 := g.combF0
	if f0 == 0 {
		var ok bool
		if f0, ok = familyF0(g.lines); !ok {
			return g
		}
	}
	out := g
	out.lines = nil
	for k := math.Ceil(lo / f0); k*f0 <= hi; k++ {
		out.lines = append(out.lines, k*f0)
	}
	return out
}

// withoutDuplicates appends the slow passes that are not a fast pass found
// again.
func withoutDuplicates(fast, slow []dopGuess) []dopGuess {
	out := fast
	for _, s := range slow {
		dup := false
		for _, f := range fast {
			if math.Abs(s.t0-f.t0) < 2 && math.Abs(math.Log(s.beta/f.beta)) < 0.3 {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, s)
		}
	}
	return out
}

func gridPasses(g *dopGrid, measure bool) []dopGuess {
	var found []dopGuess
	under := false
	for range dopMaxPass {
		gs, z := g.search()
		if !enoughLines(gs.lines, z+g.slack) {
			break
		}
		// Processing (no slack) would have stopped here.
		under = under || gs.weak || !enoughLines(gs.lines, z)
		// A slow pass's lines sit too far apart for a rotor comb, and a
		// partial curve lets the comb search settle on a spurious low
		// fundamental, which would mark the pass dense and leave it in place.
		if !g.long {
			gs = g.combRefine(gs)
		} else if gap := rotorGap(gs.lines); gap > 0 {
			// The found lines themselves (not a refined comb) show a rotor.
			gs.combF0 = gap
		}
		gs.lines = g.completePassFamily(gs)
		gs.z = z
		gs.weak = under
		if measure {
			gs.span = g.passRange(gs)
		}
		g.erase(gs)
		found = append(found, gs)
	}
	return found
}

// rotorGap returns the blade rate of a rotor comb in the lines, or 0: a
// spacing between neighbouring distinct lines of rotorMinGapHz to
// dopDenseCombHz that most lines (rotorShare) sit on whole multiples of,
// within a sixth of it. A rotor's comb found in part can miss the multiples
// that let familyF0 name its fundamental, but its lines still sit one blade
// rate apart.
func rotorGap(lines []float64) float64 {
	s := append([]float64(nil), lines...)
	sort.Float64s(s)
	var d []float64
	for _, f := range s {
		if len(d) == 0 || f > d[len(d)-1]*1.03 {
			d = append(d, f)
		}
	}
	for i := 1; i < len(d); i++ {
		g := d[i] - d[i-1]
		if g < rotorMinGapHz || g >= dopDenseCombHz {
			continue
		}
		n := 0
		for _, f := range d {
			if math.Abs(f-math.Round(f/g)*g) <= g/6 {
				n++
			}
		}
		if float64(n) >= rotorShare*float64(len(d)) {
			return g
		}
	}
	return 0
}

const (
	rotorMinGapHz = 8.0
	rotorShare    = 0.75
)

// denseComb reports whether the pass's lines are a comb so dense (a
// helicopter's rotor harmonics, a few percent apart) that their removal
// spans merge into one band sweeping with the pass. Removal refills that
// band in one piece from a clean moment, and leaves it in place where there
// is none: the fallback that shifts in neighbouring bins would paste the
// comb's other harmonics onto the curve (borrow.go).
func (g dopGuess) denseComb() bool {
	if g.long {
		// Its lines are filled out from a lifted fundamental, so only the
		// found lines' own fundamental (gridPasses) can show a rotor.
		return g.combF0 > 0 && g.combF0 < dopDenseCombHz
	}
	if g.combF0 > 0 && g.combF0 < dopDenseCombHz {
		return true
	}
	f0, ok := familyF0(g.lines)
	return ok && f0 < dopDenseCombHz
}

// familyF0 is the fundamental the found lines share, if any.
func familyF0(lines []float64) (float64, bool) {
	const unit = 2.0
	bins := make([]int, len(lines))
	for i, hz := range lines {
		bins[i] = int(math.Round(hz / unit))
	}
	sort.Ints(bins)
	if f0, _, ok := familyFundamental(bins, unit); ok {
		return f0, true
	}
	return pairFundamental(lines)
}

// combTable holds, for every fundamental combScore tries, the log bin of
// each multiple inside the grid. The bins depend only on the fundamental, so
// they are worked out once per pass rather than for every guess.
type combTable struct {
	f0s []float64
	js  [][]int32
}

func (g *dopGrid) newCombTable(f0lo, f0hi float64) *combTable {
	t := &combTable{}
	for f0 := f0lo; f0 <= f0hi; f0 *= 1 + dopLogStep/4 {
		var js []int32
		for k := int(math.Ceil(g.loHz / f0)); ; k++ {
			j := int(math.Round(math.Log(float64(k)*f0/g.loHz) / dopLogStep))
			if j+1 >= g.nlog {
				break
			}
			js = append(js, int32(j))
		}
		t.f0s = append(t.f0s, f0)
		t.js = append(t.js, js)
	}
	return t
}

// combScore is how strongly the realigned average holds a harmonic comb under
// gs: the mean over up to dopCombHarmonics multiples of the best fundamental
// in the table, the way an analyst who knows the source class scores a fit.
// It returns the score and that fundamental. peak is scratch of the grid's
// length.
func (g *dopGrid) combScore(gs dopGuess, t *combTable, avg, peak []float64, cnt []int) (float64, float64) {
	g.realign(gs, avg, cnt)
	minCnt := max(4, maxInt(cnt)/2)
	for j := 1; j+1 < len(avg); j++ {
		peak[j] = math.Max(avg[j-1], math.Max(avg[j], avg[j+1]))
	}
	best, bestF0 := math.Inf(-1), 0.0
	for i, js := range t.js {
		var sum float64
		n := 0
		for _, j := range js {
			if j < 1 || cnt[j] < minCnt {
				continue
			}
			sum += peak[j]
			if n++; n == dopCombHarmonics {
				break
			}
		}
		if n >= familyMinLines+1 {
			if v := sum / float64(n); v > best {
				best, bestF0 = v, t.f0s[i]
			}
		}
	}
	return best, bestF0
}

// combRefine re-examines a found pass whose lines form a harmonic family. In
// a dense comb (a helicopter's rotor harmonics a few percent apart) a guess
// off in speed can shift harmonics onto their neighbours and outscore the
// true guess on its strongest lines, while the true guess lines up the whole
// comb. A local search on the comb score switches to such a guess when it
// clearly wins, and takes the comb's multiples as its lines.
func (g *dopGrid) combRefine(c dopGuess) dopGuess {
	// The found lines may themselves be aliased, so the comb's fundamental
	// is searched over every rotor and engine rate, not just near them.
	table := g.newCombTable(dopCombMinF0, dopCombMaxF0)
	avg, peak := make([]float64, g.nlog), make([]float64, g.nlog)
	cnt := make([]int, g.nlog)
	evals := make([]func(dopGuess) float64, workerCount())
	for w := range evals {
		a, pk, n := make([]float64, g.nlog), make([]float64, g.nlog), make([]int, g.nlog)
		evals[w] = func(gs dopGuess) float64 {
			v, _ := g.combScore(gs, table, a, pk, n)
			return v
		}
	}
	frameSec := float64(g.hop) / float64(g.rate)
	cur := evals[0](c)
	local := g.bestPerCell(c.t0, 2*frameSec, evals)
	sort.Slice(local, func(a, b int) bool { return local[a].score > local[b].score })
	local = local[:min(dopCombRefine, len(local))]
	refined := make([]dopGuess, len(local))
	parallelFor(len(local), func(w, i int) { refined[i] = g.refine(local[i], frameSec, evals[w]) })
	best := dopGuess{score: math.Inf(-1)}
	for _, r := range refined {
		if r.score > best.score {
			best = r
		}
	}
	keep := best.score < dopCombWin*cur
	if keep {
		best = c
	}
	_, f0 := g.combScore(best, table, avg, peak, cnt)
	best.combF0 = f0
	// Keep the multiples that show in the realigned average, like
	// completePassFamily does, so a dense comb does not notch the band.
	minCnt := max(4, maxInt(cnt)/2)
	var vals []float64
	for j, v := range avg {
		if cnt[j] >= minCnt {
			vals = append(vals, v)
		}
	}
	med, spread := medianSpread(vals)
	// The comb's multiples that show in the realigned average, up to twice
	// the highest line the search found, so a comb does not notch the band.
	top := 0.0
	for _, l := range c.lines {
		top = math.Max(top, l)
	}
	best.lines = nil
	for k := int(math.Ceil(g.loHz / f0)); float64(k)*f0 <= 2*top; k++ {
		hz := float64(k) * f0
		j := int(math.Round(math.Log(hz/g.loHz) / dopLogStep))
		if j+1 >= g.nlog {
			break
		}
		for d := -1; d <= 1; d++ {
			if q := j + d; q >= 0 && cnt[q] >= minCnt && avg[q] >= med+dopFamilyZ*spread {
				best.lines = append(best.lines, hz)
				break
			}
		}
	}
	if keep {
		// The pass stands, but its comb's other evidenced harmonics go too.
		best.lines = append(best.lines, c.lines...)
		return best
	}
	if len(best.lines) < familyMinLines {
		return c
	}
	return best
}

func uniqueInts(s []int) []int {
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// dopBaselineSec is the half-width of the stretch each bin's typical level is
// taken over. A whole-clip level leaves a tone that runs for only part of
// the clip (a fridge cycling, a fan switched on) standing in the grid, and its
// edges then score under many guesses and bury real passes. A pass's line
// crosses any one bin quickly, so a local median still ignores it.
const dopBaselineSec = 6.0

// dopBaselineJump (natural-log amplitude, about 2.6 dB) is how far the local
// level must sit from the whole-clip level before it is used: a few seconds
// give a noisier level than the whole clip, so it is used only where a tone
// is plainly present for part of the clip.
const dopBaselineJump = 0.3

// subtractBaseline removes each bin's typical level around each frame: the
// median over dopBaselineSec either side, taken at anchors dopBaselineStep
// apart and interpolated between them.
func subtractBaseline(z [][]float32, frameT []float64) {
	n := len(z)
	if n == 0 {
		return
	}
	nlog := len(z[0])
	const step = 1.0
	var anchors []float64
	for t := frameT[0]; t < frameT[n-1]+step; t += step {
		anchors = append(anchors, math.Min(t, frameT[n-1]))
	}
	col := make([]float32, 0, n)
	global := make([]float32, nlog)
	for j := range global {
		col = col[:0]
		for f := range z {
			col = append(col, z[f][j])
		}
		global[j] = median32(col)
	}
	base := make([][]float32, len(anchors))
	for a, t := range anchors {
		lo := sort.SearchFloat64s(frameT, t-dopBaselineSec)
		hi := sort.SearchFloat64s(frameT, t+dopBaselineSec+1e-9)
		base[a] = make([]float32, nlog)
		for j := 0; j < nlog; j++ {
			col = col[:0]
			for f := lo; f < hi; f++ {
				col = append(col, z[f][j])
			}
			m := median32(col)
			if math.Abs(float64(m-global[j])) < dopBaselineJump {
				m = global[j]
			}
			base[a][j] = m
		}
	}
	for f, row := range z {
		pos := (frameT[f] - anchors[0]) / step
		a := min(int(pos), len(anchors)-1)
		b := min(a+1, len(anchors)-1)
		w := float32(pos - float64(a))
		if a == b {
			w = 0
		}
		for j := range row {
			row[j] -= (1-w)*base[a][j] + w*base[b][j]
		}
	}
}

// median32 is the upper median of v; it reorders v.
// subtractClipMedian removes each bin's median over the whole clip.
func subtractClipMedian(z [][]float32) {
	if len(z) == 0 {
		return
	}
	col := make([]float32, len(z))
	for j := range z[0] {
		for f := range z {
			col[f] = z[f][j]
		}
		m := median32(col)
		for f := range z {
			z[f][j] -= m
		}
	}
}

func median32(v []float32) float32 {
	k := len(v) / 2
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
