package dsp

import (
	"math"
	"slices"
	"sort"
)

// Chart data for an analysis: a coarse spectrogram and the average spectrum,
// both on a log-frequency axis, sized for drawing rather than measuring.

const (
	viewRows    = 160
	viewMaxCols = 240
	viewPoints  = 256
	// The spectrogram's byte levels span from the clip's 5th to its 99.5th
	// percentile cell, kept between viewMinRangeDB and viewMaxRangeDB: a
	// fixed span left most of a busy clip in one washed-out band.
	viewMinRangeDB = 30.0
	viewMaxRangeDB = 60.0
)

// Spectrum is the clip-averaged spectrum at DB values spaced evenly in log
// frequency from LoHz to HiHz, in dB relative to the speech band's typical
// level (0 dB there).
type Spectrum struct {
	LoHz, HiHz float64
	DB         []float64
}

// Spectrogram is level over time and log frequency. Levels is row-major,
// Rows by Cols, row 0 at LoHz; 255 is the loud end and 0 is RangeDB below
// it or quieter. Column c covers time [c, c+1) * Seconds / Cols. A cell is
// its row's loudest bin, so a narrow line is not averaged into the band
// around it. TopDB is the level of 255 in dB relative to the speech band's
// typical level, the same reference as Spectrum, so a column can be drawn
// against the average spectrum.
type Spectrogram struct {
	LoHz, HiHz, Seconds float64
	Rows, Cols          int
	RangeDB             float64
	TopDB               float64
	Levels              []byte
}

// viewBuilder accumulates the spectrogram from the fine-resolution frames.
type viewBuilder struct {
	lo, hi float64
	edges  []int // linear bin range [edges[r], edges[r+1]) of row r
	perCol int
	sums   [][]float64
	counts []int
}

func newViewBuilder(rate, fftSize, hop, frames int, loHz, hiHz float64) *viewBuilder {
	binHz := float64(rate) / float64(fftSize)
	v := &viewBuilder{lo: loHz, hi: hiHz, perCol: max(1, (frames+viewMaxCols-1)/viewMaxCols)}
	v.edges = make([]int, viewRows+1)
	for r := range v.edges {
		hz := loHz * math.Pow(hiHz/loHz, float64(r)/viewRows)
		v.edges[r] = int(math.Round(hz / binHz))
	}
	for r := 0; r < viewRows; r++ {
		// A low row can be narrower than one bin; it then reads that bin.
		v.edges[r+1] = max(v.edges[r+1], v.edges[r]+1)
	}
	cols := (frames + v.perCol - 1) / v.perCol
	v.sums = make([][]float64, cols)
	for c := range v.sums {
		v.sums[c] = make([]float64, viewRows)
	}
	v.counts = make([]int, cols)
	return v
}

func (v *viewBuilder) add(f int, spec []complex128) {
	c := f / v.perCol
	if c >= len(v.sums) {
		return
	}
	row := v.sums[c]
	for r := 0; r < viewRows; r++ {
		var peak float64
		for b := v.edges[r]; b < v.edges[r+1] && b < len(spec); b++ {
			peak = math.Max(peak, math.Hypot(real(spec[b]), imag(spec[b])))
		}
		row[r] += peak
	}
	v.counts[c]++
}

func (v *viewBuilder) spectrogram(seconds, ref float64) Spectrogram {
	cols := len(v.sums)
	db := make([]float64, 0, cols*viewRows)
	for c, row := range v.sums {
		for r := range row {
			m := row[r] / float64(max(1, v.counts[c]))
			db = append(db, 20*math.Log10(m+1e-12))
		}
	}
	sorted := append([]float64(nil), db...)
	sort.Float64s(sorted)
	top := sorted[min(len(sorted)-1, int(0.995*float64(len(sorted))))]
	span := math.Max(viewMinRangeDB, math.Min(viewMaxRangeDB, top-sorted[len(sorted)/20]))
	g := Spectrogram{LoHz: v.lo, HiHz: v.hi, Seconds: seconds, Rows: viewRows, Cols: cols, RangeDB: span, TopDB: top - 20*math.Log10(ref+1e-12), Levels: make([]byte, cols*viewRows)}
	for c := 0; c < cols; c++ {
		for r := 0; r < viewRows; r++ {
			x := (db[c*viewRows+r] - (top - span)) / span
			g.Levels[r*cols+c] = byte(math.Round(255 * math.Max(0, math.Min(1, x))))
		}
	}
	return g
}

// averageSpectrum resamples the clip-averaged magnitudes avg onto
// viewPoints log-spaced frequencies, in dB relative to ref.
func averageSpectrum(avg []float64, binHz, loHz, hiHz, ref float64) Spectrum {
	s := Spectrum{LoHz: loHz, HiHz: hiHz, DB: make([]float64, viewPoints)}
	edge := func(i int) float64 { return loHz * math.Pow(hiHz/loHz, float64(i)/viewPoints) }
	for i := range s.DB {
		a, b := int(math.Floor(edge(i)/binHz)), int(math.Ceil(edge(i+1)/binHz))
		b = max(b, a+1)
		var peak float64
		for k := a; k < b && k < len(avg); k++ {
			peak = math.Max(peak, avg[k])
		}
		// The peak, not the mean, of the bins a point covers, so a narrow
		// tone at high frequency is not averaged away.
		s.DB[i] = 20 * math.Log10((peak+1e-12)/(ref+1e-12))
	}
	return s
}

// passCurve fills a pass's curve for drawing: its scale at each spectrogram
// column's centre, over the window the search examined.
func passCurve(p *PassFinding, g dopGuess, gram Spectrogram) {
	if gram.Cols == 0 {
		return
	}
	half := g.halfSpan() + dopRemoveMarginSec
	p.CurveFromSec, p.CurveToSec = math.Max(0, g.t0-half), math.Min(gram.Seconds, g.t0+half)
	p.Scale = make([]float64, gram.Cols)
	colSec := gram.Seconds / float64(gram.Cols)
	for c := range p.Scale {
		p.Scale[c] = g.scale((float64(c) + 0.5) * colSec)
	}
}

// PassDetail is a close-up of one pass for drawing, the way an analyst looks
// at one: a window as long as the search's that found it, a linear
// frequency axis around its lowest lines, and each frequency's median level
// over the close-up subtracted, so faint tones show as lines. Levels is
// row-major, Rows by Cols, row 0 at LoHz; 0 is the frequency's median level
// or below, 255 is RangeDB above it. Column c covers time
// FromSec + [c, c+1) * (ToSec-FromSec) / Cols. Scale is the pass's Doppler
// scale at each column's centre and Lines the rest frequencies to draw
// (heard frequency = line * scale).
type PassDetail struct {
	FromSec, ToSec, LoHz, HiHz float64
	Rows, Cols                 int
	RangeDB                    float64
	Levels                     []byte
	Scale                      []float64
	Lines                      []float64
}

const (
	detailRows    = 160
	detailMaxCols = 240
	detailRangeDB = 15.0
	detailLines   = 3
	// detailPad widens the frequency range past the lines' heard extremes.
	detailPad = 0.12
)

// passDetail draws pass g's close-up from mono, or returns nil when the
// pass has no line inside the clip's band.
func passDetail(mono []float64, rate int, g dopGuess) *PassDetail {
	dur := float64(len(mono)) / float64(rate)
	half := g.halfSpan() + dopRemoveMarginSec
	from, to := math.Max(0, g.t0-half), math.Min(dur, g.t0+half)
	fftSize, _ := dopGeometry(rate)
	if g.long {
		fftSize, _ = slowGeometry(rate)
	}
	if to-from < 2*float64(fftSize)/float64(rate) {
		return nil
	}
	lines := append([]float64(nil), g.lines...)
	sort.Float64s(lines)
	draw := detailLinesOf(lines, g.long)
	if len(draw) == 0 {
		return nil
	}
	cols := detailMaxCols
	colSec := (to - from) / float64(cols)
	lo, hi := math.Inf(1), 0.0
	scale := make([]float64, cols)
	for c := range scale {
		scale[c] = g.scale(from + (float64(c)+0.5)*colSec)
		lo = math.Min(lo, draw[0]*scale[c])
		hi = math.Max(hi, draw[len(draw)-1]*scale[c])
	}
	lo, hi = lo*(1-detailPad), math.Min(hi*(1+detailPad), float64(rate)/2-100)
	binHz := float64(rate) / float64(fftSize)
	if (hi-lo)/binHz < 8 {
		return nil
	}
	// One frame per column, centred on it: a hop of colSec, so frames
	// overlap when the close-up is short and skip when it is long.
	window := hann(fftSize)
	plan := newRealPlan(fftSize)
	frame := make([]float64, fftSize)
	spec := make([]complex128, fftSize)
	db := make([][]float64, cols)
	for c := range db {
		start := int((from+(float64(c)+0.5)*colSec)*float64(rate)) - fftSize/2
		for i := range frame {
			var v float64
			if j := start + i; j >= 0 && j < len(mono) {
				v = mono[j]
			}
			frame[i] = v * window[i]
		}
		plan.forward(frame, spec)
		row := make([]float64, detailRows)
		for r := range row {
			a := lo + (hi-lo)*float64(r)/detailRows
			b := lo + (hi-lo)*float64(r+1)/detailRows
			k0, k1 := int(math.Floor(a/binHz)), max(int(math.Floor(a/binHz)), int(math.Ceil(b/binHz))-1)
			peak := 0.0
			for k := k0; k <= k1; k++ {
				peak = math.Max(peak, math.Hypot(real(spec[k]), imag(spec[k])))
			}
			row[r] = 20 * math.Log10(peak+1e-12)
		}
		db[c] = row
	}
	d := &PassDetail{FromSec: from, ToSec: to, LoHz: lo, HiHz: hi, Rows: detailRows, Cols: cols,
		RangeDB: detailRangeDB, Levels: make([]byte, detailRows*cols), Scale: scale, Lines: draw}
	col := make([]float64, cols)
	for r := range detailRows {
		for c := range cols {
			col[c] = db[c][r]
		}
		sort.Float64s(col)
		med := col[cols/2]
		for c := range cols {
			v := (db[c][r] - med) / detailRangeDB
			d.Levels[r*cols+c] = byte(math.Round(255 * math.Max(0, math.Min(1, v))))
		}
	}
	return d
}

// detailLinesOf picks the rest frequencies a close-up draws: the first
// harmonics of the lines' shared fundamental (a merged pass can also hold
// stray lines), else the lowest distinct lines. lines must be sorted.
func detailLinesOf(lines []float64, long bool) []float64 {
	var draw []float64
	if f0, ok := familyF0(lines); ok {
		if long {
			f0 = slowFundamental(f0, lines)
		}
		for k := 1.0; k*f0 <= lines[len(lines)-1]*1.01 && len(draw) < detailLines; k++ {
			hz := k * f0
			if hz >= slowLoHz && slices.ContainsFunc(lines, func(l float64) bool { return math.Abs(l-hz) < 0.01*l }) {
				draw = append(draw, hz)
			}
		}
		if len(draw) > 0 {
			return draw
		}
	}
	for _, l := range lines {
		if l >= slowLoHz && (len(draw) == 0 || l > draw[len(draw)-1]*1.03) {
			draw = append(draw, l)
		}
		if len(draw) == detailLines {
			break
		}
	}
	return draw
}
