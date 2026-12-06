// Package redact covers areas of a photo with solid black boxes. It decodes a
// JPEG, PNG, or HEIC into an upright snapshot, suggests boxes over faces, and
// renders a new file from the snapshot's pixels, so the export carries none of
// the source's metadata, thumbnails, or extra images. Only the colour profile
// is carried over.
//
// A box hides what is under it. Detection can miss faces, and people can be
// recognised by other details; the caller is responsible for review.
package redact

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"time"

	"github.com/JoshJancula/noppler/internal/scrub"
)

const (
	// MaxBytes is the largest photo file read.
	MaxBytes = 64 << 20
	// MaxPixels is the largest photo decoded, checked before pixels are
	// allocated. It passes 48 MP phone photos.
	MaxPixels = 50_000_000
	// HEICTimeout bounds one ffmpeg HEIC decode.
	HEICTimeout = 60 * time.Second
)

// Errors a caller maps to user-facing messages. Returned errors wrap one of
// these.
var (
	ErrFormat          = errors.New("redact: unsupported photo format")
	ErrCorrupt         = errors.New("redact: photo could not be read")
	ErrTooLarge        = errors.New("redact: photo is too large")
	ErrHEICUnsupported = errors.New("redact: HEIC photo could not be decoded")
	ErrHEICFFmpeg      = errors.New("redact: HEIC needs the bundled ffmpeg")
)

// Rect is a box in upright, full-resolution pixels measured from the top-left.
// The right and bottom edges are exclusive.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Snapshot is a decoded, upright photo. It is never modified, so every export
// starts from the original pixels.
type Snapshot struct {
	// img is *image.RGBA, *image.NRGBA, *image.RGBA64, or *image.NRGBA64 with
	// its origin at 0,0.
	img    image.Image
	source scrub.Format
	icc    []byte
	// cloaks keeps computed cloaks for photos opened with Decode; nil
	// elsewhere (no cache).
	cloaks *cloakCache
}

// Width is the upright width in pixels.
func (s *Snapshot) Width() int { return s.img.Bounds().Dx() }

// Height is the upright height in pixels.
func (s *Snapshot) Height() int { return s.img.Bounds().Dy() }

// Source is the format the photo was read from.
func (s *Snapshot) Source() scrub.Format { return s.source }

// Output is the format exports are written in. HEIC is written as JPEG
// because nothing Noppler ships can encode HEIC.
func (s *Snapshot) Output() scrub.Format {
	if s.source == scrub.FormatHEIF {
		return scrub.FormatJPEG
	}
	return s.source
}

// HasProfile reports whether the source carried a colour profile, which
// exports keep.
func (s *Snapshot) HasProfile() bool { return len(s.icc) > 0 }

// ReadFile reads at most MaxBytes from path.
func ReadFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err == nil && st.Size() > MaxBytes {
		return nil, fmt.Errorf("%w: file is %d MB", ErrTooLarge, st.Size()>>20)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	return data, nil
}

// Options configures Decode.
type Options struct {
	// Frames returns the HEIC decoder for a private work folder. When nil, an
	// ffmpeg client is built for that folder.
	Frames func(workDir string) (FrameExtractor, error)
	// HEICTimeout overrides HEICTimeout (tests).
	HEICTimeout time.Duration
}

// Decode reads photo bytes into an upright snapshot. The format comes from
// the bytes, not a file name.
func Decode(ctx context.Context, data []byte, opt Options) (*Snapshot, error) {
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	format := scrub.Detect(data)
	var (
		img image.Image
		err error
	)
	switch format {
	case scrub.FormatJPEG, scrub.FormatPNG:
		img, err = decodeStd(data, format)
		if err == nil {
			img = orient(img, scrub.Orientation(data))
		}
	case scrub.FormatHEIF:
		if isAVIF(data) {
			return nil, fmt.Errorf("%w: AVIF", ErrFormat)
		}
		img, err = decodeHEIC(ctx, data, opt)
	default:
		return nil, ErrFormat
	}
	if err != nil {
		return nil, err
	}
	return &Snapshot{img: img, source: format, icc: scrub.ICCProfile(data), cloaks: &cloakCache{}}, nil
}

// isAVIF reports an AVIF major brand. The bundled ffmpeg has no software AV1
// decoder.
func isAVIF(data []byte) bool {
	if len(data) < 12 {
		return false
	}
	b := string(data[8:12])
	return b == "avif" || b == "avis"
}

func decodeStd(data []byte, format scrub.Format) (image.Image, error) {
	decodeConfig, decode := jpeg.DecodeConfig, jpeg.Decode
	if format == scrub.FormatPNG {
		decodeConfig, decode = png.DecodeConfig, png.Decode
	}
	cfg, err := decodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if cfg.ColorModel == color.CMYKModel {
		return nil, fmt.Errorf("%w: CMYK JPEG", ErrFormat)
	}
	if err := checkSize(cfg.Width, cfg.Height); err != nil {
		return nil, err
	}
	img, err := decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return working(img), nil
}

func checkSize(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: empty image", ErrCorrupt)
	}
	if int64(w)*int64(h) > MaxPixels {
		return fmt.Errorf("%w: %dx%d", ErrTooLarge, w, h)
	}
	return nil
}

// working converts a decoded image to one of the snapshot's pixel types
// without changing any value. 16-bit images stay 16-bit; paletted images
// become NRGBA so a mask is true black.
func working(img image.Image) image.Image {
	b := img.Bounds()
	switch m := img.(type) {
	case *image.RGBA, *image.NRGBA, *image.RGBA64, *image.NRGBA64:
		if b.Min == (image.Point{}) {
			return m
		}
	case *image.Paletted:
		dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		pal := make([]color.NRGBA, len(m.Palette))
		for i, c := range m.Palette {
			pal[i] = color.NRGBAModel.Convert(c).(color.NRGBA)
		}
		for y := range b.Dy() {
			row := m.Pix[y*m.Stride : y*m.Stride+b.Dx()]
			out := dst.Pix[y*dst.Stride:]
			for x, idx := range row {
				var c color.NRGBA
				if int(idx) < len(pal) {
					c = pal[idx]
				}
				out[4*x], out[4*x+1], out[4*x+2], out[4*x+3] = c.R, c.G, c.B, c.A
			}
		}
		return dst
	case *image.Gray16:
		dst := image.NewRGBA64(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
		return dst
	}
	// Opaque 8-bit images (YCbCr, Gray): the RGBA fast path is exact.
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}

// raster returns an image's pixel bytes, row stride, and bytes per pixel.
func raster(img image.Image) (pix []byte, stride, bpp int) {
	switch m := img.(type) {
	case *image.RGBA:
		return m.Pix, m.Stride, 4
	case *image.NRGBA:
		return m.Pix, m.Stride, 4
	case *image.RGBA64:
		return m.Pix, m.Stride, 8
	case *image.NRGBA64:
		return m.Pix, m.Stride, 8
	}
	panic(fmt.Sprintf("redact: unexpected pixel type %T", img))
}

// blank is a new image of img's pixel type and the given size.
func blank(img image.Image, w, h int) image.Image {
	r := image.Rect(0, 0, w, h)
	switch img.(type) {
	case *image.RGBA:
		return image.NewRGBA(r)
	case *image.NRGBA:
		return image.NewNRGBA(r)
	case *image.RGBA64:
		return image.NewRGBA64(r)
	case *image.NRGBA64:
		return image.NewNRGBA64(r)
	}
	panic(fmt.Sprintf("redact: unexpected pixel type %T", img))
}
