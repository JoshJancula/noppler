package scrub

import (
	"bytes"
	"encoding/binary"
	"image/jpeg"
	"image/png"
	"testing"
)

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

func pngWithChunks(t *testing.T, chunks ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, testImage()); err != nil {
		t.Fatal(err)
	}
	base := buf.Bytes()
	ihdrEnd := 8 + 12 + 13
	out := append([]byte(nil), base[:ihdrEnd]...)
	for _, c := range chunks {
		out = append(out, c...)
	}
	return append(out, base[ihdrEnd:]...)
}

func TestOrientation(t *testing.T) {
	if got := Orientation(jpegFixture(t)); got != 6 {
		t.Fatalf("JPEG orientation %d, want 6", got)
	}
	if got := Orientation(pngWithChunks(t, pngChunk("eXIf", fixtureTIFF(8)))); got != 8 {
		t.Fatalf("PNG orientation %d, want 8", got)
	}
	if got := Orientation(pngWithChunks(t)); got != 1 {
		t.Fatalf("PNG without eXIf %d, want 1", got)
	}
	if got := Orientation(pngWithChunks(t, pngChunk("eXIf", fixtureTIFF(9)))); got != 1 {
		t.Fatalf("out-of-range orientation %d, want 1", got)
	}
	if got := Orientation([]byte("not an image")); got != 1 {
		t.Fatalf("unknown format %d, want 1", got)
	}
}

func TestSetICCProfileRoundTrip(t *testing.T) {
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, testImage(), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	var pb bytes.Buffer
	if err := png.Encode(&pb, testImage()); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		enc  []byte
		icc  []byte
	}{
		{"jpeg small", jb.Bytes(), fakeICC(560)},
		{"jpeg split across segments", jb.Bytes(), fakeICC(3*iccChunkMax + 17)},
		{"png", pb.Bytes(), fakeICC(560)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if ICCProfile(c.enc) != nil {
				t.Fatal("encoder output already has a profile")
			}
			out, err := SetICCProfile(c.enc, c.icc)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(ICCProfile(out), c.icc) {
				t.Fatal("profile did not round-trip")
			}
			if _, _, found, err := Image(out, false); err != nil || len(found) != 0 {
				t.Fatalf("scrub sees %v %+v", err, found)
			}
			if Detect(out) == FormatJPEG {
				_, err = jpeg.Decode(bytes.NewReader(out))
			} else {
				_, err = png.Decode(bytes.NewReader(out))
			}
			if err != nil {
				t.Fatalf("output does not decode: %v", err)
			}
		})
	}
}

func TestSetICCProfileEmptyAndMalformed(t *testing.T) {
	in := pngWithChunks(t)
	if out, err := SetICCProfile(in, nil); err != nil || !bytes.Equal(out, in) {
		t.Fatal("empty profile should leave bytes unchanged")
	}
	bad := fakeICC(200)
	binary.BigEndian.PutUint32(bad, 999)
	if _, err := SetICCProfile(in, bad); err == nil {
		t.Fatal("expected malformed profile error")
	}
}

func TestJPEGICCMissingChunkIgnored(t *testing.T) {
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, testImage(), nil); err != nil {
		t.Fatal(err)
	}
	icc := fakeICC(2*iccChunkMax + 5)
	out, err := SetICCProfile(jb.Bytes(), icc)
	if err != nil {
		t.Fatal(err)
	}
	// Drop the second APP2 segment.
	first := 2 + 4 + len(iccID) + 2 + iccChunkMax
	second := first + 4 + len(iccID) + 2 + iccChunkMax
	broken := append(append([]byte(nil), out[:first]...), out[second:]...)
	if ICCProfile(broken) != nil {
		t.Fatal("a profile with a missing chunk must not be used")
	}
}

// heifBox and heifFull build ISO BMFF boxes for HEIF fixtures.
func heifBox(typ string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, typ...), body...)
}

func heifFull(typ string, ver byte, flags byte, payload ...[]byte) []byte {
	return heifBox(typ, append([]byte{ver, 0, 0, flags}, bytes.Join(payload, nil)...))
}

// heifPropsFixture has a tile item 1 (256x256) and a primary grid item 2
// (4032x3024) carrying the profile. wide selects 16-bit property indices.
func heifPropsFixture(icc []byte, wide bool) []byte {
	be := binary.BigEndian
	ispe := func(w, h uint32) []byte { return heifFull("ispe", 0, 0, be.AppendUint32(be.AppendUint32(nil, w), h)) }
	ipco := heifBox("ipco",
		ispe(256, 256),
		heifBox("colr", []byte("nclx\x00\x01\x00\x0d\x00\x06\x80")),
		ispe(4032, 3024),
		heifBox("colr", []byte("prof"), icc),
	)
	var flags byte
	idx := func(i int) []byte { return []byte{byte(i)} }
	if wide {
		flags = 1
		idx = func(i int) []byte { return be.AppendUint16(nil, uint16(0x8000|i)) }
	}
	ipma := heifFull("ipma", 0, flags,
		be.AppendUint32(nil, 2),
		be.AppendUint16(nil, 1), []byte{2}, idx(1), idx(2),
		be.AppendUint16(nil, 2), []byte{2}, idx(3), idx(4),
	)
	meta := heifFull("meta", 0, 0,
		heifFull("hdlr", 0, 0, []byte("\x00\x00\x00\x00pict\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")),
		heifFull("pitm", 0, 0, be.AppendUint16(nil, 2)),
		heifBox("iprp", ipco, ipma),
	)
	return append(heifBox("ftyp", []byte("heic\x00\x00\x00\x00mif1heic")), meta...)
}

func TestHEIFPrimaryProperties(t *testing.T) {
	icc := fakeICC(300)
	for _, wide := range []bool{false, true} {
		in := heifPropsFixture(icc, wide)
		w, h, err := HEIFSize(in)
		if err != nil || w != 4032 || h != 3024 {
			t.Fatalf("wide=%v size %dx%d %v", wide, w, h, err)
		}
		if !bytes.Equal(ICCProfile(in), icc) {
			t.Fatalf("wide=%v profile not found on the primary item", wide)
		}
	}
	if _, _, err := HEIFSize(heifFixture()); err == nil {
		t.Fatal("a HEIF without pitm should have no size")
	}
	if ICCProfile(heifFixture()) != nil {
		t.Fatal("a HEIF without colr has no profile")
	}
}
