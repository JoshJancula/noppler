package redact

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

// The YuNet face detector (see yunet/NOTICE), run in pure Go. The network is
// a backbone of pointwise and depthwise convolutions with max pooling, a
// feature pyramid at strides 8, 16, and 32, and per-level heads for face
// class, objectness, and box. The landmark head is not used.

//go:embed yunet/weights.f32
var yunetBlob []byte

// tensor is a CHW feature map.
type tensor struct {
	c, h, w int
	d       []float32
}

func newTensor(c, h, w int) tensor { return tensor{c, h, w, make([]float32, c*h*w)} }

func (t tensor) plane(i int) []float32 { return t.d[i*t.h*t.w : (i+1)*t.h*t.w] }

// conv holds one convolution's weights: a 1x1 (in to out), a depthwise 3x3
// (out channels, one filter each), or the 3x3 stem.
type conv struct {
	in, out int
	w, b    []float32
}

// block is a 1x1 convolution followed by a depthwise 3x3.
type block struct{ pw, dw conv }

type yunetNet struct {
	stem     conv
	backbone [11]block
	// lateral[l] is the neck block for pyramid level l (0 is stride 8).
	lateral        [3]block
	cls, obj, bbox [3]block
}

// yunetStrides are the pyramid levels' strides, finest first.
var yunetStrides = [3]int{8, 16, 32}

var loadYuNet = sync.OnceValues(func() (*yunetNet, error) { return decodeYuNet(yunetBlob) })

// decodeYuNet reads the weights in the exported graph order.
func decodeYuNet(blob []byte) (*yunetNet, error) {
	vals := make([]float32, len(blob)/4)
	for i := range vals {
		vals[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[4*i:]))
	}
	pos := 0
	take := func(in, out, k int) conv {
		n := out * in * k * k
		if pos+n+out > len(vals) {
			pos = len(vals) + 1
			return conv{in: in, out: out}
		}
		c := conv{in: in, out: out, w: vals[pos : pos+n], b: vals[pos+n : pos+n+out]}
		pos += n + out
		return c
	}
	blk := func(in, out int) block { return block{take(in, out, 1), take(1, out, 3)} }
	n := &yunetNet{stem: take(3, 16, 3)}
	chans := [11][2]int{{16, 16}, {16, 16}, {16, 32}, {32, 32}, {32, 64}, {64, 64}, {64, 64}, {64, 64}, {64, 64}, {64, 64}, {64, 64}}
	for i, c := range chans {
		n.backbone[i] = blk(c[0], c[1])
	}
	for l := 2; l >= 0; l-- {
		n.lateral[l] = blk(64, 64)
	}
	for _, head := range []struct {
		dst *[3]block
		out int
	}{{&n.cls, 1}, {&n.bbox, 4}, {&n.obj, 1}} {
		for l := range 3 {
			head.dst[l] = blk(64, head.out)
		}
	}
	if pos != len(vals) || len(blob)%4 != 0 {
		return nil, fmt.Errorf("redact: face model has %d weights, want %d", len(vals), pos)
	}
	return n, nil
}

// yunetOut holds per-level head outputs: score maps and box maps.
type yunetOut struct {
	cls, obj, bbox [3]tensor
}

// forward runs the network on a BGR image with values 0 to 255 whose height
// and width are multiples of 32.
func (n *yunetNet) forward(x tensor) yunetOut {
	t := relu(n.stem.stem3x3(x))
	t = maxPool(n.backbone[0].apply(t, true))
	for _, b := range n.backbone[1:5] {
		t = b.apply(t, true)
	}
	t = maxPool(t)
	f8 := n.backbone[6].apply(n.backbone[5].apply(t, true), true)
	f16 := n.backbone[8].apply(n.backbone[7].apply(maxPool(f8), true), true)
	f32 := n.backbone[10].apply(n.backbone[9].apply(maxPool(f16), true), true)

	var p [3]tensor
	p[2] = n.lateral[2].apply(f32, true)
	p[1] = n.lateral[1].apply(add(f16, upsample(p[2])), true)
	p[0] = n.lateral[0].apply(add(f8, upsample(p[1])), true)
	var o yunetOut
	for l := range 3 {
		o.cls[l] = sigmoid(n.cls[l].apply(p[l], false))
		o.obj[l] = sigmoid(n.obj[l].apply(p[l], false))
		o.bbox[l] = n.bbox[l].apply(p[l], false)
	}
	return o
}

func (b block) apply(x tensor, withRelu bool) tensor {
	t := b.dw.depthwise3x3(b.pw.pointwise(x))
	if withRelu {
		relu(t)
	}
	return t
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

func (c conv) pointwise(x tensor) tensor {
	out := newTensor(c.out, x.h, x.w)
	parallel(c.out, func(o int) {
		dst := out.plane(o)
		for k := range dst {
			dst[k] = c.b[o]
		}
		for i := range c.in {
			a := c.w[o*c.in+i]
			src := x.plane(i)
			for k, v := range src {
				dst[k] += a * v
			}
		}
	})
	return out
}

// depthwise3x3 applies one 3x3 filter per channel, padding 1, stride 1.
func (c conv) depthwise3x3(x tensor) tensor {
	out := newTensor(x.c, x.h, x.w)
	h, w := x.h, x.w
	parallel(x.c, func(ch int) {
		src, dst := x.plane(ch), out.plane(ch)
		k := c.w[ch*9 : ch*9+9]
		for i := range dst {
			dst[i] = c.b[ch]
		}
		for y := range h {
			row := dst[y*w : (y+1)*w]
			for ky := -1; ky <= 1; ky++ {
				sy := y + ky
				if sy < 0 || sy >= h {
					continue
				}
				s := src[sy*w : (sy+1)*w]
				k0, k1, k2 := k[(ky+1)*3], k[(ky+1)*3+1], k[(ky+1)*3+2]
				row[0] += k1 * s[0]
				if w > 1 {
					row[0] += k2 * s[1]
					row[w-1] += k0*s[w-2] + k1*s[w-1]
				}
				for x := 1; x < w-1; x++ {
					row[x] += k0*s[x-1] + k1*s[x] + k2*s[x+1]
				}
			}
		}
	})
	return out
}

// stem3x3 is the first convolution: 3x3, stride 2, padding 1, full channels.
func (c conv) stem3x3(x tensor) tensor {
	oh, ow := (x.h+1)/2, (x.w+1)/2
	out := newTensor(c.out, oh, ow)
	parallel(c.out, func(o int) {
		dst := out.plane(o)
		for k := range dst {
			dst[k] = c.b[o]
		}
		for i := range c.in {
			src := x.plane(i)
			wk := c.w[(o*c.in+i)*9 : (o*c.in+i)*9+9]
			for y := range oh {
				row := dst[y*ow : (y+1)*ow]
				for ky := range 3 {
					sy := 2*y + ky - 1
					if sy < 0 || sy >= x.h {
						continue
					}
					s := src[sy*x.w : (sy+1)*x.w]
					for kx := range 3 {
						a := wk[ky*3+kx]
						for xx := range ow {
							if sx := 2*xx + kx - 1; sx >= 0 && sx < x.w {
								row[xx] += a * s[sx]
							}
						}
					}
				}
			}
		}
	})
	return out
}

func relu(t tensor) tensor {
	for i, v := range t.d {
		if v < 0 {
			t.d[i] = 0
		}
	}
	return t
}

func sigmoid(t tensor) tensor {
	for i, v := range t.d {
		t.d[i] = float32(1 / (1 + math.Exp(-float64(v))))
	}
	return t
}

// maxPool is 2x2 with stride 2 on even sizes.
func maxPool(x tensor) tensor {
	oh, ow := x.h/2, x.w/2
	out := newTensor(x.c, oh, ow)
	parallel(x.c, func(ch int) {
		src, dst := x.plane(ch), out.plane(ch)
		for y := range oh {
			a, b := src[2*y*x.w:], src[(2*y+1)*x.w:]
			for xx := range ow {
				dst[y*ow+xx] = max(a[2*xx], a[2*xx+1], b[2*xx], b[2*xx+1])
			}
		}
	})
	return out
}

// upsample doubles height and width by nearest neighbour.
func upsample(x tensor) tensor {
	out := newTensor(x.c, x.h*2, x.w*2)
	for ch := range x.c {
		src, dst := x.plane(ch), out.plane(ch)
		for y := range out.h {
			for xx := range out.w {
				dst[y*out.w+xx] = src[(y/2)*x.w+xx/2]
			}
		}
	}
	return out
}

// add sums b into a, which must have the same shape.
func add(a, b tensor) tensor {
	out := newTensor(a.c, a.h, a.w)
	for i := range out.d {
		out.d[i] = a.d[i] + b.d[i]
	}
	return out
}
