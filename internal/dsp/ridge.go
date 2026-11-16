package dsp

import (
	"math"
	"sort"
)

// Pitch following.
//
// The template search assumes a source's own rate holds steady through its
// pass. An engine that revs or eases off bends its lines on top of the
// Doppler curve, and no steady-rate guess lines them up. Here clear lines are
// traced frame to frame with a bounded, smoothly changing slope (a Viterbi
// path), each trace is fitted with a pass whose rate drifts at a constant
// rate, and the fits join the search's candidates. They are judged by the
// same tests as every other guess, so this adds hypotheses, not leniency.

const (
	// ridgeMaxSlope bounds a trace's slope in log bins per frame (a close car
	// bends about 5 per 85 ms frame at its steepest); the slope may change by
	// one bin per frame.
	ridgeMaxSlope = 6
	// ridgeBias is subtracted from every cell a trace crosses, so it only
	// grows along a line that keeps standing out. Among three neighbours the
	// best noise cell averages about 0.5 on the grid (natural log amplitude)
	// and 0.85 on the salience grid (units of its spread).
	ridgeBias         = 0.9
	ridgeSalienceBias = 1.6
	// ridgeMinSec is the shortest trace worth fitting: a pass needs its
	// approach and its recession.
	ridgeMinSec = 2.0
	// The clip is traced in overlapping blocks to bound memory.
	ridgeBlockSec = 20.0
	ridgePerBlock = 6
	ridgeMaskBins = 3
	// ridgeMaxDrift (natural log per second, about 10 %/s) and
	// ridgeDriftStep bound and step a guess's drift.
	ridgeMaxDrift  = 0.1
	ridgeMinDrift  = 0.01
	ridgeExtraZ    = 2.0
	ridgeDriftStep = 0.01
	// ridgeMinF is how much better than a straight drift (an F ratio) the
	// Doppler fit must explain a trace.
	ridgeMinF = 20.0
	// ridgeSideSec of trace is needed on each side of closest approach.
	ridgeSideSec    = 0.75
	ridgeMaxGuesses = 24
)

// Harmonic salience: a source's harmonics all bend by the same factor, so
// summing each frame over the multiples of a candidate fundamental traces the
// whole stack at once, several times clearer than any one harmonic.
const (
	salienceLoHz = 20.0
	salienceHiHz = 500.0
	salienceMaxK = 24
)

// salience is, per frame and candidate fundamental (log bins from
// salienceLoHz), the sum of the grid at the fundamental's multiples inside
// the grid's band, divided by the square root of their count so noise has
// the same spread at every fundamental. A fundamental needs three multiples
// in the band.
func (g *dopGrid) salience() [][]float32 {
	np := int(math.Log(salienceHiHz/salienceLoHz) / dopLogStep)
	type tap struct{ j []int }
	taps := make([]tap, np)
	for p := range taps {
		f0 := salienceLoHz * math.Exp(float64(p)*dopLogStep)
		for k := 1; k <= salienceMaxK; k++ {
			j := int(math.Round(math.Log(float64(k)*f0/g.loHz) / dopLogStep))
			if j >= 1 && j+1 < g.nlog {
				taps[p].j = append(taps[p].j, j)
			}
		}
	}
	out := make([][]float32, len(g.z))
	for f, row := range g.z {
		s := make([]float32, np)
		for p, tp := range taps {
			if len(tp.j) < 3 {
				continue
			}
			var sum float32
			for _, j := range tp.j {
				sum += max(row[j-1], row[j], row[j+1])
			}
			s[p] = sum / float32(math.Sqrt(float64(len(tp.j))))
		}
		out[f] = s
	}
	// Taking the best of three bins per multiple lifts noise, by more where
	// there are more multiples, so each fundamental is put on the scale of its
	// own noise: median 0, robust spread 1, the scale ridgeSalienceBias uses.
	col := make([]float64, len(out))
	for p := 0; p < np; p++ {
		for f := range out {
			col[f] = float64(out[f][p])
		}
		med, spread := medianSpread(col)
		if spread == 0 {
			continue
		}
		for f := range out {
			out[f][p] = float32((float64(out[f][p]) - med) / spread)
		}
	}
	return out
}

// snapDrift treats a drift under ridgeMinDrift as none. A slight drift buys
// a guess nearly nothing in fit but lets it settle off the true speed and
// distance, so the cleared curve misses the source and its remains read as a
// second pass.
func snapDrift(d float64) float64 {
	if math.Abs(d) < ridgeMinDrift {
		return 0
	}
	return d
}

// extraZ is the margin a guess with drift needs over the usual bar. Drift
// is one more thing the guess can bend to fit, so slow pitch movement such as
// a voice's intonation fits it more easily. Measured: a drifting voice-like
// comb reached z 9.5, drifting engines 11.1 and up.
func (g dopGuess) extraZ() float64 {
	if g.drift == 0 {
		return 0
	}
	return ridgeExtraZ
}

// ridge is one traced line: frame times and log-frequency positions
// (natural log, relative to the grid's lowest frequency).
type ridge struct {
	t, y []float64
}

// ridgeGuesses traces the grid's clear lines and returns the passes their
// shapes fit.
func (g *dopGrid) ridgeGuesses() []dopGuess {
	if len(g.z) == 0 || len(g.frameT) < 2 {
		return nil
	}
	frameSec := g.frameT[1] - g.frameT[0]
	block := max(int(ridgeBlockSec/frameSec), 1)
	type job struct {
		rows       [][]float32
		bias       float32
		start, end int
	}
	var jobs []job
	for k, rows := range [][][]float32{g.salience(), g.z} {
		bias := float32(ridgeBias)
		if k == 0 {
			bias = ridgeSalienceBias
		}
		for start := 0; start < len(rows); start += block / 2 {
			end := min(len(rows), start+block)
			jobs = append(jobs, job{rows, bias, start, end})
			if end == len(rows) {
				break
			}
		}
	}
	// Blocks are traced in parallel and their proposals merged in block
	// order, so the result does not depend on scheduling.
	fits := make([][]dopGuess, len(jobs))
	parallelFor(len(jobs), func(_, i int) {
		j := jobs[i]
		for _, r := range traceBlock(j.rows, g.frameT, j.start, j.end, frameSec, j.bias) {
			if gs, ok := fitRidge(r, frameSec); ok {
				fits[i] = append(fits[i], gs)
			}
		}
	})
	var out []dopGuess
	for _, f := range fits {
		for _, gs := range f {
			if !nearGuess(out, gs) {
				out = append(out, gs)
			}
		}
	}
	if len(out) > ridgeMaxGuesses {
		out = out[:ridgeMaxGuesses]
	}
	return out
}

func nearGuess(have []dopGuess, gs dopGuess) bool {
	for _, h := range have {
		if math.Abs(h.t0-gs.t0) < 0.5 && math.Abs(math.Log(h.beta/gs.beta)) < 0.2 && math.Abs(h.drift-gs.drift) < ridgeDriftStep {
			return true
		}
	}
	return false
}

// traceBlock extracts up to ridgePerBlock traces from frames [from, to).
// States are (bin, slope); a trace may start and end anywhere.
func traceBlock(rows [][]float32, frameT []float64, from, to int, frameSec float64, bias float32) []ridge {
	nf, nl := to-from, len(rows[0])
	const ns = 2*ridgeMaxSlope + 1
	minFrames := int(ridgeMinSec / frameSec)
	if nf < minFrames {
		return nil
	}
	masked := make([]bool, nf*nl)
	score := make([]float32, nf*nl*ns)
	// back holds the previous slope's offset (-1, 0, 1), or startMark.
	const startMark = int8(2)
	back := make([]int8, nf*nl*ns)
	idx := func(f, j, s int) int { return (f*nl+j)*ns + s }
	var out []ridge
	// Each frame's best cell, so a pass after masking recomputes only the
	// frames from the first masked one on; earlier scores cannot change.
	frameBest := make([]float32, nf)
	frameBestI := make([]int, nf)
	start := 0
	for range ridgePerBlock {
		for f := start; f < nf; f++ {
			fb, fbi := float32(0), -1
			row := rows[from+f]
			for j := 0; j < nl; j++ {
				c := row[j] - bias
				if masked[f*nl+j] {
					c = -bias * 4
				}
				for s := 0; s < ns; s++ {
					slope := s - ridgeMaxSlope
					prev, b := float32(0), startMark
					if pj := j - slope; f > 0 && pj >= 0 && pj < nl {
						for d := -1; d <= 1; d++ {
							ps := s + d
							if ps < 0 || ps >= ns {
								continue
							}
							if v := score[idx(f-1, pj, ps)]; v > prev {
								prev, b = v, int8(d)
							}
						}
					}
					v := prev + c
					i := idx(f, j, s)
					score[i], back[i] = v, b
					if v > fb {
						fb, fbi = v, i
					}
				}
			}
			frameBest[f], frameBestI[f] = fb, fbi
		}
		bestV, bestI := float32(0), -1
		for f := range nf {
			if frameBest[f] > bestV {
				bestV, bestI = frameBest[f], frameBestI[f]
			}
		}
		if bestI < 0 {
			break
		}
		f, j, s := bestI/(nl*ns), (bestI/ns)%nl, bestI%ns
		var r ridge
		for {
			r.t = append(r.t, frameT[from+f])
			r.y = append(r.y, float64(j)*dopLogStep)
			b := back[idx(f, j, s)]
			if b == startMark || f == 0 {
				break
			}
			j -= s - ridgeMaxSlope
			s += int(b)
			f--
		}
		// Mask the trace so the next pass of the block finds another line.
		start = nf
		for k, t := range r.t {
			ff := int(math.Round((t - frameT[from]) / frameSec))
			start = max(0, min(start, ff))
			jj := int(math.Round(r.y[k] / dopLogStep))
			for d := -ridgeMaskBins; d <= ridgeMaskBins; d++ {
				if q := jj + d; ff >= 0 && ff < nf && q >= 0 && q < nl {
					masked[ff*nl+q] = true
				}
			}
		}
		if len(r.t) < minFrames {
			continue
		}
		// Traced backwards; put it in time order.
		for a, b := 0, len(r.t)-1; a < b; a, b = a+1, b-1 {
			r.t[a], r.t[b] = r.t[b], r.t[a]
			r.y[a], r.y[b] = r.y[b], r.y[a]
		}
		out = append(out, r)
	}
	return out
}

var (
	ridgeBetas = geomRange(dopMinBeta, 0.4, 28)
	ridgeTaus  = geomRange(0.25, dopMaxTau, 24)
)

func geomRange(lo, hi float64, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = lo * math.Pow(hi/lo, float64(i)/float64(n-1))
	}
	return out
}

// fitRidge fits a trace with a pass whose source rate drifts linearly in log
// frequency: y = c + drift*(t-t0) + ln doppler(t). It keeps the fit that
// explains the trace best beyond a straight drift, and accepts it when that
// gain is clear and the pass bends enough to count.
func fitRidge(r ridge, frameSec float64) (dopGuess, bool) {
	gs, f := fitRidgeF(r, frameSec)
	return gs, f >= ridgeMinF
}

// fitRidgeF is fitRidge's best fit and its F ratio.
func fitRidgeF(r ridge, frameSec float64) (dopGuess, float64) {
	n := len(r.t)
	// Closest approach is where the trace falls fastest: candidates within
	// 2 s of the steepest smoothed slope.
	w := max(1, int(0.25/frameSec))
	steep, at := 0.0, -1
	for k := w; k+w < n; k++ {
		if sl := (r.y[k+w] - r.y[k-w]) / (r.t[k+w] - r.t[k-w]); sl < steep {
			steep, at = sl, k
		}
	}
	if at < 0 {
		return dopGuess{}, 0
	}
	side := int(ridgeSideSec / frameSec)
	quant := dopLogStep * dopLogStep / 12
	var best dopGuess
	bestF := 0.0
	for k := max(side, at-int(2/frameSec)); k < min(n-side, at+int(2/frameSec)); k += 2 {
		t0 := r.t[k]
		for _, tau := range ridgeTaus {
			h := dopGuess{tau: tau}.halfSpan()
			lo := sort.SearchFloat64s(r.t, t0-h)
			hi := sort.SearchFloat64s(r.t, t0+h+1e-9)
			if k-lo < side || hi-k < side {
				continue
			}
			m := float64(hi - lo)
			sse0 := lineSSE(r.t[lo:hi], r.y[lo:hi], t0) + m*quant
			for _, beta := range ridgeBetas {
				gs := dopGuess{beta: beta, tau: tau, t0: t0}
				if gs.swing() < dopMinSwing {
					continue
				}
				drift, sse := lineFit(r.t[lo:hi], r.y[lo:hi], t0, gs)
				sse += m * quant
				if math.Abs(drift) > ridgeMaxDrift || m <= 5 {
					continue
				}
				f := ((sse0 - sse) / 2) / (sse / (m - 4))
				if f > bestF {
					gs.drift = drift
					best, bestF = gs, f
				}
			}
		}
	}
	return best, bestF
}

// lineFit fits y - ln doppler(t) with c + drift*(t-t0) and returns the drift
// and the squared error.
func lineFit(t, y []float64, t0 float64, gs dopGuess) (float64, float64) {
	return lineFitWith(t, y, t0, func(x float64) float64 { return math.Log(gs.doppler(x)) })
}

// lineSSE is the squared error of a straight line through (t, y).
func lineSSE(t, y []float64, t0 float64) float64 {
	_, sse := lineFitWith(t, y, t0, func(float64) float64 { return 0 })
	return sse
}

func lineFitWith(t, y []float64, t0 float64, model func(float64) float64) (float64, float64) {
	n := float64(len(t))
	var sx, sr, sxx, sxr float64
	res := make([]float64, len(t))
	for i := range t {
		x := t[i] - t0
		res[i] = y[i] - model(t[i])
		sx += x
		sr += res[i]
		sxx += x * x
		sxr += x * res[i]
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return 0, math.Inf(1)
	}
	d := (n*sxr - sx*sr) / den
	c := (sr - d*sx) / n
	var sse float64
	for i := range t {
		e := res[i] - c - d*(t[i]-t0)
		sse += e * e
	}
	return d, sse
}
