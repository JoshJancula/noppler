import { describe, expect, it } from "vitest";
import {
  columnAt,
  decodeLevels,
  freqLabel,
  freqTicks,
  logHz,
  logPos,
  mediaKind,
  mix,
  parseColor,
  passingKey,
  rangeTicks,
  spectrumAt,
  timeTicks,
} from "../chart-math";

describe("chart math", () => {
  it("decodes Go byte slices sent as base64", () => {
    expect(Array.from(decodeLevels("AAH/"))).toEqual([0, 1, 255]);
    expect(Array.from(decodeLevels([3, 4]))).toEqual([3, 4]);
    expect(decodeLevels(null).length).toBe(0);
  });

  it("maps a log frequency axis both ways", () => {
    expect(logPos(40, 40, 8000)).toBe(0);
    expect(logPos(8000, 40, 8000)).toBeCloseTo(1);
    expect(logHz(logPos(440, 40, 8000), 40, 8000)).toBeCloseTo(440);
  });

  it("parses the colour forms getComputedStyle returns", () => {
    expect(parseColor("rgb(37, 106, 191)")).toEqual([37, 106, 191, 1]);
    expect(parseColor("rgba(1, 2, 3, 0.5)")).toEqual([1, 2, 3, 0.5]);
    expect(parseColor("rgb(1 2 3 / 0.25)")).toEqual([1, 2, 3, 0.25]);
    expect(parseColor("color(srgb 1 0 0.5 / 0.14)")).toEqual([255, 0, 127.5, 0.14]);
    expect(parseColor("#256abf")).toEqual([37, 106, 191, 1]);
  });

  it("mixes colours and clamps the share", () => {
    expect(mix([0, 0, 0, 1], [100, 200, 50, 1], 0.5)).toEqual([50, 100, 25, 1]);
    expect(mix([0, 0, 0, 1], [100, 200, 50, 1], 2)).toEqual([100, 200, 50, 1]);
  });

  it("labels and places ticks inside the range", () => {
    expect(freqTicks(40, 8000)).toEqual([50, 100, 200, 300, 500, 1000, 2000, 3400, 5000, 8000]);
    expect(freqLabel(3400)).toBe("3.4k");
    expect(freqLabel(300)).toBe("300");
    expect(timeTicks(60)).toEqual([0, 10, 20, 30, 40, 50, 60]);
    expect(timeTicks(12)).toEqual([0, 2, 4, 6, 8, 10, 12]);
  });

  it("reads the spectrum at a frequency", () => {
    const db = [0, 10, 20, 30];
    expect(spectrumAt(db, 100, 1600, 100)).toBe(0);
    expect(spectrumAt(db, 100, 1600, 1600)).toBe(30);
  });

  it("reads a spectrogram column on the spectrum's dB scale, between columns", () => {
    // 2 rows x 2 cols over 2 s; column centres at 0.5 s and 1.5 s.
    const levels = Uint8Array.from([0, 255, 255, 255]);
    const g = { Rows: 2, Cols: 2, Seconds: 2, RangeDB: 40, TopDB: 10 };
    expect(columnAt(levels, g, 0.5)).toEqual([-30, 10]);
    expect(columnAt(levels, g, 1.5)).toEqual([10, 10]);
    expect(columnAt(levels, g, 1)![0]).toBeCloseTo(-10);
    expect(columnAt(levels, g, 99)).toEqual([10, 10]);
    expect(columnAt(levels, { ...g, TopDB: undefined }, 1)).toBeNull();
  });

  it("knows the player kind from the file name", () => {
    expect(mediaKind("/a/clip.MOV")).toBe("video");
    expect(mediaKind("C:\\rec\\take.m4a")).toBe("audio");
    expect(mediaKind("/a/photo.jpg")).toBeNull();
    expect(mediaKind("/a/noext")).toBeNull();
  });
});

describe("rangeTicks", () => {
  it("picks round steps inside the range", () => {
    expect(rangeTicks(89, 436)).toEqual([100, 200, 300, 400]);
    expect(rangeTicks(0, 27.6)).toEqual([0, 10, 20]);
    expect(rangeTicks(3, 3)).toEqual([]);
  });
});

describe("passingKey", () => {
  it("names the source only when the guess is likely", () => {
    expect(passingKey({ Kind: "jet", KindLikely: true })).toBe("analyze.player.passing_jet");
    expect(passingKey({ Kind: "road", KindLikely: false })).toBe("analyze.player.passing");
    expect(passingKey({ Kind: "unknown", KindLikely: true })).toBe("analyze.player.passing");
    expect(passingKey({})).toBe("analyze.player.passing");
    expect(passingKey({ Kind: "road", KindLikely: true, Possible: true })).toBe("analyze.player.passing_possible");
    expect(passingKey({ Kind: "aircraft", KindLikely: false })).toBe("analyze.player.passing_aircraft");
  });
});
