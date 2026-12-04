package scrub

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
)

var pngSig = []byte("\x89PNG\r\n\x1a\n")

// pngKeep lists chunks needed to render the image correctly (including APNG).
var pngKeep = map[string]bool{
	"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true,
	"tRNS": true, "cHRM": true, "gAMA": true, "iCCP": true, "sBIT": true,
	"sRGB": true, "cICP": true, "mDCV": true, "cLLI": true, "bKGD": true,
	"hIST": true, "pHYs": true, "sPLT": true,
	"acTL": true, "fcTL": true, "fdAT": true,
}

// stripPNG drops text, time, eXIf, and unknown ancillary chunks plus anything
// after IEND. Pixel data chunks are copied unchanged.
func stripPNG(in []byte, keepOrientation bool) ([]byte, []Finding, error) {
	if !bytes.HasPrefix(in, pngSig) {
		return nil, nil, fmt.Errorf("scrub: not a PNG")
	}
	out := make([]byte, 0, len(in))
	out = append(out, pngSig...)
	var (
		findings    []Finding
		orientation uint16
		afterIHDR   = -1
		sawIEND     bool
	)
	pos := len(pngSig)
	for pos+12 <= len(in) {
		n := int(binary.BigEndian.Uint32(in[pos:]))
		if n < 0 || pos+12+n > len(in) {
			return nil, nil, fmt.Errorf("scrub: truncated PNG chunk")
		}
		typ := string(in[pos+4 : pos+8])
		data := in[pos+8 : pos+8+n]
		chunk := in[pos : pos+12+n]
		pos += 12 + n

		if pngKeep[typ] {
			out = append(out, chunk...)
			if typ == "IHDR" {
				afterIHDR = len(out)
			}
			if typ == "IEND" {
				sawIEND = true
				break
			}
			continue
		}
		switch typ {
		case "tEXt":
			kw, text, _ := bytes.Cut(data, []byte{0})
			findings = append(findings, textFindings("png:"+typ, string(kw), text)...)
		case "zTXt":
			kw, rest, _ := bytes.Cut(data, []byte{0})
			var text []byte
			if len(rest) > 1 {
				text = inflateCapped(rest[1:], 1<<20)
			}
			findings = append(findings, textFindings("png:"+typ, string(kw), text)...)
		case "iTXt":
			kw, text := parseITXt(data)
			findings = append(findings, textFindings("png:"+typ, kw, text)...)
		case "eXIf":
			info := parseExif(data)
			findings = append(findings, info.findings...)
			orientation = cmp.Or(info.orientation, orientation)
		case "tIME":
			f := Finding{Container: "png", Category: CatTime, Detail: "modified time"}
			if len(data) == 7 {
				f.Value = fmt.Sprintf("%04d-%02d-%02d %02d:%02d:%02d",
					binary.BigEndian.Uint16(data), data[2], data[3], data[4], data[5], data[6])
			}
			findings = append(findings, f)
		default:
			findings = append(findings, Finding{Container: "png", Category: CatOther, Detail: "chunk " + typ})
		}
	}
	if !sawIEND {
		return nil, nil, fmt.Errorf("scrub: PNG has no IEND")
	}
	if pos < len(in) && !allZero(in[pos:]) {
		findings = append(findings, Finding{Container: "png", Category: CatOther, Detail: "data after image end"})
	}
	if keepOrientation && needsOrientation(orientation) && afterIHDR > 0 {
		c := pngChunk("eXIf", orientationTIFF(orientation))
		out = append(out[:afterIHDR], append(c, out[afterIHDR:]...)...)
	}
	return out, findings, nil
}

func pngChunk(typ string, data []byte) []byte {
	b := make([]byte, 0, 12+len(data))
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	b = append(b, typ...)
	b = append(b, data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

func parseITXt(data []byte) (string, []byte) {
	kw, rest, ok := bytes.Cut(data, []byte{0})
	if !ok || len(rest) < 2 {
		return string(kw), nil
	}
	compressed := rest[0] == 1
	rest = rest[2:]
	_, rest, _ = bytes.Cut(rest, []byte{0}) // language tag
	_, rest, _ = bytes.Cut(rest, []byte{0}) // translated keyword
	if compressed {
		return string(kw), inflateCapped(rest, 1<<20)
	}
	return string(kw), rest
}

// inflateCapped returns at most limit bytes of zlib data, or nil when the
// stream does not start.
func inflateCapped(b []byte, limit int64) []byte {
	r, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	defer func() { _ = r.Close() }()
	out, _ := io.ReadAll(io.LimitReader(r, limit))
	return out
}
