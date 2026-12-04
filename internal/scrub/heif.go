package scrub

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
)

// heifBrands are ftyp brands for still-image HEIF/AVIF files. Video brands
// (mp4, qt, iso*) are handled by the ffmpeg path instead.
var heifBrands = map[string]bool{
	"heic": true, "heix": true, "heim": true, "heis": true, "hevc": true,
	"hevx": true, "hevm": true, "hevs": true, "mif1": true, "msf1": true,
	"avif": true, "avis": true, "mif2": true,
}

func isHEIF(head []byte) bool {
	if len(head) < 16 || string(head[4:8]) != "ftyp" {
		return false
	}
	if heifBrands[string(head[8:12])] {
		return true
	}
	size := min(int(binary.BigEndian.Uint32(head[0:4])), len(head))
	for i := 16; i+4 <= size; i += 4 {
		if b := string(head[i : i+4]); b == "heic" || b == "avif" || b == "mif1" {
			return true
		}
	}
	return false
}

type isoBox struct {
	typ              string
	start, body, end int
}

func readBoxes(b []byte, from, to int) ([]isoBox, error) {
	var out []isoBox
	for p := from; p+8 <= to; {
		size := int(binary.BigEndian.Uint32(b[p:]))
		typ := string(b[p+4 : p+8])
		hdr := 8
		switch size {
		case 0:
			size = to - p
		case 1:
			if p+16 > to {
				return nil, fmt.Errorf("scrub: truncated box %q", typ)
			}
			large := binary.BigEndian.Uint64(b[p+8:])
			if large > uint64(to-p) {
				return nil, fmt.Errorf("scrub: box %q overruns file", typ)
			}
			size = int(large)
			hdr = 16
		}
		if size < hdr || p+size > to {
			return nil, fmt.Errorf("scrub: bad box %q", typ)
		}
		out = append(out, isoBox{typ: typ, start: p, body: p + hdr, end: p + size})
		p += size
	}
	return out, nil
}

type heifItem struct {
	id          uint32
	itemType    string
	contentType string
}

type extent struct{ off, n int }

// stripHEIF neutralizes Exif and XMP items in place: their bytes are
// overwritten with an empty Exif/XMP payload padded to the original length,
// so every offset in the file stays valid and image data is untouched.
// Orientation in HEIF lives in irot/imir properties, not Exif, so it is kept.
func stripHEIF(in []byte) ([]byte, []Finding, error) {
	children, err := heifMeta(in)
	if err != nil {
		return nil, nil, err
	}
	var items []heifItem
	locs := map[uint32][]extent{}
	idatStart := -1
	for _, c := range children {
		switch c.typ {
		case "iinf":
			if items, err = parseIINF(in[c.body:c.end]); err != nil {
				return nil, nil, err
			}
		case "idat":
			idatStart = c.body
		}
	}
	for _, c := range children {
		if c.typ == "iloc" {
			if locs, err = parseILOC(in[c.body:c.end], idatStart); err != nil {
				return nil, nil, err
			}
		}
	}

	out := append([]byte(nil), in...)
	var findings []Finding
	for _, it := range items {
		isExif := it.itemType == "Exif"
		isXMP := it.itemType == "mime" && (bytes.Contains([]byte(it.contentType), []byte("xmp")) ||
			bytes.Contains([]byte(it.contentType), []byte("rdf+xml")))
		if !isExif && !isXMP {
			continue
		}
		exts, ok := locs[it.id]
		if !ok {
			continue
		}
		var payload []byte
		for _, e := range exts {
			if e.off < 0 || e.n <= 0 || e.off+e.n > len(in) {
				return nil, nil, fmt.Errorf("scrub: HEIF item %d extent out of range", it.id)
			}
			payload = append(payload, in[e.off:e.off+e.n]...)
		}
		var repl []byte
		if isExif {
			if len(payload) >= 4 {
				skip := 4 + int(binary.BigEndian.Uint32(payload))
				if skip <= len(payload) {
					findings = append(findings, parseExif(payload[skip:]).findings...)
				}
			}
			repl = append([]byte{0, 0, 0, 0}, emptyTIFF()...)
		} else {
			findings = append(findings, xmpFindings("xmp", payload)...)
			repl = []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`)
		}
		fill := make([]byte, len(payload))
		if isXMP {
			fill = bytes.Repeat([]byte{' '}, len(payload))
		}
		if len(repl) <= len(fill) {
			copy(fill, repl)
		}
		w := 0
		for _, e := range exts {
			copy(out[e.off:e.off+e.n], fill[w:w+e.n])
			w += e.n
		}
	}
	return out, findings, nil
}

// heifMeta returns the boxes inside the top-level meta box.
func heifMeta(in []byte) ([]isoBox, error) {
	top, err := readBoxes(in, 0, len(in))
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(top, func(b isoBox) bool { return b.typ == "meta" })
	if i < 0 {
		return nil, fmt.Errorf("scrub: HEIF has no meta box")
	}
	if top[i].body+4 > top[i].end {
		return nil, fmt.Errorf("scrub: short HEIF meta box")
	}
	return readBoxes(in, top[i].body+4, top[i].end)
}

func parseIINF(b []byte) ([]heifItem, error) {
	if len(b) < 6 {
		return nil, fmt.Errorf("scrub: short iinf")
	}
	p := 4
	if b[0] == 0 {
		p += 2
	} else {
		p += 4
	}
	if p > len(b) {
		return nil, fmt.Errorf("scrub: short iinf")
	}
	boxes, err := readBoxes(b, p, len(b))
	if err != nil {
		return nil, err
	}
	var items []heifItem
	for _, bx := range boxes {
		if bx.typ != "infe" || bx.body+4 > bx.end {
			continue
		}
		e := b[bx.body:bx.end]
		ver := e[0]
		q := 4
		var it heifItem
		need := func(n int) bool { return q+n <= len(e) }
		if ver < 2 {
			if !need(4) {
				continue
			}
			it.id = uint32(binary.BigEndian.Uint16(e[q:]))
			q += 4
			_, rest, _ := bytes.Cut(e[q:], []byte{0})
			ct, _, _ := bytes.Cut(rest, []byte{0})
			it.itemType, it.contentType = "mime", string(ct)
		} else {
			if ver == 2 {
				if !need(2) {
					continue
				}
				it.id = uint32(binary.BigEndian.Uint16(e[q:]))
				q += 2
			} else {
				if !need(4) {
					continue
				}
				it.id = binary.BigEndian.Uint32(e[q:])
				q += 4
			}
			if !need(6) {
				continue
			}
			q += 2
			it.itemType = string(e[q : q+4])
			q += 4
			_, rest, _ := bytes.Cut(e[q:], []byte{0})
			if it.itemType == "mime" {
				ct, _, _ := bytes.Cut(rest, []byte{0})
				it.contentType = string(ct)
			}
		}
		items = append(items, it)
	}
	return items, nil
}

func parseILOC(b []byte, idatStart int) (map[uint32][]extent, error) {
	r := &byteReader{b: b}
	ver := r.u8()
	r.skip(3)
	sz := r.u8()
	offSize, lenSize := int(sz>>4), int(sz&0xF)
	sz2 := r.u8()
	baseSize, idxSize := int(sz2>>4), 0
	if ver == 1 || ver == 2 {
		idxSize = int(sz2 & 0xF)
	}
	// Item counts and IDs widen from 16 to 32 bits in version 2.
	wide := func() uint32 {
		if ver < 2 {
			return uint32(r.u16())
		}
		return r.u32()
	}
	count := wide()
	out := map[uint32][]extent{}
	for i := uint32(0); i < count && r.err == nil; i++ {
		id := wide()
		method := 0
		if ver == 1 || ver == 2 {
			method = int(r.u16() & 0xF)
		}
		r.skip(2) // data_reference_index
		base := r.uintN(baseSize)
		n := int(r.u16())
		for j := 0; j < n && r.err == nil; j++ {
			if idxSize > 0 {
				r.uintN(idxSize)
			}
			off := r.uintN(offSize)
			ln := r.uintN(lenSize)
			start := int(base + off)
			switch method {
			case 0:
			case 1:
				if idatStart < 0 {
					return nil, fmt.Errorf("scrub: HEIF idat item without idat box")
				}
				start += idatStart
			default:
				start = -1
			}
			out[id] = append(out[id], extent{off: start, n: int(ln)})
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	return out, nil
}

type byteReader struct {
	b   []byte
	p   int
	err error
}

func (r *byteReader) take(n int) []byte {
	if r.err != nil || r.p+n > len(r.b) {
		r.err = fmt.Errorf("scrub: truncated iloc")
		return make([]byte, n)
	}
	v := r.b[r.p : r.p+n]
	r.p += n
	return v
}

func (r *byteReader) skip(n int)  { r.take(n) }
func (r *byteReader) u8() byte    { return r.take(1)[0] }
func (r *byteReader) u16() uint16 { return binary.BigEndian.Uint16(r.take(2)) }
func (r *byteReader) u32() uint32 { return binary.BigEndian.Uint32(r.take(4)) }
func (r *byteReader) uintN(n int) uint64 {
	switch n {
	case 0:
		return 0
	case 4:
		return uint64(r.u32())
	case 8:
		return binary.BigEndian.Uint64(r.take(8))
	default:
		r.err = fmt.Errorf("scrub: unsupported iloc field size %d", n)
		return 0
	}
}
