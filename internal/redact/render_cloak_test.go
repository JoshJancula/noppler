package redact

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// fakeCloak replaces face detection and the cloak engine for the test: any
// box holds a face filling it, and the "cloak" adds a constant to a patch,
// recording what the working snapshot looked like when it was asked.
type fakeCloak struct {
	seen  []uint8 // pixel (seenX, seenY) of the working snapshot, per call
	seeds []uint64
	steps int
}

const seenX, seenY = 100, 80

func useFakeCloak(t *testing.T, noFace func(Rect) bool) *fakeCloak {
	t.Helper()
	f := &fakeCloak{steps: 3}
	oldFind, oldCloak := findFace, computeCloak
	t.Cleanup(func() { findFace, computeCloak = oldFind, oldCloak })
	findFace = func(_ *Snapshot, r Rect) (Face, bool) {
		if noFace != nil && noFace(r) {
			return Face{}, false
		}
		return Face{X: float64(r.X), Y: float64(r.Y), Width: float64(r.Width), Height: float64(r.Height)}, true
	}
	computeCloak = func(s *Snapshot, ctx context.Context, face Face, p CloakParams, progress func(int, int)) (cloakDelta, error) {
		pix, stride, bpp := raster(s.img)
		f.seen = append(f.seen, pix[seenY*stride+seenX*bpp])
		f.seeds = append(f.seeds, p.Seed)
		for i := 1; i <= f.steps; i++ {
			if err := ctx.Err(); err != nil {
				return cloakDelta{}, err
			}
			if progress != nil {
				progress(i, f.steps)
			}
		}
		rect := image.Rect(int(face.X), int(face.Y), int(face.X)+4, int(face.Y)+4)
		d := make([]float32, rect.Dx()*rect.Dy())
		for i := range d {
			d[i] = 10.0 / 255
		}
		return cloakDelta{rect: rect, d: d}, nil
	}
	return f
}

func cloakSnap(t *testing.T) *Snapshot {
	t.Helper()
	return decode(t, encodePNG(t, noise(200, 160, false)))
}

func pixelAt(t *testing.T, img image.Image, x, y int) uint8 {
	t.Helper()
	pix, stride, bpp := raster(img)
	return pix[y*stride+x*bpp]
}

func TestValidateCloak(t *testing.T) {
	r := Rect{X: 10, Y: 10, Width: 60, Height: 60}
	ok := []Mask{
		{Rect: r, Style: StyleCloak, Level: CloakLight},
		{Rect: r, Style: StyleCloak, Level: CloakStandard, FaintBlur: true},
	}
	if err := Validate(ok, 200, 160); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Mask{
		"no level":      {Rect: r, Style: StyleCloak},
		"unknown level": {Rect: r, Style: StyleCloak, Level: "extreme"},
		"faint on box":  {Rect: r, Style: StyleBox, Opacity: 1, FaintBlur: true},
		"faint on blur": {Rect: r, Style: StyleBlur, Blur: DefaultBlur, FaintBlur: true},
	}
	for name, m := range bad {
		if err := Validate([]Mask{m}, 200, 160); !errors.Is(err, ErrMasks) {
			t.Fatalf("%s: got %v, want ErrMasks", name, err)
		}
	}
	if err := Validate([]Mask{{Rect: Rect{X: 190, Y: 0, Width: 60, Height: 60}, Style: StyleCloak, Level: CloakLight}}, 200, 160); !errors.Is(err, ErrMasks) {
		t.Fatalf("cloak box outside the photo: got %v", err)
	}
}

func TestCloakRenderOrder(t *testing.T) {
	f := useFakeCloak(t, nil)
	s := cloakSnap(t)
	// The faint blur changes the pixel the engine sees; the plain cloak does not.
	cloakBox := Rect{X: 20, Y: 20, Width: 160, Height: 120}
	plain := []Mask{{Rect: cloakBox, Style: StyleCloak, Level: CloakLight}}
	blurred := []Mask{{Rect: cloakBox, Style: StyleCloak, Level: CloakLight, FaintBlur: true}}
	if _, err := s.RenderContext(context.Background(), plain, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenderContext(context.Background(), blurred, nil); err != nil {
		t.Fatal(err)
	}
	orig := pixelAt(t, s.img, seenX, seenY)
	if f.seen[0] != orig {
		t.Fatalf("plain cloak saw %d, want the original %d", f.seen[0], orig)
	}
	if f.seen[1] == orig {
		t.Fatalf("faint blur not applied before the cloak: engine saw the original pixel %d", orig)
	}

	// Cloaks are added after every cloak is computed and before box masks,
	// so a box over a cloaked patch stays black, and the cloak lands on the
	// blurred pixels.
	img, err := s.masked([]Mask{
		{Rect: Rect{X: 0, Y: 0, Width: 8, Height: 8}, Style: StyleBox, Opacity: 1},
		{Rect: Rect{X: 20, Y: 20, Width: 60, Height: 60}, Style: StyleCloak, Level: CloakLight},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := pixelAt(t, img, 1, 1); got != 0 {
		t.Fatalf("box under a cloak: pixel %d, want 0", got)
	}
	if got, want := pixelAt(t, img, 21, 21), pixelAt(t, s.img, 21, 21); int(got) != min(int(want)+10, 255) {
		t.Fatalf("cloak at (21,21): got %d, want %d", got, min(int(want)+10, 255))
	}
}

func TestCloakSeedsAndProgress(t *testing.T) {
	f := useFakeCloak(t, nil)
	s := cloakSnap(t)
	masks := []Mask{
		{Rect: Rect{X: 0, Y: 0, Width: 50, Height: 50}, Style: StyleBox, Opacity: 1},
		{Rect: Rect{X: 60, Y: 0, Width: 50, Height: 50}, Style: StyleCloak, Level: CloakLight},
		{Rect: Rect{X: 120, Y: 0, Width: 50, Height: 50}, Style: StyleCloak, Level: CloakStandard},
	}
	var got []CloakProgress
	a, err := s.RenderContext(context.Background(), masks, func(p CloakProgress) { got = append(got, p) })
	if err != nil {
		t.Fatal(err)
	}
	want := []CloakProgress{
		{1, 2, 1, 3}, {1, 2, 2, 3}, {1, 2, 3, 3},
		{2, 2, 1, 3}, {2, 2, 2, 3}, {2, 2, 3, 3},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d progress calls, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("progress %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	if f.seeds[0] == f.seeds[1] {
		t.Fatalf("two boxes share seed %v", f.seeds[0])
	}
	// A box keeps its seed wherever it sits in the list, so its preview
	// matches the save.
	first := f.seeds
	f.seeds = nil
	// A fresh copy of the photo, so nothing comes from the cache.
	if _, err := cloakSnap(t).Render([]Mask{masks[2], masks[1]}); err != nil {
		t.Fatal(err)
	}
	if f.seeds[0] != first[1] || f.seeds[1] != first[0] {
		t.Fatalf("seeds %v reordered gave %v", first, f.seeds)
	}
	b, err := s.Render(masks)
	if err != nil || string(a) != string(b) {
		t.Fatalf("same masks must repeat (err %v)", err)
	}
}

func TestCloakNoFaceNamesTheBox(t *testing.T) {
	useFakeCloak(t, func(r Rect) bool { return r.X == 120 })
	s := cloakSnap(t)
	masks := []Mask{
		{Rect: Rect{X: 60, Y: 0, Width: 50, Height: 50}, Style: StyleCloak, Level: CloakLight},
		{Rect: Rect{X: 120, Y: 0, Width: 50, Height: 50}, Style: StyleCloak, Level: CloakLight},
	}
	_, err := s.Render(masks)
	var box *CloakBoxError
	if !errors.As(err, &box) || box.Index != 1 || !errors.Is(err, ErrNoFace) {
		t.Fatalf("got %v, want a CloakBoxError for index 1 wrapping ErrNoFace", err)
	}
}

func TestCloakTooSmallNamesTheBox(t *testing.T) {
	useFakeCloak(t, nil)
	computeCloak = func(*Snapshot, context.Context, Face, CloakParams, func(int, int)) (cloakDelta, error) {
		return cloakDelta{}, ErrCloakFace
	}
	s := cloakSnap(t)
	_, err := s.Render([]Mask{{Rect: Rect{X: 60, Y: 0, Width: 50, Height: 50}, Style: StyleCloak, Level: CloakLight}})
	var box *CloakBoxError
	if !errors.As(err, &box) || box.Index != 0 || !errors.Is(err, ErrCloakFace) {
		t.Fatalf("got %v", err)
	}
}

func TestCloakCancelWritesNothing(t *testing.T) {
	useFakeCloak(t, nil)
	s := cloakSnap(t)
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	dest := filepath.Join(dir, "out.png")
	masks := []Mask{{Rect: Rect{X: 60, Y: 0, Width: 50, Height: 50}, Style: StyleCloak, Level: CloakLight}}
	_, err := s.SaveContext(ctx, dest, masks, func(p CloakProgress) {
		if p.Step == 2 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("cancelled save left %d files", len(entries))
	}
}

func TestCanCloak(t *testing.T) {
	useFakeCloak(t, func(r Rect) bool { return r.X == 120 })
	s := cloakSnap(t)
	cases := []struct {
		r    Rect
		want bool
	}{
		{Rect{X: 60, Y: 0, Width: 50, Height: 50}, true},
		{Rect{X: 120, Y: 0, Width: 50, Height: 50}, false},
		{Rect{X: 60, Y: 0, Width: 10, Height: 10}, false},
		{Rect{X: 190, Y: 0, Width: 50, Height: 50}, false},
	}
	for _, c := range cases {
		if got := s.CanCloak(c.r); got != c.want {
			t.Fatalf("%+v: got %v, want %v", c.r, got, c.want)
		}
	}
}

func TestCloakSavesSharingCopy(t *testing.T) {
	useFakeCloak(t, nil)
	snap := decode(t, encodePNG(t, noise(2400, 1600, false)))
	cloak := []Mask{{Rect: Rect{X: 1200, Y: 400, Width: 400, Height: 500}, Style: StyleCloak, Level: CloakLight}}
	box := []Mask{{Rect: Rect{X: 1200, Y: 400, Width: 400, Height: 500}, Style: StyleBox, Opacity: 1}}
	for _, c := range []struct {
		name  string
		masks []Mask
		w, h  int
	}{{"cloak", cloak, SharingEdge, 720}, {"box", box, 2400, 1600}, {"cloak and box", append(cloak, box...), SharingEdge, 720}} {
		if w, h := snap.OutputSize(c.masks); w != c.w || h != c.h {
			t.Fatalf("%s: OutputSize %dx%d, want %dx%d", c.name, w, h, c.w, c.h)
		}
		data, err := snap.Render(c.masks)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != c.w || cfg.Height != c.h {
			t.Fatalf("%s: saved %dx%d (%v), want %dx%d", c.name, cfg.Width, cfg.Height, err, c.w, c.h)
		}
	}
	// A photo already at or under the sharing size keeps its size.
	small := cloakSnap(t)
	if w, h := small.OutputSize(cloak[:0:0]); w != 200 || h != 160 {
		t.Fatalf("small photo %dx%d", w, h)
	}
}

func TestSharingCopyScalesMasks(t *testing.T) {
	snap := decode(t, encodePNG(t, noise(2160, 1440, false)))
	masks := []Mask{{Rect: Rect{X: 2000, Y: 1300, Width: 160, Height: 140}, Style: StyleCloak, Level: CloakLight}}
	small, scaled := snap.forMasks(masks)
	if small.Width() != SharingEdge || small.Height() != 720 {
		t.Fatalf("sharing copy %dx%d", small.Width(), small.Height())
	}
	if got := scaled[0].Rect; got != (Rect{X: 1000, Y: 650, Width: 80, Height: 70}) {
		t.Fatalf("scaled box %+v", got)
	}
	if masks[0].X != 2000 {
		t.Fatal("forMasks changed the caller's masks")
	}
	if err := Validate(scaled, small.Width(), small.Height()); err != nil {
		t.Fatal(err)
	}
}

func TestShrunkKeepsTransparency(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			if x < 20 {
				img.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
			}
		}
	}
	got := (&Snapshot{img: img}).shrunk(4, 2)
	if a := got.RGBAAt(0, 0).A; a != 255 {
		t.Fatalf("opaque half alpha %d", a)
	}
	if c := got.RGBAAt(3, 1); c.A != 0 || c.R != 0 {
		t.Fatalf("transparent half %+v", c)
	}
	if c := got.RGBAAt(0, 1); c.R != 255 {
		t.Fatalf("opaque red became %+v", c)
	}
}

func TestPreviewCloak(t *testing.T) {
	f := useFakeCloak(t, nil)
	snap := decode(t, encodePNG(t, noise(2160, 1440, false)))
	m := Mask{Rect: Rect{X: 800, Y: 400, Width: 400, Height: 500}, Style: StyleCloak, Level: CloakLight}
	var calls int
	p, err := snap.PreviewCloak(context.Background(), m, func(CloakProgress) { calls++ })
	if err != nil {
		t.Fatal(err)
	}
	if calls != f.steps {
		t.Fatalf("%d progress calls", calls)
	}
	// The box is 200x250 in the 1080 px copy; the view adds half its width
	// on each side.
	for name, data := range map[string][]byte{"before": p.Before, "after": p.After, "change": p.Change} {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != 400 || cfg.Height != 450 {
			t.Fatalf("%s: %dx%d (%v)", name, cfg.Width, cfg.Height, err)
		}
	}
	if p.Region != (Rect{X: 600, Y: 200, Width: 800, Height: 900}) {
		t.Fatalf("region %+v", p.Region)
	}
	if bytes.Equal(p.Before, p.After) {
		t.Fatal("preview shows no change")
	}
	// The fake cloak adds 10 levels to a 4x4 patch at the box corner (200,
	// 200 in the copy, 100,100 in the crop); the change shows it magnified
	// and is black away from it.
	change, err := jpeg.Decode(bytes.NewReader(p.Change))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := change.At(101, 101).RGBA(); r>>8 < 50 {
		t.Fatalf("changed patch shows %d", r>>8)
	}
	if r, _, _, _ := change.At(300, 300).RGBA(); r>>8 > 8 {
		t.Fatalf("unchanged area shows %d", r>>8)
	}
}

func TestPreviewCloakRejects(t *testing.T) {
	useFakeCloak(t, nil)
	snap := cloakSnap(t)
	r := Rect{X: 10, Y: 10, Width: 60, Height: 60}
	if _, err := snap.PreviewCloak(context.Background(), Mask{Rect: r, Style: StyleBox, Opacity: 1}, nil); !errors.Is(err, ErrMasks) {
		t.Fatalf("box: %v", err)
	}
	if _, err := snap.PreviewCloak(context.Background(), Mask{Rect: r, Style: StyleCloak}, nil); !errors.Is(err, ErrMasks) {
		t.Fatalf("no level: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := snap.PreviewCloak(ctx, Mask{Rect: r, Style: StyleCloak, Level: CloakLight}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestCloakCacheReusesWork(t *testing.T) {
	f := useFakeCloak(t, nil)
	snap := decode(t, encodePNG(t, noise(2160, 1440, false)))
	a := Mask{Rect: Rect{X: 800, Y: 400, Width: 400, Height: 500}, Style: StyleCloak, Level: CloakLight}
	b := Mask{Rect: Rect{X: 100, Y: 100, Width: 300, Height: 300}, Style: StyleCloak, Level: CloakStandard}
	if _, err := snap.PreviewCloak(context.Background(), a, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := snap.Render([]Mask{b, a}); err != nil {
		t.Fatal(err)
	}
	if len(f.seeds) != 2 {
		t.Fatalf("%d cloaks computed for a preview then a save of two boxes, want 2", len(f.seeds))
	}
	// Another pattern for a is new work with a new seed.
	a2 := a
	a2.Variant = 1
	if _, err := snap.Render([]Mask{b, a2}); err != nil {
		t.Fatal(err)
	}
	if len(f.seeds) != 3 || f.seeds[2] == f.seeds[0] {
		t.Fatalf("seeds %v", f.seeds)
	}
}

func TestCloakCacheConcurrentAndCancel(t *testing.T) {
	f := useFakeCloak(t, nil)
	snap := decode(t, encodePNG(t, noise(800, 600, false)))
	m := Mask{Rect: Rect{X: 100, Y: 100, Width: 200, Height: 200}, Style: StyleCloak, Level: CloakLight}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := snap.PreviewCloak(ctx, m, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	var mu sync.Mutex
	before := len(f.seeds)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := snap.PreviewCloak(context.Background(), m, nil); err != nil {
				mu.Lock()
				t.Error(err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if got := len(f.seeds) - before; got != 1 {
		t.Fatalf("four previews at once computed %d cloaks, want 1", got)
	}
}

func TestValidateVariant(t *testing.T) {
	r := Rect{X: 10, Y: 10, Width: 60, Height: 60}
	for _, m := range []Mask{
		{Rect: r, Style: StyleCloak, Level: CloakLight, Variant: -1},
		{Rect: r, Style: StyleBox, Opacity: 1, Variant: 1},
	} {
		if err := Validate([]Mask{m}, 200, 160); !errors.Is(err, ErrMasks) {
			t.Fatalf("%+v: %v", m, err)
		}
	}
}

func TestThumbnail(t *testing.T) {
	snap := decode(t, encodePNG(t, noise(800, 600, false)))
	data, err := snap.Thumbnail(Rect{X: 700, Y: 100, Width: 200, Height: 100}, 96)
	if err != nil {
		t.Fatal(err)
	}
	// Grown to 650..800 by 75..225 (clipped at the right edge), then fitted
	// to 96 px.
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 96 || cfg.Height != 96 {
		t.Fatalf("%dx%d (%v)", cfg.Width, cfg.Height, err)
	}
	if _, err := snap.Thumbnail(Rect{X: 900, Y: 0, Width: 10, Height: 10}, 96); err == nil {
		t.Fatal("box outside the photo accepted")
	}
}

func TestRenderImageMatchesSave(t *testing.T) {
	f := useFakeCloak(t, nil)
	snap := decode(t, encodePNG(t, noise(2160, 1440, false)))
	masks := []Mask{
		{Rect: Rect{X: 800, Y: 400, Width: 400, Height: 500}, Style: StyleCloak, Level: CloakLight},
		{Rect: Rect{X: 100, Y: 100, Width: 300, Height: 300}, Style: StyleBlur, Blur: DefaultBlur},
	}
	img, err := snap.RenderImage(context.Background(), masks, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != SharingEdge || b.Dy() != 720 {
		t.Fatalf("rendered %v", b)
	}
	data, err := snap.Render(masks)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	a, _, _ := raster(img)
	b, _, _ := raster(saved)
	if !bytes.Equal(a, b) {
		t.Fatal("RenderImage differs from the saved copy")
	}
	if len(f.seeds) != 1 {
		t.Fatalf("cloak computed %d times for a check then a save", len(f.seeds))
	}
	if _, err := snap.Effectiveness(img, nil); err != nil {
		t.Fatalf("check on the rendered copy: %v", err)
	}
}
