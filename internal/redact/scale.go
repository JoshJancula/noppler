package redact

import (
	"bytes"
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
	pix, stride, bpp := raster(s.img)
	w, h := s.Width(), s.Height()
	sw, sh := w, h
	if long := max(w, h); long > maxEdge {
		sw = max(1, w*maxEdge/long)
		sh = max(1, h*maxEdge/long)
	}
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
