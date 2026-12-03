import { signal } from "@angular/core";
import { describe, expect, it } from "vitest";
import { AnalyzeCompare, AnalyzeResult, HistoryEntry, ScrubResult } from "../../../models/bridge";
import { LocaleService } from "../../../services/locale.service";
import { ProcessPage, isImagePath, isMediaPath } from "../process.page";

function result(over: Partial<ScrubResult>): ScrubResult {
  return {
    Input: "/a/b/p.heic",
    Output: "",
    Format: "heif",
    HasLocation: false,
    Verified: false,
    ...over,
  };
}

describe("ProcessPage helpers", () => {
  const page = Object.create(ProcessPage.prototype) as ProcessPage;
  const state = { kind: "inspect" as "inspect" | "scrub" };
  Object.defineProperty(page, "successKind", { value: () => state.kind });
  Object.defineProperty(page, "isScrubbed", {
    value: (r: ScrubResult) => !!r.Output && !r.Error,
  });

  it("takes the basename across separators", () => {
    expect(page.basename("/a/b/p.heic")).toBe("p.heic");
    expect(page.basename("C:\\x\\y.mov")).toBe("y.mov");
  });

  it("derives the file extension", () => {
    expect(page.ext("/a/IMG_1.HEIC")).toBe("HEIC");
    expect(page.ext("/a/noext")).toBe("file");
  });

  it("counts items across groups", () => {
    const r = result({
      Groups: [
        {
          Category: "location",
          Items: [{ Label: "GPS", Value: "37.774900 N, 122.419400 W" }],
        },
        {
          Category: "device",
          Items: [
            { Label: "camera make", Value: "X" },
            { Label: "camera model", Value: "" },
          ],
        },
      ],
    });
    expect(page.itemCount(r)).toBe(3);
    expect(page.itemCount(result({}))).toBe(0);
  });

  it("chooses the summary key by mode and content", () => {
    const withItems = result({
      Groups: [{ Category: "time", Items: [{ Label: "capture date", Value: "" }] }],
    });
    expect(page.summaryKey(result({}))).toBe("scrub.nothing");
    state.kind = "inspect";
    expect(page.summaryKey(withItems)).toBe("scrub.found_n");
    expect(
      page.summaryKey(result({ ...withItems, Output: "/a/b/p_clean.heic" })),
    ).toBe("scrub.removed_n");
    state.kind = "scrub";
    expect(page.summaryKey(withItems)).toBe("scrub.removed_n");
  });

  it("classifies media and image paths", () => {
    expect(isMediaPath("/a/clip.mp4")).toBe(true);
    expect(isMediaPath("/a/sound.wav")).toBe(true);
    expect(isMediaPath("/a/photo.jpg")).toBe(false);
    expect(isImagePath("/a/photo.HEIC")).toBe(true);
    expect(isImagePath("/a/clip.mov")).toBe(false);
  });

  it("picks the processed output to analyze from history, else the input", () => {
    const entry = (over: Partial<HistoryEntry>): HistoryEntry => ({
      ID: "1", Input: "/a/clip.mov", Output: "", Action: "doppler", Mode: "", Strategy: "",
      Kind: "video", FinishedAt: "", DurationMs: 0, Items: 0, Location: 0, Device: 0, Time: 0, Other: 0,
      ...over,
    });
    expect(page.historyAnalyzeTarget(entry({ Output: "/a/clip_noppler.mov" }))).toBe("/a/clip_noppler.mov");
    expect(page.historyAnalyzeTarget(entry({}))).toBe("/a/clip.mov");
    expect(page.historyAnalyzeTarget(entry({ Input: "/a/p.heic", Output: "/a/p_clean.heic" }))).toBe("");
  });
});

describe("ProcessPage analysis labels", () => {
  const page = Object.create(ProcessPage.prototype) as ProcessPage;
  const translate = {
    instant: (key: string, p?: Record<string, unknown>) => (p ? `${key} ${JSON.stringify(p)}` : key),
  };
  const locale = Object.create(LocaleService.prototype) as LocaleService;
  Object.defineProperty(locale, "translate", { value: translate });
  Object.defineProperty(locale, "active", { value: signal("en") });
  Object.defineProperty(page, "translate", { value: translate });
  Object.defineProperty(page, "locale", { value: locale });
  const base: AnalyzeResult = {
    Input: "/a/clip.mov", Error: "", Seconds: 30, SampleRate: 48000, Channels: 2,
    Passes: [], Lines: [], MainsHz: 0, MainsExcessDB: 0,
    Below40DB: -120, Low60to250DB: 2.6, AboveSpeechDB: -8.4,
    Stereo: true, StereoIdentical: false, Correlation: 0.881, LevelDiffDB: 0, LagSpreadUS: 2.2,
  };

  it("formats band levels and silence", () => {
    expect(page.bandLabel(base.Below40DB)).toBe("analyze.band.silent");
    expect(page.bandLabel(base.Low60to250DB)).toBe("+3 dB");
    expect(page.bandLabel(base.AboveSpeechDB)).toBe("-8 dB");
  });

  it("describes stereo in plain words", () => {
    expect(page.stereoLabel({ ...base, Stereo: false })).toBe("analyze.stereo.mono");
    expect(page.stereoLabel({ ...base, StereoIdentical: true })).toBe("analyze.stereo.identical");
    expect(page.stereoLabel(base)).toBe("analyze.stereo.differ");
  });

  it("says how much is in a band", () => {
    expect(page.bandWords(-120)).toBe("analyze.amount.none");
    expect(page.bandWords(-50)).toBe("analyze.amount.trace");
    expect(page.bandWords(-28)).toBe("analyze.amount.little");
    expect(page.bandWords(-10)).toBe("analyze.amount.some");
    expect(page.bandWords(3)).toBe("analyze.amount.more");
  });

  it("describes a pass in everyday units", () => {
    const pass = {
      ClosestSec: 15,
      SpeedMS: 45.3,
      DistanceM: 61.3,
      SpeedLoMS: 45,
      SpeedHiMS: 46,
      DistanceLoM: 58,
      DistanceHiM: 63,
      SpeedClear: true,
      DistanceClear: true,
      Harmonics: 9,
      FundamentalHz: 109.9,
      Z: 22,
      DenseComb: false,
    };
    expect(page.passLabel(pass)).toBe(
      'analyze.pass {"speed":"analyze.pass_speed_about {\\"kmh\\":165,\\"mph\\":100}","distance":"analyze.pass_distance_about {\\"m\\":60}","time":"15.0"}',
    );
    expect(page.passDetail(pass)).toContain('analyze.pass_fundamental {"hz":110}');
  });

  it("gives a speed range, or none when the curve cannot pin it down", () => {
    const pass = { ClosestSec: 12.5, SpeedMS: 22, DistanceM: 10, Harmonics: 4, FundamentalHz: 45, Z: 12, DenseComb: false };
    const wide = { ...pass, SpeedLoMS: 14, SpeedHiMS: 22, SpeedClear: true, DistanceClear: false };
    expect(page.passLabel(wide)).toContain("analyze.pass_speed_range");
    expect(page.passLabel(wide)).toContain("analyze.pass_distance_unclear");
    expect(page.passLabel(pass)).toBe('analyze.pass_unclear {"time":"12.5"}');
    expect(page.passLabel({ ...pass, Partial: true, Slow: true })).toBe("analyze.pass_partial");
    expect(page.passLabel({ ...pass, Possible: true, BendSec: 0.29, PitchDrop: 0.25 })).toBe(
      'analyze.pass_sharp {"time":"12.5","drop":25,"secs":"0.3"}',
    );
    const voice = { ...pass, Possible: true, Voice: true, BendSec: 0.29, PitchDrop: 0.25 };
    expect(page.passLabel(voice)).toBe('analyze.pass_voice {"time":"12.5"}');
    expect(page.passGuess(voice)).toBe("analyze.guess_voice");
  });

  it("hedges the vehicle guess", () => {
    const pass = { ClosestSec: 15, SpeedMS: 45, DistanceM: 60, Harmonics: 9, FundamentalHz: 110, Z: 22, DenseComb: false };
    expect(page.passGuess({ ...pass, Kind: "propeller", KindLikely: true })).toBe(
      'analyze.guess_likely {"kind":"analyze.kind.propeller"}',
    );
    expect(page.passGuess({ ...pass, Kind: "road", KindLikely: false })).toBe(
      'analyze.guess_possible {"kind":"analyze.kind.road"}',
    );
    expect(page.passGuess({ ...pass, Kind: "unknown" })).toBe("analyze.guess_unknown");
    expect(page.passGuess(pass)).toBe("analyze.guess_unknown");
  });

  it("names a tone's strength and persistence", () => {
    const strong = { Hz: 295.9, DB: 12.2, Segments: 1, Of: 1 };
    const clear = { Hz: 58.6, DB: 7.7, Segments: 2, Of: 6 };
    expect([page.lineHz(strong), page.lineStrengthKey(strong), page.lineDb(strong), page.lineWhen(strong)]).toEqual(
      ["296", "analyze.tone.strong", 12, "analyze.tone.throughout"],
    );
    expect([page.lineHz(clear), page.lineStrengthKey(clear)]).toEqual(["58.6", "analyze.tone.clear"]);
  });

  it("summarises what matters, warnings first", () => {
    const quiet = { ...base, Stereo: false };
    expect(page.takeaways(quiet)).toEqual([{ text: "analyze.take.none", warn: false }]);
    const busy = {
      ...base,
      Lines: [{ Hz: 296, DB: 12, Segments: 1, Of: 1 }, { Hz: 58.6, DB: 4, Segments: 1, Of: 1 }],
      MainsHz: 60,
    };
    expect(page.takeaways(busy).map((t) => t.text)).toEqual([
      "analyze.take.no_passes",
      'analyze.take.tones.one {"count":"1"}',
      'analyze.take.mains {"hz":60}',
      "analyze.take.stereo",
    ]);
    expect(page.takeaways(busy, true).map((t) => t.text)).toEqual([
      "analyze.take.no_passes",
      'analyze.take.tones_left.one {"count":"1"}',
      'analyze.take.mains {"hz":60}',
      "analyze.take.stereo_left",
    ]);
  });

  it("reports engine noise, counting swells and listing rumbles as possible", () => {
    const swell = { FromSec: 3, ToSec: 5.46, PeakSec: 4.2, RiseDB: 14.4, Slow: false };
    const rumble = { FromSec: 38.06, ToSec: 49.5, PeakSec: 43.3, RiseDB: 12.3, Slow: true };
    const a = { ...base, Stereo: false, Noise: [swell, rumble] };
    expect(page.noiseCounts(a)).toEqual({ swells: 1, rumbles: 1, distant: 0 });
    expect(page.noiseCounts(base)).toEqual({ swells: 0, rumbles: 0, distant: 0 });
    expect(page.noiseLabel(swell)).toBe('analyze.noise_swell {"from":"3.0","to":"5.5","peak":"4.2","db":14,"secs":2}');
    expect(page.noiseLabel(rumble)).toBe('analyze.noise_rumble {"from":"38.1","to":"49.5","peak":"43.3","db":12,"secs":11}');
    expect(page.noiseGuess(rumble)).toBe("analyze.guess_rumble");
    expect(page.takeaways(a).map((t) => t.text)).toEqual([
      'analyze.take.noise.one {"count":"1"}',
      'analyze.take.rumble.one {"count":"1"}',
    ]);
    expect(page.takeaways({ ...a, Noise: [rumble] }).map((t) => t.text)).toEqual([
      "analyze.take.no_passes",
      'analyze.take.rumble.one {"count":"1"}',
    ]);
    const far = { ...rumble, Distant: true };
    expect(page.noiseLabel(far)).toBe('analyze.noise_rumble_distant {"from":"38.1","to":"49.5","peak":"43.3","db":12,"secs":11}');
    expect(page.noiseGuess(far)).toBe("analyze.guess_rumble_distant");
    expect(page.takeaways({ ...a, Noise: [far, rumble] }).map((t) => t.text)).toEqual([
      "analyze.take.no_passes",
      'analyze.take.rumble_distant.one {"count":"1"}',
      'analyze.take.rumble.one {"count":"1"}',
    ]);
    const whole = { FromSec: 0, ToSec: 99.7, PeakSec: 49.85, RiseDB: 0, Slow: true, Distant: true, Whole: true };
    expect(page.noiseLabel(whole)).toBe('analyze.noise_whole_distant {"from":"0.0","to":"99.7","peak":"49.9","db":0,"secs":100}');
    expect(page.noiseGuess(whole)).toBe("analyze.guess_rumble_distant");
    expect(page.noiseCounts({ ...a, Noise: [whole] })).toEqual({ swells: 0, rumbles: 1, distant: 1 });
  });

  it("lists what the sound classifier hears as an aircraft as possible", () => {
    const plane = { FromSec: 32.4, ToSec: 36.96, PeakSec: 34.5, Score: 0.512, Traffic: false };
    const mixed = { ...plane, Traffic: true };
    expect(page.aircraftLabel(plane)).toBe('analyze.aircraft_label {"from":"32.4","to":"37.0","peak":"34.5","pct":51}');
    expect(page.aircraftLabel(mixed)).toBe('analyze.aircraft_label_traffic {"from":"32.4","to":"37.0","peak":"34.5","pct":51}');
    expect(page.aircraftGuess(plane)).toBe("analyze.guess_aircraft");
    expect(page.aircraftGuess(mixed)).toBe("analyze.guess_aircraft_traffic");
    expect(page.takeaways({ ...base, Stereo: false, Aircraft: [plane, mixed] }).map((t) => t.text)).toEqual([
      "analyze.take.no_passes",
      'analyze.take.aircraft.other {"count":"2"}',
    ]);
  });

  it("lists possible passes without counting them as vehicles", () => {
    const pass = { ClosestSec: 12.5, SpeedMS: 49, DistanceM: 5, Harmonics: 4, FundamentalHz: 357, Z: 14, DenseComb: false };
    const a = { ...base, Stereo: false, Passes: [{ ...pass, Possible: true }, { ...pass, ClosestSec: 3 }] };
    expect(page.passCounts(a)).toEqual({ confirmed: 1, possible: 1 });
    expect(page.passGuess(a.Passes[0])).toBe("analyze.guess_unconfirmed");
    expect(page.takeaways(a).map((t) => t.text)).toEqual([
      'analyze.take.passes.one {"count":"1"}',
      'analyze.take.possible.one {"count":"1"}',
    ]);
    const onlyPossible = { ...a, Passes: [a.Passes[0]] };
    expect(page.takeaways(onlyPossible).map((t) => t.text)).toEqual([
      "analyze.take.no_passes",
      'analyze.take.possible.one {"count":"1"}',
    ]);
  });
});

describe("ProcessPage before and after", () => {
  const page = Object.create(ProcessPage.prototype) as ProcessPage;
  const cue = (input: string): AnalyzeResult => ({
    Input: input, Error: "", Seconds: 9, SampleRate: 48000, Channels: 1,
    Passes: [], Lines: [], MainsHz: 0, MainsExcessDB: 0,
    Below40DB: -120, Low60to250DB: -120, AboveSpeechDB: -120,
    Stereo: false, StereoIdentical: false, Correlation: 0, LevelDiffDB: 0, LagSpreadUS: 0,
  });
  const pair: AnalyzeCompare = {
    Input: "/a/clip.mov", Output: "/a/clip_noppler.mov", Before: cue("/a/clip.mov"), After: cue("/a/clip_noppler.mov"),
  };
  Object.defineProperty(page, "comparisons", { value: signal([pair]) });
  Object.defineProperty(page, "compareSide", { value: signal(new Map()) });

  it("finds a file's comparison by its original path", () => {
    expect(page.comparisonFor("/a/clip.mov")).toBe(pair);
    expect(page.comparisonFor("/a/other.mov")).toBeUndefined();
  });

  it("shows the processed side first and remembers the chosen side per file", () => {
    expect(page.side("/a/clip.mov")).toBe("after");
    page.setSide("/a/clip.mov", "before");
    expect(page.side("/a/clip.mov")).toBe("before");
    page.setSide("/a/clip.mov", "sideways");
    expect(page.side("/a/clip.mov")).toBe("before");
    expect(page.side("/a/other.mov")).toBe("after");
  });
});
