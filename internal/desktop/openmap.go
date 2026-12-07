package desktop

import (
	"fmt"
	"math"
)

// MapTileHost serves the map styles, sprites, fonts and tiles the UI shows
// under a location. It is the only third-party host in
// ContentSecurityPolicy.
const MapTileHost = "https://tiles.openfreemap.org"

// ContentSecurityPolicy is the desktop app's policy. Keep the third-party
// part to MapTileHost and only what the map needs:
//   - connect-src MapTileHost: style, tiles, sprites and fonts, fetched only
//     after the user asks to see a map.
//   - worker-src and img-src blob:: MapLibre decodes tiles in a worker and
//     draws sprites from blobs it makes itself.
//
// Frames, forms and other origins stay closed.
const ContentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data: blob:; media-src 'self'; font-src 'self'; " +
	"connect-src 'self' " + MapTileHost + "; worker-src 'self' blob:; " +
	"object-src 'none'; base-uri 'none'; frame-src 'none'; frame-ancestors 'none'; form-action 'none'"

// osmPin is the OpenStreetMap page with a marker at a position.
func osmPin(lat, lon float64) string {
	return fmt.Sprintf("https://www.openstreetmap.org/?mlat=%.6f&mlon=%.6f#map=16/%.6f/%.6f", lat, lon, lat, lon)
}

// OpenMap opens OpenStreetMap in the system browser with a marker at lat,
// lon. The UI passes a position, never a URL, so the browser can only be
// sent to OpenStreetMap. The position is not logged.
func (s *Service) OpenMap(lat, lon float64) error {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return s.errorf("error.map_position")
	}
	return s.deps.OpenURL(osmPin(lat, lon))
}
