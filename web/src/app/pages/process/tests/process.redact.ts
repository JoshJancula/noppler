import { TestBed } from "@angular/core/testing";
import { provideIonicAngular } from "@ionic/angular";
import { provideTranslateService } from "@ngx-translate/core";
import { describe, expect, it, vi } from "vitest";
import { FileItem, RedactCheck, RedactSaved, Redaction, VideoRedaction } from "../../../models/bridge";
import { ApiService } from "../../../services/api.service";
import { FeedbackService } from "../../../services/feedback.service";
import { ProcessPage, isRedactablePath } from "../process.page";

// The map's own tests cover MapLibre; here it only has to load quietly.
vi.mock("maplibre-gl", () => ({
  Map: class {
    on() { return this; }
    once() { return this; }
    addControl() {}
    touchZoomRotate = { disableRotation() {} };
    loaded() { return false; }
    jumpTo() {}
    setStyle() {}
    remove() {}
  },
  NavigationControl: class {},
  Marker: class { setLngLat() { return this; } addTo() { return this; } },
  setWorkerUrl() {},
}));

function photo(i: number): Redaction {
  return {
    SessionID: `s${i}`,
    Name: `p${i}.png`,
    Width: 40,
    Height: 30,
    Preview: "ORIG",
    PreviewWidth: 40,
    PreviewHeight: 30,
    Masks: [],
    Detection: "none",
    OutputFormat: "png",
    BlurWarnBelow: 0.16,
    OpacityWarnBelow: 1,
    Levels: [{ ID: "standard", EstimateSeconds: 20 }],
    FaintBlur: 0.00625,
    SharingEdge: 1080,
  };
}

function video(): VideoRedaction {
  return {
    Cancelled: false,
    SessionID: "v1",
    Name: "clip.mov",
    Width: 1920,
    Height: 1080,
    Frames: 90,
    FrameRate: 30,
    DurationSec: 3,
    PreviewURL: "/media/tok/preview.mp4",
    PreviewWidth: 1280,
    PreviewHeight: 720,
    Tracks: [
      { Start: 0, Boxes: Array(90).fill([100, 100, 200, 200]).flat(), Sources: Array(90).fill(0), Detections: 90, Review: false, Likely: true, Person: 0 },
      { Start: 40, Boxes: [10, 10, 30, 30], Sources: [0], Detections: 1, Review: true, Likely: false, Person: 1 },
    ],
  };
}

const saved = (Path: string): RedactSaved => ({ Path, Cancelled: false, Preview: "AAAA", PreviewWidth: 40, PreviewHeight: 30 });

const checkResult = (): RedactCheck => ({
  Cancelled: false,
  PhotoWidth: 40,
  PhotoHeight: 30,
  Faces: [
    { X: 4, Y: 3, Width: 12, Height: 9, Thumbnail: "VEhVTUIx", Found: true, Similarity: 0.12, Match: false, Covered: true, Style: "box", Opacity: 1, Blur: 0.1, Level: "", FaintBlur: false },
    { X: 24, Y: 12, Width: 8, Height: 6, Thumbnail: "", Found: true, Similarity: 0.8, Match: true, Covered: false, Style: "", Opacity: 0, Blur: 0, Level: "", FaintBlur: false },
  ],
  Detector: "YuNet",
  Recognizer: "SFace",
  Threshold: 0.364,
});

async function setup(files: string[]) {
  const picked: FileItem[] = files.map((Input) => ({ Input, Output: "" }));
  const backend = {
    ListHistory: vi.fn().mockResolvedValue([]),
    SelectFiles: vi.fn().mockResolvedValue(picked),
    OpenRedaction: vi.fn(async (i: number) => photo(i)),
    CloseRedaction: vi.fn().mockResolvedValue(undefined),
    RevealPath: vi.fn().mockResolvedValue(undefined),
    ExportRedaction: vi.fn().mockResolvedValue(saved("/a/one_redacted.jpg")),
    CheckRedactionSaved: vi.fn(async () => checkResult()),
    OpenVideoRedaction: vi.fn(async () => video()),
    CloseVideoRedaction: vi.fn().mockResolvedValue(undefined),
    SaveVideoRedaction: vi.fn().mockResolvedValue({ Path: "/a/clip_redacted.mp4", Cancelled: false, PreviewURL: "/media/t2/clip_redacted.mp4" }),
    Cancel: vi.fn().mockResolvedValue(undefined),
    ReuseInput: vi.fn().mockResolvedValue(undefined),
    Run: vi.fn().mockResolvedValue({
      Output: "", DidDoppler: false, DidScrub: false, InspectOnly: true,
      ScrubResults: [{
        Input: "/a/one.jpg", Output: "", Format: "jpeg", HasLocation: true, Verified: false,
        Groups: [{ Category: "location", Items: [
          { Label: "GPS", Value: "48.858400 N, 2.294500 E", Lat: 48.8584, Lon: 2.2945, Place: { Name: "Paris", Region: "Île-de-France", Country: "France", Km: 4.3, Within: true } },
          { Label: "location", Value: "33.856800 S, 151.215300 E", Place: { Name: "Sydney", Region: "", Country: "Australia", Km: 3.24, Within: false } },
          { Label: "XMP city", Value: "Paris" },
        ] }],
      }],
    }),
    CheckVideoSaved: vi.fn().mockResolvedValue({
      Cancelled: false,
      Faces: [{ Frames: 5, Found: 2, Matches: 1, Similarity: 0.4 }],
      Visible: [
        { Start: 30, End: 59, Frame: 45, X: 1, Y: 1, Width: 20, Height: 20, Likely: true },
        { Start: 70, End: 72, Frame: 71, X: 1, Y: 1, Width: 20, Height: 20, Likely: false },
      ],
      Samples: 5,
      Detector: "YuNet",
      Recognizer: "SFace",
      Threshold: 0.364,
    }),
  };
  const feedback = { error: vi.fn().mockResolvedValue(undefined), confirm: vi.fn().mockResolvedValue(true), success: vi.fn() };
  TestBed.configureTestingModule({
    imports: [ProcessPage],
    providers: [
      provideIonicAngular({ mode: "ios" }),
      provideTranslateService({ fallbackLang: "en", lang: "en" }),
      { provide: ApiService, useValue: { backend } },
      { provide: FeedbackService, useValue: feedback },
    ],
  });
  const fixture = TestBed.createComponent(ProcessPage);
  const page = fixture.componentInstance;
  await fixture.whenStable();
  const el = fixture.nativeElement as HTMLElement;
  document.body.appendChild(el);
  await page.chooseFiles();
  await fixture.whenStable();
  const option = (id: string) => el.querySelector<HTMLButtonElement>(`.mode-option[data-action="${id}"]`)!;
  return { fixture, page, el, backend, feedback, option, settle: () => fixture.whenStable() };
}

describe("ProcessPage redaction", () => {
  it("knows which photos the editor opens", () => {
    expect(isRedactablePath("/a/IMG_1.HEIC")).toBe(true);
    expect(isRedactablePath("/a/b.jpeg")).toBe(true);
    expect(isRedactablePath("/a/b.webp")).toBe(false);
    expect(isRedactablePath("/a/clip.mov")).toBe(false);
  });

  it("is an action that stands alone, offered only when every file is a supported photo", async () => {
    const t = await setup(["/a/one.jpg", "/a/two.heic"]);
    expect(t.option("redact").disabled).toBe(false);
    t.option("redact").click();
    await t.settle();
    expect(t.page.redact()).toBe(true);
    expect(t.page.scrub() || t.page.inspect() || t.page.doppler() || t.page.analyze()).toBe(false);
    expect(t.page.runLabelKey()).toBe("process.run.redact");
    t.option("scrub").click();
    await t.settle();
    expect(t.page.redact()).toBe(false);
    t.el.remove();

    TestBed.resetTestingModule();
    const mixed = await setup(["/a/one.jpg", "/a/clip.mov"]);
    expect(mixed.option("redact").disabled).toBe(true);
    expect(mixed.option("redact").textContent).toContain("process.redact.not_photo");
    mixed.el.remove();

    TestBed.resetTestingModule();
    const two = await setup(["/a/a.mov", "/a/b.mp4"]);
    expect(two.option("redact").disabled).toBe(true);
    two.el.remove();
  });

  it("hides the run button while the scan runs, leaving the progress bar and Cancel", async () => {
    const t = await setup(["/a/clip.mov"]);
    let finish: (v: VideoRedaction) => void = () => undefined;
    t.backend.OpenVideoRedaction.mockReturnValueOnce(new Promise<VideoRedaction>((r) => (finish = r)));
    t.option("redact").click();
    await t.settle();
    const runButton = () => t.el.querySelector(".action-bar-center ion-button[color=primary]");
    expect(runButton()).not.toBeNull();
    const running = t.page.run();
    await t.settle();
    expect(t.page.busy()).toBe(true);
    expect(runButton()).toBeNull();
    expect(t.el.querySelector(".sc-progress .sc-progress-cancel")).not.toBeNull();
    finish({ ...video(), Cancelled: true });
    await running;
    await t.settle();
    expect(runButton()).not.toBeNull();
    t.el.remove();
  });

  it("reviews one video on its own: scans it, then opens the review, offering box and blur", async () => {
    const t = await setup(["/a/clip.mov"]);
    t.page.redactStyle.set("cloak");
    expect(t.option("redact").disabled).toBe(false);
    t.option("redact").click();
    await t.settle();
    expect(t.page.redactStyles()).toEqual(["box", "blur"]);
    expect(t.page.redactStyle()).toBe("blur");
    await t.page.run();
    await t.settle();
    expect(t.backend.OpenVideoRedaction).toHaveBeenCalledWith(0);
    expect(t.backend.OpenRedaction).not.toHaveBeenCalled();
    const editor = t.el.querySelector("app-video-redact-editor");
    expect(editor).not.toBeNull();
    expect(editor!.querySelectorAll(".rv-row").length).toBe(2);
    // The unsure track starts off as a possible face, folded away at the end of the list.
    expect(editor!.querySelectorAll(".rv-row.is-removed").length).toBe(0);
    expect(editor!.textContent).toContain("video.possible_off");
    editor!.querySelector<HTMLElement>(".rv-fold")!.click();
    await t.settle();
    expect(editor!.querySelectorAll(".rv-row.is-removed").length).toBe(1);
    expect(t.page.busy()).toBe(false);

    t.el.querySelector<HTMLElement>(".rv .re-back")!.click();
    await vi.waitFor(() => expect(t.el.querySelector("app-video-redact-editor")).toBeNull());
    expect(t.feedback.confirm).toHaveBeenCalled();
    expect(t.backend.CloseVideoRedaction).toHaveBeenCalledWith("v1");
    expect(t.page.view()).toBe("form");
    t.el.remove();
  });

  it("saves the reviewed faces from the header, shows the saved video, goes back, then leaves without asking", async () => {
    const t = await setup(["/a/clip.mov"]);
    t.option("redact").click();
    await t.settle();
    await t.page.run();
    await t.settle();
    const save = t.el.querySelector<HTMLElement>(".process-redact-save")!;
    expect(save.textContent).toContain("video.save");
    save.click();
    await vi.waitFor(() => expect(t.el.querySelector("app-video-result")).not.toBeNull());
    expect(t.page.view()).toBe("video-result");
    const players = [...t.el.querySelectorAll<HTMLVideoElement>("app-video-result video")].map((p) => p.getAttribute("src"));
    expect(players).toEqual(["/media/tok/preview.mp4", "/media/t2/clip_redacted.mp4"]);
    expect(t.el.querySelector("app-video-result")!.closest("section")!.textContent).toContain("clip_redacted.mp4");
    // The check runs on its own: one hidden face still recognised, one face left in view, one possible folded away.
    await vi.waitFor(() => expect(t.el.querySelector(".vc .rc-list")).not.toBeNull());
    expect(t.backend.CheckVideoSaved).toHaveBeenCalledWith("/a/clip_redacted.mp4");
    const check = t.el.querySelector(".vc")!;
    expect(check.querySelectorAll('.rc-row[data-verdict="match"]').length).toBe(2);
    expect(check.textContent).toContain("video.check.recognised");
    expect(check.textContent).toContain("video.check.fix_box");
    expect(check.textContent).toContain("video.check.possible");
    expect(check.querySelectorAll('.rc-row[data-verdict="unsure"]').length).toBe(0);
    const savedPlayer = t.el.querySelectorAll<HTMLVideoElement>("app-video-result video")[1];
    [...check.querySelectorAll<HTMLElement>("ion-button")].find((b) => b.textContent?.includes("video.check.show"))!.click();
    expect(savedPlayer.currentTime).toBeCloseTo(45.5 / 30, 3);
    // The review stays open, hidden, with its session.
    expect(t.el.querySelector("app-video-redact-editor")!.hasAttribute("hidden")).toBe(true);
    expect(t.backend.CloseVideoRedaction).not.toHaveBeenCalled();
    [...t.el.querySelectorAll<HTMLElement>(".sc-results-actions ion-button")].find((b) => b.textContent?.includes("video.back_to_review"))!.click();
    await t.settle();
    expect(t.page.view()).toBe("redact-video");
    expect(t.el.querySelector(".rv-saved")).not.toBeNull();
    // The possible face starts off, so only the likely one is saved.
    expect(t.backend.SaveVideoRedaction).toHaveBeenCalledWith("v1", [{ Track: 0, Keys: [], Start: 0, End: 89, Style: "box" }]);
    t.feedback.confirm.mockClear();
    t.el.querySelector<HTMLElement>(".rv .re-back")!.click();
    await vi.waitFor(() => expect(t.el.querySelector("app-video-redact-editor")).toBeNull());
    expect(t.feedback.confirm).not.toHaveBeenCalled();
    expect(t.backend.CloseVideoRedaction).toHaveBeenCalledWith("v1");
    t.el.remove();
  });

  it("stays on the form when the scan is cancelled, and reports a failed one", async () => {
    const t = await setup(["/a/clip.mov"]);
    t.option("redact").click();
    await t.settle();
    t.backend.OpenVideoRedaction.mockResolvedValueOnce({ ...video(), Cancelled: true });
    await t.page.run();
    await t.settle();
    expect(t.page.view()).toBe("form");
    expect(t.feedback.error).not.toHaveBeenCalled();
    t.backend.OpenVideoRedaction.mockRejectedValueOnce(new Error("no ffmpeg"));
    await t.page.run();
    await t.settle();
    expect(t.page.view()).toBe("form");
    expect(t.feedback.error).toHaveBeenCalledTimes(1);
    expect(t.page.busy()).toBe(false);
    t.el.remove();
  });

  it("steps through each photo, skips one that cannot be opened, and returns focus to the action", async () => {
    const t = await setup(["/a/one.jpg", "/a/bad.png", "/a/three.heic"]);
    t.backend.OpenRedaction.mockImplementation(async (i: number) => {
      if (i === 1) {
        throw new Error("damaged");
      }
      return photo(i);
    });
    t.option("redact").click();
    await t.settle();
    await t.page.run();
    await t.settle();
    expect(t.backend.OpenRedaction).toHaveBeenLastCalledWith(0);
    expect(t.el.querySelector("app-redact-editor")).not.toBeNull();
    expect(t.el.querySelector(".process-history-open")).toBeNull();
    expect(t.el.querySelector(".re-position")?.textContent).toContain("redact.position");

    await t.page.nextRedaction(saved("/a/one_redacted.jpg"));
    await t.settle();
    expect(t.feedback.error).toHaveBeenCalledTimes(1);
    expect(t.backend.OpenRedaction.mock.calls.map((c) => c[0])).toEqual([0, 1, 2]);
    expect(t.page.redaction()?.SessionID).toBe("s2");

    await t.page.nextRedaction(null);
    await vi.waitFor(() => expect(t.el.querySelector("app-redact-editor")).toBeNull());
    await t.settle();
    expect(t.backend.CloseRedaction).toHaveBeenCalled();

    // The results show each photo: the saved copy's preview, then skipped and failed.
    expect(t.page.view()).toBe("redacted");
    const cards = [...t.el.querySelectorAll(".rd-card")];
    expect(cards).toHaveLength(3);
    expect(cards[0].querySelector<HTMLImageElement>(".rd-preview")!.getAttribute("src")).toBe("data:image/jpeg;base64,AAAA");
    expect(cards[0].textContent).toContain("one_redacted.jpg");
    expect(cards[1].textContent).toContain("bad.png");
    expect(cards[1].textContent).toContain("redact.failed");
    expect(cards[2].textContent).toContain("p2.png");
    expect(cards[2].textContent).toContain("redact.skipped");
    expect(t.page.redactSummary()).toEqual({ saved: 1, skipped: 1, failed: 1 });
    cards[0].querySelector<HTMLElement>("ion-button")!.click();
    await t.settle();
    expect(t.backend.RevealPath).toHaveBeenCalledWith("/a/one_redacted.jpg");

    // Redacted by default; the original, or both side by side, on request.
    const srcs = () => [...cards[0].querySelectorAll<HTMLImageElement>(".rd-preview")].map((i) => i.getAttribute("src"));
    const view = (i: number) => cards[0].querySelectorAll<HTMLElement>(".rd-views button")[i];
    expect(srcs()).toEqual(["data:image/jpeg;base64,AAAA"]);
    view(1).click();
    t.fixture.detectChanges();
    expect(srcs()).toEqual(["data:image/jpeg;base64,ORIG"]);
    view(2).click();
    t.fixture.detectChanges();
    expect(srcs()).toEqual(["data:image/jpeg;base64,ORIG", "data:image/jpeg;base64,AAAA"]);
    expect(cards[0].querySelector(".rd-images")!.classList).toContain("is-side");
    expect(t.el.textContent).not.toContain("redact.back_to_files");
    t.el.remove();
  });

  it("returns to the form, focused on the action, when nothing was saved", async () => {
    const t = await setup(["/a/one.jpg"]);
    t.option("redact").click();
    await t.settle();
    await t.page.run();
    await t.settle();
    const focus = vi.spyOn(HTMLElement.prototype, "focus");
    await t.page.nextRedaction(null);
    await vi.waitFor(() => expect(t.el.querySelector("app-redact-editor")).toBeNull());
    await t.settle();
    expect(t.page.view()).toBe("form");
    expect(focus.mock.contexts.at(-1)).toBe(t.option("redact"));
    focus.mockRestore();
    t.el.remove();
  });

  it("puts the editor's Save in the page header, in place of History", async () => {
    const t = await setup(["/a/one.jpg", "/a/two.jpg"]);
    t.option("redact").click();
    await t.settle();
    await t.page.run();
    await t.settle();
    const save = () => t.el.querySelector<HTMLElement>(".process-redact-save");
    expect(t.el.querySelector(".process-history-open")).toBeNull();
    // No boxes yet (the mock photo has none), so Save is off until one is added.
    expect((save() as unknown as { disabled: boolean }).disabled).toBe(true);
    t.el.querySelector<HTMLElement>(".re-add")!.click();
    t.fixture.detectChanges();
    expect((save() as unknown as { disabled: boolean }).disabled).toBe(false);
    save()!.click();
    await vi.waitFor(() => expect(t.backend.ExportRedaction).toHaveBeenCalledTimes(1));
    expect(t.backend.ExportRedaction.mock.lastCall![0]).toBe("s0");
    t.el.remove();
  });

  it("leaves the queue from Back", async () => {
    const t = await setup(["/a/one.jpg", "/a/two.jpg"]);
    t.option("redact").click();
    await t.settle();
    await t.page.run();
    await t.settle();
    t.el.querySelector<HTMLElement>(".re-back")!.click();
    await vi.waitFor(() => expect(t.el.querySelector("app-redact-editor")).toBeNull());
    expect(t.backend.OpenRedaction).toHaveBeenCalledTimes(1);
    expect(t.page.redactQueue()).toEqual([]);
    t.el.remove();
  });

  it("offers Cloak as the starting style and the editor starts boxes at Standard", async () => {
    const t = await setup(["/a/one.jpg"]);
    t.backend.OpenRedaction.mockImplementation(async (i: number) => ({
      ...photo(i),
      Masks: [{ X: 1, Y: 2, Width: 10, Height: 12, Style: "box", Opacity: 1, Blur: 0.16, Level: "", FaintBlur: false, Variant: 0 }],
    }));
    t.option("redact").click();
    await t.settle();
    const styles = [...t.el.querySelectorAll<HTMLElement>("#redact-style-label + .proc-mode-grid .mode-option")];
    expect(styles.map((b) => b.textContent!.includes("redact.style.cloak"))).toEqual([false, false, true]);
    expect(t.page.redactStyle()).toBe("box");
    styles[2].click();
    await t.settle();
    expect(t.page.redactStyle()).toBe("cloak");
    await t.page.run();
    await t.settle();
    expect(t.el.querySelector(".re-mask")!.classList).toContain("is-cloak");
    expect(t.el.querySelector(".re-level.active")!.textContent).toContain("redact.level.standard");
    t.el.remove();
  });

  it("checks each saved copy after the results open and shows a thumbnail per face, with no boxes on the previews", async () => {
    const t = await setup(["/a/one.jpg"]);
    let release!: (c: RedactCheck) => void;
    t.backend.CheckRedactionSaved.mockImplementation(() => new Promise<RedactCheck>((r) => (release = r)));
    t.option("redact").click();
    await t.settle();
    await t.page.run();
    await t.settle();
    await t.page.nextRedaction(saved("/a/one_redacted.jpg"));
    await vi.waitFor(() => expect(t.page.view()).toBe("redacted"));
    t.fixture.detectChanges();

    // Loading holds its place and draws no markers or thumbnails yet.
    expect(t.el.querySelector(".rc")!.getAttribute("aria-busy")).toBe("true");
    expect(t.el.querySelector(".rc-thumb")).toBeNull();
    expect(t.backend.CheckRedactionSaved).toHaveBeenCalledWith("/a/one_redacted.jpg");

    release(checkResult());
    await vi.waitFor(() => expect(t.el.querySelectorAll(".rc-row")).toHaveLength(2));
    t.fixture.detectChanges();
    // No boxes are drawn on any view of the result; each face row has its own thumbnail.
    expect(t.el.querySelectorAll(".rc-thumb")).toHaveLength(1);
    for (const view of [1, 2]) {
      t.el.querySelectorAll<HTMLElement>(".rd-views button")[view].click();
      t.fixture.detectChanges();
      expect(t.el.querySelector(".rd-frame")!.querySelector(".rc-marker, app-redact-markers")).toBeNull();
      expect(t.el.querySelector(".rd-frame")!.children).toHaveLength(1);
    }
    expect(t.el.querySelector('.rc-row[data-verdict="uncovered_match"]')).not.toBeNull();
    t.el.remove();
  });

  it("reports a failed check in the error modal and leaves the saved copy shown", async () => {
    const t = await setup(["/a/one.jpg"]);
    t.backend.CheckRedactionSaved.mockRejectedValue(new Error("models missing"));
    t.option("redact").click();
    await t.settle();
    await t.page.run();
    await t.settle();
    await t.page.nextRedaction(saved("/a/one_redacted.jpg"));
    await vi.waitFor(() => expect(t.feedback.error).toHaveBeenCalledTimes(1));
    t.fixture.detectChanges();
    expect(t.feedback.error.mock.calls[0][1]).toMatchObject({ operation: "CheckRedactionSaved" });
    expect(t.el.querySelector(".rc-status")).not.toBeNull();
    expect(t.el.querySelector(".rd-preview")).not.toBeNull();
    t.el.remove();
  });

  it("suggests anti-Doppler before redacting faces in a video, and opens redaction on its output", async () => {
    const t = await setup(["/a/clip.mov"]);
    t.option("redact").click();
    await t.settle();
    expect(t.el.textContent).toContain("video.order.faces_note");
    t.option("doppler").click();
    await t.settle();
    expect(t.el.textContent).toContain("video.order.doppler_note");
    expect(t.el.textContent).not.toContain("video.order.faces_note");
    t.el.remove();

    TestBed.resetTestingModule();
    const photos = await setup(["/a/one.jpg"]);
    photos.option("redact").click();
    await photos.settle();
    expect(photos.el.textContent).not.toContain("video.order.faces_note");
    photos.el.remove();

    TestBed.resetTestingModule();
    const audio = await setup(["/a/talk.wav"]);
    audio.option("doppler").click();
    await audio.settle();
    expect(audio.el.textContent).not.toContain("video.order.doppler_note");
    await audio.page.hideFacesIn("/a/clip_noppler.mov");
    await audio.settle();
    expect(audio.backend.ReuseInput).toHaveBeenCalledWith("/a/clip_noppler.mov");
    expect(audio.page.files()).toEqual([{ Input: "/a/clip_noppler.mov", Output: "" }]);
    expect(audio.page.redact()).toBe(true);
    expect(audio.page.doppler()).toBe(false);
    expect(audio.page.view()).toBe("form");
    expect(audio.el.textContent).toContain("video.order.faces_note");
    audio.el.remove();
  });

  it("shows a map for a location only when asked, one at a time, and closes it with its card", async () => {
    const t = await setup(["/a/one.jpg"]);
    t.option("inspect").click();
    await t.settle();
    await t.page.run();
    await t.settle();
    const toggles = () => [...t.el.querySelectorAll<HTMLElement>(".sc-map-toggle")];
    // Nearest places show by default, with no request: close, and over a kilometre away.
    const lines = [...t.el.querySelectorAll(".sc-place")].map((e) => e.textContent);
    expect(lines.length).toBe(2);
    expect(t.page.placeLine({ Name: "Paris", Region: "Île-de-France", Country: "France", Km: 4.3, Within: true })).toBe("scrub.place.near");
    expect(t.page.placeLine({ Name: "Sydney", Region: "", Country: "Australia", Km: 3.24, Within: false })).toBe("scrub.place.near_km");
    expect(t.el.querySelectorAll(".sc-place-note").length).toBe(1);
    // Structured coords and text the app can read both get a map; a place name does not.
    expect(toggles().length).toBe(2);
    expect(t.el.querySelector("app-scrub-map")).toBeNull();
    toggles()[0].click();
    await t.settle();
    expect(t.el.querySelectorAll("app-scrub-map").length).toBe(1);
    expect(t.page.shownMap()?.coord).toEqual({ lat: 48.8584, lon: 2.2945 });
    expect(toggles()[0].textContent).toContain("scrub.map.hide");
    expect(toggles()[0].querySelector("ion-icon")).toBeNull();
    // Each location with a position offers the address lookup, which sends nothing until clicked.
    expect(t.el.querySelectorAll("app-address-lookup").length).toBe(2);
    toggles()[1].click();
    await t.settle();
    expect(t.el.querySelectorAll("app-scrub-map").length).toBe(1);
    expect(t.page.shownMap()?.coord).toEqual({ lat: -33.8568, lon: 151.2153 });
    toggles()[1].click();
    await t.settle();
    expect(t.el.querySelector("app-scrub-map")).toBeNull();
    toggles()[0].click();
    await t.settle();
    t.page.toggleCard("/a/one.jpg");
    await t.settle();
    expect(t.page.shownMap()).toBeNull();
    t.page.toggleCard("/a/one.jpg");
    await t.settle();
    expect(t.el.querySelector("app-scrub-map")).toBeNull();
    t.el.remove();
  });
});
