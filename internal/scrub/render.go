package scrub

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"slices"
)

// The functions in this file read and write the rendering data that a
// redacted copy carries over from its source: orientation, which is applied
// to the pixels, and the colour profile, which is written into the new file.

// maxICCBytes bounds an embedded colour profile. Display profiles are a few
// kilobytes; anything larger is treated as absent.
const maxICCBytes = 4 << 20

// Orientation is the EXIF orientation (1 to 8) of a JPEG or PNG. It is 1 when
// the file has none or the value is out of range.
func Orientation(data []byte) int {
	var o uint16
	switch Detect(data) {
	case FormatJPEG:
		jpegHeaderSegments(data, func(m byte, payload []byte) {
			if m == 0xE1 && bytes.HasPrefix(payload, exifID) {
				o = cmp.Or(parseExif(payload[len(exifID):]).orientation, o)
			}
		})
	case FormatPNG:
		pngChunks(data, func(typ string, body []byte) {
			if typ == "eXIf" {
				o = cmp.Or(parseExif(body).orientation, o)
			}
		})
	}
	if o < 1 || o > 8 {
		return 1
	}
	return int(o)
}

// ICCProfile is the colour profile of a JPEG (APP2), PNG (iCCP), or HEIF
// primary image (colr). It is nil when there is none or it is malformed.
func ICCProfile(data []byte) []byte {
	var icc []byte
	switch Detect(data) {
	case FormatJPEG:
		icc = jpegICC(data)
	case FormatPNG:
		pngChunks(data, func(typ string, body []byte) {
			if typ != "iCCP" || icc != nil {
				return
			}
			_, rest, ok := bytes.Cut(body, []byte{0})
			if ok && len(rest) > 1 && rest[0] == 0 {
				icc = inflateCapped(rest[1:], maxICCBytes+1)
			}
		})
	case FormatHEIF:
		if p, err := heifPrimary(data); err == nil {
			icc = p.icc
		}
	}
	if !validICC(icc) {
		return nil
	}
	return icc
}

// SetICCProfile inserts icc into JPEG or PNG bytes that carry no profile,
// such as the output of the standard library encoders. An empty icc returns
// encoded unchanged.
func SetICCProfile(encoded, icc []byte) ([]byte, error) {
	if len(icc) == 0 {
		return encoded, nil
	}
	if !validICC(icc) {
		return nil, fmt.Errorf("scrub: malformed colour profile")
	}
	switch Detect(encoded) {
	case FormatJPEG:
		return setJPEGICC(encoded, icc)
	case FormatPNG:
		return setPNGICC(encoded, icc)
	default:
		return nil, fmt.Errorf("scrub: colour profile needs a JPEG or PNG")
	}
}

// HEIFSize is the width and height of a HEIF file's primary image, read from
// its ispe property. For a grid image this is the whole picture, not a tile.
// It is the stored size, before any rotation.
func HEIFSize(data []byte) (width, height int, err error) {
	p, err := heifPrimary(data)
	if err != nil {
		return 0, 0, err
	}
	if p.width <= 0 || p.height <= 0 {
		return 0, 0, fmt.Errorf("scrub: HEIF primary image has no size")
	}
	return p.width, p.height, nil
}

// validICC checks the profile's own size field, so a truncated profile is
// never written into an export.
func validICC(icc []byte) bool {
	return len(icc) >= 128 && len(icc) <= maxICCBytes &&
		int(binary.BigEndian.Uint32(icc)) == len(icc) && string(icc[36:40]) == "acsp"
}

// jpegHeaderSegments calls fn with each marker segment before the first scan.
func jpegHeaderSegments(in []byte, fn func(marker byte, payload []byte)) {
	pos := 2
	for pos < len(in) && in[pos] == 0xFF {
		for pos < len(in) && in[pos] == 0xFF {
			pos++
		}
		if pos >= len(in) {
			return
		}
		m := in[pos]
		pos++
		if m == 0xD9 || m == 0xDA {
			return
		}
		if (m >= 0xD0 && m <= 0xD7) || m == 0x01 {
			continue
		}
		if pos+2 > len(in) {
			return
		}
		n := int(binary.BigEndian.Uint16(in[pos:]))
		if n < 2 || pos+n > len(in) {
			return
		}
		fn(m, in[pos+2:pos+n])
		pos += n
	}
}

// iccChunkMax is the profile data one APP2 segment can hold after its length,
// identifier, sequence number, and count.
const iccChunkMax = 0xFFFF - 2 - 14

// jpegICC reassembles a profile split across APP2 segments. A missing or
// repeated chunk means the profile is not used.
func jpegICC(in []byte) []byte {
	var (
		chunks [][]byte
		total  int
		bad    bool
	)
	jpegHeaderSegments(in, func(m byte, payload []byte) {
		if m != 0xE2 || !bytes.HasPrefix(payload, iccID) || len(payload) < len(iccID)+2 {
			return
		}
		seq, count := int(payload[len(iccID)]), int(payload[len(iccID)+1])
		if chunks == nil {
			chunks = make([][]byte, count)
		}
		if count != len(chunks) || seq < 1 || seq > count || chunks[seq-1] != nil {
			bad = true
			return
		}
		chunks[seq-1] = payload[len(iccID)+2:]
		total += len(chunks[seq-1])
	})
	if bad || len(chunks) == 0 || slices.ContainsFunc(chunks, func(c []byte) bool { return c == nil }) || total > maxICCBytes {
		return nil
	}
	return slices.Concat(chunks...)
}

func setJPEGICC(in, icc []byte) ([]byte, error) {
	count := (len(icc) + iccChunkMax - 1) / iccChunkMax
	if count > 255 {
		return nil, fmt.Errorf("scrub: colour profile too large for JPEG")
	}
	// A JFIF APP0 must stay first, so the profile goes after it.
	insertAt := 2
	if len(in) >= 6 && in[2] == 0xFF && in[3] == 0xE0 {
		n := int(binary.BigEndian.Uint16(in[4:]))
		if 4+n <= len(in) && bytes.HasPrefix(in[6:4+n], jfifID) {
			insertAt = 4 + n
		}
	}
	out := make([]byte, 0, len(in)+len(icc)+count*18)
	out = append(out, in[:insertAt]...)
	for i := range count {
		part := icc[i*iccChunkMax : min(len(icc), (i+1)*iccChunkMax)]
		n := 2 + len(iccID) + 2 + len(part)
		out = append(out, 0xFF, 0xE2, byte(n>>8), byte(n))
		out = append(out, iccID...)
		out = append(out, byte(i+1), byte(count))
		out = append(out, part...)
	}
	return append(out, in[insertAt:]...), nil
}

func setPNGICC(in, icc []byte) ([]byte, error) {
	ihdrEnd := len(pngSig) + 12 + 13
	if len(in) < ihdrEnd || string(in[len(pngSig)+4:len(pngSig)+8]) != "IHDR" {
		return nil, fmt.Errorf("scrub: PNG does not start with IHDR")
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	if _, err := w.Write(icc); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	body := append([]byte("ICC Profile\x00\x00"), z.Bytes()...)
	return slices.Concat(in[:ihdrEnd], pngChunk("iCCP", body), in[ihdrEnd:]), nil
}

// pngChunks calls fn with each chunk up to IEND. It stops at the first
// malformed chunk.
func pngChunks(in []byte, fn func(typ string, body []byte)) {
	pos := len(pngSig)
	for pos+12 <= len(in) {
		n := int(binary.BigEndian.Uint32(in[pos:]))
		if n < 0 || n > len(in)-pos-12 {
			return
		}
		typ := string(in[pos+4 : pos+8])
		fn(typ, in[pos+8:pos+8+n])
		if typ == "IEND" {
			return
		}
		pos += 12 + n
	}
}

// heifProps are the primary image properties a redacted copy needs.
type heifProps struct {
	width, height int
	icc           []byte
}

// heifPrimary reads the primary item (pitm) and its ispe and colr properties
// from iprp.
func heifPrimary(in []byte) (heifProps, error) {
	var p heifProps
	children, err := heifMeta(in)
	if err != nil {
		return p, err
	}
	primary, havePrimary := uint32(0), false
	var props []isoBox
	var assoc map[uint32][]int
	for _, c := range children {
		switch c.typ {
		case "pitm":
			r := &byteReader{b: in[c.body:c.end]}
			ver := r.u8()
			r.skip(3)
			if ver == 0 {
				primary = uint32(r.u16())
			} else {
				primary = r.u32()
			}
			havePrimary = r.err == nil
		case "iprp":
			if props, assoc, err = parseIPRP(in, c); err != nil {
				return p, err
			}
		}
	}
	if !havePrimary {
		return p, fmt.Errorf("scrub: HEIF has no primary item")
	}
	for _, idx := range assoc[primary] {
		if idx < 1 || idx > len(props) {
			continue
		}
		b := props[idx-1]
		body := in[b.body:b.end]
		switch b.typ {
		case "ispe":
			if len(body) >= 12 {
				p.width = int(binary.BigEndian.Uint32(body[4:]))
				p.height = int(binary.BigEndian.Uint32(body[8:]))
			}
		case "colr":
			if len(body) > 4 && p.icc == nil && (string(body[:4]) == "prof" || string(body[:4]) == "rICC") {
				p.icc = body[4:]
			}
		}
	}
	return p, nil
}

// parseIPRP returns the property boxes in ipco (index 1 is the first) and the
// property indices ipma associates with each item.
func parseIPRP(in []byte, iprp isoBox) ([]isoBox, map[uint32][]int, error) {
	kids, err := readBoxes(in, iprp.body, iprp.end)
	if err != nil {
		return nil, nil, err
	}
	var props []isoBox
	assoc := map[uint32][]int{}
	for _, k := range kids {
		switch k.typ {
		case "ipco":
			if props, err = readBoxes(in, k.body, k.end); err != nil {
				return nil, nil, err
			}
		case "ipma":
			r := &byteReader{b: in[k.body:k.end]}
			ver := r.u8()
			flags := r.take(3)
			wideIndex := flags[2]&1 != 0
			n := r.u32()
			for i := uint32(0); i < n && r.err == nil; i++ {
				var id uint32
				if ver < 1 {
					id = uint32(r.u16())
				} else {
					id = r.u32()
				}
				for range int(r.u8()) {
					if wideIndex {
						assoc[id] = append(assoc[id], int(r.u16()&0x7FFF))
					} else {
						assoc[id] = append(assoc[id], int(r.u8()&0x7F))
					}
				}
			}
			if r.err != nil {
				return nil, nil, fmt.Errorf("scrub: truncated ipma")
			}
		}
	}
	return props, assoc, nil
}
