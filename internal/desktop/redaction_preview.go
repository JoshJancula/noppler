package desktop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/JoshJancula/noppler/internal/redact"
)

// CloakPreviewDTO is one cloak box as it will be saved: the face region of
// the sharing copy before and after, at the size it will be posted.
type CloakPreviewDTO struct {
	// Cancelled is true when Cancel stopped the preview; the rest is empty.
	Cancelled bool
	// Before and After are JPEGs (base64 over the bridge) of the same region.
	Before []byte
	After  []byte
	// Change is a JPEG of the same region: the absolute difference between
	// before and after, magnified ChangeGain times; black where nothing changed.
	Change     []byte
	ChangeGain int
	// X, Y, Width, Height: the region shown, in the original photo's pixels.
	X      int
	Y      int
	Width  int
	Height int
}

// previewCloak computes one cloak box. A package variable so tests need no
// models or photos.
var previewCloak = func(ctx context.Context, s *redact.Snapshot, m redact.Mask, progress func(redact.CloakProgress)) (redact.CloakPreview, error) {
	return s.PreviewCloak(ctx, m, progress)
}

// PreviewCloak computes the cloak for one box exactly as a save would and
// returns the face region before and after, so it can be judged before
// saving. It takes as long as saving that face, emits the same "cloak"
// progress events, stops with Cancel, and never runs beside a save.
func (s *Service) PreviewCloak(sessionID string, box RedactBox) (CloakPreviewDTO, error) {
	ctx, done, err := s.begin()
	if err != nil {
		return CloakPreviewDTO{}, err
	}
	defer done()
	r, err := s.session(sessionID)
	if err != nil {
		return CloakPreviewDTO{}, err
	}
	start := time.Now()
	dto, err := s.previewOne(ctx, r.snap, box, s.cloakProgress())
	if err != nil {
		if ctx.Err() != nil {
			return CloakPreviewDTO{Cancelled: true}, nil
		}
		return CloakPreviewDTO{}, err
	}
	slog.Info("redact cloak preview", "level", box.Level, "faint_blur", box.FaintBlur, "ms", time.Since(start).Milliseconds())
	return dto, nil
}

// session returns the open photo when sessionID is its ID.
func (s *Service) session(sessionID string) (*redaction, error) {
	s.mu.Lock()
	r := s.redaction
	s.mu.Unlock()
	if r == nil || sessionID == "" || r.id != sessionID {
		return nil, s.errorf("error.redact_session")
	}
	return r, nil
}

// previewOne validates one box and computes it; a repeat of the same box is
// answered by the engine's cache.
func (s *Service) previewOne(ctx context.Context, snap *redact.Snapshot, box RedactBox, progress func(redact.CloakProgress)) (CloakPreviewDTO, error) {
	m := box.mask()
	if err := redact.Validate([]redact.Mask{m}, snap.Width(), snap.Height()); err != nil {
		return CloakPreviewDTO{}, err
	}
	if m.Style != redact.StyleCloak {
		return CloakPreviewDTO{}, s.errorf("error.redact_preview_style")
	}
	p, err := previewCloak(ctx, snap, m, progress)
	if err != nil {
		if ctx.Err() != nil {
			return CloakPreviewDTO{}, ctx.Err()
		}
		return CloakPreviewDTO{}, s.previewError(err)
	}
	return CloakPreviewDTO{
		Before: p.Before, After: p.After, Change: p.Change, ChangeGain: redact.ChangeGain,
		X: p.Region.X, Y: p.Region.Y, Width: p.Region.Width, Height: p.Region.Height,
	}, nil
}

// cloakWorkers is how many cloaks CloakBoxes computes at once: three at a
// time ran 1.8 times faster than one at a time in measurements.
const cloakWorkers = 3

// CloakBoxResultDTO is one box of CloakBoxes: its preview, or why it has none.
type CloakBoxResultDTO struct {
	Preview CloakPreviewDTO
	// Reason is "" when Preview is set, else "noface", "small", or "other".
	Reason string
	// Error is the user-facing message for a failed box.
	Error string
}

// CloakBoxesDTO answers CloakBoxes: one result per box, in order.
type CloakBoxesDTO struct {
	// Cancelled is true when Cancel stopped the work; nothing else is set.
	Cancelled bool
	Results   []CloakBoxResultDTO
}

// CloakBoxes computes every cloak box given, three at a time, so the editor
// can show the cloaked faces in place and a save is then instant. A box with
// no usable face fails alone. Progress is one "cloak" event stream for the
// whole batch (Item is the face in progress, Items the total). Boxes already
// computed come back from the engine's cache at once.
func (s *Service) CloakBoxes(sessionID string, boxes []RedactBox) (CloakBoxesDTO, error) {
	ctx, done, err := s.begin()
	if err != nil {
		return CloakBoxesDTO{}, err
	}
	defer done()
	r, err := s.session(sessionID)
	if err != nil {
		return CloakBoxesDTO{}, err
	}
	if len(boxes) > redact.MaxMasks {
		return CloakBoxesDTO{}, fmt.Errorf("%w: %d boxes, the limit is %d", redact.ErrMasks, len(boxes), redact.MaxMasks)
	}
	start := time.Now()
	out := make([]CloakBoxResultDTO, len(boxes))
	prog := newBatchProgress(len(boxes), s.emitProgress)
	sem := make(chan struct{}, cloakWorkers)
	var wg sync.WaitGroup
	for i, box := range boxes {
		wg.Go(func() {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			dto, err := s.previewOne(ctx, r.snap, box, prog.step(i))
			prog.finish(i)
			if err != nil {
				out[i] = failedCloak(err)
				return
			}
			out[i] = CloakBoxResultDTO{Preview: dto}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return CloakBoxesDTO{Cancelled: true}, nil
	}
	slog.Info("redact cloak boxes", "boxes", len(boxes), "ms", time.Since(start).Milliseconds())
	return CloakBoxesDTO{Results: out}, nil
}

// failedCloak maps a per-box error to a reason the UI can show.
func failedCloak(err error) CloakBoxResultDTO {
	reason := "other"
	if f, ok := errors.AsType[*cloakFailure](err); ok {
		reason = f.reason
	}
	return CloakBoxResultDTO{Reason: reason, Error: err.Error()}
}

// batchProgress folds the progress of boxes computed side by side into one
// event stream: Percent is the mean of the boxes' progress, Item the face
// that is next to finish.
type batchProgress struct {
	mu    sync.Mutex
	frac  []float64
	done  int
	last  int
	emit  func(pipeline.Progress)
	total int
}

func newBatchProgress(n int, emit func(pipeline.Progress)) *batchProgress {
	return &batchProgress{frac: make([]float64, n), last: -1, emit: emit, total: n}
}

func (b *batchProgress) step(i int) func(redact.CloakProgress) {
	return func(p redact.CloakProgress) {
		if p.Steps <= 0 {
			return
		}
		b.set(i, float64(p.Step)/float64(p.Steps), false)
	}
}

func (b *batchProgress) finish(i int) { b.set(i, 1, true) }

func (b *batchProgress) set(i int, f float64, finished bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.frac[i] = max(b.frac[i], min(f, 1))
	if finished {
		b.done++
	}
	var sum float64
	for _, v := range b.frac {
		sum += v
	}
	pct := int(sum * 100 / float64(b.total))
	if pct == b.last {
		return
	}
	b.last = pct
	b.emit(pipeline.Progress{Stage: "cloak", Percent: pct, Item: min(b.done+1, b.total), Items: b.total})
}

// cloakFailure is a box that cannot be cloaked, with why, for the UI.
type cloakFailure struct {
	reason string
	err    error
}

func (e *cloakFailure) Error() string { return e.err.Error() }
func (e *cloakFailure) Unwrap() error { return e.err }

// previewError is redactError for a single box, so the message does not name
// a box number the user never chose.
func (s *Service) previewError(err error) error {
	if box, ok := errors.AsType[*redact.CloakBoxError](err); ok {
		if errors.Is(box.Err, redact.ErrCloakFace) {
			return &cloakFailure{"small", s.errorf("error.redact_preview_small")}
		}
		return &cloakFailure{"noface", s.errorf("error.redact_preview_noface")}
	}
	return s.redactError("preview", err)
}
