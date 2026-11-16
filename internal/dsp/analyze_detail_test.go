package dsp

import (
	"math"
	"testing"
)

// The close-up should show the pass's line where its curve says: the cells
// on the drawn curve should be bright, the rest of the close-up mostly dark.
func TestPassDetailShowsTheCurve(t *testing.T) {
	cfg := sceneCfg{rate: 48000, secs: 12, seed: 4}
	in := buildScene(sceneSpec{speech: 0.15, emitters: []emitter{propEmitter}}, cfg, -1)
	g := dopGuess{beta: propEmitter.v / speedOfSound, tau: propEmitter.d / propEmitter.v, t0: 6, lines: []float64{330, 440, 550}}
	d := passDetail(channel(in, 0), cfg.rate, g)
	if d == nil {
		t.Fatal("no close-up")
	}
	if len(d.Levels) != d.Rows*d.Cols || len(d.Scale) != d.Cols || len(d.Lines) == 0 {
		t.Fatalf("shape: %d levels, %dx%d, %d scales, %d lines", len(d.Levels), d.Rows, d.Cols, len(d.Scale), len(d.Lines))
	}
	var on, all float64
	var n int
	for c := range d.Cols {
		for _, l := range d.Lines {
			r := int(math.Round((l*d.Scale[c] - d.LoHz) / (d.HiHz - d.LoHz) * float64(d.Rows)))
			if r >= 1 && r < d.Rows-1 {
				on += float64(max(d.Levels[(r-1)*d.Cols+c], d.Levels[r*d.Cols+c], d.Levels[(r+1)*d.Cols+c]))
				n++
			}
		}
	}
	for _, v := range d.Levels {
		all += float64(v)
	}
	on /= float64(n)
	all /= float64(len(d.Levels))
	if on < 3*all || on < 80 {
		t.Errorf("curve cells average %.0f, close-up %.0f: the line does not stand out", on, all)
	}
}
