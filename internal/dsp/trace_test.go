package dsp

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
)

// Attackers modelled on the public Doppler-to-ADS-B geolocation tools, which
// do not run our template grid:
//
//   - ridgeAttack follows a harmonic-sum ridge frame to frame (Viterbi, falling
//     pitch, free to start and stop) and accepts it only when it beats the
//     same score on time-shuffled frames, so steady speech or hum cannot pass.
//   - fringeAttack ignores tones: hard ground under a passing aircraft adds a
//     delayed copy of its broadband noise, a ripple across the spectrum whose
//     spacing (the cepstrum's quefrency) peaks at closest approach and falls
//     off as tau_max / sqrt(1 + ((t-tc)/T)^2).
//
// Both report a score on the defended scene and on the defended scene
// without the source; a defence fails when the first stands above the second
// or the attacker names the real pass.

// ridgeResult is the best ridge's score, the shuffled-null bar it had to
// clear, and the share of its frames near the true curve.
type ridgeResult struct {
	score, null float64
	onTruth     float64
	from, to    float64 // seconds
}

const (
	ridgeHarmonics = 6
	ridgeStep      = 0.002 // log-frequency step of the f1 grid
	ridgeShuffles  = 12
)

// ridgeGrid is the f1 grid an analyst would scan for this source class.
func ridgeGrid(e emitter) []float64 {
	lo := e.f0 * 0.8 / (1 + 1.5*e.v/speedOfSound)
	hi := e.f0 * 1.2 / (1 - math.Min(0.6, 1.5*e.v/speedOfSound))
	var g []float64
	for f := lo; f <= hi; f *= 1 + ridgeStep {
		g = append(g, f)
	}
	return g
}

// harmonicSum scores each frame and f1 cell by the mean whitened level over
// the harmonics, each the best of three bins.
func (a curveAttacker) harmonicSum(z [][]float64, grid []float64, hs []int) [][]float64 {
	if len(hs) > ridgeHarmonics {
		hs = hs[:ridgeHarmonics]
	}
	out := make([][]float64, len(z))
	for f, row := range z {
		r := make([]float64, len(grid))
		for i, f1 := range grid {
			var s float64
			var n int
			for _, k := range hs {
				b := int(math.Round(float64(k) * f1 * float64(a.fft) / float64(a.rate)))
				if b >= 1 && b < len(row)-1 {
					s += math.Max(row[b-1], math.Max(row[b], row[b+1]))
					n++
				}
			}
			if n > 0 {
				r[i] = s / float64(n)
			}
		}
		out[f] = r
	}
	return out
}

// bestRidge is the highest-scoring path whose pitch only falls (or holds,
// with one cell of jitter), at most maxStep cells a frame. Every cell costs
// bias, so the path grows only along cells that keep standing out, and it
// may start and end anywhere. It returns the score and the path (cell per
// frame, -1 off).
func bestRidge(hsum [][]float64, bias float64, maxStep int, wantPath bool) (float64, []int) {
	if len(hsum) == 0 {
		return 0, nil
	}
	n := len(hsum[0])
	prev := make([]float64, n)
	cur := make([]float64, n)
	var back [][]int32
	if wantPath {
		back = make([][]int32, len(hsum))
	}
	best, bestF, bestI := 0.0, -1, -1
	for f, row := range hsum {
		var bk []int32
		if wantPath {
			bk = make([]int32, n)
		}
		for i := range n {
			from, fv := int32(-1), 0.0
			if f > 0 {
				for j := max(0, i-1); j <= min(n-1, i+maxStep); j++ {
					if prev[j] > fv {
						fv, from = prev[j], int32(j)
					}
				}
			}
			cur[i] = fv + row[i] - bias
			if wantPath {
				bk[i] = from
			}
			if cur[i] > best {
				best, bestF, bestI = cur[i], f, i
			}
		}
		if wantPath {
			back[f] = bk
		}
		prev, cur = cur, prev
	}
	if !wantPath {
		return best, nil
	}
	path := make([]int, len(hsum))
	for i := range path {
		path[i] = -1
	}
	for f, i := bestF, bestI; f >= 0 && i >= 0; f-- {
		path[f] = i
		i = int(back[f][i])
	}
	return best, path
}

func (a curveAttacker) ridgeAttack(z [][]float64, e emitter, hs []int, truth flyParams, seed uint64) ridgeResult {
	grid := ridgeGrid(e)
	hsum := a.harmonicSum(z, grid, hs)
	var cells []float64
	for _, r := range hsum {
		cells = append(cells, r...)
	}
	sort.Float64s(cells)
	// A cell must beat nine in ten cells of the clip to add to a path.
	bias := cells[len(cells)*9/10]
	hopSec := float64(a.hop) / float64(a.rate)
	// Steepest fall of the search range: 1.5x speed at half the distance.
	v, d := 1.5*e.v, 0.5*e.d
	slope := v * v / (speedOfSound * d) // fraction of f per second
	maxStep := min(40, int(math.Ceil(slope*hopSec/ridgeStep))+1)

	score, path := bestRidge(hsum, bias, maxStep, true)
	rng := rand.New(rand.NewPCG(seed, 7))
	var nulls []float64
	shuf := slices.Clone(hsum)
	for range ridgeShuffles {
		rng.Shuffle(len(shuf), func(i, j int) { shuf[i], shuf[j] = shuf[j], shuf[i] })
		s, _ := bestRidge(shuf, bias, maxStep, false)
		nulls = append(nulls, s)
	}
	mean, sd := meanSD(nulls)
	res := ridgeResult{score: score, null: mean + 3*sd, from: -1}
	off := frameOffset(a.fft, a.hop)
	var on, near int
	for f, i := range path {
		if i < 0 {
			continue
		}
		t := float64(f*a.hop-off+a.fft/2) / float64(a.rate)
		if res.from < 0 {
			res.from = t
		}
		res.to = t
		on++
		if math.Abs(grid[i]/heard(truth, t)-1) <= 0.02 {
			near++
		}
	}
	if on > 0 {
		res.onTruth = float64(near) / float64(on)
	}
	return res
}

func meanSD(x []float64) (float64, float64) {
	var m float64
	for _, v := range x {
		m += v
	}
	m /= float64(len(x))
	var s float64
	for _, v := range x {
		s += (v - m) * (v - m)
	}
	return m, math.Sqrt(s / float64(len(x)))
}

// ridgeFound is the attacker's verdict: a ridge above its shuffled null that
// mostly follows the true curve across closest approach.
func (r ridgeResult) found(truth flyParams) bool {
	return r.score > r.null && r.onTruth >= 0.5 && r.from <= truth.t0+1 && r.to >= truth.t0-1
}

// fringe attacker parameters, as one public tool sets them: 0.5 s frames,
// 0.25 s hop, log power over 150-2000 Hz detrended with a quartic, quefrency
// 1.5-60 ms.
const (
	atkLoHz  = 150.0
	atkHiHz  = 2000.0
	atkQLo   = 1.5e-3
	atkQHi   = 60e-3
	atkQStep = 0.05e-3
)

// fringeMap is the per-frame cepstral z-score (median/MAD over quefrency).
func fringeMap(s []float64, rate int) (z [][]float64, fr frames) {
	n := nextPow2(int(0.5 * float64(rate)))
	hop := int(0.25 * float64(rate))
	lo := freqToBin(atkLoHz, n, rate)
	hi := freqToBin(atkHiHz, n, rate)
	binHz := float64(rate) / float64(n)
	nq := int((atkQHi - atkQLo) / atkQStep)
	// Cosine and sine tables per quefrency over the band.
	m := hi - lo + 1
	cosT := make([][]float64, nq)
	sinT := make([][]float64, nq)
	for q := range nq {
		qs := atkQLo + float64(q)*atkQStep
		cosT[q] = make([]float64, m)
		sinT[q] = make([]float64, m)
		for j := range m {
			ph := 2 * math.Pi * float64(lo+j) * binHz * qs
			cosT[q][j], sinT[q][j] = math.Cos(ph), math.Sin(ph)
		}
	}
	x := make([]float64, m)
	for j := range x {
		x[j] = float64(j)/float64(m-1)*2 - 1
	}
	stftAnalyze(s, n, hop, func(_ int, spec []complex128) {
		y := make([]float64, m)
		for j := range y {
			b := lo + j
			y[j] = math.Log(real(spec[b])*real(spec[b]) + imag(spec[b])*imag(spec[b]) + 1e-18)
		}
		detrend4(x, y)
		row := make([]float64, nq)
		for q := range nq {
			var c, si float64
			for j, v := range y {
				c += v * cosT[q][j]
				si += v * sinT[q][j]
			}
			row[q] = math.Hypot(c, si)
		}
		med := median(row)
		dev := make([]float64, nq)
		for q, v := range row {
			dev[q] = math.Abs(v - med)
		}
		mad := 1.4826*median(dev) + 1e-12
		for q := range row {
			row[q] = (row[q] - med) / mad
		}
		z = append(z, row)
	})
	// Speech pitch and room echoes hold one quefrency for the whole clip; a
	// pass moves through them. Remove each quefrency's typical level.
	col := make([]float64, len(z))
	for q := 0; len(z) > 0 && q < len(z[0]); q++ {
		for f := range z {
			col[f] = z[f][q]
		}
		m := median(col)
		for f := range z {
			z[f][q] -= m
		}
	}
	return z, frames{hop: float64(hop) / float64(rate), start: float64(n/2-frameOffset(n, hop)) / float64(rate)}
}

// frames maps a frame index to its centre time.
type frames struct{ hop, start float64 }

func (f frames) at(i int) float64 { return f.start + float64(i)*f.hop }

func median(x []float64) float64 {
	c := slices.Clone(x)
	sort.Float64s(c)
	return c[len(c)/2]
}

// detrend4 removes the least-squares quartic in x from y.
func detrend4(x, y []float64) {
	const deg = 5
	var ata [deg][deg]float64
	var aty [deg]float64
	for i, xv := range x {
		var p [deg]float64
		p[0] = 1
		for k := 1; k < deg; k++ {
			p[k] = p[k-1] * xv
		}
		for r := range deg {
			aty[r] += p[r] * y[i]
			for c := range deg {
				ata[r][c] += p[r] * p[c]
			}
		}
	}
	// Gaussian elimination; the system is small and well conditioned on [-1,1].
	for c := range deg {
		piv := c
		for r := c + 1; r < deg; r++ {
			if math.Abs(ata[r][c]) > math.Abs(ata[piv][c]) {
				piv = r
			}
		}
		ata[c], ata[piv] = ata[piv], ata[c]
		aty[c], aty[piv] = aty[piv], aty[c]
		for r := range deg {
			if r == c || ata[c][c] == 0 {
				continue
			}
			k := ata[r][c] / ata[c][c]
			for cc := range deg {
				ata[r][cc] -= k * ata[c][cc]
			}
			aty[r] -= k * aty[c]
		}
	}
	var coef [deg]float64
	for r := range deg {
		if ata[r][r] != 0 {
			coef[r] = aty[r] / ata[r][r]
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

// fringeFit is a pass's quefrency curve: peak delay, closest approach and
// time scale T (closest distance over speed).
type fringeFit struct{ tauMax, tc, T float64 }

// fringeScore is the mean z along the curve (best of +-0.1 ms) over frames
// where the delay is inside the searched quefrency range and within 3T of
// closest approach; it needs 16 frames.
func fringeScore(z [][]float64, fr frames, secs float64, p fringeFit) (float64, bool) {
	var sum float64
	var n int
	for f, row := range z {
		t := fr.at(f)
		if t < 0 || t > secs || math.Abs(t-p.tc) > 3*p.T {
			continue
		}
		tau := p.tauMax / math.Sqrt(1+math.Pow((t-p.tc)/p.T, 2))
		if tau < atkQLo {
			continue
		}
		q := int(math.Round((tau - atkQLo) / atkQStep))
		best := math.Inf(-1)
		for j := q - 2; j <= q+2; j++ {
			if j >= 0 && j < len(row) {
				best = math.Max(best, row[j])
			}
		}
		if math.IsInf(best, -1) {
			continue
		}
		sum += best
		n++
	}
	if n < 16 {
		return 0, false
	}
	return sum / float64(n), true
}

func fringeAttack(z [][]float64, fr frames, secs float64) (fringeFit, float64) {
	best, bs := fringeFit{}, math.Inf(-1)
	for tm := 2e-3; tm <= 20e-3; tm += 0.1e-3 {
		for tc := 1.0; tc <= secs-1; tc += 0.5 {
			for T := 0.8; T <= 150; T *= 1.25 {
				p := fringeFit{tm, tc, T}
				if s, ok := fringeScore(z, fr, secs, p); ok && s > bs {
					best, bs = p, s
				}
			}
		}
	}
	return best, bs
}

// fringeTruth is the pass's own curve: at closest approach the reflection
// lags by 2*ground*micHeight/(c*d) (r' - r for r >> heights), and the delay
// falls as d/r, so T = d/v.
func (e emitter) fringeTruth(secs float64) fringeFit {
	return fringeFit{tauMax: 2 * e.ground * micHeight / (speedOfSound * e.d), tc: e.at * secs, T: e.d / e.v}
}

func fringeRecovered(got, truth fringeFit) bool {
	return math.Abs(got.tc-truth.tc) <= 1 && math.Abs(got.tauMax/truth.tauMax-1) <= 0.1
}

// The scenes are outdoor clips with little or no talking: speech at the
// matrix's level fills the ripple band and hides the fringes (as one public
// tool reports for livestream commentary), but bird cams and street
// recordings are often quiet.
func fringeEmitter(base emitter, d, broadband float64) emitter {
	e := base
	e.d, e.ground = d, d
	if broadband > 0 {
		e.broadband = broadband
	}
	return e
}

var fringeScenes = []sceneSpec{
	{name: "jet-quiet", emitters: []emitter{fringeEmitter(jetEmitter, 300, 0)}},
	{name: "jet-faint-speech", speech: 0.03, emitters: []emitter{fringeEmitter(jetEmitter, 300, 0)}},
	{name: "prop-quiet", emitters: []emitter{fringeEmitter(propEmitter, 150, 0.02)}},
	{name: "prop-faint-speech", speech: 0.03, emitters: []emitter{fringeEmitter(propEmitter, 150, 0.02)}},
}

// TestFringeAttacker runs the ground-reflection attacker on overhead passes
// with broadband noise.
func TestFringeAttacker(t *testing.T) {
	if testing.Short() {
		t.Skip("fringe attacker skipped in -short")
	}
	mc := matrixConfig()
	secs := math.Max(mc.secs, 40)
	strict := os.Getenv("NOPPLER_ATTACK_STRICT") != ""
	for _, spec := range fringeScenes {
		if !mc.full && strings.HasSuffix(spec.name, "-speech") {
			continue
		}
		for _, seed := range mc.seeds {
			cfg := sceneCfg{rate: 48000, secs: secs, seed: seed}
			t.Run(fmt.Sprintf("%s/seed%d", spec.name, seed), func(t *testing.T) {
				t.Parallel()
				e := spec.emitters[0]
				truth := e.fringeTruth(secs)
				full, without := buildScene(spec, cfg, -1), buildScene(spec, cfg, 0)
				attack := func(p PCM) (fringeFit, float64, float64) {
					z, fr := fringeMap(channel(p, 0), cfg.rate)
					got, s := fringeAttack(z, fr, secs)
					tr, _ := fringeScore(z, fr, secs, truth)
					return got, s, tr
				}
				got, sig, tr := attack(full)
				_, null, _ := attack(without)
				t.Logf("original: best %.2f (truth %.2f) vs %.2f without, picks %+v, truth %+v", sig, tr, null, got, truth)
				if sig < null+0.5 && !fringeRecovered(got, truth) {
					t.Fatalf("fixture too weak: %.2f vs %.2f", sig, null)
				}
				for _, d := range defences(mc.full, int64(seed)*10) {
					out := quantize16(d.run(full))
					ctl := quantize16(d.run(without))
					got, sig, tr := attack(out)
					_, null, _ := attack(ctl)
					t.Logf("%s: best %.2f (truth %.2f) vs %.2f control, picks %+v", d.name, sig, tr, null, got)
					if sig > null+0.5 || fringeRecovered(got, truth) {
						fail := t.Errorf
						if knownLeaks[d.name+"/"+e.name+"/fringe"] && !strict {
							fail = func(f string, a ...any) { t.Logf("KNOWN LIMIT: "+f, a...) }
						}
						fail("%s %s: ground-reflection curve still fits (%.2f vs %.2f control, picks %+v, truth %+v)", d.name, e.name, sig, null, got, truth)
					}
				}
			})
		}
	}
}

// TestRidgeAttacker runs the shuffled-null ridge tracker on every moving
// source of the scene matrix.
func TestRidgeAttacker(t *testing.T) {
	if testing.Short() {
		t.Skip("ridge attacker skipped in -short")
	}
	mc := matrixConfig()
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
						truth := e.params(cfg.secs)
						without := buildScene(spec, cfg, j)
						ca := newCurveAttacker(cfg, e)
						hs := attackHarmonics(e, 20, float64(cfg.rate)/2)
						r := ca.ridgeAttack(ca.zmap(channel(full, 0)), e, hs, truth, seed)
						t.Logf("original %s: ridge %.1f (null %.1f), %.0f%% on the curve, %.1f-%.1f s", e.name, r.score, r.null, 100*r.onTruth, r.from, r.to)
						if !r.found(truth) {
							t.Logf("original %s: ridge attacker does not find it undefended", e.name)
						}
						for _, d := range defences(mc.full, int64(seed)*10) {
							hs := attackHarmonics(e, d.lo, d.hi)
							if len(hs) == 0 {
								continue
							}
							out := channel(quantize16(d.run(full)), 0)
							ctl := channel(quantize16(d.run(without)), 0)
							ro := ca.ridgeAttack(ca.zmap(out), e, hs, truth, seed)
							rc := ca.ridgeAttack(ca.zmap(ctl), e, hs, truth, seed)
							t.Logf("%s %s: ridge %.1f (null %.1f), %.0f%% on the curve, %.1f-%.1f s; control %.1f (null %.1f)", d.name, e.name, ro.score, ro.null, 100*ro.onTruth, ro.from, ro.to, rc.score, rc.null)
							if ro.found(truth) {
								t.Errorf("%s %s: ridge tracker follows the pass (%.1f over null %.1f, %.0f%% on the curve)", d.name, e.name, ro.score, ro.null, 100*ro.onTruth)
							}
						}
					}
				})
			}
		}
	}
}
