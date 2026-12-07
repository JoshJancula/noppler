package scrub

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Coord is a position in decimal degrees, south and west negative. Like
// Finding.Value it is for on-screen review only and must never be logged.
type Coord struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// newCoord returns c when it is a real position. 0, 0 is rejected: cameras
// without a fix often write it, and a map there would mislead.
func newCoord(lat, lon float64) *Coord {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 || (lat == 0 && lon == 0) {
		return nil
	}
	return &Coord{Lat: lat, Lon: lon}
}

// signed applies a hemisphere letter: S and W are negative.
func signed(v float64, ref string) float64 {
	if ref == "S" || ref == "W" {
		return -v
	}
	return v
}

var gpsText = regexp.MustCompile(`^(\d+(?:\.\d+)?) ([NS]), (\d+(?:\.\d+)?) ([EW])(?:, -?\d+ m)?$`)

// ParseGPS reads the text gpsValue and formatISO6709 print,
// "37.774900 N, 122.419400 W" with an optional ", 10 m". It is the fallback
// for a value that arrives without its Coord. Keep it in step with
// parseGpsValue in web/src/app/components/scrub-map/gps.ts.
func ParseGPS(v string) *Coord {
	m := gpsText.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return nil
	}
	lat, err1 := strconv.ParseFloat(m[1], 64)
	lon, err2 := strconv.ParseFloat(m[3], 64)
	if err1 != nil || err2 != nil {
		return nil
	}
	return newCoord(signed(lat, m[2]), signed(lon, m[4]))
}

var xmpDegrees = regexp.MustCompile(`^(\d+),(\d+(?:\.\d+)?)(?:,(\d+(?:\.\d+)?))?([NSEW])$`)

// xmpCoord reads XMP's exif:GPSLatitude and exif:GPSLongitude, written as
// "37,46.494N" (degrees, decimal minutes) or "37,46,29.64N".
func xmpCoord(lat, lon string) *Coord {
	a, okA := xmpAngle(lat, "NS")
	b, okB := xmpAngle(lon, "EW")
	if !okA || !okB {
		return nil
	}
	return newCoord(a, b)
}

func xmpAngle(v, refs string) (float64, bool) {
	m := xmpDegrees.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil || !strings.Contains(refs, m[4]) {
		return 0, false
	}
	d, _ := strconv.ParseFloat(m[1], 64)
	mins, _ := strconv.ParseFloat(m[2], 64)
	var secs float64
	if m[3] != "" {
		secs, _ = strconv.ParseFloat(m[3], 64)
	}
	if mins >= 60 || secs >= 60 {
		return 0, false
	}
	return signed(d+mins/60+secs/3600, m[4]), true
}
