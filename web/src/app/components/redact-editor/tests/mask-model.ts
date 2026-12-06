import { describe, expect, it } from "vitest";
import { RedactBox } from "../../../models/bridge";
import {
  Mask,
  boxFromFields,
  boxFromPoints,
  centredBox,
  commit,
  moveBox,
  redo,
  resizeBox,
  screenStep,
  startHistory,
  toPhoto,
  undo,
  zoomIn,
  zoomOut,
} from "../mask-model";

const photo = { width: 4000, height: 3000 };
const solid = (X: number, Y: number, Width: number, Height: number): RedactBox => ({
  X, Y, Width, Height, Style: "box", Opacity: 1, Blur: 0.16, Level: "", FaintBlur: false, Variant: 0,
});

describe("mask geometry", () => {
  it("rounds a drawn box outward so it covers at least what was drawn", () => {
    expect(boxFromPoints(10.7, 20.2, 5.1, 30.01, photo)).toEqual({ X: 5, Y: 20, Width: 6, Height: 11 });
  });

  it("clips a drawn box to the photo and drops an empty one", () => {
    expect(boxFromPoints(-50, -50, 10, 10, photo)).toEqual({ X: 0, Y: 0, Width: 10, Height: 10 });
    expect(boxFromPoints(3990, 2990, 5000, 4000, photo)).toEqual({ X: 3990, Y: 2990, Width: 10, Height: 10 });
    expect(boxFromPoints(5, 5, 5, 9, photo)).toBeNull();
  });

  it("maps a pointer through a letterboxed, zoomed display", () => {
    // Shown at 800x600 with its top-left at (100, 50), as if centred in a wider viewport.
    const shown = { left: 100, top: 50, width: 800, height: 600 };
    expect(toPhoto(100, 50, shown, photo)).toEqual({ x: 0, y: 0 });
    expect(toPhoto(500, 350, shown, photo)).toEqual({ x: 2000, y: 1500 });
    expect(toPhoto(0, 0, shown, photo)).toEqual({ x: 0, y: 0 });
    expect(toPhoto(2000, 2000, shown, photo)).toEqual({ x: 4000, y: 3000 });
    // At 4x zoom the same photo point is four times further from the corner.
    const zoomed = { left: 100, top: 50, width: 3200, height: 2400 };
    expect(toPhoto(1700, 1250, zoomed, photo)).toEqual({ x: 2000, y: 1500 });
  });

  it("moves in whole pixels and keeps boxes inside", () => {
    const b = solid(10, 10, 100, 50);
    expect(moveBox(b, 5.4, -2.6, photo)).toEqual({ ...b, X: 15, Y: 7 });
    expect(moveBox(b, -100, 9000, photo)).toEqual({ ...b, X: 0, Y: 2950 });
  });

  it("resizes from a corner, keeping the opposite corner", () => {
    const b = { ...solid(100, 100, 100, 100), Style: "blur" as const };
    expect(resizeBox(b, "se", 250.5, 260, photo)).toEqual({ ...b, X: 100, Y: 100, Width: 151, Height: 160 });
    expect(resizeBox(b, "nw", 50, 80, photo)).toMatchObject({ X: 50, Y: 80, Width: 150, Height: 120, Style: "blur" });
    // Dragging past the fixed corner flips the box instead of inverting it.
    expect(resizeBox(b, "ne", 20, 300, photo)).toMatchObject({ X: 20, Y: 200, Width: 80, Height: 100 });
  });

  it("turns typed fields into a valid box", () => {
    expect(boxFromFields(10.5, 20, 30.2, 40, photo)).toEqual({ X: 10, Y: 20, Width: 31, Height: 40 });
    expect(boxFromFields(-5, 2999, 0, 99, photo)).toEqual({ X: 0, Y: 2999, Width: 1, Height: 1 });
    expect(boxFromFields(3990, 0, 500, 10, photo)).toEqual({ X: 3990, Y: 0, Width: 10, Height: 10 });
    expect(boxFromFields(Number.NaN, 0, 1, 1, photo)).toBeNull();
  });

  it("places an added box in the middle", () => {
    expect(centredBox(photo)).toEqual({ X: 1700, Y: 1200, Width: 600, Height: 600 });
  });

  it("steps one screen pixel at the current zoom", () => {
    expect(screenStep(800, photo)).toBe(5);
    expect(screenStep(8000, photo)).toBe(1);
  });

  it("zooms by 1.25 between fit and 8x", () => {
    expect(zoomIn(1)).toBe(1.25);
    expect(zoomOut(1)).toBe(1);
    let z = 1;
    for (let i = 0; i < 20; i++) z = zoomIn(z);
    expect(z).toBe(8);
  });
});

describe("mask history", () => {
  const m = (id: number, x: number): Mask => ({ id, box: solid(x, 0, 5, 5) });

  it("undoes and redoes every change and drops redo after a new edit", () => {
    let h = startHistory([m(1, 0)]);
    h = commit(h, [m(1, 10)]);
    h = commit(h, [m(1, 10), m(2, 0)]);
    h = undo(h);
    expect(h.present).toEqual([m(1, 10)]);
    h = undo(h);
    expect(h.present).toEqual([m(1, 0)]);
    expect(undo(h)).toBe(h);
    h = redo(h);
    expect(h.present).toEqual([m(1, 10)]);
    h = commit(h, [m(1, 20)]);
    expect(h.future).toEqual([]);
    expect(redo(h)).toBe(h);
  });

  it("does not record a change that changes nothing", () => {
    const h = startHistory([m(1, 0)]);
    expect(commit(h, [m(1, 0)])).toBe(h);
  });

  it("records style and strength changes", () => {
    const h = startHistory([m(1, 0)]);
    expect(commit(h, [{ id: 1, box: { ...solid(0, 0, 5, 5), Style: "blur" } }]).past).toHaveLength(1);
    expect(commit(h, [{ id: 1, box: { ...solid(0, 0, 5, 5), Opacity: 0.5 } }]).past).toHaveLength(1);
  });
});
