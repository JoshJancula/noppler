package redact

import (
	"encoding/binary"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

// Small pure-Go neural network kernels shared by the face models: CHW
// float32 tensors, 1x1 and 3x3 convolutions, and their input gradients.

// tensor is a CHW feature map.
type tensor struct {
	c, h, w int
	d       []float32
}

func newTensor(c, h, w int) tensor { return tensor{c, h, w, make([]float32, c*h*w)} }

func (t tensor) plane(i int) []float32 { return t.d[i*t.h*t.w : (i+1)*t.h*t.w] }

// floats decodes a little-endian float32 blob.
func floats(blob []byte) []float32 {
	vals := make([]float32, len(blob)/4)
	for i := range vals {
		vals[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[4*i:]))
	}
	return vals
}

// parallel runs fn for every index in [0, n) across the CPUs.
func parallel(n int, fn func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(n, runtime.GOMAXPROCS(0)) {
		wg.Go(func() {
			for j := int(next.Add(1) - 1); j < n; j = int(next.Add(1) - 1) {
				fn(j)
			}
		})
	}
	wg.Wait()
}

// conv holds one convolution's weights. For a 3x3 convolution, in is the
// number of input channels per group: 1 for depthwise, all of them for a
// full convolution. A 1x1 convolution is always full.
type conv struct {
	in, out int
	w, b    []float32
}

func (c conv) pointwise(x tensor) tensor {
	out := newTensor(c.out, x.h, x.w)
	mix(out, c.w, c.b, x)
	return out
}

// mix sets each plane o of dst to b[o] + sum over i of w[o*src.c+i] * plane
// i of src. b may be nil.
func mix(dst tensor, w, b []float32, src tensor) {
	in := src.c
	parallel(dst.c, func(o int) {
		d := dst.plane(o)
		bias := float32(0)
		if b != nil {
			bias = b[o]
		}
		for k := range d {
			d[k] = bias
		}
		row := w[o*in : (o+1)*in]
		i := 0
		for ; i+4 <= in; i += 4 {
			a0, a1, a2, a3 := row[i], row[i+1], row[i+2], row[i+3]
			s0, s1, s2, s3 := src.plane(i), src.plane(i+1), src.plane(i+2), src.plane(i+3)
			s0, s1, s2, s3 = s0[:len(d)], s1[:len(d)], s2[:len(d)], s3[:len(d)]
			for k := range d {
				d[k] += a0*s0[k] + a1*s1[k] + a2*s2[k] + a3*s3[k]
			}
		}
		for ; i < in; i++ {
			a, s := row[i], src.plane(i)
			s = s[:len(d)]
			for k := range d {
				d[k] += a * s[k]
			}
		}
	})
}

// transpose returns the out x in matrix w as in x out.
func transpose(w []float32, out, in int) []float32 {
	t := make([]float32, len(w))
	for o := range out {
		for i := range in {
			t[i*out+o] = w[o*in+i]
		}
	}
	return t
}

// conv3Size is the output size of a 3x3 convolution with padding 1.
func conv3Size(n, stride int) int { return (n-1)/stride + 1 }

// span returns the output columns [lo, hi) whose input column x*stride+k-1
// lies inside [0, n).
func span(k, stride, n, outN int) (lo, hi int) {
	lo = 0
	if k == 0 {
		lo = 1
	}
	hi = min(outN, (n-k)/stride+1)
	return lo, hi
}

// conv3x3 is a grouped 3x3 convolution with padding 1.
func (c conv) conv3x3(x tensor, stride int) tensor {
	oh, ow := conv3Size(x.h, stride), conv3Size(x.w, stride)
	out := newTensor(c.out, oh, ow)
	groups := x.c / c.in
	perGroup := c.out / groups
	parallel(c.out, func(o int) {
		dst := out.plane(o)
		for k := range dst {
			dst[k] = c.b[o]
		}
		first := (o / perGroup) * c.in
		for i := range c.in {
			src := x.plane(first + i)
			wk := c.w[(o*c.in+i)*9 : (o*c.in+i)*9+9]
			for ky := range 3 {
				ylo, yhi := span(ky, stride, x.h, oh)
				for kx := range 3 {
					a := wk[ky*3+kx]
					xlo, xhi := span(kx, stride, x.w, ow)
					for y := ylo; y < yhi; y++ {
						row := dst[y*ow : (y+1)*ow]
						s := src[(y*stride+ky-1)*x.w:]
						if stride == 1 {
							s = s[kx-1+xlo:]
							r := row[xlo:xhi]
							s = s[:len(r)]
							for xx := range r {
								r[xx] += a * s[xx]
							}
							continue
						}
						for xx := xlo; xx < xhi; xx++ {
							row[xx] += a * s[xx*stride+kx-1]
						}
					}
				}
			}
		}
	})
	return out
}

// conv3x3Grad returns the gradient with respect to the input of conv3x3,
// given the output gradient g and the input's shape.
func (c conv) conv3x3Grad(g tensor, ih, iw, inC, stride int) tensor {
	gx := newTensor(inC, ih, iw)
	groups := inC / c.in
	perGroup := c.out / groups
	oh, ow := g.h, g.w
	parallel(inC, func(ci int) {
		dst := gx.plane(ci)
		grp, i := ci/c.in, ci%c.in
		for o := grp * perGroup; o < (grp+1)*perGroup; o++ {
			src := g.plane(o)
			wk := c.w[(o*c.in+i)*9 : (o*c.in+i)*9+9]
			for ky := range 3 {
				ylo, yhi := span(ky, stride, ih, oh)
				for kx := range 3 {
					a := wk[ky*3+kx]
					xlo, xhi := span(kx, stride, iw, ow)
					for y := ylo; y < yhi; y++ {
						s := src[y*ow : (y+1)*ow]
						row := dst[(y*stride+ky-1)*iw:]
						if stride == 1 {
							row = row[kx-1+xlo:]
							r := s[xlo:xhi]
							row = row[:len(r)]
							for xx := range r {
								row[xx] += a * r[xx]
							}
							continue
						}
						for xx := xlo; xx < xhi; xx++ {
							row[xx*stride+kx-1] += a * s[xx]
						}
					}
				}
			}
		}
	})
	return gx
}

// add sums a and b, which must have the same shape.
func add(a, b tensor) tensor {
	out := newTensor(a.c, a.h, a.w)
	for i := range out.d {
		out.d[i] = a.d[i] + b.d[i]
	}
	return out
}
