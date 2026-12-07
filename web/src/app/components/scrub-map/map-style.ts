/**
 * The map tile host and its styles. The host must match MapTileHost in
 * internal/desktop/openmap.go, the only third-party origin the desktop
 * security policy allows.
 */
export const MAP_TILE_HOST = "https://tiles.openfreemap.org";

export const MAP_STYLES = {
  light: `${MAP_TILE_HOST}/styles/positron`,
  dark: `${MAP_TILE_HOST}/styles/dark`,
} as const;

/** MapLibre's worker, copied into the build by angular.json. */
export const MAP_WORKER = "maplibre/maplibre-gl-worker.mjs";

/** Street level: a block or two around the point. */
export const MAP_ZOOM = 15;

/** How long the first style and tiles may take before the map counts as failed. */
export const MAP_TIMEOUT_MS = 15_000;
