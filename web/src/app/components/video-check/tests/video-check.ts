import { describe, expect, it } from "vitest";
import { VideoCheck } from "../../../models/bridge";
import { personChecks } from "../video-check.component";

describe("video check", () => {
  it("adds up each person's parts and keeps their first thumbnail", () => {
    const check: VideoCheck = {
      Cancelled: false,
      Faces: [
        { Frames: 5, Found: 0, Matches: 0, Similarity: 0, Thumbnail: "a" },
        { Frames: 3, Found: 2, Matches: 1, Similarity: 0.4, Thumbnail: "b" },
        { Frames: 4, Found: 1, Matches: 0, Similarity: 0.2 },
      ],
      Visible: [],
      Samples: 5,
      Detector: "YuNet",
      Recognizer: "SFace",
      Threshold: 0.364,
    };
    const rows = personChecks(
      [
        { n: 2, style: "blur", added: false },
        { n: 2, style: "blur", added: false },
        { n: 1, style: "box", added: true },
      ],
      check,
    );
    expect(rows).toEqual([
      { n: 1, style: "box", added: true, frames: 4, found: 1, matches: 0, similarity: 0.2, thumbnail: undefined },
      { n: 2, style: "blur", added: false, frames: 8, found: 2, matches: 1, similarity: 0.4, thumbnail: "a" },
    ]);
  });
});
