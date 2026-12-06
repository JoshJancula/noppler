import { describe, expect, it } from "vitest";
import { FaceCheck } from "../../../models/bridge";
import { appliedKey, faceVerdict } from "../check-model";

const face = (over: Partial<FaceCheck> = {}): FaceCheck => ({
  X: 100, Y: 50, Width: 200, Height: 100,
  Thumbnail: "", Found: true, Similarity: 0.5, Match: true,
  Covered: true, Style: "box", Opacity: 1, Blur: 0.1, Level: "", FaintBlur: false,
  ...over,
});

describe("check-model", () => {
  it("flags a matching face nobody covered most strongly", () => {
    expect(faceVerdict(face({ Covered: false, Style: "" }))).toBe("uncovered_match");
    expect(faceVerdict(face())).toBe("match");
    expect(faceVerdict(face({ Match: false }))).toBe("clear");
  });

  it("names what was applied", () => {
    expect(appliedKey(face({ Covered: false, Style: "" }))).toBe("redact.check.applied.none");
    expect(appliedKey(face())).toBe("redact.check.applied.box");
    expect(appliedKey(face({ Opacity: 0.6 }))).toBe("redact.check.applied.box_opacity");
    expect(appliedKey(face({ Style: "blur" }))).toBe("redact.check.applied.blur");
    expect(appliedKey(face({ Style: "cloak", Level: "light" }))).toBe("redact.check.applied.cloak");
    expect(appliedKey(face({ Style: "cloak", Level: "light", FaintBlur: true }))).toBe("redact.check.applied.cloak_faint");
  });
});
