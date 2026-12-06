package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/JoshJancula/noppler/internal/history"
	"github.com/JoshJancula/noppler/internal/i18n"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/JoshJancula/noppler/internal/redact"
)

// RedactBox is a box in upright, full-resolution photo pixels, measured from
// the top-left (right and bottom edges exclusive), and how to hide what is
// under it.
type RedactBox struct {
	X      int
	Y      int
	Width  int
	Height int
	// Style is "box", "blur", or "cloak".
	Style string
	// Opacity of a black box, in (0, 1].
	Opacity float64
	// Blur strength: sigma as a fraction of the box width.
	Blur float64
	// Level is "light", "standard", or "strong" for a cloak; see
	// RedactionDTO.Levels. Empty for other styles.
	Level string
	// FaintBlur softens the face under a cloak before the cloak is computed.
	// Cloak boxes only.
	FaintBlur bool
	// Variant picks another cloak pattern of the same strength; 0 is the
	// default. Cloak boxes only.
	Variant int
}

func boxDTO(r redact.Rect) RedactBox {
	return RedactBox{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height, Style: string(redact.StyleBox), Opacity: 1, Blur: redact.DefaultBlur}
}

func (b RedactBox) mask() redact.Mask {
	return redact.Mask{
		Rect:      redact.Rect{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height},
		Style:     redact.Style(b.Style),
		Opacity:   b.Opacity,
		Blur:      b.Blur,
		Level:     redact.CloakLevel(b.Level),
		FaintBlur: b.FaintBlur,
		Variant:   b.Variant,
	}
}

// RedactLevelDTO is a cloak level the app offers.
type RedactLevelDTO struct {
	// ID is "light", "standard", or "strong".
	ID string
	// EstimateSeconds is roughly how long one face takes to cloak.
	EstimateSeconds int
}

// cloakEstimates are seconds per face for each level, in display order: the
// slowest face measured on an M1 Max (7, 14, and 18 s) rounded up for slower
// machines. A level missing from redact.CloakLevels is not offered.
var cloakEstimates = []struct {
	level   redact.CloakLevel
	seconds int
}{
	{redact.CloakLight, 10},
	{redact.CloakStandard, 20},
	{redact.CloakStrong, 25},
}

func cloakLevels() []RedactLevelDTO {
	out := make([]RedactLevelDTO, 0, len(cloakEstimates))
	for _, e := range cloakEstimates {
		if _, ok := redact.CloakLevels[e.level]; ok {
			out = append(out, RedactLevelDTO{ID: string(e.level), EstimateSeconds: e.seconds})
		}
	}
	return out
}

// RedactionDTO describes an opened photo. No path crosses the bridge: the
// photo is chosen by its index in the remembered file list, and later calls
// use SessionID.
type RedactionDTO struct {
	SessionID string
	// Name is the file name only, for display.
	Name   string
	Width  int
	Height int
	// Preview is a JPEG for display only (base64 over the bridge), at most
	// redact.PreviewEdge pixels on its longest edge.
	Preview       []byte
	PreviewWidth  int
	PreviewHeight int
	// Masks are the suggested boxes, in photo pixels.
	Masks []RedactBox
	// Detection is "suggestions", "none", or "unavailable".
	Detection string
	// OutputFormat is "jpeg" or "png". HEIC photos are saved as JPEG.
	OutputFormat string
	// Below these, the UI warns that recognition could likely still match
	// the face. They are measured, not enforced.
	BlurWarnBelow    float64
	OpacityWarnBelow float64
	// Levels are the cloak levels on offer, with a time estimate per face.
	Levels []RedactLevelDTO
	// FaintBlur is the blur strength under a cloak, as a fraction of the box
	// width, for the live preview.
	FaintBlur float64
	// SharingEdge is the long side, in pixels, of a copy saved with a cloak.
	// A photo already at or under it keeps its size.
	SharingEdge int
}

// RedactSavedDTO is a saved copy. Path is empty when the save dialog was
// cancelled or the save was (Cancelled). Preview is decoded from the file as written, so the UI shows
// exactly what was saved.
type RedactSavedDTO struct {
	Path string
	// Cancelled is true when Cancel stopped the save; nothing was written.
	Cancelled     bool
	Preview       []byte
	PreviewWidth  int
	PreviewHeight int
}

// redaction is the one open photo. source is kept only to suggest the output
// folder and name; exports read the snapshot.
type redaction struct {
	id     string
	source string
	snap   *redact.Snapshot
	// faces are the faces of the last CheckRedaction, so a comparison names
	// a face by position and never takes a box from the UI.
	faces []redact.Face
}

// OpenRedaction closes any open photo, then decodes the remembered file at
// index and suggests boxes over faces.
func (s *Service) OpenRedaction(index int) (RedactionDTO, error) {
	ctx, done, err := s.begin()
	if err != nil {
		return RedactionDTO{}, err
	}
	defer done()
	s.mu.Lock()
	s.redaction = nil
	if index < 0 || index >= len(s.files) {
		s.mu.Unlock()
		return RedactionDTO{}, fmt.Errorf("file index out of range")
	}
	path := s.files[index].input
	s.mu.Unlock()

	start := time.Now()
	data, err := redact.ReadFile(path)
	if err != nil {
		return RedactionDTO{}, s.redactError("open", err)
	}
	snap, err := redact.Decode(ctx, data, redact.Options{})
	if err != nil {
		return RedactionDTO{}, s.redactError("open", err)
	}
	decoded := time.Now()
	boxes, status := snap.Suggest(redact.DefaultDetect)
	detected := time.Now()
	preview, pw, ph, err := snap.Preview()
	if err != nil {
		return RedactionDTO{}, s.redactError("open", err)
	}

	r := &redaction{id: rand.Text(), source: path, snap: snap}
	s.setRedaction(r)
	slog.Info("redact open", "format", snap.Source(), "width", snap.Width(), "height", snap.Height(),
		"suggestions", len(boxes), "detection", status,
		"decode_ms", decoded.Sub(start).Milliseconds(), "detect_ms", detected.Sub(decoded).Milliseconds())

	dto := RedactionDTO{
		SessionID:        r.id,
		Name:             filepath.Base(path),
		Width:            snap.Width(),
		Height:           snap.Height(),
		Preview:          preview,
		PreviewWidth:     pw,
		PreviewHeight:    ph,
		Masks:            make([]RedactBox, 0, len(boxes)),
		Detection:        string(status),
		OutputFormat:     string(snap.Output()),
		BlurWarnBelow:    redact.BlurWarnBelow,
		OpacityWarnBelow: redact.OpacityWarnBelow,
		Levels:           cloakLevels(),
		FaintBlur:        redact.FaintBlur,
		SharingEdge:      redact.SharingEdge,
	}
	for _, b := range boxes {
		dto.Masks = append(dto.Masks, boxDTO(b))
	}
	return dto, nil
}

// ExportRedaction checks the session and boxes, asks where to save, and writes
// a new file without replacing any. It returns the saved copy, with an empty
// Path when the save dialog was cancelled, and Cancelled set when Cancel
// stopped a save in progress (nothing is written then). Cloaks take a while:
// progress is emitted as stage "cloak". The session stays open either way.
func (s *Service) ExportRedaction(sessionID string, masks []RedactBox) (RedactSavedDTO, error) {
	path, err := s.exportRedaction(sessionID, masks)
	if errors.Is(err, context.Canceled) {
		return RedactSavedDTO{Cancelled: true}, nil
	}
	if err != nil || path == "" {
		return RedactSavedDTO{}, err
	}
	saved := RedactSavedDTO{Path: path}
	preview, err := writtenPreview(path)
	if err != nil {
		// The file is saved and was verified before publishing; only the
		// preview is missing, so report the save and log the rest.
		slog.Warn("redact preview of saved copy failed", "err", err)
		return saved, nil
	}
	saved.Preview, saved.PreviewWidth, saved.PreviewHeight = preview.data, preview.w, preview.h
	return saved, nil
}

type previewImage struct {
	data []byte
	w, h int
}

// writtenPreview decodes the saved file itself, not the snapshot.
func writtenPreview(path string) (previewImage, error) {
	data, err := redact.ReadFile(path)
	if err != nil {
		return previewImage{}, err
	}
	snap, err := redact.Decode(context.Background(), data, redact.Options{})
	if err != nil {
		return previewImage{}, err
	}
	b, w, h, err := snap.Preview()
	return previewImage{b, w, h}, err
}

func (s *Service) exportRedaction(sessionID string, masks []RedactBox) (string, error) {
	if s.deps.Dialogs == nil {
		return "", s.errorf("error.dialogs")
	}
	ctx, done, err := s.begin()
	if err != nil {
		return "", err
	}
	defer done()

	s.mu.Lock()
	r := s.redaction
	s.mu.Unlock()
	if r == nil || sessionID == "" || r.id != sessionID {
		return "", s.errorf("error.redact_session")
	}
	if len(masks) == 0 {
		return "", s.errorf("redact.save_need_box")
	}
	rects := make([]redact.Mask, len(masks))
	for i, m := range masks {
		rects[i] = m.mask()
	}
	if err := redact.Validate(rects, r.snap.Width(), r.snap.Height()); err != nil {
		return "", err
	}

	dest, err := s.deps.Dialogs.SavePhoto(ctx, s.locale(), r.snap.DefaultOutput(r.source), string(r.snap.Output()))
	if err != nil || dest == "" {
		return "", err
	}
	if dest, err = r.snap.OutputPath(dest); err != nil {
		return "", s.redactError("export", err)
	}
	start := time.Now()
	written, err := r.snap.SaveContext(ctx, dest, rects, s.cloakProgress())
	if err != nil {
		if ctx.Err() != nil {
			return "", context.Canceled
		}
		return "", s.redactError("export", err)
	}
	slog.Info("redact export", "format", r.snap.Output(), "boxes", len(rects),
		"ms", time.Since(start).Milliseconds())
	s.rememberSaved(written, r.source, rects)
	_ = s.hist.Add(history.Entry{
		Input:      r.source,
		Output:     written,
		Action:     history.ActionRedact,
		Kind:       "image",
		DurationMs: time.Since(start).Milliseconds(),
	})
	return written, nil
}

// cloakProgress turns cloak steps into "cloak" progress events: Percent is
// overall across all faces, Item and Items say which face. Repeats are
// dropped.
func (s *Service) cloakProgress() func(redact.CloakProgress) {
	last := -1
	return func(p redact.CloakProgress) {
		if p.Steps <= 0 || p.Faces <= 0 {
			return
		}
		pct := ((p.Face-1)*p.Steps + p.Step) * 100 / (p.Faces * p.Steps)
		if pct == last {
			return
		}
		last = pct
		s.emitProgress(pipeline.Progress{Stage: "cloak", Percent: pct, Item: p.Face, Items: p.Faces})
	}
}

// CheckCloak reports, for each box, whether a face was found in it that a
// cloak can work on. It is cheap enough to call when a box becomes a cloak
// box or moves. Boxes that are invalid or outside the photo report false.
func (s *Service) CheckCloak(sessionID string, boxes []RedactBox) ([]bool, error) {
	s.mu.Lock()
	r := s.redaction
	s.mu.Unlock()
	if r == nil || sessionID == "" || r.id != sessionID {
		return nil, s.errorf("error.redact_session")
	}
	if len(boxes) > redact.MaxMasks {
		return nil, fmt.Errorf("%w: %d boxes, the limit is %d", redact.ErrMasks, len(boxes), redact.MaxMasks)
	}
	out := make([]bool, len(boxes))
	for i, b := range boxes {
		out[i] = r.snap.CanCloak(b.mask().Rect)
	}
	return out, nil
}

// CloseRedaction releases the open photo when sessionID matches it. A stale
// ID does nothing.
func (s *Service) CloseRedaction(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.redaction != nil && s.redaction.id == sessionID {
		s.redaction = nil
	}
}

func (s *Service) setRedaction(r *redaction) {
	s.mu.Lock()
	s.redaction = r
	s.mu.Unlock()
}

// redactKeys map redact errors to user-facing messages.
var redactKeys = []struct {
	err error
	key string
}{
	{redact.ErrFormat, "error.redact_format"},
	{redact.ErrCorrupt, "error.redact_corrupt"},
	{redact.ErrTooLarge, "error.redact_too_large"},
	{redact.ErrHEICUnsupported, "error.redact_heic_unsupported"},
	{redact.ErrHEICFFmpeg, "error.redact_heic_ffmpeg"},
	{os.ErrNotExist, "error.not_found"},
}

// redactError logs err and returns the message the user sees. Errors with no
// message of their own (a failed write, for example) are returned as they are.
func (s *Service) redactError(op string, err error) error {
	slog.Warn("redact "+op+" failed", "err", err)
	if ext, ok := errors.AsType[*redact.ExtensionError](err); ok {
		return errors.New(i18n.T(s.locale(), "error.redact_extension", map[string]string{"ext": ext.Want}))
	}
	if box, ok := errors.AsType[*redact.CloakBoxError](err); ok {
		key := "error.redact_cloak_noface"
		if errors.Is(box.Err, redact.ErrCloakFace) {
			key = "error.redact_cloak_small"
		}
		return errors.New(i18n.T(s.locale(), key, map[string]string{"n": strconv.Itoa(box.Index + 1)}))
	}
	for _, k := range redactKeys {
		if errors.Is(err, k.err) {
			return s.errorf(k.key)
		}
	}
	return err
}
