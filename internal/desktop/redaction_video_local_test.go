package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/redact"
)

// TestLocalOpenVideo runs the real open step (faces and preview copy at once)
// on NOPPLER_VIDEO_CLIP with the ffmpeg in NOPPLER_FFMPEG_DIR. With
// NOPPLER_VIDEO_DUMP set to a folder it writes the preview copy and the
// tracks as the app receives them there, for UI screenshots. It then saves
// a copy with every face hidden (box and blur alternating) and checks it.
func TestLocalOpenVideo(t *testing.T) {
	clip := os.Getenv("NOPPLER_VIDEO_CLIP")
	if clip == "" || os.Getenv("NOPPLER_FFMPEG_DIR") == "" {
		t.Skip("set NOPPLER_VIDEO_CLIP and NOPPLER_FFMPEG_DIR")
	}
	dir := t.TempDir()
	start := time.Now()
	var pcts []int
	got, err := openVideo(context.Background(), clip, dir, func(p int) { pcts = append(pcts, p) })
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d frames, %d tracks in %v; progress %d..%d over %d updates",
		got.frames, len(got.tracks), time.Since(start).Round(time.Millisecond), pcts[0], pcts[len(pcts)-1], len(pcts))
	c, err := ffmpeg.New(ffmpeg.Options{WorkDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.ProbeVideo(context.Background(), got.preview)
	if err != nil {
		t.Fatal(err)
	}
	want := ffmpeg.VideoInfo{}
	want.Width, want.Height = ffmpeg.ProxySize(got.info, proxyEdge)
	if p.Width != want.Width || p.Height != want.Height || p.Codec != "h264" || p.Depth != 8 {
		t.Errorf("preview %dx%d %s depth %d", p.Width, p.Height, p.Codec, p.Depth)
	}
	if n := int(p.DurationSec*frameRate(p.FrameRate) + 0.5); n < got.frames-1 || n > got.frames+1 {
		t.Errorf("preview has about %d frames, the scan read %d", n, got.frames)
	}
	if out := os.Getenv("NOPPLER_VIDEO_DUMP"); out != "" {
		fps := frameRate(got.info.FrameRate)
		pw, ph := ffmpeg.ProxySize(got.info, proxyEdge)
		dto := VideoRedactionDTO{SessionID: "s", Name: filepath.Base(clip), Width: got.info.Width, Height: got.info.Height,
			Frames: got.frames, FrameRate: fps, DurationSec: float64(got.frames) / fps,
			PreviewURL: MediaPrefix + "tok/preview.mp4", PreviewWidth: pw, PreviewHeight: ph, Tracks: tracksDTO(got, fps)}
		b, _ := json.Marshal(dto)
		data, err := os.ReadFile(got.preview)
		if err != nil {
			t.Fatal(err)
		}
		if os.WriteFile(filepath.Join(out, "video.json"), b, 0o644) != nil || os.WriteFile(filepath.Join(out, "preview.mp4"), data, 0o644) != nil {
			t.Fatal("dump failed")
		}
	}

	v := &videoRedaction{id: "s", source: clip, info: got.info, tracks: got.tracks, frames: got.frames, dir: dir}
	var covers []redact.FaceCover
	for i := range got.tracks {
		tk := &got.tracks[i]
		style := redact.StyleBox
		if i%2 == 1 {
			style = redact.StyleBlur
		}
		covers = append(covers, redact.FaceCover{Track: tk, Start: tk.Start, End: tk.End(), Style: style})
	}
	outDir := cmpOr(os.Getenv("NOPPLER_VIDEO_DUMP"), t.TempDir())
	dest := filepath.Join(outDir, "saved.mp4")
	_ = os.Remove(dest)
	start = time.Now()
	written, err := renderVideo(context.Background(), v, covers, dest, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	el := time.Since(start)
	st, _ := os.Stat(written)
	t.Logf("saved %s (%d MB) in %v (%.1f ms/frame)", filepath.Base(written), st.Size()>>20, el.Round(time.Millisecond), float64(el.Milliseconds())/float64(got.frames))
	left, _ := filepath.Glob(filepath.Join(outDir, ".noppler-*"))
	if len(left) > 0 {
		t.Errorf("staged files left: %v", left)
	}
	again, err := renderVideo(context.Background(), v, covers, dest, func(int) {})
	if err != nil || again == written {
		t.Errorf("second save %q %v: must not replace the first", again, err)
	}
	_ = os.Remove(again)

	fps := frameRate(got.info.FrameRate)
	// The check of the copy with every face hidden, then of one with only the
	// first likely face hidden: the others must be reported as still in view.
	logCheck := func(name, path string, covers []redact.FaceCover) redact.VideoCheck {
		start := time.Now()
		res, err := recogniseVideo(context.Background(), v, path, covers, func(int) {})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("check %s: %v", name, time.Since(start).Round(time.Millisecond))
		for i, c := range res.Covers {
			t.Logf("  face %d: %d frames, found %d, matched %d, best %.2f, thumb %v", i+1, c.Frames, c.Found, c.Matches, c.Similarity, c.Thumbnail != nil)
		}
		for _, f := range res.Visible {
			t.Logf("  visible %.1fs-%.1fs likely %v at %.0f,%.0f %.0fx%.0f score %.2f thumb %v", float64(f.Start)/fps, float64(f.End)/fps, f.Likely, f.Box.X, f.Box.Y, f.Box.Width, f.Box.Height, f.Box.Score, f.Thumbnail != nil)
		}
		return res
	}
	logCheck("all hidden", written, covers)
	var one []redact.FaceCover
	for i := range got.tracks {
		if redact.DefaultVideoDetect.Likely(got.tracks[i], fps) {
			one = append(one, covers[i])
			break
		}
	}
	partial, err := renderVideo(context.Background(), v, one, filepath.Join(outDir, "partial.mp4"), func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	res := logCheck("one hidden", partial, one)
	if len(got.tracks) > 1 && len(res.Visible) == 0 {
		t.Error("faces left uncovered were not reported")
	}
	if out := os.Getenv("NOPPLER_VIDEO_DUMP"); out != "" {
		b, _ := json.Marshal(videoCheckDTO(res))
		_ = os.WriteFile(filepath.Join(out, "check.json"), b, 0o644)
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
