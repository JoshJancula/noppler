package redact

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

// solidFrame is a frame of one YUV colour.
func solidFrame(ff FrameFormat, y, u, v int) []byte {
	buf := make([]byte, ff.Size())
	cw, ch := (ff.Width+1)/2, (ff.Height+1)/2
	bps := 1
	if ff.Depth > 8 {
		bps = 2
	}
	put := func(i, val int) {
		if bps == 2 {
			binary.LittleEndian.PutUint16(buf[2*i:], uint16(val))
		} else {
			buf[i] = byte(val)
		}
	}
	n := ff.Width * ff.Height
	for i := range n {
		put(i, y)
	}
	for i := range cw * ch {
		put(n+i, u)
		put(n+cw*ch+i, v)
	}
	return buf
}

func TestFrameRGBA(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ff      FrameFormat
		y, u, v int
		want    [3]uint8
	}{
		{"black limited", FrameFormat{Width: 64, Height: 48, Depth: 8}, 16, 128, 128, [3]uint8{0, 0, 0}},
		{"white limited", FrameFormat{Width: 64, Height: 48, Depth: 8}, 235, 128, 128, [3]uint8{255, 255, 255}},
		{"white full range", FrameFormat{Width: 64, Height: 48, Depth: 8, FullRange: true}, 255, 128, 128, [3]uint8{255, 255, 255}},
		{"10-bit grey", FrameFormat{Width: 64, Height: 48, Depth: 10}, 4 * 126, 512, 512, [3]uint8{128, 128, 128}},
		// BT.709 red: Y 63, Cb 102, Cr 240.
		{"bt709 red", FrameFormat{Width: 64, Height: 48, Depth: 8, Matrix: "bt709"}, 63, 102, 240, [3]uint8{255, 0, 0}},
		{"odd size", FrameFormat{Width: 65, Height: 47, Depth: 8}, 235, 128, 128, [3]uint8{255, 255, 255}},
	} {
		img := frameRGBA(solidFrame(tc.ff, tc.y, tc.u, tc.v), tc.ff, 1000)
		if img.Rect.Dx() != tc.ff.Width || img.Rect.Dy() != tc.ff.Height {
			t.Errorf("%s: size %v", tc.name, img.Rect)
		}
		p := img.Pix[img.PixOffset(tc.ff.Width/2, tc.ff.Height/2):]
		for c := range 3 {
			if d := int(p[c]) - int(tc.want[c]); d > 2 || d < -2 {
				t.Errorf("%s: rgb %v, want %v", tc.name, p[:3], tc.want)
				break
			}
		}
	}
	// Scaled: 1920x1080 to at most 960.
	ff := FrameFormat{Width: 1920, Height: 1080, Depth: 8}
	if img := frameRGBA(solidFrame(ff, 128, 128, 128), ff, 960); img.Rect.Dx() != 960 || img.Rect.Dy() != 540 {
		t.Errorf("scaled to %v, want 960x540", img.Rect)
	}
	ff = FrameFormat{Width: 1280, Height: 720, Depth: 8}
	if img := frameRGBA(solidFrame(ff, 128, 128, 128), ff, 960); img.Rect.Dx() != 960 {
		t.Errorf("scaled to %v, want 960 wide", img.Rect)
	}
}

type frameList struct {
	frames [][]byte
	n      int
	err    error
}

func (f *frameList) Next(buf []byte) error {
	if f.n == len(f.frames) {
		if f.err != nil {
			return f.err
		}
		return io.EOF
	}
	copy(buf, f.frames[f.n])
	f.n++
	return nil
}

func TestDetectVideoPlumbing(t *testing.T) {
	ff := FrameFormat{Width: 96, Height: 64, Depth: 8}
	src := &frameList{}
	for range 25 {
		src.frames = append(src.frames, solidFrame(ff, 100, 128, 128))
	}
	var seen []int
	tracks, n, err := DetectVideo(context.Background(), src, ff, DefaultVideoDetect, DefaultTrackParams(25), func(f int) { seen = append(seen, f) })
	if err != nil || n != 25 || len(tracks) != 0 {
		t.Fatalf("tracks %d frames %d err %v, want 0 25 nil", len(tracks), n, err)
	}
	for i, f := range seen {
		if f != i+1 {
			t.Fatalf("progress %v, want 1..25 in order", seen)
		}
	}

	boom := errors.New("decoder failed")
	if _, _, err := DetectVideo(context.Background(), &frameList{frames: src.frames[:3], err: boom}, ff, DefaultVideoDetect, DefaultTrackParams(25), nil); !errors.Is(err, boom) {
		t.Errorf("read error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := DetectVideo(ctx, &frameList{frames: src.frames}, ff, DefaultVideoDetect, DefaultTrackParams(25), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestVideoDetectLikely(t *testing.T) {
	d := DefaultVideoDetect
	track := func(scores ...float32) Track {
		var tk Track
		for _, s := range scores {
			tk.Boxes = append(tk.Boxes, TrackBox{Width: 10, Height: 10, Score: s})
		}
		return tk
	}
	for _, c := range []struct {
		name string
		t    Track
		want bool
	}{
		{"sure once", track(0.4, 0.85, 0.4), true},
		{"confident for a fifth of a second", track(0.65, 0.65, 0.65, 0.65, 0.65, 0.65), true},
		{"confident on a few frames only", track(0.7, 0.45, 0.76, 0.5, 0.65, 0.4, 0.4), false},
		{"weak throughout", track(0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5), false},
	} {
		if got := d.Likely(c.t, 30); got != c.want {
			t.Errorf("%s: Likely = %v, want %v", c.name, got, c.want)
		}
	}
}
