import { TestBed } from "@angular/core/testing";
import { provideIonicAngular } from "@ionic/angular";
import { provideTranslateService } from "@ngx-translate/core";
import { describe, expect, it, vi } from "vitest";
import { CloakBoxes, CloakPreview, RedactCheck, RefCheck, ProgressEvent, Redaction, RedactBox, RedactLevel, RedactSaved } from "../../../models/bridge";
import { ApiService } from "../../../services/api.service";
import { FeedbackService } from "../../../services/feedback.service";
import { RedactEditorComponent } from "../redact-editor.component";

const LEVELS: RedactLevel[] = [
  { ID: "light", EstimateSeconds: 10 },
  { ID: "standard", EstimateSeconds: 20 },
];

// A 4000x3000 photo shown at 400x300: one screen pixel is ten photo pixels.
const PHOTO: Redaction = {
  SessionID: "s1",
  Name: "IMG_1.HEIC",
  Width: 4000,
  Height: 3000,
  Preview: "",
  PreviewWidth: 2560,
  PreviewHeight: 1920,
  Masks: [{ X: 100, Y: 200, Width: 300, Height: 400, Style: "box", Opacity: 1, Blur: 0.16, Level: "", FaintBlur: false, Variant: 0 }],
  Detection: "suggestions",
  OutputFormat: "jpeg",
  BlurWarnBelow: 0.16,
  OpacityWarnBelow: 1,
  Levels: LEVELS,
  FaintBlur: 0.00625,
  SharingEdge: 1080,
};
const CHECK: RedactCheck = {
  Cancelled: false, PhotoWidth: 4000, PhotoHeight: 3000, Detector: "YuNet", Recognizer: "SFace", Threshold: 0.364,
  Faces: [
    { X: 100, Y: 200, Width: 300, Height: 400, Thumbnail: "VEg=", Found: true, Similarity: 0.88, Match: true, Covered: true, Style: "box", Opacity: 1, Blur: 0.16, Level: "", FaintBlur: false },
  ],
};
const TWO_FACES = {
  Masks: [100, 900].map((X) => ({ X, Y: 200, Width: 300, Height: 400, Style: "box" as const, Opacity: 1, Blur: 0.16, Level: "" as const, FaintBlur: false, Variant: 0 })),
};
const saved = (Path: string): RedactSaved => ({ Path, Cancelled: false, Preview: "", PreviewWidth: 0, PreviewHeight: 0 });
const SHOWN = { left: 0, top: 0, width: 400, height: 300, right: 400, bottom: 300, x: 0, y: 0 };

async function setup(over: Partial<Redaction> = {}, position = { n: 1, total: 1 }, defaultStyle: "box" | "blur" | "cloak" = "box") {
  const backend = {
    ExportRedaction: vi.fn<(id: string, masks: RedactBox[]) => Promise<RedactSaved>>(),
    CloseRedaction: vi.fn().mockResolvedValue(undefined),
    CheckCloak: vi.fn<(id: string, boxes: RedactBox[]) => Promise<boolean[]>>(async (_id, boxes) => boxes.map(() => true)),
    Cancel: vi.fn().mockResolvedValue(undefined),
    PreviewCloak: vi.fn<(id: string, box: RedactBox) => Promise<CloakPreview>>(),
    CheckRedaction: vi.fn<(id: string, boxes: RedactBox[]) => Promise<RedactCheck>>(async () => CHECK),
    CompareRedaction: vi.fn<(id: string, boxes: RedactBox[], i: number) => Promise<RefCheck>>(),
    CloakBoxes: vi.fn<(id: string, boxes: RedactBox[]) => Promise<CloakBoxes>>(async (_id, boxes) => ({
      Cancelled: false,
      Results: boxes.map((b) => ({
        Preview: { Cancelled: false, Before: "QQ==", After: "Qg==", Change: "Qw==", ChangeGain: 8, X: b.X, Y: b.Y, Width: b.Width, Height: b.Height },
        Reason: "" as const,
        Error: "",
      })),
    })),
  };
  let onProgress: ((p: ProgressEvent) => void) | undefined;
  window.runtime = {
    EventsOn: ((_event: string, cb: (p: ProgressEvent) => void) => {
      onProgress = cb;
      return () => (onProgress = undefined);
    }) as NonNullable<Window["runtime"]>["EventsOn"],
  };
  const feedback = {
    success: vi.fn().mockResolvedValue(undefined),
    error: vi.fn().mockResolvedValue(undefined),
    confirm: vi.fn().mockResolvedValue(true),
  };
  TestBed.configureTestingModule({
    imports: [RedactEditorComponent],
    providers: [
      provideIonicAngular({ mode: "ios" }),
      provideTranslateService({ fallbackLang: "en", lang: "en" }),
      { provide: ApiService, useValue: { backend } },
      { provide: FeedbackService, useValue: feedback },
    ],
  });
  const fixture = TestBed.createComponent(RedactEditorComponent);
  fixture.componentRef.setInput("redaction", { ...PHOTO, ...over });
  fixture.componentRef.setInput("position", position);
  fixture.componentRef.setInput("defaultStyle", defaultStyle);
  await fixture.whenStable();
  const el = fixture.nativeElement as HTMLElement;
  const stage = el.querySelector<HTMLElement>(".re-stage")!;
  stage.getBoundingClientRect = () => SHOWN as DOMRect;
  const closed = vi.fn();
  fixture.componentInstance.closed.subscribe(closed);
  const done = vi.fn();
  fixture.componentInstance.done.subscribe(done);

  const settle = () => fixture.whenStable();
  // Geometry from each row's number fields.
  const boxes = (): Pick<RedactBox, "X" | "Y" | "Width" | "Height">[] =>
    [...el.querySelectorAll(".re-box")].map((row) => {
      const [X, Y, Width, Height] = [...row.querySelectorAll<HTMLInputElement>("input[type=number]")].map((i) => Number(i.value));
      return { X, Y, Width, Height };
    });
  const pointer = (target: Element, type: string, x: number, y: number) =>
    target.dispatchEvent(new MouseEvent(type, { bubbles: true, clientX: x, clientY: y, button: 0 }));
  const drag = async (from: Element, x0: number, y0: number, x1: number, y1: number) => {
    pointer(from, "pointerdown", x0, y0);
    pointer(stage, "pointermove", x1, y1);
    pointer(stage, "pointerup", x1, y1);
    await settle();
  };
  const key = async (k: string, mods: KeyboardEventInit = {}) => {
    document.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, ...mods }));
    await settle();
  };
  const click = async (selector: string) => {
    el.querySelector<HTMLElement>(selector)!.click();
    await settle();
  };
  // Save lives in the page header; start it the way that button does.
  const save = async () => {
    void fixture.componentInstance.save();
    await settle();
  };
  const selectFirst = async () => {
    pointer(el.querySelector(".re-mask")!, "pointerdown", 20, 30);
    pointer(stage, "pointerup", 20, 30);
    await settle();
  };
  const progress = async (p: Partial<ProgressEvent>) => {
    onProgress?.({ Stage: "cloak", Percent: 0, Message: "", Item: 0, Items: 0, ...p });
    await settle();
  };
  return { fixture, el, stage, backend, feedback, progress, closed, done, settle, save, boxes, drag, key, click, selectFirst };
}

describe("RedactEditorComponent", () => {
  it("opens with the suggestions and the detection message", async () => {
    const t = await setup();
    expect(t.boxes()).toEqual([{ X: 100, Y: 200, Width: 300, Height: 400 }]);
    expect(t.el.textContent).toContain("redact.detect.suggestions");
    expect(t.el.textContent).toContain("redact.reminder");
    expect(t.el.textContent).toContain("redact.heic_note");
  });

  it("shows the right message with no suggestions or a failed detector, and allows drawing", async () => {
    for (const Detection of ["none", "unavailable"] as const) {
      TestBed.resetTestingModule();
      const t = await setup({ Detection, Masks: [], Name: "a.png", OutputFormat: "png" });
      expect(t.el.textContent).toContain(`redact.detect.${Detection}`);
      expect(t.el.textContent).not.toContain("redact.heic_note");
      expect(t.el.textContent).toContain("redact.save_need_box");
      await t.drag(t.stage, 10.25, 20.65, 30.5, 40.5);
      expect(t.boxes()).toEqual([{ X: 102, Y: 206, Width: 203, Height: 199 }]);
    }
  });

  it("treats a press without a drag as deselecting, not drawing", async () => {
    const t = await setup();
    await t.drag(t.stage, 200, 200, 201, 200);
    expect(t.boxes()).toHaveLength(1);
  });

  it("keeps boxes at the same place on the photo when zooming", async () => {
    const t = await setup();
    const left = () => t.el.querySelector<HTMLElement>(".re-mask")!.style.left;
    const before = left();
    await t.key("=", { ctrlKey: true });
    await t.key("=", { metaKey: true });
    expect(t.el.querySelector<HTMLElement>(".re-stage")!.style.getPropertyValue("--re-zoom")).toBe("1.5625");
    expect(left()).toBe(before);
    await t.key("-", { ctrlKey: true });
    expect(t.el.querySelector<HTMLElement>(".re-stage")!.style.getPropertyValue("--re-zoom")).toBe("1.25");
    await t.key("0", { ctrlKey: true });
    expect(t.el.querySelector<HTMLElement>(".re-stage")!.style.getPropertyValue("--re-zoom")).toBe("1");
    expect(left()).toBe(before);
  });

  it("moves, deletes, and deselects with the keyboard", async () => {
    const t = await setup();
    await t.selectFirst();
    await t.key("ArrowRight");
    await t.key("ArrowDown", { shiftKey: true });
    expect(t.boxes()[0]).toEqual({ X: 110, Y: 300, Width: 300, Height: 400 });
    await t.key("ArrowLeft");
    await t.key("ArrowUp");
    expect(t.boxes()[0]).toEqual({ X: 100, Y: 290, Width: 300, Height: 400 });
    await t.key("Escape");
    await t.key("Delete");
    expect(t.boxes()).toHaveLength(1);
    await t.selectFirst();
    await t.key("Backspace");
    expect(t.boxes()).toHaveLength(0);
  });

  it("undoes and redoes every change", async () => {
    const t = await setup();
    await t.drag(t.stage, 300, 200, 350, 250);
    await t.selectFirst();
    await t.key("Delete");
    expect(t.boxes()).toHaveLength(1);
    await t.key("z", { ctrlKey: true });
    expect(t.boxes()).toHaveLength(2);
    await t.key("z", { metaKey: true });
    expect(t.boxes()).toHaveLength(1);
    await t.key("Z", { ctrlKey: true, shiftKey: true });
    expect(t.boxes()).toHaveLength(2);
    await t.key("y", { ctrlKey: true });
    expect(t.boxes()).toHaveLength(1);
  });

  it("works beside a closed inline modal but not while a modal is shown", async () => {
    const t = await setup();
    const modal = document.createElement("ion-modal");
    modal.classList.add("overlay-hidden");
    document.body.appendChild(modal);
    await t.key("=", { ctrlKey: true });
    expect(t.el.querySelector<HTMLElement>(".re-stage")!.style.getPropertyValue("--re-zoom")).toBe("1.25");
    modal.classList.remove("overlay-hidden");
    await t.key("=", { ctrlKey: true });
    expect(t.el.querySelector<HTMLElement>(".re-stage")!.style.getPropertyValue("--re-zoom")).toBe("1.25");
    modal.remove();
  });

  it("ignores shortcuts while typing in a field", async () => {
    const t = await setup();
    await t.selectFirst();
    const input = t.el.querySelector("input")!;
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Backspace", bubbles: true }));
    await t.settle();
    expect(t.boxes()).toHaveLength(1);
  });

  it("applies typed fields, kept inside the photo", async () => {
    const t = await setup();
    const input = t.el.querySelectorAll("input")[2]; // width
    input.value = "99999";
    input.dispatchEvent(new Event("change"));
    await t.settle();
    expect(t.boxes()[0]).toEqual({ X: 100, Y: 200, Width: 3900, Height: 400 });
  });

  it("moves and resizes by dragging", async () => {
    const t = await setup();
    await t.drag(t.el.querySelector(".re-mask")!, 20, 30, 25, 40);
    expect(t.boxes()[0]).toEqual({ X: 150, Y: 300, Width: 300, Height: 400 });
    await t.drag(t.el.querySelector(".re-handle[data-corner='se']")!, 45, 70, 60, 80);
    expect(t.boxes()[0]).toEqual({ X: 150, Y: 300, Width: 450, Height: 500 });
  });

  it("adds a box in the middle of the photo", async () => {
    const t = await setup({ Masks: [] });
    await t.click(".re-add");
    expect(t.boxes()).toEqual([{ X: 1700, Y: 1200, Width: 600, Height: 600 }]);
  });

  it("sends a copy of the boxes and locks edits while saving", async () => {
    const t = await setup();
    let finish!: (s: RedactSaved) => void;
    t.backend.ExportRedaction.mockReturnValue(new Promise((resolve) => (finish = resolve)));
    await t.save();
    expect(t.backend.ExportRedaction).toHaveBeenCalledWith("s1", [
      { X: 100, Y: 200, Width: 300, Height: 400, Style: "box", Opacity: 1, Blur: 0.16, Level: "", FaintBlur: false, Variant: 0 },
    ]);
    expect(t.el.querySelector("fieldset")!.disabled).toBe(true);
    expect(t.el.querySelector(".re-stage")!.classList).toContain("is-locked");
    await t.selectFirst();
    await t.key("Delete");
    await t.click(".re-add");
    await t.key("z", { ctrlKey: true });
    expect(t.boxes()).toHaveLength(1);
    expect(await t.fixture.componentInstance.confirmLeave()).toBe(false);

    finish(saved("/photos/IMG_1_redacted.jpg"));
    await vi.waitFor(() => expect(t.done).toHaveBeenCalledWith(saved("/photos/IMG_1_redacted.jpg")));
    t.fixture.detectChanges();
    expect(t.feedback.success).toHaveBeenCalledWith("redact.saved");
    expect(t.el.querySelector("fieldset")!.disabled).toBe(false);
  });

  it("asks before leaving only when boxes changed since opening or saving", async () => {
    const t = await setup();
    await t.click(".re-back");
    expect(t.feedback.confirm).not.toHaveBeenCalled();
    expect(t.closed).toHaveBeenCalledTimes(1);

    await t.drag(t.stage, 300, 200, 350, 250);
    t.feedback.confirm.mockResolvedValue(false);
    await t.click(".re-back");
    expect(t.feedback.confirm).toHaveBeenCalledTimes(1);
    expect(t.closed).toHaveBeenCalledTimes(1);

    t.backend.ExportRedaction.mockResolvedValue(saved("/photos/out.jpg"));
    await t.save();
    await t.click(".re-back");
    expect(t.feedback.confirm).toHaveBeenCalledTimes(1);
    expect(t.closed).toHaveBeenCalledTimes(2);
  });

  it("keeps edits as unsaved when the save dialog is cancelled", async () => {
    const t = await setup();
    await t.drag(t.stage, 300, 200, 350, 250);
    t.backend.ExportRedaction.mockResolvedValue(saved(""));
    await t.save();
    expect(t.feedback.success).not.toHaveBeenCalled();
    expect(t.done).not.toHaveBeenCalled();
    t.feedback.confirm.mockResolvedValue(false);
    expect(await t.fixture.componentInstance.confirmLeave()).toBe(false);
  });

  it("reports a failed save through the error modal", async () => {
    const t = await setup();
    t.backend.ExportRedaction.mockRejectedValue(new Error("disk full"));
    await t.save();
    expect(t.feedback.error).toHaveBeenCalledWith(expect.any(Error), { operation: "ExportRedaction", tab: "process" });
  });

  it("shows its place in the list and skips a photo, asking first when boxes changed", async () => {
    const single = await setup();
    expect(single.el.querySelector(".re-position")).toBeNull();
    expect(single.el.querySelector(".re-skip")).toBeNull();
    TestBed.resetTestingModule();

    const t = await setup({}, { n: 2, total: 5 });
    expect(t.el.querySelector(".re-position")!.textContent).toContain("redact.position");
    await t.click(".re-skip");
    expect(t.feedback.confirm).not.toHaveBeenCalled();
    expect(t.done).toHaveBeenCalledWith(null);

    await t.drag(t.stage, 300, 200, 350, 250);
    t.feedback.confirm.mockResolvedValue(false);
    await t.click(".re-skip");
    expect(t.feedback.confirm).toHaveBeenCalledWith(expect.objectContaining({ confirmText: "redact.skip" }));
    expect(t.done).toHaveBeenCalledTimes(1);
  });

  it("starts the next photo fresh: its own boxes, no history, fit zoom", async () => {
    const t = await setup({}, { n: 1, total: 2 });
    await t.drag(t.stage, 300, 200, 350, 250);
    await t.key("=", { ctrlKey: true });
    t.fixture.componentRef.setInput("redaction", {
      ...PHOTO,
      SessionID: "s2",
      Masks: [{ X: 1, Y: 2, Width: 3, Height: 4, Style: "box", Opacity: 1, Blur: 0.16, Level: "", FaintBlur: false, Variant: 0 }],
    });
    t.fixture.componentRef.setInput("position", { n: 2, total: 2 });
    await t.settle();
    expect(t.boxes()).toEqual([{ X: 1, Y: 2, Width: 3, Height: 4 }]);
    expect(t.el.querySelector<HTMLElement>(".re-stage")!.style.getPropertyValue("--re-zoom")).toBe("1");
    await t.key("z", { ctrlKey: true });
    expect(t.boxes()).toHaveLength(1);
    expect(await t.fixture.componentInstance.confirmLeave()).toBe(true);
  });

  it("changes a box's style and strength, warns below the measured thresholds, and undoes it", async () => {
    const t = await setup();
    const row = () => t.el.querySelector(".re-box")!;
    const chip = (i: number) => row().querySelectorAll<HTMLElement>(".re-style-chip")[i];
    const range = () => row().querySelector<HTMLInputElement>(".re-range")!;
    expect(row().querySelector(".re-weak")).toBeNull();

    range().value = "0.5";
    range().dispatchEvent(new Event("change"));
    await t.settle();
    expect(row().querySelector(".re-weak")?.textContent).toContain("redact.warn_opacity");
    expect(t.el.querySelector<HTMLElement>(".re-mask")!.style.getPropertyValue("--re-opacity")).toBe("0.5");

    chip(1).click();
    await t.settle();
    expect(t.el.querySelector(".re-mask")!.classList).toContain("is-blur");
    expect(row().querySelector(".re-weak")).toBeNull(); // default blur is at the measured minimum
    range().value = "0.05";
    range().dispatchEvent(new Event("change"));
    await t.settle();
    expect(row().querySelector(".re-weak")?.textContent).toContain("redact.warn_blur");

    await t.key("z", { ctrlKey: true });
    await t.key("z", { ctrlKey: true });
    await t.key("z", { ctrlKey: true });
    expect(t.el.querySelector(".re-mask")!.classList).not.toContain("is-blur");
    expect(row().querySelector(".re-weak")).toBeNull();

    t.backend.ExportRedaction.mockResolvedValue(saved("/x.jpg"));
    chip(1).click();
    await t.settle();
    await t.save();
    expect(t.backend.ExportRedaction).toHaveBeenLastCalledWith("s1", [
      { X: 100, Y: 200, Width: 300, Height: 400, Style: "blur", Opacity: 1, Blur: 0.16, Level: "", FaintBlur: false, Variant: 0 },
    ]);
  });

  it("gives suggested and new boxes the default style", async () => {
    const t = await setup({}, { n: 1, total: 1 }, "blur");
    expect(t.el.querySelector(".re-mask")!.classList).toContain("is-blur");
    await t.drag(t.stage, 300, 200, 350, 250);
    expect(t.el.querySelectorAll(".re-mask.is-blur")).toHaveLength(2);
  });

  it("hides a box's effect in the preview only, per box and all at once", async () => {
    const t = await setup();
    await t.drag(t.stage, 300, 200, 350, 250); // a second box
    const masks = () => [...t.el.querySelectorAll<HTMLElement>(".re-mask")];
    const eye = (i: number) => t.el.querySelectorAll<HTMLElement>(".re-box-eye")[i];
    // Ionic elements are plain elements here: bindings land on properties, not attributes.
    const iconName = (el: Element) => (el.querySelector("ion-icon") as unknown as { name: string }).name;
    const eyeIcon = (i: number) => iconName(eye(i));
    const all = () => t.el.querySelector<HTMLElement>(".re-toggle-all")!;
    const allIcon = () => iconName(all());
    expect(eyeIcon(0)).toBe("eye-outline");
    expect(allIcon()).toBe("eye-outline");
    expect(t.el.textContent).not.toContain("redact.preview_hidden_note");

    eye(0).click();
    await t.settle();
    expect(masks()[0].classList).toContain("is-hidden");
    expect(masks()[1].classList).not.toContain("is-hidden");
    expect(eyeIcon(0)).toBe("eye-off-outline");
    expect(eye(0).getAttribute("aria-pressed")).toBe("true");
    expect(t.el.textContent).toContain("redact.preview_hidden_note");
    // Not an edit: nothing to undo, and the boxes are unchanged.
    await t.key("z", { ctrlKey: true });
    expect(t.boxes()).toHaveLength(1);
    await t.key("y", { ctrlKey: true });
    expect(t.boxes()).toHaveLength(2);
    expect(masks()[0].classList).toContain("is-hidden");

    // One box still shows, so toggle all hides everything.
    all().click();
    await t.settle();
    expect(masks().every((m) => m.classList.contains("is-hidden"))).toBe(true);
    // The label follows the icon: crossed eye with "Hide all", open eye with "Show all".
    expect(allIcon()).toBe("eye-off-outline");
    expect(all().textContent).toContain("redact.preview_hide_all");

    // Hidden boxes are still saved, in full.
    t.backend.ExportRedaction.mockResolvedValue(saved("/x.jpg"));
    await t.save();
    expect(t.backend.ExportRedaction.mock.lastCall![1]).toHaveLength(2);

    // Nothing shows, so toggle all shows everything.
    all().click();
    await t.settle();
    expect(masks().some((m) => m.classList.contains("is-hidden"))).toBe(false);
    expect(allIcon()).toBe("eye-outline");
    expect(all().textContent).toContain("redact.preview_show_all");
  });

  it("brings a deleted box back visible on undo, and starts the next photo with all shown", async () => {
    const t = await setup({}, { n: 1, total: 2 });
    t.el.querySelector<HTMLElement>(".re-box-eye")!.click();
    await t.settle();
    t.el.querySelector<HTMLElement>(".re-box-delete")!.click();
    await t.settle();
    expect(t.boxes()).toHaveLength(0);
    expect((t.el.querySelector(".re-toggle-all") as unknown as { disabled: boolean }).disabled).toBe(true);
    await t.key("z", { ctrlKey: true });
    expect(t.el.querySelector(".re-mask")!.classList).not.toContain("is-hidden");

    t.el.querySelector<HTMLElement>(".re-box-eye")!.click();
    await t.settle();
    t.fixture.componentRef.setInput("redaction", { ...PHOTO, SessionID: "s2" });
    await t.settle();
    expect(t.el.querySelector(".re-mask")!.classList).not.toContain("is-hidden");
  });

  it("closes the session when it goes away", async () => {
    const t = await setup();
    t.fixture.destroy();
    expect(t.backend.CloseRedaction).toHaveBeenCalledWith("s1");
  });

  describe("cloak", () => {
    const chip = (t: { el: HTMLElement }, i: number) => t.el.querySelectorAll<HTMLElement>(".re-box .re-style-chip")[i];
    const levelButtons = (t: { el: HTMLElement }) => [...t.el.querySelectorAll<HTMLElement>(".re-level")];
    const waitChecked = (t: Awaited<ReturnType<typeof setup>>, calls: number) =>
      vi.waitFor(() => expect(t.backend.CheckCloak).toHaveBeenCalledTimes(calls), { timeout: 2000 });

    it("offers a third style chip and the levels Go sent, with time and trade-off, Standard first", async () => {
      const t = await setup();
      expect(t.el.querySelectorAll(".re-box .re-style-chip")).toHaveLength(3);
      chip(t, 2).click();
      await t.settle();
      expect(t.el.querySelector(".re-mask")!.classList).toContain("is-cloak");
      const levels = levelButtons(t);
      // Strong is not in the list, so it is not offered.
      expect(levels.map((l) => l.querySelector(".re-level-name")!.textContent!.trim())).toEqual([
        "redact.level.light",
        "redact.level.standard",
      ]);
      expect(levels[0].textContent).toContain("redact.level_estimate");
      expect(levels[0].textContent).toContain("redact.level.light_help");
      expect(levels.map((l) => l.classList.contains("active"))).toEqual([false, true]);
      expect(t.el.querySelector(".re-strength")).toBeNull();
      expect(t.el.textContent).not.toContain("redact.cloak_preview_note");
      expect(t.el.querySelector(".re-faint")!.getAttribute("aria-checked")).toBe("false");
      expect(t.el.textContent).toContain("redact.cloak_sharing_note");
    });

    it("leaves out the sharing-size note for a photo already at or under it", async () => {
      const t = await setup({ Width: 1080, Height: 720 }, { n: 1, total: 1 }, "cloak");
      expect(t.el.querySelector(".re-cloak-note")).not.toBeNull();
      expect(t.el.textContent).not.toContain("redact.cloak_sharing_note");
    });

    it("has no cloak chip when Go sent no levels", async () => {
      const t = await setup({ Levels: [] });
      expect(t.el.querySelectorAll(".re-box .re-style-chip")).toHaveLength(2);
    });

    it("changes the level and the faint blur, previews the blur at the faint sigma, and undoes both", async () => {
      const t = await setup({}, { n: 1, total: 1 }, "cloak");
      t.fixture.componentInstance["askCloak"].set(false); // shortcuts wait while the question is open
      await t.settle();
      const mask = () => t.el.querySelector<HTMLElement>(".re-mask")!;
      expect(mask().classList).toContain("is-cloak");
      expect(mask().classList).not.toContain("is-blur");

      levelButtons(t)[0].click();
      await t.settle();
      t.el.querySelector<HTMLElement>(".re-faint")!.click();
      await t.settle();
      expect(mask().classList).toContain("is-blur");
      // sigma = FaintBlur x box width (300 of 4000 px = 7.5% of the stage).
      expect(Number(mask().style.getPropertyValue("--re-blur"))).toBeCloseTo(0.00625 * 7.5, 6);

      await t.key("z", { ctrlKey: true });
      expect(mask().classList).not.toContain("is-blur");
      await t.key("z", { ctrlKey: true });
      expect(levelButtons(t).map((l) => l.classList.contains("active"))).toEqual([false, true]);
      await t.key("y", { ctrlKey: true });
      await t.key("y", { ctrlKey: true });

      // The eye hides the faint blur in the preview only.
      t.el.querySelector<HTMLElement>(".re-box-eye")!.click();
      await t.settle();
      expect(mask().classList).toContain("is-hidden");

      await waitChecked(t, 1);
      await vi.waitFor(() => expect(t.fixture.componentInstance.canSave()).toBe(true));
      t.backend.ExportRedaction.mockResolvedValue(saved("/x.jpg"));
      await t.save();
      expect(t.backend.ExportRedaction.mock.lastCall![1][0]).toMatchObject({ Style: "cloak", Level: "light", FaintBlur: true });
    });

    it("leaving the cloak style clears the level and faint blur", async () => {
      const t = await setup({}, { n: 1, total: 1 }, "cloak");
      t.el.querySelector<HTMLElement>(".re-faint")!.click();
      await t.settle();
      chip(t, 0).click();
      await t.settle();
      t.backend.ExportRedaction.mockResolvedValue(saved("/x.jpg"));
      await t.save();
      expect(t.backend.ExportRedaction.mock.lastCall![1][0]).toMatchObject({ Style: "box", Level: "", FaintBlur: false });
    });

    it("checks for a face when a box becomes a cloak box, then after it moves, and blocks Save with no face", async () => {
      const t = await setup();
      t.backend.CheckCloak.mockResolvedValue([false]);
      chip(t, 2).click();
      await t.settle();
      expect(t.fixture.componentInstance.canSave()).toBe(false); // still checking
      expect(t.el.querySelector(".re-cloak-note[role=status]")!.textContent).toContain("redact.cloak_checking");
      await waitChecked(t, 1);
      expect(t.backend.CheckCloak.mock.lastCall![0]).toBe("s1");
      expect(t.backend.CheckCloak.mock.lastCall![1][0]).toMatchObject({ Style: "cloak", Level: "standard" });
      await vi.waitFor(() => expect(t.el.querySelector(".re-weak[role=alert]")).not.toBeNull());
      t.fixture.detectChanges();
      expect(t.el.querySelector(".re-weak[role=alert]")!.textContent).toContain("redact.cloak_noface");
      expect(t.fixture.componentInstance.canSave()).toBe(false);
      await t.save();
      expect(t.backend.ExportRedaction).not.toHaveBeenCalled();

      // Moving the box asks again; a face now makes Save available.
      t.backend.CheckCloak.mockResolvedValue([true]);
      await t.selectFirst();
      await t.key("ArrowRight", { shiftKey: true });
      await waitChecked(t, 2);
      await vi.waitFor(() => expect(t.fixture.componentInstance.canSave()).toBe(true));
      t.fixture.detectChanges();
      expect(t.el.querySelector(".re-weak[role=alert]")).toBeNull();

      // Changing to another style also resolves it.
      t.backend.CheckCloak.mockResolvedValue([false]);
      await t.key("ArrowRight", { shiftKey: true });
      await waitChecked(t, 3);
      await vi.waitFor(() => expect(t.fixture.componentInstance.canSave()).toBe(false));
      chip(t, 0).click();
      await t.settle();
      expect(t.fixture.componentInstance.canSave()).toBe(true);
    });

    const previewed = (over: Partial<CloakPreview> = {}): CloakPreview => ({
      Cancelled: false, Before: "QkVGT1JF", After: "QUZURVI=", Change: "Q0hBTkdF", ChangeGain: 8, X: 10, Y: 20, Width: 300, Height: 400, ...over,
    });
    const run = (t: Awaited<ReturnType<typeof setup>>) => t.el.querySelector<HTMLElement>(".re-preview-run")!;

    it("previews a cloak box that has a face, locks edits meanwhile, then shows before and after at the posted size", async () => {
      const t = await setup();
      chip(t, 2).click();
      await t.settle();
      expect(run(t).hasAttribute("disabled")).toBe(true);
      await waitChecked(t, 1);
      await t.settle();
      t.fixture.detectChanges();
      await vi.waitFor(() => expect(run(t).hasAttribute("disabled")).toBe(false));
      expect(t.el.querySelector(".re-preview-time")!.textContent).toContain("redact.preview_cloak_time");
      let finish!: (p: CloakPreview) => void;
      t.backend.PreviewCloak.mockReturnValue(new Promise((r) => (finish = r)));
      run(t).click();
      await t.settle();
      expect(t.backend.PreviewCloak).toHaveBeenCalledWith("s1", expect.objectContaining({ Style: "cloak", Level: "standard" }));
      expect(t.el.querySelector(".re-progress")).not.toBeNull();
      await vi.waitFor(() => expect(t.el.querySelector(".re-add")!.hasAttribute("disabled")).toBe(true));
      finish(previewed());
      await vi.waitFor(() => expect(t.el.querySelector(".re-viewer")).not.toBeNull());
      expect(t.el.querySelector(".re-progress")).toBeNull();
      // One stage: the original below, the result wiped over it, and the footer's actions.
      const imgs = [...t.el.querySelectorAll<HTMLImageElement>(".re-viewer-img")].map((i) => i.getAttribute("src")!.split(",")[1]);
      expect(imgs).toEqual(["QkVGT1JF", "QUZURVI="]);
      // 4000 x 3000 photo shrunk to 1080: a 300 x 400 region is 81 x 108 posted pixels.
      const fit = t.el.querySelector<HTMLElement>(".re-stage-fit")!;
      expect(fit.style.getPropertyValue("--w")).toBe("81");
      expect(fit.style.getPropertyValue("--h")).toBe("108");
      expect(t.el.querySelector(".re-viewer")!.textContent).toContain("redact.preview_saved_as");
      expect(t.el.querySelector(".re-viewer-another")).not.toBeNull();
      expect(t.el.querySelector(".re-viewer-done")).not.toBeNull();
    });

    describe("viewer", () => {
      const open = async () => {
        const t = await setup(TWO_FACES, { n: 1, total: 1 }, "cloak");
        await waitChecked(t, 1);
        await t.settle();
        t.el.querySelector<HTMLElement>(".re-ask-review")!.click();
        await t.settle();
        t.backend.PreviewCloak.mockResolvedValue(previewed());
        t.el.querySelectorAll<HTMLElement>(".re-preview-run")[0].click();
        await vi.waitFor(() => expect(t.el.querySelector(".re-viewer")).not.toBeNull());
        return t;
      };
      const slider = (t: Awaited<ReturnType<typeof setup>>) => t.el.querySelector<HTMLElement>(".re-wipe-handle")!;
      const key = async (t: Awaited<ReturnType<typeof setup>>, k: string, init: KeyboardEventInit = {}) => {
        slider(t).dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true, ...init }));
        await t.settle();
      };

      it("wipes before and after with the keyboard, and keeps the value in aria-valuenow", async () => {
        const t = await open();
        expect(slider(t).getAttribute("role")).toBe("slider");
        expect(slider(t).getAttribute("aria-valuenow")).toBe("50");
        await key(t, "ArrowRight");
        expect(slider(t).getAttribute("aria-valuenow")).toBe("55");
        await key(t, "ArrowLeft", { shiftKey: true });
        expect(slider(t).getAttribute("aria-valuenow")).toBe("35");
        await key(t, "Home");
        expect(slider(t).getAttribute("aria-valuenow")).toBe("0");
        await key(t, "End");
        expect(slider(t).getAttribute("aria-valuenow")).toBe("100");
        await key(t, "ArrowRight");
        expect(slider(t).getAttribute("aria-valuenow")).toBe("100");
        expect(t.el.querySelector<HTMLElement>(".re-viewer-img.is-after")!.style.clipPath).toContain("100%");
      });

      it("holds to show the whole original", async () => {
        const t = await open();
        const hold = t.el.querySelector<HTMLElement>(".re-viewer-hold")!;
        hold.dispatchEvent(new Event("pointerdown", { bubbles: true }));
        await t.settle();
        expect(t.el.querySelector(".re-viewer-img.is-after")).toBeNull();
        expect(slider(t) ?? null).toBeNull();
        hold.dispatchEvent(new Event("pointerup", { bubbles: true }));
        await t.settle();
        expect(t.el.querySelector(".re-viewer-img.is-after")).not.toBeNull();
      });

      it("switches the stage to the magnified change and back, with its caption", async () => {
        const t = await open();
        const modes = t.el.querySelectorAll<HTMLElement>(".re-viewer-modes [role=radio]");
        expect(modes[0].getAttribute("aria-checked")).toBe("true");
        expect(t.el.querySelector(".re-viewer-caption")!.textContent).toContain("redact.preview_drag_hint");
        modes[1].click();
        await t.settle();
        expect(t.el.querySelectorAll(".re-viewer-img")).toHaveLength(1);
        expect(t.el.querySelector(".re-viewer-img")!.getAttribute("src")).toContain("Q0hBTkdF");
        expect(t.el.querySelector(".re-wipe-handle")).toBeNull();
        expect(t.el.querySelector(".re-viewer-caption")!.textContent).toContain("redact.preview_change_note");
        modes[0].click();
        await t.settle();
        expect(t.el.querySelectorAll(".re-viewer-img")).toHaveLength(2);
      });

      it("steps between cloaked faces in place and stops at either end", async () => {
        const t = await open();
        // Only one face has a result so far: no stepping.
        expect(t.el.querySelector(".re-viewer-next")).toBeNull();
        t.el.querySelector<HTMLElement>(".re-viewer-done")!.click();
        await t.settle();
        t.backend.PreviewCloak.mockResolvedValue(previewed({ X: 900 }));
        t.el.querySelectorAll<HTMLElement>(".re-preview-run")[1].click();
        await vi.waitFor(() => expect(t.el.querySelector(".re-viewer")).not.toBeNull());
        const face = () => t.el.querySelector(".re-viewer-face")!.textContent;
        expect(face()).toContain("redact.preview_face_of");
        const next = () => t.el.querySelector<HTMLElement>(".re-viewer-next")!;
        const prev = () => t.el.querySelector<HTMLElement>(".re-viewer-prev")!;
        await vi.waitFor(() => expect(next().hasAttribute("disabled")).toBe(true));
        expect(t.fixture.componentInstance["viewerIndex"]()).toBe(1);
        prev().click();
        await t.settle();
        expect(t.fixture.componentInstance["viewerIndex"]()).toBe(0);
        await vi.waitFor(() => expect(prev().hasAttribute("disabled")).toBe(true));
        next().click();
        await t.settle();
        expect(t.fixture.componentInstance["viewerIndex"]()).toBe(1);
      });

      it("closes on Escape, on the X and on Done", async () => {
        const t = await open();
        document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
        await t.settle();
        expect(t.el.querySelector(".re-viewer")).toBeNull();
        t.el.querySelectorAll<HTMLElement>(".re-preview-run")[0].click();
        await vi.waitFor(() => expect(t.el.querySelector(".re-viewer")).not.toBeNull());
        const x = t.el.querySelector<HTMLElement>(".re-viewer-close")!;
        x.click();
        await t.settle();
        expect(t.el.querySelector(".re-viewer")).toBeNull();
        t.el.querySelectorAll<HTMLElement>(".re-preview-run")[0].click();
        await vi.waitFor(() => expect(t.el.querySelector(".re-viewer")).not.toBeNull());
        t.el.querySelector<HTMLElement>(".re-viewer-done")!.click();
        await t.settle();
        expect(t.el.querySelector(".re-viewer")).toBeNull();
      });

      it("tries another pattern from the viewer with the same face open", async () => {
        const t = await open();
        t.backend.PreviewCloak.mockResolvedValue(previewed({ After: "TkVXUEFUVA==" }));
        t.el.querySelector<HTMLElement>(".re-viewer-another")!.click();
        await vi.waitFor(() => expect(t.backend.PreviewCloak).toHaveBeenCalledTimes(2));
        expect(t.backend.PreviewCloak.mock.calls[1][1]).toMatchObject({ Variant: 1 });
        await vi.waitFor(() => expect(t.el.querySelector(".re-viewer-img.is-after")!.getAttribute("src")).toContain("TkVXUEFUVA=="));
        expect(t.el.querySelector(".re-viewer")).not.toBeNull();
      });
    });

    it("marks the preview out of date when the box or level changes", async () => {
      const t = await setup();
      chip(t, 2).click();
      await waitChecked(t, 1);
      await t.settle();
      t.backend.PreviewCloak.mockResolvedValue(previewed());
      run(t).click();
      await vi.waitFor(() => expect(t.el.querySelector(".re-viewer")).not.toBeNull());
      t.el.querySelector<HTMLElement>(".re-viewer-close")!.click();
      await t.settle();
      expect(t.el.querySelector(".re-preview-stale")).toBeNull();
      levelButtons(t)[0].click();
      await t.settle();
      expect(t.el.querySelector(".re-preview-stale")).not.toBeNull();
      expect(t.el.querySelector(".re-preview-show")).toBeNull();
    });

    it("keeps everything after a cancelled preview and reports a failure in the error modal", async () => {
      const t = await setup();
      chip(t, 2).click();
      await waitChecked(t, 1);
      await t.settle();
      t.backend.PreviewCloak.mockResolvedValueOnce(previewed({ Cancelled: true, Before: "", After: "" }));
      run(t).click();
      await t.settle();
      expect(t.el.textContent).toContain("redact.cancelled_note");
      expect(t.el.querySelector(".re-viewer")).toBeNull();
      t.backend.PreviewCloak.mockRejectedValueOnce(new Error("no face"));
      run(t).click();
      await vi.waitFor(() => expect(t.feedback.error).toHaveBeenCalled());
      expect(t.feedback.error.mock.calls[0][1]).toMatchObject({ operation: "PreviewCloak" });
      expect(t.el.querySelector(".re-progress")).toBeNull();
    });

    it("shows cloak progress and Cancel while saving, and keeps everything after a cancelled save", async () => {
      const t = await setup({}, { n: 1, total: 1 }, "cloak");
      t.fixture.componentInstance["askCloak"].set(false);
      await waitChecked(t, 1);
      await vi.waitFor(() => expect(t.fixture.componentInstance.canSave()).toBe(true));
      let finish!: (s: RedactSaved) => void;
      t.backend.ExportRedaction.mockReturnValue(new Promise((resolve) => (finish = resolve)));
      await t.save();
      t.fixture.detectChanges();
      expect(t.el.querySelector(".re-progress")).not.toBeNull();
      await t.progress({ Item: 1, Items: 2, Percent: 30 });
      t.fixture.detectChanges();
      expect(t.el.querySelector(".re-progress-text")!.textContent).toContain("redact.cloak_progress");
      expect((t.el.querySelector("ion-progress-bar") as unknown as { value: number }).value).toBeCloseTo(0.3);
      // Other stages are ignored.
      await t.progress({ Stage: "scrub", Item: 2, Items: 2, Percent: 90 });
      expect((t.el.querySelector("ion-progress-bar") as unknown as { value: number }).value).toBeCloseTo(0.3);

      t.el.querySelector<HTMLElement>(".sc-progress-cancel")!.click();
      await t.settle();
      expect(t.backend.Cancel).toHaveBeenCalledTimes(1);
      finish({ ...saved(""), Cancelled: true });
      await vi.waitFor(() => expect(t.fixture.componentInstance.saving()).toBe(false));
      t.fixture.detectChanges();
      expect(t.done).not.toHaveBeenCalled();
      expect(t.feedback.success).not.toHaveBeenCalled();
      expect(t.el.querySelector(".re-progress")).toBeNull();
      expect(t.el.textContent).toContain("redact.cancelled_note");
      expect(t.boxes()).toHaveLength(1);
      expect(t.fixture.componentInstance.canSave()).toBe(true);
      // The note goes away with the next edit.
      await t.key("z", { ctrlKey: true });
      await t.selectFirst();
      await t.key("ArrowRight");
      expect(t.el.textContent).not.toContain("redact.cancelled_note");
    });

    it("shows a failed cloak save in the error modal and keeps the boxes", async () => {
      const t = await setup({}, { n: 1, total: 1 }, "cloak");
      await waitChecked(t, 1);
      await vi.waitFor(() => expect(t.fixture.componentInstance.canSave()).toBe(true));
      const err = new Error("No face was found in box 1");
      t.backend.ExportRedaction.mockRejectedValue(err);
      await t.save();
      await vi.waitFor(() => expect(t.feedback.error).toHaveBeenCalledWith(err, { operation: "ExportRedaction", tab: "process" }));
      expect(t.boxes()).toHaveLength(1);
    });
  });
});

describe("RedactEditorComponent cloak flow", () => {
  const face = (X: number): RedactBox => ({ X, Y: 200, Width: 300, Height: 400, Style: "box", Opacity: 1, Blur: 0.16, Level: "", FaintBlur: false, Variant: 0 });
  const TWO = { Masks: [face(100), face(900)] };
  const ready = async (over: Partial<Redaction> = {}, style: "box" | "blur" | "cloak" = "cloak") => {
    const t = await setup({ ...TWO, ...over }, { n: 1, total: 1 }, style);
    await vi.waitFor(() => expect(t.backend.CheckCloak).toHaveBeenCalled(), { timeout: 2000 });
    await t.settle();
    return t;
  };
  const tags = (t: Awaited<ReturnType<typeof setup>>) => t.el.querySelectorAll(".re-mask-tag").length;
  const overlays = (t: Awaited<ReturnType<typeof setup>>) => t.el.querySelectorAll(".re-cloaked").length;
  const cloakAllBtn = (t: Awaited<ReturnType<typeof setup>>) => t.el.querySelector<HTMLElement>(".re-cloak-all")!;

  it("asks about every face found, and cloaks them all at once when told to", async () => {
    const t = await ready();
    expect(t.el.querySelector(".re-ask")!.textContent).toContain("redact.cloak_found");
    // 2 faces at 20 s each, three at a time: about 22 s.
    expect(t.el.querySelector(".re-ask-now")!.textContent).toContain("redact.cloak_all_now");
    expect(t.fixture.componentInstance["askInfo"]()).toEqual({ count: 2, seconds: 23 });
    expect(tags(t)).toBe(2);
    t.el.querySelector<HTMLElement>(".re-ask-now")!.click();
    await vi.waitFor(() => expect(overlays(t)).toBe(2));
    expect(t.backend.CloakBoxes).toHaveBeenCalledTimes(1);
    expect(t.backend.CloakBoxes.mock.calls[0][1]).toHaveLength(2);
    expect(t.el.querySelector(".re-ask")).toBeNull();
    expect(tags(t)).toBe(0);
  });

  it("leaves the boxes outlined and marked not cloaked when the user reviews first", async () => {
    const t = await ready();
    t.el.querySelector<HTMLElement>(".re-ask-review")!.click();
    await t.settle();
    expect(t.el.querySelector(".re-ask")).toBeNull();
    expect(t.backend.CloakBoxes).not.toHaveBeenCalled();
    expect(overlays(t)).toBe(0);
    expect(tags(t)).toBe(2);
  });

  it("does not ask for other styles", async () => {
    const t = await setup(TWO, { n: 1, total: 1 }, "box");
    expect(t.el.querySelector(".re-ask")).toBeNull();
  });

  it("Cloak all computes only the boxes not cloaked in their current settings, then disables", async () => {
    const t = await ready();
    t.el.querySelector<HTMLElement>(".re-ask-review")!.click();
    await t.settle();
    // Box 2 is cloaked on its own first.
    t.backend.PreviewCloak.mockResolvedValue({ Cancelled: false, Before: "QQ==", After: "Qg==", Change: "Qw==", ChangeGain: 8, X: 900, Y: 200, Width: 300, Height: 400 });
    t.el.querySelectorAll<HTMLElement>(".re-preview-run")[1].click();
    await vi.waitFor(() => expect(overlays(t)).toBe(1));
    t.el.querySelector<HTMLElement>(".re-viewer-close")!.click();
    await t.settle();
    cloakAllBtn(t).click();
    await vi.waitFor(() => expect(overlays(t)).toBe(2));
    expect(t.backend.CloakBoxes).toHaveBeenCalledTimes(1);
    expect(t.backend.CloakBoxes.mock.calls[0][1].map((b) => b.X)).toEqual([100]);
    await vi.waitFor(() => expect(cloakAllBtn(t).hasAttribute("disabled")).toBe(true));
    expect(cloakAllBtn(t).textContent).toContain("redact.cloak_all_done");
    cloakAllBtn(t).click();
    await t.settle();
    expect(t.backend.CloakBoxes).toHaveBeenCalledTimes(1);
  });

  it("marks a box not cloaked yet after it is edited, and cloaks only that box next", async () => {
    const t = await ready();
    t.el.querySelector<HTMLElement>(".re-ask-now")!.click();
    await vi.waitFor(() => expect(overlays(t)).toBe(2));
    const level = t.el.querySelectorAll<HTMLElement>(".re-level")[0];
    expect(level).toBeTruthy();
    level.click();
    await t.settle();
    expect(overlays(t)).toBe(1);
    expect(tags(t)).toBe(1);
    cloakAllBtn(t).click();
    await vi.waitFor(() => expect(overlays(t)).toBe(2));
    expect(t.backend.CloakBoxes).toHaveBeenCalledTimes(2);
    expect(t.backend.CloakBoxes.mock.calls[1][1]).toHaveLength(1);
    expect(t.backend.CloakBoxes.mock.calls[1][1][0]).toMatchObject({ X: 100, Level: "light" });
  });

  it("tries another pattern for one box only", async () => {
    const t = await ready();
    t.el.querySelector<HTMLElement>(".re-ask-now")!.click();
    await vi.waitFor(() => expect(overlays(t)).toBe(2));
    t.backend.PreviewCloak.mockResolvedValue({ Cancelled: false, Before: "QQ==", After: "RA==", Change: "Qw==", ChangeGain: 8, X: 900, Y: 200, Width: 300, Height: 400 });
    t.el.querySelectorAll<HTMLElement>(".re-preview-another")[1].click();
    await vi.waitFor(() => expect(t.backend.PreviewCloak).toHaveBeenCalledTimes(1));
    expect(t.backend.PreviewCloak.mock.calls[0][1]).toMatchObject({ X: 900, Variant: 1 });
    await vi.waitFor(() => expect(t.el.querySelectorAll(".re-cloaked")[1]?.getAttribute("src")).toContain("RA=="));
    expect(tags(t)).toBe(0);
    expect(t.el.querySelector(".re-viewer")).toBeNull();
  });

  it("saving cloaks the boxes that are left first, and not the ones already done", async () => {
    const t = await ready();
    t.el.querySelector<HTMLElement>(".re-ask-review")!.click();
    await t.settle();
    t.backend.PreviewCloak.mockResolvedValue({ Cancelled: false, Before: "QQ==", After: "Qg==", Change: "Qw==", ChangeGain: 8, X: 100, Y: 200, Width: 300, Height: 400 });
    t.el.querySelectorAll<HTMLElement>(".re-preview-run")[0].click();
    await vi.waitFor(() => expect(overlays(t)).toBe(1));
    t.el.querySelector<HTMLElement>(".re-viewer-close")!.click();
    await t.settle();
    t.backend.ExportRedaction.mockResolvedValue(saved("/x.jpg"));
    await t.save();
    await vi.waitFor(() => expect(t.backend.ExportRedaction).toHaveBeenCalled());
    expect(t.backend.CloakBoxes.mock.calls[0][1].map((b) => b.X)).toEqual([900]);
    expect(t.backend.CloakBoxes.mock.invocationCallOrder[0]).toBeLessThan(t.backend.ExportRedaction.mock.invocationCallOrder[0]);
  });

  it("does not save when cloaking the rest was cancelled", async () => {
    const t = await ready();
    t.el.querySelector<HTMLElement>(".re-ask-review")!.click();
    await t.settle();
    t.backend.CloakBoxes.mockResolvedValueOnce({ Cancelled: true, Results: [] });
    await t.save();
    expect(t.backend.ExportRedaction).not.toHaveBeenCalled();
    expect(t.el.textContent).toContain("redact.cancelled_note");
  });

  describe("blur", () => {
    it("never shows blurred faces until the photo is painted, and says what it is doing", async () => {
      const t = await setup(TWO, { n: 1, total: 1 }, "blur");
      const stage = t.el.querySelector<HTMLElement>(".re-stage")!;
      // Pending: the stage keeps its place but is hidden, so no solid or half-drawn face can show.
      expect(stage.classList).toContain("is-pending");
      expect(t.el.querySelector(".re-progress")!.textContent).toContain("redact.blurring");
      expect(t.el.querySelectorAll(".re-mask.is-blur")).toHaveLength(2);
      t.el.querySelector<HTMLImageElement>(".re-photo")!.dispatchEvent(new Event("error"));
      await t.settle();
      expect(stage.classList).not.toContain("is-pending");
      expect(t.el.querySelector(".re-progress")).toBeNull();
    });

    it("has no waiting state when no face is blurred", async () => {
      const t = await setup(TWO, { n: 1, total: 1 }, "box");
      expect(t.el.querySelector(".re-stage")!.classList).not.toContain("is-pending");
      expect(t.el.querySelector(".re-progress")).toBeNull();
    });
  });

  describe("recognition check before saving", () => {
    const checkBtn = (t: Awaited<ReturnType<typeof setup>>) => t.el.querySelector<HTMLElement>(".re-check")!;
    const rows = (t: Awaited<ReturnType<typeof setup>>) => t.el.querySelectorAll(".re-checkdlg .rc-row");

    it("runs from the side panel with the boxes as they are, and shows the same check as the results screen", async () => {
      const t = await setup();
      await vi.waitFor(() => expect(checkBtn(t).hasAttribute("disabled")).toBe(false));
      checkBtn(t).click();
      await vi.waitFor(() => expect(rows(t)).toHaveLength(1));
      expect(t.backend.CheckRedaction).toHaveBeenCalledWith("s1", [expect.objectContaining({ X: 100, Y: 200, Style: "box" })]);
      const dlg = t.el.querySelector(".re-checkdlg")!;
      expect(dlg.querySelector(".rc-thumb")).not.toBeNull();
      expect(dlg.textContent).toContain("redact.check.footnote");
      expect(dlg.querySelector(".rc-stale")).toBeNull();
      // Closing and reopening with nothing changed does not run it again.
      t.el.querySelector<HTMLElement>(".re-check-back")!.click();
      await t.settle();
      expect(t.el.querySelector(".re-checkdlg")).toBeNull();
      checkBtn(t).click();
      await t.settle();
      expect(t.el.querySelector(".re-checkdlg")).not.toBeNull();
      expect(t.backend.CheckRedaction).toHaveBeenCalledTimes(1);
    });

    it("goes out of date when a box changes, and checks again on request", async () => {
      const t = await setup();
      checkBtn(t).click();
      await vi.waitFor(() => expect(rows(t)).toHaveLength(1));
      t.el.querySelector<HTMLElement>(".re-check-back")!.click();
      await t.settle();
      expect(t.el.querySelector(".re-check-stale")).toBeNull();
      await t.drag(t.el.querySelector(".re-mask")!, 20, 30, 25, 35);
      expect(t.el.querySelector(".re-check-stale")).not.toBeNull();
      checkBtn(t).click();
      await vi.waitFor(() => expect(t.backend.CheckRedaction).toHaveBeenCalledTimes(2));
      await vi.waitFor(() => expect(t.el.querySelector(".re-check-stale")).toBeNull());
    });

    it("shows the old numbers marked out of date while the user is back in the dialog after an edit", async () => {
      const t = await setup();
      checkBtn(t).click();
      await vi.waitFor(() => expect(rows(t)).toHaveLength(1));
      t.fixture.componentInstance["checkOpen"].set(false);
      await t.drag(t.el.querySelector(".re-mask")!, 20, 30, 25, 35);
      t.fixture.componentInstance["checkOpen"].set(true);
      await t.settle();
      expect(t.el.querySelector(".re-checkdlg .rc-stale")!.textContent).toContain("redact.check.stale");
      expect(rows(t)).toHaveLength(1);
      expect(t.el.querySelector(".re-check-again")).not.toBeNull();
    });

    it("compares a face with another photo using the boxes as they are, and closes with Escape", async () => {
      const t = await setup();
      checkBtn(t).click();
      await vi.waitFor(() => expect(rows(t)).toHaveLength(1));
      t.backend.CompareRedaction.mockResolvedValue({
        Cancelled: false, RefFound: true,
        Before: { Found: true, Similarity: 0.62, Match: true },
        After: { Found: true, Similarity: 0.1, Match: false },
      });
      t.el.querySelector<HTMLElement>(".re-checkdlg .rc-compare")!.click();
      await vi.waitFor(() => expect(t.backend.CompareRedaction).toHaveBeenCalledWith("s1", [expect.objectContaining({ X: 100 })], 0));
      await vi.waitFor(() => expect(t.el.querySelector(".re-checkdlg .rc-ref-result")).not.toBeNull());
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      await t.settle();
      expect(t.el.querySelector(".re-checkdlg")).toBeNull();
    });

    it("cancels a running check from the dialog and says nothing was changed", async () => {
      const t = await setup();
      let finish!: (c: RedactCheck) => void;
      t.backend.CheckRedaction.mockReturnValue(new Promise((r) => (finish = r)));
      checkBtn(t).click();
      await vi.waitFor(() => expect(t.el.querySelector(".re-checkdlg .re-viewer-busy")).not.toBeNull());
      t.el.querySelector<HTMLElement>(".re-checkdlg .sc-progress-cancel")!.click();
      await vi.waitFor(() => expect(t.backend.Cancel).toHaveBeenCalled());
      finish({ ...CHECK, Cancelled: true, Faces: [] });
      await vi.waitFor(() => expect(t.el.querySelector(".re-checkdlg")).toBeNull());
      expect(t.el.textContent).toContain("redact.cancelled_note");
    });

    it("is not offered without a box", async () => {
      const t = await setup({ Masks: [] });
      expect(t.el.querySelector(".re-check")).toBeNull();
    });
  });
});
