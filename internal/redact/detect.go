package redact

import (
	"cmp"
	"image"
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

// scored is a face box and its landmarks in detector-input pixels.
type scored struct {
	x, y, w, h float64
	score      float32
	lm         [5][2]float64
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
	return bgrInput(s.scaled(maxEdge))
}

// bgrInput is small as the detector's input: BGR, zero-padded on the right
// and bottom to multiples of 32.
func bgrInput(small *image.RGBA) (in tensor, iw, ih int) {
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
// exponential, and landmarks are offset from the cell, all in units of the
// level's stride.
func (n *yunetNet) decode(o yunetOut, minScore float32) []scored {
	var out []scored
	for l, stride := range yunetStrides {
		cls, obj, box, kps := o.cls[l], o.obj[l], o.bbox[l], o.kps[l]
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
			f := scored{x: cx - bw/2, y: cy - bh/2, w: bw, h: bh, score: score}
			for k := range f.lm {
				f.lm[k][0] = (float64(c) + float64(kps.d[2*k*cells+idx])) * s
				f.lm[k][1] = (float64(r) + float64(kps.d[(2*k+1)*cells+idx])) * s
			}
			out = append(out, f)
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

// Face is a detected face in photo pixels: its box, without the padding
// suggestions add, and five landmarks (right eye, left eye, nose tip, right
// and left mouth corners, from the viewer's left).
type Face struct {
	X, Y, Width, Height float64
	Landmarks           [5][2]float64
	Score               float32
}

// faceEdge is the longest edge FaceIn runs the detector at.
const faceEdge = 640

// FaceIn finds the face inside r: the highest-scoring face whose centre lies
// in r. It searches r grown by its own size on each side, so the detector
// sees the face in context, and then, for small faces that only show up at
// the scale suggestions use, the whole photo. It reports false when there is
// none.
func (s *Snapshot) FaceIn(r Rect) (face Face, ok bool) {
	defer func() {
		if recover() != nil {
			face, ok = Face{}, false
		}
	}()
	net, err := loadYuNet()
	if err != nil {
		return Face{}, false
	}
	gx, gy := r.Width, r.Height
	area := image.Rect(r.X-gx, r.Y-gy, r.X+r.Width+gx, r.Y+r.Height+gy).Intersect(s.img.Bounds())
	if area.Empty() {
		return Face{}, false
	}
	if f, ok := s.faceIn(net, area, faceEdge, r); ok {
		return f, true
	}
	return s.faceIn(net, s.img.Bounds(), DefaultDetect.MaxEdge, r)
}

// faceIn runs the detector on area scaled to at most maxEdge and returns the
// best face centred in r, in photo pixels.
func (s *Snapshot) faceIn(net *yunetNet, area image.Rectangle, maxEdge int, r Rect) (Face, bool) {
	in, iw, ih := bgrInput(s.scaledRect(area, maxEdge))
	fx, fy := float64(area.Dx())/float64(iw), float64(area.Dy())/float64(ih)
	var best *scored
	for _, f := range net.decode(net.forward(in), 0.5) {
		cx := float64(area.Min.X) + (f.x+f.w/2)*fx
		cy := float64(area.Min.Y) + (f.y+f.h/2)*fy
		inside := cx >= float64(r.X) && cx < float64(r.X+r.Width) && cy >= float64(r.Y) && cy < float64(r.Y+r.Height)
		if inside && (best == nil || f.score > best.score) {
			best = &f
		}
	}
	if best == nil {
		return Face{}, false
	}
	face := Face{
		X: float64(area.Min.X) + best.x*fx, Y: float64(area.Min.Y) + best.y*fy,
		Width: best.w * fx, Height: best.h * fy, Score: best.score,
	}
	for k, p := range best.lm {
		face.Landmarks[k] = [2]float64{float64(area.Min.X) + p[0]*fx, float64(area.Min.Y) + p[1]*fy}
	}
	return face, true
}

// CheckDetect finds faces for the recognition check, stricter than the
// editor's suggestions: a stray suggestion costs a click to delete, but a
// stray row in the check reads as a face that may still be recognised. On
// the private fixtures real faces (profiles and blurred background faces
// included) scored 0.757 and up; a pair of feet scored 0.709.
var CheckDetect = DetectParams{MaxEdge: DefaultDetect.MaxEdge, MinScore: 0.75, NMS: DefaultDetect.NMS, Pad: DefaultDetect.Pad}

// Faces finds every face in the photo with its landmarks: the suggestions
// at p, each refined by FaceIn. A suggestion FaceIn cannot confirm is left
// out, and two suggestions refined to the same face give one.
func (s *Snapshot) Faces(p DetectParams) []Face {
	boxes, _ := suggestBoxes(s, p)
	var out []Face
	for _, b := range boxes {
		f, ok := findFace(s, b)
		if !ok || f.Score < p.MinScore {
			continue
		}
		if !slices.ContainsFunc(out, func(g Face) bool { return faceIoU(f, g) > p.NMS }) {
			out = append(out, f)
		}
	}
	return out
}

// suggestBoxes is Suggest, replaceable in tests.
var suggestBoxes = (*Snapshot).Suggest

func faceIoU(a, b Face) float64 {
	w := min(a.X+a.Width, b.X+b.Width) - max(a.X, b.X)
	h := min(a.Y+a.Height, b.Y+b.Height) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	in := w * h
	return in / (a.Width*a.Height + b.Width*b.Height - in)
}
