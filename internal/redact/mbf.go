package redact

import (
	_ "embed"
	"fmt"
	"math"
	"sync"
)

// MobileFaceNet (InsightFace buffalo_s w600k_mbf, see mbf/NOTICE), a face
// recognition network run in pure Go. It maps a 112x112 aligned face crop to
// a 512-value embedding; the cloak needs its gradient with respect to the
// crop, so the network keeps what the backward pass needs.

//go:embed mbf/weights.f32
var mbfBlob []byte

// mbfSize is the network's input width and height.
const mbfSize = 112

type mbfOpKind uint8

const (
	opConv3 mbfOpKind = iota // grouped 3x3, padding 1
	opPoint                  // 1x1
	opPReLU
	opSave // push the current tensor for a later residual add
	opAdd  // add the most recently saved tensor
)

type mbfOp struct {
	kind   mbfOpKind
	stride int
	c      conv
	wt     []float32 // 1x1 weights transposed, for the backward pass
	slope  []float32
}

type mbfNet struct {
	ops      []mbfOp
	fcW, fcB []float32 // 512 x 3136, BatchNormalization folded in
	fcIn     int
}

var loadMBF = sync.OnceValues(func() (*mbfNet, error) { return decodeMBF(mbfBlob) })

// decodeMBF reads the weights in the exported graph order.
func decodeMBF(blob []byte) (*mbfNet, error) {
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
	n := &mbfNet{}
	conv3 := func(in, out, perGroup, stride int) {
		c := conv{in: perGroup, out: out}
		c.w, c.b = take(out*perGroup*9), take(out)
		n.ops = append(n.ops, mbfOp{kind: opConv3, stride: stride, c: c})
	}
	point := func(in, out int) {
		c := conv{in: in, out: out}
		c.w, c.b = take(out*in), take(out)
		n.ops = append(n.ops, mbfOp{kind: opPoint, c: c, wt: transpose(c.w, out, in)})
	}
	prelu := func(ch int) { n.ops = append(n.ops, mbfOp{kind: opPReLU, slope: take(ch)}) }
	// bottleneck is an expanding 1x1, a depthwise 3x3, and a linear 1x1.
	bottleneck := func(in, mid, out, stride int, residual bool) {
		if residual {
			n.ops = append(n.ops, mbfOp{kind: opSave})
		}
		point(in, mid)
		prelu(mid)
		conv3(mid, mid, 1, stride)
		prelu(mid)
		point(mid, out)
		if residual {
			n.ops = append(n.ops, mbfOp{kind: opAdd})
		}
	}

	conv3(3, 128, 3, 2)
	prelu(128)
	conv3(128, 128, 2, 1)
	prelu(128)
	for _, stage := range []struct{ in, mid, out, repeat int }{
		{128, 128, 128, 4}, {128, 256, 256, 6}, {256, 512, 256, 2},
	} {
		bottleneck(stage.in, stage.mid, stage.out, 2, false)
		for range stage.repeat {
			bottleneck(stage.out, stage.out, stage.out, 1, true)
		}
	}
	point(256, 512)
	prelu(512)
	point(512, 64)
	prelu(64)
	n.fcIn = 64 * 7 * 7
	n.fcW, n.fcB = take(512*n.fcIn), take(512)
	if pos != len(vals) || len(blob)%4 != 0 {
		return nil, fmt.Errorf("redact: recognition model has %d weights, want %d", len(vals), pos)
	}
	return n, nil
}

// mbfTape holds what the backward pass needs from one forward pass.
type mbfTape struct {
	shapes []tensor // each op's input, data kept only for PReLU
	last   tensor   // the input to the fully connected layer
}

// forward returns the raw embedding of a 3x112x112 RGB crop with values 0
// to 1. When tape is not nil, it records the pass for backward.
func (n *mbfNet) forward(crop tensor, tape *mbfTape) []float32 {
	x := newTensor(crop.c, crop.h, crop.w)
	for i, v := range crop.d {
		x.d[i] = 2*v - 1
	}
	var saved []tensor
	if tape != nil {
		tape.shapes = tape.shapes[:0]
	}
	for _, op := range n.ops {
		if tape != nil {
			tape.shapes = append(tape.shapes, x)
		}
		switch op.kind {
		case opConv3:
			x = op.c.conv3x3(x, op.stride)
		case opPoint:
			x = op.c.pointwise(x)
		case opPReLU:
			x = prelu(x, op.slope)
		case opSave:
			saved = append(saved, x)
		case opAdd:
			x = add(x, saved[len(saved)-1])
			saved = saved[:len(saved)-1]
		}
	}
	if tape != nil {
		tape.last = x
	}
	emb := make([]float32, 512)
	parallel(len(emb), func(j int) {
		row := n.fcW[j*n.fcIn : (j+1)*n.fcIn]
		s := n.fcB[j]
		for k, v := range x.d[:n.fcIn] {
			s += row[k] * v
		}
		emb[j] = s
	})
	return emb
}

// backward returns the gradient with respect to the crop (values 0 to 1)
// of a loss whose gradient with respect to the raw embedding is gEmb.
func (n *mbfNet) backward(tape *mbfTape, gEmb []float32) tensor {
	last := tape.last
	g := newTensor(last.c, last.h, last.w)
	const chunk = 256
	parallel((n.fcIn+chunk-1)/chunk, func(ci int) {
		lo, hi := ci*chunk, min(n.fcIn, (ci+1)*chunk)
		dst := g.d[lo:hi]
		for j, gj := range gEmb {
			row := n.fcW[j*n.fcIn+lo : j*n.fcIn+hi]
			for k := range dst {
				dst[k] += gj * row[k]
			}
		}
	})
	var branch []tensor
	for i := len(n.ops) - 1; i >= 0; i-- {
		op, in := n.ops[i], tape.shapes[i]
		switch op.kind {
		case opConv3:
			g = op.c.conv3x3Grad(g, in.h, in.w, in.c, op.stride)
		case opPoint:
			gx := newTensor(in.c, in.h, in.w)
			mix(gx, op.wt, nil, g)
			g = gx
		case opPReLU:
			preluGrad(g, in, op.slope)
		case opAdd:
			branch = append(branch, g)
		case opSave:
			g = add(g, branch[len(branch)-1])
			branch = branch[:len(branch)-1]
		}
	}
	for i, v := range g.d {
		g.d[i] = 2 * v
	}
	return g
}

func prelu(x tensor, slope []float32) tensor {
	out := newTensor(x.c, x.h, x.w)
	for c := range x.c {
		a, src, dst := slope[c], x.plane(c), out.plane(c)
		for i, v := range src {
			if v < 0 {
				v *= a
			}
			dst[i] = v
		}
	}
	return out
}

// preluGrad scales g in place by the slope where the input x was negative.
func preluGrad(g, x tensor, slope []float32) {
	for c := range x.c {
		a, src, dst := slope[c], x.plane(c), g.plane(c)
		for i, v := range src {
			if v < 0 {
				dst[i] *= a
			}
		}
	}
}

// cosineGrad returns the cosine similarity of emb with the unit vector v and
// its gradient with respect to emb.
func cosineGrad(emb, v []float32) (float32, []float32) {
	var ss, dot float64
	for i, e := range emb {
		ss += float64(e) * float64(e)
		dot += float64(e) * float64(v[i])
	}
	norm := math.Sqrt(ss)
	cos := dot / norm
	g := make([]float32, len(emb))
	for i, e := range emb {
		g[i] = float32((float64(v[i]) - cos*float64(e)/norm) / norm)
	}
	return float32(cos), g
}
