package redact

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
)

const (
	// PreviewEdge is the longest edge of the editor's preview.
	PreviewEdge = 2560
	// previewQuality is the preview's JPEG quality. The preview is for
	// display only; exports are always rendered from the snapshot.
	previewQuality = 80
)

// scaled is an opaque 8-bit RGB copy of the snapshot reduced by area
// averaging to at most maxEdge pixels on its longest edge. It is never
// larger than the snapshot. Alpha is dropped and 16-bit channels use their
// high byte.
func (s *Snapshot) scaled(maxEdge int) *image.RGBA {
	return s.scaledRect(s.img.Bounds(), maxEdge)
}

// scaledRect is scaled for the part of the snapshot inside r, which must lie
// within its bounds.
func (s *Snapshot) scaledRect(r image.Rectangle, maxEdge int) *image.RGBA {
	w, h := r.Dx(), r.Dy()
	sw, sh := w, h
	if long := max(w, h); long > maxEdge {
		sw = max(1, w*maxEdge/long)
		sh = max(1, h*maxEdge/long)
	}
	return s.scaledTo(r, sw, sh)
}

// scaledTo is the part of the snapshot inside r reduced by area averaging to
// sw x sh, which must not be larger than r.
func (s *Snapshot) scaledTo(r image.Rectangle, sw, sh int) *image.RGBA {
	pix, stride, bpp := raster(s.img)
	pix = pix[r.Min.Y*stride+r.Min.X*bpp:]
	w, h := r.Dx(), r.Dy()
	step := bpp / 4 // byte distance between channels
	cellX := make([]int, w)
	colN := make([]int, sw)
	for x := range w {
		cellX[x] = x * sw / w
		colN[cellX[x]]++
	}
	sums := make([]uint32, 3*sw*sh)
	rowN := make([]int, sh)
	for y := range h {
		cy := y * sh / h
		rowN[cy]++
		line := pix[y*stride:]
		acc := sums[3*cy*sw : 3*(cy+1)*sw]
		for x := range w {
			i, c := x*bpp, 3*cellX[x]
			acc[c] += uint32(line[i])
			acc[c+1] += uint32(line[i+step])
			acc[c+2] += uint32(line[i+2*step])
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, sw, sh))
	for y := range sh {
		row := out.Pix[y*out.Stride:]
		for x := range sw {
			n := uint32(colN[x] * rowN[y])
			c := 3 * (y*sw + x)
			row[4*x] = uint8((sums[c] + n/2) / n)
			row[4*x+1] = uint8((sums[c+1] + n/2) / n)
			row[4*x+2] = uint8((sums[c+2] + n/2) / n)
			row[4*x+3] = 0xFF
		}
	}
	return out
}

// Preview is a JPEG of the photo for the editor, at most PreviewEdge pixels
// on its longest edge, with its width and height.
func (s *Snapshot) Preview() (data []byte, width, height int, err error) {
	img := s.scaled(PreviewEdge)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: previewQuality}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), img.Rect.Dx(), img.Rect.Dy(), nil
}

// shrunk is the whole photo reduced by area averaging to w x h. An opaque
// photo takes the fast path; one with transparency is averaged with its
// alpha (premultiplied), so edges do not darken and transparency is kept.
func (s *Snapshot) shrunk(w, h int) *image.RGBA {
	if o, ok := s.img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return s.scaledTo(s.img.Bounds(), w, h)
	}
	b := s.img.Bounds()
	sums := make([]uint64, 4*w*h)
	counts := make([]uint32, w*h)
	for y := range b.Dy() {
		cy := y * h / b.Dy()
		for x := range b.Dx() {
			r, g, bl, a := s.img.At(x, y).RGBA()
			i := cy*w + x*w/b.Dx()
			sums[4*i] += uint64(r)
			sums[4*i+1] += uint64(g)
			sums[4*i+2] += uint64(bl)
			sums[4*i+3] += uint64(a)
			counts[i]++
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, n := range counts {
		for c := range 4 {
			out.Pix[4*i+c] = uint8(min(255, (sums[4*i+c]/uint64(n)+128)>>8))
		}
	}
	return out
}

// Thumbnail is a JPEG of r (in the photo's pixels) grown by a quarter on
// each side, clipped to the photo, at most edge pixels on its long side.
func (s *Snapshot) Thumbnail(r Rect, edge int) ([]byte, error) {
	gx, gy := r.Width/4, r.Height/4
	area := image.Rect(r.X-gx, r.Y-gy, r.X+r.Width+gx, r.Y+r.Height+gy).Intersect(s.img.Bounds())
	if area.Empty() {
		return nil, fmt.Errorf("redact: thumbnail: %v is outside the photo", r)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, s.scaledRect(area, edge), &jpeg.Options{Quality: previewQuality}); err != nil {
		return nil, fmt.Errorf("redact: thumbnail: %w", err)
	}
	return buf.Bytes(), nil
}
