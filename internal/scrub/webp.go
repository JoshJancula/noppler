package scrub

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

var webpKeep = map[string]bool{
	"VP8 ": true, "VP8L": true, "VP8X": true, "ALPH": true,
	"ANIM": true, "ANMF": true, "ICCP": true,
}

const (
	vp8xFlagEXIF = 0x08
	vp8xFlagXMP  = 0x04
)

// stripWebP drops EXIF, XMP, and unknown chunks, clears the matching VP8X
// flags, and rewrites the RIFF size. Bitstream chunks are copied unchanged.
func stripWebP(in []byte, keepOrientation bool) ([]byte, []Finding, error) {
	if len(in) < 12 || string(in[0:4]) != "RIFF" || string(in[8:12]) != "WEBP" {
		return nil, nil, fmt.Errorf("scrub: not a WebP")
	}
	riffEnd := 8 + int(binary.LittleEndian.Uint32(in[4:8]))
	if riffEnd > len(in) {
		return nil, nil, fmt.Errorf("scrub: truncated WebP")
	}
	var (
		body        []byte
		findings    []Finding
		orientation uint16
		vp8xAt      = -1
	)
	pos := 12
	for pos+8 <= riffEnd {
		fourcc := string(in[pos : pos+4])
		n := int(binary.LittleEndian.Uint32(in[pos+4:]))
		padded := n + n%2
		if pos+8+n > riffEnd {
			return nil, nil, fmt.Errorf("scrub: truncated WebP chunk")
		}
		data := in[pos+8 : pos+8+n]
		end := pos + 8 + padded
		if end > riffEnd {
			end = riffEnd
		}
		chunk := in[pos:end]
		pos = end

		if webpKeep[fourcc] {
			if fourcc == "VP8X" {
				vp8xAt = len(body)
			}
			body = append(body, chunk...)
			if len(chunk) < 8+padded {
				body = append(body, 0)
			}
			continue
		}
		switch fourcc {
		case "EXIF":
			info := parseExif(bytes.TrimPrefix(data, exifID))
			findings = append(findings, info.findings...)
			if info.orientation != 0 {
				orientation = info.orientation
			}
		case "XMP ":
			fs := xmpFindings("xmp", data)
			if fs == nil {
				fs = []Finding{{Container: "xmp", Category: CatOther, Detail: "XMP packet"}}
			}
			findings = append(findings, fs...)
		default:
			findings = append(findings, Finding{Container: "webp", Category: CatOther, Detail: "chunk " + fourcc})
		}
	}
	if riffEnd < len(in) && !allZero(in[riffEnd:]) {
		findings = append(findings, Finding{Container: "webp", Category: CatOther, Detail: "data after image end"})
	}
	if vp8xAt >= 0 && vp8xAt+9 <= len(body) {
		flags := body[vp8xAt+8] &^ (vp8xFlagEXIF | vp8xFlagXMP)
		if keepOrientation && needsOrientation(orientation) {
			flags |= vp8xFlagEXIF
			body = append(body, riffChunk("EXIF", orientationTIFF(orientation))...)
		}
		body[vp8xAt+8] = flags
	}
	out := make([]byte, 0, 12+len(body))
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(4+len(body)))
	out = append(out, "WEBP"...)
	return append(out, body...), findings, nil
}

func riffChunk(fourcc string, data []byte) []byte {
	b := make([]byte, 0, 8+len(data)+1)
	b = append(b, fourcc...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
	b = append(b, data...)
	if len(data)%2 == 1 {
		b = append(b, 0)
	}
	return b
}
