package redact

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// Key is a box the user placed on one frame of a face they added.
type Key struct {
	Frame int
	Box   TrackBox
}

// FaceCover is one face to hide in a video: a found Track, or Keys the user
// placed (filled in between), over frames Start to End. Beyond a found
// track's own frames its nearest box is held.
type FaceCover struct {
	Track      *Track
	Keys       []Key // sorted by frame; used when Track is nil
	Start, End int
	Style      Style // StyleBox or StyleBlur
}

// BoxAt is the area c hides on frame f, in frame pixels: a found track's box
// padded and grown with its motion, or the user's box as placed.
func (c FaceCover) BoxAt(f int) (TrackBox, bool) {
	if f < c.Start || f > c.End {
		return TrackBox{}, false
	}
	if t := c.Track; t != nil {
		if len(t.Boxes) == 0 {
			return TrackBox{}, false
		}
		i := min(max(f-t.Start, 0), len(t.Boxes)-1)
		dx, dy := t.Motion(t.Start + i)
		return CoverBox(t.Boxes[i], DefaultDetect.Pad, dx, dy), true
	}
	return interpolateKeys(c.Keys, f)
}

func interpolateKeys(keys []Key, f int) (TrackBox, bool) {
	switch {
	case len(keys) == 0:
		return TrackBox{}, false
	case f <= keys[0].Frame:
		return keys[0].Box, true
	case f >= keys[len(keys)-1].Frame:
		return keys[len(keys)-1].Box, true
	}
	j := 1
	for keys[j].Frame <= f {
		j++
	}
	a, b := keys[j-1], keys[j]
	t := float64(f-a.Frame) / float64(b.Frame-a.Frame)
	mix := func(p, q float64) float64 { return math.Round(p + (q-p)*t) }
	return TrackBox{X: mix(a.Box.X, b.Box.X), Y: mix(a.Box.Y, b.Box.Y), Width: mix(a.Box.Width, b.Box.Width), Height: mix(a.Box.Height, b.Box.Height)}, true
}

// FrameSink takes rendered frames in order.
type FrameSink interface {
	Write(frame []byte) error
}

// RenderVideo reads every frame of src, hides each face in covers, and
// writes the frame to dst. progress, when set, gets the frames done. It
// returns the number of frames written.
func RenderVideo(ctx context.Context, src FrameSource, dst FrameSink, ff FrameFormat, covers []FaceCover, progress func(frames int)) (int, error) {
	buf := make([]byte, ff.Size())
	for n := 0; ; n++ {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if err := src.Next(buf); err != nil {
			if errors.Is(err, io.EOF) {
				return n, nil
			}
			return n, err
		}
		for _, c := range covers {
			if b, ok := c.BoxAt(n); ok {
				HideInFrame(buf, ff, b, c.Style)
			}
		}
		if err := dst.Write(buf); err != nil {
			return n, fmt.Errorf("encode frame %d: %w", n, err)
		}
		if progress != nil {
			progress(n + 1)
		}
	}
}

// HideInFrame covers box b of a decoded frame in place: black, or blurred
// in an oval at VideoBlur, soft at its edge. The box is
// grown to even pixels so chroma, which has half the resolution, is covered
// too.
func HideInFrame(buf []byte, ff FrameFormat, b TrackBox, style Style) {
	x0 := max(0, int(math.Floor(b.X))&^1)
	y0 := max(0, int(math.Floor(b.Y))&^1)
	x1 := min(ff.Width, (int(math.Ceil(b.X+b.Width))+1)&^1)
	y1 := min(ff.Height, (int(math.Ceil(b.Y+b.Height))+1)&^1)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	cw, ch := (ff.Width+1)/2, (ff.Height+1)/2
	p := yuvPlanes(buf, ff)
	if style != StyleBlur {
		black, mid := 16, 128
		if ff.FullRange {
			black = 0
		}
		if ff.Depth > 8 {
			black, mid = black*4, mid*4
		}
		p.y.fill(x0, y0, x1, y1, ff.Width, black)
		p.u.fill(x0/2, y0/2, (x1+1)/2, (y1+1)/2, cw, mid)
		p.v.fill(x0/2, y0/2, (x1+1)/2, (y1+1)/2, cw, mid)
		return
	}
	sigma := videoBlurSigma(x1-x0, y1-y0)
	p.y.blurOval(x0, y0, x1, y1, ff.Width, ff.Height, sigma)
	p.u.blurOval(x0/2, y0/2, (x1+1)/2, (y1+1)/2, cw, ch, sigma/2)
	p.v.blurOval(x0/2, y0/2, (x1+1)/2, (y1+1)/2, cw, ch, sigma/2)
}

// plane is one plane of a frame: 8-bit samples, or 16-bit little-endian
// when wide.
type plane struct {
	b    []byte
	wide bool
}

type planes struct{ y, u, v plane }

func yuvPlanes(buf []byte, ff FrameFormat) planes {
	bps := 1
	if ff.Depth > 8 {
		bps = 2
	}
	cw, ch := (ff.Width+1)/2, (ff.Height+1)/2
	ys := ff.Width * ff.Height * bps
	cs := cw * ch * bps
	wide := bps == 2
	return planes{plane{buf[:ys], wide}, plane{buf[ys : ys+cs], wide}, plane{buf[ys+cs : ys+2*cs], wide}}
}

func (p plane) get(i int) float32 {
	if p.wide {
		return float32(binary.LittleEndian.Uint16(p.b[2*i:]))
	}
	return float32(p.b[i])
}

func (p plane) set(i int, v float32) {
	if p.wide {
		binary.LittleEndian.PutUint16(p.b[2*i:], uint16(min(max(v+0.5, 0), 1023)))
		return
	}
	p.b[i] = uint8(min(max(v+0.5, 0), 255))
}

func (p plane) fill(x0, y0, x1, y1, stride, v int) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			p.set(y*stride+x, float32(v))
		}
	}
}

// blurOval blurs the oval inscribed in the rectangle with a Gaussian of
// sigma (three box blurs), reading pixels from the rectangle grown by the
// blur's reach so the edge blends with its surroundings, and blends the
// result in with a soft edge.
func (p plane) blurOval(x0, y0, x1, y1, w, h int, sigma float64) {
	if sigma < 0.5 {
		return
	}
	r := boxRadius(sigma)
	reach := 3 * r
	gx0, gy0 := max(0, x0-reach), max(0, y0-reach)
	gx1, gy1 := min(w, x1+reach), min(h, y1+reach)
	bw, bh := gx1-gx0, gy1-gy0
	img := make([]float32, bw*bh)
	for y := range bh {
		for x := range bw {
			img[y*bw+x] = p.get((gy0+y)*w + gx0 + x)
		}
	}
	tmp := make([]float32, max(bw, bh))
	for range 3 {
		for y := range bh {
			boxLine(img[y*bw:(y+1)*bw], 1, bw, r, tmp)
		}
		for x := range bw {
			boxLine(img[x:], bw, bh, r, tmp)
		}
	}
	cx, cy := float64(x0+x1)/2, float64(y0+y1)/2
	rx, ry := float64(x1-x0)/2, float64(y1-y0)/2
	// Feather the last 15% of the oval's radius.
	const soft = 0.15
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			dx, dy := (float64(x)+0.5-cx)/rx, (float64(y)+0.5-cy)/ry
			d := math.Sqrt(dx*dx + dy*dy)
			a := float32(min(1, max(0, (1-d)/soft)))
			if a == 0 {
				continue
			}
			i := y*w + x
			v := img[(y-gy0)*bw+x-gx0]
			p.set(i, a*v+(1-a)*p.get(i))
		}
	}
}

// boxRadius is the radius of three box blurs that together approximate a
// Gaussian of sigma.
func boxRadius(sigma float64) int {
	return max(1, int(math.Round((math.Sqrt(4*sigma*sigma+1)-1)/2)))
}

// boxLine averages each of n samples (step apart in s) with its r
// neighbours either side, clamping at the ends.
func boxLine(s []float32, step, n, r int, tmp []float32) {
	for i := range n {
		tmp[i] = s[i*step]
	}
	at := func(i int) float32 { return tmp[min(max(i, 0), n-1)] }
	var sum float32
	for i := -r; i <= r; i++ {
		sum += at(i)
	}
	inv := 1 / float32(2*r+1)
	for i := range n {
		s[i*step] = sum * inv
		sum += at(i+r+1) - at(i-r)
	}
}

// VideoBlur is the blur sigma in saved videos, as a fraction of the cover
// box's longer side. Stronger than photos' DefaultBlur, which is a fraction
// of the width: faces are taller than wide, and a video gives a recognition
// system many frames to try. At DefaultBlur x width the test model matched
// a blurred face on some frames of a private clip (best 0.40 against
// SFaceMatch 0.364); at this value no blurred face in the test clips was
// matched, and the detector found few faces under the blur at all.
const VideoBlur = 0.32

func videoBlurSigma(w, h int) float64 { return VideoBlur * float64(max(w, h)) }
