import { ScrubItem } from "../../models/bridge";

/** A position in decimal degrees, south and west negative. */
export interface Coord {
  lat: number;
  lon: number;
}

/** "37.774900 N, 122.419400 W" with an optional ", 10 m", as Go's gpsValue and formatISO6709 print it. */
const GPS_TEXT = /^(\d+(?:\.\d+)?) ([NS]), (\d+(?:\.\d+)?) ([EW])(?:, -?\d+ m)?$/;

/**
 * A real position, or null. 0, 0 is rejected: cameras without a fix often
 * write it, and a map there would mislead.
 */
function coord(lat: number, lon: number): Coord | null {
  if (!Number.isFinite(lat) || !Number.isFinite(lon) || Math.abs(lat) > 90 || Math.abs(lon) > 180 || (lat === 0 && lon === 0)) {
    return null;
  }
  return { lat, lon };
}

/**
 * Reads the location text Noppler shows. Keep it in step with ParseGPS in
 * internal/scrub/coord.go.
 */
export function parseGpsValue(value: string): Coord | null {
  const m = GPS_TEXT.exec(value.trim());
  if (!m) {
    return null;
  }
  const lat = Number(m[1]) * (m[2] === "S" ? -1 : 1);
  const lon = Number(m[3]) * (m[4] === "W" ? -1 : 1);
  return coord(lat, lon);
}

/** The position a metadata item names: its Lat and Lon when sent, else read from its text. */
export function resolveCoords(item: ScrubItem): Coord | null {
  if (item.Lat !== undefined && item.Lon !== undefined) {
    return coord(item.Lat, item.Lon);
  }
  return parseGpsValue(item.Value);
}
