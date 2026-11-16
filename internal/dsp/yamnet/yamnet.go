// Package yamnet runs Google's YAMNet audio event classifier (AudioSet, 521
// classes) in pure Go. The weights are the published YAMNet v1 model with
// batch norm folded into the convolutions, stored as float16; see NOTICE.
package yamnet

import (
	_ "embed"
	"encoding/binary"
	"math"
	"math/cmplx"
	"sync"
)

const (
	SampleRate = 16000
	// PatchSamples is the waveform one patch covers: 96 frames of 25 ms at a
	// 10 ms hop.
	PatchSamples = 15600
	Classes      = 521

	frameLen = 400
	frameHop = 160
	fftLen   = 512
	bins     = fftLen/2 + 1
	melBands = 64
	frames   = 96
	logFloor = 0.001
)

// AudioSet class indices in YAMNet's output.
const (
	ClassVehicle      = 294
	ClassMotorVehicle = 300
	ClassCar          = 301
	ClassCarPassing   = 308
	ClassTraffic      = 321
	ClassTrain        = 323
	ClassAircraft     = 329
	ClassAircraftEng  = 330
	ClassJetEngine    = 331
	ClassPropeller    = 332
	ClassHelicopter   = 333
	ClassFixedWing    = 334
)

//go:embed weights.f16
var blob []byte

type conv struct {
	in, out, stride int
	depthwise       bool
	k3              bool // 3x3 kernel, else 1x1
	w, b            []float32
}

// Model holds the weights. It is safe for concurrent use.
type Model struct {
	window []float32 // periodic Hann, frameLen
	mel    []float32 // bins x melBands
	layers []conv
	dense  []float32 // 1024 x Classes
	bias   []float32
}

var (
	once  sync.Once
	model *Model
)

// Load returns the shared model, decoding the weights on first use.
func Load() *Model {
	once.Do(func() { model = decode(blob) })
	return model
}

func decode(b []byte) *Model {
	vals := make([]float32, len(b)/2)
	for i := range vals {
		vals[i] = halfToFloat(binary.LittleEndian.Uint16(b[2*i:]))
	}
	take := func(n int) []float32 {
		v := vals[:n:n]
		vals = vals[n:]
		return v
	}
	m := &Model{window: take(frameLen), mel: take(bins * melBands)}
	add := func(c conv) {
		k := 1
		if c.k3 {
			k = 9
		}
		if c.depthwise {
			c.w = take(c.in * k)
		} else {
			c.w = take(c.out * c.in * k)
		}
		c.b = take(c.out)
		m.layers = append(m.layers, c)
	}
	add(conv{in: 1, out: 32, stride: 2, k3: true})
	ch := 32
	for _, l := range []struct{ stride, out int }{
		{1, 64}, {2, 128}, {1, 128}, {2, 256}, {1, 256}, {2, 512},
		{1, 512}, {1, 512}, {1, 512}, {1, 512}, {1, 512}, {2, 1024}, {1, 1024},
	} {
		add(conv{in: ch, out: ch, stride: l.stride, depthwise: true, k3: true})
		add(conv{in: ch, out: l.out, stride: 1})
		ch = l.out
	}
	m.dense = take(ch * Classes)
	m.bias = take(Classes)
	if len(vals) != 0 {
		panic("yamnet: weight blob size mismatch")
	}
	return m
}

func halfToFloat(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32(h>>10) & 0x1f
	man := uint32(h) & 0x3ff
	switch {
	case exp == 0 && man == 0:
		return math.Float32frombits(sign)
	case exp == 0:
		v := float32(man) * (1.0 / (1 << 24))
		if sign != 0 {
			v = -v
		}
		return v
	case exp == 0x1f:
		return math.Float32frombits(sign | 0x7f800000 | man<<13)
	}
	return math.Float32frombits(sign | (exp+112)<<23 | man<<13)
}

// Scores classifies one patch of PatchSamples samples at SampleRate and
// returns the per-class probabilities (independent sigmoids).
func (m *Model) Scores(seg []float32) []float32 {
	x := m.logMel(seg)
	h, w := frames, melBands
	for _, c := range m.layers {
		x, h, w = c.apply(x, h, w)
	}
	n := len(x) / (h * w)
	pooled := make([]float32, n)
	for c := range n {
		var s float32
		for _, v := range x[c*h*w : (c+1)*h*w] {
			s += v
		}
		pooled[c] = s / float32(h*w)
	}
	out := make([]float32, Classes)
	copy(out, m.bias)
	for c, p := range pooled {
		if p == 0 {
			continue
		}
		row := m.dense[c*Classes : (c+1)*Classes]
		for k, wv := range row {
			out[k] += p * wv
		}
	}
	for k, v := range out {
		out[k] = float32(1 / (1 + math.Exp(-float64(v))))
	}
	return out
}

// logMel is YAMNet's front end: magnitude STFT, mel projection, log.
func (m *Model) logMel(seg []float32) []float32 {
	out := make([]float32, frames*melBands)
	buf := make([]complex128, fftLen)
	mag := make([]float32, bins)
	for f := range frames {
		for i := range buf {
			buf[i] = 0
		}
		for i := range frameLen {
			if j := f*frameHop + i; j < len(seg) {
				buf[i] = complex(float64(seg[j]*m.window[i]), 0)
			}
		}
		fft(buf)
		for k := range bins {
			mag[k] = float32(cmplx.Abs(buf[k]))
		}
		row := out[f*melBands : (f+1)*melBands]
		for k, a := range mag {
			if a == 0 {
				continue
			}
			wrow := m.mel[k*melBands : (k+1)*melBands]
			for b, wv := range wrow {
				row[b] += a * wv
			}
		}
		for b, v := range row {
			row[b] = float32(math.Log(float64(v + logFloor)))
		}
	}
	return out
}

// apply runs the convolution plus ReLU on x (channels x h x w). Stride-2
// layers pad one row and column at the end only, as TensorFlow's SAME
// padding does for even sizes.
func (c conv) apply(x []float32, h, w int) ([]float32, int, int) {
	if !c.k3 {
		hw := h * w
		y := make([]float32, c.out*hw)
		for o := range c.out {
			dst := y[o*hw : (o+1)*hw]
			bo := c.b[o]
			for i := range dst {
				dst[i] = bo
			}
			wrow := c.w[o*c.in : (o+1)*c.in]
			for i, wv := range wrow {
				if wv == 0 {
					continue
				}
				axpy(dst, x[i*hw:(i+1)*hw], wv)
			}
		}
		relu(y)
		return y, h, w
	}
	pad := 1
	oh, ow := h, w
	if c.stride == 2 {
		pad = 0
		oh, ow = h/2, w/2
	}
	y := make([]float32, c.out*oh*ow)
	for o := range c.out {
		dst := y[o*oh*ow : (o+1)*oh*ow]
		for i := range dst {
			dst[i] = c.b[o]
		}
		ins := []int{o}
		if !c.depthwise {
			ins = make([]int, c.in)
			for i := range ins {
				ins[i] = i
			}
		}
		for _, i := range ins {
			var k []float32
			if c.depthwise {
				k = c.w[o*9 : o*9+9]
			} else {
				k = c.w[(o*c.in+i)*9 : (o*c.in+i)*9+9]
			}
			src := x[i*h*w : (i+1)*h*w]
			for r := range oh {
				for q := range ow {
					var s float32
					for ky := range 3 {
						yy := r*c.stride + ky - pad
						if yy < 0 || yy >= h {
							continue
						}
						for kx := range 3 {
							xx := q*c.stride + kx - pad
							if xx < 0 || xx >= w {
								continue
							}
							s += src[yy*w+xx] * k[ky*3+kx]
						}
					}
					dst[r*ow+q] += s
				}
			}
		}
	}
	relu(y)
	return y, oh, ow
}

func axpy(dst, src []float32, a float32) {
	src = src[:len(dst)]
	i := 0
	for ; i+4 <= len(dst); i += 4 {
		dst[i] += a * src[i]
		dst[i+1] += a * src[i+1]
		dst[i+2] += a * src[i+2]
		dst[i+3] += a * src[i+3]
	}
	for ; i < len(dst); i++ {
		dst[i] += a * src[i]
	}
}

func relu(x []float32) {
	for i, v := range x {
		if v < 0 {
			x[i] = 0
		}
	}
}

var (
	twOnce sync.Once
	tw     []complex128
	rev    []int
)

// fft is an in-place radix-2 transform of length fftLen.
func fft(x []complex128) {
	twOnce.Do(func() {
		tw = make([]complex128, fftLen/2)
		for k := range tw {
			tw[k] = cmplx.Exp(complex(0, -2*math.Pi*float64(k)/fftLen))
		}
		rev = make([]int, fftLen)
		bitsN := 0
		for 1<<bitsN < fftLen {
			bitsN++
		}
		for i := range rev {
			r := 0
			for b := range bitsN {
				if i&(1<<b) != 0 {
					r |= 1 << (bitsN - 1 - b)
				}
			}
			rev[i] = r
		}
	})
	for i, j := range rev {
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= fftLen; size <<= 1 {
		half, step := size/2, fftLen/size
		for start := 0; start < fftLen; start += size {
			for k := range half {
				t := tw[k*step] * x[start+k+half]
				x[start+k+half] = x[start+k] - t
				x[start+k] += t
			}
		}
	}
}
