package dsp

import "math"

// passSpan is the speed and distance range of a pass: every speed, distance
// and source-pitch drift whose curve fits the recording nearly as well as
// the best one. A pass heard for a second or two, or faintly, fits a wide
// range, and the best fit alone then reads as more precise than it is.
type passSpan struct {
	vLo, vHi, dLo, dHi float64
}

// A fit within spanMarginZ (in the search's noise spreads) of the best counts
// as just as good. The drift values cover an engine easing off or speeding
// up by up to ~6 % a second while it passes, which can bend its pitch as much
// as Doppler does.
const spanMarginZ = 2.0

var (
	spanBetas    = geomRange(0.008, 0.45, 26)
	spanTaus     = geomRange(0.04, dopMaxTau, 20)
	spanSlowTaus = geomRange(slowTaus[0], slowMaxTau, 20)
	spanDrifts   = []float64{-0.06, -0.03, 0, 0.03, 0.06}
)

// passRange scans speed, distance and drift around a found pass, letting the
// closest-approach time settle for each, and returns the range of the fits
// that score within spanMarginZ of the best.
func (g *dopGrid) passRange(found dopGuess) passSpan {
	v, d := found.beta*speedOfSound, found.tau*found.beta*speedOfSound
	span := passSpan{v, v, d, d}
	if g.zOf == nil || len(g.frameT) == 0 {
		return span
	}
	avg := make([]float64, g.nlog)
	cnt := make([]int, g.nlog)
	eval := func(gs dopGuess) float64 {
		g.realign(gs, avg, cnt)
		return quickScore(avg, cnt)
	}
	frameSec := float64(g.hop) / float64(g.rate)
	var fits []dopGuess
	var zs []float64
	best := g.zOf(dopGuess{beta: found.beta, tau: found.tau, t0: found.t0, drift: found.drift, long: found.long, score: eval(found)})
	taus, drifts := spanTaus, spanDrifts
	if g.long {
		// An aircraft cruising past holds its engine speed.
		taus, drifts = spanSlowTaus, []float64{0}
	}
	for _, drift := range drifts {
		for _, beta := range spanBetas {
			for _, tau := range taus {
				gs := dopGuess{beta: beta, tau: tau, t0: found.t0, drift: drift, long: g.long}
				if gs.swing() < dopMinSwing {
					continue
				}
				gs.score = eval(gs)
				dt, reach := math.Max(frameSec, math.Min(0.5, tau/2)), 1.5
				if g.long {
					// Seen in part, a slow pass's closest approach can sit
					// anywhere over tens of seconds.
					dt, reach = math.Max(frameSec, tau/4), slowHalfSpan/3
				}
				for range 4 {
					for _, step := range []float64{-dt, dt} {
						for {
							n := gs
							n.t0 += step
							if math.Abs(n.t0-found.t0) > reach {
								break
							}
							if n.score = eval(n); n.score <= gs.score {
								break
							}
							gs = n
						}
					}
					dt = math.Max(frameSec/2, dt/2)
				}
				z := g.zOf(gs)
				best = math.Max(best, z)
				fits = append(fits, gs)
				zs = append(zs, z)
			}
		}
	}
	for i, f := range fits {
		if zs[i] < best-spanMarginZ {
			continue
		}
		fv := f.beta * speedOfSound
		fd := f.tau * fv
		span.vLo, span.vHi = math.Min(span.vLo, fv), math.Max(span.vHi, fv)
		span.dLo, span.dHi = math.Min(span.dLo, fd), math.Max(span.dHi, fd)
	}
	return span
}
