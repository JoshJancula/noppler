package scrub

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

var (
	jfifID     = []byte("JFIF\x00")
	exifID     = []byte("Exif\x00\x00")
	xmpID      = []byte("http://ns.adobe.com/xap/1.0/\x00")
	xmpExtID   = []byte("http://ns.adobe.com/xmp/extension/\x00")
	iccID      = []byte("ICC_PROFILE\x00")
	mpfID      = []byte("MPF\x00")
	adobeID    = []byte("Adobe")
	photoshopI = []byte("Photoshop 3.0\x00")
)

// stripJPEG keeps only what decoders need (frame/scan/table segments, JFIF,
// ICC, Adobe) and drops Exif, XMP, IPTC, comments, MPF, other APPn segments,
// and anything after the primary image's EOI (secondary/depth/gain-map images
// and vendor trailers). Image data is copied byte-for-byte.
func stripJPEG(in []byte, keepOrientation bool) ([]byte, []Finding, error) {
	if len(in) < 4 || in[0] != 0xFF || in[1] != 0xD8 {
		return nil, nil, fmt.Errorf("scrub: not a JPEG")
	}
	var (
		out         = make([]byte, 0, len(in))
		findings    []Finding
		orientation uint16
		insertAt    = 2
		first       = true
		sawEOI      = false
	)
	out = append(out, 0xFF, 0xD8)
	pos := 2
	for pos < len(in) {
		if in[pos] != 0xFF {
			return nil, nil, fmt.Errorf("scrub: corrupt JPEG marker at %d", pos)
		}
		for pos < len(in) && in[pos] == 0xFF {
			pos++
		}
		if pos >= len(in) {
			break
		}
		m := in[pos]
		pos++
		if m == 0xD9 {
			out = append(out, 0xFF, 0xD9)
			sawEOI = true
			break
		}
		if (m >= 0xD0 && m <= 0xD7) || m == 0x01 {
			out = append(out, 0xFF, m)
			continue
		}
		if pos+2 > len(in) {
			return nil, nil, fmt.Errorf("scrub: truncated JPEG segment")
		}
		segLen := int(binary.BigEndian.Uint16(in[pos:]))
		if segLen < 2 || pos+segLen > len(in) {
			return nil, nil, fmt.Errorf("scrub: bad JPEG segment length")
		}
		payload := in[pos+2 : pos+segLen]
		seg := in[pos-2 : pos+segLen]
		pos += segLen

		keep := true
		switch {
		case m == 0xE0:
			if bytes.HasPrefix(payload, jfifID) {
				if first {
					out = append(out, seg...)
					insertAt = len(out)
					first = false
					continue
				}
			} else {
				keep = false
				findings = append(findings, Finding{Container: "jpeg", Category: CatOther, Detail: "APP0 extension (thumbnail)"})
			}
		case m == 0xE1:
			keep = false
			switch {
			case bytes.HasPrefix(payload, exifID):
				info := parseExif(payload[len(exifID):])
				findings = append(findings, info.findings...)
				if info.orientation != 0 {
					orientation = info.orientation
				}
			case bytes.HasPrefix(payload, xmpID):
				fs := xmpFindings("xmp", payload[len(xmpID):])
				if fs == nil {
					fs = []Finding{{Container: "xmp", Category: CatOther, Detail: "XMP packet"}}
				}
				findings = append(findings, fs...)
			case bytes.HasPrefix(payload, xmpExtID):
				findings = append(findings, xmpFindings("xmp", payload)...)
				findings = append(findings, Finding{Container: "xmp", Category: CatOther, Detail: "extended XMP"})
			default:
				findings = append(findings, Finding{Container: "jpeg", Category: CatOther, Detail: "APP1 block"})
			}
		case m == 0xE2:
			switch {
			case bytes.HasPrefix(payload, iccID):
			case bytes.HasPrefix(payload, mpfID):
				keep = false
				findings = append(findings, Finding{Container: "jpeg", Category: CatOther, Detail: "multi-picture index (MPF)"})
			default:
				keep = false
				findings = append(findings, Finding{Container: "jpeg", Category: CatOther, Detail: "APP2 block"})
			}
		case m == 0xED:
			keep = false
			detail := "APP13 block"
			if bytes.HasPrefix(payload, photoshopI) {
				detail = "IPTC/Photoshop block"
			}
			findings = append(findings, Finding{Container: "iptc", Category: CatOther, Detail: detail})
		case m == 0xEE:
			if !bytes.HasPrefix(payload, adobeID) {
				keep = false
				findings = append(findings, Finding{Container: "jpeg", Category: CatOther, Detail: "APP14 block"})
			}
		case m >= 0xE3 && m <= 0xEF:
			keep = false
			findings = append(findings, Finding{Container: "jpeg", Category: CatOther, Detail: fmt.Sprintf("APP%d block", m-0xE0)})
		case m == 0xFE:
			keep = false
			findings = append(findings, Finding{Container: "jpeg", Category: CatOther, Detail: "comment", Value: cleanText(payload)})
		}
		first = false
		if !keep {
			continue
		}
		out = append(out, seg...)
		if m == 0xDA {
			end := scanEntropy(in, pos)
			out = append(out, in[pos:end]...)
			pos = end
		}
	}
	if !sawEOI {
		out = append(out, 0xFF, 0xD9)
	}
	if pos < len(in) && !allZero(in[pos:]) {
		findings = append(findings, Finding{Container: "jpeg", Category: CatOther, Detail: "data after image end (embedded images or vendor trailer)"})
	}
	if keepOrientation && needsOrientation(orientation) {
		app1 := jpegExifSegment(orientationTIFF(orientation))
		out = append(out[:insertAt], append(app1, out[insertAt:]...)...)
	}
	return out, findings, nil
}

// scanEntropy returns the index of the next real marker after entropy-coded
// data starting at pos (stuffed 0xFF00 and RSTn stay inside the scan).
func scanEntropy(in []byte, pos int) int {
	for i := pos; i+1 < len(in); i++ {
		if in[i] != 0xFF {
			continue
		}
		n := in[i+1]
		if n == 0x00 || (n >= 0xD0 && n <= 0xD7) || n == 0xFF {
			continue
		}
		return i
	}
	return len(in)
}

func jpegExifSegment(tiff []byte) []byte {
	segLen := 2 + len(exifID) + len(tiff)
	b := make([]byte, 0, 2+segLen)
	b = append(b, 0xFF, 0xE1, byte(segLen>>8), byte(segLen))
	b = append(b, exifID...)
	return append(b, tiff...)
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
