package redact

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/scrub"
)

// FrameExtractor is the ffmpeg seam for HEIC (ffmpeg.Client or a test fake).
type FrameExtractor interface {
	Doctor(ctx context.Context) ffmpeg.DoctorReport
	ExtractFrame(ctx context.Context, inputImage, outputBMP string) error
}

// minFFmpegMajor is the oldest ffmpeg trusted with HEIC. Only 9.1 has been
// tested with a tiled HEIC.
const minFFmpegMajor = 9

// decodeHEIC decodes the primary image with ffmpeg, which applies the
// container's rotation and mirroring. EXIF orientation is never applied to
// HEIC.
func decodeHEIC(ctx context.Context, data []byte, opt Options) (image.Image, error) {
	w, h, err := scrub.HEIFSize(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if err := checkSize(w, h); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, cmp.Or(opt.HEICTimeout, HEICTimeout))
	defer cancel()
	work, err := os.MkdirTemp("", "noppler-redact-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()

	frames := opt.Frames
	if frames == nil {
		frames = func(dir string) (FrameExtractor, error) {
			return ffmpeg.New(ffmpeg.Options{WorkDir: dir})
		}
	}
	fx, err := frames(work)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHEICFFmpeg, err)
	}
	if err := checkFFmpeg(fx.Doctor(ctx)); err != nil {
		return nil, err
	}
	in, out := filepath.Join(work, "input.heic"), filepath.Join(work, "frame.bmp")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return nil, err
	}
	if err := fx.ExtractFrame(ctx, in, out); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: ffmpeg timed out", ErrHEICUnsupported)
		}
		return nil, fmt.Errorf("%w: %v", ErrHEICUnsupported, err)
	}
	img, err := readBMP(out)
	if err != nil {
		return nil, err
	}
	// A decode much smaller than the primary item, such as one tile of a
	// grid, must never pass for the whole photo.
	got := int64(img.Bounds().Dx()) * int64(img.Bounds().Dy())
	if got*10 < int64(w)*int64(h)*9 {
		return nil, fmt.Errorf("%w: decoded %dx%d of a %dx%d image", ErrHEICUnsupported,
			img.Bounds().Dx(), img.Bounds().Dy(), w, h)
	}
	return img, nil
}

func checkFFmpeg(r ffmpeg.DoctorReport) error {
	if !r.FFmpegOK {
		return fmt.Errorf("%w: %s", ErrHEICFFmpeg, strings.Join(r.Notes, "; "))
	}
	if major, ok := ffmpegMajor(r.FFmpegVer); !ok || major < minFFmpegMajor {
		return fmt.Errorf("%w: found %q", ErrHEICFFmpeg, r.FFmpegVer)
	}
	return nil
}

// ffmpegMajor reads the major version from "ffmpeg version 9.1 Copyright ..."
// or "ffmpeg version n9.1". Git snapshot builds have none.
func ffmpegMajor(line string) (int, bool) {
	_, v, ok := strings.Cut(line, "ffmpeg version ")
	if !ok {
		return 0, false
	}
	v = strings.TrimPrefix(v, "n")
	end := strings.IndexFunc(v, func(r rune) bool { return r < '0' || r > '9' })
	if end < 0 {
		end = len(v)
	}
	n, err := strconv.Atoi(v[:end])
	return n, err == nil
}

// bmpHeader is the BITMAPFILEHEADER plus BITMAPINFOHEADER size.
const bmpHeader = 14 + 40

// readBMP reads the uncompressed 24-bit BMP that ExtractFrame writes into an
// opaque RGBA image. The size is checked against MaxPixels before the pixel
// data is read.
func readBMP(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHEICUnsupported, err)
	}
	defer func() { _ = f.Close() }()
	hdr := make([]byte, bmpHeader)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return nil, fmt.Errorf("%w: short BMP", ErrHEICUnsupported)
	}
	le := binary.LittleEndian
	offset := int64(le.Uint32(hdr[10:]))
	w := int(int32(le.Uint32(hdr[18:])))
	h := int(int32(le.Uint32(hdr[22:])))
	bottomUp := h > 0
	if h < 0 {
		h = -h
	}
	if string(hdr[:2]) != "BM" || le.Uint32(hdr[14:]) < 40 || le.Uint16(hdr[28:]) != 24 ||
		le.Uint32(hdr[30:]) != 0 || offset < bmpHeader {
		return nil, fmt.Errorf("%w: unexpected BMP layout", ErrHEICUnsupported)
	}
	if err := checkSize(w, h); err != nil {
		return nil, err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	rowLen := (w*3 + 3) &^ 3
	row := make([]byte, rowLen)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range h {
		if _, err := io.ReadFull(f, row); err != nil {
			return nil, fmt.Errorf("%w: truncated BMP", ErrHEICUnsupported)
		}
		y := i
		if bottomUp {
			y = h - 1 - i
		}
		out := img.Pix[y*img.Stride:]
		for x := range w {
			out[4*x], out[4*x+1], out[4*x+2], out[4*x+3] = row[3*x+2], row[3*x+1], row[3*x], 0xFF
		}
	}
	return img, nil
}
