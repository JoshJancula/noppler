package redact

import (
	"image"
	"math"
)

// pixels gives channel access to an RGBA, NRGBA, RGBA64, or NRGBA64 image in
// a common 0 to 65535 scale. Channel 3 is alpha.
type pixels struct {
	pix           []byte
	stride, bpp   int
	width, height int
}

func newRaster(img image.Image) pixels {
	pix, stride, bpp := raster(img)
	return pixels{pix: pix, stride: stride, bpp: bpp, width: img.Bounds().Dx(), height: img.Bounds().Dy()}
}

func (p pixels) at(x, y, c int) float64 {
	i := y*p.stride + x*p.bpp
	if p.bpp == 4 {
		return float64(p.pix[i+c]) * 257
	}
	return float64(uint16(p.pix[i+2*c])<<8 | uint16(p.pix[i+2*c+1]))
}

func (p pixels) set(x, y, c int, v float64) {
	v = math.Round(min(max(v, 0), 65535))
	i := y*p.stride + x*p.bpp
	if p.bpp == 4 {
		p.pix[i+c] = uint8(math.Round(v / 257))
		return
	}
	p.pix[i+2*c], p.pix[i+2*c+1] = uint8(uint16(v)>>8), uint8(v)
}

// darken blends the rectangle toward opaque black: colour scales by
// 1 - opacity and alpha moves toward full by opacity. At opacity 1 every pixel
// is exactly opaque black.
func (p pixels) darken(x0, y0, x1, y1 int, opacity float64) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			for c := range 3 {
				p.set(x, y, c, p.at(x, y, c)*(1-opacity))
			}
			a := p.at(x, y, 3)
			p.set(x, y, 3, a+(65535-a)*opacity)
		}
	}
}

// ovalFeather is the soft edge of a blur oval, as a fraction of its radius.
const ovalFeather = 0.15

// blurOval blurs the oval inscribed in r with a Gaussian of the given sigma,
// fading over the outer ovalFeather of its radius, so nothing outside r
// changes.
func (p pixels) blurOval(r Rect, sigma float64) {
	if sigma < 0.5 {
		return
	}
	pad := int(math.Ceil(3 * sigma))
	x0, y0 := max(0, r.X-pad), max(0, r.Y-pad)
	x1, y1 := min(p.width, r.X+r.Width+pad), min(p.height, r.Y+r.Height+pad)
	rw, rh := x1-x0, y1-y0
	boxes := gaussBoxes(sigma)
	planes := make([][]float64, 4)
	for c := range 4 {
		plane := make([]float64, rw*rh)
		for y := range rh {
			for x := range rw {
				plane[y*rw+x] = p.at(x0+x, y0+y, c)
			}
		}
		tmp := make([]float64, len(plane))
		for _, radius := range boxes {
			boxBlurH(plane, tmp, rw, rh, radius)
			boxBlurV(tmp, plane, rw, rh, radius)
		}
		planes[c] = plane
	}
	cx, cy := float64(r.X)+float64(r.Width)/2, float64(r.Y)+float64(r.Height)/2
	ax, ay := float64(r.Width)/2, float64(r.Height)/2
	for y := r.Y; y < r.Y+r.Height; y++ {
		for x := r.X; x < r.X+r.Width; x++ {
			nx, ny := (float64(x)+0.5-cx)/ax, (float64(y)+0.5-cy)/ay
			m := min(max((1-math.Hypot(nx, ny))/ovalFeather, 0), 1)
			if m == 0 {
				continue
			}
			k := (y-y0)*rw + (x - x0)
			for c := range 4 {
				p.set(x, y, c, p.at(x, y, c)*(1-m)+planes[c][k]*m)
			}
		}
	}
}

// gaussBoxes are the radii of three box blurs whose combination approximates
// a Gaussian of the given sigma (Kovesi, "Fast almost-Gaussian filtering").
func gaussBoxes(sigma float64) [3]int {
	const n = 3
	wIdeal := math.Sqrt(12*sigma*sigma/n + 1)
	wl := int(math.Floor(wIdeal))
	if wl%2 == 0 {
		wl--
	}
	wu := wl + 2
	mIdeal := (12*sigma*sigma - n*float64(wl*wl) - 4*n*float64(wl) - 3*n) / (-4*float64(wl) - 4)
	m := int(math.Round(mIdeal))
	var out [3]int
	for i := range out {
		if i < m {
			out[i] = (wl - 1) / 2
		} else {
			out[i] = (wu - 1) / 2
		}
	}
	return out
}

// boxBlurH averages each pixel with radius neighbours on its row; edges repeat.
func boxBlurH(src, dst []float64, w, h, radius int) {
	if radius < 1 {
		copy(dst, src)
		return
	}
	inv := 1 / float64(2*radius+1)
	for y := range h {
		row, out := src[y*w:(y+1)*w], dst[y*w:(y+1)*w]
		var sum float64
		for i := -radius; i <= radius; i++ {
			sum += row[min(max(i, 0), w-1)]
		}
		for x := range w {
			out[x] = sum * inv
			sum += row[min(x+radius+1, w-1)] - row[max(x-radius, 0)]
		}
	}
}

// boxBlurV averages each pixel with radius neighbours in its column.
func boxBlurV(src, dst []float64, w, h, radius int) {
	if radius < 1 {
		copy(dst, src)
		return
	}
	inv := 1 / float64(2*radius+1)
	for x := range w {
		var sum float64
		for i := -radius; i <= radius; i++ {
			sum += src[min(max(i, 0), h-1)*w+x]
		}
		for y := range h {
			dst[y*w+x] = sum * inv
			sum += src[min(y+radius+1, h-1)*w+x] - src[max(y-radius, 0)*w+x]
		}
	}
}
