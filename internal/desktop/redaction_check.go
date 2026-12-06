package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // decode the saved copy
	_ "image/png"  // decode the saved copy
	"io/fs"
	"log/slog"
	"time"

	"github.com/JoshJancula/noppler/internal/redact"
)

// Model names shown next to the check, so the UI does not hardcode them.
const (
	faceDetectorName   = "YuNet"
	faceRecognizerName = "SFace"
)

// thumbEdge is the long side of a face thumbnail in the check, in pixels.
const thumbEdge = 64

// savedRedaction is what a saved copy was made from: the source photo and
// the masks that were applied, in photo pixels.
type savedRedaction struct {
	source string
	masks  []redact.Mask
	// faces are the original's faces from the last check, so a comparison
	// names a face by position and never takes a box from the UI.
	faces []redact.Face
}

func (s *Service) rememberSaved(path, source string, masks []redact.Mask) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.savedRedactions == nil {
		s.savedRedactions = map[string]savedRedaction{}
	}
	s.savedRedactions[path] = savedRedaction{source: source, masks: append([]redact.Mask(nil), masks...)}
}

// FaceCheckDTO is one face of the original photo and how a simulated upload
// of the saved copy scored it.
type FaceCheckDTO struct {
	// X, Y, Width, Height: the face in upright, full-resolution photo pixels.
	X      int
	Y      int
	Width  int
	Height int
	// Found: the face detector found this face in the uploaded copy.
	Found bool
	// Similarity is the recognition model's cosine similarity, 0 when not found.
	Similarity float64
	// Match: Found and Similarity at or above the threshold.
	Match bool
	// Thumbnail is a small JPEG of this face in the original, for the list.
	// Empty when it could not be made.
	Thumbnail []byte
	// Covered: a redaction box was over this face's centre. The rest describe
	// that box and are empty when Covered is false.
	Covered   bool
	Style     string
	Opacity   float64
	Blur      float64
	Level     string
	FaintBlur bool
}

// RedactCheckDTO is the recognition check of one saved copy.
type RedactCheckDTO struct {
	// Cancelled is true when Cancel stopped a check made before saving;
	// nothing else is set.
	Cancelled bool
	// PhotoWidth and PhotoHeight are the photo's size, the frame of the face boxes.
	PhotoWidth  int
	PhotoHeight int
	// Faces are the faces found in the original, in detection order.
	Faces []FaceCheckDTO
	// Detector finds faces, Recognizer matches them; Threshold is the
	// similarity at or above which the recognizer takes two faces as one person.
	Detector   string
	Recognizer string
	Threshold  float64
}

// checkFaces finds the original's faces and scores each against the saved
// image. A package variable so tests need no models or photos.
var checkFaces = func(original *redact.Snapshot, saved image.Image) ([]redact.Face, []redact.FaceEffect, error) {
	faces := original.Faces(redact.CheckDetect)
	if len(faces) == 0 {
		return nil, nil, nil
	}
	eff, err := original.Effectiveness(saved, faces)
	return faces, eff, err
}

// CheckRedactionSaved runs the recognition check on a copy this app saved
// (path as returned by ExportRedaction): the original's faces are found, then
// each is looked for in the saved copy after a simulated upload. It takes a
// second or more per face, so it is a call of its own and not part of the
// save. It works on a copy from earlier in the session even after another
// photo was opened. One test model is not a guarantee about any other.
func (s *Service) CheckRedactionSaved(path string) (RedactCheckDTO, error) {
	s.mu.Lock()
	rec, ok := s.savedRedactions[path]
	s.mu.Unlock()
	if !ok {
		return RedactCheckDTO{}, s.errorf("error.redact_check_unknown")
	}
	start := time.Now()
	original, saved, err := s.loadPair(rec, path)
	if err != nil {
		return RedactCheckDTO{}, err
	}
	faces, effects, err := s.scoreFaces(original, saved)
	if err != nil {
		return RedactCheckDTO{}, err
	}
	dto := buildCheck(original, faces, effects, rec.masks)
	s.mu.Lock()
	rec.faces = faces
	s.savedRedactions[path] = rec
	s.mu.Unlock()
	slog.Info("redact check", "faces", len(faces), "ms", time.Since(start).Milliseconds())
	return dto, nil
}

// scoreFaces finds the original's faces and scores each against img (a saved
// copy, or the render of what a save would write).
func (s *Service) scoreFaces(original *redact.Snapshot, img image.Image) ([]redact.Face, []redact.FaceEffect, error) {
	faces, effects, err := checkFaces(original, img)
	if err != nil {
		return nil, nil, s.redactError("check", err)
	}
	if len(effects) != len(faces) {
		return nil, nil, s.redactError("check", fmt.Errorf("check returned %d results for %d faces", len(effects), len(faces)))
	}
	return faces, effects, nil
}

// buildCheck is the answer to a check: each face with its score, its
// thumbnail, and the first of masks that covered it.
func buildCheck(original *redact.Snapshot, faces []redact.Face, effects []redact.FaceEffect, masks []redact.Mask) RedactCheckDTO {
	dto := RedactCheckDTO{
		PhotoWidth:  original.Width(),
		PhotoHeight: original.Height(),
		Faces:       make([]FaceCheckDTO, len(faces)),
		Detector:    faceDetectorName,
		Recognizer:  faceRecognizerName,
		Threshold:   redact.SFaceMatch,
	}
	for i, f := range faces {
		dto.Faces[i] = faceCheck(f, effects[i], masks)
		face := redact.Rect{X: int(f.X), Y: int(f.Y), Width: int(f.Width), Height: int(f.Height)}
		if thumb, err := original.Thumbnail(face, thumbEdge); err == nil {
			dto.Faces[i].Thumbnail = thumb
		}
	}
	return dto
}

func decodeSnapshot(path string) (*redact.Snapshot, error) {
	data, err := redact.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return redact.Decode(context.Background(), data, redact.Options{})
}

// faceCheck joins a face, its score, and the first mask whose box holds the
// face's centre.
func faceCheck(f redact.Face, e redact.FaceEffect, masks []redact.Mask) FaceCheckDTO {
	out := FaceCheckDTO{
		X: int(f.X), Y: int(f.Y), Width: int(f.Width), Height: int(f.Height),
		Found: e.Found, Similarity: float64(e.Similarity), Match: e.Match,
	}
	cx, cy := f.X+f.Width/2, f.Y+f.Height/2
	for _, m := range masks {
		r := m.Rect
		if cx >= float64(r.X) && cx < float64(r.X+r.Width) && cy >= float64(r.Y) && cy < float64(r.Y+r.Height) {
			out.Covered = true
			out.Style, out.Opacity, out.Blur = string(m.Style), m.Opacity, m.Blur
			out.Level, out.FaintBlur = string(m.Level), m.FaintBlur
			break
		}
	}
	return out
}

// loadPair decodes the original and the saved copy, which share dimensions.
func (s *Service) loadPair(rec savedRedaction, path string) (*redact.Snapshot, image.Image, error) {
	original, err := decodeSnapshot(rec.source)
	if err != nil {
		return nil, nil, s.redactError("check", err)
	}
	data, err := redact.ReadFile(path)
	if err != nil {
		return nil, nil, s.redactError("check", err)
	}
	saved, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil, s.redactError("check", fmt.Errorf("%w: %v", redact.ErrCorrupt, err))
	}
	return original, saved, nil
}

// referenceError is redactError for the other photo: the file's path is kept
// out of the log and out of the message.
func (s *Service) referenceError(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		err = pe.Err
	}
	return s.redactError("reference", err)
}

// RefCheckDTO is one face compared with another photo of the same person.
type RefCheckDTO struct {
	// Cancelled: the photo dialog was dismissed; nothing else is set.
	Cancelled bool
	// RefFound: a face was found in the other photo.
	RefFound bool
	// Before is the original against the other photo, After the saved copy,
	// both after a simulated upload.
	Before RefScoreDTO
	After  RefScoreDTO
}

// RefScoreDTO is one comparison's score.
type RefScoreDTO struct {
	Found      bool
	Similarity float64
	Match      bool
}

func refScore(e redact.FaceEffect) RefScoreDTO {
	return RefScoreDTO{Found: e.Found, Similarity: float64(e.Similarity), Match: e.Match}
}

// compareReference scores a face against a reference photo. A package
// variable so tests need no models or photos.
var compareReference = func(original *redact.Snapshot, saved image.Image, face redact.Face, ref *redact.Snapshot) (redact.RefEffect, error) {
	return original.CompareReference(saved, face, ref)
}

// CompareRedactionReference asks, with a native dialog, for another photo of
// the person and scores one face of a saved copy (by its position in the last
// CheckRedactionSaved list) against it: did the model match the two photos
// before redaction, and does it after. The other photo is read into memory
// for this call only: it is not written, copied, logged, or added to history.
func (s *Service) CompareRedactionReference(savedPath string, faceIndex int) (RefCheckDTO, error) {
	s.mu.Lock()
	rec, ok := s.savedRedactions[savedPath]
	s.mu.Unlock()
	if !ok {
		return RefCheckDTO{}, s.errorf("error.redact_check_unknown")
	}
	if faceIndex < 0 || faceIndex >= len(rec.faces) {
		return RefCheckDTO{}, s.errorf("error.redact_check_unknown")
	}
	if s.deps.Dialogs == nil {
		return RefCheckDTO{}, s.errorf("error.dialogs")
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
	original, saved, err := s.loadPair(rec, savedPath)
	if err != nil {
		return RefCheckDTO{}, err
	}
	return s.scoreReference(original, saved, rec.faces[faceIndex], ref)
}

// pickReference asks, with the native dialog, for the other photo and
// decodes it in memory. It returns nil when the dialog was dismissed.
func (s *Service) pickReference(ctx context.Context) (*redact.Snapshot, error) {
	refPath, err := s.deps.Dialogs.OpenPhoto(ctx, s.locale())
	if err != nil || refPath == "" {
		return nil, err
	}
	data, err := redact.ReadFile(refPath)
	if err != nil {
		return nil, s.referenceError(err)
	}
	ref, err := redact.Decode(ctx, data, redact.Options{})
	if err != nil {
		return nil, s.referenceError(err)
	}
	return ref, nil
}

func (s *Service) scoreReference(original *redact.Snapshot, img image.Image, face redact.Face, ref *redact.Snapshot) (RefCheckDTO, error) {
	start := time.Now()
	eff, err := compareReference(original, img, face, ref)
	if err != nil {
		return RefCheckDTO{}, s.referenceError(err)
	}
	slog.Info("redact reference compare", "found", eff.RefFound, "before", eff.Before.Similarity, "after", eff.After.Similarity, "after_found", eff.After.Found, "ms", time.Since(start).Milliseconds())
	return RefCheckDTO{RefFound: eff.RefFound, Before: refScore(eff.Before), After: refScore(eff.After)}, nil
}
