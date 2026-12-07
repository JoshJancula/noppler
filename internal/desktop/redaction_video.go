package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/JoshJancula/noppler/internal/redact"
)

// proxyEdge is the longest edge of the copy the review screen plays.
const proxyEdge = 1280

// VideoTrackDTO is one face followed through a video. Boxes holds four
// numbers per frame (x, y, width, height in video pixels) from Start on: the
// area that will be covered, margin and motion included. Sources holds one
// per frame: 0 the detector found the face, 1 a short gap filled in, 2 held
// before or after the face was seen.
type VideoTrackDTO struct {
	Start   int
	Boxes   []int
	Sources []int
	// Detections counts the frames the detector found the face on.
	Detections int
	// Review: the track is short or the detector was unsure, so it may not
	// be a face, or may be a face found only in places.
	Review bool
	// Likely: the detector was confident of the face (redact
	// VideoDetect.Likely). The review starts with other tracks turned off.
	Likely bool
	// Person: tracks with the same number are one person, by face
	// recognition (redact.GroupPeople). Numbers start at 0.
	Person int
}

// VideoRedactionDTO describes an opened video. As with photos, no path
// crosses the bridge.
type VideoRedactionDTO struct {
	// Cancelled is true when Cancel stopped the scan; nothing else is set.
	Cancelled   bool
	SessionID   string
	Name        string
	Width       int
	Height      int
	Frames      int
	FrameRate   float64
	DurationSec float64
	// PreviewURL plays a small copy of the video, frame for frame with
	// Tracks: frame n starts at n / FrameRate seconds.
	PreviewURL    string
	PreviewWidth  int
	PreviewHeight int
	Tracks        []VideoTrackDTO
}

// videoRedaction is the one open video. dir holds the preview copy and is
// removed on close.
type videoRedaction struct {
	id     string
	source string
	info   ffmpeg.VideoInfo
	tracks []redact.Track
	// frames is how many frames the scan read; a save must read as many.
	frames int
	dir    string
	// saved holds the covers each copy saved this session was made with,
	// for its recognition check. Guarded by Service.mu.
	saved map[string][]redact.FaceCover
}

// videoOpener finds faces in a video and writes its preview copy; tests
// replace it.
type videoOpener func(ctx context.Context, path, dir string, progress func(pct int)) (videoOpened, error)

type videoOpened struct {
	info   ffmpeg.VideoInfo
	tracks []redact.Track
	// people numbers each track's person; nil leaves every track its own.
	people  []int
	frames  int
	preview string
}

// OpenVideoRedaction closes any open video, then finds and follows the faces
// in the remembered file at index and makes a copy to review it with. It
// takes minutes for long clips: progress is emitted as stage "detect", and
// Cancel stops it, returning Cancelled.
func (s *Service) OpenVideoRedaction(index int) (VideoRedactionDTO, error) {
	dto, err := s.openVideoRedaction(index)
	if errors.Is(err, context.Canceled) {
		return VideoRedactionDTO{Cancelled: true}, nil
	}
	return dto, err
}

func (s *Service) openVideoRedaction(index int) (VideoRedactionDTO, error) {
	ctx, done, err := s.begin()
	if err != nil {
		return VideoRedactionDTO{}, err
	}
	defer done()
	s.closeVideo()
	s.mu.Lock()
	if index < 0 || index >= len(s.files) {
		s.mu.Unlock()
		return VideoRedactionDTO{}, fmt.Errorf("file index out of range")
	}
	path := s.files[index].input
	s.mu.Unlock()
	if !isVideoPath(path) {
		return VideoRedactionDTO{}, s.errorf("error.redact_format")
	}

	dir, err := os.MkdirTemp("", "noppler-video-")
	if err != nil {
		return VideoRedactionDTO{}, err
	}
	start := time.Now()
	last := -1
	open := s.openVideo
	if open == nil {
		open = openVideo
	}
	got, err := open(ctx, path, dir, func(pct int) {
		if pct != last {
			last = pct
			s.emitProgress(pipeline.Progress{Stage: "detect", Percent: pct})
		}
	})
	if err != nil {
		_ = os.RemoveAll(dir)
		if ctx.Err() != nil {
			return VideoRedactionDTO{}, context.Canceled
		}
		return VideoRedactionDTO{}, s.videoError(err)
	}
	tok, err := s.media.token(got.preview)
	if err != nil {
		_ = os.RemoveAll(dir)
		return VideoRedactionDTO{}, err
	}
	v := &videoRedaction{id: rand.Text(), source: path, info: got.info, tracks: got.tracks, frames: got.frames, dir: dir}
	s.mu.Lock()
	s.video = v
	s.mu.Unlock()

	fps := frameRate(got.info.FrameRate)
	pw, ph := ffmpeg.ProxySize(got.info, proxyEdge)
	slog.Info("video redact open", "width", got.info.Width, "height", got.info.Height, "frames", got.frames,
		"tracks", len(got.tracks), "ms", time.Since(start).Milliseconds())
	dto := VideoRedactionDTO{
		SessionID: v.id, Name: filepath.Base(path),
		Width: got.info.Width, Height: got.info.Height,
		Frames: got.frames, FrameRate: fps, DurationSec: float64(got.frames) / fps,
		PreviewURL:   MediaPrefix + tok + "/preview.mp4",
		PreviewWidth: pw, PreviewHeight: ph,
		Tracks: tracksDTO(got, fps),
	}
	return dto, nil
}

// tracksDTO is every track as the review screen takes it, with its person.
func tracksDTO(got videoOpened, fps float64) []VideoTrackDTO {
	out := make([]VideoTrackDTO, 0, len(got.tracks))
	for i, t := range got.tracks {
		td := trackDTO(t, fps, got.info.Width, got.info.Height)
		td.Person = i
		if len(got.people) == len(got.tracks) {
			td.Person = got.people[i]
		}
		out = append(out, td)
	}
	return out
}

// trackDTO is t as the review screen draws it: each box padded and grown
// with the face's motion as rendering will, clipped to the frame.
func trackDTO(t redact.Track, fps float64, w, h int) VideoTrackDTO {
	out := VideoTrackDTO{Start: t.Start, Boxes: make([]int, 0, 4*len(t.Boxes)), Sources: make([]int, 0, len(t.Boxes))}
	for i, b := range t.Boxes {
		dx, dy := t.Motion(t.Start + i)
		c := redact.CoverBox(b, redact.DefaultDetect.Pad, dx, dy)
		x0 := max(0, int(math.Floor(c.X)))
		y0 := max(0, int(math.Floor(c.Y)))
		x1 := min(w, int(math.Ceil(c.X+c.Width)))
		y1 := min(h, int(math.Ceil(c.Y+c.Height)))
		out.Boxes = append(out.Boxes, x0, y0, max(0, x1-x0), max(0, y1-y0))
		out.Sources = append(out.Sources, int(b.Source))
	}
	out.Detections = t.Detections()
	out.Review = reviewTrack(t, fps)
	out.Likely = redact.DefaultVideoDetect.Likely(t, fps)
	return out
}

// reviewTrack flags a track seen for less than a second, or found on fewer
// than half its frames: likely not a face, or a face the detector kept
// losing.
func reviewTrack(t redact.Track, fps float64) bool {
	d := t.Detections()
	return float64(d) < fps || 2*d < len(t.Boxes)
}

// openVideo probes path, then reads it twice at once: once to find faces,
// once to write the preview copy into dir.
func openVideo(ctx context.Context, path, dir string, progress func(pct int)) (videoOpened, error) {
	c, err := ffmpeg.New(ffmpeg.Options{WorkDir: dir})
	if err != nil {
		return videoOpened{}, err
	}
	if !c.Local() {
		return videoOpened{}, ffmpeg.ErrVideoNeedsLocal
	}
	info, err := c.ProbeVideo(ctx, path)
	if err != nil {
		return videoOpened{}, err
	}
	fps := frameRate(info.FrameRate)
	expect := max(1, int(math.Round(info.DurationSec*fps)))
	out := videoOpened{info: info, preview: filepath.Join(dir, "preview.mp4")}

	gctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The first failure cancels the other job, which then fails too; only
	// the first is reported.
	var once sync.Once
	var first error
	fail := func(err error) {
		if err != nil {
			once.Do(func() { first = err; cancel() })
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := c.MakeProxy(gctx, path, out.preview, info, proxyEdge); err != nil {
			fail(fmt.Errorf("preview copy: %w", err))
		}
	})
	wg.Go(func() {
		r, err := c.DecodeFrames(gctx, path, info)
		if err != nil {
			fail(err)
			return
		}
		defer r.Close()
		ff := redact.FrameFormat{Width: info.Width, Height: info.Height, Depth: info.Depth,
			FullRange: info.ColorRange == "pc", Matrix: info.ColorSpace}
		// Finding faces is most of the work; grouping them reads the video
		// again, to the last frame it needs, for the rest.
		out.tracks, out.frames, err = redact.DetectVideo(gctx, r, ff, redact.DefaultVideoDetect,
			redact.DefaultTrackParams(fps), func(n int) { progress(min(90, n*90/expect)) })
		if err != nil {
			fail(err)
			return
		}
		out.people, err = groupPeople(gctx, c, path, info, ff, fps, out.tracks, func(n int) {
			progress(min(99, 90+n*9/max(1, out.frames)))
		})
		if gctx.Err() != nil {
			fail(gctx.Err())
		} else if err != nil {
			// Grouping only tidies the list; the faces are all there without it.
			slog.Warn("video redact group people", "err", err)
		}
	})
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return videoOpened{}, err
	}
	if first != nil {
		return videoOpened{}, first
	}
	if out.frames == 0 {
		return videoOpened{}, redact.ErrCorrupt
	}
	progress(100)
	return out, nil
}

// groupPeople numbers each likely track's person from fingerprints of its
// clearest frames; unsure tracks stay their own.
func groupPeople(ctx context.Context, c *ffmpeg.Client, path string, info ffmpeg.VideoInfo, ff redact.FrameFormat, fps float64, tracks []redact.Track, progress func(int)) ([]int, error) {
	if len(tracks) < 2 {
		return nil, nil
	}
	r, err := c.DecodeFrames(ctx, path, info)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	d := redact.DefaultVideoDetect
	prints, err := redact.Fingerprints(ctx, r, ff, tracks, redact.DefaultPeople, d.MinScore, progress)
	if err != nil {
		return nil, err
	}
	join := make([]bool, len(tracks))
	for i, t := range tracks {
		join[i] = d.Likely(t, fps)
	}
	return redact.GroupPeople(tracks, prints, join, redact.DefaultPeople), nil
}

// CloseVideoRedaction releases the open video and deletes its preview copy
// when sessionID matches it. A stale ID does nothing.
func (s *Service) CloseVideoRedaction(sessionID string) {
	s.mu.Lock()
	v := s.video
	if v == nil || v.id != sessionID {
		s.mu.Unlock()
		return
	}
	s.video = nil
	s.mu.Unlock()
	_ = os.RemoveAll(v.dir)
}

func (s *Service) closeVideo() {
	s.mu.Lock()
	v := s.video
	s.video = nil
	s.mu.Unlock()
	if v != nil {
		_ = os.RemoveAll(v.dir)
	}
}

// Cleanup removes temporary files the service made, such as a video's
// preview copy. Call it once the window has closed. It is a function rather
// than a method so Wails does not bind it.
func Cleanup(s *Service) { s.closeVideo() }

func (s *Service) videoError(err error) error {
	if e := s.videoFailure(err); e != err {
		slog.Warn("video redact open failed", "err", err)
		return e
	}
	return s.redactError("open", err)
}

func isVideoPath(path string) bool {
	return strings.HasPrefix(mediaType(path), "video/")
}

func frameRate(s string) float64 {
	var n, d float64
	if _, err := fmt.Sscanf(s, "%g/%g", &n, &d); err != nil || d == 0 {
		if _, err := fmt.Sscanf(s, "%g", &n); err != nil {
			return 30
		}
		d = 1
	}
	if r := n / d; r > 0 && !math.IsInf(r, 0) {
		return r
	}
	return 30
}
