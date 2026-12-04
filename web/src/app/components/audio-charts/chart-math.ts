/** Pure helpers for the audio charts (no DOM), so they can be unit tested. */

import { AnalyzePass } from "../../models/bridge";

export type RGBA = [number, number, number, number];

/** Decodes the spectrogram levels (Go []byte arrives as base64). */
export function decodeLevels(b64: string | number[] | null | undefined): Uint8Array {
  if (!b64) {
    return new Uint8Array(0);
  }
  if (Array.isArray(b64)) {
    return Uint8Array.from(b64);
  }
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) {
    out[i] = bin.charCodeAt(i);
  }
  return out;
}

/** Position of hz on a log axis from lo to hi, 0..1 (may fall outside). */
export function logPos(hz: number, lo: number, hi: number): number {
  return Math.log(hz / lo) / Math.log(hi / lo);
}

/** Inverse of logPos. */
export function logHz(pos: number, lo: number, hi: number): number {
  return lo * Math.pow(hi / lo, pos);
}

/**
 * Parses a computed CSS colour: rgb()/rgba() with comma or space syntax, or
 * color(srgb r g b / a) as WebKit reports color-mix() results.
 */
export function parseColor(css: string): RGBA {
  const s = css.trim();
  let m = /^color\(srgb\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)(?:\s*\/\s*([\d.]+))?\)$/.exec(s);
  if (m) {
    return [+m[1] * 255, +m[2] * 255, +m[3] * 255, m[4] === undefined ? 1 : +m[4]];
  }
  m = /^rgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)(?:\s*[,/]\s*([\d.]+))?\s*\)$/.exec(s);
  if (m) {
    return [+m[1], +m[2], +m[3], m[4] === undefined ? 1 : +m[4]];
  }
  m = /^#([0-9a-f]{6})$/i.exec(s);
  if (m) {
    const n = parseInt(m[1], 16);
    return [(n >> 16) & 255, (n >> 8) & 255, n & 255, 1];
  }
  return [0, 0, 0, 1];
}

/** Linear mix of two colours, t in 0..1. */
export function mix(a: RGBA, b: RGBA, t: number): RGBA {
  const u = Math.max(0, Math.min(1, t));
  return [a[0] + (b[0] - a[0]) * u, a[1] + (b[1] - a[1]) * u, a[2] + (b[2] - a[2]) * u, a[3] + (b[3] - a[3]) * u];
}

export function cssColor(c: RGBA): string {
  return `rgba(${Math.round(c[0])}, ${Math.round(c[1])}, ${Math.round(c[2])}, ${c[3]})`;
}

/** Frequency ticks for a log axis between lo and hi. */
export function freqTicks(lo: number, hi: number): number[] {
  return [50, 100, 200, 300, 500, 1000, 2000, 3400, 5000, 8000].filter((f) => f >= lo && f <= hi);
}

export function freqLabel(hz: number, locale = "en"): string {
  const fmt = new Intl.NumberFormat(locale, { maximumFractionDigits: hz >= 1000 ? 1 : 0, useGrouping: false });
  return hz >= 1000 ? `${fmt.format(hz / 1000)}k` : fmt.format(hz);
}

/** Time ticks: about five round steps across the clip. */
export function timeTicks(seconds: number): number[] {
  const steps = [1, 2, 5, 10, 15, 30, 60, 120, 300, 600];
  const step = steps.find((s) => seconds / s <= 6) ?? 1200;
  const out: number[] = [];
  for (let t = 0; t <= seconds + 1e-9; t += step) {
    out.push(t);
  }
  return out;
}

/** Round ticks between lo and hi, about n of them (steps of 1, 2 or 5 x 10^k). */
export function rangeTicks(lo: number, hi: number, n = 5): number[] {
  if (!(hi > lo)) {
    return [];
  }
  const raw = (hi - lo) / n;
  const mag = Math.pow(10, Math.floor(Math.log10(raw)));
  const step = [1, 2, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? 10 * mag;
  const out: number[] = [];
  for (let t = Math.ceil(lo / step) * step; t <= hi + 1e-9; t += step) {
    out.push(+t.toFixed(6));
  }
  return out;
}

/** Spectrum value at hz by nearest point. */
export function spectrumAt(db: number[], lo: number, hi: number, hz: number): number {
  const i = Math.round(logPos(hz, lo, hi) * db.length - 0.5);
  return db[Math.max(0, Math.min(db.length - 1, i))];
}

const VIDEO_EXT = new Set(["mp4", "m4v", "mov", "webm", "mkv", "avi"]);
const AUDIO_EXT = new Set(["wav", "mp3", "m4a", "aac", "flac", "ogg", "aif", "aiff"]);

/** Which player a file needs, from its extension; null when it has none. */
export function mediaKind(path: string): "video" | "audio" | null {
  const base = path.split(/[\\/]/).pop() ?? "";
  const i = base.lastIndexOf(".");
  const ext = i > 0 ? base.slice(i + 1).toLowerCase() : "";
  return VIDEO_EXT.has(ext) ? "video" : AUDIO_EXT.has(ext) ? "audio" : null;
}

export interface GramShape {
  Rows: number;
  Cols: number;
  Seconds: number;
  RangeDB: number;
  TopDB?: number;
}

/**
 * The spectrogram's level per row at time t, in dB on the Spectrum's scale,
 * interpolated between neighbouring columns so a moving playhead reads
 * smoothly. Null when the data carries no TopDB.
 */
export function columnAt(levels: Uint8Array, g: GramShape, t: number): number[] | null {
  if (g.TopDB === undefined || !g.Cols || !g.Rows || !(g.Seconds > 0)) {
    return null;
  }
  const pos = Math.max(0, Math.min(g.Cols - 1, (t / g.Seconds) * g.Cols - 0.5));
  const c0 = Math.floor(pos);
  const c1 = Math.min(g.Cols - 1, c0 + 1);
  const u = pos - c0;
  const floor = g.TopDB - g.RangeDB;
  const out: number[] = [];
  for (let r = 0; r < g.Rows; r++) {
    const a = levels[r * g.Cols + c0] ?? 0;
    const b = levels[r * g.Cols + c1] ?? 0;
    out.push(floor + ((a + (b - a) * u) / 255) * g.RangeDB);
  }
  return out;
}

/** The player's tag for a pass under the playhead; it names the source only
 * when the guess is likely. */
export function passingKey(p: Pick<AnalyzePass, "Kind" | "KindLikely" | "Possible">): string {
  if (p.Possible) {
    return "analyze.player.passing_possible";
  }
  if (p.Kind === "aircraft") {
    return "analyze.player.passing_aircraft";
  }
  if (p.KindLikely && p.Kind && p.Kind !== "unknown") {
    return `analyze.player.passing_${p.Kind}`;
  }
  return "analyze.player.passing";
}
