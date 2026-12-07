package redact

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
)

// PeopleParams tunes how tracks of one person are grouped.
type PeopleParams struct {
	// Samples is how many of a track's clearest frames make its fingerprint.
	Samples int
	// Match is the least cosine similarity between two fingerprints for the
	// tracks to be one person. Stricter than SFaceMatch: grouping two people
	// would let one Remove uncover both.
	Match float64
	// Overlap is how many frames two tracks of one person may share; tracks
	// are held a little past their detections, so a re-found face can touch
	// its last track.
	Overlap int
}

// DefaultPeople is the grouping the review uses.
var DefaultPeople = PeopleParams{Samples: 5, Match: 0.5, Overlap: 12}

// Fingerprints reads the video again and returns, for each track, the mean
// SFace embedding of its clearest detected frames (unit length), or nil when
// it has none clear enough (below minScore).
// progress, when set, gets the number of frames read.
func Fingerprints(ctx context.Context, src FrameSource, ff FrameFormat, tracks []Track, p PeopleParams, minScore float32, progress func(int)) ([][]float32, error) {
	net, err := loadSFace()
	if err != nil {
		return nil, err
	}
	want := map[int][]int{}
	for i, tk := range tracks {
		var frames []int
		for j, b := range tk.Boxes {
			if b.Source == Detected && b.Score >= minScore {
				frames = append(frames, tk.Start+j)
			}
		}
		slices.SortStableFunc(frames, func(a, b int) int {
			return cmp.Compare(tk.Boxes[b-tk.Start].Score, tk.Boxes[a-tk.Start].Score)
		})
		for _, f := range frames[:min(p.Samples, len(frames))] {
			want[f] = append(want[f], i)
		}
	}
	sums := make([][]float32, len(tracks))
	buf := make([]byte, ff.Size())
	for f := 0; len(want) > 0; f++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := src.Next(buf); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		if progress != nil && f%30 == 0 {
			progress(f)
		}
		idx, ok := want[f]
		if !ok {
			continue
		}
		delete(want, f)
		img := frameRGBA(buf, ff, max(ff.Width, ff.Height))
		for _, i := range idx {
			e := unitVec(net.forward(alignedCrop(img, tracks[i].Boxes[f-tracks[i].Start].Landmarks)))
			if sums[i] == nil {
				sums[i] = make([]float32, len(e))
			}
			for k := range e {
				sums[i][k] += e[k]
			}
		}
	}
	for i, s := range sums {
		if s != nil {
			sums[i] = unitVec(s)
		}
	}
	return sums, nil
}

// GroupPeople gives each track a person number from 0, in track order: tracks
// whose fingerprints match and that are never on screen together are one
// person. Tracks that may not join others (join false, or no fingerprint)
// are a person each. Groups merge best match first, a group's similarity to
// another being its weakest pair, so one look-alike frame cannot chain two
// people together.
func GroupPeople(tracks []Track, prints [][]float32, join []bool, p PeopleParams) []int {
	groups := make([][]int, len(tracks))
	for i := range tracks {
		groups[i] = []int{i}
	}
	apart := func(a, b []int) bool {
		for _, i := range a {
			for _, j := range b {
				lo := max(tracks[i].Start, tracks[j].Start)
				hi := min(tracks[i].End(), tracks[j].End())
				if hi-lo+1 > p.Overlap {
					return false
				}
			}
		}
		return true
	}
	weakest := func(a, b []int) float64 {
		w := 2.0
		for _, i := range a {
			for _, j := range b {
				w = min(w, cosine(prints[i], prints[j]))
			}
		}
		return w
	}
	ok := func(i int) bool { return join[i] && prints[i] != nil }
	for {
		bi, bj, best := -1, -1, p.Match
		for i := range groups {
			if groups[i] == nil || !ok(groups[i][0]) {
				continue
			}
			for j := i + 1; j < len(groups); j++ {
				if groups[j] == nil || !ok(groups[j][0]) || !apart(groups[i], groups[j]) {
					continue
				}
				if s := weakest(groups[i], groups[j]); s >= best {
					bi, bj, best = i, j, s
				}
			}
		}
		if bi < 0 {
			break
		}
		groups[bi] = append(groups[bi], groups[bj]...)
		groups[bj] = nil
	}
	person := make([]int, len(tracks))
	n := 0
	for _, g := range groups {
		if g == nil {
			continue
		}
		for _, i := range g {
			person[i] = n
		}
		n++
	}
	return person
}
