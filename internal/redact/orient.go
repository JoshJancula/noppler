package redact

import "image"

// orient returns img turned upright for EXIF orientation o (1 to 8). Each
// destination pixel (dx, dy) reads the source at
// base + dx*stepX + dy*stepY bytes, so every orientation is one copy loop.
func orient(img image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return img
	}
	pix, stride, bpp := raster(img)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	nw, nh := w, h
	if o >= 5 {
		nw, nh = h, w
	}
	right, bottom := (w-1)*bpp, (h-1)*stride
	var base, stepX, stepY int
	switch o {
	case 2: // mirror horizontally
		base, stepX, stepY = right, -bpp, stride
	case 3: // rotate 180
		base, stepX, stepY = right+bottom, -bpp, -stride
	case 4: // mirror vertically
		base, stepX, stepY = bottom, bpp, -stride
	case 5: // transpose
		base, stepX, stepY = 0, stride, bpp
	case 6: // rotate 90 clockwise
		base, stepX, stepY = bottom, -stride, bpp
	case 7: // transverse
		base, stepX, stepY = right+bottom, -stride, -bpp
	case 8: // rotate 90 counter-clockwise
		base, stepX, stepY = right, stride, -bpp
	}
	dst := blank(img, nw, nh)
	dpix, dstride, _ := raster(dst)
	for dy := range nh {
		src := base + dy*stepY
		row := dpix[dy*dstride : dy*dstride+nw*bpp]
		for d := 0; d < len(row); d += bpp {
			copy(row[d:d+bpp], pix[src:src+bpp])
			src += stepX
		}
	}
	return dst
}
