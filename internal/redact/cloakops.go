package redact

import (
	"math"
	"slices"
)

// Image operations the cloak optimises through, each with the transpose
// needed to carry a gradient back. Planes are row-major float32 of width w
// and height h.

// taps is a 1-D resampling: output i reads the input at idx[i*n+k] with
// weight wt[i*n+k] for k in [0, n).
type taps struct {
	n   int
	idx []int
	wt  []float32
}

// bilinearTaps follows torch interpolate(mode="bilinear",
// align_corners=False): output i samples input (i+0.5)*ratio-0.5, clamped
// at 0.
func bilinearTaps(in, out int, ratio float64) taps {
	t := taps{n: 2, idx: make([]int, 2*out), wt: make([]float32, 2*out)}
	for i := range out {
		src := max(0, (float64(i)+0.5)*ratio-0.5)
		i0 := min(int(src), in-1)
		i1 := min(i0+1, in-1)
		l1 := float32(src - float64(i0))
		t.idx[2*i], t.idx[2*i+1] = i0, i1
		t.wt[2*i], t.wt[2*i+1] = 1-l1, l1
	}
	return t
}

// areaTaps averages the input under each output pixel, weighting partly
// covered pixels by their overlap (OpenCV's INTER_AREA when shrinking).
func areaTaps(in, out int) taps {
	r := float64(in) / float64(out)
	n := int(math.Ceil(r)) + 1
	t := taps{n: n, idx: make([]int, n*out), wt: make([]float32, n*out)}
	for i := range out {
		lo, hi := float64(i)*r, float64(i+1)*r
		k := 0
		for j := int(lo); j < in && float64(j) < hi && k < n; j++ {
			w := min(hi, float64(j+1)) - max(lo, float64(j))
			if w > 0 {
				t.idx[i*n+k], t.wt[i*n+k] = j, float32(w/r)
				k++
			}
		}
	}
	return t
}

// bicubicTaps follows OpenCV's INTER_CUBIC (a = -0.75, edges replicated).
func bicubicTaps(in, out int) taps {
	const a = -0.75
	cubic := func(x float64) float64 {
		x = math.Abs(x)
		switch {
		case x <= 1:
			return ((a+2)*x-(a+3))*x*x + 1
		case x < 2:
			return ((a*x-5*a)*x+8*a)*x - 4*a
		}
		return 0
	}
	ratio := float64(in) / float64(out)
	t := taps{n: 4, idx: make([]int, 4*out), wt: make([]float32, 4*out)}
	for i := range out {
		src := (float64(i)+0.5)*ratio - 0.5
		f := math.Floor(src)
		frac := src - f
		for k := range 4 {
			t.idx[4*i+k] = min(max(int(f)+k-1, 0), in-1)
			t.wt[4*i+k] = float32(cubic(frac - float64(k-1)))
		}
	}
	return t
}

// resize resamples a w x h plane to ow x oh, rows first.
func resize(src []float32, w, h int, tx, ty taps, ow, oh int) []float32 {
	mid := make([]float32, ow*h)
	parallelRows(h, func(y int) {
		s, d := src[y*w:(y+1)*w], mid[y*ow:(y+1)*ow]
		for x := range d {
			var v float32
			for k := range tx.n {
				v += tx.wt[x*tx.n+k] * s[tx.idx[x*tx.n+k]]
			}
			d[x] = v
		}
	})
	out := make([]float32, ow*oh)
	parallelRows(oh, func(y int) {
		d := out[y*ow : (y+1)*ow]
		for k := range ty.n {
			a, s := ty.wt[y*ty.n+k], mid[ty.idx[y*ty.n+k]*ow:]
			for x := range d {
				d[x] += a * s[x]
			}
		}
	})
	return out
}

// resizeGrad is the transpose of resize: g is ow x oh, the result w x h.
func resizeGrad(g []float32, w, h int, tx, ty taps, ow, oh int) []float32 {
	mid := make([]float32, ow*h)
	for y := range oh {
		s := g[y*ow : (y+1)*ow]
		for k := range ty.n {
			a, d := ty.wt[y*ty.n+k], mid[ty.idx[y*ty.n+k]*ow:]
			for x := range s {
				d[x] += a * s[x]
			}
		}
	}
	out := make([]float32, w*h)
	parallelRows(h, func(y int) {
		s, d := mid[y*ow:(y+1)*ow], out[y*w:(y+1)*w]
		for x, v := range s {
			for k := range tx.n {
				d[tx.idx[x*tx.n+k]] += tx.wt[x*tx.n+k] * v
			}
		}
	})
	return out
}

// parallelRows runs fn for every row in [0, n) across the CPUs, in bands.
func parallelRows(n int, fn func(y int)) {
	const band = 16
	parallel((n+band-1)/band, func(b int) {
		for y := b * band; y < min(n, (b+1)*band); y++ {
			fn(y)
		}
	})
}

// gaussKernel follows OpenCV's getGaussianKernel.
func gaussKernel(size int, sigma float64) []float32 {
	k := make([]float32, size)
	var sum float64
	vals := make([]float64, size)
	for i := range size {
		x := float64(i - (size-1)/2)
		vals[i] = math.Exp(-x * x / (2 * sigma * sigma))
		sum += vals[i]
	}
	for i, v := range vals {
		k[i] = float32(v / sum)
	}
	return k
}

// reflect101 maps an index outside [0, n) back inside, as OpenCV's default
// border does: -1 is 1 and n is n-2.
func reflect101(i, n int) int {
	if n == 1 {
		return 0
	}
	for i < 0 || i >= n {
		if i < 0 {
			i = -i
		}
		if i >= n {
			i = 2*(n-1) - i
		}
	}
	return i
}

// gaussBlur is a separable blur with kernel k. With zeroPad, samples outside
// the plane are 0; otherwise the border is reflected (OpenCV's default).
func gaussBlur(src []float32, w, h int, k []float32, zeroPad bool) []float32 {
	r := len(k) / 2
	at := func(i, n int) int {
		if zeroPad {
			if i < 0 || i >= n {
				return -1
			}
			return i
		}
		return reflect101(i, n)
	}
	mid := make([]float32, w*h)
	parallelRows(h, func(y int) {
		s, d := src[y*w:(y+1)*w], mid[y*w:(y+1)*w]
		for x := range d {
			var v float32
			for j, a := range k {
				if sx := at(x+j-r, w); sx >= 0 {
					v += a * s[sx]
				}
			}
			d[x] = v
		}
	})
	out := make([]float32, w*h)
	parallelRows(h, func(y int) {
		d := out[y*w : (y+1)*w]
		for j, a := range k {
			sy := at(y+j-r, h)
			if sy < 0 {
				continue
			}
			s := mid[sy*w : (sy+1)*w]
			for x := range d {
				d[x] += a * s[x]
			}
		}
	})
	return out
}

// percentile follows numpy's default linear interpolation.
func percentile(v []float32, q float64) float32 {
	s := slices.Clone(v)
	slices.Sort(s)
	pos := q / 100 * float64(len(s)-1)
	i := int(pos)
	if i+1 >= len(s) {
		return s[len(s)-1]
	}
	f := float32(pos - float64(i))
	return s[i]*(1-f) + s[i+1]*f
}

// affine is a 2x3 matrix mapping (x, y) to (a*x+b*y+c, d*x+e*y+f).
type affine [6]float64

func (m affine) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[1]*y + m[2], m[3]*x + m[4]*y + m[5]
}

func (m affine) invert() affine {
	det := m[0]*m[4] - m[1]*m[3]
	a, b, d, e := m[4]/det, -m[1]/det, -m[3]/det, m[0]/det
	return affine{a, b, -(a*m[2] + b*m[5]), d, e, -(d*m[2] + e*m[5])}
}

// arcTemplate is where the five landmarks sit in a 112x112 aligned crop.
var arcTemplate = [5][2]float64{
	{38.2946, 51.6963}, {73.5318, 51.5014}, {56.0252, 71.7366}, {41.5493, 92.3655}, {70.7299, 92.2041},
}

// similarity is the least-squares rotation, uniform scale, and translation
// taking src onto dst.
func similarity(src, dst [5][2]float64) affine {
	var ms, md [2]float64
	for i := range src {
		ms[0] += src[i][0] / 5
		ms[1] += src[i][1] / 5
		md[0] += dst[i][0] / 5
		md[1] += dst[i][1] / 5
	}
	var num1, num2, den float64
	for i := range src {
		sx, sy := src[i][0]-ms[0], src[i][1]-ms[1]
		dx, dy := dst[i][0]-md[0], dst[i][1]-md[1]
		num1 += sx*dx + sy*dy
		num2 += sx*dy - sy*dx
		den += sx*sx + sy*sy
	}
	a, b := num1/den, num2/den
	return affine{a, -b, md[0] - (a*ms[0] - b*ms[1]), b, a, md[1] - (b*ms[0] + a*ms[1])}
}

// warpTaps samples an aligned size x size crop from a w x h image through
// m (image to crop), as torch grid_sample(mode="bilinear",
// padding_mode="zeros", align_corners=False) does: crop pixel centres map
// back through m, and samples outside the image are 0.
func warpTaps(m affine, w, h, size int) taps {
	inv := m.invert()
	t := taps{n: 4, idx: make([]int, 4*size*size), wt: make([]float32, 4*size*size)}
	for v := range size {
		for u := range size {
			px, py := inv.apply(float64(u)+0.5, float64(v)+0.5)
			ix, iy := px-0.5, py-0.5
			x0, y0 := math.Floor(ix), math.Floor(iy)
			fx, fy := ix-x0, iy-y0
			o := 4 * (v*size + u)
			for k, c := range [4][3]float64{{0, 0, (1 - fx) * (1 - fy)}, {1, 0, fx * (1 - fy)}, {0, 1, (1 - fx) * fy}, {1, 1, fx * fy}} {
				sx, sy := int(x0)+int(c[0]), int(y0)+int(c[1])
				if sx < 0 || sy < 0 || sx >= w || sy >= h {
					continue
				}
				t.idx[o+k], t.wt[o+k] = sy*w+sx, float32(c[2])
			}
		}
	}
	return t
}

// aligner crops the aligned 112x112 face from a w x h work image. When the
// face is much larger than in the crop, the image is first shrunk by area
// averaging to about twice the crop's scale, so every work pixel feeds the
// crop (and receives gradient) instead of only those under bilinear taps.
type aligner struct {
	w, h, aw, ah int
	tx, ty       taps
	shrink       bool
	warp         taps
}

func newAligner(lm [5][2]float64, w, h int) aligner {
	m := similarity(lm, arcTemplate)
	scale := math.Hypot(m[0], m[3]) // crop pixels per work pixel
	a := aligner{w: w, h: h, aw: w, ah: h}
	if f := 2 * scale; f < 1 {
		a.shrink = true
		a.aw, a.ah = max(1, int(math.Round(float64(w)*f))), max(1, int(math.Round(float64(h)*f)))
		a.tx, a.ty = areaTaps(w, a.aw), areaTaps(h, a.ah)
		kx, ky := float64(a.aw)/float64(w), float64(a.ah)/float64(h)
		for i := range lm {
			lm[i] = [2]float64{lm[i][0] * kx, lm[i][1] * ky}
		}
		m = similarity(lm, arcTemplate)
	}
	a.warp = warpTaps(m, a.aw, a.ah, mbfSize)
	return a
}

// crop returns the aligned face of x (3 planes, w x h).
func (a aligner) crop(x tensor) tensor {
	if a.shrink {
		small := newTensor(3, a.ah, a.aw)
		for c := range 3 {
			copy(small.plane(c), resize(x.plane(c), a.w, a.h, a.tx, a.ty, a.aw, a.ah))
		}
		x = small
	}
	return gather(a.warp, x, mbfSize)
}

// grad carries a gradient on the crop back to the w x h work image.
func (a aligner) grad(g tensor) tensor {
	s := scatter(a.warp, g, a.ah, a.aw)
	if !a.shrink {
		return s
	}
	out := newTensor(3, a.h, a.w)
	for c := range 3 {
		copy(out.plane(c), resizeGrad(s.plane(c), a.w, a.h, a.tx, a.ty, a.aw, a.ah))
	}
	return out
}

// gather applies a warp to each channel of a 3-plane image.
func gather(t taps, x tensor, size int) tensor {
	out := newTensor(x.c, size, size)
	for c := range x.c {
		s, d := x.plane(c), out.plane(c)
		for i := range d {
			var v float32
			for k := range t.n {
				v += t.wt[i*t.n+k] * s[t.idx[i*t.n+k]]
			}
			d[i] = v
		}
	}
	return out
}

// scatter is the transpose of gather.
func scatter(t taps, g tensor, h, w int) tensor {
	out := newTensor(g.c, h, w)
	for c := range g.c {
		s, d := g.plane(c), out.plane(c)
		for i, v := range s {
			for k := range t.n {
				d[t.idx[i*t.n+k]] += t.wt[i*t.n+k] * v
			}
		}
	}
	return out
}

// lumWeights are the RGB weights of the luminance SSIM compares.
var lumWeights = [3]float32{0.299, 0.587, 0.114}

// ssimLoss returns 1 minus the mean SSIM of the luminance of x and base
// (3-plane images, values 0 to 1, Gaussian window 11 with sigma 1.5, zero
// padding) and its gradient with respect to x.
func ssimLoss(x, base tensor) (float32, tensor) {
	w, h := x.w, x.h
	n := w * h
	a, b := make([]float32, n), make([]float32, n)
	for c, k := range lumWeights {
		xs, bs := x.plane(c), base.plane(c)
		for i := range n {
			a[i] += k * xs[i]
			b[i] += k * bs[i]
		}
	}
	win := gaussKernel(11, 1.5)
	blur := func(p []float32) []float32 { return gaussBlur(p, w, h, win, true) }
	prod := func(p, q []float32) []float32 {
		out := make([]float32, n)
		for i := range out {
			out[i] = p[i] * q[i]
		}
		return out
	}
	ma, mb := blur(a), blur(b)
	eaa, ebb, eab := blur(prod(a, a)), blur(prod(b, b)), blur(prod(a, b))
	const c1, c2 = 0.01 * 0.01, 0.03 * 0.03
	ga, gaa, gab := make([]float32, n), make([]float32, n), make([]float32, n)
	var sum float64
	inv := 1 / float64(n)
	for i := range n {
		mA, mB := float64(ma[i]), float64(mb[i])
		saa := float64(eaa[i]) - mA*mA
		sbb := float64(ebb[i]) - mB*mB
		sab := float64(eab[i]) - mA*mB
		n1, n2 := 2*mA*mB+c1, 2*sab+c2
		d1, d2 := mA*mA+mB*mB+c1, saa+sbb+c2
		s := n1 * n2 / (d1 * d2)
		sum += s
		dMa := 2*mB*n2/(d1*d2) - s*2*mA/d1
		dSaa := -s / d2
		dSab := 2 * n1 / (d1 * d2)
		// The loss is 1 - mean(S): every partial is negated and averaged.
		ga[i] = float32(-inv * (dMa - 2*mA*dSaa - mB*dSab))
		gaa[i] = float32(-inv * dSaa)
		gab[i] = float32(-inv * dSab)
	}
	ba, baa, bab := blur(ga), blur(gaa), blur(gab)
	g := newTensor(3, h, w)
	for c, k := range lumWeights {
		d := g.plane(c)
		for i := range n {
			d[i] = k * (ba[i] + 2*a[i]*baa[i] + b[i]*bab[i])
		}
	}
	return float32(1 - sum*inv), g
}
