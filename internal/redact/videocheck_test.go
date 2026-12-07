package redact

import (
	"slices"
	"testing"
)

func TestCheckSamples(t *testing.T) {
	tk := &Track{Start: 10}
	for i := range 20 {
		b := TrackBox{X: 1, Y: 1, Width: 10, Height: 10, Score: float32(i%4) / 4, Source: Detected}
		if i%5 == 4 {
			b.Source, b.Score = Bridged, 0
		}
		tk.Boxes = append(tk.Boxes, b)
	}
	covers := []FaceCover{
		{Track: tk, Start: 10, End: 29},
		{Keys: []Key{{Frame: 0, Box: TrackBox{Width: 10, Height: 10}}}, Start: 0, End: 9},
		{Track: tk, Start: 25, End: 26}, // trimmed to two frames: at most two samples
	}
	got := checkSamples(covers, 5)
	per := map[int][]int{}
	for f, ss := range got {
		for _, s := range ss {
			per[s.cover] = append(per[s.cover], f)
			if s.cover != 1 && (s.face == nil || tk.Boxes[f-tk.Start].Source != Detected) {
				t.Errorf("cover %d frame %d: sample is not a detection with its face", s.cover, f)
			}
		}
	}
	for c := range per {
		slices.Sort(per[c])
	}
	if len(per[0]) != 5 || per[0][0] < 10 || per[0][4] > 29 {
		t.Errorf("found face sampled at %v, want 5 frames in 10-29", per[0])
	}
	if !slices.Equal(per[1], []int{1, 3, 5, 7, 9}) {
		t.Errorf("added face sampled at %v", per[1])
	}
	if len(per[2]) != 2 || per[2][0] < 25 || per[2][1] > 26 {
		t.Errorf("trimmed face sampled at %v", per[2])
	}
}

func TestUncovered(t *testing.T) {
	face := func(x float64, score float32) TrackBox {
		return TrackBox{X: x, Y: 0, Width: 10, Height: 10, Score: score, Source: Detected}
	}
	track := func(start int, boxes ...TrackBox) Track { return Track{Start: start, Boxes: boxes} }
	var long []TrackBox
	for range 10 {
		long = append(long, face(0, 0.9))
	}
	cover := FaceCover{Keys: []Key{{Frame: 0, Box: TrackBox{X: -5, Y: -5, Width: 30, Height: 30}}}, Start: 0, End: 4}
	got := uncovered([]Track{
		track(0, long...),                                   // covered for frames 0-4 only
		track(0, face(100, 0.65), face(100, 0.4)),           // never covered, unsure
		track(20, face(0, 0.5), face(0, 0.5), face(0, 0.5)), // below MinScore throughout
	}, []FaceCover{cover}, DefaultVideoDetect, 30)
	if len(got) != 2 {
		t.Fatalf("got %d visible faces, want 2: %+v", len(got), got)
	}
	if got[0].Start != 0 || got[0].End != 1 || got[0].Likely {
		t.Errorf("unsure face: %+v", got[0])
	}
	if got[1].Start != 5 || got[1].End != 9 || !got[1].Likely {
		t.Errorf("face left uncovered after its cover ended: %+v", got[1])
	}
}
