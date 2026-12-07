import { TestBed } from "@angular/core/testing";
import { provideIonicAngular } from "@ionic/angular";
import { provideTranslateService } from "@ngx-translate/core";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiService } from "../../../services/api.service";
import { FeedbackService } from "../../../services/feedback.service";
import { ThemeService } from "../../../services/theme.service";
import { ScrubMapComponent } from "../scrub-map.component";
import { MAP_STYLES, MAP_TIMEOUT_MS } from "../map-style";

/** A stand-in for MapLibre's Map: records calls and lets a test fire its events. */
class FakeMap {
  static last: FakeMap;
  handlers = new Map<string, ((e?: unknown) => void)[]>();
  removed = false;
  isLoaded = false;
  styleLoaded = false;
  constructor(readonly opts: Record<string, unknown>) {
    FakeMap.last = this;
  }
  on(n: string, f: (e?: unknown) => void) {
    this.handlers.set(n, [...(this.handlers.get(n) ?? []), f]);
    return this;
  }
  once(n: string, f: (e?: unknown) => void) {
    return this.on(n, f);
  }
  fire(n: string, e?: unknown) {
    if (n === "load") this.isLoaded = true;
    (this.handlers.get(n) ?? []).forEach((f) => f(e));
  }
  loaded() {
    return this.isLoaded;
  }
  isStyleLoaded() {
    return this.styleLoaded;
  }
  addControl() {}
  touchZoomRotate = { disableRotation() {} };
  setStyle = vi.fn();
  jumpTo = vi.fn();
  remove() {
    this.removed = true;
  }
}

const setWorkerUrl = vi.fn();
vi.mock("maplibre-gl", () => ({
  Map: FakeMap,
  NavigationControl: class {},
  Marker: class {
    setLngLat() {
      return this;
    }
    addTo() {
      return this;
    }
  },
  setWorkerUrl: (u: string) => setWorkerUrl(u),
}));

async function setup() {
  const backend = { OpenMap: vi.fn().mockResolvedValue(undefined) };
  const feedback = { error: vi.fn().mockResolvedValue(undefined) };
  TestBed.configureTestingModule({
    imports: [ScrubMapComponent],
    providers: [
      provideIonicAngular({ mode: "ios" }),
      provideTranslateService({ fallbackLang: "en", lang: "en" }),
      { provide: ApiService, useValue: { backend } },
      { provide: FeedbackService, useValue: feedback },
    ],
  });
  const fixture = TestBed.createComponent(ScrubMapComponent);
  fixture.componentRef.setInput("coord", { lat: 48.8584, lon: 2.2945 });
  fixture.detectChanges();
  await vi.waitFor(() => expect(FakeMap.last?.opts["center"]).toEqual([2.2945, 48.8584]));
  const el = fixture.nativeElement as HTMLElement;
  const settle = async () => {
    fixture.detectChanges();
    await fixture.whenStable();
  };
  return { fixture, cmp: fixture.componentInstance, el, backend, feedback, map: FakeMap.last, settle };
}

describe("ScrubMapComponent", () => {
  beforeEach(() => {
    FakeMap.last = undefined as unknown as FakeMap;
    document.documentElement.setAttribute("data-theme", "light");
  });
  afterEach(() => {
    vi.useRealTimers();
    TestBed.resetTestingModule();
  });

  it("loads MapLibre with its worker from the app, at the position, and shows the map once loaded", async () => {
    const t = await setup();
    expect(setWorkerUrl).toHaveBeenCalledWith(expect.stringMatching(/\/maplibre\/maplibre-gl-worker\.mjs$/));
    expect(t.map.opts["style"]).toBe(MAP_STYLES.light);
    expect(t.map.opts["scrollZoom"]).toBe(false);
    expect(t.cmp.status()).toBe("loading");
    expect(t.el.textContent).toContain("scrub.map.loading");
    t.map.fire("load");
    await t.settle();
    expect(t.cmp.status()).toBe("shown");
    // A tile failing after the map loaded does not take it away.
    t.map.fire("error", { error: new Error("tile") });
    expect(t.cmp.status()).toBe("shown");
    t.fixture.destroy();
    expect(t.map.removed).toBe(true);
  });

  it("offers the browser when the map fails before loading", async () => {
    const t = await setup();
    t.map.fire("error", { error: new Error("style") });
    await t.settle();
    expect(t.cmp.status()).toBe("failed");
    expect(t.map.removed).toBe(true);
    expect(t.el.textContent).toContain("scrub.map.failed");
    const open = [...t.el.querySelectorAll<HTMLElement>("ion-button")].filter((b) => b.textContent?.includes("scrub.map.open_browser"));
    expect(open.length).toBe(1);
    open[0].click();
    await vi.waitFor(() => expect(t.backend.OpenMap).toHaveBeenCalledWith(48.8584, 2.2945));
  });

  it("keeps the map when only a tile fails to load", async () => {
    const t = await setup();
    t.map.styleLoaded = true;
    t.map.fire("error", { error: new Error("tile"), sourceId: "openmaptiles" });
    await t.settle();
    expect(t.cmp.status()).toBe("loading");
    expect(t.map.removed).toBe(false);
    t.map.fire("load");
    await t.settle();
    expect(t.cmp.status()).toBe("shown");
  });

  it("gives up when the map takes too long", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const t = await setup();
    vi.advanceTimersByTime(MAP_TIMEOUT_MS + 1);
    expect(t.cmp.status()).toBe("failed");
  });

  it("follows the theme and keeps credit links from navigating the app", async () => {
    const t = await setup();
    t.map.fire("load");
    TestBed.inject(ThemeService).resolved.set("dark");
    await t.settle();
    expect(t.map.setStyle).toHaveBeenLastCalledWith(MAP_STYLES.dark);
    const link = document.createElement("a");
    link.href = "https://openstreetmap.org/copyright";
    t.el.querySelector(".sc-map-canvas")!.appendChild(link);
    const click = new MouseEvent("click", { bubbles: true, cancelable: true });
    link.dispatchEvent(click);
    expect(click.defaultPrevented).toBe(true);
  });

  it("reports a failure to open the browser", async () => {
    const t = await setup();
    t.backend.OpenMap.mockRejectedValueOnce(new Error("nope"));
    await t.cmp.openInBrowser();
    expect(t.feedback.error).toHaveBeenCalled();
  });
});
