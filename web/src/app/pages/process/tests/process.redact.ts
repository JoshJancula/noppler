import { TestBed } from "@angular/core/testing";
import { provideIonicAngular } from "@ionic/angular";
import { provideTranslateService } from "@ngx-translate/core";
import { describe, expect, it, vi } from "vitest";
import { FileItem, RedactCheck, RedactSaved, Redaction } from "../../../models/bridge";
import { ApiService } from "../../../services/api.service";
import { FeedbackService } from "../../../services/feedback.service";
import { ProcessPage, isRedactablePath } from "../process.page";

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
    expect(await t.page.canLeave()).toBe(true);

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
});
