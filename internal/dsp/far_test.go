package dsp

import (
	"math"
	"os"
	"sort"
	"strconv"
	"testing"
)

// A distant flyover: an aircraft a few kilometres off bends its pitch over a
// minute or more, a few dB over the floor in a window of a second or two. A
// public tool (dopplertrack) finds such passes with ~2 s windows and a
// per-bin median, fits an ideal curve over minutes, and matches it to flight
// records. Before the slow search, strip and destroy both left this pass for
// that analyst to recover exactly.

// slowAnalyst scores ideal curves on a long-window, clip-whitened spectrogram
// (dB over each bin's median), the brightness along the curve over +-span s.
type slowAnalyst struct {
	rate, fft, hop int
	span           float64
}

func (a slowAnalyst) gram(s []float64) ([][]float64, []float64) {
	var z [][]float64
	var ts []float64
	off := frameOffset(a.fft, a.hop)
	lo, hi := a.bin(250), a.bin(1200)
	stftAnalyze(s, a.fft, a.hop, func(f int, spec []complex128) {
		row := make([]float64, hi-lo)
		for b := lo; b < hi; b++ {
			row[b-lo] = 20 * math.Log10(math.Hypot(real(spec[b]), imag(spec[b]))+1e-12)
		}
		z = append(z, row)
		ts = append(ts, float64(f*a.hop-off+a.fft/2)/float64(a.rate))
	})
	col := make([]float64, len(z))
	for b := range z[0] {
		for f := range z {
			col[f] = z[f][b]
		}
		sort.Float64s(col)
		m := col[len(col)/2]
		for f := range z {
			z[f][b] -= m
		}
	}
	return z, ts
}

func (a slowAnalyst) bin(hz float64) int { return int(hz * float64(a.fft) / float64(a.rate)) }

func (a slowAnalyst) score(z [][]float64, ts []float64, p flyParams, ks []int) float64 {
	lo := a.bin(250)
	var sum float64
	var n int
	for f, t := range ts {
		if math.Abs(t-p.t0) > a.span {
			continue
		}
		f1 := heard(p, t)
		for _, k := range ks {
			b := int(math.Round(float64(k)*f1*float64(a.fft)/float64(a.rate))) - lo
			if b >= 1 && b < len(z[f])-1 {
				sum += math.Max(z[f][b-1], math.Max(z[f][b], z[f][b+1]))
				n++
			}
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// search returns the fullest (sign 1) or emptiest (sign -1) curve around the
// source class: f0 within 20 %, speed within 50 %, distance within 2x. The
// emptiest keeps closest approach where most of the window is in the clip.
func (a slowAnalyst) search(z [][]float64, ts []float64, e emitter, ks []int, secs, sign float64) flyParams {
	best, bs := flyParams{}, math.Inf(-1)
	from, to := 5.0, secs-5
	if sign < 0 {
		from, to = a.span/2, secs-a.span/2
	}
	for fs := 0.8; fs <= 1.2001; fs += 0.04 {
		for _, vs := range []float64{0.5, 0.75, 1, 1.25, 1.5} {
			for _, ds := range []float64{0.5, 1, 2} {
				for t0 := from; t0 <= to; t0 += 2 {
					p := flyParams{f0: e.f0 * fs, v: e.v * vs, d: e.d * ds, t0: t0}
					if s := sign * a.score(z, ts, p, ks); s > bs {
						best, bs = p, s
					}
				}
			}
		}
	}
	return best
}

func TestDistantFlyoverRemoved(t *testing.T) {
	if testing.Short() {
		t.Skip("scene-level attack skipped in -short")
	}
	long := 120.0
	if os.Getenv("NOPPLER_ATTACK") == "full" {
		long = 180
	}
	// The 60 s clip: a slow pass fills it and nearly nothing is clean within
	// 15 s, so a short borrowing reach left a trough the emptiest-curve fit
	// found (seeds 9 and 13 in strip, 9 in destroy).
	for _, c := range []struct {
		secs float64
		seed uint64
	}{{long, 4}, {60, 9}} {
		t.Run(strconv.Itoa(int(c.secs))+"s", func(t *testing.T) { distantFlyover(t, c.secs, c.seed) })
	}
}

func distantFlyover(t *testing.T, secs float64, seed uint64) {
	cfg := sceneCfg{rate: 48000, secs: secs, seed: seed}
	far := emitter{name: "far prop", f0: 90, ks: ks(1, 8), amp: 0.004, tilt: 0.85, v: 70, d: 3000, at: 0.5}
	spec := sceneSpec{speech: 0.15, emitters: []emitter{far}}
	in := buildScene(spec, cfg, -1)
	ctl := buildScene(spec, cfg, 0)
	truth := far.params(secs)
	a := slowAnalyst{rate: 48000, fft: 65536, hop: 12000, span: secs / 2}
	// Strip keeps harmonics 4-8 (360-720 Hz); destroy keeps 6-8 above its
	// replaced band, but the analyst also tries 4-5 in case any survive.
	ks := []int{4, 5, 6, 7, 8}

	z, ts := a.gram(ctl.Samples)
	control := a.score(z, ts, truth, ks)
	z, ts = a.gram(in.Samples)
	before := a.score(z, ts, truth, ks)
	// A 60 s clip holds too little of the bend for the open search to pin
	// the original down, but the pass still stands out along its curve.
	if got := a.search(z, ts, far, ks, secs, 1); !recovered(got, truth) && before < control+2 {
		t.Fatalf("scene too faint to test: the original pass stands %.2f dB over the scene without it (search got %+v)", before-control, got)
	}

	for _, c := range []struct {
		name string
		run  func(PCM) PCM
	}{
		{"strip", func(p PCM) PCM { o, _ := Strip(p, StripOptions{Seed: 6}); return quantize16(o) }},
		{"destroy", func(p PCM) PCM { o, _ := Destroy(p, DestroyOptions{Seed: 7}); return quantize16(o) }},
	} {
		z, ts := a.gram(c.run(in).Samples)
		after := a.score(z, ts, truth, ks)
		zc, tc := a.gram(c.run(ctl).Samples)
		without := a.score(zc, tc, truth, ks)
		t.Logf("%s: true curve %.2f dB (original %.2f, no aircraft %.2f, processed %.2f)", c.name, after, before, control, without)
		if got := a.search(z, ts, far, ks, secs, 1); recovered(got, truth) {
			t.Errorf("%s: long-window fit recovers the distant pass: %+v", c.name, got)
		}
		if got := a.search(z, ts, far, ks, secs, -1); recovered(got, truth) {
			t.Errorf("%s: the emptiest curve is the distant pass: %+v", c.name, got)
		}
		// Judged against the scene without the aircraft processed the same
		// way. Measured: 0.6-0.9 dB over it in both modes (2.36 against 1.45
		// unprocessed before): a residue this test does not yet hold below 1.
		if after > without+1 {
			t.Errorf("%s: the true curve still stands %.2f dB over the scene without the aircraft", c.name, after-without)
		}
	}
}
