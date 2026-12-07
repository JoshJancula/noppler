package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/history"
	"github.com/JoshJancula/noppler/internal/i18n"
	"github.com/JoshJancula/noppler/internal/paths"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/JoshJancula/noppler/internal/redact"
	"github.com/JoshJancula/noppler/internal/scrub"
)

// VideoKeyDTO is a box the user placed on one frame of a face they added,
// in video pixels.
type VideoKeyDTO struct {
	Frame  int
	X      int
	Y      int
	Width  int
	Height int
}

// VideoFaceDTO is one face to hide, as the review left it.
type VideoFaceDTO struct {
	// Track is the index of a found face in VideoRedactionDTO.Tracks, or -1
	// for a face the user added with Keys.
	Track int
	Keys  []VideoKeyDTO
	// Start and End are the first and last frames covered.
	Start int
	End   int
	// Style is "box" or "blur".
	Style string
}

// VideoSavedDTO is a saved video. Path is empty when the save dialog was
// dismissed or Cancel stopped the save (Cancelled); nothing is written then.
type VideoSavedDTO struct {
	Path      string
	Cancelled bool
	// PreviewURL plays the saved file in the window.
	PreviewURL string
}

// maxVideoFaces bounds what the UI can ask for.
const maxVideoFaces = 1000

// SaveVideoRedaction asks where to save, then writes a copy of the open
// video with each face hidden, its audio kept, and no metadata. It never
// replaces a file. Progress is emitted as stage "render"; Cancel stops it.
// The video stays open either way.
func (s *Service) SaveVideoRedaction(sessionID string, faces []VideoFaceDTO) (VideoSavedDTO, error) {
	path, err := s.saveVideo(sessionID, faces)
	if errors.Is(err, context.Canceled) {
		return VideoSavedDTO{Cancelled: true}, nil
	}
	if err != nil || path == "" {
		return VideoSavedDTO{}, err
	}
	saved := VideoSavedDTO{Path: path}
	if tok, err := s.media.token(path); err == nil {
		saved.PreviewURL = MediaPrefix + tok + "/" + filepath.Base(path)
	}
	return saved, nil
}

func (s *Service) saveVideo(sessionID string, faces []VideoFaceDTO) (string, error) {
	if s.deps.Dialogs == nil {
		return "", s.errorf("error.dialogs")
	}
	ctx, done, err := s.begin()
	if err != nil {
		return "", err
	}
	defer done()
	s.mu.Lock()
	v := s.video
	s.mu.Unlock()
	if v == nil || sessionID == "" || v.id != sessionID {
		return "", s.errorf("error.redact_session")
	}
	covers, err := videoCovers(v, faces)
	if err != nil {
		return "", err
	}
	if len(covers) == 0 {
		return "", s.errorf("video.save_need_face")
	}

	dest, err := s.deps.Dialogs.SaveVideo(ctx, s.locale(), defaultVideoOutput(v.source))
	if err != nil || dest == "" {
		return "", err
	}
	switch ext := filepath.Ext(dest); {
	case ext == "":
		dest += ".mp4"
	case !strings.EqualFold(ext, ".mp4"):
		return "", errors.New(i18n.T(s.locale(), "error.redact_extension", map[string]string{"ext": ".mp4"}))
	}

	start := time.Now()
	render := s.renderVideo
	if render == nil {
		render = renderVideo
	}
	last := -1
	written, err := render(ctx, v, covers, dest, func(pct int) {
		if pct != last {
			last = pct
			s.emitProgress(pipeline.Progress{Stage: "render", Percent: pct})
		}
	})
	if err != nil {
		if ctx.Err() != nil {
			return "", context.Canceled
		}
		slog.Warn("video redact save failed", "err", err)
		return "", s.videoFailure(err)
	}
	slog.Info("video redact save", "faces", len(covers), "frames", v.frames, "ms", time.Since(start).Milliseconds())
	_ = s.hist.Add(history.Entry{
		Input:      v.source,
		Output:     written,
		Action:     history.ActionRedact,
		Kind:       "video",
		DurationMs: time.Since(start).Milliseconds(),
	})
	s.mu.Lock()
	if v.saved == nil {
		v.saved = map[string][]redact.FaceCover{}
	}
	v.saved[written] = covers
	s.mu.Unlock()
	return written, nil
}

// defaultVideoOutput is the source's name with _redacted, as MP4, beside it.
func defaultVideoOutput(source string) string {
	return strings.TrimSuffix(source, filepath.Ext(source)) + "_redacted.mp4"
}

// videoCovers checks the faces the UI sent against the open video and turns
// them into covers. A face the review removed is simply not sent.
func videoCovers(v *videoRedaction, faces []VideoFaceDTO) ([]redact.FaceCover, error) {
	if len(faces) > maxVideoFaces {
		return nil, fmt.Errorf("video redact: %d faces, the limit is %d", len(faces), maxVideoFaces)
	}
	last := v.frames - 1
	out := make([]redact.FaceCover, 0, len(faces))
	for i, f := range faces {
		bad := func(why string) error { return fmt.Errorf("video redact: face %d: %s", i+1, why) }
		if f.Start < 0 || f.End > last || f.Start > f.End {
			return nil, bad(fmt.Sprintf("frames %d-%d outside 0-%d", f.Start, f.End, last))
		}
		style := redact.Style(f.Style)
		if style != redact.StyleBox && style != redact.StyleBlur {
			return nil, bad(fmt.Sprintf("style %q", f.Style))
		}
		c := redact.FaceCover{Start: f.Start, End: f.End, Style: style}
		switch {
		case f.Track >= 0 && f.Track < len(v.tracks):
			c.Track = &v.tracks[f.Track]
		case f.Track == -1:
			if len(f.Keys) == 0 || len(f.Keys) > v.frames {
				return nil, bad("needs boxes")
			}
			for _, k := range f.Keys {
				if k.Frame < 0 || k.Frame > last || k.Width <= 0 || k.Height <= 0 ||
					k.X < 0 || k.Y < 0 || k.X+k.Width > v.info.Width || k.Y+k.Height > v.info.Height {
					return nil, bad(fmt.Sprintf("box %+v outside the %dx%d video", k, v.info.Width, v.info.Height))
				}
				c.Keys = append(c.Keys, redact.Key{Frame: k.Frame, Box: redact.TrackBox{
					X: float64(k.X), Y: float64(k.Y), Width: float64(k.Width), Height: float64(k.Height)}})
			}
			slices.SortStableFunc(c.Keys, func(a, b redact.Key) int { return a.Frame - b.Frame })
		default:
			return nil, bad(fmt.Sprintf("track %d", f.Track))
		}
		out = append(out, c)
	}
	return out, nil
}

// videoRenderer writes the redacted copy to dest and returns where it went;
// tests replace it.
type videoRenderer func(ctx context.Context, v *videoRedaction, covers []redact.FaceCover, dest string, progress func(pct int)) (string, error)

// renderVideo encodes into a hidden file beside dest, checks it, and only
// then gives it dest's name (or an unused one beside it). A failed or
// cancelled save leaves nothing behind.
func renderVideo(ctx context.Context, v *videoRedaction, covers []redact.FaceCover, dest string, progress func(pct int)) (string, error) {
	c, err := ffmpeg.New(ffmpeg.Options{WorkDir: v.dir})
	if err != nil {
		return "", err
	}
	if !c.Local() {
		return "", ffmpeg.ErrVideoNeedsLocal
	}
	enc, err := c.ChooseEncoder(ctx, v.info)
	if err != nil {
		return "", err
	}
	staged := filepath.Join(filepath.Dir(dest), ".noppler-"+rand.Text()+".mp4")
	defer func() { _ = os.Remove(staged) }()
	opt := ffmpeg.EncodeOptions{}
	if v.info.HasAudio {
		opt.AudioFrom = v.source
	}
	w, err := c.EncodeFrames(ctx, staged, v.info, enc, opt)
	if err != nil {
		return "", err
	}
	r, err := c.DecodeFrames(ctx, v.source, v.info)
	if err != nil {
		w.Abort()
		return "", err
	}
	ff := redact.FrameFormat{Width: v.info.Width, Height: v.info.Height, Depth: v.info.Depth,
		FullRange: v.info.ColorRange == "pc", Matrix: v.info.ColorSpace}
	n, err := redact.RenderVideo(ctx, r, w, ff, covers, func(n int) { progress(min(99, n*100/max(1, v.frames))) })
	_ = r.Close()
	if err != nil {
		w.Abort()
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", fmt.Errorf("encode: %w", err)
	}
	if n != v.frames {
		return "", fmt.Errorf("video redact: read %d frames, the review had %d", n, v.frames)
	}
	if err := checkVideo(ctx, c, staged, v, n); err != nil {
		return "", err
	}
	for range 20 {
		dest = paths.Unused(dest)
		err := paths.PlaceNew(staged, dest, 0o644)
		if err == nil {
			progress(100)
			return dest, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("video redact: no unused name beside %s", dest)
}

// checkVideo reads the written file back: one video stream the expected
// size, about the expected length, audio when the source had it, and no
// metadata tags.
func checkVideo(ctx context.Context, c *ffmpeg.Client, path string, v *videoRedaction, frames int) error {
	got, err := c.ProbeVideo(ctx, path)
	if err != nil {
		return fmt.Errorf("check saved video: %w", err)
	}
	if got.Width != v.info.Width&^1 || got.Height != v.info.Height&^1 {
		return fmt.Errorf("check saved video: %dx%d, want %dx%d", got.Width, got.Height, v.info.Width&^1, v.info.Height&^1)
	}
	want := float64(frames) / frameRate(v.info.FrameRate)
	if math.Abs(got.DurationSec-want) > math.Max(0.5, want*0.02) {
		return fmt.Errorf("check saved video: %.2fs long, want %.2fs", got.DurationSec, want)
	}
	if v.info.HasAudio && !got.HasAudio {
		return errors.New("check saved video: the audio is missing")
	}
	meta, err := c.Metadata(ctx, path)
	if err != nil {
		return fmt.Errorf("check saved video: %w", err)
	}
	if left := scrub.MediaLeftovers(meta); len(left) > 0 {
		return fmt.Errorf("check saved video: metadata left: %s", strings.Join(left, ", "))
	}
	return nil
}

// videoFailure is the message for a failed save or open: plain words for
// what the user can act on, the technical error otherwise.
func (s *Service) videoFailure(err error) error {
	switch {
	case errors.Is(err, ffmpeg.ErrVideoNeedsLocal):
		return s.errorf("error.video_needs_local")
	case errors.Is(err, ffmpeg.ErrNoVideoEncoder):
		return s.errorf("error.video_no_encoder")
	}
	return err
}
