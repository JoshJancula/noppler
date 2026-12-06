package desktop

import (
	"context"
	"image"
	"log/slog"
	"time"

	"github.com/JoshJancula/noppler/internal/redact"
)

// renderImage is what a save would write, in memory; a package variable so
// tests need no models or photos.
var renderImage = func(ctx context.Context, s *redact.Snapshot, masks []redact.Mask, progress func(redact.CloakProgress)) (image.Image, error) {
	return s.RenderImage(ctx, masks, progress)
}

// masksOf validates boxes against the open photo and turns them into masks.
func masksOf(r *redaction, boxes []RedactBox) ([]redact.Mask, error) {
	masks := make([]redact.Mask, len(boxes))
	for i, b := range boxes {
		masks[i] = b.mask()
	}
	if err := redact.Validate(masks, r.snap.Width(), r.snap.Height()); err != nil {
		return nil, err
	}
	return masks, nil
}

// CheckRedaction is CheckRedactionSaved for a photo that has not been saved:
// it renders what a save would write from the open photo and the boxes given
// (cloaks computed earlier come from the cache, the rest are computed with
// "cloak" progress), then scores each face of the original against it. It
// stops with Cancel and never runs beside a save.
func (s *Service) CheckRedaction(sessionID string, boxes []RedactBox) (RedactCheckDTO, error) {
	ctx, done, err := s.begin()
	if err != nil {
		return RedactCheckDTO{}, err
	}
	defer done()
	r, err := s.session(sessionID)
	if err != nil {
		return RedactCheckDTO{}, err
	}
	masks, err := masksOf(r, boxes)
	if err != nil {
		return RedactCheckDTO{}, err
	}
	start := time.Now()
	img, err := renderImage(ctx, r.snap, masks, s.cloakProgress())
	if err != nil {
		if ctx.Err() != nil {
			return RedactCheckDTO{Cancelled: true}, nil
		}
		return RedactCheckDTO{}, s.redactError("check", err)
	}
	faces, effects, err := s.scoreFaces(r.snap, img)
	if err != nil {
		return RedactCheckDTO{}, err
	}
	s.mu.Lock()
	r.faces = faces
	s.mu.Unlock()
	slog.Info("redact check before save", "faces", len(faces), "ms", time.Since(start).Milliseconds())
	return buildCheck(r.snap, faces, effects, masks), nil
}

// CompareRedaction is CompareRedactionReference for a photo that has not been
// saved: face faceIndex (its position in the last CheckRedaction) is scored
// against another photo of the person, picked in a native dialog and read in
// memory only, with the boxes given as they are now.
func (s *Service) CompareRedaction(sessionID string, boxes []RedactBox, faceIndex int) (RefCheckDTO, error) {
	r, err := s.session(sessionID)
	if err != nil {
		return RefCheckDTO{}, err
	}
	s.mu.Lock()
	faces := r.faces
	s.mu.Unlock()
	if faceIndex < 0 || faceIndex >= len(faces) {
		return RefCheckDTO{}, s.errorf("error.redact_check_unknown")
	}
	if s.deps.Dialogs == nil {
		return RefCheckDTO{}, s.errorf("error.dialogs")
	}
	masks, err := masksOf(r, boxes)
	if err != nil {
		return RefCheckDTO{}, err
	}
	ctx, done, err := s.begin()
	if err != nil {
		return RefCheckDTO{}, err
	}
	defer done()
	ref, err := s.pickReference(ctx)
	if err != nil || ref == nil {
		return RefCheckDTO{Cancelled: err == nil}, err
	}
	img, err := renderImage(ctx, r.snap, masks, s.cloakProgress())
	if err != nil {
		if ctx.Err() != nil {
			return RefCheckDTO{Cancelled: true}, nil
		}
		return RefCheckDTO{}, s.redactError("check", err)
	}
	return s.scoreReference(r.snap, img, faces[faceIndex], ref)
}
