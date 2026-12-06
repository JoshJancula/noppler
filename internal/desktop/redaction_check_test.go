package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"path/filepath"
	"testing"

	"github.com/JoshJancula/noppler/internal/redact"
)

func TestFaceCheckMatchesBoxByCentre(t *testing.T) {
	masks := []redact.Mask{
		{Rect: redact.Rect{X: 0, Y: 0, Width: 50, Height: 50}, Style: redact.StyleBox, Opacity: 1},
		{Rect: redact.Rect{X: 100, Y: 100, Width: 80, Height: 80}, Style: redact.StyleCloak, Level: redact.CloakStandard, FaintBlur: true},
	}
	in := redact.Face{X: 110, Y: 110, Width: 40, Height: 40}
	got := faceCheck(in, redact.FaceEffect{Found: true, Similarity: 0.5, Match: true}, masks)
	if !got.Covered || got.Style != "cloak" || got.Level != "standard" || !got.FaintBlur || !got.Match || got.Similarity != 0.5 {
		t.Fatalf("%+v", got)
	}
	// The face overlaps the box but its centre is outside it.
	out := faceCheck(redact.Face{X: 40, Y: 0, Width: 40, Height: 40}, redact.FaceEffect{}, masks)
	if out.Covered || out.Style != "" {
		t.Fatalf("%+v", out)
	}
}

func TestCheckRedactionSaved(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 120, 100, color.NRGBA{90, 90, 90, 255})
	out := filepath.Join(dir, "out.png")
	calls := &saveCalls{answer: func() string { return out }}
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}, savePhoto: calls.fn}})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	boxes := []RedactBox{{X: 10, Y: 10, Width: 40, Height: 40, Style: "box", Opacity: 1, Blur: 0.1}}
	saved, err := s.ExportRedaction(dto.SessionID, boxes)
	if err != nil || saved.Path == "" {
		t.Fatalf("export: %+v %v", saved, err)
	}

	old := checkFaces
	t.Cleanup(func() { checkFaces = old })
	var sawSize image.Point
	checkFaces = func(o *redact.Snapshot, img image.Image) ([]redact.Face, []redact.FaceEffect, error) {
		sawSize = img.Bounds().Size()
		return []redact.Face{
				{X: 15, Y: 15, Width: 20, Height: 20},
				{X: 80, Y: 50, Width: 20, Height: 20},
			}, []redact.FaceEffect{
				{Found: true, Similarity: 0.1},
				{Found: true, Similarity: 0.7, Match: true},
			}, nil
	}
	got, err := s.CheckRedactionSaved(saved.Path)
	if err != nil {
		t.Fatal(err)
	}
	if sawSize != (image.Point{120, 100}) || got.PhotoWidth != 120 || got.PhotoHeight != 100 {
		t.Fatalf("size %v %+v", sawSize, got)
	}
	if got.Detector != "YuNet" || got.Recognizer != "SFace" || got.Threshold != redact.SFaceMatch {
		t.Fatalf("models %+v", got)
	}
	if len(got.Faces) != 2 {
		t.Fatalf("faces %+v", got.Faces)
	}
	if f := got.Faces[0]; !f.Covered || f.Style != "box" || f.Match {
		t.Fatalf("covered %+v", f)
	}
	for i, f := range got.Faces {
		if cfg, err := jpeg.DecodeConfig(bytes.NewReader(f.Thumbnail)); err != nil || max(cfg.Width, cfg.Height) > 64 {
			t.Fatalf("face %d thumbnail %+v %v", i, cfg, err)
		}
	}
	if f := got.Faces[1]; f.Covered || !f.Match || f.Similarity != float64(float32(0.7)) {
		t.Fatalf("uncovered %+v", f)
	}

	// A closed session still checks; a path the app did not write does not.
	s.CloseRedaction(dto.SessionID)
	if _, err := s.CheckRedactionSaved(saved.Path); err != nil {
		t.Fatal(err)
	}
	_, err = s.CheckRedactionSaved(src)
	wantErr(t, err, "error.redact_check_unknown", nil)
}

func TestCheckRedactionSavedNoFaces(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 60, 40, color.NRGBA{10, 10, 10, 255})
	out := filepath.Join(dir, "out.png")
	calls := &saveCalls{answer: func() string { return out }}
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}, savePhoto: calls.fn}})
	dto, _ := openFirst(t, s)
	saved, err := s.ExportRedaction(dto.SessionID, []RedactBox{{Width: 10, Height: 10, Style: "box", Opacity: 1, Blur: 0.1}})
	if err != nil {
		t.Fatal(err)
	}
	old := checkFaces
	t.Cleanup(func() { checkFaces = old })
	checkFaces = func(*redact.Snapshot, image.Image) ([]redact.Face, []redact.FaceEffect, error) { return nil, nil, nil }
	got, err := s.CheckRedactionSaved(saved.Path)
	if err != nil || got.Faces == nil || len(got.Faces) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestCompareRedactionReference(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 120, 100, color.NRGBA{90, 90, 90, 255})
	refPath := filepath.Join(dir, "other.png")
	writePhoto(t, refPath, 50, 40, color.NRGBA{200, 10, 10, 255})
	out := filepath.Join(dir, "out.png")
	calls := &saveCalls{answer: func() string { return out }}
	picked := refPath
	dialogs := fakeDialogs{scrubFiles: []string{src}, savePhoto: calls.fn, openPhoto: func() string { return picked }}
	s := newTestService(t, Dependencies{Dialogs: dialogs})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.ExportRedaction(dto.SessionID, []RedactBox{{X: 10, Y: 10, Width: 40, Height: 40, Style: "box", Opacity: 1, Blur: 0.1}})
	if err != nil {
		t.Fatal(err)
	}

	oldCheck, oldCmp := checkFaces, compareReference
	t.Cleanup(func() { checkFaces, compareReference = oldCheck, oldCmp })
	faces := []redact.Face{{X: 15, Y: 15, Width: 20, Height: 20}, {X: 80, Y: 50, Width: 20, Height: 20}}
	checkFaces = func(*redact.Snapshot, image.Image) ([]redact.Face, []redact.FaceEffect, error) {
		return faces, make([]redact.FaceEffect, 2), nil
	}
	var gotFace redact.Face
	var refSize image.Point
	compareReference = func(_ *redact.Snapshot, _ image.Image, f redact.Face, ref *redact.Snapshot) (redact.RefEffect, error) {
		gotFace, refSize = f, image.Pt(ref.Width(), ref.Height())
		return redact.RefEffect{RefFound: true, Before: redact.FaceEffect{Found: true, Similarity: 0.6, Match: true}}, nil
	}

	// Before any check there are no faces to name.
	_, err = s.CompareRedactionReference(saved.Path, 0)
	wantErr(t, err, "error.redact_check_unknown", nil)
	if _, err := s.CheckRedactionSaved(saved.Path); err != nil {
		t.Fatal(err)
	}
	got, err := s.CompareRedactionReference(saved.Path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if gotFace != faces[1] || refSize != image.Pt(50, 40) {
		t.Fatalf("face %+v ref %v", gotFace, refSize)
	}
	if !got.RefFound || !got.Before.Match || got.After.Found || got.Cancelled {
		t.Fatalf("%+v", got)
	}
	if _, err := s.CompareRedactionReference(saved.Path, 2); err == nil {
		t.Fatal("face index out of range accepted")
	}
	if _, err := s.CompareRedactionReference(refPath, 0); err == nil {
		t.Fatal("unrecorded path accepted")
	}

	picked = ""
	got, err = s.CompareRedactionReference(saved.Path, 0)
	if err != nil || !got.Cancelled || got.RefFound {
		t.Fatalf("dismissed: %+v %v", got, err)
	}
}
