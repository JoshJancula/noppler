import { TestBed } from "@angular/core/testing";
import { TranslateService, provideTranslateService } from "@ngx-translate/core";
import { provideIonicAngular } from "@ionic/angular";
import { describe, expect, it, vi } from "vitest";
import { FaceCheck, RedactCheck, RefCheck } from "../../../models/bridge";
import { ApiService } from "../../../services/api.service";
import { FeedbackService } from "../../../services/feedback.service";
import { CheckState } from "../check-model";
import { RedactCheckComponent } from "../redact-check.component";

const face = (over: Partial<FaceCheck>): FaceCheck => ({
  X: 10, Y: 10, Width: 20, Height: 20, Thumbnail: "",
  Found: true, Similarity: 0.7, Match: true,
  Covered: false, Style: "", Opacity: 0, Blur: 0, Level: "", FaintBlur: false,
  ...over,
});

const check = (Faces: FaceCheck[]): RedactCheck => ({
  Cancelled: false, PhotoWidth: 100, PhotoHeight: 100, Faces, Detector: "YuNet", Recognizer: "SFace", Threshold: 0.364,
});

const backend = { CompareRedactionReference: vi.fn() };
// The component is given what to call, so saved copies and unsaved edits share it.
const compare = (i: number) => backend.CompareRedactionReference("/a/one_redacted.jpg", i);
const feedback = { error: vi.fn().mockResolvedValue(undefined) };

function render(state: CheckState) {
  TestBed.configureTestingModule({
    providers: [
      provideIonicAngular({ mode: "ios" }),
      provideTranslateService({ fallbackLang: "en", lang: "en" }),
      { provide: ApiService, useValue: { backend } },
      { provide: FeedbackService, useValue: feedback },
    ],
  });
  TestBed.inject(TranslateService).setTranslation("en", {
    "redact.check.line_found": "This photo: {{percent}} match – the test model {{verdict}} this face",
    "redact.check.ref_row_same": "{{percent}} match – recognised as the same person",
    "redact.check.ref_row_different": "{{percent}} match – not recognised as the same person",
    "redact.check.v_recognises": "recognises",
    "redact.check.v_not_recognises": "no longer recognises",
    "redact.check.footnote": "{{detector}} finds, {{recognizer}} matches at {{threshold}}.",
    "redact.check.face_head": "Face {{n}} · {{applied}}",
    "redact.check.applied.cloak": "Cloak, {{level}}",
    "redact.check.applied.none": "Not redacted",
  });
  const fixture = TestBed.createComponent(RedactCheckComponent);
  fixture.componentRef.setInput("state", state);
  fixture.componentRef.setInput("compare", compare);
  fixture.detectChanges();
  return fixture.nativeElement as HTMLElement;
}

describe("RedactCheckComponent", () => {
  it("shows the loading line inside the reserved section", () => {
    const el = render({ status: "loading" });
    expect(el.querySelector(".rc")?.getAttribute("aria-busy")).toBe("true");
    expect(el.querySelector('[role="status"]')).not.toBeNull();
    expect(el.querySelector(".rc-list")).toBeNull();
  });

  it("writes one sentence per face with the verdict inline, and flags an uncovered face the model recognises", () => {
    const el = render({
      status: "ready",
      check: check([
        face({ Covered: true, Style: "cloak", Level: "standard", Match: false, Similarity: 0.034 }),
        face({ Covered: false, Match: true, Similarity: 0.88 }),
        face({ Covered: true, Style: "box", Opacity: 1, Found: false, Similarity: 0, Match: false }),
      ]),
    });
    const rows = el.querySelectorAll(".rc-row");
    expect(rows).toHaveLength(3);
    expect(rows[0].getAttribute("data-verdict")).toBe("clear");
    expect(rows[1].getAttribute("data-verdict")).toBe("uncovered_match");
    expect(rows[1].querySelector(".rc-warn")).not.toBeNull();
    expect(rows[0].querySelector(".rc-head")!.textContent).toContain("Face 1 · Cloak, redact.level.standard");
    // The verdict is a pill inside the sentence, not a line of its own.
    const line = rows[0].querySelector(".rc-line")!;
    expect(line.textContent!.trim()).toBe("This photo: 3% match – the test model no longer recognises this face");
    expect(line.querySelector(".rc-result")!.textContent).toBe("no longer recognises");
    expect(line.querySelector(".rc-result")!.classList).not.toContain("is-match");
    expect(rows[1].querySelector(".rc-result")!.classList).toContain("is-match");
    expect(rows[2].querySelector(".rc-result")).toBeNull();
    expect(rows[2].querySelector(".rc-line")!.textContent).toContain("redact.check.line_not_found");
  });

  it("shows a decimal only within two points of the threshold", () => {
    const el = render({
      status: "ready",
      check: check([
        face({ Similarity: 0.35 }),
        face({ Similarity: 0.384 }),
        face({ Similarity: 0.39 }),
        face({ Similarity: 0.5 }),
      ]),
    });
    const lines = [...el.querySelectorAll(".rc-line")].map((l) => /: ([\d.]+%) match/.exec(l.textContent!)![1]);
    expect(lines).toEqual(["35.0%", "38.4%", "39%", "50%"]);
  });

  it("names the models and the threshold once, in a single footnote, with the cloak sentence only for a cloak", () => {
    const plain = render({ status: "ready", check: check([face({})]) });
    expect(plain.textContent).toContain("YuNet finds, SFace matches at 36.4%.");
    expect(plain.querySelectorAll(".rc-note")).toHaveLength(1);
    expect(plain.querySelector(".rc-note")!.textContent).not.toContain("redact.check.cloak_note");
    TestBed.resetTestingModule();
    const cloaked = render({ status: "ready", check: check([face({ Covered: true, Style: "cloak", Level: "light" })]) });
    expect(cloaked.querySelectorAll(".rc-note")).toHaveLength(1);
    expect(cloaked.querySelector(".rc-note")!.textContent).toContain("redact.check.cloak_note");
  });

  it("shows each face's thumbnail from the check, and none when it could not be made", () => {
    const el = render({ status: "ready", check: check([face({ Thumbnail: "VEhVTUI=" }), face({})]) });
    const thumbs = el.querySelectorAll<HTMLImageElement>(".rc-thumb");
    expect(thumbs).toHaveLength(1);
    expect(thumbs[0].getAttribute("src")).toBe("data:image/jpeg;base64,VEhVTUI=");
  });

  it("marks an old check as out of date without hiding its numbers", () => {
    TestBed.configureTestingModule({
      providers: [
        provideIonicAngular({ mode: "ios" }),
        provideTranslateService({ fallbackLang: "en", lang: "en" }),
        { provide: ApiService, useValue: { backend } },
        { provide: FeedbackService, useValue: feedback },
      ],
    });
    const fixture = TestBed.createComponent(RedactCheckComponent);
    fixture.componentRef.setInput("state", { status: "ready", check: check([face({})]) });
    fixture.componentRef.setInput("compare", compare);
    fixture.componentRef.setInput("stale", true);
    fixture.detectChanges();
    const el = fixture.nativeElement as HTMLElement;
    expect(el.querySelector(".rc")!.classList).toContain("is-stale");
    expect(el.querySelector(".rc-stale")!.textContent).toContain("redact.check.stale");
    expect(el.querySelectorAll(".rc-row")).toHaveLength(1);
  });

  it("says so when the original has no faces", () => {
    const el = render({ status: "ready", check: check([]) });
    expect(el.querySelector(".rc-list")).toBeNull();
    expect(el.querySelectorAll(".rc-note").length).toBe(1);
  });
});

const ref = (over: Partial<RefCheck>): RefCheck => ({
  Cancelled: false,
  RefFound: true,
  Before: { Found: true, Similarity: 0.62, Match: true },
  After: { Found: true, Similarity: 0.1, Match: false },
  ...over,
});

describe("RedactCheckComponent reference comparison", () => {
  async function compare(result: RefCheck) {
    backend.CompareRedactionReference.mockReset().mockResolvedValue(result);
    const el = render({ status: "ready", check: check([face({}), face({})]) });
    el.querySelectorAll<HTMLElement>(".rc-compare")[1].click();
    await vi.waitFor(() => expect(backend.CompareRedactionReference).toHaveBeenCalledWith("/a/one_redacted.jpg", 1));
    return el;
  }

  const verdicts = async (before: boolean, after: boolean) =>
    compare(
      ref({
        Before: { Found: true, Similarity: before ? 0.62 : 0.19, Match: before },
        After: { Found: true, Similarity: after ? 0.42 + (after && !before ? 0.1 : 0) : 0.03, Match: after },
      }),
    );
  const verdictOf = (el: HTMLElement) => el.querySelector(".rc-ref-verdict")!;

  it("shows original and redacted scores as percentages under one title, then one verdict", async () => {
    const el = await verdicts(true, false);
    await vi.waitFor(() => expect(el.querySelectorAll(".rc-ref-result")).toHaveLength(1));
    const rows = el.querySelectorAll(".rc-row");
    expect(rows[0].querySelector(".rc-ref-result")).toBeNull();
    const result = rows[1].querySelector(".rc-ref-result")!;
    expect(result.querySelector(".rc-ref-title")!.textContent).toContain("redact.check.ref_title");
    const dd = [...result.querySelectorAll("dd")].map((d) => d.textContent!.replace(/\s+/g, " ").trim());
    // The score and its words are one phrase, so a highlight can never cover only part of it.
    expect(dd[0]).toBe("62% match – recognised as the same person");
    expect(dd[1]).toBe("3% match – not recognised as the same person");
    expect(result.querySelectorAll("dd strong, dd span")).toHaveLength(0);
    expect(result.querySelector(".rc-note")!.textContent).toContain("redact.check.ref_privacy");
    expect(el.querySelectorAll(".rc-ref-verdict")).toHaveLength(1);
  });

  it.each([
    [true, false, "stopped", "rc-ref-good"],
    [true, true, "linked", "rc-ref-bad"],
    [false, false, "unclear", ""],
    [false, true, "borderline", ""],
  ])("picks the verdict when before=%s and after=%s (%s)", async (before, after, verdict, emphasis) => {
    const el = await verdicts(before, after);
    await vi.waitFor(() => expect(verdictOf(el)).not.toBeNull());
    expect(verdictOf(el).getAttribute("data-verdict")).toBe(verdict);
    expect(verdictOf(el).textContent).toContain(`redact.check.ref_v_${verdict}`);
    // Only the first two say something about redaction, so only they are emphasised, and never with "still".
    const emphasised = el.querySelectorAll(".rc-ref-good, .rc-ref-bad");
    if (emphasis) {
      expect(verdictOf(el).classList).toContain(emphasis);
    } else {
      expect(emphasised).toHaveLength(0);
    }
  });

  it("shows the percentage with a decimal for a reference score near the threshold", async () => {
    const el = await compare(ref({ After: { Found: true, Similarity: 0.375, Match: true } }));
    await vi.waitFor(() => expect(el.querySelector(".rc-ref-scores")).not.toBeNull());
    await vi.waitFor(() => expect(el.querySelectorAll(".rc-ref-scores dd")).toHaveLength(2));
    expect(el.querySelectorAll(".rc-ref-scores dd")[1].textContent).toContain("37.5% match");
  });

  it("says when the face was not found in the copy or the other photo", async () => {
    let el = await compare(ref({ After: { Found: false, Similarity: 0, Match: false } }));
    await vi.waitFor(() => expect(el.textContent).toContain("redact.check.ref_after_notfound"));
    expect(verdictOf(el).getAttribute("data-verdict")).toBe("stopped");
    TestBed.resetTestingModule();
    el = await compare(ref({ RefFound: false }));
    await vi.waitFor(() => expect(el.textContent).toContain("redact.check.ref_none"));
  });

  it("shows nothing when the dialog is dismissed and reports a failure in the error modal", async () => {
    let el = await compare(ref({ Cancelled: true }));
    await vi.waitFor(() => expect(el.querySelector(".rc-ref-status")).toBeNull());
    expect(el.querySelector(".rc-ref-result")).toBeNull();
    TestBed.resetTestingModule();
    backend.CompareRedactionReference.mockReset().mockRejectedValue(new Error("unreadable"));
    el = render({ status: "ready", check: check([face({})]) });
    el.querySelector<HTMLElement>(".rc-compare")!.click();
    await vi.waitFor(() => expect(feedback.error).toHaveBeenCalled());
    expect(feedback.error.mock.calls[0][1]).toMatchObject({ operation: "CompareRedaction" });
  });
});
