package desktop

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/JoshJancula/noppler/internal/redact"
)

// VideoFaceCheckDTO is how one face hidden in a saved video held up, in the
// order the faces were sent to SaveVideoRedaction.
type VideoFaceCheckDTO struct {
	// Frames counts the frames checked; 0 when the face could not be
	// located in the original to compare.
	Frames int
	// Found counts frames where the face detector found the face after
	// redaction; Matches, frames where the recognition model matched it.
	Found   int
	Matches int
	// Similarity is the highest over the frames checked.
	Similarity float64
	Thumbnail  []byte
}

// VideoVisibleDTO is a face the detector finds in the saved video where no
// cover hides it.
type VideoVisibleDTO struct {
	// Start and End are the first and last frames it was seen uncovered;
	// Frame is where it was clearest, with its box in video pixels.
	Start  int
	End    int
	Frame  int
	X      int
	Y      int
	Width  int
	Height int
	// Likely is false for a find as unsure as the review's possible faces.
	Likely    bool
	Thumbnail []byte
}

// VideoCheckDTO is the recognition check of a saved video.
type VideoCheckDTO struct {
	// Cancelled is true when Cancel stopped the check; nothing else is set.
	Cancelled bool
	Faces     []VideoFaceCheckDTO
	Visible   []VideoVisibleDTO
	// Samples is the most frames checked per face.
	Samples    int
	Detector   string
	Recognizer string
	Threshold  float64
}

// videoChecker runs the check; tests replace it.
type videoChecker func(ctx context.Context, v *videoRedaction, saved string, covers []redact.FaceCover, progress func(pct int)) (redact.VideoCheck, error)

// CheckVideoSaved checks a copy saved from the open video: each hidden face
// is scored on a few frames as a recognition system would see a shared
// copy, and the whole saved video is searched for faces still in view. It
// reads both videos once, so it takes about as long as the scan. Progress
// is emitted as stage "check"; Cancel stops it. One test model is not a
// guarantee about any other.
func (s *Service) CheckVideoSaved(path string) (VideoCheckDTO, error) {
	ctx, done, err := s.begin()
	if err != nil {
		return VideoCheckDTO{}, err
	}
	defer done()
	s.mu.Lock()
	v := s.video
	var covers []redact.FaceCover
	ok := false
	if v != nil {
		covers, ok = v.saved[path]
	}
	s.mu.Unlock()
	if !ok {
		return VideoCheckDTO{}, s.errorf("error.redact_check_unknown")
	}
	check := s.recogniseVideo
	if check == nil {
		check = recogniseVideo
	}
	start := time.Now()
	last := -1
	res, err := check(ctx, v, path, covers, func(pct int) {
		if pct != last {
			last = pct
			s.emitProgress(pipeline.Progress{Stage: "check", Percent: pct})
		}
	})
	if errors.Is(err, context.Canceled) || ctx.Err() != nil {
		return VideoCheckDTO{Cancelled: true}, nil
	}
	if err != nil {
		slog.Warn("video redact check failed", "err", err)
		return VideoCheckDTO{}, s.videoFailure(err)
	}
	slog.Info("video redact check", "faces", len(covers), "visible", len(res.Visible), "ms", time.Since(start).Milliseconds())
	return videoCheckDTO(res), nil
}

func videoCheckDTO(res redact.VideoCheck) VideoCheckDTO {
	out := VideoCheckDTO{
		Faces:      make([]VideoFaceCheckDTO, len(res.Covers)),
		Visible:    make([]VideoVisibleDTO, len(res.Visible)),
		Samples:    redact.VideoCheckSamples,
		Detector:   faceDetectorName,
		Recognizer: faceRecognizerName,
		Threshold:  redact.SFaceMatch,
	}
	for i, c := range res.Covers {
		out.Faces[i] = VideoFaceCheckDTO{Frames: c.Frames, Found: c.Found, Matches: c.Matches,
			Similarity: float64(c.Similarity), Thumbnail: c.Thumbnail}
	}
	for i, f := range res.Visible {
		out.Visible[i] = VideoVisibleDTO{Start: f.Start, End: f.End, Frame: f.Frame,
			X: int(f.Box.X), Y: int(f.Box.Y), Width: int(f.Box.Width), Height: int(f.Box.Height),
			Likely: f.Likely, Thumbnail: f.Thumbnail}
	}
	return out
}

// recogniseVideo reads the original and the saved copy side by side, then the
// saved copy again for thumbnails of any face still in view.
func recogniseVideo(ctx context.Context, v *videoRedaction, saved string, covers []redact.FaceCover, progress func(pct int)) (redact.VideoCheck, error) {
	c, err := ffmpeg.New(ffmpeg.Options{WorkDir: v.dir})
	if err != nil {
		return redact.VideoCheck{}, err
	}
	if !c.Local() {
		return redact.VideoCheck{}, ffmpeg.ErrVideoNeedsLocal
	}
	sinfo, err := c.ProbeVideo(ctx, saved)
	if err != nil {
		return redact.VideoCheck{}, err
	}
	orig, err := c.DecodeFrames(ctx, v.source, v.info)
	if err != nil {
		return redact.VideoCheck{}, err
	}
	defer orig.Close()
	sr, err := c.DecodeFrames(ctx, saved, sinfo)
	if err != nil {
		return redact.VideoCheck{}, err
	}
	defer sr.Close()
	fps := frameRate(v.info.FrameRate)
	frames := max(1, v.frames)
	res, err := redact.CheckVideo(ctx, orig, sr, frameFormat(v.info), frameFormat(sinfo), covers, fps,
		func(n int) { progress(min(97, n*97/frames)) })
	if err != nil {
		return redact.VideoCheck{}, err
	}
	if len(res.Visible) > 0 {
		again, err := c.DecodeFrames(ctx, saved, sinfo)
		if err != nil {
			return redact.VideoCheck{}, err
		}
		defer again.Close()
		if err := redact.VisibleThumbnails(ctx, again, frameFormat(sinfo), res.Visible); err != nil {
			return redact.VideoCheck{}, err
		}
	}
	progress(100)
	return res, nil
}

func frameFormat(info ffmpeg.VideoInfo) redact.FrameFormat {
	return redact.FrameFormat{Width: info.Width, Height: info.Height, Depth: info.Depth,
		FullRange: info.ColorRange == "pc", Matrix: info.ColorSpace}
}
