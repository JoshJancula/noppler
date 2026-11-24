package dsp

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"testing"

	"github.com/mjibson/go-dsp/fft"
)

// A line that barely moves has no clean moment within reach, so its curve is
// refilled from neighbouring bins. A loud tone there must not be moved onto
// the curve (an appliance's beep was, 400 Hz up, and read as a new pass).
func TestShiftFallbackDoesNotMoveTones(t *testing.T) {
	const rate, sec, line = 48000, 4.0, 2000.0
	fftSize, _ := dopGeometry(rate)
	binHz := float64(rate) / float64(fftSize)
	n := int(rate * sec)
	level := func(s []float64, lo, hi float64) float64 {
		const size = 16384
		var sum float64
		var cnt int
		for start := int(1.2 * rate); start+size < int(2.8*rate); start += size / 2 {
			buf := make([]float64, size)
			for i := range size {
				buf[i] = s[start+i] * (0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/size))
			}
			spec := fft.FFTReal(buf)
			for k := int(lo * size / rate); k <= int(hi*size/rate); k++ {
				sum += cmplx.Abs(spec[k])
				cnt++
			}
		}
		return 20 * math.Log10(sum/float64(cnt))
	}
	for d := 8; d <= 40; d += 4 {
		r := rand.New(rand.NewPCG(7, uint64(d)))
		hz := line + float64(d)*binHz
		bg := make([]float64, n)
		x := make([]float64, n)
		for i := range x {
			ti := float64(i) / rate
			bg[i] = 0.001*r.NormFloat64() + 0.3*math.Sin(2*math.Pi*hz*ti)
			x[i] = bg[i] + 0.05*math.Sin(2*math.Pi*line*ti)
		}
		p := dopGuess{beta: 0.002, tau: 1, t0: sec / 2, lines: []float64{line}}
		removePasses(x, rate, 5000, []dopGuess{p}, false)
		got, want := level(x, line-3, line+3), level(bg, line-3, line+3)
		if got > want+6 {
			t.Errorf("tone %d bins away: curve refilled %.1f dB over the audio without the line", d, got-want)
		}
	}
}
