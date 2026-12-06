package redact

import (
	"context"
	"errors"
	"image"
	"math"
	"math/rand/v2"
	"testing"
)

func randPlane(rng *rand.Rand, n int) []float32 {
	p := make([]float32, n)
	for i := range p {
		p[i] = rng.Float32()
	}
	return p
}

func dot(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// A gradient is right when it is the transpose: <A x, y> == <x, A^T y>.
func TestResizeGradIsTranspose(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, c := range []struct{ w, h, ow, oh int }{{40, 30, 23, 17}, {23, 17, 40, 30}} {
		tx := bilinearTaps(c.w, c.ow, float64(c.w)/float64(c.ow))
		ty := bilinearTaps(c.h, c.oh, float64(c.h)/float64(c.oh))
		x, y := randPlane(rng, c.w*c.h), randPlane(rng, c.ow*c.oh)
		a := dot(resize(x, c.w, c.h, tx, ty, c.ow, c.oh), y)
		b := dot(x, resizeGrad(y, c.w, c.h, tx, ty, c.ow, c.oh))
		if math.Abs(a-b) > 1e-3*math.Abs(a) {
			t.Fatalf("%+v: %v vs %v", c, a, b)
		}
	}
}

func TestWarpGradIsTranspose(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	const w, h = 90, 110
	var lm [5][2]float64
	for i, p := range arcTemplate {
		lm[i] = [2]float64{p[0]*0.7 + 10, p[1]*0.8 + 12}
	}
	warp := warpTaps(similarity(lm, arcTemplate), w, h, mbfSize)
	x := tensor{3, h, w, randPlane(rng, 3*w*h)}
	y := tensor{3, mbfSize, mbfSize, randPlane(rng, 3*mbfSize*mbfSize)}
	a := dot(gather(warp, x, mbfSize).d, y.d)
	b := dot(x.d, scatter(warp, y, h, w).d)
	if math.Abs(a-b) > 1e-3*math.Abs(a) {
		t.Fatalf("%v vs %v", a, b)
	}
}

func TestSimilarityRecoversTransform(t *testing.T) {
	want := affine{0.8, -0.3, 5, 0.3, 0.8, -7}
	var src, dst [5][2]float64
	for i, p := range arcTemplate {
		src[i] = p
		dst[i][0], dst[i][1] = want.apply(p[0], p[1])
	}
	got := similarity(src, dst)
	for i := range got {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	x, y := got.invert().apply(dst[2][0], dst[2][1])
	if math.Abs(x-src[2][0]) > 1e-9 || math.Abs(y-src[2][1]) > 1e-9 {
		t.Fatalf("inverse maps to %v,%v", x, y)
	}
}

func TestSSIMGradMatchesFiniteDifference(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	// Small, so one pixel moves the float32 mean well above rounding.
	const w, h = 10, 8
	base := tensor{3, h, w, randPlane(rng, 3*w*h)}
	x := tensor{3, h, w, make([]float32, 3*w*h)}
	for i, v := range base.d {
		x.d[i] = v + (rng.Float32()-0.5)*0.1
	}
	loss, g := ssimLoss(x, base)
	if loss <= 0 {
		t.Fatalf("loss %v for a changed image", loss)
	}
	if l, _ := ssimLoss(base, base); math.Abs(float64(l)) > 1e-6 {
		t.Fatalf("loss %v for identical images", l)
	}
	// Large enough that float32 rounding of the loss does not swamp the
	// difference (at 5e-3 it is off by several percent on amd64).
	const eps = 2e-2
	for _, i := range []int{0, 37, w*h + 21, 3*w*h - 1} {
		orig := x.d[i]
		x.d[i] = orig + eps
		up, _ := ssimLoss(x, base)
		x.d[i] = orig - eps
		down, _ := ssimLoss(x, base)
		x.d[i] = orig
		num := float64(up-down) / (2 * eps)
		if math.Abs(num-float64(g.d[i])) > 0.02*math.Abs(num)+1e-6 {
			t.Fatalf("index %d: gradient %v, finite difference %v", i, g.d[i], num)
		}
	}
}

// cloakFixture is a generated textured photo with a face-sized box and
// landmarks placed where an aligned face would have them.
func cloakFixture(w, h int) (*Snapshot, Face) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			i := img.PixOffset(x, y)
			img.Pix[i] = uint8(128 + 60*math.Sin(float64(x)/5)*math.Cos(float64(y)/7))
			img.Pix[i+1] = uint8((x*3 + y*5) % 200)
			img.Pix[i+2] = uint8(100 + (x/6+y/6)%2*80)
			img.Pix[i+3] = 0xFF
		}
	}
	face := Face{X: float64(w) * 0.3, Y: float64(h) * 0.25, Width: float64(w) * 0.4, Height: float64(h) * 0.5}
	for i, p := range arcTemplate {
		face.Landmarks[i] = [2]float64{face.X + p[0]/112*face.Width, face.Y + p[1]/112*face.Height}
	}
	return &Snapshot{img: img}, face
}

var testCloak = CloakParams{Budget: 16.0 / 255, Steps: 3, Visibility: 4, WorkWidth: 60, Floor: 0.15, Seed: 1}

func TestCloakStaysInBudgetAndRegion(t *testing.T) {
	snap, face := cloakFixture(200, 240)
	var calls int
	c, err := snap.cloak(context.Background(), face, testCloak, func(done, total int) {
		calls++
		if done != calls || total != testCloak.Steps {
			t.Fatalf("progress %d of %d at call %d", done, total, calls)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != testCloak.Steps {
		t.Fatalf("%d progress calls", calls)
	}
	if !c.rect.In(snap.img.Bounds()) || c.rect.Dx()*c.rect.Dy() != len(c.d) {
		t.Fatalf("region %v with %d values", c.rect, len(c.d))
	}
	var changed int
	for _, v := range c.d {
		if math.Abs(float64(v)) > testCloak.Budget+1e-6 {
			t.Fatalf("change %v over budget %v", v, testCloak.Budget)
		}
		if v != 0 {
			changed++
		}
	}
	if changed == 0 {
		t.Fatal("cloak changed nothing")
	}

	out := blank(snap.img, snap.Width(), snap.Height())
	copy(out.(*image.RGBA).Pix, snap.img.(*image.RGBA).Pix)
	applyCloak(out, c)
	src, dst := snap.img.(*image.RGBA), out.(*image.RGBA)
	for y := range snap.Height() {
		for x := range snap.Width() {
			i := src.PixOffset(x, y)
			inside := image.Pt(x, y).In(c.rect)
			for ch := range 4 {
				diff := math.Abs(float64(src.Pix[i+ch]) - float64(dst.Pix[i+ch]))
				if ch == 3 || !inside {
					if diff != 0 {
						t.Fatalf("pixel %d,%d channel %d changed outside the cloak", x, y, ch)
					}
				} else if diff > testCloak.Budget*255+0.5 {
					t.Fatalf("pixel %d,%d changed by %v", x, y, diff)
				}
			}
		}
	}
}

func TestCloakIsRepeatable(t *testing.T) {
	snap, face := cloakFixture(120, 140)
	a, err := snap.cloak(context.Background(), face, testCloak, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := snap.cloak(context.Background(), face, testCloak, nil)
	for i := range a.d {
		if a.d[i] != b.d[i] {
			t.Fatalf("value %d differs: %v vs %v", i, a.d[i], b.d[i])
		}
	}
}

func TestCloakCancels(t *testing.T) {
	snap, face := cloakFixture(120, 140)
	ctx, cancel := context.WithCancel(context.Background())
	p := testCloak
	p.Steps = 50
	_, err := snap.cloak(ctx, face, p, func(done, _ int) {
		if done == 2 {
			cancel()
		}
		if done > 2 {
			t.Fatal("kept going after cancel")
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestCloakRefusesTinyFace(t *testing.T) {
	snap, face := cloakFixture(40, 40)
	if _, err := snap.cloak(context.Background(), face, testCloak, nil); !errors.Is(err, ErrCloakFace) {
		t.Fatalf("got %v", err)
	}
}

func TestAlignerGradIsTranspose(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	const w, h = 600, 720
	var lm [5][2]float64
	for i, p := range arcTemplate {
		lm[i] = [2]float64{p[0]*4 + 60, p[1]*4.2 + 80}
	}
	a := newAligner(lm, w, h)
	if !a.shrink {
		t.Fatal("a large face should be shrunk before the warp")
	}
	x := tensor{3, h, w, randPlane(rng, 3*w*h)}
	y := tensor{3, mbfSize, mbfSize, randPlane(rng, 3*mbfSize*mbfSize)}
	l, r := dot(a.crop(x).d, y.d), dot(x.d, a.grad(y).d)
	if math.Abs(l-r) > 1e-3*math.Abs(l) {
		t.Fatalf("%v vs %v", l, r)
	}
	// Every work pixel under the face should receive some gradient.
	g := a.grad(y)
	cx, cy := int(lm[2][0]), int(lm[2][1])
	for dy := -40; dy <= 40; dy++ {
		for dx := -40; dx <= 40; dx++ {
			if g.d[(cy+dy)*w+cx+dx] == 0 {
				t.Fatalf("no gradient at %d,%d", cx+dx, cy+dy)
			}
		}
	}
}
