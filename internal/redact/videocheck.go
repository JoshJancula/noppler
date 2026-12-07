package redact

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"slices"
)

// VideoCheckSamples is how many frames of each hidden face the recognition
// check scores, spread over the time it is on screen.
const VideoCheckSamples = 5

// CoverCheck is how one hidden face held up in the saved video, on the
// frames sampled.
type CoverCheck struct {
	// Frames counts the frames checked: those where the face was located in
	// the original. 0 when it never was (nothing to compare).
	Frames int
	// Found counts the frames where the face detector found the face in the
	// saved copy after a simulated upload.
	Found int
	// Matches counts the frames where the recognition model took the hidden
	// face for the original one.
	Matches int
	// Similarity is the highest cosine similarity over the frames.
	Similarity float32
	// Thumbnail is a small JPEG of the face in the original; nil when none
	// was made.
	Thumbnail  []byte
	thumbScore float32
}

// VisibleFace is a face the detector finds in the saved video where no
// cover hides it: missed by the scan, turned off in the review, or not
// covered for part of the time it is on screen.
type VisibleFace struct {
	// Start and End are the first and last frames it was found uncovered;
	// Frame is where it was clearest.
	Start, End, Frame int
	Box               TrackBox
	// Likely is VideoDetect.Likely over the uncovered frames: false for a
	// find as unsure as the scan's possible faces.
	Likely    bool
	Thumbnail []byte
}

// VideoCheck is the recognition check of a saved video.
type VideoCheck struct {
	// Covers has one entry per cover, in order.
	Covers  []CoverCheck
	Visible []VisibleFace
	// Frames is how many frames of the saved video were read.
	Frames int
}

// checkSample is one hidden face to score on one frame. face is nil for a
// face the user added: it is located in the original first.
type checkSample struct {
	cover int
	face  *Face
}

// CheckVideo checks a saved video against its original. orig and saved are
// read together, frame by frame, and must have the same frame count;
// saved may be a pixel smaller where the encoder needed even sizes. Each
// cover is scored on up to VideoCheckSamples frames as a recognition system
// would see a shared copy (Effectiveness), and the saved video is searched
// for faces again so any still in view are reported. progress, when set,
// gets the number of frames read.
func CheckVideo(ctx context.Context, orig, saved FrameSource, off, sff FrameFormat, covers []FaceCover, fps float64, progress func(int)) (VideoCheck, error) {
	if sff.Width > off.Width || sff.Height > off.Height {
		return VideoCheck{}, fmt.Errorf("redact: saved video %dx%d is larger than the original %dx%d", sff.Width, sff.Height, off.Width, off.Height)
	}
	out := VideoCheck{Covers: make([]CoverCheck, len(covers))}
	samples := checkSamples(covers, VideoCheckSamples)
	tee := &checkTee{saved: saved, orig: orig, obuf: make([]byte, off.Size())}
	tee.at = func(n int, sbuf, obuf []byte) error {
		todo := samples[n]
		if len(todo) == 0 {
			return nil
		}
		return scoreFrame(obuf, sbuf, off, sff, todo, covers, n, out.Covers)
	}
	tracks, frames, err := DetectVideo(ctx, tee, sff, DefaultVideoDetect, DefaultTrackParams(fps), progress)
	if err != nil {
		return VideoCheck{}, err
	}
	out.Frames = frames
	out.Visible = uncovered(tracks, covers, DefaultVideoDetect, fps)
	return out, nil
}

// checkSamples picks, for each cover, the frames to score it on: for a
// found face, its clearest detection in each of n equal stretches of its
// time; for an added face, n frames evenly spread.
func checkSamples(covers []FaceCover, n int) map[int][]checkSample {
	out := map[int][]checkSample{}
	for i, c := range covers {
		if c.Track == nil {
			span := c.End - c.Start + 1
			seen := map[int]bool{}
			for k := range n {
				f := c.Start + (2*k+1)*span/(2*n)
				if !seen[f] {
					seen[f] = true
					out[f] = append(out[f], checkSample{cover: i})
				}
			}
			continue
		}
		t := c.Track
		var frames []int
		for f := max(c.Start, t.Start); f <= min(c.End, t.End()); f++ {
			if b := t.Boxes[f-t.Start]; b.Source == Detected {
				frames = append(frames, f)
			}
		}
		for k := range n {
			part := frames[k*len(frames)/n : (k+1)*len(frames)/n]
			if len(part) == 0 {
				continue
			}
			f := slices.MaxFunc(part, func(a, b int) int { return cmp.Compare(t.Boxes[a-t.Start].Score, t.Boxes[b-t.Start].Score) })
			b := t.Boxes[f-t.Start]
			out[f] = append(out[f], checkSample{cover: i, face: &Face{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height, Landmarks: b.Landmarks, Score: b.Score}})
		}
	}
	return out
}

// scoreFrame scores the samples on frame n and adds them to checks.
func scoreFrame(obuf, sbuf []byte, off, sff FrameFormat, todo []checkSample, covers []FaceCover, n int, checks []CoverCheck) error {
	oimg := frameRGBA(obuf, off, max(off.Width, off.Height))
	if sff.Width != off.Width || sff.Height != off.Height {
		oimg = working(oimg.SubImage(image.Rect(0, 0, sff.Width, sff.Height))).(*image.RGBA)
	}
	original := &Snapshot{img: oimg}
	simg := frameRGBA(sbuf, sff, max(sff.Width, sff.Height))
	var faces []Face
	var idx []int
	for _, s := range todo {
		if s.face != nil {
			faces, idx = append(faces, *s.face), append(idx, s.cover)
			continue
		}
		b, ok := covers[s.cover].BoxAt(n)
		if !ok {
			continue
		}
		if f, ok := original.FaceIn(Rect{X: int(b.X), Y: int(b.Y), Width: int(b.Width), Height: int(b.Height)}); ok {
			faces, idx = append(faces, f), append(idx, s.cover)
		}
	}
	if len(faces) == 0 {
		return nil
	}
	eff, err := original.Effectiveness(simg, faces)
	if err != nil {
		return err
	}
	for k, e := range eff {
		c := &checks[idx[k]]
		c.Frames++
		if e.Found {
			c.Found++
		}
		if e.Match {
			c.Matches++
		}
		c.Similarity = max(c.Similarity, e.Similarity)
		if f := faces[k]; c.Thumbnail == nil || f.Score > c.thumbScore {
			if th, err := original.Thumbnail(Rect{X: int(f.X), Y: int(f.Y), Width: int(f.Width), Height: int(f.Height)}, 64); err == nil {
				c.Thumbnail, c.thumbScore = th, f.Score
			}
		}
	}
	return nil
}

// uncovered is each track of the saved video on the frames where no cover
// holds its centre, kept when the detector found it there at least once.
func uncovered(tracks []Track, covers []FaceCover, d VideoDetect, fps float64) []VisibleFace {
	var out []VisibleFace
	for _, t := range tracks {
		var open Track
		first, last, best := -1, -1, -1
		for i, b := range t.Boxes {
			f := t.Start + i
			if b.Source != Detected || coveredAt(covers, f, b) {
				continue
			}
			if first < 0 {
				first = f
			}
			last = f
			if best < 0 || b.Score > t.Boxes[best-t.Start].Score {
				best = f
			}
			open.Boxes = append(open.Boxes, b)
		}
		if first < 0 || t.Boxes[best-t.Start].Score < d.MinScore {
			continue
		}
		out = append(out, VisibleFace{Start: first, End: last, Frame: best, Box: t.Boxes[best-t.Start], Likely: d.Likely(open, fps)})
	}
	slices.SortStableFunc(out, func(a, b VisibleFace) int { return cmp.Compare(a.Start, b.Start) })
	return out
}

func coveredAt(covers []FaceCover, f int, b TrackBox) bool {
	cx, cy := b.X+b.Width/2, b.Y+b.Height/2
	for _, c := range covers {
		if r, ok := c.BoxAt(f); ok && cx >= r.X && cx < r.X+r.Width && cy >= r.Y && cy < r.Y+r.Height {
			return true
		}
	}
	return false
}

// VisibleThumbnails reads the saved video again and fills in each visible
// face's thumbnail from the frame where it was clearest.
func VisibleThumbnails(ctx context.Context, saved FrameSource, ff FrameFormat, visible []VisibleFace) error {
	want := map[int][]int{}
	for i, v := range visible {
		want[v.Frame] = append(want[v.Frame], i)
	}
	buf := make([]byte, ff.Size())
	for f := 0; len(want) > 0; f++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := saved.Next(buf); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		idx, ok := want[f]
		if !ok {
			continue
		}
		delete(want, f)
		snap := &Snapshot{img: frameRGBA(buf, ff, max(ff.Width, ff.Height))}
		for _, i := range idx {
			b := visible[i].Box
			if th, err := snap.Thumbnail(Rect{X: int(b.X), Y: int(b.Y), Width: int(b.Width), Height: int(b.Height)}, 64); err == nil {
				visible[i].Thumbnail = th
			}
		}
	}
	return nil
}

// checkTee reads the saved video for DetectVideo and the original beside
// it, handing each pair of frames to at before the saved one is searched.
type checkTee struct {
	saved, orig FrameSource
	obuf        []byte
	n           int
	at          func(n int, sbuf, obuf []byte) error
}

func (t *checkTee) Next(buf []byte) error {
	if err := t.saved.Next(buf); err != nil {
		return err
	}
	if err := t.orig.Next(t.obuf); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("redact: the original ended at frame %d, before the saved video", t.n)
		}
		return err
	}
	err := t.at(t.n, buf, t.obuf)
	t.n++
	return err
}
