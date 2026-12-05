import { TestBed } from "@angular/core/testing";
import { provideIonicAngular } from "@ionic/angular";
import { provideTranslateService } from "@ngx-translate/core";
import { describe, expect, it, vi } from "vitest";
import { Redaction, RedactBox, RedactSaved } from "../../../models/bridge";
import { ApiService } from "../../../services/api.service";
import { FeedbackService } from "../../../services/feedback.service";
import { RedactEditorComponent } from "../redact-editor.component";

// A 4000x3000 photo shown at 400x300: one screen pixel is ten photo pixels.
const PHOTO: Redaction = {
  SessionID: "s1",
  Name: "IMG_1.HEIC",
  Width: 4000,
  Height: 3000,
  Preview: "",
  PreviewWidth: 2560,
  PreviewHeight: 1920,
  Masks: [{ X: 100, Y: 200, Width: 300, Height: 400, Style: "box", Opacity: 1, Blur: 0.16 }],
  Detection: "suggestions",
  OutputFormat: "jpeg",
  BlurWarnBelow: 0.16,
  OpacityWarnBelow: 1,
};
const saved = (Path: string): RedactSaved => ({ Path, Preview: "", PreviewWidth: 0, PreviewHeight: 0 });
const SHOWN = { left: 0, top: 0, width: 400, height: 300, right: 400, bottom: 300, x: 0, y: 0 };

async function setup(over: Partial<Redaction> = {}, position = { n: 1, total: 1 }, defaultStyle: "box" | "blur" = "box") {
  const backend = {
    ExportRedaction: vi.fn<(id: string, masks: RedactBox[]) => Promise<RedactSaved>>(),
    CloseRedaction: vi.fn().mockResolvedValue(undefined),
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
  return { fixture, el, stage, backend, feedback, closed, done, settle, save, boxes, drag, key, click, selectFirst };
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
      { X: 100, Y: 200, Width: 300, Height: 400, Style: "box", Opacity: 1, Blur: 0.16 },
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
      Masks: [{ X: 1, Y: 2, Width: 3, Height: 4, Style: "box", Opacity: 1, Blur: 0.16 }],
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
      { X: 100, Y: 200, Width: 300, Height: 400, Style: "blur", Opacity: 1, Blur: 0.16 },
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
});
