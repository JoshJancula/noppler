package redact

import (
	_ "embed"
	"fmt"
	"math"
	"sync"
)

// The YuNet face detector (see yunet/NOTICE), run in pure Go. The network is
// a backbone of pointwise and depthwise convolutions with max pooling, a
// feature pyramid at strides 8, 16, and 32, and per-level heads for face
// class, objectness, box, and five landmarks (eyes, nose tip, mouth corners).

//go:embed yunet/weights.f32
var yunetBlob []byte

// block is a 1x1 convolution followed by a depthwise 3x3.
type block struct{ pw, dw conv }

type yunetNet struct {
	stem     conv
	backbone [11]block
	// lateral[l] is the neck block for pyramid level l (0 is stride 8).
	lateral             [3]block
	cls, obj, bbox, kps [3]block
}

// yunetStrides are the pyramid levels' strides, finest first.
var yunetStrides = [3]int{8, 16, 32}

var loadYuNet = sync.OnceValues(func() (*yunetNet, error) { return decodeYuNet(yunetBlob) })

// decodeYuNet reads the weights in the exported graph order.
func decodeYuNet(blob []byte) (*yunetNet, error) {
	vals := floats(blob)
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
	}{{&n.cls, 1}, {&n.bbox, 4}, {&n.obj, 1}, {&n.kps, 10}} {
		for l := range 3 {
			head.dst[l] = blk(64, head.out)
		}
	}
	if pos != len(vals) || len(blob)%4 != 0 {
		return nil, fmt.Errorf("redact: face model has %d weights, want %d", len(vals), pos)
	}
	return n, nil
}

// yunetOut holds per-level head outputs: score, box, and landmark maps.
type yunetOut struct {
	cls, obj, bbox, kps [3]tensor
}

// forward runs the network on a BGR image with values 0 to 255 whose height
// and width are multiples of 32.
func (n *yunetNet) forward(x tensor) yunetOut {
	t := relu(n.stem.conv3x3(x, 2))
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
		o.kps[l] = n.kps[l].apply(p[l], false)
	}
	return o
}

func (b block) apply(x tensor, withRelu bool) tensor {
	t := b.dw.conv3x3(b.pw.pointwise(x), 1)
	if withRelu {
		relu(t)
	}
	return t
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
