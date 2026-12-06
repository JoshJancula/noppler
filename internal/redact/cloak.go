package redact

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand/v2"
)

// The cloak: a brightness change too small to notice, shaped by the face and
// its texture, that aims to move the face's embedding in a recognition model
// away from the original. It is the perceptual cloak of spike S1
// (local/planning/face-redaction/spike-s1.md), optimised through simulated
// uploads (downscale and JPEG) so it survives social media. It may reduce
// matching by some current systems; it is no guarantee.

// CloakParams tunes one cloak.
type CloakParams struct {
	// Budget is the largest change of a pixel's brightness, 0 to 1.
	Budget float64
	// Steps is the number of optimisation steps.
	Steps int
	// Visibility weighs the visible-change penalty (1 - SSIM).
	Visibility float64
	// CoarseVisibility weighs the same penalty on a half-size copy, which
	// sees soft blotches the full-size window misses.
	CoarseVisibility float64
	// WorkWidth is the face width the change is computed at; larger faces
	// are scaled down for the work and the change is scaled back up.
	WorkWidth int
	// Floor is the smallest share of the budget a smooth area gets.
	Floor float64
	// DetailWidth is the face width the detail map is measured at, so a
	// sharp high-resolution face is judged as smooth as the recogniser sees
	// it; 0 measures at the work size.
	DetailWidth int
	// Seed makes the result repeatable.
	Seed uint64
}

// CloakLevel trades time for protection.
type CloakLevel string

const (
	CloakLight    CloakLevel = "light"
	CloakStandard CloakLevel = "standard"
	CloakStrong   CloakLevel = "strong"
)

// cloakVisibility is the visibility penalty's weight (1 - SSIM). Weight 8
// matched the spike's LPIPS-penalised cloak on the S1 judge.
const cloakVisibility = 8

// CloakLevels are the measured levels, for a face in a sharing copy
// (Checkpoint C2c, 1080 px copies of the private fixtures; the share of
// faces SFace and FaceNet still matched after a simulated upload):
//
//	        same photo  other photos of the person
//	light      86%           30%
//	standard   46%           12%
//	strong     18%            5%
//
// The detail map is measured at a 112 px face, the recogniser's scale, so a
// sharp face gets the same room as a small one. The tighter, softer oval
// keeps the change off the jaw line, and the half-size visibility penalty
// suppresses mottling, for about a fifth less visible change at a few
// points of protection.
var CloakLevels = map[CloakLevel]CloakParams{
	CloakLight:    {Budget: 16.0 / 255, Steps: 60, Visibility: cloakVisibility, WorkWidth: 320, Floor: 0.15, DetailWidth: 112, CoarseVisibility: cloakVisibility},
	CloakStandard: {Budget: 20.0 / 255, Steps: 120, Visibility: cloakVisibility, WorkWidth: 320, Floor: 0.15, DetailWidth: 112, CoarseVisibility: cloakVisibility},
	CloakStrong:   {Budget: 24.0 / 255, Steps: 120, Visibility: cloakVisibility, WorkWidth: 320, Floor: 0.35, DetailWidth: 112, CoarseVisibility: cloakVisibility},
}

// ErrCloakFace means a face is too small to cloak.
var ErrCloakFace = errors.New("redact: face too small to cloak")

// minCloakFace is the smallest face width, in pixels, the cloak accepts.
const minCloakFace = 24

const (
	cloakPad  = 0.4  // the work region is the face box grown by this on each side
	cloakRate = 0.05 // Adam learning rate
)

// cloakDelta is a brightness change, 0 to 1 per unit, for every pixel of a
// region of the photo.
type cloakDelta struct {
	rect image.Rectangle
	d    []float32
	// cos is the recognition model's cosine similarity of the cloaked work
	// copy with the original at the last step.
	cos float32
}

// cloak computes a cloak for face. progress, when not nil, is called after
// every step.
func (s *Snapshot) cloak(ctx context.Context, face Face, p CloakParams, progress func(done, total int)) (cloakDelta, error) {
	if face.Width < minCloakFace || face.Height < minCloakFace {
		return cloakDelta{}, ErrCloakFace
	}
	net, err := loadMBF()
	if err != nil {
		return cloakDelta{}, err
	}
	W, H := s.Width(), s.Height()
	x0 := max(0, int(face.X-cloakPad*face.Width))
	y0 := max(0, int(face.Y-cloakPad*face.Height))
	x1 := min(W, int(math.Ceil(face.X+face.Width+cloakPad*face.Width)))
	y1 := min(H, int(math.Ceil(face.Y+face.Height+cloakPad*face.Height)))
	rect := image.Rect(x0, y0, x1, y1)
	rw, rh := rect.Dx(), rect.Dy()
	sw, sh := rw, rh
	if sc := float64(p.WorkWidth) / face.Width; sc < 1 {
		sw = max(16, int(math.RoundToEven(float64(rw)*sc)))
		sh = max(16, int(math.RoundToEven(float64(rh)*sc)))
	}
	kx, ky := float64(sw)/float64(rw), float64(sh)/float64(rh)
	var lm [5][2]float64
	for i, pt := range face.Landmarks {
		lm[i] = [2]float64{(pt[0] - float64(x0)) * kx, (pt[1] - float64(y0)) * ky}
	}
	box := [4]float64{(face.X - float64(x0)) * kx, (face.Y - float64(y0)) * ky, face.Width * kx, face.Height * ky}

	small := s.scaledTo(rect, sw, sh)
	base := newTensor(3, sh, sw)
	for y := range sh {
		row := small.Pix[y*small.Stride:]
		for x := range sw {
			for c := range 3 {
				base.d[c*sh*sw+y*sw+x] = float32(row[4*x+c]) / 255
			}
		}
	}
	budget := faceEllipse(sw, sh, box, lm)
	detail := detailMap(small, p.Floor)
	if p.DetailWidth > 0 && float64(p.DetailWidth) < box[2] {
		sc := float64(p.DetailWidth) / box[2]
		dw, dh := max(8, int(math.Round(float64(sw)*sc))), max(8, int(math.Round(float64(sh)*sc)))
		coarse := detailMap(s.scaledTo(rect, dw, dh), p.Floor)
		detail = resize(coarse, dw, dh, bilinearTaps(dw, sw, float64(dw)/float64(sw)), bilinearTaps(dh, sh, float64(dh)/float64(sh)), sw, sh)
	}
	for i, v := range detail {
		budget[i] *= v * float32(p.Budget)
	}

	align := newAligner(lm, sw, sh)
	orig := unitVec(net.forward(align.crop(base), nil))

	// upload is the shrink a social upload applies to the work copy: the
	// whole photo goes to uploadEdge on its long side, averaging pixels.
	upload := min(1, uploadEdge/float64(max(W, H))) * float64(rw) / float64(sw)
	half := newHalver(sw, sh, base)
	n := sw * sh
	param, m1, m2 := make([]float32, n), make([]float32, n), make([]float32, n)
	th := make([]float32, n)
	rng := rand.New(rand.NewPCG(p.Seed, 0x6e6f70706c6572))
	var cos float32
	var tape mbfTape
	for step := range p.Steps {
		if err := ctx.Err(); err != nil {
			return cloakDelta{}, err
		}
		x := newTensor(3, sh, sw)
		for i, v := range param {
			th[i] = float32(math.Tanh(float64(v)))
			d := th[i] * budget[i]
			for c := range 3 {
				x.d[c*n+i] = min(max(base.d[c*n+i]+d, 0), 1)
			}
		}

		xa := x
		scale := 0.5 + 0.5*rng.Float64()
		if upload < 1 && rng.Float64() < 0.5 {
			scale = upload * (0.85 + 0.3*rng.Float64())
		}
		// The JPEG, when drawn, is applied at the shrunk size, as an upload
		// does, and only in the forward pass (straight-through gradient).
		jpegQ := 0
		if rng.Float64() < 0.5 {
			jpegQ = 60 + rng.IntN(35)
		}
		var down, up [2]taps
		var dw, dh int
		resized := scale < 0.98
		if resized {
			dw, dh = max(1, int(float64(sw)*scale)), max(1, int(float64(sh)*scale))
			down = [2]taps{areaTaps(sw, dw), areaTaps(sh, dh)}
			up = [2]taps{bilinearTaps(dw, sw, float64(dw)/float64(sw)), bilinearTaps(dh, sh, float64(dh)/float64(sh))}
			mid := newTensor(3, dh, dw)
			for c := range 3 {
				copy(mid.plane(c), resize(x.plane(c), sw, sh, down[0], down[1], dw, dh))
			}
			if jpegQ > 0 {
				mid = jpegRoundTrip(mid, jpegQ)
			}
			xa = newTensor(3, sh, sw)
			for c := range 3 {
				copy(xa.plane(c), resize(mid.plane(c), dw, dh, up[0], up[1], sw, sh))
			}
		} else if jpegQ > 0 {
			xa = jpegRoundTrip(xa, jpegQ)
		}

		// A recogniser finds the landmarks again on the uploaded photo, a
		// little off from these: train through small alignment errors.
		jit := jitterAligner(lm, sw, sh, rng)
		emb := net.forward(jit.crop(xa), &tape)
		var gEmb []float32
		cos, gEmb = cosineGrad(emb, orig)
		g := jit.grad(net.backward(&tape, gEmb))
		if resized {
			for c := range 3 {
				mid := resizeGrad(g.plane(c), dw, dh, up[0], up[1], sw, sh)
				copy(g.plane(c), resizeGrad(mid, sw, sh, down[0], down[1], dw, dh))
			}
		}
		if p.Visibility > 0 {
			_, gv := ssimLoss(x, base)
			for i, v := range gv.d {
				g.d[i] += float32(p.Visibility) * v
			}
		}
		if p.CoarseVisibility > 0 {
			_, gv := ssimLoss(half.shrink(x), half.base)
			for c := range 3 {
				gc := resizeGrad(gv.plane(c), sw, sh, half.tx, half.ty, half.w, half.h)
				for i, v := range gc {
					g.d[c*n+i] += float32(p.CoarseVisibility) * v
				}
			}
		}

		bc1 := 1 - math.Pow(0.9, float64(step+1))
		bc2 := 1 - math.Pow(0.999, float64(step+1))
		for i := range param {
			d := th[i] * budget[i]
			var gd float32
			for c := range 3 {
				if v := base.d[c*n+i] + d; v >= 0 && v <= 1 {
					gd += g.d[c*n+i]
				}
			}
			gp := gd * budget[i] * (1 - th[i]*th[i])
			m1[i] = 0.9*m1[i] + 0.1*gp
			m2[i] = 0.999*m2[i] + 0.001*gp*gp
			mh, vh := float64(m1[i])/bc1, float64(m2[i])/bc2
			param[i] -= float32(cloakRate * mh / (math.Sqrt(vh) + 1e-8))
		}
		if progress != nil {
			progress(step+1, p.Steps)
		}
	}

	d := make([]float32, n)
	for i, v := range param {
		d[i] = float32(math.Tanh(float64(v))) * budget[i]
	}
	if sw != rw || sh != rh {
		d = resize(d, sw, sh, bicubicTaps(sw, rw), bicubicTaps(sh, rh), rw, rh)
		// Bicubic overshoots; the budget is a promise.
		b := float32(p.Budget)
		for i, v := range d {
			d[i] = min(max(v, -b), b)
		}
	}
	return cloakDelta{rect: rect, d: d, cos: cos}, nil
}

// halver shrinks w x h work images to half size by area averaging, and
// holds the shrunk original.
type halver struct {
	w, h   int
	tx, ty taps
	base   tensor
}

func newHalver(w, h int, base tensor) halver {
	hv := halver{w: max(1, w/2), h: max(1, h/2)}
	hv.tx, hv.ty = areaTaps(w, hv.w), areaTaps(h, hv.h)
	hv.base = hv.shrinkFrom(base, w, h)
	return hv
}

func (hv halver) shrinkFrom(x tensor, w, h int) tensor {
	out := newTensor(3, hv.h, hv.w)
	for c := range 3 {
		copy(out.plane(c), resize(x.plane(c), w, h, hv.tx, hv.ty, hv.w, hv.h))
	}
	return out
}

func (hv halver) shrink(x tensor) tensor { return hv.shrinkFrom(x, x.w, x.h) }

// jitterAligner is an aligner for landmarks moved by a random similarity
// about their centre: up to 3% of the eye distance in shift, 4% in scale,
// and 4 degrees in rotation, plus up to 1.5% independent noise per point.
func jitterAligner(lm [5][2]float64, w, h int, rng *rand.Rand) aligner {
	var cx, cy float64
	for _, p := range lm {
		cx += p[0] / 5
		cy += p[1] / 5
	}
	eye := math.Hypot(lm[1][0]-lm[0][0], lm[1][1]-lm[0][1])
	u := func(a float64) float64 { return (2*rng.Float64() - 1) * a }
	s := 1 + u(0.04)
	sin, cos := math.Sincos(u(4 * math.Pi / 180))
	tx, ty := u(0.03)*eye, u(0.03)*eye
	var out [5][2]float64
	for i, p := range lm {
		dx, dy := p[0]-cx, p[1]-cy
		out[i] = [2]float64{
			cx + s*(cos*dx-sin*dy) + tx + u(0.015)*eye,
			cy + s*(sin*dx+cos*dy) + ty + u(0.015)*eye,
		}
	}
	return newAligner(out, w, h)
}

// faceEllipse is a soft face-shaped mask over a w x h region: an ellipse
// around box (x, y, w, h), tilted with the eyes, feathered by a Gaussian.
// ellipseAxes are the face oval's half-axes as shares of the box width and
// height; ellipseFeather sets its soft edge, as a share of the box width.
var (
	ellipseAxes    = [2]float64{0.55, 0.72}
	ellipseFeather = 0.25
)

func faceEllipse(w, h int, box [4]float64, lm [5][2]float64) []float32 {
	cx := math.Trunc(box[0] + box[2]/2)
	cy := math.Trunc(box[1] + box[3]/2 + 0.05*box[3])
	ax, ay := math.Trunc(box[2]*ellipseAxes[0]), math.Trunc(box[3]*ellipseAxes[1])
	angle := math.Atan2(lm[1][1]-lm[0][1], lm[1][0]-lm[0][0])
	sin, cos := math.Sincos(angle)
	mask := make([]float32, w*h)
	for y := range h {
		for x := range w {
			dx, dy := float64(x)-cx, float64(y)-cy
			u, v := (dx*cos+dy*sin)/ax, (-dx*sin+dy*cos)/ay
			if u*u+v*v <= 1 {
				mask[y*w+x] = 1
			}
		}
	}
	k := max(1, int(ellipseFeather*box[2])) | 1
	return gaussBlur(mask, w, h, gaussKernel(2*k+1, float64(k)/2), false)
}

// detailMap is local brightness detail: the standard deviation of luminance
// under a Gaussian of sigma 2, divided by its 90th percentile, clamped to
// [floor, 1]. Textured areas hide change; smooth skin shows it.
func detailMap(img *image.RGBA, floor float64) []float32 {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	lum, sq := make([]float32, w*h), make([]float32, w*h)
	for y := range h {
		row := img.Pix[y*img.Stride:]
		for x := range w {
			r, g, b := float64(row[4*x]), float64(row[4*x+1]), float64(row[4*x+2])
			v := float32(math.Round(0.299*r+0.587*g+0.114*b)) / 255
			lum[y*w+x], sq[y*w+x] = v, v*v
		}
	}
	k := gaussKernel(17, 2)
	mu, m2 := gaussBlur(lum, w, h, k, false), gaussBlur(sq, w, h, k, false)
	sd := make([]float32, w*h)
	for i := range sd {
		sd[i] = float32(math.Sqrt(max(float64(m2[i]-mu[i]*mu[i]), 0)))
	}
	p90 := percentile(sd, 90) + 1e-6
	for i, v := range sd {
		sd[i] = min(max(v/p90, float32(floor)), 1)
	}
	return sd
}

// jpegRoundTrip encodes x (3 planes, 0 to 1) as a JPEG of quality q and
// decodes it again.
func jpegRoundTrip(x tensor, q int) tensor {
	w, h, n := x.w, x.h, x.w*x.h
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range n {
		for c := range 3 {
			img.Pix[4*i+c] = uint8(math.Round(float64(min(max(x.d[c*n+i], 0), 1)) * 255))
		}
		img.Pix[4*i+3] = 0xFF
	}
	var buf bytes.Buffer
	out := newTensor(3, h, w)
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
		return x
	}
	dec, err := jpeg.Decode(&buf)
	if err != nil {
		return x
	}
	yc, ok := dec.(*image.YCbCr)
	for y := range h {
		for xx := range w {
			var r, g, b uint8
			if ok {
				yi, ci := yc.YOffset(xx, y), yc.COffset(xx, y)
				r, g, b = color.YCbCrToRGB(yc.Y[yi], yc.Cb[ci], yc.Cr[ci])
			} else {
				r32, g32, b32, _ := dec.At(xx, y).RGBA()
				r, g, b = uint8(r32>>8), uint8(g32>>8), uint8(b32>>8)
			}
			i := y*w + xx
			out.d[i], out.d[n+i], out.d[2*n+i] = float32(r)/255, float32(g)/255, float32(b)/255
		}
	}
	return out
}

// unitVec returns v scaled to length 1.
func unitVec(v []float32) []float32 {
	var ss float64
	for _, e := range v {
		ss += float64(e) * float64(e)
	}
	n := float32(math.Sqrt(ss))
	out := make([]float32, len(v))
	for i, e := range v {
		out[i] = e / n
	}
	return out
}

// applyCloak adds the brightness change to every colour channel of img,
// which has the snapshot's pixel type, clamping to the valid range.
func applyCloak(img image.Image, c cloakDelta) {
	pix, stride, bpp := raster(img)
	premul := false
	switch img.(type) {
	case *image.RGBA, *image.RGBA64:
		premul = true
	}
	w := c.rect.Dx()
	for y := c.rect.Min.Y; y < c.rect.Max.Y; y++ {
		row := pix[y*stride:]
		for x := c.rect.Min.X; x < c.rect.Max.X; x++ {
			d := float64(c.d[(y-c.rect.Min.Y)*w+x-c.rect.Min.X])
			i := x * bpp
			if bpp == 4 {
				top := 255.0
				if premul {
					top = float64(row[i+3])
				}
				for ch := range 3 {
					row[i+ch] = uint8(min(max(math.Round(float64(row[i+ch])+d*top), 0), top))
				}
				continue
			}
			top := 65535.0
			if premul {
				top = float64(uint16(row[i+6])<<8 | uint16(row[i+7]))
			}
			for ch := range 3 {
				j := i + 2*ch
				v := float64(uint16(row[j])<<8 | uint16(row[j+1]))
				u := uint16(min(max(math.Round(v+d*top), 0), top))
				row[j], row[j+1] = uint8(u>>8), uint8(u)
			}
		}
	}
}
