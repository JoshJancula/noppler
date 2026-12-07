// Package scrub removes identifying metadata (location, device, capture time)
// from images, video, and audio so files are safer to share. Images are
// rewritten losslessly in pure Go; video and audio go through ffmpeg stream
// copy. Findings carry the original values for on-screen review only; callers
// must not log them.
package scrub

import (
	"bytes"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Category groups findings for user-facing summaries.
type Category string

const (
	CatLocation Category = "location"
	CatDevice   Category = "device"
	CatTime     Category = "time"
	CatOther    Category = "other"
)

// Finding is one metadata item that was present in the input.
type Finding struct {
	Container string   `json:"container"` // exif, xmp, iptc, png:tEXt, tag, ...
	Category  Category `json:"category"`
	Detail    string   `json:"detail"` // tag or block name
	// Value is the human-readable content, shown only when the user reveals it.
	// It must never be logged. Empty means present but not displayable.
	Value string `json:"value,omitempty"`
	// Coord is the position a location Value names, when it can be read
	// reliably.
	Coord *Coord `json:"coord,omitempty"`
}

// Item is one labelled finding for display.
type Item struct {
	Label string
	Value string
	Coord *Coord
}

// Group is the findings of one category, in display order.
type Group struct {
	Category Category
	Items    []Item
}

// Grouped returns findings by category (location, device, time, other),
// de-duplicated by label and sorted, keeping values.
func Grouped(fs []Finding) []Group {
	by := map[Category][]Item{}
	seen := map[string]bool{}
	for _, f := range fs {
		key := string(f.Category) + "\x00" + f.Detail
		if seen[key] {
			continue
		}
		seen[key] = true
		by[f.Category] = append(by[f.Category], Item{Label: f.Detail, Value: f.Value, Coord: f.Coord})
	}
	var out []Group
	for _, c := range []Category{CatLocation, CatDevice, CatTime, CatOther} {
		items := by[c]
		if len(items) == 0 {
			continue
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
		out = append(out, Group{Category: c, Items: items})
	}
	return out
}

// cleanText returns s trimmed, capped, and empty if it is not printable text.
func cleanText(b []byte) string {
	if !utf8.Valid(b) {
		return ""
	}
	s := strings.TrimSpace(strings.Trim(string(b), "\x00"))
	for _, r := range s {
		if r < 0x20 && r != '\n' && r != '\t' {
			return ""
		}
	}
	if len(s) > 240 {
		s = s[:240] + "..."
	}
	return s
}

// HasLocation reports whether any finding is location data.
func HasLocation(fs []Finding) bool {
	return slices.ContainsFunc(fs, func(f Finding) bool { return f.Category == CatLocation })
}

// xmpValue extracts a property from an XMP packet, either as an attribute or
// as element text (nested list markup is flattened).
func xmpValue(packet []byte, name string) string {
	q := regexp.QuoteMeta(name)
	if m := regexp.MustCompile(`(?is)\b` + q + `\s*=\s*"([^"]*)"`).FindSubmatch(packet); m != nil {
		return cleanText(m[1])
	}
	if m := regexp.MustCompile(`(?is)<` + q + `\b[^>]*>(.*?)</` + q + `>`).FindSubmatch(packet); m != nil {
		var parts []string
		for _, p := range regexp.MustCompile(`<[^>]+>`).Split(string(m[1]), -1) {
			if p = strings.Join(strings.Fields(p), " "); p != "" {
				parts = append(parts, p)
			}
		}
		return cleanText([]byte(strings.Join(parts, ", ")))
	}
	return ""
}

// xmpPacketFindings is xmpFindings for a whole packet, which counts as a
// finding even without RDF content.
func xmpPacketFindings(packet []byte) []Finding {
	if fs := xmpFindings("xmp", packet); fs != nil {
		return fs
	}
	return []Finding{{Container: "xmp", Category: CatOther, Detail: "XMP packet"}}
}

// xmpFindings classifies an XMP packet. Packets with no RDF content (for
// example a neutralized placeholder) yield nil.
func xmpFindings(container string, packet []byte) []Finding {
	if !bytes.Contains(packet, []byte("<rdf:")) && !bytes.Contains(packet, []byte("rdf:RDF")) {
		return nil
	}
	fs := []Finding{{Container: container, Category: CatOther, Detail: "XMP packet"}}
	if lat, lon := xmpValue(packet, "exif:GPSLatitude"), xmpValue(packet, "exif:GPSLongitude"); lat != "" || lon != "" {
		v := strings.Trim(lat+", "+lon, ", ")
		fs = append(fs, Finding{Container: container, Category: CatLocation, Detail: "XMP GPS", Value: v, Coord: xmpCoord(lat, lon)})
	}
	checks := []struct {
		prop   string
		cat    Category
		detail string
	}{
		{"photoshop:City", CatLocation, "XMP city"},
		{"photoshop:State", CatLocation, "XMP region"},
		{"photoshop:Country", CatLocation, "XMP country"},
		{"Iptc4xmpCore:Location", CatLocation, "XMP place"},
		{"tiff:Make", CatDevice, "XMP camera make"},
		{"tiff:Model", CatDevice, "XMP camera model"},
		{"xmp:CreatorTool", CatDevice, "XMP software"},
		{"aux:SerialNumber", CatDevice, "XMP serial number"},
		{"aux:LensModel", CatDevice, "XMP lens"},
		{"xmp:CreateDate", CatTime, "XMP created"},
		{"xmp:ModifyDate", CatTime, "XMP modified"},
		{"photoshop:DateCreated", CatTime, "XMP date"},
		{"exif:DateTimeOriginal", CatTime, "XMP captured"},
	}
	lower := bytes.ToLower(packet)
	for _, c := range checks {
		if bytes.Contains(lower, []byte(strings.ToLower(c.prop))) {
			fs = append(fs, Finding{Container: container, Category: c.cat, Detail: c.detail, Value: xmpValue(packet, c.prop)})
		}
	}
	return fs
}

// textFindings classifies a free-form text keyword (PNG tEXt, comments).
func textFindings(container, keyword string, text []byte) []Finding {
	if strings.EqualFold(keyword, "XML:com.adobe.xmp") {
		if fs := xmpFindings(container, text); fs != nil {
			return fs
		}
	}
	cat := CatOther
	k := strings.ToLower(keyword)
	switch {
	case strings.Contains(k, "gps") || strings.Contains(k, "location"):
		cat = CatLocation
	case strings.Contains(k, "software") || strings.Contains(k, "make") || strings.Contains(k, "model") || strings.Contains(k, "source"):
		cat = CatDevice
	case strings.Contains(k, "time") || strings.Contains(k, "date"):
		cat = CatTime
	}
	detail := "text: " + keyword
	if keyword == "" {
		detail = "text"
	}
	return []Finding{{Container: container, Category: cat, Detail: detail, Value: cleanText(text)}}
}
