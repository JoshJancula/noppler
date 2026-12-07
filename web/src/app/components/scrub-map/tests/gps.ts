import { describe, expect, it } from "vitest";
import { parseGpsValue, resolveCoords } from "../gps";

// Mirrors gpsTextCases in internal/scrub/coord_test.go.
const cases: [string, number, number, boolean][] = [
  ["37.774900 N, 122.419400 W", 37.7749, -122.4194, true],
  ["37.774900 N, 122.419400 W, 10 m", 37.7749, -122.4194, true],
  ["33.856800 S, 151.215300 E, -3 m", -33.8568, 151.2153, true],
  [" 51.500700 N, 0.124600 W ", 51.5007, -0.1246, true],
  ["0.000000 N, 0.000000 E", 0, 0, false],
  ["91.000000 N, 10.000000 E", 0, 0, false],
  ["10.000000 N, 181.000000 E", 0, 0, false],
  ["37.7749, -122.4194", 0, 0, false],
  ["37,46.494N, 122,25.164W", 0, 0, false],
  ["", 0, 0, false],
];

describe("gps", () => {
  it.each(cases)("parses %j", (text, lat, lon, ok) => {
    const got = parseGpsValue(text);
    if (!ok) {
      expect(got).toBeNull();
      return;
    }
    expect(got!.lat).toBeCloseTo(lat, 9);
    expect(got!.lon).toBeCloseTo(lon, 9);
  });

  it("prefers the coordinates sent with an item and falls back to its text", () => {
    expect(resolveCoords({ Label: "GPS", Value: "1.000000 N, 2.000000 E", Lat: 5, Lon: 6 })).toEqual({ lat: 5, lon: 6 });
    expect(resolveCoords({ Label: "location", Value: "33.856800 S, 151.215300 E" })).toEqual({ lat: -33.8568, lon: 151.2153 });
    expect(resolveCoords({ Label: "place", Value: "Sydney" })).toBeNull();
    expect(resolveCoords({ Label: "GPS", Value: "", Lat: 0, Lon: 0 })).toBeNull();
    expect(resolveCoords({ Label: "GPS", Value: "", Lat: 95, Lon: 0 })).toBeNull();
  });
});
