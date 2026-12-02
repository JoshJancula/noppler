package dsp

import (
	"math"
	"math/cmplx"
	"slices"
	"sort"
)

// Ground-reflection fringes.
//
// Over hard ground the microphone hears a passing aircraft twice: directly
// and off the ground, a few milliseconds later. The two copies of its
// broadband noise interfere into a ripple across the spectrum,
// |1 + g e^(-i 2 pi f tau)|^2, whose spacing 1/tau follows the pass: tau
// peaks at closest approach and falls off as tau_max / sqrt(1 + ((t-tc)/T)^2)
// with T the closest distance over the speed. An analyst reads tau from the
// cepstrum and fits that curve without any engine tone, so tone removal
// leaves it whole (a jet's roar kept it through both modes).
//
// fringeFill finds such curves in the finished output and returns noise
// shaped as the complementary ripple, 2g (1 - cos(2 pi f tau)) times the
// floor: added, it lifts every trough to the peaks, so the floor is flat
// again. It costs a little more noise while the aircraft is overhead and
// touches nothing else.

const (
	fringeWinSec  = 0.25 // analysis window (rounded up to a power of two)
	fringeLoHz    = 150.0
	fringeHiHz    = 4000.0
	fringeQLo     = 1.0e-3 // shortest delay searched (s)
	fringeQHi     = 60e-3
	fringeQStep   = 0.05e-3
	fringeTauFill = 0.75e-3 // shorter delays ripple wider than the band shows
	// fringeMargin is how far a curve must score over the best fit on
	// time-shuffled frames to be filled. Low on purpose: filling a curve that
	// was not there costs a little noise, missing one gives the pass away.
	fringeMargin  = 0.3
	fringeRounds  = 3
	fringeMaxG    = 0.95
	fringeMinSpan = 12 // frames a curve must cover
	fringeMaxT    = 60.0
	// fringeMaxFlat is the most the delay may keep of its peak at the clip
	// edge farther from closest approach. A curve flatter than that is a
	// voice's pitch comb or a room echo, not a pass.
	fringeMaxFlat = 0.8
	fringeEdgeHz  = 50.0
	fringeMaxLift = 3.0
	fringeTailZ   = 2.0
)

type fringeCurve struct{ tauMax, tc, T float64 }

func (c fringeCurve) tau(t float64) float64 {
	d := (t - c.tc) / c.T
	return c.tauMax / math.Sqrt(1+d*d)
}

type fringeAnalysis struct {
	n, hop, rate int
	lo, hi       int         // detection bins
	logs         [][]float64 // detrended log power over [lo, hi] per frame
	z            [][]float32 // cepstral magnitude z-score per frame and quefrency
}

func (a *fringeAnalysis) at(f int) float64 {
	return float64(f*a.hop-frameOffset(a.n, a.hop)+a.n/2) / float64(a.rate)
}

func fringeGeometry(rate int) (n, hop int) {
	n = nextPow2(int(fringeWinSec * float64(rate)))
	return n, n / 2
}

func analyzeFringes(s []float64, rate int, loHz, hiHz float64) *fringeAnalysis {
	n, hop := fringeGeometry(rate)
	lo := freqToBin(math.Max(loHz, fringeLoHz), n, rate)
	hi := freqToBin(math.Min(hiHz, fringeHiHz), n, rate)
	a := &fringeAnalysis{n: n, hop: hop, rate: rate, lo: lo, hi: hi}
	m := hi - lo + 1
	if m < 64 {
		return a
	}
	binHz := float64(rate) / float64(n)
	nq := int((fringeQHi - fringeQLo) / fringeQStep)
	// Rotating phasors per quefrency replace a table of nq*m sines.
	steps := make([]complex128, nq)
	starts := make([]complex128, nq)
	for q := range nq {
		w := -2 * math.Pi * binHz * (fringeQLo + float64(q)*fringeQStep)
		steps[q] = cmplx.Rect(1, w)
		starts[q] = cmplx.Rect(1, w*float64(lo))
	}
	x := polyAxis(m)
	nf := frameCount(len(s), n, hop)
	a.logs = make([][]float64, nf)
	a.z = make([][]float32, nf)
	stftAnalyzeParallel(s, n, hop, func(_, f int, spec []complex128) {
		y := make([]float64, m)
		for j := range y {
			c := spec[lo+j]
			y[j] = math.Log(real(c)*real(c) + imag(c)*imag(c) + 1e-20)
		}
		polyDetrend(x, y)
		row := make([]float64, nq)
		for q := range nq {
			p, st := starts[q], steps[q]
			var acc complex128
			for _, v := range y {
				acc += complex(v, 0) * p
				p *= st
			}
			row[q] = cmplx.Abs(acc)
		}
		zs := make([]float32, nq)
		med, mad := medianMAD(row)
		for q, v := range row {
			zs[q] = float32((v - med) / mad)
		}
		a.logs[f], a.z[f] = y, zs
	})
	// A speaker's pitch or a room echo holds one quefrency for long
	// stretches; a pass moves through it. Remove each quefrency's typical
	// level over the clip.
	if nf > 0 {
		col := make([]float32, nf)
		for q := range nq {
			for f := range a.z {
				col[f] = a.z[f][q]
			}
			med := median32(slices.Clone(col))
			for f := range a.z {
				a.z[f][q] -= med
			}
		}
	}
	return a
}

func medianMAD(v []float64) (float64, float64) {
	c := slices.Clone(v)
	sort.Float64s(c)
	med := c[len(c)/2]
	for i, x := range v {
		c[i] = math.Abs(x - med)
	}
	sort.Float64s(c)
	return med, 1.4826*c[len(c)/2] + 1e-12
}

// score is the mean z along the curve (best of +-0.1 ms), over frames within
// 3T of closest approach where the delay is in the searched range. rows maps
// a position to the frame read there (time-shuffled for the null).
func (a *fringeAnalysis) score(c fringeCurve, rows []int) (float64, bool) {
	var sum float64
	var cnt int
	secs := a.at(len(a.z) - 1)
	if d := min(3*c.T, max(c.tc, secs-c.tc)) / c.T; 1/math.Sqrt(1+d*d) > fringeMaxFlat {
		return 0, false
	}
	from := max(0, int((c.tc-3*c.T)*float64(a.rate)/float64(a.hop)))
	for f := from; f < len(rows); f++ {
		t := a.at(f)
		if t-c.tc > 3*c.T || t > secs {
			break
		}
		if c.tc-t > 3*c.T {
			continue
		}
		tau := c.tau(t)
		if tau < fringeQLo || tau > fringeQHi {
			continue
		}
		row := a.z[rows[f]]
		q := int(math.Round((tau - fringeQLo) / fringeQStep))
		best := float32(math.Inf(-1))
		for j := max(0, q-2); j <= min(len(row)-1, q+2); j++ {
			best = max(best, row[j])
		}
		sum += float64(best)
		cnt++
	}
	if cnt < fringeMinSpan {
		return 0, false
	}
	return sum / float64(cnt), true
}

type fringeGrid struct {
	tauLo, tauHi, tauStep float64
	tcLo, tcHi, tcStep    float64
	tLo, tHi, tMul        float64
}

func (a *fringeAnalysis) search(g fringeGrid, rows []int) (fringeCurve, float64) {
	type cand struct {
		c fringeCurve
		s float64
	}
	var taus []float64
	for tm := g.tauLo; tm <= g.tauHi+1e-12; tm += g.tauStep {
		taus = append(taus, tm)
	}
	res := make([]cand, len(taus))
	parallelFor(len(taus), func(_, i int) {
		best := cand{s: math.Inf(-1)}
		for tc := g.tcLo; tc <= g.tcHi+1e-9; tc += g.tcStep {
			for T := g.tLo; T <= g.tHi*1.0001; T *= g.tMul {
				c := fringeCurve{taus[i], tc, T}
				if s, ok := a.score(c, rows); ok && s > best.s {
					best = cand{c, s}
				}
			}
		}
		res[i] = best
	})
	best := cand{s: math.Inf(-1)}
	for _, r := range res {
		if r.s > best.s {
			best = r
		}
	}
	return best.c, best.s
}

// strongest is the best-fitting curve and whether it beats every fit on
// time-shuffled frames by fringeMargin.
func (a *fringeAnalysis) strongest(rng source) (fringeCurve, bool) {
	nf := len(a.z)
	if nf < 2*fringeMinSpan {
		return fringeCurve{}, false
	}
	secs := a.at(nf - 1)
	coarse := fringeGrid{1.5e-3, 20e-3, 0.25e-3, 0, secs, 1, 0.8, fringeMaxT, 1.4}
	rows := make([]int, nf)
	for i := range rows {
		rows[i] = i
	}
	c, s := a.search(coarse, rows)
	if math.IsInf(s, -1) {
		return fringeCurve{}, false
	}
	fine := fringeGrid{
		math.Max(fringeQLo, c.tauMax-0.25e-3), c.tauMax + 0.25e-3, 0.05e-3,
		c.tc - 1, c.tc + 1, 0.25,
		c.T / 1.4, c.T * 1.4, 1.05,
	}
	c, s = a.search(fine, rows)
	null := math.Inf(-1)
	shuf := slices.Clone(rows)
	for range 2 {
		for i := len(shuf) - 1; i > 0; i-- {
			j := int(rng.float() * float64(i+1))
			shuf[i], shuf[j] = shuf[j], shuf[i]
		}
		if _, ns := a.search(coarse, shuf); ns > null {
			null = ns
		}
	}
	return c, s > null+fringeMargin
}

// fringeFill returns noise for s (one channel) that fills the troughs of
// every ground-reflection curve found, within [loHz, hiHz]. From flatLo up to
// loHz, where the ripple was already replaced, it only matches the filled
// level, so the fill leaves no step at loHz. It is nil when none is found.
func fringeFill(s []float64, rate int, flatLo, loHz, hiHz float64, rng source) []float64 {
	var fill []float64
	work := slices.Clone(s)
	for range fringeRounds {
		a := analyzeFringes(work, rate, loHz, hiHz)
		c, ok := a.strongest(rng)
		if !ok {
			break
		}
		add := a.fillCurve(work, c, flatLo, loHz, hiHz, rng)
		if add == nil {
			break
		}
		if fill == nil {
			fill = make([]float64, len(s))
		}
		for i, v := range add {
			fill[i] += v
			work[i] += v
		}
	}
	return fill
}

// fillCurve measures, frame by frame along c, the exact delay, depth and
// phase of the ripple and synthesizes the complementary noise.
func (a *fringeAnalysis) fillCurve(s []float64, c fringeCurve, flatLo, loHz, hiHz float64, rng source) []float64 {
	n, hop, rate := a.n, a.hop, a.rate
	rlo := max(1, freqToBin(loHz, n, rate))
	flo := max(1, min(rlo, freqToBin(flatLo, n, rate)))
	fhi := min(n/2-1, freqToBin(math.Min(hiHz, 0.45*float64(rate)), n, rate))
	binHz := float64(rate) / float64(n)
	type ripple struct {
		tau, g, phase float64
		lift          float64   // power factor added below rlo
		floor         []float64 // smoothed power over [flo, fhi]
	}
	edge := edgeLevels(s, n, hop, rlo-flo, rlo, binHz)
	frames := make(map[int]ripple)
	var sumW2 float64
	for _, w := range hann(n) {
		sumW2 += w * w
	}
	var shape float64 // sum over frames of the second cosine term's sign, see below
	stftAnalyze(s, n, hop, func(f int, spec []complex128) {
		t := a.at(f)
		// The curve is followed out to where its delay drops below
		// fringeTauFill: a receding jet stays loud long after 3T.
		r := c.tauMax / fringeTauFill
		if math.Abs(t-c.tc) > c.T*math.Sqrt(math.Max(0, r*r-1)) {
			return
		}
		tau0 := c.tau(t)
		if tau0 < fringeTauFill || f >= len(a.logs) || a.logs[f] == nil {
			return
		}
		// Refine the delay within 25 %: the curve is symmetric only for a
		// slow source (a jet's approach compresses it; 6.5 ms heard where
		// the fit gave 7.5). The depth and phase come from the first cosine
		// term of the log ripple, 2g cos(2 pi f tau - phase).
		y := a.logs[f]
		best, bestTau := 0.0, tau0
		var bestAcc complex128
		for tau := math.Max(fringeTauFill, tau0*0.75); tau <= tau0*1.25; tau += 0.01e-3 {
			w := -2 * math.Pi * binHz * tau
			p, st := cmplx.Rect(1, w*float64(a.lo)), cmplx.Rect(1, w)
			var acc complex128
			for _, v := range y {
				acc += complex(v, 0) * p
				p *= st
			}
			if m := cmplx.Abs(acc); m > best {
				best, bestTau, bestAcc = m, tau, acc
			}
		}
		// Past 3T the curve is extrapolated: fill only where the ripple
		// stands out, or the fill adds ripple of its own to plain noise.
		if math.Abs(t-c.tc) > 3*c.T {
			q := int(math.Round((bestTau - fringeQLo) / fringeQStep))
			row := a.z[f]
			peak := float32(math.Inf(-1))
			for j := max(0, q-2); j <= min(len(row)-1, q+2); j++ {
				peak = max(peak, row[j])
			}
			if peak < fringeTailZ {
				return
			}
		}
		g := math.Min(fringeMaxG, best/float64(len(y)))
		// One ripple period of mean power is the floor times 1 + g^2.
		pw := make([]float64, fhi-flo+1)
		for b := flo; b <= fhi; b++ {
			pw[b-flo] = real(spec[b])*real(spec[b]) + imag(spec[b])*imag(spec[b])
		}
		half := max(1, int(0.5/(bestTau*binHz)))
		floor := movingMean(pw, half)
		for i := range floor {
			floor[i] /= 1 + g*g
		}
		lift := 0.0
		if f < len(edge.below) && edge.below[f] > 0 {
			rise := edge.above[f] * (1 + g) * (1 + g) / (1 + g*g) / edge.medAbove
			lift = math.Min(fringeMaxLift, math.Max(0, rise/(edge.below[f]/edge.medBelow)-1))
		}
		frames[f] = ripple{bestTau, g, -cmplx.Phase(bestAcc), lift, floor}
		// A reflection's log ripple, log|1 + g e^(-i theta)|^2, has narrow
		// troughs: its second cosine term is -g^2 cos(2 theta), opposite in
		// sign to the first. A voice's harmonics are narrow peaks, the
		// same sign. Projected on the first term's phase doubled, the second
		// is negative for a reflection and positive for a voice.
		if m := cmplx.Abs(bestAcc); m > 0 {
			w := -2 * math.Pi * binHz * 2 * bestTau
			p, st := cmplx.Rect(1, w*float64(a.lo)), cmplx.Rect(1, w)
			var acc2 complex128
			for _, v := range y {
				acc2 += complex(v, 0) * p
				p *= st
			}
			u := bestAcc / complex(m, 0)
			shape += real(acc2*cmplx.Conj(u*u)) / float64(len(y))
		}
	})
	if len(frames) == 0 || shape >= 0 {
		return nil
	}
	white := make([]float64, len(s))
	for i := range white {
		white[i] = rng.signed() * math.Sqrt(3)
	}
	out := make([]float64, len(s))
	stftProcess(white, out, 0, 1, n, hop, func(spec []complex128, f int) {
		r, ok := frames[f]
		for b := 0; b <= n/2; b++ {
			if !ok || b < flo || b > fhi {
				spec[b] = 0
				if b > 0 && b < n/2 {
					spec[n-b] = 0
				}
			}
		}
		if !ok {
			return
		}
		for b := flo; b <= fhi; b++ {
			want := r.floor[b-flo] * (1 + r.g*r.g) * r.lift
			if b >= rlo {
				want = r.floor[b-flo] * 2 * r.g * (1 - math.Cos(2*math.Pi*float64(b)*binHz*r.tau-r.phase))
			}
			gain := math.Sqrt(math.Max(0, want) / sumW2)
			spec[b] *= complex(gain, 0)
			spec[n-b] = cmplx.Conj(spec[b])
		}
	})
	return out
}

// edgeBands holds, per frame, the mean power just below and just above the
// edge where the ripple fill starts (fringeEdgeHz clear of it), with each
// side's typical level over the clip. Below that edge the band was
// replaced at its usual level, so it does not rise with a pass; the fill lifts
// it by as much as the side above rises, or the edge becomes a step that moves
// with the aircraft.
type edgeBands struct {
	below, above       []float64
	medBelow, medAbove float64
}

func edgeLevels(s []float64, n, hop, room, rlo int, binHz float64) edgeBands {
	off, w := int(fringeEdgeHz/binHz), int(2*fringeEdgeHz/binHz)
	var e edgeBands
	if room < off+w || rlo+off+w >= n/2 {
		return e
	}
	nf := frameCount(len(s), n, hop)
	e.below, e.above = make([]float64, nf), make([]float64, nf)
	stftAnalyzeParallel(s, n, hop, func(_, f int, spec []complex128) {
		var lo, hi float64
		for i := range w {
			b, c := spec[rlo-off-w+i], spec[rlo+off+i]
			lo += real(b)*real(b) + imag(b)*imag(b)
			hi += real(c)*real(c) + imag(c)*imag(c)
		}
		e.below[f], e.above[f] = lo, hi
	})
	mb, _ := medianMAD(e.below)
	ma, _ := medianMAD(e.above)
	if mb <= 0 || ma <= 0 {
		return edgeBands{}
	}
	e.medBelow, e.medAbove = mb, ma
	return e
}

func polyAxis(m int) []float64 {
	x := make([]float64, m)
	for j := range x {
		x[j] = float64(j)/float64(max(1, m-1))*2 - 1
	}
	return x
}

// polyDetrend removes the least-squares quartic in x from y: the spectral
// tilt and formant-scale shape, leaving ripples of a few bins or more.
func polyDetrend(x, y []float64) {
	const deg = 5
	var ata [deg][deg + 1]float64
	for i, xv := range x {
		var p [deg]float64
		p[0] = 1
		for k := 1; k < deg; k++ {
			p[k] = p[k-1] * xv
		}
		for r := range deg {
			ata[r][deg] += p[r] * y[i]
			for c := range deg {
				ata[r][c] += p[r] * p[c]
			}
		}
	}
	for c := range deg {
		piv := c
		for r := c + 1; r < deg; r++ {
			if math.Abs(ata[r][c]) > math.Abs(ata[piv][c]) {
				piv = r
			}
		}
		ata[c], ata[piv] = ata[piv], ata[c]
		if ata[c][c] == 0 {
			continue
		}
		for r := range deg {
			if r == c {
				continue
			}
			k := ata[r][c] / ata[c][c]
			for cc := c; cc <= deg; cc++ {
				ata[r][cc] -= k * ata[c][cc]
			}
		}
	}
	var coef [deg]float64
	for r := range deg {
		if ata[r][r] != 0 {
			coef[r] = ata[r][deg] / ata[r][r]
		}
	}
	for i, xv := range x {
		p, v := 1.0, 0.0
		for k := range deg {
			v += coef[k] * p
			p *= xv
		}
		y[i] -= v
	}
}

// addAll adds v (nil is a no-op) to every channel of p.
func addAll(p PCM, v []float64) {
	if v == nil {
		return
	}
	for i, x := range v {
		for c := range p.Channels {
			p.Samples[i*p.Channels+c] += x
		}
	}
}
