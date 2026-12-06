import { FaceCheck, RedactCheck, RefCheck } from "../../models/bridge";

/** A saved copy's recognition check: running, done, or failed. */
export type CheckState =
  | { readonly status: "loading" }
  | { readonly status: "ready"; readonly check: RedactCheck }
  | { readonly status: "failed" };

/** How a face reads in the list, which sets its emphasis. */
export type FaceVerdict = "uncovered_match" | "match" | "clear";

export function faceVerdict(face: FaceCheck): FaceVerdict {
  if (!face.Match) return "clear";
  return face.Covered ? "match" : "uncovered_match";
}

/** The translation key for what was applied over a face, and whether it has a level. */
export function appliedKey(face: FaceCheck): string {
  if (!face.Covered) return "redact.check.applied.none";
  switch (face.Style) {
    case "blur":
      return "redact.check.applied.blur";
    case "cloak":
      return face.FaintBlur ? "redact.check.applied.cloak_faint" : "redact.check.applied.cloak";
    default:
      return face.Opacity > 0 && face.Opacity < 1
        ? "redact.check.applied.box_opacity"
        : "redact.check.applied.box";
  }
}

/** Within this many percentage points of the threshold a score is shown with a decimal, so 36% reads differently from 36.4%. */
const NEAR_THRESHOLD_POINTS = 2;

/** Fraction digits for showing a similarity as a percentage: one near the threshold, none elsewhere. */
export function percentDigits(similarity: number, threshold: number): 0 | 1 {
  // The epsilon keeps a score exactly two points away on the near side despite float error.
  return Math.abs(similarity - threshold) * 100 <= NEAR_THRESHOLD_POINTS + 1e-9 ? 1 : 0;
}

/** The four ways a face compares with another photo, which pick the one verdict line. */
export type RefVerdict = "stopped" | "linked" | "unclear" | "borderline";

/** Linked before and not after: redaction worked. Linked both times: it did not. Not linked before: the photo cannot tell. */
export function refVerdict(ref: RefCheck): RefVerdict {
  const before = ref.Before.Match;
  const after = ref.After.Found && ref.After.Match;
  if (before) return after ? "linked" : "stopped";
  return after ? "borderline" : "unclear";
}

/** Only these two verdicts say anything about redaction, so only they get match or no-match emphasis. */
export function refEmphasis(verdict: RefVerdict): "good" | "bad" | "none" {
  return verdict === "stopped" ? "good" : verdict === "linked" ? "bad" : "none";
}

/**
 * Splits a translated sentence around the marker that stood in for a
 * highlighted word, so the word can be drawn as a pill inside the sentence
 * whatever order the language puts it in.
 */
export const VERDICT_MARK = "\u0001";

export function splitAtVerdict(text: string): { before: string; after: string } {
  const [before, ...rest] = text.split(VERDICT_MARK);
  return { before, after: rest.join(VERDICT_MARK) };
}
