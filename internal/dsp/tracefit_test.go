package dsp

import (
	"fmt"
	"math"
	"os"
	"sort"
	"testing"
)

// traceFit is the trace-and-fit attacker of the public ADS-B geolocation
// write-ups: the analyst follows the falling line in the spectrogram, takes the
// flight's track from ADS-B, and for each candidate microphone position solves
// the source pitch in closed form (log f = log f0 + log g, g the Doppler factor
// that position would hear) and keeps the position with the lowest residual in
// cents. The chance check fits the same line played backwards: a pass only
// falls in pitch, so a real one fits far worse reversed, while hum, speech or
// a random wander fits about as well either way.
//
// The track (speed, closest-approach time on the recording's clock) is given;
// the unknowns are the microphone's offset along the flight line and its
// distance from it.

type traceFitResult struct {
	frames       int
	cents, rev   float64 // best forward and reversed residual
	x, d         float64 // best candidate: along-track offset and distance (m)
	reversalRate float64 // rev / cents
}

const (
	traceFitMinSec   = 2.0 // a line shorter than this is not traced
	traceFitReversal = 3.0 // forward must fit this many times better than reversed
	traceFitSpanSec  = 3.0 // candidate along-track offsets: +-this many seconds of flight
	traceFitTrim     = 10  // percent of frames the fit may drop as outliers
	// A real pass on an undefended scene fits within about 20 cents; a line
	// off by a third of a semitone or more is noise that happened to fit.
	traceFitMaxCents = 50.0
	// Within this many metres of the true distance the microphone is placed
	// for practical purposes, however close the source passes.
	traceFitNearM = 5.0
)

// traceRidge follows the harmonic-sum ridge (bestRidge) and returns the time
// and frequency of each frame where it stands above the clip's nine-in-ten
// level. The analyst has the flight's track, so only the frames within
// traceWindow of the heard closest approach count; there the frequency is
// re-read from every harmonic's own peak (refinePitch), since one bin of the
// low harmonics is several percent of the pitch.
func (a curveAttacker) traceRidge(z [][]float64, e emitter, hs []int, t0 float64) (ts, fs []float64) {
	grid := ridgeGrid(e)
	hsum := a.harmonicSum(z, grid, hs)
	bias := cellBias(hsum)
	hopSec := float64(a.hop) / float64(a.rate)
	slope := (1.5 * e.v) * (1.5 * e.v) / (speedOfSound * 0.5 * e.d)
	maxStep := min(40, int(math.Ceil(slope*hopSec/ridgeStep))+1)
	_, path := bestRidge(hsum, bias, maxStep, true)
	off := frameOffset(a.fft, a.hop)
	heardAt := t0 + e.d/speedOfSound
	win := traceWindow(e)
	for f, i := range path {
		if i < 0 || hsum[f][i] <= bias {
			continue
		}
		t := float64(f*a.hop-off+a.fft/2) / float64(a.rate)
		if math.Abs(t-heardAt) > win {
			continue
		}
		ts = append(ts, t)
		fs = append(fs, a.refinePitch(z[f], grid[i], hs))
	}
	return ts, fs
}

// traceWindow is how far from the heard closest approach the trace reaches:
// the pitch has done almost all of its fall within a few d/v of it.
func traceWindow(e emitter) float64 {
	return 3*e.d/e.v + 2
}

// refinePitch reads harmonic 1 from the peak of each harmonic near k*f1
// (log-parabolic interpolation), weighting each by how far it stands out.
func (a curveAttacker) refinePitch(row []float64, f1 float64, hs []int) float64 {
	binHz := float64(a.rate) / float64(a.fft)
	var sw, sl float64
	for _, k := range hs {
		c := float64(k) * f1 / binHz
		lo, hi := max(1, int(c)-2), min(len(row)-2, int(c)+3)
		if lo > hi {
			continue
		}
		b := lo
		for j := lo + 1; j <= hi; j++ {
			if row[j] > row[b] {
				b = j
			}
		}
		if row[b] <= 0 {
			continue
		}
		pos := float64(b)
		if den := row[b-1] - 2*row[b] + row[b+1]; den < 0 {
			pos += math.Max(-0.5, math.Min(0.5, 0.5*(row[b-1]-row[b+1])/den))
		}
		fk := pos * binHz / float64(k)
		if math.Abs(fk/f1-1) > 0.02 {
			continue
		}
		sw += row[b]
		sl += row[b] * math.Log(fk)
	}
	if sw == 0 {
		return f1
	}
	return math.Exp(sl / sw)
}

// cellBias is the nine-in-ten cell level ridgeAttack charges per cell.
func cellBias(hsum [][]float64) float64 {
	var cells []float64
	for _, r := range hsum {
		cells = append(cells, r...)
	}
	if len(cells) == 0 {
		return 0
	}
	return quantile(cells, 0.9)
}

func quantile(x []float64, q float64) float64 {
	s := append([]float64(nil), x...)
	sort.Float64s(s)
	return s[min(len(s)-1, int(q*float64(len(s))))]
}

// dopplerAt is the factor g a microphone at x along the flight line, d from
// it, hears at time t from a source whose closest approach is at t0.
func (e emitter) dopplerAt(t, t0, x float64) float64 {
	tau, r := e.retarded(t, t0, x)
	s := tau - t0
	u := e.along(s) - x
	const h = 1e-3
	vel := (e.along(s+h) - e.along(s-h)) / (2 * h)
	return 1 / (1 + vel*u/(r*speedOfSound))
}

// traceFit fits the traced line at every candidate position around the true
// one (x within +-traceFitSpanSec of flight, d from a quarter to four times
// the truth).
func traceFit(ts, fs []float64, e emitter, t0 float64) traceFitResult {
	res := traceFitResult{frames: len(ts), cents: math.Inf(1), rev: math.Inf(1)}
	if len(ts) < 3 {
		return res
	}
	lf := make([]float64, len(fs))
	lr := make([]float64, len(fs))
	for i, f := range fs {
		lf[i] = math.Log(f)
		lr[len(fs)-1-i] = lf[i]
	}
	lg := make([]float64, len(ts))
	sq := make([]float64, len(ts))
	keep := len(ts) - len(ts)*traceFitTrim/100
	// The analyst drops the worst frames (the line fading into noise at the
	// ends), so f0 is the median and the residual skips the top traceFitTrim%.
	rms := func(l []float64) float64 {
		for i := range l {
			sq[i] = l[i] - lg[i]
		}
		m := median(sq)
		for i := range l {
			r := l[i] - lg[i] - m
			sq[i] = r * r
		}
		sort.Float64s(sq)
		var s float64
		for _, v := range sq[:keep] {
			s += v
		}
		return math.Sqrt(s/float64(keep)) * 1200 / math.Ln2
	}
	span := traceFitSpanSec * e.v
	for xi := -30; xi <= 30; xi++ {
		x := span * float64(xi) / 30
		for di := 0; di <= 24; di++ {
			c := e
			c.d = e.d * math.Pow(16, float64(di)/24) / 4
			for i, t := range ts {
				lg[i] = math.Log(c.dopplerAt(t, t0, x))
			}
			if v := rms(lf); v < res.cents {
				res.cents, res.x, res.d = v, x, c.d
			}
			res.rev = math.Min(res.rev, rms(lr))
		}
	}
	res.reversalRate = res.rev / math.Max(res.cents, 1e-6)
	return res
}

// found is the attacker's verdict: a line long enough to trace, fitting
// within traceFitMaxCents and much better forwards than backwards, that puts
// the microphone within a second of flight along the track and within 25%
// (or traceFitNearM) of its distance.
func (r traceFitResult) found(e emitter, hopSec float64) bool {
	return float64(r.frames)*hopSec >= traceFitMinSec && r.cents <= traceFitMaxCents &&
		r.reversalRate >= traceFitReversal && math.Abs(r.x) <= e.v &&
		math.Abs(r.d-e.d) <= math.Max(0.25*e.d, traceFitNearM)
}

func (r traceFitResult) String() string {
	return fmt.Sprintf("%d frames, %.1f cents (reversed %.1f, ratio %.1f), mic at x %+.0f m d %.0f m",
		r.frames, r.cents, r.rev, r.reversalRate, r.x, r.d)
}

// TestTraceFitAttacker runs the trace-and-fit attacker, given the true flight
// track, on every moving source of the scene matrix.
func TestTraceFitAttacker(t *testing.T) {
	skipShort(t, "trace-fit attacker")
	mc := matrixConfig()
	strict := os.Getenv("NOPPLER_ATTACK_STRICT") != ""
	for _, rate := range mc.rates {
		for _, seed := range mc.seeds {
			for _, spec := range mc.scenes {
				cfg := sceneCfg{rate: rate, secs: mc.secs, seed: seed}
				t.Run(fmt.Sprintf("%s/%d/seed%d", spec.name, rate, seed), func(t *testing.T) {
					t.Parallel()
					full := buildScene(spec, cfg, -1)
					for j, e := range spec.emitters {
						if e.v == 0 {
							continue
						}
						t0 := e.at * cfg.secs
						without := buildScene(spec, cfg, j)
						ca := newCurveAttacker(cfg, e)
						hopSec := float64(ca.hop) / float64(ca.rate)
						attack := func(s []float64, hs []int) traceFitResult {
							ts, fs := ca.traceRidge(ca.zmap(s), e, hs, t0)
							return traceFit(ts, fs, e, t0)
						}
						r := attack(channel(full, 0), attackHarmonics(e, 20, float64(cfg.rate)/2))
						t.Logf("original %s: %v, found %v", e.name, r, r.found(e, hopSec))
						for _, d := range defences(mc.full, int64(seed)*10) {
							hs := attackHarmonics(e, d.lo, d.hi)
							if len(hs) == 0 {
								continue
							}
							ro := attack(channel(quantize16(d.run(full)), 0), hs)
							rc := attack(channel(quantize16(d.run(without)), 0), hs)
							t.Logf("%s %s: %v; control %v", d.name, e.name, ro, rc)
							if ro.found(e, hopSec) && !rc.found(e, hopSec) {
								fail := t.Errorf
								if knownLeaks[d.name+"/"+e.name+"/tracefit"] && !strict {
									fail = func(f string, a ...any) { t.Logf("KNOWN LIMIT: "+f, a...) }
								}
								fail("%s %s: traced line locates the microphone (%v)", d.name, e.name, ro)
							}
						}
					}
				})
			}
		}
	}
}
