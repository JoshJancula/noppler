package redact

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"sync"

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
	// StyleCloak adds a small change to the face that aims to confuse
	// recognition software; it may reduce matching by some current systems.
	// The face stays recognisable to people. It is computed at export and
	// can take tens of seconds per face.
	StyleCloak Style = "cloak"
)

// Measured in spike S1 (local/planning/face-redaction/spike-s1.md): below
// these, held-out facial recognition models still matched faces on LFW after
// a social-media resize and JPEG. They are warnings, not limits.
const (
	// BlurWarnBelow is the blur strength (sigma as a fraction of the box
	// width) below which recognition software could likely still match.
	BlurWarnBelow = 0.16
	// OpacityWarnBelow: any see-through box let recognition match most faces.
	OpacityWarnBelow = 1.0
	// DefaultBlur is the blur strength new blur boxes start with.
	DefaultBlur = BlurWarnBelow
	// FaintBlur is the blur sigma, as a fraction of the box width, applied
	// under a cloak when Mask.FaintBlur is set. Provisional: it stays here
	// until the C2 measurement settles the value. It is a fixed sigma,
	// not Mask.Blur, so MinBlur does not apply.
	FaintBlur = 0.00625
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
	// Level is how hard a cloak works; see CloakLevels. Cloak masks only.
	Level CloakLevel
	// FaintBlur softens the face under a cloak, by FaintBlur of the box
	// width, before the cloak is computed on it. Cloak masks only.
	FaintBlur bool
	// Variant picks another cloak pattern of the same strength; 0 is the
	// first. Cloak masks only.
	Variant int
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
		if m.Variant < 0 || m.Variant > 0 && m.Style != StyleCloak {
			return fmt.Errorf("%w: box %d: variant applies only to cloaks and is not negative", ErrMasks, i+1)
		}
		if m.FaintBlur && m.Style != StyleCloak {
			return fmt.Errorf("%w: box %d: faint blur applies only to cloaks", ErrMasks, i+1)
		}
		switch m.Style {
		case StyleCloak:
			if _, ok := CloakLevels[m.Level]; !ok {
				return fmt.Errorf("%w: box %d has unknown cloak level %q", ErrMasks, i+1, m.Level)
			}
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

// CloakProgress reports a cloak being computed. Face counts from 1 across the
// cloak boxes; Step counts the optimisation steps done for it.
type CloakProgress struct {
	Face, Faces int
	Step, Steps int
}

// Render builds an export from the snapshot with every mask applied in order,
// in the snapshot's output format, carrying only the source's colour profile.
// The result has been checked with Verify.
func (s *Snapshot) Render(masks []Mask) ([]byte, error) {
	return s.RenderContext(context.Background(), masks, nil)
}

// RenderContext is Render with cloaks that can be cancelled. progress, when
// not nil, is called after every cloak step. A cancelled render returns the
// context's error and no data.
func (s *Snapshot) RenderContext(ctx context.Context, masks []Mask, progress func(CloakProgress)) ([]byte, error) {
	return s.renderContext(ctx, masks, JPEGQuality, progress)
}

func (s *Snapshot) render(masks []Mask, quality int) ([]byte, error) {
	return s.renderContext(context.Background(), masks, quality, nil)
}

func (s *Snapshot) renderContext(ctx context.Context, masks []Mask, quality int, progress func(CloakProgress)) ([]byte, error) {
	if err := Validate(masks, s.Width(), s.Height()); err != nil {
		return nil, err
	}
	s, masks = s.forMasks(masks)
	img, err := s.maskedContext(ctx, masks, progress)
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

// SharingEdge is the long edge of a copy saved with a cloak. Social apps
// shrink photos to about this size when they are posted, and a cloak built
// for the posted size survives the upload far better than one built at full
// resolution and shrunk by the app (Checkpoint C2c).
const SharingEdge = 1080

// sharingSize is the size of a copy saved with a cloak: the photo shrunk to
// SharingEdge on its long side, or its own size when already smaller.
func (s *Snapshot) sharingSize() (w, h int) {
	w, h = s.Width(), s.Height()
	if long := max(w, h); long > SharingEdge {
		return max(1, w*SharingEdge/long), max(1, h*SharingEdge/long)
	}
	return w, h
}

// OutputSize is the size Save writes for masks: the sharing size when any
// mask is a cloak, else the photo's size.
func (s *Snapshot) OutputSize(masks []Mask) (w, h int) {
	for _, m := range masks {
		if m.Style == StyleCloak {
			return s.sharingSize()
		}
	}
	return s.Width(), s.Height()
}

// forMasks is the snapshot and masks to render: for a cloak, the photo
// shrunk to its sharing size with every mask scaled to match.
func (s *Snapshot) forMasks(masks []Mask) (*Snapshot, []Mask) {
	w, h := s.OutputSize(masks)
	if w == s.Width() && h == s.Height() {
		return s, masks
	}
	kx, ky := float64(w)/float64(s.Width()), float64(h)/float64(s.Height())
	small := &Snapshot{img: s.sharingCopy(w, h), source: s.source, icc: s.icc, cloaks: s.cloaks}
	out := make([]Mask, len(masks))
	for i, m := range masks {
		x0, y0 := int(math.Floor(float64(m.X)*kx)), int(math.Floor(float64(m.Y)*ky))
		x1 := min(w, int(math.Ceil(float64(m.X+m.Width)*kx)))
		y1 := min(h, int(math.Ceil(float64(m.Y+m.Height)*ky)))
		m.Rect = Rect{X: x0, Y: y0, Width: max(1, x1-x0), Height: max(1, y1-y0)}
		out[i] = m
	}
	return small, out
}

// cloakKey names one computed cloak: the box as rendered and everything
// that changes its result.
type cloakKey struct {
	Rect
	Level     CloakLevel
	FaintBlur bool
	Variant   int
}

// cloakCache keeps the cloaks computed for one photo, so a preview, or the
// app computing every face ahead of time, makes the save instant. Safe for
// concurrent use; each key is computed once even when asked for twice.
type cloakCache struct {
	mu     sync.Mutex
	done   map[cloakKey]*cloakEntry
	share  *image.RGBA
	shareW int
}

type cloakEntry struct {
	ready chan struct{}
	delta cloakDelta
	err   error
}

// noFaceError wraps ErrNoFace or ErrCloakFace from cloakFor so the caller
// can name the box.
type noFaceError struct{ err error }

func (e *noFaceError) Error() string { return e.err.Error() }
func (e *noFaceError) Unwrap() error { return e.err }

// sharingCopy is the photo shrunk to w x h, made once per photo.
func (s *Snapshot) sharingCopy(w, h int) *image.RGBA {
	if s.cloaks == nil {
		return s.shrunk(w, h)
	}
	c := s.cloaks
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.share == nil || c.shareW != w {
		c.share, c.shareW = s.shrunk(w, h), w
	}
	return c.share
}

// cloakFor is the cloak for mask m (in s's pixels), from the cache when it
// was computed before. It is computed on the photo with only m's own faint
// blur, and seeded by the box and m.Variant, so it does not depend on the
// other boxes: a preview of one box matches the save of all.
func (s *Snapshot) cloakFor(ctx context.Context, m Mask, progress func(done, total int)) (cloakDelta, error) {
	key := cloakKey{m.Rect, m.Level, m.FaintBlur, m.Variant}
	var e *cloakEntry
	if c := s.cloaks; c != nil {
		c.mu.Lock()
		if c.done == nil {
			c.done = map[cloakKey]*cloakEntry{}
		}
		old, ok := c.done[key]
		if !ok {
			e = &cloakEntry{ready: make(chan struct{})}
			c.done[key] = e
		}
		c.mu.Unlock()
		if ok {
			select {
			case <-old.ready:
			case <-ctx.Done():
				return cloakDelta{}, ctx.Err()
			}
			if old.err == nil {
				return old.delta, nil
			}
			// A failed or cancelled computation is not kept; try again.
			c.mu.Lock()
			if c.done[key] == old {
				e = &cloakEntry{ready: make(chan struct{})}
				c.done[key] = e
			} else {
				e = nil
			}
			c.mu.Unlock()
			if e == nil {
				return s.cloakFor(ctx, m, progress)
			}
		}
	}
	d, err := s.computeFor(ctx, m, progress)
	if e != nil {
		e.delta, e.err = d, err
		if err != nil {
			s.cloaks.mu.Lock()
			if s.cloaks.done[key] == e {
				delete(s.cloaks.done, key)
			}
			s.cloaks.mu.Unlock()
		}
		close(e.ready)
	}
	return d, err
}

func (s *Snapshot) computeFor(ctx context.Context, m Mask, progress func(done, total int)) (cloakDelta, error) {
	face, ok := findFace(s, m.Rect)
	if !ok {
		return cloakDelta{}, &noFaceError{ErrNoFace}
	}
	work := s
	if m.FaintBlur {
		img := blank(s.img, s.Width(), s.Height())
		dst, _, _ := raster(img)
		src, _, _ := raster(s.img)
		copy(dst, src)
		newRaster(img).blurOval(m.Rect, FaintBlur*float64(m.Width))
		work = &Snapshot{img: img, source: s.source, icc: s.icc}
	}
	p := CloakLevels[m.Level]
	p.Seed = uint64(m.X)<<42 ^ uint64(m.Y)<<21 ^ uint64(m.Width)<<10 ^ uint64(m.Height) ^ uint64(m.Variant)*0x9e3779b97f4a7c15
	d, err := computeCloak(work, ctx, face, p, progress)
	if errors.Is(err, ErrCloakFace) {
		return cloakDelta{}, &noFaceError{err}
	}
	return d, err
}

// ErrNoFace means a cloak box has no face the cloak can work on.
var ErrNoFace = errors.New("redact: no face to cloak in the box")

// CloakBoxError names the cloak box (Index, from 0 in the masks given) that
// could not be cloaked. It unwraps to ErrNoFace or ErrCloakFace.
type CloakBoxError struct {
	Index int
	Err   error
}

func (e *CloakBoxError) Error() string {
	return fmt.Sprintf("redact: box %d cannot be cloaked: %v", e.Index+1, e.Err)
}

func (e *CloakBoxError) Unwrap() error { return e.Err }

// Seams for tests, which cannot draw a face the detector accepts and cannot
// afford a real cloak.
var (
	findFace     = (*Snapshot).FaceIn
	computeCloak = (*Snapshot).cloak
)

// CanCloak reports whether a cloak can be computed for the face in r: the
// detector finds a face there and it is large enough.
func (s *Snapshot) CanCloak(r Rect) bool {
	if r.Width < 1 || r.Height < 1 || r.X < 0 || r.Y < 0 ||
		r.X > s.Width()-r.Width || r.Y > s.Height()-r.Height {
		return false
	}
	f, ok := findFace(s, r)
	return ok && f.Width >= minCloakFace && f.Height >= minCloakFace
}

// masked is a copy of the snapshot with each mask applied in order.
func (s *Snapshot) masked(masks []Mask) (image.Image, error) {
	return s.maskedContext(context.Background(), masks, nil)
}

// maskedContext applies cloak masks first: each cloak comes from cloakFor
// (cached, or computed on the photo with only its own faint blur), the faint
// blurs are applied, then the cloaks are added. Box and blur
// masks follow in order. For JPEG output an opaque box first grows outward to
// whole 16-pixel blocks, clipped at the image edge, so compression cannot
// smear colour into it.
func (s *Snapshot) maskedContext(ctx context.Context, masks []Mask, progress func(CloakProgress)) (image.Image, error) {
	w, h := s.Width(), s.Height()
	if err := Validate(masks, w, h); err != nil {
		return nil, err
	}
	src, _, _ := raster(s.img)
	dst := blank(s.img, w, h)
	pix, _, _ := raster(dst)
	copy(pix, src)
	r := newRaster(dst)

	faces := 0
	for _, m := range masks {
		if m.Style == StyleCloak {
			faces++
		}
	}
	var deltas []cloakDelta
	for i, m := range masks {
		if m.Style != StyleCloak {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := len(deltas) + 1
		var report func(done, total int)
		if progress != nil {
			report = func(done, total int) {
				progress(CloakProgress{Face: n, Faces: faces, Step: done, Steps: total})
			}
		}
		d, err := s.cloakFor(ctx, m, report)
		if noFace, ok := errors.AsType[*noFaceError](err); ok {
			return nil, &CloakBoxError{Index: i, Err: noFace.err}
		}
		if err != nil {
			return nil, err
		}
		if m.FaintBlur {
			r.blurOval(m.Rect, FaintBlur*float64(m.Width))
		}
		deltas = append(deltas, d)
	}
	for _, d := range deltas {
		applyCloak(dst, d)
	}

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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return dst, nil
}

// Verify checks an export: it is in the output format, scrub finds no
// metadata in it, and it decodes to the snapshot's size or, for a copy with a
// cloak, its sharing size.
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
	sw, sh := s.sharingSize()
	if (cfg.Width != s.Width() || cfg.Height != s.Height()) && (cfg.Width != sw || cfg.Height != sh) {
		return fmt.Errorf("redact: export is %dx%d, want %dx%d", cfg.Width, cfg.Height, s.Width(), s.Height())
	}
	return nil
}

// ChangeGain magnifies the cloak's change in CloakPreview.Change: most of it
// is a few levels of brightness, invisible unmagnified.
const ChangeGain = 8

// cloakPreviewQuality is high so the preview's own compression does not
// hide or add texture next to the cloak's.
const cloakPreviewQuality = 92

// CloakPreview is one cloak box as it will be saved: the face region of the
// sharing copy before and after, as JPEGs at the size they will be posted,
// and Change, the difference between them magnified ChangeGain times (black
// where nothing changed).
type CloakPreview struct {
	Before, After, Change []byte
	// Region is the area shown, in the photo's pixels.
	Region Rect
}

// PreviewCloak computes the cloak for m (a cloak mask, with its faint blur
// if set) exactly as Save would, and returns the face region before and
// after. progress and cancellation work as in RenderContext.
func (s *Snapshot) PreviewCloak(ctx context.Context, m Mask, progress func(CloakProgress)) (CloakPreview, error) {
	if m.Style != StyleCloak {
		return CloakPreview{}, fmt.Errorf("%w: preview needs a cloak box", ErrMasks)
	}
	if err := Validate([]Mask{m}, s.Width(), s.Height()); err != nil {
		return CloakPreview{}, err
	}
	small, ms := s.forMasks([]Mask{m})
	after, err := small.maskedContext(ctx, ms, progress)
	if err != nil {
		return CloakPreview{}, err
	}
	r := ms[0].Rect
	pad := r.Width / 2
	area := image.Rect(r.X-pad, r.Y-pad, r.X+r.Width+pad, r.Y+r.Height+pad).Intersect(small.img.Bounds())
	cropOf := func(img image.Image) *image.RGBA {
		crop := image.NewRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
		draw.Draw(crop, crop.Rect, img, area.Min, draw.Src)
		return crop
	}
	enc := func(crop *image.RGBA) ([]byte, error) {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, crop, &jpeg.Options{Quality: cloakPreviewQuality}); err != nil {
			return nil, fmt.Errorf("redact: preview: %w", err)
		}
		return buf.Bytes(), nil
	}
	before, done := cropOf(small.img), cropOf(after)
	change := image.NewRGBA(before.Rect)
	for i := 0; i < len(change.Pix); i += 4 {
		for c := range 3 {
			d := int(done.Pix[i+c]) - int(before.Pix[i+c])
			change.Pix[i+c] = uint8(min(255, ChangeGain*max(d, -d)))
		}
		change.Pix[i+3] = 0xFF
	}
	var out CloakPreview
	for _, e := range []struct {
		dst *[]byte
		img *image.RGBA
	}{{&out.Before, before}, {&out.After, done}, {&out.Change, change}} {
		if *e.dst, err = enc(e.img); err != nil {
			return CloakPreview{}, err
		}
	}
	kx, ky := float64(s.Width())/float64(small.Width()), float64(s.Height())/float64(small.Height())
	out.Region = Rect{
		X: int(float64(area.Min.X) * kx), Y: int(float64(area.Min.Y) * ky),
		Width: int(float64(area.Dx()) * kx), Height: int(float64(area.Dy()) * ky),
	}
	return out, nil
}

// RenderImage is the redacted photo as Save would write it (the sharing
// copy when any mask is a cloak), in memory and not encoded, for checking
// recognition before saving. Cloaks come from the cache when they were
// computed before; any that were not are computed now, reporting progress.
func (s *Snapshot) RenderImage(ctx context.Context, masks []Mask, progress func(CloakProgress)) (image.Image, error) {
	if err := Validate(masks, s.Width(), s.Height()); err != nil {
		return nil, err
	}
	small, ms := s.forMasks(masks)
	return small.maskedContext(ctx, ms, progress)
}
