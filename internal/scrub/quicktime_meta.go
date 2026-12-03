package scrub

import (
	"encoding/binary"
	"iter"
	"strconv"
	"strings"
)

const maxQuickTimeScan = 64 << 20

// scanQuickTimeMetadata returns mdta key names and string values from
// QuickTime/MP4 meta keys+ilst atoms (including values ffprobe omits).
func scanQuickTimeMetadata(path string) (keys []string, values map[string]string) {
	buf, err := readHead(path, maxQuickTimeScan)
	if err != nil || len(buf) == 0 {
		return nil, nil
	}

	values = map[string]string{}
	seen := map[string]bool{}
	for off := 0; off+8 <= len(buf); {
		size := int(binary.BigEndian.Uint32(buf[off:]))
		if size >= 8 && off+size <= len(buf) && string(buf[off+4:off+8]) == "meta" {
			parseQuickTimeMetaAtom(buf[off:off+size], &keys, values, seen)
			off += size
			continue
		}
		off++
	}

	// Fallback: catch mdta names that live outside a parseable meta/ilst pair
	// (for example some mebx sample-description key lists).
	for _, m := range mdtaKeyRe.FindAllSubmatch(buf, -1) {
		key := string(m[1])
		lk := strings.ToLower(key)
		if seen[lk] || benignMediaTags[lk] {
			continue
		}
		seen[lk] = true
		keys = append(keys, key)
	}
	return keys, values
}

func parseQuickTimeMetaAtom(meta []byte, keys *[]string, values map[string]string, seen map[string]bool) {
	// meta payload starts after size(4)+type(4); QuickTime often inserts a
	// 4-byte version/flags field before child atoms.
	for _, base := range []int{8, 12} {
		if base >= len(meta) {
			continue
		}
		var keyNames []string
		var ilst []byte
		for typ, payload := range boxes(meta[base:], 8) {
			switch typ {
			case "keys":
				keyNames = parseQuickTimeKeysAtom(payload)
			case "ilst":
				ilst = payload
			}
		}
		if len(keyNames) == 0 {
			continue
		}
		for _, key := range keyNames {
			lk := strings.ToLower(key)
			if seen[lk] || benignMediaTags[lk] {
				continue
			}
			seen[lk] = true
			*keys = append(*keys, key)
		}
		if len(ilst) > 0 {
			for idx, val := range parseQuickTimeIlstValues(ilst) {
				if idx <= 0 || idx > len(keyNames) || val == "" {
					continue
				}
				values[keyNames[idx-1]] = val
			}
		}
		return
	}
}

func parseQuickTimeKeysAtom(payload []byte) []string {
	if len(payload) < 8 {
		return nil
	}
	count := int(binary.BigEndian.Uint32(payload[4:8]))
	if count <= 0 || count > 512 {
		return nil
	}
	out := make([]string, 0, count)
	for ns, name := range boxes(payload[8:], 8) {
		if count--; count < 0 {
			break
		}
		if ns == "mdta" {
			if s := cleanText(name); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func parseQuickTimeIlstValues(ilst []byte) map[int]string {
	out := map[int]string{}
	for index, entry := range boxes(ilst, 8) {
		if v := firstDataString(entry); v != "" {
			out[int(binary.BigEndian.Uint32([]byte(index)))] = v
		}
	}
	return out
}

func firstDataString(entry []byte) string {
	for typ, body := range boxes(entry, 16) {
		if typ == "data" {
			if s := decodeQuickTimeData(body[8:]); s != "" {
				return s
			}
		}
	}
	return ""
}

// boxes yields the type and body of each size-prefixed atom in b, stopping
// at the first one shorter than minSize or running past the end.
func boxes(b []byte, minSize int) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		for off := 0; off+minSize <= len(b); {
			size := int(binary.BigEndian.Uint32(b[off:]))
			if size < minSize || off+size > len(b) || !yield(string(b[off+4:off+8]), b[off+8:off+size]) {
				return
			}
			off += size
		}
	}
}

func decodeQuickTimeData(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	if s := cleanText(payload); s != "" {
		return s
	}
	switch len(payload) {
	case 1:
		return strconv.FormatUint(uint64(payload[0]), 10)
	case 2:
		return strconv.FormatUint(uint64(binary.BigEndian.Uint16(payload)), 10)
	case 4:
		n := binary.BigEndian.Uint32(payload)
		if n < 1_000_000 {
			return strconv.FormatUint(uint64(n), 10)
		}
	}
	return ""
}
