package dsp

import (
	"math"
	"sort"
)

// Background texture for destroy's replaced band.
//
// Noise shaped like the band's average spectrum held one level for seconds:
// the wind, rustle or room murmur under it stopped moving where the band was
// replaced and moved again where it was kept, which heard as the band
// cutting in and out. The fill is instead the recording's own quiet
// background from elsewhere in the file, a stretch at a time: each bin's
// magnitude, frame by frame, with new random phase. Copied with its own
// phase (one offset per stretch, as borrow.go refills a curve) it also
// carried a hum too faint to detect, a sinusoid narrower than a bin, back
// into every stretch, and a long average showed it as a line
// (TestFrameAveragingDoesNotRestoreRidge, 102 Hz).
//
// Stretches come only from frames where the classifier hears neither
// speech nor a vehicle and whose smoothed level is at or under the file's
// median. Quiet alone let an aircraft's audible tail be replayed, and a
// third-party detector found a pass in it (its harmonics, at another time
// and speed). A detected steady line's bins get noise instead (NaN in
// mags). Judged frame by frame, level crossed the median too often to leave
// 1 s stretches and the fill was used on almost no file. On real clips the
// band's frame-to-frame movement came out nearer the input's than noise's
// (crowd 1.47 dB against 1.30 for noise and 1.58 input; rain 1.26, 1.11,
// 1.68).

const (
	textureMinSec   = 2.0 // quiet background needed before it is used
	textureChunkMin = 1.0 // seconds one stretch plays, at least
	textureChunkMax = 3.0
	textureFadeSec  = 0.1 // crossfade between stretches
	// textureEdgeSec: frames this close to either end are mostly padding and
	// read as quiet.
	textureEdgeSec = 0.1
	// textureCap clips a copied bin to this many times its frame's typical
	// level at that pitch. A passing vehicle's tail far from closest
	// approach holds nearly one pitch and is quiet enough to be copied; a
	// few stretches of it, replayed, summed into a 102 Hz line in a long
	// average. Rayleigh-like background passes 2x its median 6% of the time.
	textureCap = 2.0
)

type texture struct {
	mags       []float32 // band magnitudes [loBin, hiBin] of every frame
	width      int
	level      []float64 // smoothed band level per frame
	eq         []float64 // per-bin gain to the band's smoothed shape
	shape      []float64
	floor      []float64 // per frame, median over bins of magnitude / shape
	runs       [][2]int  // stretches of usable frames, [start, end)
	total      int
	rng        source
	minLen     int
	maxLen     int
	fade       int
	cur, prev  int // offsets from the output frame to the copied frame
	left, into int
}

// newTexture returns nil when the file has too little quiet background.
// usable reports whether frame f may be copied; shape is ambientShape.
func newTexture(mags []float32, width int, level, shape []float64, usable func(f int) bool, rate, hop int, rng source) *texture {
	frames := len(level)
	perSec := float64(rate) / float64(hop)
	t := &texture{
		mags: mags, width: width, level: level, rng: rng,
		minLen: max(1, int(textureChunkMin*perSec)),
		maxLen: max(1, int(textureChunkMax*perSec)),
		fade:   max(1, int(textureFadeSec*perSec)),
	}
	edge := int(textureEdgeSec * perSec)
	start := -1
	for f := edge; f <= frames-edge; f++ {
		ok := f < frames-edge && usable(f)
		if ok && start < 0 {
			start = f
		}
		if !ok && start >= 0 {
			if f-start >= t.minLen {
				t.runs = append(t.runs, [2]int{start, f})
				t.total += f - start
			}
			start = -1
		}
	}
	if float64(t.total) < textureMinSec*perSec {
		return nil
	}
	t.eq = textureEQ(mags, width, t.runs, shape)
	t.shape = shape
	t.floor = make([]float64, frames)
	row := make([]float64, 0, width)
	for _, r := range t.runs {
		for f := r[0]; f < r[1]; f++ {
			row = row[:0]
			for i, m := range mags[f*width : (f+1)*width] {
				if !math.IsNaN(float64(m)) {
					row = append(row, float64(m)/shape[i])
				}
			}
			if len(row) > 0 {
				sort.Float64s(row)
				t.floor[f] = row[len(row)/2]
			}
		}
	}
	t.into = t.fade
	return t
}

// frame writes the fill's magnitude for output frame f into out (width
// values; NaN on a detected line's bins). Frames must be asked for in order.
func (t *texture) frame(f int, out []float64) {
	if t.left <= 0 {
		t.prev = t.cur
		t.cur, t.left = t.pick(f)
		if f > 0 {
			t.into = 0
		}
	}
	t.left--
	a := 1.0
	if t.into < t.fade {
		t.into++
		a = float64(t.into) / float64(t.fade+1)
	}
	for i := range out {
		m := t.at(f, t.cur, i)
		if a < 1 {
			p := t.at(f, t.prev, i)
			m = math.Sqrt(a*m*m + (1-a)*p*p)
		}
		out[i] = m
	}
}

// at is bin i's magnitude in the frame offset from f, brought to f's level.
func (t *texture) at(f, off, i int) float64 {
	g := min(max(f+off, 0), len(t.level)-1)
	k := 1.0
	if t.level[g] > 0 {
		k = t.level[f] / t.level[g]
	}
	m := float64(t.mags[g*t.width+i])
	if c := textureCap * t.floor[g] * t.shape[i]; c > 0 && m > c {
		m = c
	}
	return m * k * t.eq[i]
}

// textureEQ is a fixed gain per bin that brings the copied stretches'
// median magnitude to the band's smoothed shape. A steady hum too faint to
// detect sits in every quiet frame; copied everywhere it summed into a line
// a long average shows. Fixed over time, it leaves the background's
// movement alone.
func textureEQ(mags []float32, width int, runs [][2]int, shape []float64) []float64 {
	med := make([]float64, width)
	col := make([]float64, 0, 1024)
	for i := range width {
		col = col[:0]
		for _, r := range runs {
			for f := r[0]; f < r[1]; f++ {
				if v := float64(mags[f*width+i]); !math.IsNaN(v) {
					col = append(col, v)
				}
			}
		}
		if len(col) > 0 {
			sort.Float64s(col)
			med[i] = col[len(col)/2]
		}
	}
	ratio := make([]float64, 0, width)
	for i, m := range med {
		if m > 0 {
			ratio = append(ratio, m/shape[i])
		}
	}
	eq := make([]float64, width)
	if len(ratio) == 0 {
		return eq
	}
	sort.Float64s(ratio)
	k := ratio[len(ratio)/2]
	for i, m := range med {
		if m > 0 {
			eq[i] = math.Min(math.Max(k*shape[i]/m, 0.25), 4)
		}
	}
	return eq
}

// pick chooses a stretch: an offset from f and how many frames it plays.
func (t *texture) pick(f int) (int, int) {
	k := int(t.rng.float() * float64(t.total))
	for _, r := range t.runs {
		n := r[1] - r[0]
		if k >= n {
			k -= n
			continue
		}
		g := min(r[0]+k, r[1]-t.minLen)
		length := t.minLen + int(t.rng.float()*float64(t.maxLen-t.minLen+1))
		return g - f, min(length, r[1]-g)
	}
	return 0, t.minLen
}
