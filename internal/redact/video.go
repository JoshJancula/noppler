package redact

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"math"
	"runtime"
	"sync"
)

// FrameFormat describes decoded video frames: planar YUV 4:2:0, one byte per
// sample at 8 bits, two little-endian at 10, upright.
type FrameFormat struct {
	Width, Height int
	Depth         int // 8 or 10
	FullRange     bool
	// Matrix is the YUV to RGB matrix: "bt709", "bt2020nc", or anything else
	// for BT.601.
	Matrix string
}

// Size is the bytes in one frame.
func (f FrameFormat) Size() int {
	cw, ch := (f.Width+1)/2, (f.Height+1)/2
	n := f.Width*f.Height + 2*cw*ch
	if f.Depth > 8 {
		n *= 2
	}
	return n
}

// FrameSource gives decoded frames in order; Next returns io.EOF after the
// last.
type FrameSource interface {
	Next(buf []byte) error
}

// VideoDetect tunes face detection on video frames.
type VideoDetect struct {
	// MaxEdge is the longest edge every frame is searched at.
	MaxEdge int
	// FullEdge and FullEvery: every FullEvery frames the frame is also
	// searched at FullEdge, for faces too small to find at MaxEdge. 0 turns
	// it off.
	FullEdge, FullEvery int
	// MinScore: a track is kept only if the detector scores the face at
	// least this much on some frame.
	MinScore float32
	// LinkScore: weaker detections, down to this score, extend a track that
	// is confirmed elsewhere. A face turning, entering at the edge or blurred
	// by motion scores low for a few frames; these keep it covered.
	LinkScore float32
	// SureScore: one detection this strong makes a track Likely.
	SureScore float32
	// LikelySeconds: this long in all at MinScore or more makes a track
	// Likely.
	LikelySeconds float64
	NMS           float64
}

// DefaultVideoDetect searches every frame at 960 pixels (62 ms for 1080p on
// an M1 Max, against 238 at full size) and every 15th at 1920 for small
// faces. Frames from video are softer than photos, so the score floor is a
// little lower.
var DefaultVideoDetect = VideoDetect{MaxEdge: 960, FullEdge: 1920, FullEvery: 15, MinScore: 0.6, LinkScore: 0.35, NMS: 0.3,
	SureScore: 0.8, LikelySeconds: 0.2}

// Likely reports whether a track is probably a real face: the detector was
// sure of it once, or confident of it for LikelySeconds in all. Patterns,
// hands and elbows the detector mistakes for a face score above MinScore
// on a frame or two; a face it can see scores there on most frames.
func (d VideoDetect) Likely(t Track, fps float64) bool {
	need := max(2, int(math.Round(d.LikelySeconds*fps)))
	n := 0
	for _, b := range t.Boxes {
		if b.Score >= d.SureScore {
			return true
		}
		if b.Score >= d.MinScore {
			n++
		}
	}
	return n >= need
}

// DetectVideo finds the faces on every frame of src and links them into
// tracks. progress, when set, is called with the number of frames done.
// It returns the tracks and the number of frames read.
func DetectVideo(ctx context.Context, src FrameSource, ff FrameFormat, d VideoDetect, tp TrackParams, progress func(frames int)) ([]Track, int, error) {
	net, err := loadYuNet()
	if err != nil {
		return nil, 0, err
	}
	type job struct {
		n   int
		buf []byte
	}
	type result struct {
		n     int
		faces []TrackBox
	}
	workers := max(1, min(3, runtime.GOMAXPROCS(0)/4))
	free := make(chan []byte, workers+1)
	for range workers + 1 {
		free <- make([]byte, ff.Size())
	}
	jobs := make(chan job)
	results := make(chan result, workers)
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var readErr error
	go func() {
		defer close(jobs)
		for n := 0; ; n++ {
			var buf []byte
			select {
			case buf = <-free:
			case <-ctx.Done():
				return
			}
			if err := src.Next(buf); err != nil {
				if !errors.Is(err, io.EOF) {
					readErr = err
					cancel()
				}
				return
			}
			select {
			case jobs <- job{n, buf}:
			case <-ctx.Done():
				return
			}
		}
	}()
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for j := range jobs {
				faces := detectFrame(net, j.buf, ff, d, j.n)
				free <- j.buf
				select {
				case results <- result{j.n, faces}:
				case <-ctx.Done():
				}
			}
		})
	}
	go func() { wg.Wait(); close(results) }()

	tr := NewTracker(tp)
	pending := map[int][]TrackBox{}
	next := 0
	for r := range results {
		pending[r.n] = r.faces
		for {
			faces, ok := pending[next]
			if !ok {
				break
			}
			delete(pending, next)
			tr.Add(faces)
			next++
			if progress != nil {
				progress(next)
			}
		}
	}
	// readErr is set before jobs closes, which happens before results closes.
	if readErr != nil {
		return nil, next, readErr
	}
	if err := parent.Err(); err != nil {
		return nil, next, err
	}
	var tracks []Track
	for _, tk := range tr.Finish(next) {
		if tk.MaxScore() >= d.MinScore {
			tracks = append(tracks, tk)
		}
	}
	return tracks, next, nil
}

// detectFrame finds the faces on frame n, in frame pixels.
func detectFrame(net *yunetNet, buf []byte, ff FrameFormat, d VideoDetect, n int) []TrackBox {
	floor := min(d.MinScore, cmp.Or(d.LinkScore, d.MinScore))
	faces := detectAt(net, buf, ff, d.MaxEdge, floor)
	if d.FullEvery > 0 && n%d.FullEvery == 0 && max(ff.Width, ff.Height) > d.MaxEdge {
		faces = append(faces, detectAt(net, buf, ff, d.FullEdge, floor)...)
	}
	return nmsBoxes(faces, d.NMS)
}

func detectAt(net *yunetNet, buf []byte, ff FrameFormat, maxEdge int, minScore float32) []TrackBox {
	small := frameRGBA(buf, ff, maxEdge)
	in, iw, ih := bgrInput(small)
	fx, fy := float64(ff.Width)/float64(iw), float64(ff.Height)/float64(ih)
	var out []TrackBox
	for _, f := range net.decode(net.forward(in), minScore) {
		b := TrackBox{X: f.x * fx, Y: f.y * fy, Width: f.w * fx, Height: f.h * fy, Score: f.score}
		for k, p := range f.lm {
			b.Landmarks[k] = [2]float64{p[0] * fx, p[1] * fy}
		}
		out = append(out, b)
	}
	return out
}

func nmsBoxes(faces []TrackBox, iou float64) []TrackBox {
	s := make([]scored, len(faces))
	for i, f := range faces {
		s[i] = scored{x: f.X, y: f.Y, w: f.Width, h: f.Height, score: f.Score, lm: f.Landmarks}
	}
	keep := nms(s, iou)
	out := make([]TrackBox, len(keep))
	for i, k := range keep {
		out[i] = TrackBox{X: k.x, Y: k.y, Width: k.w, Height: k.h, Score: k.score, Landmarks: k.lm}
	}
	return out
}

// frameRGBA converts a frame to RGB, scaled down to at most maxEdge pixels on
// its longest edge: first by averaging whole blocks of pixels while
// converting, then by area for the rest.
func frameRGBA(buf []byte, ff FrameFormat, maxEdge int) *image.RGBA {
	k := max(1, max(ff.Width, ff.Height)/maxEdge)
	w, h := ff.Width/k, ff.Height/k
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bps := 1
	if ff.Depth > 8 {
		bps = 2
	}
	cw, ch := (ff.Width+1)/2, (ff.Height+1)/2
	yPlane := buf[:ff.Width*ff.Height*bps]
	uPlane := buf[len(yPlane) : len(yPlane)+cw*ch*bps]
	vPlane := buf[len(yPlane)+cw*ch*bps:]
	sample := func(p []byte, i int) float64 {
		if bps == 2 {
			return float64(binary.LittleEndian.Uint16(p[2*i:])) / 4
		}
		return float64(p[i])
	}
	kr, kb := 0.299, 0.114
	switch ff.Matrix {
	case "bt709":
		kr, kb = 0.2126, 0.0722
	case "bt2020nc", "bt2020c":
		kr, kb = 0.2627, 0.0593
	}
	yOff, yScale, cScale := 16.0, 255.0/219, 255.0/224
	if ff.FullRange {
		yOff, yScale, cScale = 0, 1, 1
	}
	kg := 1 - kr - kb
	inv := 1 / float64(k*k)
	for oy := range h {
		row := img.Pix[oy*img.Stride:]
		for ox := range w {
			var ys, us, vs float64
			for dy := range k {
				sy := oy*k + dy
				for dx := range k {
					sx := ox*k + dx
					ys += sample(yPlane, sy*ff.Width+sx)
					ci := (sy/2)*cw + sx/2
					us += sample(uPlane, ci)
					vs += sample(vPlane, ci)
				}
			}
			yv := (ys*inv - yOff) * yScale
			cb := (us*inv - 128) * cScale
			cr := (vs*inv - 128) * cScale
			r := yv + 2*(1-kr)*cr
			b := yv + 2*(1-kb)*cb
			g := (yv - kr*r - kb*b) / kg
			row[4*ox] = clamp8(r)
			row[4*ox+1] = clamp8(g)
			row[4*ox+2] = clamp8(b)
			row[4*ox+3] = 255
		}
	}
	if max(w, h) <= maxEdge {
		return img
	}
	return (&Snapshot{img: img}).scaled(maxEdge)
}

func clamp8(v float64) uint8 {
	switch {
	case v <= 0:
		return 0
	case v >= 255:
		return 255
	}
	return uint8(v + 0.5)
}
