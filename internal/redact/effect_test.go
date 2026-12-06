package redact

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"
)

// stubFinder stands in for detection on the generated photos, which hold no
// real face: it reports the face at want (scaled to the search image) when
// ok, as YuNet would, both for a search in a box and for a whole photo.
func stubFinder(t *testing.T, want Face, full image.Rectangle, ok bool) {
	t.Helper()
	oldFind, oldList := findFace, listFaces
	t.Cleanup(func() { findFace, listFaces = oldFind, oldList })
	findFace = func(s *Snapshot, _ Rect) (Face, bool) {
		if !ok {
			return Face{}, false
		}
		k := float64(s.Width()) / float64(full.Dx())
		f := Face{X: want.X * k, Y: want.Y * k, Width: want.Width * k, Height: want.Height * k}
		for i, p := range want.Landmarks {
			f.Landmarks[i] = [2]float64{p[0] * k, p[1] * k}
		}
		return f, true
	}
	listFaces = func(s *Snapshot, _ DetectParams) []Face {
		if f, ok := findFace(s, Rect{}); ok {
			return []Face{f}
		}
		return nil
	}
}

func TestEffectivenessOriginalMatchesItself(t *testing.T) {
	for _, size := range [][2]int{{640, 480}, {2400, 1800}} {
		snap, face := cloakFixture(size[0], size[1])
		stubFinder(t, face, snap.img.Bounds(), true)
		saved := image.NewRGBA(image.Rect(0, 0, size[0], size[1]))
		draw.Draw(saved, saved.Bounds(), snap.img, image.Point{}, draw.Src)
		got, err := snap.Effectiveness(saved, []Face{face})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%v: similarity %.3f", size, got[0].Similarity)
		if !got[0].Found || !got[0].Match || got[0].Similarity < 0.9 {
			t.Fatalf("%v: untouched photo gave %+v", size, got[0])
		}
	}
}

func TestEffectivenessBlackBoxDoesNotMatch(t *testing.T) {
	snap, face := cloakFixture(640, 480)
	stubFinder(t, face, snap.img.Bounds(), true)
	saved := image.NewRGBA(image.Rect(0, 0, 640, 480))
	draw.Draw(saved, saved.Bounds(), snap.img, image.Point{}, draw.Src)
	box := image.Rect(int(face.X), int(face.Y), int(face.X+face.Width), int(face.Y+face.Height))
	draw.Draw(saved, box, image.NewUniform(color.Black), image.Point{}, draw.Src)
	got, err := snap.Effectiveness(saved, []Face{face})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("similarity %.3f", got[0].Similarity)
	if got[0].Match {
		t.Fatalf("black-boxed face still matches: %+v", got[0])
	}
}

func TestEffectivenessNotFound(t *testing.T) {
	snap, face := cloakFixture(640, 480)
	stubFinder(t, face, snap.img.Bounds(), false)
	got, err := snap.Effectiveness(snap.img, []Face{face})
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != (FaceEffect{}) {
		t.Fatalf("a face the detector cannot find gave %+v", got[0])
	}
}

func TestEffectivenessOneResultPerFace(t *testing.T) {
	snap, face := cloakFixture(640, 480)
	stubFinder(t, face, snap.img.Bounds(), true)
	saved := image.NewRGBA(image.Rect(0, 0, 640, 480))
	draw.Draw(saved, saved.Bounds(), snap.img, image.Point{}, draw.Src)
	off := Face{Landmarks: [5][2]float64{{-900, -900}, {-800, -900}, {-850, -850}, {-880, -800}, {-820, -800}}}
	for _, faces := range [][]Face{nil, {face}, {face, off, face}} {
		got, err := snap.Effectiveness(saved, faces)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(faces) {
			t.Fatalf("%d faces gave %d results", len(faces), len(got))
		}
		for _, e := range got {
			if math.IsNaN(float64(e.Similarity)) {
				t.Fatal("NaN similarity")
			}
		}
	}
}

func TestEffectivenessSizeMismatch(t *testing.T) {
	snap, face := cloakFixture(640, 480)
	if _, err := snap.Effectiveness(image.NewRGBA(image.Rect(0, 0, 320, 240)), []Face{face}); err == nil {
		t.Fatal("mismatched size accepted")
	}
}

// alignedCrop copies only the part of the photo it reads; the result must
// equal a warp of the whole photo.
func TestAlignedCropMatchesFullWarp(t *testing.T) {
	snap, face := cloakFixture(640, 480)
	img := snap.img.(*image.RGBA)
	full := newTensor(3, 480, 640)
	for i := range 640 * 480 {
		for c := range 3 {
			full.d[c*640*480+i] = float32(img.Pix[4*i+c]) / 255
		}
	}
	want := gather(warpTaps(similarity(face.Landmarks, arcTemplate), 640, 480, sfaceSize), full, sfaceSize)
	got := alignedCrop(img, face.Landmarks)
	for i := range want.d {
		if math.Abs(float64(got.d[i]-want.d[i])) > 1e-5 {
			t.Fatalf("value %d: got %v, want %v", i, got.d[i], want.d[i])
		}
	}
}

func TestCompareReference(t *testing.T) {
	snap, face := cloakFixture(640, 480)
	stubFinder(t, face, snap.img.Bounds(), true)
	saved := image.NewRGBA(image.Rect(0, 0, 640, 480))
	draw.Draw(saved, saved.Bounds(), snap.img, image.Point{}, draw.Src)
	ref, _ := cloakFixture(640, 480)
	got, err := snap.CompareReference(saved, face, ref)
	if err != nil {
		t.Fatal(err)
	}
	// The stub finds the same face in the reference, so the untouched copy
	// must match it as well as the original does.
	if !got.RefFound || !got.Before.Match || !got.After.Match {
		t.Fatalf("got %+v", got)
	}
	if math.Abs(float64(got.Before.Similarity-got.After.Similarity)) > 0.05 {
		t.Fatalf("before %v and after %v differ for an untouched copy", got.Before.Similarity, got.After.Similarity)
	}

	box := image.Rect(int(face.X), int(face.Y), int(face.X+face.Width), int(face.Y+face.Height))
	draw.Draw(saved, box, image.NewUniform(color.Black), image.Point{}, draw.Src)
	if got, _ = snap.CompareReference(saved, face, ref); got.After.Match {
		t.Fatalf("black-boxed face matches the reference: %+v", got)
	}
}

func TestCompareReferenceNoFace(t *testing.T) {
	snap, face := cloakFixture(640, 480)
	stubFinder(t, face, snap.img.Bounds(), false)
	got, err := snap.CompareReference(snap.img, face, snap)
	if err != nil {
		t.Fatal(err)
	}
	if got != (RefEffect{}) {
		t.Fatalf("no face in the reference gave %+v", got)
	}
}

func TestEffectivenessSharingCopy(t *testing.T) {
	snap, face := cloakFixture(2400, 1800)
	stubFinder(t, face, snap.img.Bounds(), true)
	w, h := snap.sharingSize()
	got, err := snap.Effectiveness(snap.shrunk(w, h), []Face{face})
	if err != nil {
		t.Fatal(err)
	}
	if !got[0].Match || got[0].Similarity < 0.9 {
		t.Fatalf("untouched sharing copy gave %+v", got[0])
	}
}

func TestFacesFiltersAndDeduplicates(t *testing.T) {
	snap := cloakSnap(t)
	old := findFace
	t.Cleanup(func() { findFace = old })
	// Every suggestion refines to one of two faces; the second scores under
	// the check's bar.
	calls := 0
	findFace = func(_ *Snapshot, _ Rect) (Face, bool) {
		calls++
		if calls%2 == 1 {
			return Face{X: 10, Y: 10, Width: 50, Height: 60, Score: 0.9}, true
		}
		return Face{X: 100, Y: 10, Width: 50, Height: 60, Score: 0.71}, true
	}
	oldSuggest := suggestBoxes
	t.Cleanup(func() { suggestBoxes = oldSuggest })
	suggestBoxes = func(*Snapshot, DetectParams) ([]Rect, Status) {
		return []Rect{{X: 1, Y: 1, Width: 5, Height: 5}, {X: 2, Y: 2, Width: 5, Height: 5}, {X: 3, Y: 3, Width: 5, Height: 5}, {X: 4, Y: 4, Width: 5, Height: 5}}, StatusSuggestions
	}
	if got := snap.Faces(CheckDetect); len(got) != 1 || got[0].X != 10 {
		t.Fatalf("check faces %+v", got)
	}
	calls = 0
	if got := snap.Faces(DefaultDetect); len(got) != 2 {
		t.Fatalf("default faces %+v", got)
	}
}
