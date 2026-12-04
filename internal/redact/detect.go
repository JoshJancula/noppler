package redact

import (
	"cmp"
	"math"
	"slices"
)

// Status says whether detection ran, so the UI can tell an empty result from
// a detector failure.
type Status string

const (
	StatusSuggestions Status = "suggestions"
	StatusNone        Status = "none"
	StatusUnavailable Status = "unavailable"
)

// DetectParams tunes face suggestions. When in doubt, suggest: a spare box
// costs one click to delete; a missed face is the harm.
type DetectParams struct {
	// MaxEdge is the longest edge of the copy detection runs on. Photos are
	// never upscaled.
	MaxEdge int
	// MinScore keeps faces scoring at least this much (0 to 1).
	MinScore float32
	// NMS drops a face overlapping a higher-scoring one by more than this
	// intersection over union.
	NMS float64
	// Pad grows each side of a box by this fraction of the box's size.
	Pad float64
}

// DefaultDetect holds the values chosen on the Phase 1 photos: every real
// face there scored at least 0.7.
var DefaultDetect = DetectParams{
	MaxEdge:  1920,
	MinScore: 0.7,
	NMS:      0.3,
	Pad:      0.3,
}

// scored is a face box in detector-input pixels.
type scored struct {
	x, y, w, h float64
	score      float32
}

// Suggest returns boxes over likely faces, sorted top to bottom, left to
// right. It returns at most MaxMasks boxes, keeping the highest scores.
func (s *Snapshot) Suggest(p DetectParams) (boxes []Rect, st Status) {
	defer func() {
		if r := recover(); r != nil {
			boxes, st = nil, StatusUnavailable
		}
	}()
	net, err := loadYuNet()
	if err != nil {
		return nil, StatusUnavailable
	}
	in, iw, ih := s.detectorInput(p.MaxEdge)
	faces := nms(net.decode(net.forward(in), p.MinScore), p.NMS)
	if len(faces) > MaxMasks {
		faces = faces[:MaxMasks]
	}

	w, h := s.Width(), s.Height()
	fx, fy := float64(w)/float64(iw), float64(h)/float64(ih)
	for _, f := range faces {
		px, py := p.Pad*f.w, p.Pad*f.h
		x0 := max(0, int(math.Floor((f.x-px)*fx)))
		y0 := max(0, int(math.Floor((f.y-py)*fy)))
		x1 := min(w, int(math.Ceil((f.x+f.w+px)*fx)))
		y1 := min(h, int(math.Ceil((f.y+f.h+py)*fy)))
		if x1 > x0 && y1 > y0 {
			boxes = append(boxes, Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0})
		}
	}
	if len(boxes) == 0 {
		return nil, StatusNone
	}
	slices.SortFunc(boxes, func(a, b Rect) int { return cmp.Or(a.Y-b.Y, a.X-b.X) })
	return boxes, StatusSuggestions
}

// detectorInput is a BGR copy scaled down to at most maxEdge pixels on its
// longest edge, zero-padded on the right and bottom to multiples of 32. It
// also returns the scaled size before padding.
func (s *Snapshot) detectorInput(maxEdge int) (in tensor, iw, ih int) {
	small := s.scaled(maxEdge)
	iw, ih = small.Rect.Dx(), small.Rect.Dy()
	pw, ph := (iw+31)/32*32, (ih+31)/32*32
	in = newTensor(3, ph, pw)
	for c, o := range [3]int{2, 1, 0} { // B, G, R
		dst := in.plane(c)
		for y := range ih {
			row := small.Pix[y*small.Stride:]
			for x := range iw {
				dst[y*pw+x] = float32(row[4*x+o])
			}
		}
	}
	return in, iw, ih
}

// decode turns head outputs into boxes scoring at least minScore, as
// OpenCV's FaceDetectorYN does: the score is the geometric mean of class and
// objectness, the box centre is offset from its grid cell, and the size is
// exponential, all in units of the level's stride.
func (n *yunetNet) decode(o yunetOut, minScore float32) []scored {
	var out []scored
	for l, stride := range yunetStrides {
		cls, obj, box := o.cls[l], o.obj[l], o.bbox[l]
		cells := cls.h * cls.w
		s := float64(stride)
		for idx := range cells {
			score := float32(math.Sqrt(float64(clamp01(cls.d[idx]) * clamp01(obj.d[idx]))))
			if score < minScore {
				continue
			}
			r, c := idx/cls.w, idx%cls.w
			cx := (float64(c) + float64(box.d[idx])) * s
			cy := (float64(r) + float64(box.d[cells+idx])) * s
			bw := math.Exp(float64(box.d[2*cells+idx])) * s
			bh := math.Exp(float64(box.d[3*cells+idx])) * s
			out = append(out, scored{cx - bw/2, cy - bh/2, bw, bh, score})
		}
	}
	return out
}

func clamp01(v float32) float32 { return min(max(v, 0), 1) }

// nms keeps the highest-scoring box of each overlapping group, best first.
func nms(faces []scored, iou float64) []scored {
	slices.SortStableFunc(faces, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	var keep []scored
	for _, f := range faces {
		if !slices.ContainsFunc(keep, func(k scored) bool { return overlap(f, k) > iou }) {
			keep = append(keep, f)
		}
	}
	return keep
}

func overlap(a, b scored) float64 {
	iw := min(a.x+a.w, b.x+b.w) - max(a.x, b.x)
	ih := min(a.y+a.h, b.y+b.h) - max(a.y, b.y)
	if iw <= 0 || ih <= 0 {
		return 0
	}
	inter := iw * ih
	return inter / (a.w*a.h + b.w*b.h - inter)
}
