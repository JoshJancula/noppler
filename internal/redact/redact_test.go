package redact

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/scrub"
)

// Benign marker strings standing in for real metadata values.
const (
	secretMake = "FixtureCamCo"
	secretGPS  = "FIXTUREGPSVALUE"
)

func pngChunk(typ string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	b = append(b, typ...)
	b = append(b, data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

func jpegSegment(marker byte, payload []byte) []byte {
	n := len(payload) + 2
	return append([]byte{0xFF, marker, byte(n >> 8), byte(n)}, payload...)
}

// exifTIFF is a big-endian TIFF with Orientation, Make, and a GPS IFD.
func exifTIFF(orientation uint16) []byte {
	be := binary.BigEndian
	b := []byte("MM\x00\x2a")
	b = be.AppendUint32(b, 8)
	const n = 3
	dataAt := 8 + 2 + 12*n + 4
	gpsAt := dataAt + len(secretMake) + 1
	b = be.AppendUint16(b, n)
	entry := func(tag, typ uint16, count, val uint32) {
		b = be.AppendUint16(b, tag)
		b = be.AppendUint16(b, typ)
		b = be.AppendUint32(b, count)
		b = be.AppendUint32(b, val)
	}
	entry(0x010F, 2, uint32(len(secretMake)+1), uint32(dataAt))
	entry(0x0112, 3, 1, uint32(orientation)<<16)
	entry(0x8825, 4, 1, uint32(gpsAt))
	b = be.AppendUint32(b, 0)
	b = append(append(b, secretMake...), 0)
	b = be.AppendUint16(b, 1)
	entry(0x0001, 2, uint32(len(secretGPS)+1), uint32(gpsAt+2+12+4))
	b = be.AppendUint32(b, 0)
	return append(append(b, secretGPS...), 0)
}

// fakeICC is a structurally valid profile header followed by filler.
func fakeICC(n int) []byte {
	b := make([]byte, n)
	binary.BigEndian.PutUint32(b, uint32(n))
	copy(b[36:], "acsp")
	for i := 128; i < n; i++ {
		b[i] = byte(i * 7)
	}
	return b
}

func encodePNG(t *testing.T, img image.Image, extra ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	base := buf.Bytes()
	ihdrEnd := 8 + 12 + 13
	out := append([]byte(nil), base[:ihdrEnd]...)
	for _, c := range extra {
		out = append(out, c...)
	}
	return append(out, base[ihdrEnd:]...)
}

func encodeJPEG(t *testing.T, img image.Image, quality int, segments ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	out := []byte{0xFF, 0xD8}
	for _, s := range segments {
		out = append(out, s...)
	}
	return append(out, buf.Bytes()[2:]...)
}

func decode(t *testing.T, data []byte) *Snapshot {
	t.Helper()
	s, err := Decode(context.Background(), data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// letters are six distinct colours laid out as stored rows "abc" / "def".
var letters = []color.NRGBA{
	{250, 10, 10, 255}, {10, 250, 10, 255}, {10, 10, 250, 255},
	{250, 250, 10, 255}, {10, 250, 250, 255}, {250, 10, 250, 255},
}

// letterImage draws the 3x2 letter grid with each letter as a cell by cell
// block.
func letterImage(cell int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 3*cell, 2*cell))
	for y := range 2 * cell {
		for x := range 3 * cell {
			img.SetNRGBA(x, y, letters[(y/cell)*3+x/cell])
		}
	}
	return img
}

// uprightLetters is the expected upright layout for each EXIF orientation,
// written out by hand.
var uprightLetters = map[int][]string{
	1: {"abc", "def"},
	2: {"cba", "fed"},
	3: {"fed", "cba"},
	4: {"def", "abc"},
	5: {"ad", "be", "cf"},
	6: {"da", "eb", "fc"},
	7: {"fc", "eb", "da"},
	8: {"cf", "be", "ad"},
}

func checkLetters(t *testing.T, s *Snapshot, o, cell, tol int) {
	t.Helper()
	want := uprightLetters[o]
	if s.Width() != len(want[0])*cell || s.Height() != len(want)*cell {
		t.Fatalf("orientation %d: size %dx%d", o, s.Width(), s.Height())
	}
	for row, line := range want {
		for col, letter := range line {
			wantC := letters[letter-'a']
			got := color.NRGBAModel.Convert(s.img.At(col*cell+cell/2, row*cell+cell/2)).(color.NRGBA)
			if diff(got.R, wantC.R) > tol || diff(got.G, wantC.G) > tol || diff(got.B, wantC.B) > tol {
				t.Fatalf("orientation %d: cell %d,%d is %v, want %c %v", o, col, row, got, letter, wantC)
			}
		}
	}
}

func diff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestOrientationsPNG(t *testing.T) {
	for o := 1; o <= 8; o++ {
		data := encodePNG(t, letterImage(1), pngChunk("eXIf", exifTIFF(uint16(o))))
		checkLetters(t, decode(t, data), o, 1, 0)
	}
}

func TestOrientationsJPEG(t *testing.T) {
	for o := 1; o <= 8; o++ {
		exif := append([]byte("Exif\x00\x00"), exifTIFF(uint16(o))...)
		data := encodeJPEG(t, letterImage(16), 100, jpegSegment(0xE1, exif))
		checkLetters(t, decode(t, data), o, 16, 12)
	}
}

func TestPixelTypes(t *testing.T) {
	pal := image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{
		color.NRGBA{200, 100, 50, 255}, color.NRGBA{10, 20, 30, 128},
	})
	pal.SetColorIndex(1, 1, 1)
	gray16 := image.NewGray16(image.Rect(0, 0, 4, 4))
	gray16.SetGray16(2, 2, color.Gray16{Y: 0x1234})
	n64 := image.NewNRGBA64(image.Rect(0, 0, 4, 4))
	n64.SetNRGBA64(3, 0, color.NRGBA64{0x1111, 0x2222, 0x3333, 0x4444})

	cases := []struct {
		name string
		img  image.Image
		want image.Image
	}{
		{"paletted to NRGBA", pal, image.NewNRGBA(image.Rect(0, 0, 1, 1))},
		{"gray16 stays 16-bit", gray16, image.NewRGBA64(image.Rect(0, 0, 1, 1))},
		{"NRGBA64 stays 16-bit", n64, image.NewNRGBA64(image.Rect(0, 0, 1, 1))},
		{"alpha PNG", noise(4, 4, true), image.NewNRGBA(image.Rect(0, 0, 1, 1))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := decode(t, encodePNG(t, c.img))
			if got, want := typeName(s.img), typeName(c.want); got != want {
				t.Fatalf("snapshot is %s, want %s", got, want)
			}
			for y := range 4 {
				for x := range 4 {
					if !sameColor(s.img.At(x, y), c.img.At(x, y)) {
						t.Fatalf("pixel %d,%d changed: %v -> %v", x, y, c.img.At(x, y), s.img.At(x, y))
					}
				}
			}
		})
	}
}

func typeName(img image.Image) string {
	switch img.(type) {
	case *image.RGBA:
		return "RGBA"
	case *image.NRGBA:
		return "NRGBA"
	case *image.RGBA64:
		return "RGBA64"
	case *image.NRGBA64:
		return "NRGBA64"
	}
	return "other"
}

func sameColor(a, b color.Color) bool {
	return color.NRGBA64Model.Convert(a) == color.NRGBA64Model.Convert(b)
}

func TestDecodeErrors(t *testing.T) {
	good := encodePNG(t, letterImage(4))
	avif := append(binary.BigEndian.AppendUint32(nil, 24), "ftypavif\x00\x00\x00\x00avifmif1"...)
	cases := []struct {
		name string
		data []byte
		want error
	}{
		{"unknown", []byte("plain text, not a photo"), ErrFormat},
		{"webp", append([]byte("RIFF\x10\x00\x00\x00WEBPVP8L"), make([]byte, 8)...), ErrFormat},
		{"avif", avif, ErrFormat},
		{"truncated png", good[:len(good)/2], ErrCorrupt},
		{"truncated jpeg", encodeJPEG(t, letterImage(16), 90)[:40], ErrCorrupt},
		{"heif without pitm", append(binary.BigEndian.AppendUint32(nil, 24), "ftypheic\x00\x00\x00\x00mif1heic"...), ErrCorrupt},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Decode(context.Background(), c.data, Options{}); !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
		})
	}
}

// hugePNG declares width by height pixels but has no image data.
func hugePNG(w, h uint32) []byte {
	ihdr := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
	ihdr = append(ihdr, 8, 6, 0, 0, 0)
	out := []byte("\x89PNG\r\n\x1a\n")
	out = append(out, pngChunk("IHDR", ihdr)...)
	return append(out, pngChunk("IEND", nil)...)
}

func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

func TestTooLargeAllocatesLittle(t *testing.T) {
	for _, data := range [][]byte{hugePNG(10000, 10000), hugePNG(60000, 60000)} {
		var err error
		n := allocated(func() { _, err = Decode(context.Background(), data, Options{}) })
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("got %v", err)
		}
		if n > 1<<20 {
			t.Fatalf("allocated %d bytes refusing an oversized photo", n)
		}
	}
	if _, err := Decode(context.Background(), hugePNG(7071, 7071), Options{}); errors.Is(err, ErrTooLarge) {
		t.Fatal("a 49.99 MP photo is within the limit")
	}
}

func TestReadFileLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	var rerr error
	n := allocated(func() { _, rerr = ReadFile(path) })
	if !errors.Is(rerr, ErrTooLarge) {
		t.Fatalf("got %v", rerr)
	}
	if n > 1<<20 {
		t.Fatalf("allocated %d bytes refusing an oversized file", n)
	}
	if _, err := Decode(context.Background(), make([]byte, MaxBytes+1), Options{}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestValidate(t *testing.T) {
	const w, h = 100, 50
	many := make([]Rect, MaxMasks+1)
	for i := range many {
		many[i] = Rect{0, 0, 1, 1}
	}
	cases := []struct {
		name  string
		masks []Rect
		ok    bool
	}{
		{"none", nil, true},
		{"whole image", []Rect{{0, 0, w, h}}, true},
		{"last pixel", []Rect{{w - 1, h - 1, 1, 1}}, true},
		{"overlapping", []Rect{{0, 0, 60, 30}, {40, 20, 60, 30}}, true},
		{"limit", many[:MaxMasks], true},
		{"over limit", many, false},
		{"zero width", []Rect{{0, 0, 0, 5}}, false},
		{"zero height", []Rect{{0, 0, 5, 0}}, false},
		{"negative x", []Rect{{-1, 0, 5, 5}}, false},
		{"negative y", []Rect{{0, -1, 5, 5}}, false},
		{"past right", []Rect{{w - 4, 0, 5, 5}}, false},
		{"past bottom", []Rect{{0, h - 4, 5, 5}}, false},
		{"overflow", []Rect{{math.MaxInt - 1, 0, 5, 5}}, false},
		{"one bad among good", []Rect{{0, 0, 5, 5}, {0, 0, w + 1, 5}}, false},
	}
	for _, c := range cases {
		err := Validate(Boxes(c.masks...), w, h)
		if (err == nil) != c.ok {
			t.Fatalf("%s: got %v", c.name, err)
		}
		if err != nil && !errors.Is(err, ErrMasks) {
			t.Fatalf("%s: error %v does not wrap ErrMasks", c.name, err)
		}
	}
}

// noise is an image with random colour and, when alpha, random opacity.
func noise(w, h int, alpha bool) *image.NRGBA {
	r := rand.New(rand.NewPCG(1, 2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2] = uint8(r.Uint32()), uint8(r.Uint32()), uint8(r.Uint32())
		img.Pix[i+3] = 255
		if alpha {
			img.Pix[i+3] = uint8(r.Uint32())
		}
	}
	return img
}

func inAny(x, y int, masks []Rect) bool {
	for _, m := range masks {
		if x >= m.X && x < m.X+m.Width && y >= m.Y && y < m.Y+m.Height {
			return true
		}
	}
	return false
}

func TestPNGExport(t *testing.T) {
	s := decode(t, encodePNG(t, noise(97, 61, true)))
	masks := []Rect{{0, 0, 10, 10}, {90, 55, 7, 6}, {30, 20, 25, 15}, {40, 25, 20, 20}}
	out, err := s.Render(Boxes(masks...))
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	for y := range s.Height() {
		for x := range s.Width() {
			c := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
			if inAny(x, y, masks) {
				if c != (color.NRGBA{0, 0, 0, 255}) {
					t.Fatalf("masked pixel %d,%d is %v", x, y, c)
				}
			} else if !sameColor(c, s.img.At(x, y)) {
				t.Fatalf("pixel %d,%d changed: %v -> %v", x, y, s.img.At(x, y), c)
			}
		}
	}
}

func Test16BitPNGExportStays16Bit(t *testing.T) {
	src := image.NewNRGBA64(image.Rect(0, 0, 8, 8))
	for i := range src.Pix {
		src.Pix[i] = byte(i*37 + 1)
	}
	s := decode(t, encodePNG(t, src))
	out, err := s.Render(Boxes(Rect{2, 2, 3, 3}))
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.(*image.NRGBA64); !ok {
		t.Fatalf("export decoded as %T, want 16-bit", got)
	}
	if !sameColor(got.At(0, 0), src.At(0, 0)) || !sameColor(got.At(3, 3), color.Black) {
		t.Fatal("16-bit pixels not kept or mask not black")
	}
}

func TestJPEGExport(t *testing.T) {
	s := decode(t, encodeJPEG(t, noise(203, 101, false), 95))
	masks := []Rect{{5, 7, 20, 11}, {180, 90, 23, 11}, {100, 40, 1, 1}}
	img, err := s.masked(Boxes(masks...))
	if err != nil {
		t.Fatal(err)
	}
	pix, stride, _ := raster(img)
	grown := []Rect{{0, 0, 32, 32}, {176, 80, 27, 21}, {96, 32, 16, 16}}
	for _, g := range grown {
		for y := g.Y; y < g.Y+g.Height; y++ {
			for x := g.X; x < g.X+g.Width; x++ {
				if p := pix[y*stride+4*x : y*stride+4*x+4]; !bytes.Equal(p, []byte{0, 0, 0, 255}) {
					t.Fatalf("encoder input at %d,%d is %v, not black", x, y, p)
				}
			}
		}
	}
	out, err := s.Render(Boxes(masks...))
	if err != nil {
		t.Fatal(err)
	}
	got, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	for y := range s.Height() {
		for x := range s.Width() {
			if !inAny(x, y, masks) {
				continue
			}
			r, g, b, _ := got.At(x, y).RGBA()
			if r>>8 > 2 || g>>8 > 2 || b>>8 > 2 {
				t.Fatalf("masked pixel %d,%d decodes as %d,%d,%d", x, y, r>>8, g>>8, b>>8)
			}
		}
	}
}

func TestExportsAreIndependent(t *testing.T) {
	s := decode(t, encodePNG(t, noise(40, 30, false)))
	pix, _, _ := raster(s.img)
	before := append([]byte(nil), pix...)
	if _, err := s.Render(Boxes(Rect{0, 0, 20, 30})); err != nil {
		t.Fatal(err)
	}
	out, err := s.Render(Boxes(Rect{20, 0, 20, 30}))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, pix) {
		t.Fatal("rendering changed the snapshot")
	}
	got, _ := png.Decode(bytes.NewReader(out))
	for y := range 30 {
		for x := range 20 {
			if !sameColor(got.At(x, y), s.img.At(x, y)) {
				t.Fatalf("first export's mask leaked into the second at %d,%d", x, y)
			}
		}
	}
}

func TestExportCarriesOnlyTheProfile(t *testing.T) {
	icc := fakeICC(700)
	xmp := append([]byte("http://ns.adobe.com/xap/1.0/\x00"),
		`<x:xmpmeta><rdf:RDF><rdf:Description exif:GPSLatitude="`+secretGPS+`"/></rdf:RDF></x:xmpmeta>`...)
	iccSeg := append(append([]byte("ICC_PROFILE\x00"), 1, 1), icc...)
	jpg := encodeJPEG(t, letterImage(16), 90,
		jpegSegment(0xE1, append([]byte("Exif\x00\x00"), exifTIFF(1)...)),
		jpegSegment(0xE1, xmp),
		jpegSegment(0xE2, iccSeg),
		jpegSegment(0xFE, []byte("comment "+secretMake)),
	)
	jpg = append(jpg, 0xFF, 0xD8, 0xFF, 0xE1) // trailing extra image
	jpg = append(jpg, secretGPS...)

	pngData := encodePNG(t, letterImage(4),
		pngChunk("iCCP", append([]byte("p\x00\x00"), zlibBytes(t, icc)...)),
		pngChunk("eXIf", exifTIFF(1)),
		pngChunk("tEXt", []byte("Software\x00"+secretMake)),
	)
	for name, data := range map[string][]byte{"jpeg": jpg, "png": pngData} {
		t.Run(name, func(t *testing.T) {
			if _, _, found, _ := scrub.Image(data, false); len(found) == 0 {
				t.Fatal("fixture should carry metadata")
			}
			s := decode(t, data)
			if !s.HasProfile() {
				t.Fatal("profile not read from the source")
			}
			out, err := s.Render(Boxes(Rect{0, 0, 2, 2}))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(scrub.ICCProfile(out), icc) {
				t.Fatal("profile not carried into the export")
			}
			if _, _, found, err := scrub.Image(out, false); err != nil || len(found) > 0 {
				t.Fatalf("export carries metadata: %v %+v", err, found)
			}
			for _, secret := range []string{secretMake, secretGPS} {
				if bytes.Contains(out, []byte(secret)) {
					t.Fatalf("export contains %q", secret)
				}
			}
		})
	}
}

func zlibBytes(t *testing.T, b []byte) []byte {
	t.Helper()
	out, err := scrub.SetICCProfile(encodePNG(t, image.NewGray(image.Rect(0, 0, 1, 1))), b)
	if err != nil {
		t.Fatal(err)
	}
	// The iCCP chunk follows IHDR: length, type, name, NUL, method, data.
	n := int(binary.BigEndian.Uint32(out[33:]))
	body := out[41 : 41+n]
	_, rest, _ := bytes.Cut(body, []byte{0})
	return rest[1:]
}

func TestSuggestOnBlankImage(t *testing.T) {
	s := decode(t, encodePNG(t, image.NewGray(image.Rect(0, 0, 300, 200))))
	boxes, st := s.Suggest(DefaultDetect)
	if st != StatusNone || boxes != nil {
		t.Fatalf("got %v %v", st, boxes)
	}
}

// heicFixture is a HEIF with a primary grid item of w by h and a colour
// profile, and no image data: the fake decoder supplies pixels.
func heicFixture(w, h uint32, icc []byte) []byte {
	be := binary.BigEndian
	box := func(typ string, parts ...[]byte) []byte {
		body := bytes.Join(parts, nil)
		return append(append(be.AppendUint32(nil, uint32(8+len(body))), typ...), body...)
	}
	full := func(typ string, parts ...[]byte) []byte {
		return box(typ, append([]byte{0, 0, 0, 0}, bytes.Join(parts, nil)...))
	}
	ipco := box("ipco",
		full("ispe", be.AppendUint32(be.AppendUint32(nil, w), h)),
		box("colr", []byte("prof"), icc))
	ipma := full("ipma", be.AppendUint32(nil, 1), be.AppendUint16(nil, 1), []byte{2, 1, 2})
	meta := full("meta",
		full("hdlr", []byte("\x00\x00\x00\x00pict\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")),
		full("pitm", be.AppendUint16(nil, 1)),
		box("iprp", ipco, ipma))
	return append(box("ftyp", []byte("heic\x00\x00\x00\x00mif1heic")), meta...)
}

func writeBMP(path string, img image.Image) error {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rowLen := (w*3 + 3) &^ 3
	le := binary.LittleEndian
	out := []byte("BM")
	out = le.AppendUint32(out, uint32(bmpHeader+rowLen*h))
	out = le.AppendUint32(out, 0)
	out = le.AppendUint32(out, bmpHeader)
	out = le.AppendUint32(out, 40)
	out = le.AppendUint32(out, uint32(w))
	out = le.AppendUint32(out, uint32(h))
	out = le.AppendUint16(out, 1)
	out = le.AppendUint16(out, 24)
	out = append(out, make([]byte, 24)...)
	for y := h - 1; y >= 0; y-- {
		row := make([]byte, rowLen)
		for x := range w {
			r, g, bl, _ := img.At(x, y).RGBA()
			row[3*x], row[3*x+1], row[3*x+2] = byte(bl>>8), byte(g>>8), byte(r>>8)
		}
		out = append(out, row...)
	}
	return os.WriteFile(path, out, 0o600)
}

type fakeFrames struct {
	version string
	ok      bool
	frame   image.Image
	block   bool
	header  []byte // written instead of frame when set
	calls   int
	work    string
}

func (f *fakeFrames) Doctor(context.Context) ffmpeg.DoctorReport {
	return ffmpeg.DoctorReport{FFmpegOK: f.ok, FFmpegVer: f.version, Notes: []string{"fake"}}
}

func (f *fakeFrames) ExtractFrame(ctx context.Context, in, out string) error {
	f.calls++
	if _, err := os.Stat(in); err != nil {
		return err
	}
	if f.block {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.header != nil {
		return os.WriteFile(out, f.header, 0o600)
	}
	return writeBMP(out, f.frame)
}

func (f *fakeFrames) options() Options {
	return Options{
		Frames:      func(dir string) (FrameExtractor, error) { f.work = dir; return f, nil },
		HEICTimeout: 200 * time.Millisecond,
	}
}

func TestHEICDecode(t *testing.T) {
	icc := fakeICC(400)
	frame := noise(30, 20, false)
	f := &fakeFrames{version: "ffmpeg version 9.1 Copyright (c) 2000-2026", ok: true, frame: frame}
	s, err := Decode(context.Background(), heicFixture(30, 20, icc), f.options())
	if err != nil {
		t.Fatal(err)
	}
	if s.Source() != scrub.FormatHEIF || s.Output() != scrub.FormatJPEG || !s.HasProfile() {
		t.Fatalf("source %s output %s profile %v", s.Source(), s.Output(), s.HasProfile())
	}
	for y := range 20 {
		for x := range 30 {
			if !sameColor(s.img.At(x, y), frame.At(x, y)) {
				t.Fatalf("BMP pixel %d,%d read wrong", x, y)
			}
		}
	}
	if _, err := os.Stat(f.work); !os.IsNotExist(err) {
		t.Fatal("work folder left behind")
	}
	out, err := s.Render(Boxes(Rect{0, 0, 5, 5}))
	if err != nil {
		t.Fatal(err)
	}
	if scrub.Detect(out) != scrub.FormatJPEG || !bytes.Equal(scrub.ICCProfile(out), icc) {
		t.Fatal("HEIC export should be JPEG with the profile")
	}
}

func TestHEICRotatedDecodeAccepted(t *testing.T) {
	f := &fakeFrames{version: "ffmpeg version n9.1", ok: true, frame: noise(20, 30, false)}
	s, err := Decode(context.Background(), heicFixture(30, 20, nil), f.options())
	if err != nil || s.Width() != 20 || s.Height() != 30 {
		t.Fatalf("rotated decode: %v", err)
	}
}

func TestHEICErrors(t *testing.T) {
	bigHeader := make([]byte, bmpHeader)
	copy(bigHeader, "BM")
	binary.LittleEndian.PutUint32(bigHeader[10:], bmpHeader)
	binary.LittleEndian.PutUint32(bigHeader[14:], 40)
	binary.LittleEndian.PutUint32(bigHeader[18:], 10000)
	binary.LittleEndian.PutUint32(bigHeader[22:], 10000)
	binary.LittleEndian.PutUint16(bigHeader[28:], 24)

	v9 := "ffmpeg version 9.1"
	cases := []struct {
		name      string
		data      []byte
		f         *fakeFrames
		want      error
		wantCalls int
	}{
		{"too large before decoding", heicFixture(10000, 6000, nil), &fakeFrames{version: v9, ok: true}, ErrTooLarge, 0},
		{"too large after decoding", heicFixture(100, 100, nil), &fakeFrames{version: v9, ok: true, header: bigHeader}, ErrTooLarge, 1},
		{"ffmpeg 5.1", heicFixture(30, 20, nil), &fakeFrames{version: "ffmpeg version 5.1.6-0+deb12u1", ok: true}, ErrHEICFFmpeg, 0},
		{"git snapshot", heicFixture(30, 20, nil), &fakeFrames{version: "ffmpeg version N-118000-gabc", ok: true}, ErrHEICFFmpeg, 0},
		{"no ffmpeg", heicFixture(30, 20, nil), &fakeFrames{}, ErrHEICFFmpeg, 0},
		{"timeout", heicFixture(30, 20, nil), &fakeFrames{version: v9, ok: true, block: true}, ErrHEICUnsupported, 1},
		{"one tile only", heicFixture(1024, 1024, nil), &fakeFrames{version: v9, ok: true, frame: noise(512, 512, false)}, ErrHEICUnsupported, 1},
		{"not a BMP", heicFixture(30, 20, nil), &fakeFrames{version: v9, ok: true, header: []byte("garbage")}, ErrHEICUnsupported, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var err error
			n := allocated(func() { _, err = Decode(context.Background(), c.data, c.f.options()) })
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if c.f.calls != c.wantCalls {
				t.Fatalf("ffmpeg ran %d times, want %d", c.f.calls, c.wantCalls)
			}
			if c.want == ErrTooLarge && n > 1<<20 {
				t.Fatalf("allocated %d bytes refusing an oversized photo", n)
			}
			if c.f.work != "" {
				if _, err := os.Stat(c.f.work); !os.IsNotExist(err) {
					t.Fatal("work folder left behind")
				}
			}
		})
	}
}

func TestFFmpegMajor(t *testing.T) {
	cases := map[string]int{
		"ffmpeg version 9.1 Copyright (c) 2000-2026 the FFmpeg developers": 9,
		"ffmpeg version n10.0":                     10,
		"ffmpeg version 8.0.1":                     8,
		"ffmpeg version 5.1.6-0+deb12u1 Copyright": 5,
	}
	for line, want := range cases {
		if got, ok := ffmpegMajor(line); !ok || got != want {
			t.Fatalf("%q: %d %v", line, got, ok)
		}
	}
	for _, line := range []string{"", "ffmpeg version N-118000-gabc", "something else"} {
		if _, ok := ffmpegMajor(line); ok {
			t.Fatalf("%q should have no version", line)
		}
	}
}
