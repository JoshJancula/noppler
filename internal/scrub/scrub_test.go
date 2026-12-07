package scrub

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
)

// Benign marker strings standing in for real metadata values.
const (
	secretMake = "FixtureCamCo"
	secretGPS  = "FIXTUREGPSVALUE"
)

// fixtureTIFF builds a little-endian TIFF with Make, Orientation, an Exif IFD
// (DateTimeOriginal), and a GPS IFD (one entry).
func fixtureTIFF(orientation uint16) []byte {
	le := binary.LittleEndian
	var b []byte
	b = append(b, "II*\x00"...)
	b = le.AppendUint32(b, 8)
	// IFD0 at 8: 4 entries
	ifd0 := 8
	nEntries := 4
	dataAt := ifd0 + 2 + 12*nEntries + 4
	exifIFD := dataAt + len(secretMake) + 1
	gpsIFD := exifIFD + 2 + 12 + 4
	gpsData := gpsIFD + 2 + 12 + 4
	b = le.AppendUint16(b, uint16(nEntries))
	entry := func(tag, typ uint16, count, val uint32) {
		b = le.AppendUint16(b, tag)
		b = le.AppendUint16(b, typ)
		b = le.AppendUint32(b, count)
		b = le.AppendUint32(b, val)
	}
	entry(0x010F, 2, uint32(len(secretMake)+1), uint32(dataAt))
	entry(0x0112, 3, 1, uint32(orientation))
	entry(0x8769, 4, 1, uint32(exifIFD))
	entry(0x8825, 4, 1, uint32(gpsIFD))
	b = le.AppendUint32(b, 0)
	b = append(b, secretMake...)
	b = append(b, 0)
	// Exif IFD: DateTimeOriginal (value offset unused by parser)
	b = le.AppendUint16(b, 1)
	entry(0x9003, 2, 20, 0)
	b = le.AppendUint32(b, 0)
	// GPS IFD: one ASCII entry pointing at marker text
	b = le.AppendUint16(b, 1)
	entry(0x0001, 2, uint32(len(secretGPS)+1), uint32(gpsData))
	b = le.AppendUint32(b, 0)
	b = append(b, secretGPS...)
	return append(b, 0)
}

func testImage() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for x := 0; x < 16; x++ {
		for y := 0; y < 8; y++ {
			img.Set(x, y, color.RGBA{uint8(x * 16), uint8(y * 32), 90, 255})
		}
	}
	return img
}

func jpegFixture(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, testImage(), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	base := buf.Bytes()
	seg := func(marker byte, payload []byte) []byte {
		n := len(payload) + 2
		return append([]byte{0xFF, marker, byte(n >> 8), byte(n)}, payload...)
	}
	var out []byte
	out = append(out, 0xFF, 0xD8)
	out = append(out, seg(0xE1, append([]byte("Exif\x00\x00"), fixtureTIFF(6)...))...)
	out = append(out, seg(0xE1, append(append([]byte(nil), xmpID...),
		`<x:xmpmeta><rdf:RDF><rdf:Description exif:GPSLatitude="`+secretGPS+`" tiff:Make="`+secretMake+`"/></rdf:RDF></x:xmpmeta>`...))...)
	out = append(out, seg(0xE2, []byte("MPF\x00 fixture"))...)
	out = append(out, seg(0xED, []byte("Photoshop 3.0\x00 "+secretMake))...)
	out = append(out, seg(0xFE, []byte("comment "+secretMake))...)
	out = append(out, base[2:]...)
	// Trailing secondary image with its own metadata, as phones embed.
	out = append(out, 0xFF, 0xD8, 0xFF, 0xE1)
	out = append(out, secretGPS...)
	return out
}

func assertNoSecrets(t *testing.T, b []byte) {
	t.Helper()
	for _, s := range []string{secretMake, secretGPS} {
		if bytes.Contains(b, []byte(s)) {
			t.Fatalf("output still contains %q", s)
		}
	}
}

func hasDetail(fs []Finding, cat Category, detail string) bool {
	for _, f := range fs {
		if f.Category == cat && f.Detail == detail {
			return true
		}
	}
	return false
}

func TestJPEGStripsMetadataKeepsPixels(t *testing.T) {
	in := jpegFixture(t)
	out, f, found, err := Image(in, true)
	if err != nil {
		t.Fatal(err)
	}
	if f != FormatJPEG {
		t.Fatalf("format %s", f)
	}
	assertNoSecrets(t, out)
	for _, want := range []struct {
		c Category
		d string
	}{{CatLocation, "GPS"}, {CatDevice, "camera make"}, {CatTime, "capture date"}, {CatLocation, "XMP GPS"}} {
		if !hasDetail(found, want.c, want.d) {
			t.Fatalf("missing finding %v/%s in %+v", want.c, want.d, found)
		}
	}
	if !HasLocation(found) {
		t.Fatal("expected location finding")
	}
	orig, err := jpeg.Decode(bytes.NewReader(jpegFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("clean JPEG does not decode: %v", err)
	}
	if orig.Bounds() != got.Bounds() || orig.At(5, 5) != got.At(5, 5) {
		t.Fatal("pixels changed")
	}
	// Orientation preserved as the only Exif entry; re-scan is clean.
	_, _, again, err := Image(out, true)
	if err != nil || len(again) != 0 {
		t.Fatalf("re-scan not clean: %v %+v", err, again)
	}
	if !bytes.Contains(out, []byte("Exif\x00\x00MM")) {
		t.Fatal("orientation block missing")
	}
	dropped, _, _, _ := Image(in, false)
	if bytes.Contains(dropped, []byte("Exif\x00\x00")) {
		t.Fatal("orientation should be dropped when requested")
	}
}

func TestPNGStripsTextAndExif(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, testImage()); err != nil {
		t.Fatal(err)
	}
	base := buf.Bytes()
	ihdrEnd := 8 + 12 + 13
	var in []byte
	in = append(in, base[:ihdrEnd]...)
	in = append(in, pngChunk("tEXt", []byte("Software\x00"+secretMake))...)
	in = append(in, pngChunk("iTXt", []byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00<rdf:RDF><exif:GPSLatitude>"+secretGPS+"</exif:GPSLatitude></rdf:RDF>"))...)
	in = append(in, pngChunk("eXIf", fixtureTIFF(8))...)
	in = append(in, pngChunk("tIME", []byte{7, 234, 11, 1, 10, 0, 0})...)
	in = append(in, base[ihdrEnd:]...)

	out, _, found, err := Image(in, true)
	if err != nil {
		t.Fatal(err)
	}
	assertNoSecrets(t, out)
	if !hasDetail(found, CatLocation, "GPS") || !hasDetail(found, CatLocation, "XMP GPS") || !hasDetail(found, CatTime, "modified time") {
		t.Fatalf("findings %+v", found)
	}
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("clean PNG does not decode: %v", err)
	}
	if _, _, again, _ := Image(out, true); len(again) != 0 {
		t.Fatalf("re-scan not clean: %+v", again)
	}
}

func TestWebPStripsChunksAndFlags(t *testing.T) {
	vp8x := make([]byte, 10)
	vp8x[0] = vp8xFlagEXIF | vp8xFlagXMP
	var body []byte
	body = append(body, riffChunk("VP8X", vp8x)...)
	body = append(body, riffChunk("VP8L", []byte{0x2f, 1, 2, 3, 4})...)
	body = append(body, riffChunk("EXIF", fixtureTIFF(1))...)
	body = append(body, riffChunk("XMP ", []byte("<rdf:RDF>"+secretGPS+"</rdf:RDF>"))...)
	in := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(4+len(body)))...)
	in = append(in, "WEBP"...)
	in = append(in, body...)

	out, f, found, err := Image(in, true)
	if err != nil || f != FormatWebP {
		t.Fatal(err, f)
	}
	assertNoSecrets(t, out)
	if !hasDetail(found, CatLocation, "GPS") {
		t.Fatalf("findings %+v", found)
	}
	if out[20]&(vp8xFlagEXIF|vp8xFlagXMP) != 0 {
		t.Fatalf("VP8X flags not cleared: %08b", out[20])
	}
	if int(binary.LittleEndian.Uint32(out[4:8])) != len(out)-8 {
		t.Fatal("RIFF size wrong")
	}
}

func heifFixture() []byte {
	box := func(typ string, payload []byte) []byte {
		b := binary.BigEndian.AppendUint32(nil, uint32(8+len(payload)))
		return append(append(b, typ...), payload...)
	}
	full := func(typ string, ver byte, payload []byte) []byte {
		return box(typ, append([]byte{ver, 0, 0, 0}, payload...))
	}
	exif := append([]byte{0, 0, 0, 6}, "Exif\x00\x00"...)
	exif = append(exif, fixtureTIFF(1)...)
	xmp := []byte(`<x:xmpmeta><rdf:RDF><rdf:Description exif:GPSLatitude="` + secretGPS + `"/></rdf:RDF></x:xmpmeta>`)
	pixels := []byte("fake-hevc-image-data")

	infe := func(id uint16, typ, ct string) []byte {
		p := binary.BigEndian.AppendUint16(nil, id)
		p = append(p, 0, 0)
		p = append(p, typ...)
		p = append(p, 0)
		if ct != "" {
			p = append(p, ct...)
			p = append(p, 0)
		}
		return full("infe", 2, p)
	}
	iinf := full("iinf", 0, append(binary.BigEndian.AppendUint16(nil, 3),
		append(append(infe(1, "hvc1", ""), infe(2, "Exif", "")...), infe(3, "mime", "application/rdf+xml")...)...))

	ftyp := box("ftyp", []byte("heic\x00\x00\x00\x00mif1heic"))
	build := func(offsets [3]uint32) []byte {
		p := []byte{0x44, 0x00} // offset_size=4 length_size=4 base=0
		p = binary.BigEndian.AppendUint16(p, 3)
		lens := [3]int{len(pixels), len(exif), len(xmp)}
		for i := 0; i < 3; i++ {
			p = binary.BigEndian.AppendUint16(p, uint16(i+1))
			p = binary.BigEndian.AppendUint16(p, 0) // data_reference_index
			p = binary.BigEndian.AppendUint16(p, 1) // extent_count
			p = binary.BigEndian.AppendUint32(p, offsets[i])
			p = binary.BigEndian.AppendUint32(p, uint32(lens[i]))
		}
		iloc := full("iloc", 0, p)
		meta := full("meta", 0, append(append(full("hdlr", 0, []byte("\x00\x00\x00\x00pict\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")), iinf...), iloc...))
		return append(ftyp, meta...)
	}
	head := build([3]uint32{})
	mdatStart := uint32(len(head) + 8)
	head = build([3]uint32{mdatStart, mdatStart + uint32(len(pixels)), mdatStart + uint32(len(pixels)+len(exif))})
	mdat := box("mdat", append(append(append([]byte(nil), pixels...), exif...), xmp...))
	return append(head, mdat...)
}

func TestHEIFNeutralizesExifAndXMPInPlace(t *testing.T) {
	in := heifFixture()
	if Detect(in) != FormatHEIF {
		t.Fatal("not detected as HEIF")
	}
	out, _, found, err := Image(in, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(in) {
		t.Fatalf("length changed %d -> %d", len(in), len(out))
	}
	assertNoSecrets(t, out)
	if !bytes.Contains(out, []byte("fake-hevc-image-data")) {
		t.Fatal("image data changed")
	}
	if !hasDetail(found, CatLocation, "GPS") || !hasDetail(found, CatLocation, "XMP GPS") || !hasDetail(found, CatDevice, "camera make") {
		t.Fatalf("findings %+v", found)
	}
	if _, _, again, err := Image(out, true); err != nil || len(again) != 0 {
		t.Fatalf("re-scan not clean: %v %+v", err, again)
	}
}

func TestDetectVideoIsMedia(t *testing.T) {
	mp4 := append(binary.BigEndian.AppendUint32(nil, 20), "ftypisom\x00\x00\x02\x00isom"...)
	if Detect(mp4) != FormatMedia {
		t.Fatal("mp4 should go to ffmpeg path")
	}
}

type fakeMedia struct {
	before, after ffmpeg.MediaMeta
	stripped      bool
}

func (f *fakeMedia) Metadata(_ context.Context, path string) (ffmpeg.MediaMeta, error) {
	if strings.Contains(filepath.Base(path), "output") {
		return f.after, nil
	}
	return f.before, nil
}

func (f *fakeMedia) StripMetadata(_ context.Context, _, out string, _ []string) error {
	f.stripped = true
	return os.WriteFile(out, []byte("clean-video"), 0o640)
}

func TestRunMediaVerifiesOutput(t *testing.T) {
	dir := t.TempDir()
	in := writeFile(t, filepath.Join(dir, "clip.mov"), []byte("\x00\x00\x00\x14ftypqt  "))
	fm := &fakeMedia{
		before: ffmpeg.MediaMeta{
			FormatTags: map[string]string{"com.apple.quicktime.location.ISO6709": "x", "make": "x", "major_brand": "qt"},
			Streams:    []ffmpeg.StreamMeta{{CodecType: "video", Tags: map[string]string{"creation_time": "x"}}, {CodecType: "data"}},
		},
		after: ffmpeg.MediaMeta{FormatTags: map[string]string{"major_brand": "qt"}, Streams: []ffmpeg.StreamMeta{{CodecType: "video", Tags: map[string]string{"handler_name": "x"}}}},
	}
	res, err := Run(context.Background(), Options{Input: in, Media: fm})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Verified || !HasLocation(res.Found) || res.Output != filepath.Join(dir, "clip_clean.mov") {
		t.Fatalf("%+v", res)
	}
	if b, _ := os.ReadFile(res.Output); string(b) != "clean-video" {
		t.Fatal("output not written")
	}

	// Leftover metadata after strip must fail and leave no output.
	fm.after.FormatTags["location"] = "x"
	out2 := filepath.Join(dir, "second.mov")
	if _, err := Run(context.Background(), Options{Input: in, Output: out2, Media: fm}); err == nil {
		t.Fatal("expected verification failure")
	}
	if _, err := os.Stat(out2); !os.IsNotExist(err) {
		t.Fatal("output written despite failed verification")
	}
}

func TestRunInspectWritesNothing(t *testing.T) {
	dir := t.TempDir()
	in := writeFile(t, filepath.Join(dir, "p.jpg"), jpegFixture(t))
	res, err := Run(context.Background(), Options{Input: in, InspectOnly: true})
	if err != nil || !HasLocation(res.Found) || res.Output != "" {
		t.Fatalf("%v %+v", err, res)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("inspect wrote files: %v", entries)
	}
}

func TestRunRejectsSameOutput(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "p.jpg")
	_ = os.WriteFile(in, jpegFixture(t), 0o640)
	if _, err := Run(context.Background(), Options{Input: in, Output: in}); err == nil {
		t.Fatal("expected error")
	}
}

func TestRunReplaceOriginal(t *testing.T) {
	dir := t.TempDir()
	in := writeFile(t, filepath.Join(dir, "p.jpg"), jpegFixture(t))
	res, err := Run(context.Background(), Options{Input: in, ReplaceOriginal: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != in {
		t.Fatalf("output %q want %q", res.Output, in)
	}
	if _, err := os.Stat(in); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "p.jpg" {
		t.Fatalf("expected only the replaced original, got %#v", entries)
	}
}

// gpsTIFF builds a big-endian TIFF whose IFD0 has Make and a GPS IFD with
// 37 46 29.64 N, 122 25 9.84 W, altitude 10 m.
func gpsTIFF() []byte {
	be := binary.BigEndian
	rat := func(b []byte, n, d uint32) []byte { return be.AppendUint32(be.AppendUint32(b, n), d) }
	var b []byte
	b = append(b, "MM\x00\x2a"...)
	b = be.AppendUint32(b, 8)
	// IFD0 at 8: Make (inline "Cam\0"), GPS pointer.
	b = be.AppendUint16(b, 2)
	ent := func(tag, typ uint16, count uint32, val []byte) {
		b = be.AppendUint16(b, tag)
		b = be.AppendUint16(b, typ)
		b = be.AppendUint32(b, count)
		b = append(b, val...)
	}
	ent(0x010F, 2, 4, []byte("Cam\x00"))
	gpsAt := 8 + 2 + 24 + 4
	ent(0x8825, 4, 1, be.AppendUint32(nil, uint32(gpsAt)))
	b = be.AppendUint32(b, 0)
	// GPS IFD: 6 entries; rational data follows the IFD.
	data := gpsAt + 2 + 12*6 + 4
	b = be.AppendUint16(b, 6)
	ent(1, 2, 2, []byte("N\x00\x00\x00"))
	ent(2, 5, 3, be.AppendUint32(nil, uint32(data)))
	ent(3, 2, 2, []byte("W\x00\x00\x00"))
	ent(4, 5, 3, be.AppendUint32(nil, uint32(data+24)))
	ent(5, 1, 1, []byte{0, 0, 0, 0})
	ent(6, 5, 1, be.AppendUint32(nil, uint32(data+48)))
	b = be.AppendUint32(b, 0)
	for _, r := range [][2]uint32{{37, 1}, {46, 1}, {2964, 100}, {122, 1}, {25, 1}, {984, 100}, {10, 1}} {
		b = rat(b, r[0], r[1])
	}
	return b
}

func TestExifValuesAreExtracted(t *testing.T) {
	info := parseExif(gpsTIFF())
	var gps, mk string
	var coord *Coord
	for _, f := range info.findings {
		switch f.Detail {
		case "GPS":
			gps, coord = f.Value, f.Coord
		case "camera make":
			mk = f.Value
		}
	}
	if gps != "37.774900 N, 122.419400 W, 10 m" {
		t.Fatalf("gps %q", gps)
	}
	if mk != "Cam" {
		t.Fatalf("make %q", mk)
	}
	if coord == nil || math.Abs(coord.Lat-37.7749) > 1e-6 || math.Abs(coord.Lon+122.4194) > 1e-6 {
		t.Fatalf("coord %+v", coord)
	}
	if g := Grouped(info.findings); g[0].Category != CatLocation || g[0].Items[0].Coord != coord {
		t.Errorf("Grouped dropped the coord: %+v", g[0])
	}
}

func TestFormatISO6709AndGroups(t *testing.T) {
	if got, c := formatISO6709("+37.7749-122.4194+010.000/"); got != "37.774900 N, 122.419400 W, 10 m" || c == nil || c.Lat != 37.7749 || c.Lon != -122.4194 {
		t.Fatal(got, c)
	}
	if got, _ := formatISO6709("not coordinates"); got != "not coordinates" {
		t.Fatal(got)
	}
	g := Grouped([]Finding{
		{Category: CatTime, Detail: "capture date", Value: "2026:11:01"},
		{Category: CatLocation, Detail: "GPS", Value: "x"},
		{Category: CatLocation, Detail: "GPS", Value: "dup"},
	})
	if len(g) != 2 || g[0].Category != CatLocation || len(g[0].Items) != 1 || g[0].Items[0].Value != "x" {
		t.Fatalf("%+v", g)
	}
}

func TestXMPValues(t *testing.T) {
	pkt := []byte(`<rdf:RDF><rdf:Description exif:GPSLatitude="37,46.494N" exif:GPSLongitude="122,25.164W" tiff:Make="Cam"><xmp:CreateDate>2026-11-01T10:00:00</xmp:CreateDate></rdf:Description></rdf:RDF>`)
	var gps, mk, created string
	for _, f := range xmpFindings("xmp", pkt) {
		switch f.Detail {
		case "XMP GPS":
			gps = f.Value
		case "XMP camera make":
			mk = f.Value
		case "XMP created":
			created = f.Value
		}
	}
	if gps != "37,46.494N, 122,25.164W" || mk != "Cam" || created != "2026-11-01T10:00:00" {
		t.Fatalf("%q %q %q", gps, mk, created)
	}
}

func TestClassifyMediaKeyQuickTime(t *testing.T) {
	cases := []struct {
		key string
		cat Category
	}{
		{"com.apple.quicktime.location.ISO6709", CatLocation},
		{"com.apple.quicktime.make", CatDevice},
		{"com.apple.quicktime.model", CatDevice},
		{"com.apple.quicktime.software", CatDevice},
		{"com.apple.quicktime.creationdate", CatTime},
		{"creation_time", CatTime},
		{"com.apple.quicktime.full-frame-rate-playback-intent", CatOther},
		{"com.apple.quicktime.camera.lens_model", CatDevice},
		{"encoder", CatDevice},
	}
	for _, tc := range cases {
		if got := classifyMediaKey(tc.key); got != tc.cat {
			t.Fatalf("%s: got %s want %s", tc.key, got, tc.cat)
		}
	}
}

func TestScanQuickTimeMdtaKeysAndTimedLocation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "clip.mov")
	body := []byte("ftypqt  ....mdtacom.apple.quicktime.location.ISO6709\x00mdtacom.apple.quicktime.camera.lens_model\x00")
	writeFile(t, path, body)
	keys, vals := scanQuickTimeMetadata(path)
	if len(keys) != 2 {
		t.Fatalf("keys=%v", keys)
	}
	meta := ffmpeg.MediaMeta{
		FormatTags: map[string]string{"major_brand": "qt"},
		Streams:    []ffmpeg.StreamMeta{{CodecType: "video"}, {CodecType: "data"}},
	}
	found := mediaFindings(meta, keys, vals)
	if !HasLocation(found) {
		t.Fatalf("expected location from timed keys: %+v", found)
	}
	if !hasDetail(found, CatDevice, "com.apple.quicktime.camera.lens_model") {
		t.Fatalf("expected lens model: %+v", found)
	}
	for _, f := range found {
		if f.Detail == "data track (timed metadata)" {
			t.Fatal("generic data-track finding should be omitted when keys are listed")
		}
	}
}

func TestScanQuickTimeMetadataValues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "clip.mov")
	// Minimal meta atom: keys(make) + ilst data "Apple"
	meta := buildQuickTimeMetaForTest(t, "com.apple.quicktime.make", "Apple")
	body := append([]byte("...."), meta...)
	writeFile(t, path, body)
	keys, vals := scanQuickTimeMetadata(path)
	if len(keys) != 1 || keys[0] != "com.apple.quicktime.make" {
		t.Fatalf("keys=%v", keys)
	}
	if vals["com.apple.quicktime.make"] != "Apple" {
		t.Fatalf("vals=%v", vals)
	}
}

func buildQuickTimeMetaForTest(t *testing.T, key, value string) []byte {
	t.Helper()
	keyPayload := []byte(key)
	keyEntry := make([]byte, 0, 8+len(keyPayload))
	keyEntry = binary.BigEndian.AppendUint32(keyEntry, uint32(8+len(keyPayload)))
	keyEntry = append(keyEntry, "mdta"...)
	keyEntry = append(keyEntry, keyPayload...)

	keysBody := make([]byte, 0, 8+len(keyEntry))
	keysBody = append(keysBody, 0, 0, 0, 0) // version/flags
	keysBody = binary.BigEndian.AppendUint32(keysBody, 1)
	keysBody = append(keysBody, keyEntry...)
	keysAtom := make([]byte, 0, 8+len(keysBody))
	keysAtom = binary.BigEndian.AppendUint32(keysAtom, uint32(8+len(keysBody)))
	keysAtom = append(keysAtom, "keys"...)
	keysAtom = append(keysAtom, keysBody...)

	dataBody := make([]byte, 0, 8+len(value))
	dataBody = append(dataBody, 0, 0, 0, 1) // type UTF-8
	dataBody = append(dataBody, 0, 0, 0, 0) // locale
	dataBody = append(dataBody, value...)
	dataAtom := make([]byte, 0, 8+len(dataBody))
	dataAtom = binary.BigEndian.AppendUint32(dataAtom, uint32(8+len(dataBody)))
	dataAtom = append(dataAtom, "data"...)
	dataAtom = append(dataAtom, dataBody...)

	ilstEntry := make([]byte, 0, 8+len(dataAtom))
	ilstEntry = binary.BigEndian.AppendUint32(ilstEntry, uint32(8+len(dataAtom)))
	ilstEntry = binary.BigEndian.AppendUint32(ilstEntry, 1) // key index
	ilstEntry = append(ilstEntry, dataAtom...)
	ilstAtom := make([]byte, 0, 8+len(ilstEntry))
	ilstAtom = binary.BigEndian.AppendUint32(ilstAtom, uint32(8+len(ilstEntry)))
	ilstAtom = append(ilstAtom, "ilst"...)
	ilstAtom = append(ilstAtom, ilstEntry...)

	metaBody := append([]byte{}, keysAtom...)
	metaBody = append(metaBody, ilstAtom...)
	meta := make([]byte, 0, 8+len(metaBody))
	meta = binary.BigEndian.AppendUint32(meta, uint32(8+len(metaBody)))
	meta = append(meta, "meta"...)
	meta = append(meta, metaBody...)
	return meta
}

func TestUnusedOutputPath(t *testing.T) {
	dir := t.TempDir()
	in := writeFile(t, filepath.Join(dir, "p.jpg"), jpegFixture(t))
	first := filepath.Join(dir, "p_clean.jpg")
	res, err := Run(context.Background(), Options{Input: in, Output: first})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != first {
		t.Fatalf("first output %q", res.Output)
	}
	res2, err := Run(context.Background(), Options{Input: in, Output: first})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "p_clean-1.jpg")
	if res2.Output != want {
		t.Fatalf("second output %q want %q", res2.Output, want)
	}
}

// writeFile writes body to path and returns path.
func writeFile(t *testing.T, path string, body []byte) string {
	t.Helper()
	if err := os.WriteFile(path, body, 0o640); err != nil {
		t.Fatal(err)
	}
	return path
}
