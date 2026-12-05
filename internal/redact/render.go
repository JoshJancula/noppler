package redact

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"

	"github.com/JoshJancula/noppler/internal/scrub"
)

const (
	// MaxMasks is the most boxes one export accepts.
	MaxMasks = 200
	// JPEGQuality is used for JPEG exports.
	JPEGQuality = 92
	// jpegBlock is the largest JPEG MCU. Growing a mask to whole blocks keeps
	// compression from smearing neighbouring colour into it.
	jpegBlock = 16
)

// ErrMasks means a request's boxes were rejected as a whole.
var ErrMasks = errors.New("redact: invalid boxes")

// Style is how a mask hides what is under it.
type Style string

const (
	// StyleBox fills the box with black. At full opacity nothing of the face
	// is left; this is the strongest style.
	StyleBox Style = "box"
	// StyleBlur blurs a soft-edged oval inside the box. Recognition software
	// can still match a lightly blurred face.
	StyleBlur Style = "blur"
)

// Measured in spike S1 (local/planning/face-redaction/spike-s1.md): below
// these, held-out face-recognition models still matched faces on LFW after
// a social-media resize and JPEG. They are warnings, not limits.
const (
	// BlurWarnBelow is the blur strength (sigma as a fraction of the box
	// width) below which recognition software could likely still match.
	BlurWarnBelow = 0.16
	// OpacityWarnBelow: any see-through box let recognition match most faces.
	OpacityWarnBelow = 1.0
	// DefaultBlur is the blur strength new blur boxes start with.
	DefaultBlur = BlurWarnBelow
)

// Mask is a box and how to hide what is under it.
type Mask struct {
	Rect
	Style Style
	// Opacity of a black box, in (0, 1].
	Opacity float64
	// Blur is the Gaussian sigma as a fraction of the box width, in
	// [MinBlur, MaxBlur].
	Blur float64
}

// Bounds for Mask.Blur.
const (
	MinBlur = 0.01
	MaxBlur = 1.0
)

// Boxes turns rectangles into opaque black boxes.
func Boxes(rs ...Rect) []Mask {
	out := make([]Mask, len(rs))
	for i, r := range rs {
		out[i] = Mask{Rect: r, Style: StyleBox, Opacity: 1}
	}
	return out
}

// Validate rejects the whole set when any box has a side below 1, reaches
// outside a width by height image, or has an unknown style or out-of-range
// setting, or when there are more than MaxMasks. Overlaps are allowed.
func Validate(masks []Mask, width, height int) error {
	if len(masks) > MaxMasks {
		return fmt.Errorf("%w: %d boxes, the limit is %d", ErrMasks, len(masks), MaxMasks)
	}
	for i, m := range masks {
		if m.Width < 1 || m.Height < 1 || m.X < 0 || m.Y < 0 ||
			m.X > width-m.Width || m.Y > height-m.Height {
			return fmt.Errorf("%w: box %d (%d,%d %dx%d) is outside the %dx%d photo",
				ErrMasks, i+1, m.X, m.Y, m.Width, m.Height, width, height)
		}
		switch m.Style {
		case StyleBox:
			if !(m.Opacity > 0 && m.Opacity <= 1) {
				return fmt.Errorf("%w: box %d opacity %v is not in (0, 1]", ErrMasks, i+1, m.Opacity)
			}
		case StyleBlur:
			if !(m.Blur >= MinBlur && m.Blur <= MaxBlur) {
				return fmt.Errorf("%w: box %d blur %v is not in [%v, %v]", ErrMasks, i+1, m.Blur, MinBlur, MaxBlur)
			}
		default:
			return fmt.Errorf("%w: box %d has unknown style %q", ErrMasks, i+1, m.Style)
		}
	}
	return nil
}

// Render builds an export from the snapshot with every mask applied in order,
// in the snapshot's output format, carrying only the source's colour profile.
// The result has been checked with Verify.
func (s *Snapshot) Render(masks []Mask) ([]byte, error) {
	return s.render(masks, JPEGQuality)
}

func (s *Snapshot) render(masks []Mask, quality int) ([]byte, error) {
	img, err := s.masked(masks)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if s.Output() == scrub.FormatJPEG {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	} else {
		err = png.Encode(&buf, img)
	}
	if err != nil {
		return nil, fmt.Errorf("redact: encode: %w", err)
	}
	out, err := scrub.SetICCProfile(buf.Bytes(), s.icc)
	if err != nil {
		return nil, err
	}
	if err := s.Verify(out); err != nil {
		return nil, err
	}
	return out, nil
}

// masked is a copy of the snapshot with each mask applied in order. For JPEG
// output an opaque box first grows outward to whole 16-pixel blocks, clipped
// at the image edge, so compression cannot smear colour into it.
func (s *Snapshot) masked(masks []Mask) (image.Image, error) {
	w, h := s.Width(), s.Height()
	if err := Validate(masks, w, h); err != nil {
		return nil, err
	}
	src, _, _ := raster(s.img)
	dst := blank(s.img, w, h)
	pix, _, _ := raster(dst)
	copy(pix, src)
	r := newRaster(dst)
	grow := s.Output() == scrub.FormatJPEG
	for _, m := range masks {
		switch m.Style {
		case StyleBox:
			x0, y0, x1, y1 := m.X, m.Y, m.X+m.Width, m.Y+m.Height
			if grow && m.Opacity >= 1 {
				x0, y0 = x0/jpegBlock*jpegBlock, y0/jpegBlock*jpegBlock
				x1 = min(w, (x1+jpegBlock-1)/jpegBlock*jpegBlock)
				y1 = min(h, (y1+jpegBlock-1)/jpegBlock*jpegBlock)
			}
			r.darken(x0, y0, x1, y1, m.Opacity)
		case StyleBlur:
			r.blurOval(m.Rect, m.Blur*float64(m.Width))
		}
	}
	return dst, nil
}

// Verify checks an export: it is in the output format, scrub finds no
// metadata in it, and it decodes to the snapshot's size.
func (s *Snapshot) Verify(data []byte) error {
	if got := scrub.Detect(data); got != s.Output() {
		return fmt.Errorf("redact: export is %s, want %s", got, s.Output())
	}
	if _, _, found, err := scrub.Image(data, false); err != nil {
		return fmt.Errorf("redact: verify export: %w", err)
	} else if len(found) > 0 {
		return fmt.Errorf("redact: verify export: metadata found (%s)", found[0].Detail)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("redact: verify export: %w", err)
	}
	if cfg.Width != s.Width() || cfg.Height != s.Height() {
		return fmt.Errorf("redact: export is %dx%d, want %dx%d", cfg.Width, cfg.Height, s.Width(), s.Height())
	}
	return nil
}
