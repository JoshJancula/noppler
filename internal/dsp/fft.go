package dsp

import (
	"math"
	"math/bits"
)

// fftPlan is an in-place radix-2 FFT for one power-of-two size. It lets the
// STFT reuse one buffer for every frame instead of allocating per frame.
type fftPlan struct {
	n   int
	rev []int
	// tw holds each stage's twiddles back to back (stage of size m uses
	// m/2 entries), so the inner loop reads them in order instead of
	// striding through one table.
	twr, twi []float64
}

func newFFTPlan(n int) *fftPlan {
	p := &fftPlan{n: n, rev: make([]int, n)}
	shift := bits.UintSize - bits.Len(uint(n-1))
	for i := range p.rev {
		p.rev[i] = int(bits.Reverse(uint(i)) >> shift)
	}
	if n == 1 {
		p.rev[0] = 0
	}
	for size := 2; size <= n; size <<= 1 {
		for k := 0; k < size/2; k++ {
			a := -2 * math.Pi * float64(k) / float64(size)
			p.twr = append(p.twr, math.Cos(a))
			p.twi = append(p.twi, math.Sin(a))
		}
	}
	return p
}

// forward computes the DFT of x in place.
func (p *fftPlan) forward(x []complex128) { p.run(x, false) }

// inverse computes the inverse DFT of x in place, including the 1/n scale.
func (p *fftPlan) inverse(x []complex128) {
	p.run(x, true)
	s := 1 / float64(p.n)
	for i := range x {
		x[i] = complex(real(x[i])*s, imag(x[i])*s)
	}
}

func (p *fftPlan) run(x []complex128, inv bool) {
	n := p.n
	for i, j := range p.rev {
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	sign := 1.0
	if inv {
		sign = -1
	}
	off := 0
	for size := 2; size <= n; size <<= 1 {
		half := size / 2
		twr, twi := p.twr[off:off+half], p.twi[off:off+half]
		off += half
		for start := 0; start < n; start += size {
			lo, hi := x[start:start+half], x[start+half:start+size]
			for k := range lo {
				wr, wi := twr[k], sign*twi[k]
				a, b := lo[k], hi[k]
				tr := real(b)*wr - imag(b)*wi
				ti := real(b)*wi + imag(b)*wr
				lo[k] = complex(real(a)+tr, imag(a)+ti)
				hi[k] = complex(real(a)-tr, imag(a)-ti)
			}
		}
	}
}

// realPlan transforms real frames of length n through one complex FFT of
// length n/2 (even samples in the real part, odd in the imaginary), about
// half the work of a full complex transform.
type realPlan struct {
	n      int
	half   *fftPlan
	wr, wi []float64 // exp(-2*pi*i*k/n) for k = 0..n/2
	z      []complex128
}

func newRealPlan(n int) *realPlan {
	h := n / 2
	p := &realPlan{n: n, half: newFFTPlan(h), wr: make([]float64, h+1), wi: make([]float64, h+1), z: make([]complex128, h)}
	for k := 0; k <= h; k++ {
		a := -2 * math.Pi * float64(k) / float64(n)
		p.wr[k], p.wi[k] = math.Cos(a), math.Sin(a)
	}
	return p
}

// forward writes the full n-point spectrum of x (including the conjugate
// mirror half) to spec.
func (p *realPlan) forward(x []float64, spec []complex128) {
	h := p.n / 2
	for m := 0; m < h; m++ {
		p.z[m] = complex(x[2*m], x[2*m+1])
	}
	p.half.forward(p.z)
	for k := 0; k <= h; k++ {
		a := p.z[k%h]
		b := p.z[(h-k)%h]
		b = complex(real(b), -imag(b))
		e := (a + b) / 2
		o := (a - b) / 2
		o = complex(imag(o), -real(o)) // divide by i
		w := complex(p.wr[k], p.wi[k])
		spec[k] = e + w*o
	}
	for k := 1; k < h; k++ {
		v := spec[k]
		spec[p.n-k] = complex(real(v), -imag(v))
	}
}

// inverse writes the real signal for spec to x. Only bins 0..n/2 are read:
// the mirror half of a real signal's spectrum is implied, and the imaginary
// parts of the DC and Nyquist bins are dropped, as taking the real part of a
// complex inverse would.
func (p *realPlan) inverse(spec []complex128, x []float64) {
	h := p.n / 2
	for k := 0; k < h; k++ {
		a, b := spec[k], spec[h-k]
		if k == 0 {
			a, b = complex(real(a), 0), complex(real(b), 0)
		}
		bc := complex(real(b), -imag(b))
		e := (a + bc) / 2
		w := complex(p.wr[k], -p.wi[k])
		o := (a - bc) * w / 2
		p.z[k] = e + complex(-imag(o), real(o)) // e + i*o
	}
	p.half.inverse(p.z)
	for m := 0; m < h; m++ {
		x[2*m], x[2*m+1] = real(p.z[m]), imag(p.z[m])
	}
}
