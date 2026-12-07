import { VideoTrack } from "../../../models/bridge";
import {
  addTrack,
  boxAt,
  deleteTrack,
  frameAt,
  initialTracks,
  interpolate,
  people,
  separate,
  setKey,
  setRange,
  timeOf,
  update,
  updatePerson,
} from "../video-model";

/** A found face from frame start, moving right 10 px a frame. */
function found(start: number, frames: number, review = false, likely = true, person = 0): VideoTrack {
  const boxes: number[] = [];
  for (let i = 0; i < frames; i++) {
    boxes.push(100 + 10 * i, 50, 40, 40);
  }
  return { Start: start, Boxes: boxes, Sources: Array(frames).fill(0), Detections: frames, Review: review, Likely: likely, Person: person };
}

describe("video review model", () => {
  const src = [found(10, 5), found(0, 2, true, true, 1)];

  it("starts with one track per found face in the chosen style", () => {
    const ts = initialTracks(src, "blur");
    expect(ts.map((t) => [t.id, t.start, t.end, t.style, t.review])).toEqual([
      [1, 10, 14, "blur", false],
      [2, 0, 1, "blur", true],
    ]);
  });

  it("lists one row per person, with Style and Remove for all of them and Separate for one part", () => {
    const list = initialTracks([found(30, 5, false, true, 0), found(0, 5, true, true, 0), found(10, 5, false, true, 1)], "box");
    const rows = people(list);
    expect(rows.map((p) => [p.n, p.tracks.map((t) => t.start), p.review])).toEqual([
      [1, [0, 30], true],
      [2, [10], false],
    ]);
    const off = updatePerson(list, 0, { removed: true, style: "blur" });
    expect(people(off).map((p) => [p.removed, p.review, p.tracks.map((t) => t.style)])).toEqual([
      [true, false, ["blur", "blur"]],
      [false, false, ["box"]],
    ]);
    const split = separate(list, list.find((t) => t.start === 30)!.id);
    expect(people(split).map((p) => p.tracks.map((t) => t.start))).toEqual([[0], [10], [30]]);
  });

  it("keeps each possible face a person of its own, and gives added faces a new one", () => {
    const list = initialTracks([found(0, 3, false, false, 0), found(5, 3, false, false, 0), found(9, 3)], "box");
    expect(people(list).map((p) => [p.tracks.length, p.possible])).toEqual([
      [1, false],
      [1, true],
      [1, true],
    ]);
    const added = addTrack(list, 2, { x: 0, y: 0, w: 10, h: 10 }, 100, 30, "box");
    expect(people(added)).toHaveLength(4);
  });

  it("lists possible faces last, turned off", () => {
    const ts = initialTracks([found(0, 3, true, false), found(5, 3)], "box");
    expect(ts.map((t) => [t.id, t.source, t.removed, !!t.possible])).toEqual([
      [1, 1, false, false],
      [2, 0, true, true],
    ]);
    expect(boxAt(ts[1], 1, [found(0, 3, true, false)])).toBeNull();
    expect(boxAt({ ...ts[1], source: 0 }, 1, [found(0, 3, true, false)], true)).toEqual({ x: 110, y: 50, w: 40, h: 40 });
  });

  it("gives each frame its tracked box and nothing outside the track", () => {
    const [t] = initialTracks(src, "box");
    expect(boxAt(t, 12, src)).toEqual({ x: 120, y: 50, w: 40, h: 40 });
    expect(boxAt(t, 9, src)).toBeNull();
    expect(boxAt(t, 15, src)).toBeNull();
    expect(boxAt({ ...t, removed: true }, 12, src)).toBeNull();
  });

  it("holds the nearest box when a found face is extended", () => {
    let ts = initialTracks(src, "box");
    ts = setRange(ts, 1, "start", 4);
    ts = setRange(ts, 1, "end", 30);
    expect(boxAt(ts[0], 4, src)).toEqual({ x: 100, y: 50, w: 40, h: 40 });
    expect(boxAt(ts[0], 30, src)).toEqual({ x: 140, y: 50, w: 40, h: 40 });
  });

  it("never lets a range end before it starts", () => {
    let ts = initialTracks(src, "box");
    ts = setRange(ts, 1, "end", 2);
    expect([ts[0].start, ts[0].end]).toEqual([10, 10]);
    ts = setRange(ts, 1, "start", 50);
    expect([ts[0].start, ts[0].end]).toEqual([10, 10]);
  });

  it("adds a face covering two seconds, clipped to the video", () => {
    const ts = addTrack(initialTracks(src, "box"), 100, { x: 1, y: 2, w: 30, h: 30 }, 120, 30, "blur");
    const t = ts[2];
    expect([t.id, t.kind, t.start, t.end, t.style]).toEqual([3, "added", 100, 119, "blur"]);
    expect(addTrack([], 0, { x: 0, y: 0, w: 9, h: 9 }, 1000, 30, "box")[0].end).toBe(59);
  });

  it("fills in an added face between the boxes the user placed", () => {
    let ts = addTrack([], 0, { x: 0, y: 0, w: 20, h: 20 }, 300, 30, "box");
    ts = setKey(ts, 1, 10, { x: 100, y: 50, w: 40, h: 20 });
    const t = ts[0];
    expect(boxAt(t, 5, [])).toEqual({ x: 50, y: 25, w: 30, h: 20 });
    expect(boxAt(t, 20, [])).toEqual({ x: 100, y: 50, w: 40, h: 20 });
    // Placing a box past the end extends the face to it.
    ts = setKey(ts, 1, 200, { x: 0, y: 0, w: 20, h: 20 });
    expect(ts[0].end).toBe(200);
    // Placing again on the same frame replaces that box.
    ts = setKey(ts, 1, 10, { x: 0, y: 0, w: 20, h: 20 });
    expect(ts[0].keys?.length).toBe(3);
  });

  it("only places boxes on added faces", () => {
    const ts = initialTracks(src, "box");
    expect(setKey(ts, 1, 12, { x: 0, y: 0, w: 9, h: 9 })).toEqual(ts);
  });

  it("removes, restores, restyles and deletes", () => {
    let ts = initialTracks(src, "box");
    ts = update(ts, 2, { removed: true, style: "blur" });
    expect([ts[1].removed, ts[1].style]).toEqual([true, "blur"]);
    ts = update(ts, 2, { removed: false });
    expect(ts[1].removed).toBe(false);
    expect(deleteTrack(ts, 1).map((t) => t.id)).toEqual([2]);
  });

  it("interpolates nothing from no keys", () => {
    expect(interpolate([], 3)).toBeNull();
  });

  it("maps playback time to frames and back", () => {
    const fps = 30000 / 1001;
    for (const f of [0, 1, 29, 30, 1799]) {
      expect(frameAt(timeOf(f, fps), fps, 1800)).toBe(f);
      expect(frameAt(f / fps, fps, 1800)).toBe(f);
    }
    expect(frameAt(1e6, fps, 1800)).toBe(1799);
    expect(frameAt(-1, fps, 1800)).toBe(0);
  });
});
