package redact

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"time"
)

func TestValidateStyles(t *testing.T) {
	r := Rect{0, 0, 10, 10}
	cases := []struct {
		m  Mask
		ok bool
	}{
		{Mask{Rect: r, Style: StyleBox, Opacity: 1}, true},
		{Mask{Rect: r, Style: StyleBox, Opacity: 0.4}, true},
		{Mask{Rect: r, Style: StyleBox, Opacity: 0}, false},
		{Mask{Rect: r, Style: StyleBox, Opacity: 1.01}, false},
		{Mask{Rect: r, Style: StyleBox, Opacity: math.NaN()}, false},
		{Mask{Rect: r, Style: StyleBlur, Blur: 0.16}, true},
		{Mask{Rect: r, Style: StyleBlur, Blur: 0.001}, false},
		{Mask{Rect: r, Style: StyleBlur, Blur: math.NaN()}, false},
		{Mask{Rect: r, Style: "cloak"}, false},
		{Mask{Rect: r}, false},
	}
	for _, c := range cases {
		err := Validate([]Mask{c.m}, 20, 20)
		if (err == nil) != c.ok || (err != nil && !errors.Is(err, ErrMasks)) {
			t.Fatalf("%+v: %v", c.m, err)
		}
	}
}

func TestSeeThroughBox(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 200, 100, 50, 128
	}
	s := decode(t, encodePNG(t, src))
	img, err := s.masked([]Mask{{Rect: Rect{0, 0, 4, 8}, Style: StyleBox, Opacity: 0.5}})
	if err != nil {
		t.Fatal(err)
	}
	got := img.(*image.NRGBA).NRGBAAt(1, 1)
	if got != (color.NRGBA{100, 50, 25, 192}) {
		t.Fatalf("half-opacity box gave %v", got)
	}
	if img.(*image.NRGBA).NRGBAAt(6, 1) != (color.NRGBA{200, 100, 50, 128}) {
		t.Fatal("pixels outside the box changed")
	}
}

// stripes is an image of one-pixel vertical black and white stripes.
func stripes(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := uint8(0)
			if x%2 == 0 {
				v = 255
			}
			img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	return img
}

func TestBlurOval(t *testing.T) {
	s := decode(t, encodePNG(t, stripes(120, 100)))
	box := Rect{20, 10, 80, 80}
	img, err := s.masked([]Mask{{Rect: box, Style: StyleBlur, Blur: 0.1}})
	if err != nil {
		t.Fatal(err)
	}
	at := func(x, y int) uint8 { return img.(*image.RGBA).RGBAAt(x, y).R }
	// The centre is smoothed to mid grey; the stripes no longer alternate.
	if c, n := at(60, 50), at(61, 50); diff(c, 128) > 6 || diff(n, 128) > 6 {
		t.Fatalf("centre not blurred: %d %d", c, n)
	}
	// Box corners lie outside the inscribed oval and stay sharp, as does
	// everything outside the box.
	for _, p := range [][2]int{{21, 11}, {98, 88}, {5, 50}, {110, 50}, {60, 95}} {
		want := uint8(0)
		if p[0]%2 == 0 {
			want = 255
		}
		if got := at(p[0], p[1]); got != want {
			t.Fatalf("pixel %v changed to %d", p, got)
		}
	}
}

func TestBlurKeeps16Bit(t *testing.T) {
	src := image.NewNRGBA64(image.Rect(0, 0, 40, 40))
	for y := range 40 {
		for x := range 40 {
			v := uint16(0)
			if x%2 == 0 {
				v = 0xFFFF
			}
			src.SetNRGBA64(x, y, color.NRGBA64{v, v, v, 0xFFFF})
		}
	}
	s := decode(t, encodePNG(t, src))
	out, err := s.Render([]Mask{{Rect: Rect{0, 0, 40, 40}, Style: StyleBlur, Blur: 0.2}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	switch got.(type) {
	case *image.NRGBA64, *image.RGBA64:
	default:
		t.Fatalf("16-bit blur exported as %T", got)
	}
	r, _, _, _ := got.At(20, 20).RGBA()
	if d := math.Abs(float64(r) - 0x8000); d > 0x0800 {
		t.Fatalf("16-bit centre not blurred: %#x", r)
	}
}

func TestGaussBoxesMatchSigma(t *testing.T) {
	// Whole-pixel boxes cannot match small sigmas closely; faces are never
	// small enough to need one (0.16 x a 20 px face is already about 3).
	for _, sigma := range []float64{3, 4, 25, 160} {
		var variance float64
		for _, r := range gaussBoxes(sigma) {
			w := float64(2*r + 1)
			variance += (w*w - 1) / 12
		}
		if got := math.Sqrt(variance); math.Abs(got-sigma)/sigma > 0.1 {
			t.Fatalf("sigma %v approximated as %v", sigma, got)
		}
	}
}

func TestBlurSpeedAtPhoneScale(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	// A 1,200-pixel face blurred at the warning threshold, on a 2,000-pixel image.
	s := &Snapshot{img: image.NewRGBA(image.Rect(0, 0, 2000, 2000)), source: "png"}
	start := time.Now()
	if _, err := s.masked([]Mask{{Rect: Rect{400, 400, 1200, 1200}, Style: StyleBlur, Blur: BlurWarnBelow}}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("blur took %v", d)
	}
	t.Logf("blur of a 1200 px face: %v", time.Since(start).Round(time.Millisecond))
}
