package ffmpeg

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestLocalVideoRoundTrip decodes generated clips, draws a fixed black box on
// every frame, and encodes them back with the source's audio, through the
// ffmpeg in NOPPLER_VIDEO_FFMPEG_DIR (a build of scripts/build/build-ffmpeg.sh).
// NOPPLER_VIDEO_CLIP adds a clip of your own. It reports the time per frame.
func TestLocalVideoRoundTrip(t *testing.T) {
	dir := os.Getenv("NOPPLER_VIDEO_FFMPEG_DIR")
	if dir == "" {
		t.Skip("set NOPPLER_VIDEO_FFMPEG_DIR to a build of build-ffmpeg.sh")
	}
	// go test runs in this package's folder; a relative path is from the
	// repository root, where CI and make run.
	if !filepath.IsAbs(dir) {
		dir = filepath.Join("..", "..", dir)
	}
	ff := toolPath(dir, "ffmpeg")
	c := &Client{local: true, binDir: dir, run: defaultRun, lookPath: exec.LookPath}
	ctx := context.Background()
	work := t.TempDir()

	gen := func(name string, args ...string) string {
		out := filepath.Join(work, name)
		cmd := exec.Command(ff, append(append([]string{"-hide_banner", "-v", "error"}, args...), "-y", out)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("make %s: %v %s", name, err, b)
		}
		return out
	}
	// Sources are made with the encoder this ffmpeg would choose, so the test
	// runs wherever the build does (VideoToolbox, Media Foundation, SVT-AV1).
	// NOPPLER_VIDEO_AV1 uses the software fallback throughout, as on Linux.
	forceAV1 := os.Getenv("NOPPLER_VIDEO_AV1") != ""
	encArgs := func(depth int) []string {
		info := VideoInfo{Width: 1920, Height: 1080, FrameRate: "30/1", Depth: depth, BitRate: 8_000_000}
		if forceAV1 {
			return encoderCandidates(" V..... libsvtav1  SVT-AV1\n", info)[0].Args
		}
		enc, err := c.ChooseEncoder(ctx, info)
		if err != nil {
			t.Fatal(err)
		}
		return enc.Args
	}
	sdr, ten := encArgs(8), encArgs(10)
	// iPhones write HLG in MOV, but MOV can't hold AV1.
	hdrName := "hdr.mov"
	if slices.Contains(ten, "libsvtav1") {
		hdrName = "hdr.mp4"
	}
	with := func(enc []string, args ...string) []string { return append(args, enc...) }
	lavfi := func(size string, rate, seconds int) []string {
		return []string{"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=%s:rate=%d:duration=%d", size, rate, seconds)}
	}
	sine := []string{"-f", "lavfi", "-i", "sine=frequency=440:duration=5", "-c:a", "aac", "-shortest"}
	sources := map[string]string{
		// 1080p, 30 fps, with audio, rotated 90 degrees as phones store portrait clips.
		"sdr-rotated": gen("sdr.mp4", "-display_rotation:v:0", "90", "-i",
			gen("sdr-flat.mp4", with(sdr, append(lavfi("1920x1080", 30, 5), sine...)...)...), "-c", "copy"),
		// 10-bit HLG, as an iPhone records by default.
		"hdr-hlg": gen(hdrName, with(ten, append(append(lavfi("1920x1080", 30, 5), sine...),
			"-vf", "setparams=color_primaries=bt2020:color_trc=arib-std-b67:colorspace=bt2020nc")...)...),
		// Odd size, lossless.
		"odd-size": gen("odd.mkv", append(lavfi("640x360", 25, 3), "-vf", "scale=641:361", "-c:v", "ffv1", "-pix_fmt", "yuv420p")...),
		// AV1 in, as some screen recorders and newer phones write.
		"av1": gen("av1.mp4", append(lavfi("1280x720", 30, 3), "-c:v", "libsvtav1", "-pix_fmt", "yuv420p")...),
		// 4K, as phones record by default.
		"4k": gen("4k.mp4", with(sdr, lavfi("3840x2160", 30, 3)...)...),
		// Variable frame rate: a half-second gap after one second.
		"vfr": gen("vfr.mp4", with(sdr, append(lavfi("1280x720", 30, 4), "-vf", "setpts=N/30/TB+gte(N\\,30)*0.5/TB", "-fps_mode", "vfr")...)...),
	}
	if clip := os.Getenv("NOPPLER_VIDEO_CLIP"); clip != "" {
		sources["own"] = clip
	}
	t.Run("processed-audio", func(t *testing.T) {
		src := sources["sdr-rotated"]
		wav := gen("processed.wav", "-i", src, "-vn", "-af", "volume=0.5", "-c:a", "pcm_s16le")
		info, err := c.ProbeVideo(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		enc, err := c.ChooseEncoder(ctx, info)
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(work, "processed-out.mp4")
		roundTripWith(t, c, src, out, info, enc, EncodeOptions{AudioFrom: src, AudioWAV: wav})
		got, err := c.Probe(ctx, out)
		if err != nil {
			t.Fatal(err)
		}
		if d := got.DurationSec - info.DurationSec; d > 0.1 || d < -0.1 {
			t.Errorf("duration %.3f, want %.3f", got.DurationSec, info.DurationSec)
		}
	})
	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			info, err := c.ProbeVideo(ctx, src)
			if err != nil {
				t.Fatal(err)
			}
			enc, err := c.ChooseEncoder(ctx, info)
			if err != nil {
				t.Fatal(err)
			}
			if forceAV1 {
				enc = encoderCandidates(" V..... libsvtav1  SVT-AV1\n", info)[0]
			}
			out := filepath.Join(work, name+"-out.mp4")
			start := time.Now()
			frames := roundTrip(t, c, src, out, info, enc)
			el := time.Since(start)
			t.Logf("%s: %dx%d depth %d hdr %v vfr %v -> %s: %d frames in %v (%.1f ms/frame)",
				info.Codec, info.Width, info.Height, info.Depth, info.HDR, info.VFR, enc.Name,
				frames, el.Round(time.Millisecond), float64(el.Milliseconds())/float64(frames))

			got, err := c.ProbeVideo(ctx, out)
			if err != nil {
				t.Fatal(err)
			}
			if got.Width != info.Width&^1 || got.Height != info.Height&^1 || got.Rotation != 0 {
				t.Errorf("output %dx%d rotation %d, want %dx%d upright", got.Width, got.Height, got.Rotation, info.Width, info.Height)
			}
			if got.HDR != info.HDR || got.Depth != info.Depth {
				t.Errorf("output hdr %v depth %d, want %v %d", got.HDR, got.Depth, info.HDR, info.Depth)
			}
			if got.HasAudio != info.HasAudio {
				t.Errorf("audio %v, want %v", got.HasAudio, info.HasAudio)
			}
			if d := got.DurationSec - info.DurationSec; d > 0.1 || d < -0.1 {
				t.Errorf("duration %.3f, want %.3f", got.DurationSec, info.DurationSec)
			}
			meta, err := c.Metadata(ctx, out)
			if err != nil {
				t.Fatal(err)
			}
			for k := range meta.FormatTags {
				if k != "major_brand" && k != "minor_version" && k != "compatible_brands" {
					t.Errorf("output keeps format tag %q", k)
				}
			}
			checkBox(t, c, out)
			fi, _ := os.Stat(src)
			fo, _ := os.Stat(out)
			t.Logf("size %d -> %d bytes", fi.Size(), fo.Size())
		})
	}
	// Last: on the macOS CI runners (virtual machines) the encode after a
	// killed one stalled, which real hardware has not shown.
	t.Run("abort", func(t *testing.T) {
		info, err := c.ProbeVideo(ctx, sources["4k"])
		if err != nil {
			t.Fatal(err)
		}
		enc, err := c.ChooseEncoder(ctx, info)
		if err != nil {
			t.Fatal(err)
		}
		w, err := c.EncodeFrames(ctx, filepath.Join(work, "aborted.mp4"), info, enc, EncodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		frame := make([]byte, info.FrameSize())
		for range 5 {
			if err := w.Write(frame); err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		w.Abort()
		if el := time.Since(start); el > 5*time.Second {
			t.Errorf("Abort took %v", el)
		}
		if w.s.cmd.ProcessState == nil {
			t.Error("ffmpeg still running after Abort")
		}
	})
}

// box is the fixed test box, as fractions of the frame.
var box = [4]float64{0.25, 0.25, 0.5, 0.5}

func roundTrip(t *testing.T, c *Client, src, out string, info VideoInfo, enc VideoEncoder) int {
	t.Helper()
	return roundTripWith(t, c, src, out, info, enc, EncodeOptions{AudioFrom: src})
}

func roundTripWith(t *testing.T, c *Client, src, out string, info VideoInfo, enc VideoEncoder, opt EncodeOptions) int {
	t.Helper()
	// A stalled encoder is killed, so the failure shows ffmpeg's own error
	// instead of the test binary timing out with nothing to go on.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	t.Logf("encoding %dx%d depth %d with %s", info.Width, info.Height, info.Depth, enc.Name)
	r, err := c.DecodeFrames(ctx, src, info)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	w, err := c.EncodeFrames(ctx, out, info, enc, opt)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, info.FrameSize())
	n := 0
	for {
		err := r.Next(buf)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		blackBox(buf, info)
		if err := w.Write(buf); err != nil {
			t.Fatalf("frame %d: %v", n, err)
		}
		n++
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return n
}

// blackBox fills the test box with black in a planar YUV 4:2:0 frame.
func blackBox(buf []byte, info VideoInfo) {
	bps := info.bytesPerSample()
	cw, ch := (info.Width+1)/2, (info.Height+1)/2
	black, mid := 16, 128
	if bps == 2 {
		black, mid = 64, 512
	}
	fill := func(off, w, h, v int) {
		x0, y0 := int(box[0]*float64(w)), int(box[1]*float64(h))
		x1, y1 := int((box[0]+box[2])*float64(w)), int((box[1]+box[3])*float64(h))
		for yy := y0; yy < y1; yy++ {
			for xx := x0; xx < x1; xx++ {
				i := off + (yy*w+xx)*bps
				if bps == 2 {
					binary.LittleEndian.PutUint16(buf[i:], uint16(v))
				} else {
					buf[i] = byte(v)
				}
			}
		}
	}
	ySize, cSize := info.Width*info.Height*bps, cw*ch*bps
	fill(0, info.Width, info.Height, black)
	fill(ySize, cw, ch, mid)
	fill(ySize+cSize, cw, ch, mid)
}

// checkBox decodes the middle frame of out and checks the box centre is black
// and a point outside it is not.
func checkBox(t *testing.T, c *Client, out string) {
	t.Helper()
	path, _ := c.localTool("ffmpeg")
	b, err := exec.Command(path, "-hide_banner", "-v", "error", "-ss", "1", "-i", out,
		"-frames:v", "1", "-vf", "scale=100:100", "-pix_fmt", "gray", "-f", "rawvideo", "pipe:1").Output()
	if err != nil || len(b) != 100*100 {
		t.Fatalf("decode output frame: %v (%d bytes)", err, len(b))
	}
	if v := b[50*100+50]; v > 24 {
		t.Errorf("box centre luma %d, want black", v)
	}
	var outside int
	for x := range 100 {
		outside += int(b[5*100+x])
	}
	if outside/100 < 30 && !strings.Contains(out, "odd") {
		t.Errorf("top row mean luma %d, looks blacked out too", outside/100)
	}
}
