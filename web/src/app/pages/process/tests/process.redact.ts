import { TestBed } from "@angular/core/testing";
import { provideIonicAngular } from "@ionic/angular";
import { provideTranslateService } from "@ngx-translate/core";
import { describe, expect, it, vi } from "vitest";
import { FileItem, RedactSaved, Redaction } from "../../../models/bridge";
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
  };
}

const saved = (Path: string): RedactSaved => ({ Path, Preview: "AAAA", PreviewWidth: 40, PreviewHeight: 30 });

async function setup(files: string[]) {
  const picked: FileItem[] = files.map((Input) => ({ Input, Output: "" }));
  const backend = {
    ListHistory: vi.fn().mockResolvedValue([]),
    SelectFiles: vi.fn().mockResolvedValue(picked),
    OpenRedaction: vi.fn(async (i: number) => photo(i)),
    CloseRedaction: vi.fn().mockResolvedValue(undefined),
    RevealPath: vi.fn().mockResolvedValue(undefined),
    ExportRedaction: vi.fn().mockResolvedValue(saved("/a/one_redacted.jpg")),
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
});
