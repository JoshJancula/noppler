package scrub

import (
	"math"
	"testing"
)

// gpsTextCases mirror the cases in web/src/app/components/scrub-map/tests/gps.ts.
var gpsTextCases = []struct {
	in       string
	lat, lon float64
	ok       bool
}{
	{"37.774900 N, 122.419400 W", 37.7749, -122.4194, true},
	{"37.774900 N, 122.419400 W, 10 m", 37.7749, -122.4194, true},
	{"33.856800 S, 151.215300 E, -3 m", -33.8568, 151.2153, true},
	{" 51.500700 N, 0.124600 W ", 51.5007, -0.1246, true},
	{"0.000000 N, 0.000000 E", 0, 0, false},
	{"91.000000 N, 10.000000 E", 0, 0, false},
	{"10.000000 N, 181.000000 E", 0, 0, false},
	{"37.7749, -122.4194", 0, 0, false},
	{"37,46.494N, 122,25.164W", 0, 0, false},
	{"", 0, 0, false},
}

func TestParseGPS(t *testing.T) {
	for _, c := range gpsTextCases {
		got := ParseGPS(c.in)
		if (got != nil) != c.ok {
			t.Errorf("%q: got %+v, want ok=%v", c.in, got, c.ok)
			continue
		}
		if got != nil && (math.Abs(got.Lat-c.lat) > 1e-9 || math.Abs(got.Lon-c.lon) > 1e-9) {
			t.Errorf("%q: got %+v", c.in, got)
		}
	}
}

// Every formatter's output must read back through ParseGPS, or the UI
// fallback would miss it.
func TestFormattedGPSParses(t *testing.T) {
	v, c := formatISO6709("-33.8568+151.2153-003.000/")
	if p := ParseGPS(v); p == nil || c == nil || math.Abs(p.Lat-c.Lat) > 1e-6 || math.Abs(p.Lon-c.Lon) > 1e-6 {
		t.Errorf("%q parsed %+v, formatter said %+v", v, p, c)
	}
	info := parseExif(gpsTIFF())
	for _, f := range info.findings {
		if f.Detail == "GPS" {
			if p := ParseGPS(f.Value); p == nil || math.Abs(p.Lat-f.Coord.Lat) > 1e-6 || math.Abs(p.Lon-f.Coord.Lon) > 1e-6 {
				t.Errorf("%q parsed %+v, coord %+v", f.Value, p, f.Coord)
			}
		}
	}
}

func TestXMPCoord(t *testing.T) {
	for _, c := range []struct {
		lat, lon string
		want     *Coord
	}{
		{"37,46.494N", "122,25.164W", &Coord{37 + 46.494/60, -(122 + 25.164/60)}},
		{"33,51,24.48S", "151,12,55.08E", &Coord{-(33 + 51.0/60 + 24.48/3600), 151 + 12.0/60 + 55.08/3600}},
		{"37,46.494E", "122,25.164W", nil},
		{"37,61.0N", "122,25.164W", nil},
		{"37.7749", "-122.4194", nil},
		{"37,46.494N", "", nil},
	} {
		got := xmpCoord(c.lat, c.lon)
		if (got == nil) != (c.want == nil) || got != nil && (math.Abs(got.Lat-c.want.Lat) > 1e-9 || math.Abs(got.Lon-c.want.Lon) > 1e-9) {
			t.Errorf("%q %q: got %+v, want %+v", c.lat, c.lon, got, c.want)
		}
	}
	fs := xmpFindings("xmp", []byte(`<rdf:RDF><rdf:Description exif:GPSLatitude="37,46.494N" exif:GPSLongitude="122,25.164W"/></rdf:RDF>`))
	for _, f := range fs {
		if f.Detail == "XMP GPS" && f.Coord == nil {
			t.Error("XMP GPS finding has no coord")
		}
	}
}
