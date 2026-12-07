package scrub

import (
	"encoding/binary"
	"fmt"
	"math"
)

// exifTags maps notable TIFF/Exif tag IDs to a category and label. Unlisted
// tags still count toward the generic "EXIF block" finding.
var exifTags = map[uint16]struct {
	cat   Category
	label string
}{
	0x010F: {CatDevice, "camera make"},
	0x0110: {CatDevice, "camera model"},
	0x0131: {CatDevice, "software"},
	0x013B: {CatOther, "artist"},
	0x8298: {CatOther, "copyright"},
	0x0132: {CatTime, "modified date"},
	0x8825: {CatLocation, "GPS"},
	0x9003: {CatTime, "capture date"},
	0x9004: {CatTime, "digitized date"},
	0x9010: {CatTime, "time zone offset"},
	0x9011: {CatTime, "time zone offset"},
	0x927C: {CatDevice, "maker notes"},
	0xA420: {CatDevice, "image unique ID"},
	0xA430: {CatDevice, "owner name"},
	0xA431: {CatDevice, "body serial number"},
	0xA433: {CatDevice, "lens make"},
	0xA434: {CatDevice, "lens model"},
	0xA435: {CatDevice, "lens serial number"},
}

const (
	tagOrientation = 0x0112
	tagExifIFD     = 0x8769
	tagGPSIFD      = 0x8825
)

// exifInfo is what scrubbing needs from a TIFF/Exif payload.
type exifInfo struct {
	findings    []Finding
	orientation uint16
}

// parseExif inspects a TIFF structure (starting at the byte-order mark).
// Malformed data still yields a generic finding so the block is removed.
// A payload whose only entry is Orientation yields no findings, which lets
// verification accept the minimal block written by orientationTIFF.
func parseExif(tiff []byte) exifInfo {
	var info exifInfo
	generic := Finding{Container: "exif", Category: CatOther, Detail: "EXIF block"}
	if len(tiff) < 8 {
		if len(tiff) > 0 {
			info.findings = []Finding{generic}
		}
		return info
	}
	var bo binary.ByteOrder
	switch string(tiff[0:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		info.findings = []Finding{generic}
		return info
	}
	other := 0
	seen := map[int]bool{}
	var walk func(off int, depth int, gps bool)
	walk = func(off int, depth int, gps bool) {
		if depth > 4 || off < 8 || off+2 > len(tiff) || seen[off] {
			return
		}
		seen[off] = true
		n := int(bo.Uint16(tiff[off:]))
		if gps {
			if n > 0 {
				v, c := gpsValue(tiff, bo, off, n)
				info.findings = append(info.findings, Finding{
					Container: "exif", Category: CatLocation, Detail: "GPS", Value: v, Coord: c,
				})
			}
			return
		}
		for i := 0; i < n; i++ {
			e := off + 2 + 12*i
			if e+12 > len(tiff) {
				other++
				return
			}
			tag := bo.Uint16(tiff[e:])
			typ := bo.Uint16(tiff[e+2:])
			val := tiff[e+8 : e+12]
			switch tag {
			case tagOrientation:
				if typ == 3 {
					info.orientation = bo.Uint16(val)
				}
				continue
			case tagExifIFD:
				walk(int(bo.Uint32(val)), depth+1, false)
				continue
			case tagGPSIFD:
				walk(int(bo.Uint32(val)), depth+1, true)
				continue
			}
			if t, ok := exifTags[tag]; ok {
				info.findings = append(info.findings, Finding{
					Container: "exif", Category: t.cat, Detail: t.label,
					Value: entryText(tiff, bo, e),
				})
			} else {
				other++
			}
		}
		next := off + 2 + 12*n
		if depth == 0 && next+4 <= len(tiff) {
			if ifd1 := int(bo.Uint32(tiff[next:])); ifd1 != 0 {
				info.findings = append(info.findings, Finding{Container: "exif", Category: CatOther, Detail: "embedded thumbnail"})
			}
		}
	}
	walk(int(bo.Uint32(tiff[4:8])), 0, false)
	if len(info.findings) > 0 || other > 0 {
		info.findings = append([]Finding{generic}, info.findings...)
	}
	return info
}

// orientationTIFF builds a minimal big-endian TIFF with only Orientation set.
func orientationTIFF(o uint16) []byte {
	b := make([]byte, 26)
	copy(b, "MM\x00\x2a")
	binary.BigEndian.PutUint32(b[4:], 8)
	binary.BigEndian.PutUint16(b[8:], 1)
	binary.BigEndian.PutUint16(b[10:], tagOrientation)
	binary.BigEndian.PutUint16(b[12:], 3)
	binary.BigEndian.PutUint32(b[14:], 1)
	binary.BigEndian.PutUint16(b[18:], o)
	// b[20:22] padding, b[22:26] next IFD = 0
	return b
}

// emptyTIFF is a valid TIFF header with an IFD0 that has no entries.
func emptyTIFF() []byte {
	b := make([]byte, 14)
	copy(b, "MM\x00\x2a")
	binary.BigEndian.PutUint32(b[4:], 8)
	return b
}

func needsOrientation(o uint16) bool { return o >= 2 && o <= 8 }

func typeSize(t uint16) int {
	switch t {
	case 1, 2, 6, 7:
		return 1
	case 3, 8:
		return 2
	case 4, 9, 11:
		return 4
	case 5, 10, 12:
		return 8
	}
	return 0
}

// entryRaw returns the value bytes of the IFD entry at e, or nil if malformed.
func entryRaw(tiff []byte, bo binary.ByteOrder, e int) (typ uint16, raw []byte) {
	typ = bo.Uint16(tiff[e+2:])
	count := int(bo.Uint32(tiff[e+4:]))
	size := typeSize(typ) * count
	if size <= 0 || count < 0 || size > len(tiff) {
		return typ, nil
	}
	if size <= 4 {
		return typ, tiff[e+8 : e+8+size]
	}
	off := int(bo.Uint32(tiff[e+8:]))
	if off < 0 || off+size > len(tiff) {
		return typ, nil
	}
	return typ, tiff[off : off+size]
}

// entryText renders ASCII entries; binary entries (maker notes, UIDs) yield "".
func entryText(tiff []byte, bo binary.ByteOrder, e int) string {
	typ, raw := entryRaw(tiff, bo, e)
	if typ == 2 && raw != nil {
		return cleanText(raw)
	}
	return ""
}

func rationals(bo binary.ByteOrder, raw []byte, signed bool) []float64 {
	var out []float64
	for i := 0; i+8 <= len(raw); i += 8 {
		num, den := float64(bo.Uint32(raw[i:])), float64(bo.Uint32(raw[i+4:]))
		if signed {
			num = float64(int32(bo.Uint32(raw[i:])))
			den = float64(int32(bo.Uint32(raw[i+4:])))
		}
		if den == 0 {
			out = append(out, math.NaN())
			continue
		}
		out = append(out, num/den)
	}
	return out
}

func dms(v []float64) (float64, bool) {
	if len(v) != 3 || math.IsNaN(v[0]+v[1]+v[2]) {
		return 0, false
	}
	return v[0] + v[1]/60 + v[2]/3600, true
}

// gpsValue renders the GPS IFD at off as "37.774900 N, 122.419400 W, 10 m",
// with the position it names.
func gpsValue(tiff []byte, bo binary.ByteOrder, off, n int) (string, *Coord) {
	var latRef, lonRef string
	var lat, lon, alt float64
	var haveLat, haveLon, haveAlt, below bool
	for i := 0; i < n; i++ {
		e := off + 2 + 12*i
		if e+12 > len(tiff) {
			break
		}
		typ, raw := entryRaw(tiff, bo, e)
		if raw == nil {
			continue
		}
		switch bo.Uint16(tiff[e:]) {
		case 1:
			latRef = cleanText(raw)
		case 2:
			if typ == 5 {
				lat, haveLat = dms(rationals(bo, raw, false))
			}
		case 3:
			lonRef = cleanText(raw)
		case 4:
			if typ == 5 {
				lon, haveLon = dms(rationals(bo, raw, false))
			}
		case 5:
			below = len(raw) > 0 && raw[0] == 1
		case 6:
			if r := rationals(bo, raw, false); len(r) == 1 && !math.IsNaN(r[0]) {
				alt, haveAlt = r[0], true
			}
		}
	}
	if !haveLat || !haveLon {
		return "", nil
	}
	ns, ew := hemi(latRef, "N"), hemi(lonRef, "E")
	out := fmt.Sprintf("%.6f %s, %.6f %s", lat, ns, lon, ew)
	coord := newCoord(signed(lat, ns), signed(lon, ew))
	if haveAlt {
		if below {
			alt = -alt
		}
		out += fmt.Sprintf(", %.0f m", alt)
	}
	return out, coord
}

func hemi(ref, def string) string {
	if ref == "N" || ref == "S" || ref == "E" || ref == "W" {
		return ref
	}
	return def
}
