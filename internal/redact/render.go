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

// Validate rejects the whole set when any box has a side below 1 or reaches
// outside a width by height image, or when there are more than MaxMasks.
// Overlaps are allowed.
func Validate(masks []Rect, width, height int) error {
	if len(masks) > MaxMasks {
		return fmt.Errorf("%w: %d boxes, the limit is %d", ErrMasks, len(masks), MaxMasks)
	}
	for i, m := range masks {
		if m.Width < 1 || m.Height < 1 || m.X < 0 || m.Y < 0 ||
			m.X > width-m.Width || m.Y > height-m.Height {
			return fmt.Errorf("%w: box %d (%d,%d %dx%d) is outside the %dx%d photo",
				ErrMasks, i+1, m.X, m.Y, m.Width, m.Height, width, height)
		}
	}
	return nil
}

// Render builds an export from the snapshot with every mask filled with
// opaque black, in the snapshot's output format, carrying only the source's
// colour profile. The result has been checked with Verify.
func (s *Snapshot) Render(masks []Rect) ([]byte, error) {
	return s.render(masks, JPEGQuality)
}

func (s *Snapshot) render(masks []Rect, quality int) ([]byte, error) {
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

// masked is a copy of the snapshot with each mask filled with opaque black.
// For JPEG output each mask first grows outward to whole 16-pixel blocks,
// clipped at the image edge.
func (s *Snapshot) masked(masks []Rect) (image.Image, error) {
	w, h := s.Width(), s.Height()
	if err := Validate(masks, w, h); err != nil {
		return nil, err
	}
	src, _, bpp := raster(s.img)
	dst := blank(s.img, w, h)
	pix, stride, _ := raster(dst)
	copy(pix, src)

	// Opaque black: zero colour, and alpha (the last channel) at full.
	alpha := bpp / 4 * 3
	black := make([]byte, w*bpp)
	for i := 0; i < len(black); i += bpp {
		for j := alpha; j < bpp; j++ {
			black[i+j] = 0xFF
		}
	}
	grow := s.Output() == scrub.FormatJPEG
	for _, m := range masks {
		x0, y0, x1, y1 := m.X, m.Y, m.X+m.Width, m.Y+m.Height
		if grow {
			x0, y0 = x0/jpegBlock*jpegBlock, y0/jpegBlock*jpegBlock
			x1 = min(w, (x1+jpegBlock-1)/jpegBlock*jpegBlock)
			y1 = min(h, (y1+jpegBlock-1)/jpegBlock*jpegBlock)
		}
		n := (x1 - x0) * bpp
		for y := y0; y < y1; y++ {
			copy(pix[y*stride+x0*bpp:], black[:n])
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
