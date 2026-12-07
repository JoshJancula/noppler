import { VideoTrack } from "../../models/bridge";

/** A box in video pixels. */
export interface FrameBox {
  readonly x: number;
  readonly y: number;
  readonly w: number;
  readonly h: number;
}

/** Video styles on offer; the cloak is photo-only for now. */
export type VideoStyle = "box" | "blur";

/** A box the user placed on one frame of a face they added. */
export interface Keyframe {
  readonly frame: number;
  readonly box: FrameBox;
}

/**
 * One face in the review. A found face keeps the boxes Go tracked; one the
 * user added is boxes they placed, filled in between. start and end are the
 * frames covered, which the user can move past what was found: beyond the
 * tracked frames the nearest box is held.
 */
export interface ReviewTrack {
  readonly id: number;
  readonly kind: "found" | "added";
  /** Index into the opened video's Tracks; found faces only. */
  readonly source?: number;
  /** Sorted by frame; added faces only. */
  readonly keys?: readonly Keyframe[];
  readonly start: number;
  readonly end: number;
  readonly style: VideoStyle;
  readonly removed: boolean;
  /** Go flagged it: short, or the detector kept losing it. */
  readonly review: boolean;
  /** The detector was unsure it is a face, so it starts turned off. */
  readonly possible?: boolean;
  /** Tracks sharing a number are one person, listed and edited together. */
  readonly person: number;
}

/** One row of the review: a person and the tracks (parts) they appear in, by start. */
export interface Person {
  readonly key: number;
  /** 1-based number shown in the list. */
  readonly n: number;
  readonly tracks: readonly ReviewTrack[];
  readonly kind: ReviewTrack["kind"];
  readonly possible: boolean;
  /** Every part is turned off. */
  readonly removed: boolean;
  /** A part still on needs a look. */
  readonly review: boolean;
}

/** How long, in seconds, a face the user adds is covered at first. */
export const ADDED_SECONDS = 2;

/**
 * Likely faces first, then possible ones turned off. Possible faces stay a
 * person each: too unclear to match.
 */
export function initialTracks(tracks: readonly VideoTrack[], style: VideoStyle): ReviewTrack[] {
  const alone = Math.max(0, ...tracks.map((t) => t.Person)) + 1;
  const order = tracks.map((t, i) => ({ t, i })).sort((a, b) => Number(b.t.Likely) - Number(a.t.Likely));
  return order.map(({ t, i }, n) => ({
    person: t.Likely ? t.Person : alone + i,
    id: n + 1,
    kind: "found",
    source: i,
    start: t.Start,
    end: t.Start + t.Sources.length - 1,
    style,
    removed: !t.Likely,
    review: t.Review,
    possible: !t.Likely,
  }));
}

/** The box track t covers on frame f, or null when it does not cover f. */
export function boxAt(t: ReviewTrack, f: number, tracks: readonly VideoTrack[], withRemoved = false): FrameBox | null {
  if ((t.removed && !withRemoved) || f < t.start || f > t.end) {
    return null;
  }
  if (t.kind === "found") {
    const src = tracks[t.source ?? -1];
    if (!src || src.Sources.length === 0) {
      return null;
    }
    const i = Math.min(Math.max(f - src.Start, 0), src.Sources.length - 1);
    const b = src.Boxes;
    return { x: b[4 * i], y: b[4 * i + 1], w: b[4 * i + 2], h: b[4 * i + 3] };
  }
  return interpolate(t.keys ?? [], f);
}

/** Boxes between two keyframes are blended; before the first and after the last, held. */
export function interpolate(keys: readonly Keyframe[], f: number): FrameBox | null {
  if (keys.length === 0) {
    return null;
  }
  if (f <= keys[0].frame) {
    return keys[0].box;
  }
  const last = keys[keys.length - 1];
  if (f >= last.frame) {
    return last.box;
  }
  const j = keys.findIndex((k) => k.frame > f);
  const a = keys[j - 1];
  const b = keys[j];
  const t = (f - a.frame) / (b.frame - a.frame);
  const mix = (p: number, q: number) => Math.round(p + (q - p) * t);
  return { x: mix(a.box.x, b.box.x), y: mix(a.box.y, b.box.y), w: mix(a.box.w, b.box.w), h: mix(a.box.h, b.box.h) };
}

/** A face the user drew on frame f, covering ADDED_SECONDS from there. */
export function addTrack(
  list: readonly ReviewTrack[],
  f: number,
  box: FrameBox,
  frames: number,
  fps: number,
  style: VideoStyle,
): ReviewTrack[] {
  const id = Math.max(0, ...list.map((t) => t.id)) + 1;
  const end = Math.min(frames - 1, f + Math.max(1, Math.round(ADDED_SECONDS * fps)) - 1);
  const person = Math.max(-1, ...list.map((t) => t.person)) + 1;
  return [...list, { id, person, kind: "added", keys: [{ frame: f, box }], start: f, end, style, removed: false, review: false }];
}

/** The review's rows: one per person, likely faces before possible ones, each by when they first appear. */
export function people(list: readonly ReviewTrack[]): Person[] {
  const by = new Map<number, ReviewTrack[]>();
  for (const t of list) {
    by.set(t.person, [...(by.get(t.person) ?? []), t]);
  }
  const groups = [...by.entries()].map(([key, ts]) => ({ key, parts: [...ts].sort((a, b) => a.start - b.start) }));
  groups.sort(
    (a, b) =>
      Number(a.parts.every((t) => t.possible)) - Number(b.parts.every((t) => t.possible)) ||
      a.parts[0].start - b.parts[0].start ||
      a.key - b.key,
  );
  return groups.map(({ key, parts }, i) => {
    return {
      key,
      n: i + 1,
      tracks: parts,
      kind: parts[0].kind,
      possible: parts.every((t) => t.possible),
      removed: parts.every((t) => t.removed),
      review: parts.some((t) => t.review && !t.removed),
    };
  });
}

/** Changes every part of a person. */
export function updatePerson(
  list: readonly ReviewTrack[],
  person: number,
  change: Partial<Pick<ReviewTrack, "style" | "removed">>,
): ReviewTrack[] {
  return list.map((t) => (t.person === person ? { ...t, ...change } : t));
}

/** Makes one part a person of its own, when grouping joined two people. */
export function separate(list: readonly ReviewTrack[], id: number): ReviewTrack[] {
  const person = Math.max(-1, ...list.map((t) => t.person)) + 1;
  return list.map((t) => (t.id === id ? { ...t, person } : t));
}

/** Places box on frame f of an added face, replacing a keyframe already there, and covers f. */
export function setKey(list: readonly ReviewTrack[], id: number, f: number, box: FrameBox): ReviewTrack[] {
  return list.map((t) => {
    if (t.id !== id || t.kind !== "added") {
      return t;
    }
    const keys = [...(t.keys ?? []).filter((k) => k.frame !== f), { frame: f, box }].sort((a, b) => a.frame - b.frame);
    return { ...t, keys, start: Math.min(t.start, f), end: Math.max(t.end, f) };
  });
}

/** Moves where a face starts (or ends) to frame f, keeping at least one frame covered. */
export function setRange(list: readonly ReviewTrack[], id: number, edge: "start" | "end", f: number): ReviewTrack[] {
  return list.map((t) => {
    if (t.id !== id) {
      return t;
    }
    return edge === "start" ? { ...t, start: Math.min(f, t.end) } : { ...t, end: Math.max(f, t.start) };
  });
}

export function update(list: readonly ReviewTrack[], id: number, change: Partial<Pick<ReviewTrack, "style" | "removed">>): ReviewTrack[] {
  return list.map((t) => (t.id === id ? { ...t, ...change } : t));
}

/** Deletes a face the user added; found faces are removed with update instead, so they can come back. */
export function deleteTrack(list: readonly ReviewTrack[], id: number): ReviewTrack[] {
  return list.filter((t) => t.id !== id);
}

/** The frame shown at a playback time; a tiny margin keeps exact frame starts on their own frame. */
export function frameAt(seconds: number, fps: number, frames: number): number {
  return Math.min(frames - 1, Math.max(0, Math.floor(seconds * fps + 1e-3)));
}

/** The time to seek to for frame f: its middle, so the player lands on it whatever its rounding. */
export function timeOf(f: number, fps: number): number {
  return (f + 0.5) / fps;
}
