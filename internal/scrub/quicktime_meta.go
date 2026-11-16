package scrub

import (
	"encoding/binary"
	"os"
	"strconv"
	"strings"
)

const maxQuickTimeScan = 64 << 20

// scanQuickTimeMetadata returns mdta key names and string values from
// QuickTime/MP4 meta keys+ilst atoms (including values ffprobe omits).
func scanQuickTimeMetadata(path string) (keys []string, values map[string]string) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, nil
	}
	n := info.Size()
	if n <= 0 {
		return nil, nil
	}
	if n > maxQuickTimeScan {
		n = maxQuickTimeScan
	}
	buf := make([]byte, int(n))
	nr, err := f.Read(buf)
	if nr == 0 {
		return nil, nil
	}
	buf = buf[:nr]
	_ = err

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
		for off := base; off+8 <= len(meta); {
			size := int(binary.BigEndian.Uint32(meta[off:]))
			if size < 8 || off+size > len(meta) {
				break
			}
			typ := string(meta[off+4 : off+8])
			payload := meta[off+8 : off+size]
			switch typ {
			case "keys":
				keyNames = parseQuickTimeKeysAtom(payload)
			case "ilst":
				ilst = payload
			}
			off += size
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
	off := 8
	out := make([]string, 0, count)
	for i := 0; i < count && off+8 <= len(payload); i++ {
		size := int(binary.BigEndian.Uint32(payload[off:]))
		if size < 8 || off+size > len(payload) {
			break
		}
		ns := string(payload[off+4 : off+8])
		name := payload[off+8 : off+size]
		if ns == "mdta" {
			if s := cleanText(name); s != "" {
				out = append(out, s)
			}
		}
		off += size
	}
	return out
}

func parseQuickTimeIlstValues(ilst []byte) map[int]string {
	out := map[int]string{}
	for off := 0; off+8 <= len(ilst); {
		size := int(binary.BigEndian.Uint32(ilst[off:]))
		if size < 8 || off+size > len(ilst) {
			break
		}
		index := int(binary.BigEndian.Uint32(ilst[off+4 : off+8]))
		entry := ilst[off+8 : off+size]
		if v := firstDataString(entry); v != "" {
			out[index] = v
		}
		off += size
	}
	return out
}

func firstDataString(entry []byte) string {
	for off := 0; off+16 <= len(entry); {
		size := int(binary.BigEndian.Uint32(entry[off:]))
		if size < 16 || off+size > len(entry) {
			break
		}
		if string(entry[off+4:off+8]) == "data" {
			payload := entry[off+16 : off+size]
			if s := decodeQuickTimeData(payload); s != "" {
				return s
			}
		}
		off += size
	}
	return ""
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
