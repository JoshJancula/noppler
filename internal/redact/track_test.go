package redact

import "testing"

func box(x, y, s float64) TrackBox { return TrackBox{X: x, Y: y, Width: s, Height: s, Score: 0.9} }

func TestTrackerFollowsAndBridges(t *testing.T) {
	p := TrackParams{MaxGap: 5, Lead: 2, MatchIoU: 0.2}
	tr := NewTracker(p)
	// One face moving right 4 px a frame, lost on frames 4-6.
	for f := range 12 {
		if f >= 4 && f <= 6 {
			tr.Add(nil)
			continue
		}
		tr.Add([]TrackBox{box(100+4*float64(f), 100, 50)})
	}
	got := tr.Finish(12)
	if len(got) != 1 {
		t.Fatalf("%d tracks, want 1", len(got))
	}
	tk := got[0]
	if tk.Start != 0 || tk.End() != 11 {
		t.Errorf("track covers %d-%d, want 0-11", tk.Start, tk.End())
	}
	for f := 4; f <= 6; f++ {
		b := tk.Boxes[f-tk.Start]
		if b.Source != Bridged || b.X != 100+4*float64(f) {
			t.Errorf("frame %d: %+v, want a bridged box at x=%v", f, b, 100+4*float64(f))
		}
	}
	if tk.Detections() != 9 {
		t.Errorf("%d detections, want 9", tk.Detections())
	}
}

func TestTrackerLeadAndSplit(t *testing.T) {
	p := TrackParams{MaxGap: 2, Lead: 3, MatchIoU: 0.2}
	tr := NewTracker(p)
	for f := range 20 {
		switch {
		case f >= 5 && f <= 7:
			tr.Add([]TrackBox{box(10, 10, 40)})
		case f >= 14 && f <= 15:
			// Same place after a gap longer than MaxGap: a new track.
			tr.Add([]TrackBox{box(10, 10, 40)})
		default:
			tr.Add(nil)
		}
	}
	got := tr.Finish(20)
	if len(got) != 2 {
		t.Fatalf("%d tracks, want 2", len(got))
	}
	if got[0].Start != 2 || got[0].End() != 10 {
		t.Errorf("first track %d-%d, want 2-10 (held 3 frames either side)", got[0].Start, got[0].End())
	}
	if got[0].Boxes[0].Source != Extended || got[0].Boxes[len(got[0].Boxes)-1].Source != Extended {
		t.Error("held frames must be marked Extended")
	}
	if got[1].Start != 11 || got[1].End() != 18 {
		t.Errorf("second track %d-%d, want 11-18", got[1].Start, got[1].End())
	}
}

func TestTrackerClampsLeadToVideo(t *testing.T) {
	tr := NewTracker(TrackParams{MaxGap: 2, Lead: 5, MatchIoU: 0.2})
	tr.Add([]TrackBox{box(0, 0, 30)})
	tr.Add([]TrackBox{box(0, 0, 30)})
	got := tr.Finish(3)
	if got[0].Start != 0 || got[0].End() != 2 {
		t.Errorf("track %d-%d, want 0-2 inside a 3-frame video", got[0].Start, got[0].End())
	}
}

func TestTrackerKeepsFacesApart(t *testing.T) {
	tr := NewTracker(TrackParams{MaxGap: 3, Lead: 0, MatchIoU: 0.2})
	// Two faces side by side, one moving towards the other but never overlapping.
	for f := range 10 {
		tr.Add([]TrackBox{box(400-10*float64(f), 100, 60), box(100, 100, 60)})
	}
	got := tr.Finish(10)
	if len(got) != 2 {
		t.Fatalf("%d tracks, want 2", len(got))
	}
	for _, tk := range got {
		if tk.Detections() != 10 {
			t.Errorf("track at x=%v has %d detections, want 10", tk.Boxes[0].X, tk.Detections())
		}
		first, last := tk.Boxes[0], tk.Boxes[len(tk.Boxes)-1]
		if first.X == 100 && last.X != 100 || first.X == 400 && last.X != 310 {
			t.Errorf("track swapped faces: %v -> %v", first.X, last.X)
		}
	}
}

func TestTrackerFastSmallFace(t *testing.T) {
	tr := NewTracker(TrackParams{MaxGap: 3, Lead: 0, MatchIoU: 0.2})
	// A 20 px face moving 15 px a frame: consecutive boxes barely overlap.
	for f := range 8 {
		tr.Add([]TrackBox{box(15*float64(f), 50, 20)})
	}
	if got := tr.Finish(8); len(got) != 1 {
		t.Fatalf("%d tracks, want 1", len(got))
	}
}

func TestCoverBoxAndMotion(t *testing.T) {
	tk := Track{Start: 10, Boxes: []TrackBox{box(0, 0, 100), box(10, 0, 100), box(20, 0, 100)}}
	dx, dy := tk.Motion(11)
	if dx != 10 || dy != 0 {
		t.Errorf("motion %v,%v, want 10,0", dx, dy)
	}
	c := CoverBox(tk.Boxes[1], 0.3, dx, dy)
	if c.X != 10-30-10 || c.Width != 100+2*40 || c.Y != -30 || c.Height != 160 {
		t.Errorf("cover box %+v", c)
	}
	if dx, dy := tk.Motion(5); dx != 0 || dy != 0 {
		t.Error("motion outside the track must be zero")
	}
}

func TestDefaultTrackParams(t *testing.T) {
	p := DefaultTrackParams(30)
	if p.MaxGap != 30 || p.Lead != 6 {
		t.Errorf("%+v", p)
	}
	if p := DefaultTrackParams(1); p.MaxGap < 1 || p.Lead < 1 {
		t.Errorf("low fps %+v", p)
	}
}
