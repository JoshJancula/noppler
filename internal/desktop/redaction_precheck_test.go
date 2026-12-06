package desktop

import (
	"context"
	"image"
	"image/color"
	"path/filepath"
	"testing"

	"github.com/JoshJancula/noppler/internal/redact"
)

func precheckService(t *testing.T, pick func() string) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 120, 100, color.NRGBA{90, 90, 90, 255})
	ref := filepath.Join(dir, "other.png")
	writePhoto(t, ref, 50, 40, color.NRGBA{200, 10, 10, 255})
	s := newTestService(t, Dependencies{
		Dialogs: fakeDialogs{scrubFiles: []string{src}, openPhoto: func() string {
			if pick == nil {
				return ref
			}
			return pick()
		}},
		Events: &fakeEvents{},
	})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	return s, dto.SessionID
}

func stubRender(t *testing.T) *int {
	t.Helper()
	calls := new(int)
	old, oldCheck, oldCmp := renderImage, checkFaces, compareReference
	t.Cleanup(func() { renderImage, checkFaces, compareReference = old, oldCheck, oldCmp })
	renderImage = func(_ context.Context, s *redact.Snapshot, _ []redact.Mask, progress func(redact.CloakProgress)) (image.Image, error) {
		*calls++
		progress(redact.CloakProgress{Face: 1, Faces: 1, Step: 1, Steps: 2})
		return image.NewRGBA(image.Rect(0, 0, s.Width(), s.Height())), nil
	}
	checkFaces = func(*redact.Snapshot, image.Image) ([]redact.Face, []redact.FaceEffect, error) {
		return []redact.Face{{X: 15, Y: 15, Width: 20, Height: 20}, {X: 80, Y: 50, Width: 20, Height: 20}},
			[]redact.FaceEffect{{Found: true, Similarity: 0.1}, {Found: true, Similarity: 0.7, Match: true}}, nil
	}
	return calls
}

func TestCheckRedactionBeforeSaving(t *testing.T) {
	s, id := precheckService(t, nil)
	renders := stubRender(t)
	withPreview(t, func(context.Context, *redact.Snapshot, redact.Mask, func(redact.CloakProgress)) (redact.CloakPreview, error) {
		t.Fatal("the check computed a cloak itself instead of rendering through the engine's cache")
		return redact.CloakPreview{}, nil
	})
	box := RedactBox{X: 10, Y: 10, Width: 40, Height: 40, Style: "box", Opacity: 1, Blur: 0.1}
	got, err := s.CheckRedaction(id, []RedactBox{box})
	if err != nil || got.Cancelled {
		t.Fatalf("%+v %v", got, err)
	}
	if *renders != 1 || len(got.Faces) != 2 || got.Detector != "YuNet" || got.Recognizer != "SFace" || got.Threshold != redact.SFaceMatch {
		t.Fatalf("renders %d, %+v", *renders, got)
	}
	if f := got.Faces[0]; !f.Covered || f.Style != "box" || f.Match || len(f.Thumbnail) == 0 {
		t.Fatalf("covered %+v", f)
	}
	if f := got.Faces[1]; f.Covered || !f.Match {
		t.Fatalf("uncovered %+v", f)
	}
	ev := s.deps.Events.(*fakeEvents)
	if len(ev.progress) != 1 || ev.progress[0].Stage != "cloak" {
		t.Fatalf("progress %+v", ev.progress)
	}
	// A stale session and a box outside the photo are refused; the busy flag is free again.
	_, err = s.CheckRedaction("stale", nil)
	wantErr(t, err, "error.redact_session", nil)
	out := box
	out.Width = 900
	if _, err := s.CheckRedaction(id, []RedactBox{out}); err == nil {
		t.Fatal("box outside the photo accepted")
	}
	if _, err := s.CheckRedaction(id, []RedactBox{box}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRedactionCancelAndBusy(t *testing.T) {
	s, id := precheckService(t, nil)
	stubRender(t)
	box := RedactBox{X: 10, Y: 10, Width: 40, Height: 40, Style: "box", Opacity: 1, Blur: 0.1}
	renderImage = func(ctx context.Context, _ *redact.Snapshot, _ []redact.Mask, _ func(redact.CloakProgress)) (image.Image, error) {
		s.Cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	got, err := s.CheckRedaction(id, []RedactBox{box})
	if err != nil || !got.Cancelled || got.Faces != nil {
		t.Fatalf("%+v %v", got, err)
	}
	_, done, err := s.begin()
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	_, err = s.CheckRedaction(id, []RedactBox{box})
	wantErr(t, err, "error.busy", nil)
}

func TestCompareRedactionBeforeSaving(t *testing.T) {
	picked := ""
	s, id := precheckService(t, func() string { return picked })
	stubRender(t)
	box := RedactBox{X: 10, Y: 10, Width: 40, Height: 40, Style: "box", Opacity: 1, Blur: 0.1}
	var gotFace redact.Face
	var refSize image.Point
	compareReference = func(_ *redact.Snapshot, img image.Image, f redact.Face, ref *redact.Snapshot) (redact.RefEffect, error) {
		gotFace, refSize = f, image.Pt(ref.Width(), ref.Height())
		if img.Bounds().Dx() != 120 {
			t.Errorf("compared against an image of width %d", img.Bounds().Dx())
		}
		return redact.RefEffect{RefFound: true, Before: redact.FaceEffect{Found: true, Similarity: 0.6, Match: true}}, nil
	}
	// No check yet: no faces to name.
	_, err := s.CompareRedaction(id, []RedactBox{box}, 0)
	wantErr(t, err, "error.redact_check_unknown", nil)
	if _, err := s.CheckRedaction(id, []RedactBox{box}); err != nil {
		t.Fatal(err)
	}
	picked = filepath.Join(filepath.Dir(s.redaction.source), "other.png")
	got, err := s.CompareRedaction(id, []RedactBox{box}, 1)
	if err != nil || !got.RefFound || !got.Before.Match || got.After.Found || got.Cancelled {
		t.Fatalf("%+v %v", got, err)
	}
	if gotFace.X != 80 || refSize != image.Pt(50, 40) {
		t.Fatalf("face %+v ref %v", gotFace, refSize)
	}
	if _, err := s.CompareRedaction(id, []RedactBox{box}, 5); err == nil {
		t.Fatal("face index out of range accepted")
	}
	picked = ""
	got, err = s.CompareRedaction(id, []RedactBox{box}, 0)
	if err != nil || !got.Cancelled || got.RefFound {
		t.Fatalf("dismissed: %+v %v", got, err)
	}
}
