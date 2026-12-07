package redact

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

// noiseFrame is a frame of pseudo-random samples, so a blur shows.
func noiseFrame(ff FrameFormat) []byte {
	buf := make([]byte, ff.Size())
	seed := uint32(1)
	if ff.Depth > 8 {
		for i := 0; i+1 < len(buf); i += 2 {
			seed = seed*1664525 + 1013904223
			binary.LittleEndian.PutUint16(buf[i:], uint16(seed>>22))
		}
		return buf
	}
	for i := range buf {
		seed = seed*1664525 + 1013904223
		buf[i] = byte(seed >> 24)
	}
	return buf
}

func TestHideInFrameBox(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ff         FrameFormat
		black, mid int
	}{
		{"8-bit limited", FrameFormat{Width: 64, Height: 48, Depth: 8}, 16, 128},
		{"8-bit full", FrameFormat{Width: 64, Height: 48, Depth: 8, FullRange: true}, 0, 128},
		{"10-bit", FrameFormat{Width: 64, Height: 48, Depth: 10}, 64, 512},
		{"odd size", FrameFormat{Width: 65, Height: 47, Depth: 8}, 16, 128},
	} {
		buf := noiseFrame(tc.ff)
		before := append([]byte(nil), buf...)
		HideInFrame(buf, tc.ff, TrackBox{X: 9.5, Y: 7.2, Width: 20, Height: 15}, StyleBox)
		p := yuvPlanes(buf, tc.ff)
		cw := (tc.ff.Width + 1) / 2
		// Grown to even: 8..30 by 6..24.
		for y := 6; y < 24; y++ {
			for x := 8; x < 30; x++ {
				if v := p.y.get(y*tc.ff.Width + x); int(v) != tc.black {
					t.Fatalf("%s: luma %v at %d,%d, want %d", tc.name, v, x, y, tc.black)
				}
			}
		}
		for y := 3; y < 12; y++ {
			for x := 4; x < 15; x++ {
				if u, v := p.u.get(y*cw+x), p.v.get(y*cw+x); int(u) != tc.mid || int(v) != tc.mid {
					t.Fatalf("%s: chroma %v,%v at %d,%d", tc.name, u, v, x, y)
				}
			}
		}
		b := yuvPlanes(before, tc.ff)
		if p.y.get(5*tc.ff.Width+5) != b.y.get(5*tc.ff.Width+5) || p.y.get(30*tc.ff.Width+40) != b.y.get(30*tc.ff.Width+40) {
			t.Errorf("%s: pixels outside the box changed", tc.name)
		}
	}
}

func TestHideInFrameBlur(t *testing.T) {
	for _, depth := range []int{8, 10} {
		ff := FrameFormat{Width: 320, Height: 240, Depth: depth}
		buf := noiseFrame(ff)
		before := append([]byte(nil), buf...)
		box := TrackBox{X: 100, Y: 60, Width: 120, Height: 120}
		HideInFrame(buf, ff, box, StyleBlur)
		p, b := yuvPlanes(buf, ff), yuvPlanes(before, ff)
		spread := func(pl plane) float64 {
			var sum, sq float64
			n := 0
			for y := 100; y < 140; y++ {
				for x := 140; x < 180; x++ {
					v := float64(pl.get(y*ff.Width + x))
					sum += v
					sq += v * v
					n++
				}
			}
			m := sum / float64(n)
			return math.Sqrt(sq/float64(n) - m*m)
		}
		if after, orig := spread(p.y), spread(b.y); after > orig/20 {
			t.Errorf("%d-bit: centre spread %.1f, was %.1f: not blurred", depth, after, orig)
		}
		// Box corners are outside the oval; outside the box nothing changes.
		for _, xy := range [][2]int{{100, 60}, {219, 179}, {50, 50}, {250, 200}} {
			i := xy[1]*ff.Width + xy[0]
			if p.y.get(i) != b.y.get(i) {
				t.Errorf("%d-bit: pixel %v changed", depth, xy)
			}
		}
	}
}

func TestFaceCoverBoxAt(t *testing.T) {
	tk := &Track{Start: 10, Boxes: []TrackBox{{X: 100, Y: 100, Width: 50, Height: 50}, {X: 100, Y: 100, Width: 50, Height: 50}}}
	c := FaceCover{Track: tk, Start: 5, End: 20, Style: StyleBox}
	if _, ok := c.BoxAt(4); ok {
		t.Error("covered before Start")
	}
	b, ok := c.BoxAt(5)
	if !ok || b.X != 85 || b.Width != 80 {
		t.Errorf("held first box %+v %v, want padded 85/80", b, ok)
	}
	if _, ok := c.BoxAt(20); !ok {
		t.Error("not held to End")
	}
	added := FaceCover{Keys: []Key{{0, TrackBox{X: 0, Y: 0, Width: 20, Height: 20}}, {10, TrackBox{X: 100, Y: 50, Width: 40, Height: 20}}}, Start: 0, End: 30}
	if b, _ := added.BoxAt(5); b.X != 50 || b.Y != 25 || b.Width != 30 {
		t.Errorf("interpolated %+v", b)
	}
	if b, _ := added.BoxAt(25); b.X != 100 {
		t.Errorf("held last key %+v", b)
	}
}

type sinkCount struct {
	n   int
	err error
}

func (s *sinkCount) Write([]byte) error { s.n++; return s.err }

func TestRenderVideo(t *testing.T) {
	ff := FrameFormat{Width: 32, Height: 32, Depth: 8}
	src := &frameList{}
	for range 5 {
		src.frames = append(src.frames, noiseFrame(ff))
	}
	sink := &sinkCount{}
	var done []int
	cover := FaceCover{Keys: []Key{{0, TrackBox{X: 0, Y: 0, Width: 16, Height: 16}}}, Start: 2, End: 3}
	n, err := RenderVideo(context.Background(), src, sink, ff, []FaceCover{cover}, func(f int) { done = append(done, f) })
	if err != nil || n != 5 || sink.n != 5 || len(done) != 5 || done[4] != 5 {
		t.Fatalf("n %d sink %d progress %v err %v", n, sink.n, done, err)
	}

	boom := errors.New("encoder gone")
	if _, err := RenderVideo(context.Background(), &frameList{frames: src.frames}, &sinkCount{err: boom}, ff, nil, nil); !errors.Is(err, boom) {
		t.Errorf("sink error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RenderVideo(ctx, &frameList{frames: src.frames}, &sinkCount{}, ff, nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
