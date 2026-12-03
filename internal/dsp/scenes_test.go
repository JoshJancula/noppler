package dsp

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
)

// Attacker matrix over realistic sources. Each scene is built physically: a
// source radiating fixed harmonics moves past one or two microphones, and the
// received signal is the emitted waveform at the retarded time, so Doppler
// shift, loudness swell and inter-microphone delay all come out of the
// geometry. Three attackers run on every defended output:
//   - a Doppler curve fit with the source class known (f0 range, harmonics),
//     looking for the curve with the most energy and, since a removal can
//     leave a trough instead, the one with the least,
//   - a clip-averaged long-window line search at the approach and recede
//     frequencies (their ratio gives the speed),
//   - a mains comb search when the scene has grid hum.
//
// The default run is a short 48 kHz subset. NOPPLER_ATTACK=full runs every
// scene at 44.1 and 48 kHz, 60 s clips, three seeds and the warp strategy.
// NOPPLER_AAC=1 also sends every defended output through the AAC encoder the
// pipeline uses (needs ffmpeg on PATH or the noppler:local image).

const micSpacing = 0.15 // metres; a phone's two microphones

type emitter struct {
	name      string
	f0        float64
	ks        []int
	amp       float64 // k=1 amplitude at closest approach
	tilt      float64 // amplitude ratio between successive harmonics
	v, d      float64 // speed (0 = hovering) and closest distance
	at        float64 // closest approach as a fraction of the clip
	broadband float64 // radiated noise amplitude at closest approach
	// accel (m/s^2) changes the speed through the pass (v is the speed at
	// closest approach); drift scales the engine's rate by 1+drift per second
	// from closest approach, as when revving or changing gear.
	accel, drift float64
	// ground is the source's height over hard ground; above zero the
	// microphone (micHeight up) also hears the ground reflection, whose delay
	// behind the direct sound draws a moving comb across broadband noise.
	ground float64
}

const (
	micHeight  = 1.5
	groundGain = 0.9
)

func (e emitter) params(secs float64) flyParams {
	return flyParams{f0: e.f0, v: e.v, d: e.d, t0: e.at * secs}
}

type sceneSpec struct {
	name     string
	speech   float64 // amplitude of the speaker near the phone
	emitters []emitter
	mains    float64 // per-harmonic amplitude of a 60 Hz grid comb
}

func ks(from, to int) []int {
	var out []int
	for k := from; k <= to; k++ {
		out = append(out, k)
	}
	return out
}

var (
	propEmitter  = emitter{name: "prop", f0: 110, ks: ks(1, 12), amp: 0.012, tilt: 0.92, v: 45, d: 60, at: 0.5}
	heliEmitter  = emitter{name: "heli", f0: 17, ks: ks(1, 30), amp: 0.014, tilt: 0.93, v: 35, d: 80, at: 0.5, broadband: 0.01}
	jetEmitter   = emitter{name: "jet", f0: 1300, ks: ks(1, 3), amp: 0.006, tilt: 0.6, v: 120, d: 300, at: 0.5, broadband: 0.03}
	carEmitter   = emitter{name: "car", f0: 45, ks: ks(1, 16), amp: 0.03, tilt: 0.9, v: 22, d: 10, at: 0.5, broadband: 0.03}
	hoverEmitter = emitter{name: "drone", f0: 190, ks: ks(1, 15), amp: 0.006, tilt: 0.85, d: 40}
)

var sceneSpecs = []sceneSpec{
	{name: "helicopter", speech: 0.15, emitters: []emitter{heliEmitter}},
	{name: "car", speech: 0.15, emitters: []emitter{carEmitter}},
	{name: "jet", speech: 0.15, emitters: []emitter{jetEmitter}},
	{name: "prop-indoor", speech: 0.15, emitters: []emitter{propEmitter}, mains: 0.0025},
	{name: "overlap", speech: 0.15, emitters: []emitter{
		func() emitter { e := propEmitter; e.at = 0.3; return e }(),
		func() emitter { e := carEmitter; e.at = 0.7; return e }(),
	}},
	{name: "hover", speech: 0.15, emitters: []emitter{hoverEmitter}},
}

type sceneCfg struct {
	rate   int
	secs   float64
	seed   uint64
	stereo bool
}

// retarded returns the emission time for a sound heard at time t by a
// microphone at x along the flight line.
// along is the distance travelled s seconds after closest approach. With
// accel the speed changes linearly but never drops below 2 m/s, so a braking
// source does not reverse.
func (e emitter) along(s float64) float64 {
	if e.accel == 0 {
		return e.v * s
	}
	const floor = 2.0
	// sStop is when the speed reaches the floor (before t0 when
	// accelerating, after when braking).
	sStop := (floor - e.v) / e.accel
	if (e.accel > 0 && s < sStop) || (e.accel < 0 && s > sStop) {
		return e.v*sStop + 0.5*e.accel*sStop*sStop + floor*(s-sStop)
	}
	return e.v*s + 0.5*e.accel*s*s
}

func (e emitter) retarded(t, t0, x float64) (tau, r float64) {
	return e.retardedPath(t, t0, x, 0)
}

// retardedPath is retarded for a path extra square metres longer in r^2: the
// ground reflection's image source adds 4*ground*micHeight.
func (e emitter) retardedPath(t, t0, x, extra float64) (tau, r float64) {
	tau = t - math.Sqrt(e.d*e.d+extra)/speedOfSound
	for range 4 {
		u := e.along(tau-t0) - x
		r = math.Sqrt(e.d*e.d + u*u + extra)
		tau = t - r/speedOfSound
	}
	return tau, r
}

// render adds the emitter as heard by a microphone at x to dst.
func (e emitter) render(dst []float64, cfg sceneCfg, x float64, rng *rand.Rand) {
	t0 := e.at * cfg.secs
	phases := make([]float64, len(e.ks))
	amps := make([]float64, len(e.ks))
	for i, k := range e.ks {
		phases[i] = rng.Float64() * 2 * math.Pi
		amps[i] = e.amp * math.Pow(e.tilt, float64(k-1))
	}
	var noise []float64
	pad := 4 * cfg.rate
	if e.broadband > 0 {
		noise = make([]float64, len(dst)+2*pad)
		for i := range noise {
			noise[i] = rng.NormFloat64()
		}
	}
	rate := float64(cfg.rate)
	nyq := rate / 2
	type path struct{ extra, gain float64 }
	paths := []path{{0, 1}}
	if e.ground > 0 {
		paths = append(paths, path{4 * e.ground * micHeight, groundGain})
	}
	for i := range dst {
		for _, pa := range paths {
			tau, r := e.retardedPath(float64(i)/rate, t0, x, pa.extra)
			g := pa.gain * e.d / r
			// Engine cycles emitted by tau, with the rate drifting from t0.
			cyc := tau + 0.5*e.drift*(tau-t0)*(tau-t0)
			var v float64
			for j, k := range e.ks {
				if float64(k)*e.f0*1.5 >= nyq {
					break
				}
				v += amps[j] * math.Sin(2*math.Pi*float64(k)*e.f0*cyc+phases[j])
			}
			if noise != nil {
				p := tau*rate + float64(pad)
				n := int(p)
				if n >= 0 && n+1 < len(noise) {
					fr := p - float64(n)
					v += e.broadband * ((1-fr)*noise[n] + fr*noise[n+1])
				}
			}
			dst[i] += g * v
		}
	}
}

// buildScene renders speech, microphone noise, optional mains hum and the
// emitters except the one at index skip (-1 keeps all).
func buildScene(spec sceneSpec, cfg sceneCfg, skip int) PCM {
	chans := 1
	mics := []float64{0}
	if cfg.stereo {
		chans = 2
		mics = []float64{-micSpacing / 2, micSpacing / 2}
	}
	n := int(cfg.secs * float64(cfg.rate))
	speech := sceneSpeech(cfg.rate, cfg.secs, spec.speech, cfg.seed)
	out := PCM{SampleRate: cfg.rate, Channels: chans, Samples: make([]float64, n*chans)}
	for c, x := range mics {
		ch := make([]float64, n)
		rng := rand.New(rand.NewPCG(cfg.seed, uint64(100+c)))
		for i := range ch {
			ch[i] = speech[i] + 0.02*rng.NormFloat64()
		}
		if spec.mains > 0 {
			addMains(ch, cfg.rate, spec.mains)
		}
		for j, e := range spec.emitters {
			// Same seed per emitter on every channel, so the channels hear one
			// source, not two.
			erng := rand.New(rand.NewPCG(cfg.seed, uint64(200+j)))
			if j != skip {
				e.render(ch, cfg, x, erng)
			}
		}
		for i, v := range ch {
			out.Samples[i*chans+c] = v
		}
	}
	return out
}

func addMains(s []float64, rate int, amp float64) {
	for m := 5; m <= 50; m++ {
		phase := 0.0
		for i := range s {
			t := float64(i) / float64(rate)
			grid := 60 + 0.05*math.Sin(2*math.Pi*t/7)
			phase += 2 * math.Pi * float64(m) * grid / float64(rate)
			s[i] += amp * math.Sin(phase)
		}
	}
}

// curveAttacker is the Doppler fit at a resolution suited to slow rotors.
type curveAttacker struct {
	rate, fft, hop int
	secs           float64
}

// newCurveAttacker picks the window an analyst would for this source: at
// least eight bins between harmonics, between ~0.17 s and ~0.7 s.
func newCurveAttacker(cfg sceneCfg, e emitter) curveAttacker {
	r := float64(cfg.rate)
	n := nextPow2(int(8 * r / e.f0))
	n = max(n, nextPow2(int(0.17*r)))
	n = min(n, nextPow2(int(0.68*r)))
	return curveAttacker{rate: cfg.rate, fft: n, hop: n / 4, secs: cfg.secs}
}

const fitHalfSpan = 6.0 // seconds either side of the closest approach

func (a curveAttacker) t0Step() float64 {
	if a.secs > 20 {
		return 1
	}
	return 0.5
}

func (a curveAttacker) zmap(s []float64) [][]float64 {
	var z [][]float64
	nb := a.fft/2 + 1
	w := make([]float64, 61)
	stftAnalyze(s, a.fft, a.hop, func(_ int, spec []complex128) {
		row := make([]float64, nb)
		for b := range row {
			row[b] = math.Log(math.Hypot(real(spec[b]), imag(spec[b])) + 1e-9)
		}
		med := make([]float64, nb)
		for b := range med {
			lo, hi := max(0, b-30), min(nb, b+31)
			w = append(w[:0], row[lo:hi]...)
			med[b] = median(w)
		}
		for b := range row {
			row[b] -= med[b]
		}
		z = append(z, row)
	})
	// Then remove each bin's typical level over the clip: speech and steady
	// hum fill their bins most of the time, a passing source only briefly.
	col := make([]float64, len(z))
	for b := 0; b < nb; b++ {
		for f := range z {
			col[f] = z[f][b]
		}
		m := median(col)
		for f := range z {
			z[f][b] -= m
		}
	}
	return z
}

// heard is the frequency of harmonic 1 heard at time t, from the source's
// position when it emitted the sound.
func heard(p flyParams, t float64) float64 {
	e := emitter{v: p.v, d: p.d}
	tau, r := e.retarded(t, p.t0, 0)
	u := p.v * (tau - p.t0)
	return p.f0 / (1 + p.v*u/r/speedOfSound)
}

func (a curveAttacker) fit(z [][]float64, p flyParams, harmonics []int) float64 {
	off := frameOffset(a.fft, a.hop)
	var sum float64
	var cnt int
	for f, row := range z {
		t := float64(f*a.hop-off+a.fft/2) / float64(a.rate)
		// An analyst crops to the event; on a long clip, frames far from the
		// pass would only dilute the score.
		if t < 0 || t > a.secs || math.Abs(t-p.t0) > fitHalfSpan {
			continue
		}
		f1 := heard(p, t)
		for _, k := range harmonics {
			b := int(math.Round(float64(k) * f1 * float64(a.fft) / float64(a.rate)))
			if b >= 1 && b < len(row)-1 {
				sum += math.Max(row[b-1], math.Max(row[b], row[b+1]))
				cnt++
			}
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

// attackHarmonics are the (at most 12) lowest harmonics whose whole Doppler
// range stays inside [lo, hi]: what an analyst would pick after seeing which
// band the defence kept.
func attackHarmonics(e emitter, lo, hi float64) []int {
	var out []int
	for _, k := range e.ks {
		f := float64(k) * e.f0
		if f/(1+e.v/speedOfSound) >= lo && f/(1-e.v/speedOfSound) <= hi {
			out = append(out, k)
		}
		if len(out) == 12 {
			break
		}
	}
	return out
}

// recovered reports whether a fit names the real pass: f0 within 5%, speed
// within 25%, closest approach within a second.
func recovered(got, truth flyParams) bool {
	return math.Abs(got.f0/truth.f0-1) <= 0.05 && math.Abs(got.v/truth.v-1) <= 0.25 && math.Abs(got.t0-truth.t0) <= 1
}

// attack searches around the source class: f0 within 20%, speed within 50%,
// distance within 2x, closest approach anywhere in the clip.
func (a curveAttacker) attack(z [][]float64, e emitter, harmonics []int) (flyParams, float64) {
	best, bs := flyParams{}, math.Inf(-1)
	for fs := 0.8; fs <= 1.2001; fs += 0.04 {
		for _, vs := range []float64{0.5, 0.75, 1, 1.25, 1.5} {
			for _, ds := range []float64{0.5, 1, 2} {
				for t0 := 0.5; t0 <= a.secs-0.5; t0 += a.t0Step() {
					p := flyParams{f0: e.f0 * fs, v: e.v * vs, d: e.d * ds, t0: t0}
					if s := a.fit(z, p, harmonics); s > bs {
						best, bs = p, s
					}
				}
			}
		}
	}
	return best, bs
}

// attackLow is attack looking for the emptiest curve instead: a removal that
// leaves less than the background along the curve gives the pass away as a
// trough. Closest approach is kept where at least half the fit window is in
// the clip, since a cropped window's score is noisier and its extremes
// meaningless.
func (a curveAttacker) attackLow(z [][]float64, e emitter, harmonics []int) (flyParams, float64) {
	best, bs := flyParams{}, math.Inf(1)
	for fs := 0.8; fs <= 1.2001; fs += 0.04 {
		for _, vs := range []float64{0.5, 0.75, 1, 1.25, 1.5} {
			for _, ds := range []float64{0.5, 1, 2} {
				for t0 := fitHalfSpan / 2; t0 <= a.secs-fitHalfSpan/2; t0 += a.t0Step() {
					p := flyParams{f0: e.f0 * fs, v: e.v * vs, d: e.d * ds, t0: t0}
					if s := a.fit(z, p, harmonics); s < bs {
						best, bs = p, s
					}
				}
			}
		}
	}
	return best, bs
}

// avgProminence is the clip-averaged magnitude at hz over the median of the
// surrounding bins in dB, with a ~0.7 s window.
func avgProminence(s []float64, rate int, hz float64) float64 {
	n := nextPow2(int(0.68 * float64(rate)))
	avg := make([]float64, n/2+1)
	stftAnalyze(s, n, n/2, func(_ int, spec []complex128) {
		for b := range avg {
			avg[b] += math.Hypot(real(spec[b]), imag(spec[b]))
		}
	})
	b := int(math.Round(hz * float64(n) / float64(rate)))
	if b < 2 || b+2 >= len(avg) {
		return 0
	}
	peak := math.Max(avg[b], math.Max(avg[b-1], avg[b+1]))
	var nb []float64
	for k := b - 60; k <= b+60; k++ {
		if k < 1 || k >= len(avg) || (k >= b-3 && k <= b+3) {
			continue
		}
		nb = append(nb, avg[k])
	}
	return 20 * math.Log10(peak/(median(nb)+1e-12))
}

// steadyFreqs are the frequencies a source holds for seconds at a time: the
// approach and recede asymptotes of a pass, or the rest frequency of a hover.
func (e emitter) steadyFreqs() []float64 {
	var out []float64
	for _, k := range e.ks {
		f := float64(k) * e.f0
		if e.v == 0 {
			out = append(out, f)
			continue
		}
		out = append(out, f/(1-e.v/speedOfSound), f/(1+e.v/speedOfSound))
	}
	return out
}

// worstLine is the most prominent steady emitter line inside [lo, hi].
func worstLine(s []float64, rate int, e emitter, lo, hi float64) (float64, float64) {
	worst, at := math.Inf(-1), 0.0
	for _, f := range e.steadyFreqs() {
		if f < lo || f > hi {
			continue
		}
		if p := avgProminence(s, rate, f); p > worst {
			worst, at = p, f
		}
	}
	return worst, at
}

// worstExcessLine is worstLine, but judged against the defended control: a
// frequency where speech or noise alone already peaks tells the analyst
// nothing about the source. It returns the most prominent emitter line whose
// prominence exceeds the control's at the same frequency by the widest
// margin, with both values.
func worstExcessLine(out, ctl []float64, rate int, e emitter, lo, hi float64) (after, at, without float64) {
	best := math.Inf(-1)
	for _, f := range e.steadyFreqs() {
		if f < lo || f > hi {
			continue
		}
		p, c := avgProminence(out, rate, f), avgProminence(ctl, rate, f)
		if score := math.Min(p, p-c+4); score > best {
			best, after, at, without = score, p, f, c
		}
	}
	return after, at, without
}

func mainsMean(s []float64, rate int, from, to int) float64 {
	var sum float64
	for m := from; m <= to; m++ {
		sum += avgProminence(s, rate, float64(m)*60)
	}
	return sum / float64(to-from+1)
}

// quantize16 rounds to 16-bit PCM, as the pipeline writes it.
func quantize16(p PCM) PCM {
	raw, err := ToInt16LE(p)
	if err != nil {
		panic(err)
	}
	q, err := FromInt16LE(p.SampleRate, p.Channels, raw)
	if err != nil {
		panic(err)
	}
	return q
}

type defence struct {
	name string
	run  func(PCM) PCM
	// lo and hi bound where lines can survive at all, kept 100 Hz clear of
	// the defence's hard edges so the line search's neighbourhood does not
	// straddle zeroed bins.
	lo, hi float64
	// mains is the harmonic range of the grid comb left inside the band.
	mainsFrom, mainsTo int
}

func defences(full bool, seed int64) []defence {
	must := func(p PCM, err error) PCM {
		if err != nil {
			panic(err)
		}
		return p
	}
	ds := []defence{
		{name: "strip", lo: 400, hi: 3300, mainsFrom: 6, mainsTo: 56,
			run: func(p PCM) PCM { return must(Strip(p, StripOptions{Seed: seed})) }},
		{name: "destroy-noise", lo: 600, hi: 20000, mainsFrom: 9, mainsTo: 50,
			run: func(p PCM) PCM { return must(Destroy(p, DestroyOptions{Strategy: StrategyNoise, Seed: seed + 1})) }},
	}
	if full {
		ds = append(ds, defence{name: "destroy-warp", lo: 600, hi: 20000, mainsFrom: 9, mainsTo: 50,
			run: func(p PCM) PCM { return must(Destroy(p, DestroyOptions{Strategy: StrategyWarp, Seed: seed + 2})) }},
			defence{name: "destroy-auto", lo: 600, hi: 20000, mainsFrom: 9, mainsTo: 50,
				run: func(p PCM) PCM { return must(Destroy(p, DestroyOptions{Strategy: StrategyAuto, Seed: seed + 3})) }})
	}
	// NOPPLER_DEFENCE=destroy-auto runs one defence only.
	if only := os.Getenv("NOPPLER_DEFENCE"); only != "" {
		ds = slices.DeleteFunc(ds, func(d defence) bool { return d.name != only })
	}
	return ds
}

// knownLeaks are defence/source/attacker cases ("strip/car/curve") the
// attacker still wins today. They are logged, not failed;
// NOPPLER_ATTACK_STRICT=1 fails them too. Remove an entry only when the full
// matrix passes without it.
var knownLeaks = map[string]bool{
	// TestFringeAttacker: the fill (fringe.go) removes the ground-reflection
	// curve itself (never recovered; the best fit names a 2-4 ms curve
	// instead of 8.7 ms), but in some seeds a short curve still scores
	// 0.5-0.9 over the control. Its geometry is wrong. Not tone residue (the
	// scenes' tones are at other quefrencies) and not the plane's loudness
	// (the same plane over soft ground leaves none); what is left is the
	// fill's own imperfection.
	"strip/jet/fringe":          true,
	"destroy-noise/jet/fringe":  true,
	"destroy-warp/jet/fringe":   true,
	"strip/prop/fringe":         true,
	"destroy-noise/prop/fringe": true,
	"destroy-warp/prop/fringe":  true,
}

type matrixRun struct {
	full   bool
	rates  []int
	secs   float64
	seeds  []uint64
	scenes []sceneSpec
}

func matrixConfig() matrixRun {
	if os.Getenv("NOPPLER_ATTACK") == "full" {
		return matrixRun{full: true, rates: []int{44100, 48000}, secs: 60, seeds: []uint64{1, 2, 3}, scenes: sceneSpecs}
	}
	var light []sceneSpec
	for _, s := range sceneSpecs {
		switch s.name {
		case "helicopter", "car", "hover":
			light = append(light, s)
		}
	}
	return matrixRun{rates: []int{48000}, secs: 12, seeds: []uint64{1}, scenes: light}
}

func TestAttackerMatrix(t *testing.T) {
	skipShort(t, "attacker matrix")
	mc := matrixConfig()
	aac := aacCodec(t)
	for _, rate := range mc.rates {
		for _, seed := range mc.seeds {
			for _, spec := range mc.scenes {
				cfg := sceneCfg{rate: rate, secs: mc.secs, seed: seed}
				t.Run(fmt.Sprintf("%s/%d/seed%d", spec.name, rate, seed), func(t *testing.T) {
					t.Parallel()
					runScene(t, mc, spec, cfg, aac)
				})
			}
		}
	}
}

func runScene(t *testing.T, mc matrixRun, spec sceneSpec, cfg sceneCfg, aac func(PCM) (PCM, error)) {
	full := buildScene(spec, cfg, -1)
	type ctl struct{ with, without PCM }
	controls := make([]ctl, len(spec.emitters))
	for j := range spec.emitters {
		controls[j] = ctl{full, buildScene(spec, cfg, j)}
	}

	// Sensitivity: the unprotected scene must give the attackers something.
	for j, e := range spec.emitters {
		if e.v == 0 {
			continue
		}
		ca := newCurveAttacker(cfg, e)
		hs := attackHarmonics(e, 20, float64(cfg.rate)/2)
		got, sig := ca.attack(ca.zmap(channel(controls[j].with, 0)), e, hs)
		_, null := ca.attack(ca.zmap(channel(controls[j].without, 0)), e, hs)
		// Speed and distance trade off against each other in the curve shape
		// (a far jet looks like a nearer, slower one), so only the score
		// margin is required here.
		if sig < null+0.1 {
			t.Fatalf("%s: fixture too weak, curve fit %.2f vs %.2f without it, picks %+v", e.name, sig, null, got)
		}
	}

	strict := os.Getenv("NOPPLER_ATTACK_STRICT") != ""
	for _, d := range defences(mc.full, int64(cfg.seed)*10) {
		apply := func(p PCM) PCM {
			out := quantize16(d.run(p))
			if aac != nil {
				var err error
				if out, err = aac(out); err != nil {
					t.Fatal(err)
				}
			}
			return out
		}
		defended := apply(full)
		out := channel(defended, 0)
		for j, e := range spec.emitters {
			failer := func(attacker string) func(string, ...any) {
				if knownLeaks[d.name+"/"+e.name+"/"+attacker] && !strict {
					return func(f string, a ...any) { t.Logf("KNOWN LIMIT: "+f, a...) }
				}
				return t.Errorf
			}
			ctlOut := channel(apply(controls[j].without), 0)
			if hs := attackHarmonics(e, d.lo, d.hi); e.v != 0 && len(hs) > 0 {
				ca := newCurveAttacker(cfg, e)
				zo, zc := ca.zmap(out), ca.zmap(ctlOut)
				truth := e.params(cfg.secs)
				got, sig := ca.attack(zo, e, hs)
				_, null := ca.attack(zc, e, hs)
				trueFit, trueCtl := ca.fit(zo, truth, hs), ca.fit(zc, truth, hs)
				t.Logf("%s %s: curve fit %.2f vs %.2f control, truth %.2f (%.2f on control), picks %+v", d.name, e.name, sig, null, trueFit, trueCtl, got)
				if sig > null+0.1 || recovered(got, truth) {
					failer("curve")("%s %s: flyover still fits (%.2f vs %.2f control, picks %+v)", d.name, e.name, sig, null, got)
				}
				if trueFit > null+0.1 {
					failer("curve")("%s %s: true parameters still score %.2f (control best %.2f)", d.name, e.name, trueFit, null)
				}
				lowGot, low := ca.attackLow(zo, e, hs)
				_, lowNull := ca.attackLow(zc, e, hs)
				t.Logf("%s %s: emptiest curve %.2f vs %.2f control, picks %+v", d.name, e.name, low, lowNull, lowGot)
				if low < lowNull-0.1 || recovered(lowGot, truth) {
					failer("notch")("%s %s: the removed curve shows as a trough (%.2f vs %.2f control, picks %+v)", d.name, e.name, low, lowNull, lowGot)
				}
				if trueFit < trueCtl-0.1 {
					failer("notch")("%s %s: true parameters score %.2f, %.2f on the control", d.name, e.name, trueFit, trueCtl)
				}
			}
			before, _ := worstLine(channel(full, 0), cfg.rate, e, d.lo, d.hi)
			if math.IsInf(before, -1) {
				continue // no emitter line falls where this defence keeps audio
			}
			after, at, ctl := worstExcessLine(out, ctlOut, cfg.rate, e, d.lo, d.hi)
			t.Logf("%s %s: worst steady line %.1f dB, %.1f without the source (was %.1f)", d.name, e.name, after, ctl, before)
			if before >= 8 && after > 4 && after > ctl+2 {
				failer("steady")("%s %s: steady line at %.0f Hz still %.1f dB over the floor, %.1f without the source (was %.1f)", d.name, e.name, at, after, ctl, before)
			}
		}
		if spec.mains > 0 {
			before := mainsMean(channel(full, 0), cfg.rate, d.mainsFrom, d.mainsTo)
			after := mainsMean(out, cfg.rate, d.mainsFrom, d.mainsTo)
			t.Logf("%s mains: %.1f dB (was %.1f)", d.name, after, before)
			if after > 2 {
				t.Errorf("%s: mains comb still averages %.1f dB (was %.1f)", d.name, after, before)
			}
		}
	}
}

// gccLagTrack estimates the inter-channel delay (in samples) over time with
// GCC-PHAT in the speech band.
func gccLagTrack(p PCM, maxLag int) []float64 {
	l, r := channel(p, 0), channel(p, 1)
	n := nextPow2(int(0.3 * float64(p.SampleRate)))
	win := hann(n)
	plan := newFFTPlan(n)
	lo := freqToBin(300, n, p.SampleRate)
	hi := freqToBin(3400, n, p.SampleRate)
	var lags []float64
	x := make([]complex128, n)
	y := make([]complex128, n)
	for start := 0; start+n <= len(l); start += n / 2 {
		for i := range n {
			x[i] = complex(l[start+i]*win[i], 0)
			y[i] = complex(r[start+i]*win[i], 0)
		}
		plan.forward(x)
		plan.forward(y)
		for b := range n {
			fb := b
			if fb > n/2 {
				fb = n - b
			}
			if fb < lo || fb > hi {
				x[b] = 0
				continue
			}
			g := x[b] * complex(real(y[b]), -imag(y[b]))
			if m := math.Hypot(real(g), imag(g)); m > 0 {
				x[b] = g / complex(m, 0)
			} else {
				x[b] = 0
			}
		}
		plan.inverse(x)
		best, at := math.Inf(-1), 0
		for k := -maxLag; k <= maxLag; k++ {
			v := real(x[(k+n)%n])
			if v > best {
				best, at = v, k
			}
		}
		lags = append(lags, float64(at))
	}
	return lags
}

// TestStereoBearingAttacker tracks a passing car's bearing from the delay
// between two phone microphones. Mono output must leave nothing to track; the
// stereo figures are logged as a known limit.
func TestStereoBearingAttacker(t *testing.T) {
	skipShort(t, "scene-level attack")
	cfg := sceneCfg{rate: 48000, secs: 12, seed: 5, stereo: true}
	e := carEmitter
	in := buildScene(sceneSpec{name: "street", speech: 0.03, emitters: []emitter{e}}, cfg, -1)
	n := nextPow2(int(0.3 * float64(cfg.rate)))
	maxLag := int(math.Ceil(micSpacing/speedOfSound*float64(cfg.rate))) + 2
	var truth []float64
	for start := 0; start+n <= in.frames(); start += n / 2 {
		tm := float64(start+n/2) / float64(cfg.rate)
		_, rl := e.retarded(tm, e.at*cfg.secs, -micSpacing/2)
		_, rr := e.retarded(tm, e.at*cfg.secs, micSpacing/2)
		// GCC peaks at minus the right channel's extra delay.
		truth = append(truth, (rl-rr)/speedOfSound*float64(cfg.rate))
	}
	base := correlation(gccLagTrack(in, maxLag), truth)
	if base < 0.35 {
		t.Fatalf("fixture too weak: unprotected bearing track correlates %.2f with the truth", base)
	}
	runs := map[string]func(bool) (PCM, error){
		"strip":   func(m bool) (PCM, error) { return Strip(in, StripOptions{Seed: 51, Downmix: m}) },
		"destroy": func(m bool) (PCM, error) { return Destroy(in, DestroyOptions{Seed: 52, Downmix: m}) },
	}
	for name, run := range runs {
		stereo, err := run(false)
		if err != nil {
			t.Fatal(err)
		}
		mono, err := run(true)
		if err != nil {
			t.Fatal(err)
		}
		st := correlation(gccLagTrack(stereo, maxLag), truth)
		mo := correlation(gccLagTrack(mono, maxLag), truth)
		t.Logf("%s: bearing track correlation unprotected %.2f, stereo out %.2f, mono out %.2f", name, base, st, mo)
		if math.Abs(mo) > 0.2 {
			t.Errorf("%s with mono still gives a bearing track (correlation %.2f)", name, mo)
		}
	}
}

// skipShort skips a slow test, named by what, under -short.
func skipShort(t *testing.T, what string) {
	t.Helper()
	if testing.Short() {
		t.Skip(what + " skipped in -short")
	}
}
