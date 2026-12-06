package redact

import (
	_ "embed"
	"fmt"
	"sync"
)

// SFace (OpenCV Zoo face_recognition_sface_2021dec, see sface/NOTICE), a
// face recognition network run in pure Go, forward only. It maps a 112x112
// aligned face crop to a 128-value embedding. It is the held-out model of
// the effectiveness check; no cloak is computed against it.

//go:embed sface/weights.f32
var sfaceBlob []byte

const (
	sfaceSize = 112
	sfaceDim  = 128
)

type sfaceOp struct {
	c      conv
	stride int
	slope  []float32
	point  bool
}

type sfaceNet struct {
	ops      []sfaceOp
	fcW, fcB []float32 // 128 x 50176, both BatchNormalizations folded in
	fcIn     int
}

var loadSFace = sync.OnceValues(func() (*sfaceNet, error) { return decodeSFace(sfaceBlob) })

// decodeSFace reads the weights in the exported graph order: a full 3x3
// convolution, then thirteen depthwise 3x3 and pointwise 1x1 pairs, each
// convolution followed by its PReLU slopes, then the fully connected layer.
func decodeSFace(blob []byte) (*sfaceNet, error) {
	vals := floats(blob)
	pos := 0
	take := func(n int) []float32 {
		if pos+n > len(vals) {
			pos = len(vals) + 1
			return make([]float32, n)
		}
		v := vals[pos : pos+n]
		pos += n
		return v
	}
	n := &sfaceNet{}
	add := func(in, out, stride int, point bool) {
		taps := 9
		if point {
			taps = 1
		}
		c := conv{in: in, out: out}
		c.w, c.b = take(out*in*taps), take(out)
		n.ops = append(n.ops, sfaceOp{c: c, stride: stride, slope: take(out), point: point})
	}
	add(3, 32, 1, false)
	ch := 32
	for _, b := range []struct{ out, stride int }{
		{64, 1}, {128, 2}, {128, 1}, {256, 2}, {256, 1}, {512, 2},
		{512, 1}, {512, 1}, {512, 1}, {512, 1}, {512, 1}, {1024, 2}, {1024, 1},
	} {
		add(1, ch, b.stride, false)
		add(ch, b.out, 1, true)
		ch = b.out
	}
	n.fcIn = ch * 7 * 7
	n.fcW, n.fcB = take(sfaceDim*n.fcIn), take(sfaceDim)
	if pos != len(vals) || len(blob)%4 != 0 {
		return nil, fmt.Errorf("redact: SFace model has %d weights, want %d", len(vals), pos)
	}
	return n, nil
}

// forward returns the raw embedding of a 3x112x112 RGB crop with values 0 to
// 1. The network's own input step is (255*v - 127.5) / 128, applied before
// the first convolution's zero padding.
func (n *sfaceNet) forward(crop tensor) []float32 {
	x := newTensor(crop.c, crop.h, crop.w)
	for i, v := range crop.d {
		x.d[i] = (v*255 - 127.5) * 0.0078125
	}
	for _, op := range n.ops {
		if op.point {
			x = op.c.pointwise(x)
		} else {
			x = op.c.conv3x3(x, op.stride)
		}
		x = prelu(x, op.slope)
	}
	emb := make([]float32, sfaceDim)
	parallel(len(emb), func(j int) {
		row := n.fcW[j*n.fcIn : (j+1)*n.fcIn]
		var s0, s1, s2, s3 float32
		d := x.d[:n.fcIn]
		k := 0
		for ; k+4 <= len(d); k += 4 {
			s0 += row[k] * d[k]
			s1 += row[k+1] * d[k+1]
			s2 += row[k+2] * d[k+2]
			s3 += row[k+3] * d[k+3]
		}
		emb[j] = n.fcB[j] + s0 + s1 + s2 + s3
	})
	return emb
}
