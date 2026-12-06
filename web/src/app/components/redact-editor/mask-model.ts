import { RedactBox } from "../../models/bridge";

/** A box with a stable id for rendering and selection. */
export interface Mask {
  readonly id: number;
  readonly box: RedactBox;
}

/** Where a box is, without how it hides the face. */
export type Geometry = Pick<RedactBox, "X" | "Y" | "Width" | "Height">;

export interface PhotoSize {
  readonly width: number;
  readonly height: number;
}

export type Corner = "nw" | "ne" | "sw" | "se";

/** Mask edits since the photo was opened: earlier states, now, later states. */
export interface MaskHistory {
  readonly past: readonly (readonly Mask[])[];
  readonly present: readonly Mask[];
  readonly future: readonly (readonly Mask[])[];
}

export function startHistory(present: readonly Mask[]): MaskHistory {
  return { past: [], present, future: [] };
}

/** Records next as the current state. No-op when nothing changed. */
export function commit(h: MaskHistory, next: readonly Mask[]): MaskHistory {
  if (sameMasks(h.present, next)) {
    return h;
  }
  return { past: [...h.past, h.present], present: next, future: [] };
}

export function undo(h: MaskHistory): MaskHistory {
  const prev = h.past.at(-1);
  if (!prev) {
    return h;
  }
  return { past: h.past.slice(0, -1), present: prev, future: [h.present, ...h.future] };
}

export function redo(h: MaskHistory): MaskHistory {
  const next = h.future[0];
  if (!next) {
    return h;
  }
  return { past: [...h.past, h.present], present: next, future: h.future.slice(1) };
}

export function sameMasks(a: readonly Mask[], b: readonly Mask[]): boolean {
  return (
    a.length === b.length &&
    a.every((m, i) => m.id === b[i].id && sameBox(m.box, b[i].box))
  );
}

function sameBox(a: RedactBox, b: RedactBox): boolean {
  return (
    a.X === b.X &&
    a.Y === b.Y &&
    a.Width === b.Width &&
    a.Height === b.Height &&
    a.Style === b.Style &&
    a.Opacity === b.Opacity &&
    a.Blur === b.Blur &&
    a.Level === b.Level &&
    a.FaintBlur === b.FaintBlur &&
    a.Variant === b.Variant
  );
}

/**
 * The box spanning two points in photo pixels (fractions allowed). Left and
 * top round down and right and bottom round up, so the box always covers at
 * least what was drawn. Null when it would be outside the photo or empty.
 */
export function boxFromPoints(
  ax: number,
  ay: number,
  bx: number,
  by: number,
  photo: PhotoSize,
): Geometry | null {
  const x0 = Math.max(0, Math.floor(Math.min(ax, bx)));
  const y0 = Math.max(0, Math.floor(Math.min(ay, by)));
  const x1 = Math.min(photo.width, Math.ceil(Math.max(ax, bx)));
  const y1 = Math.min(photo.height, Math.ceil(Math.max(ay, by)));
  if (x1 <= x0 || y1 <= y0) {
    return null;
  }
  return { X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0 };
}

/** Moves a box by whole pixels, keeping it inside the photo. */
export function moveBox(b: RedactBox, dx: number, dy: number, photo: PhotoSize): RedactBox {
  return {
    ...b,
    X: clamp(Math.round(b.X + dx), 0, photo.width - b.Width),
    Y: clamp(Math.round(b.Y + dy), 0, photo.height - b.Height),
  };
}

/** Moves one corner to a point in photo pixels; the opposite corner stays. */
export function resizeBox(
  b: RedactBox,
  corner: Corner,
  px: number,
  py: number,
  photo: PhotoSize,
): RedactBox {
  const fixedX = corner === "nw" || corner === "sw" ? b.X + b.Width : b.X;
  const fixedY = corner === "nw" || corner === "ne" ? b.Y + b.Height : b.Y;
  const g = boxFromPoints(fixedX, fixedY, px, py, photo);
  return g ? { ...b, ...g } : b;
}

/**
 * A box from typed field values, made whole and kept inside the photo with
 * sides of at least one pixel. Null when a value is not a number.
 */
export function boxFromFields(
  x: number,
  y: number,
  width: number,
  height: number,
  photo: PhotoSize,
): Geometry | null {
  if (![x, y, width, height].every(Number.isFinite)) {
    return null;
  }
  const X = clamp(Math.floor(x), 0, photo.width - 1);
  const Y = clamp(Math.floor(y), 0, photo.height - 1);
  return {
    X,
    Y,
    Width: clamp(Math.ceil(width), 1, photo.width - X),
    Height: clamp(Math.ceil(height), 1, photo.height - Y),
  };
}

/** A square box in the middle of the photo, a fifth of its shorter side. */
export function centredBox(photo: PhotoSize): Geometry {
  const side = Math.max(1, Math.round(Math.min(photo.width, photo.height) / 5));
  return {
    X: Math.floor((photo.width - side) / 2),
    Y: Math.floor((photo.height - side) / 2),
    Width: side,
    Height: side,
  };
}

/** A point in photo pixels from a pointer position over the displayed photo. */
export function toPhoto(
  clientX: number,
  clientY: number,
  shown: Pick<DOMRect, "left" | "top" | "width" | "height">,
  photo: PhotoSize,
): { x: number; y: number } {
  return {
    x: clamp(((clientX - shown.left) / shown.width) * photo.width, 0, photo.width),
    y: clamp(((clientY - shown.top) / shown.height) * photo.height, 0, photo.height),
  };
}

/** Photo pixels per screen pixel at the current display size, at least 1. */
export function screenStep(shownWidth: number, photo: PhotoSize): number {
  return Math.max(1, Math.round(photo.width / shownWidth));
}

export const ZOOM_STEP = 1.25;
export const ZOOM_MAX = 8;

export function zoomIn(z: number): number {
  return Math.min(ZOOM_MAX, z * ZOOM_STEP);
}

export function zoomOut(z: number): number {
  return Math.max(1, z / ZOOM_STEP);
}

function clamp(v: number, lo: number, hi: number): number {
  return Math.min(Math.max(v, lo), Math.max(lo, hi));
}
