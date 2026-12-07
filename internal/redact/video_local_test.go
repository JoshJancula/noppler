package redact

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
)

// TestLocalDetectVideo finds and tracks faces in NOPPLER_VIDEO_CLIP (a
// comma-separated list) with the ffmpeg in NOPPLER_VIDEO_FFMPEG_DIR, and
// reports the tracks and the time per frame. With NOPPLER_VIDEO_PREVIEW set
// to a folder it writes one frame a second with the boxes drawn on.
func TestLocalDetectVideo(t *testing.T) {
	dir, clips := os.Getenv("NOPPLER_VIDEO_FFMPEG_DIR"), os.Getenv("NOPPLER_VIDEO_CLIP")
	if dir == "" || clips == "" {
		t.Skip("set NOPPLER_VIDEO_FFMPEG_DIR and NOPPLER_VIDEO_CLIP")
	}
	c, err := ffmpeg.New(ffmpeg.Options{Getenv: func(k string) string {
		if k == "NOPPLER_FFMPEG_DIR" {
			return dir
		}
		return ""
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, clip := range strings.Split(clips, ",") {
		t.Run(filepath.Base(clip), func(t *testing.T) {
			info, err := c.ProbeVideo(ctx, clip)
			if err != nil {
				t.Fatal(err)
			}
			r, err := c.DecodeFrames(ctx, clip, info)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			ff := FrameFormat{Width: info.Width, Height: info.Height, Depth: info.Depth,
				FullRange: info.ColorRange == "pc", Matrix: info.ColorSpace}
			fps := frameRate(info.FrameRate)
			start := time.Now()
			tracks, n, err := DetectVideo(ctx, r, ff, DefaultVideoDetect, DefaultTrackParams(fps), nil)
			if err != nil {
				t.Fatal(err)
			}
			el := time.Since(start)
			t.Logf("%dx%d %d frames in %v (%.1f ms/frame, %.2fx real time), %d tracks",
				info.Width, info.Height, n, el.Round(time.Millisecond), float64(el.Milliseconds())/float64(max(n, 1)),
				float64(n)/fps/el.Seconds(), len(tracks))
			for i, tk := range tracks {
				var strong, sure int
				var sum float32
				for _, b := range tk.Boxes {
					sum += b.Score
					if b.Score >= DefaultVideoDetect.MinScore {
						strong++
					}
					if b.Score >= 0.8 {
						sure++
					}
				}
				t.Logf("  %s track %d: frames %d-%d (%.1fs-%.1fs), %d detected of %d (%d >= min, %d >= 0.8), max %.2f mean %.2f, first box %.0f,%.0f %.0fx%.0f",
					map[bool]string{true: "likely  ", false: "POSSIBLE"}[DefaultVideoDetect.Likely(tk, fps)], i+1, tk.Start, tk.End(), float64(tk.Start)/fps, float64(tk.End())/fps, tk.Detections(), len(tk.Boxes),
					strong, sure, tk.MaxScore(), sum/float32(max(1, tk.Detections())),
					tk.Boxes[0].X, tk.Boxes[0].Y, tk.Boxes[0].Width, tk.Boxes[0].Height)
			}
			r2, err := c.DecodeFrames(ctx, clip, info)
			if err != nil {
				t.Fatal(err)
			}
			prints, err := Fingerprints(ctx, r2, ff, tracks, DefaultPeople, DefaultVideoDetect.MinScore, nil)
			r2.Close()
			if err != nil {
				t.Fatal(err)
			}
			join := make([]bool, len(tracks))
			for i, tk := range tracks {
				join[i] = DefaultVideoDetect.Likely(tk, fps)
			}
			person := GroupPeople(tracks, prints, join, DefaultPeople)
			for i := range tracks {
				// The closest track that was not grouped with this one, and the
				// weakest that was.
				near, nearJ, same := -2.0, -1, 2.0
				for j := range tracks {
					if j == i || prints[i] == nil || prints[j] == nil || !join[j] {
						continue
					}
					sim := cosine(prints[i], prints[j])
					if person[j] == person[i] {
						same = min(same, sim)
					} else if sim > near {
						near, nearJ = sim, j
					}
				}
				t.Logf("  track %d -> person %d (likely %v): weakest in group %.2f, closest other track %d at %.2f", i+1, person[i]+1, join[i], same, nearJ+1, near)
			}
			if out := os.Getenv("NOPPLER_VIDEO_PREVIEW"); out != "" {
				writePreview(t, c, clip, info, ff, fps, tracks, filepath.Join(out, filepath.Base(clip)))
			}
		})
	}
}

func frameRate(s string) float64 {
	num, den, ok := strings.Cut(s, "/")
	n, _ := strconv.ParseFloat(num, 64)
	d := 1.0
	if ok {
		d, _ = strconv.ParseFloat(den, 64)
	}
	if n <= 0 || d <= 0 {
		return 30
	}
	return n / d
}

func writePreview(t *testing.T, c *ffmpeg.Client, clip string, info ffmpeg.VideoInfo, ff FrameFormat, fps float64, tracks []Track, out string) {
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := c.DecodeFrames(context.Background(), clip, info)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	buf := make([]byte, ff.Size())
	every := max(1, int(fps+0.5))
	colours := map[BoxSource]color.RGBA{Detected: {0, 255, 0, 255}, Bridged: {255, 200, 0, 255}, Extended: {255, 0, 255, 255}}
	for f := 0; r.Next(buf) == nil; f++ {
		if f%every != 0 {
			continue
		}
		img := frameRGBA(buf, ff, 960)
		k := float64(img.Rect.Dx()) / float64(ff.Width)
		for _, tk := range tracks {
			if f < tk.Start || f > tk.End() {
				continue
			}
			b := tk.Boxes[f-tk.Start]
			dx, dy := tk.Motion(f)
			cb := CoverBox(b, DefaultDetect.Pad, dx, dy)
			outline(img, cb, k, colours[b.Source])
		}
		fh, err := os.Create(filepath.Join(out, fmt.Sprintf("%05d.png", f)))
		if err != nil {
			t.Fatal(err)
		}
		_ = png.Encode(fh, img)
		fh.Close()
	}
}

func outline(img *image.RGBA, b TrackBox, k float64, c color.RGBA) {
	x0, y0 := int(b.X*k), int(b.Y*k)
	x1, y1 := int((b.X+b.Width)*k), int((b.Y+b.Height)*k)
	for t := range 3 {
		for x := x0; x <= x1; x++ {
			img.SetRGBA(x, y0+t, c)
			img.SetRGBA(x, y1-t, c)
		}
		for y := y0; y <= y1; y++ {
			img.SetRGBA(x0+t, y, c)
			img.SetRGBA(x1-t, y, c)
		}
	}
}
