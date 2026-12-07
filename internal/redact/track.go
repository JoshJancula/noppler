package redact

import (
	"cmp"
	"math"
	"slices"
)

// BoxSource says why a track has a box on a frame.
type BoxSource uint8

const (
	// Detected: the detector found the face on this frame.
	Detected BoxSource = iota
	// Bridged: the face was lost for a short gap between two detections; the
	// box is interpolated between them.
	Bridged
	// Extended: before the first or after the last detection, the box is
	// held so a face entering or leaving is still covered.
	Extended
)

// TrackBox is a track's box on one frame, in frame pixels, with no padding.
type TrackBox struct {
	X, Y, Width, Height float64
	Score               float32 // detector score; 0 unless Detected
	Source              BoxSource
	// Landmarks are the detector's five face points in frame pixels, as in
	// Face; set only when Detected.
	Landmarks [5][2]float64
}

// Track is one face followed through a video. Boxes holds one box per frame
// from Start to Start+len(Boxes)-1.
type Track struct {
	Start int
	Boxes []TrackBox
}

// End is the last frame the track covers.
func (t Track) End() int { return t.Start + len(t.Boxes) - 1 }

// Detections counts the frames where the detector found the face.
func (t Track) Detections() int {
	n := 0
	for _, b := range t.Boxes {
		if b.Source == Detected {
			n++
		}
	}
	return n
}

// MaxScore is the detector's best score for the face over the track.
func (t Track) MaxScore() float32 {
	var m float32
	for _, b := range t.Boxes {
		m = max(m, b.Score)
	}
	return m
}

// TrackParams tunes how detections become tracks. A missed frame shows the
// face, so the defaults err towards covering too much.
type TrackParams struct {
	// MaxGap is the most frames a face may be lost for and still be the same
	// track; the gap is bridged.
	MaxGap int
	// Lead is how many frames a track is held before its first detection and
	// after its last.
	Lead int
	// MatchIoU is the least overlap between a track's predicted box and a
	// detection for them to be the same face.
	MatchIoU float64
}

// DefaultTrackParams are the values for a video at fps frames a second: gaps
// of up to a second (a head turning away) are bridged and tracks are held a fifth of a second
// either side.
func DefaultTrackParams(fps float64) TrackParams {
	return TrackParams{
		MaxGap:   max(1, int(math.Round(fps))),
		Lead:     max(1, int(math.Round(fps/5))),
		MatchIoU: 0.2,
	}
}

// Tracker links each frame's detections into tracks. Add frames in order,
// then call Finish.
type Tracker struct {
	p      TrackParams
	frame  int
	active []*building
	done   []*building
}

type building struct {
	start int
	boxes []TrackBox // detected boxes at their frames; zero boxes for gaps
	last  int        // frame of the last detection
	vx    float64    // centre velocity in pixels per frame, from the last two detections
	vy    float64
}

// NewTracker starts linking with p.
func NewTracker(p TrackParams) *Tracker { return &Tracker{p: p} }

// Add takes the faces detected on the next frame.
func (t *Tracker) Add(faces []TrackBox) {
	f := t.frame
	t.frame++

	type pair struct {
		tr  int
		det int
		iou float64
	}
	var pairs []pair
	for i, b := range t.active {
		pred := b.predict(f)
		for j, d := range faces {
			if iou := boxIoU(pred, d); iou >= t.p.MatchIoU || centreClose(pred, d) {
				pairs = append(pairs, pair{i, j, iou})
			}
		}
	}
	slices.SortStableFunc(pairs, func(a, b pair) int { return cmp.Compare(b.iou, a.iou) })
	usedTr := make([]bool, len(t.active))
	usedDet := make([]bool, len(faces))
	for _, p := range pairs {
		if usedTr[p.tr] || usedDet[p.det] {
			continue
		}
		usedTr[p.tr], usedDet[p.det] = true, true
		t.active[p.tr].add(f, faces[p.det])
	}
	for j, d := range faces {
		if !usedDet[j] {
			b := &building{start: f, last: f}
			d.Source = Detected
			b.boxes = []TrackBox{d}
			t.active = append(t.active, b)
		}
	}
	keep := t.active[:0]
	for _, b := range t.active {
		if f-b.last > t.p.MaxGap {
			t.done = append(t.done, b)
		} else {
			keep = append(keep, b)
		}
	}
	t.active = keep
}

// Finish closes every track and returns them, ordered by first frame. frames
// is the number of frames in the video, so held boxes stop at its end.
func (t *Tracker) Finish(frames int) []Track {
	all := append(t.done, t.active...)
	t.active, t.done = nil, nil
	out := make([]Track, 0, len(all))
	for _, b := range all {
		out = append(out, b.finish(t.p.Lead, frames))
	}
	slices.SortStableFunc(out, func(a, b Track) int { return cmp.Compare(a.Start, b.Start) })
	return out
}

func (b *building) predict(f int) TrackBox {
	d := b.boxes[b.last-b.start]
	n := float64(f - b.last)
	d.X += b.vx * n
	d.Y += b.vy * n
	return d
}

func (b *building) add(f int, d TrackBox) {
	prev := b.boxes[b.last-b.start]
	n := float64(f - b.last)
	b.vx = (d.X + d.Width/2 - prev.X - prev.Width/2) / n
	b.vy = (d.Y + d.Height/2 - prev.Y - prev.Height/2) / n
	for range f - b.last - 1 {
		b.boxes = append(b.boxes, TrackBox{})
	}
	d.Source = Detected
	b.boxes = append(b.boxes, d)
	b.last = f
}

// finish trims the gap after the last detection, bridges gaps between
// detections, and holds the first and last box lead frames either side.
func (b *building) finish(lead, frames int) Track {
	boxes := b.boxes[:b.last-b.start+1]
	for i := 0; i < len(boxes); i++ {
		if boxes[i].Source == Detected && boxes[i].Width > 0 {
			continue
		}
		j := i
		for boxes[j].Width == 0 {
			j++
		}
		a, z := boxes[i-1], boxes[j]
		for k := i; k < j; k++ {
			t := float64(k-i+1) / float64(j-i+1)
			boxes[k] = TrackBox{
				X: a.X + (z.X-a.X)*t, Y: a.Y + (z.Y-a.Y)*t,
				Width: a.Width + (z.Width-a.Width)*t, Height: a.Height + (z.Height-a.Height)*t,
				Source: Bridged,
			}
		}
		i = j
	}
	before := min(lead, b.start)
	after := max(0, min(lead, frames-1-b.last))
	out := make([]TrackBox, 0, before+len(boxes)+after)
	first, last := boxes[0], boxes[len(boxes)-1]
	first.Score, first.Source = 0, Extended
	last.Score, last.Source = 0, Extended
	for range before {
		out = append(out, first)
	}
	out = append(out, boxes...)
	for range after {
		out = append(out, last)
	}
	return Track{Start: b.start - before, Boxes: out}
}

func boxIoU(a, b TrackBox) float64 {
	w := min(a.X+a.Width, b.X+b.Width) - max(a.X, b.X)
	h := min(a.Y+a.Height, b.Y+b.Height) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	in := w * h
	return in / (a.Width*a.Height + b.Width*b.Height - in)
}

// centreClose: the centres are within the larger box's size, so a small
// face moving fast still matches its track when the boxes barely overlap
// (before a track has a velocity, its prediction does not move).
func centreClose(a, b TrackBox) bool {
	dx := a.X + a.Width/2 - b.X - b.Width/2
	dy := a.Y + a.Height/2 - b.Y - b.Height/2
	size := max(a.Width, a.Height, b.Width, b.Height)
	return math.Hypot(dx, dy) < size && min(a.Width, b.Width)/max(a.Width, b.Width) > 0.5
}

// CoverBox is the box to redact for b on its frame: padded by pad of its
// size on every side, and grown along the track's motion so a fast face
// stays covered between frames. motion is how far the centre moves per
// frame, in pixels.
func CoverBox(b TrackBox, pad, motionX, motionY float64) TrackBox {
	px := pad*b.Width + math.Abs(motionX)
	py := pad*b.Height + math.Abs(motionY)
	return TrackBox{X: b.X - px, Y: b.Y - py, Width: b.Width + 2*px, Height: b.Height + 2*py, Score: b.Score, Source: b.Source}
}

// Motion is how far track t's centre moves per frame around frame f.
func (t Track) Motion(f int) (dx, dy float64) {
	i := f - t.Start
	if i < 0 || i >= len(t.Boxes) || len(t.Boxes) < 2 {
		return 0, 0
	}
	a, b := max(0, i-1), min(len(t.Boxes)-1, i+1)
	if a == b {
		return 0, 0
	}
	p, q := t.Boxes[a], t.Boxes[b]
	n := float64(b - a)
	return (q.X + q.Width/2 - p.X - p.Width/2) / n, (q.Y + q.Height/2 - p.Y - p.Height/2) / n
}
