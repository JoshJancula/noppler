package redact

import (
	"slices"
	"testing"
)

func TestGroupPeople(t *testing.T) {
	span := func(start, frames int) Track { return Track{Start: start, Boxes: make([]TrackBox, frames)} }
	a, a2, b := []float32{1, 0, 0}, []float32{0.9, 0.436, 0}, []float32{0, 1, 0}
	p := PeopleParams{Match: 0.5, Overlap: 2}
	for _, c := range []struct {
		name   string
		tracks []Track
		prints [][]float32
		join   []bool
		want   []int
	}{
		{"same face at different times is one person",
			[]Track{span(0, 10), span(20, 10), span(40, 10)}, [][]float32{a, b, a2}, []bool{true, true, true}, []int{0, 1, 0}},
		{"same face on screen together is two people",
			[]Track{span(0, 10), span(5, 10)}, [][]float32{a, a}, []bool{true, true}, []int{0, 1}},
		{"tracks touching by the held frames still join",
			[]Track{span(0, 10), span(8, 10)}, [][]float32{a, a}, []bool{true, true}, []int{0, 0}},
		{"unsure or unread tracks stay alone",
			[]Track{span(0, 5), span(10, 5), span(20, 5)}, [][]float32{a, a, nil}, []bool{true, false, true}, []int{0, 1, 2}},
		{"a look-alike cannot chain two people",
			// x and z are each close to y but not to each other; y joins one.
			[]Track{span(0, 5), span(10, 5), span(20, 5)},
			[][]float32{{1, 0, 0}, {0.8, 0.6, 0}, {0.28, 0.96, 0}}, []bool{true, true, true}, nil},
	} {
		got := GroupPeople(c.tracks, c.prints, c.join, p)
		if c.want == nil {
			if got[0] == got[2] {
				t.Errorf("%s: %v groups the two ends", c.name, got)
			}
			continue
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
