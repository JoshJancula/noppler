import { Component, DestroyRef, ElementRef, afterNextRender, effect, inject, input, signal, untracked, viewChild } from "@angular/core";
import { IonButton, IonIcon } from "@ionic/angular";
import { TranslatePipe } from "@ngx-translate/core";
import type { Map as MapLibreMap, Marker } from "maplibre-gl";
import { ApiService } from "../../services/api.service";
import { FeedbackService } from "../../services/feedback.service";
import { ThemeService } from "../../services/theme.service";
import { Coord } from "./gps";
import { MAP_STYLES, MAP_TIMEOUT_MS, MAP_WORKER, MAP_ZOOM } from "./map-style";

export type MapStatus = "loading" | "shown" | "failed";

/**
 * A map with a marker at a metadata location. It is created only when the
 * user asks to see one, loads MapLibre then, and is removed with the
 * component so its tile requests stop. When tiles cannot load, the position
 * can still be opened in the system browser.
 */
@Component({
  selector: "app-scrub-map",
  imports: [IonButton, IonIcon, TranslatePipe],
  templateUrl: "./scrub-map.component.html",
  host: { class: "sc-map", "[attr.data-status]": "status()" },
})
export class ScrubMapComponent {
  readonly coord = input.required<Coord>();

  readonly status = signal<MapStatus>("loading");

  private readonly api = inject(ApiService);
  private readonly feedback = inject(FeedbackService);
  private readonly theme = inject(ThemeService);
  private readonly canvas = viewChild.required<ElementRef<HTMLElement>>("canvas");
  private map?: MapLibreMap;
  private marker?: Marker;
  private timer?: ReturnType<typeof setTimeout>;
  private gone = false;

  constructor() {
    afterNextRender(() => void this.load());
    inject(DestroyRef).onDestroy(() => {
      this.gone = true;
      clearTimeout(this.timer);
      this.map?.remove();
    });
    effect(() => {
      const style = MAP_STYLES[this.theme.resolved()];
      untracked(() => this.map?.setStyle(style));
    });
    effect(() => {
      const { lat, lon } = this.coord();
      untracked(() => {
        this.marker?.setLngLat([lon, lat]);
        this.map?.jumpTo({ center: [lon, lat] });
      });
    });
  }

  private async load(): Promise<void> {
    this.timer = setTimeout(() => this.fail(), MAP_TIMEOUT_MS);
    try {
      const ml = await import("maplibre-gl");
      if (this.gone || this.status() === "failed") {
        return;
      }
      ml.setWorkerUrl(new URL(MAP_WORKER, document.baseURI).href);
      const { lat, lon } = this.coord();
      const el = this.canvas().nativeElement;
      const map = new ml.Map({
        container: el,
        style: MAP_STYLES[this.theme.resolved()],
        center: [lon, lat],
        zoom: MAP_ZOOM,
        // The page scrolls past the map; zoom is on the buttons and pinch.
        scrollZoom: false,
        dragRotate: false,
        pitchWithRotate: false,
        attributionControl: { compact: true },
      });
      this.map = map;
      map.addControl(new ml.NavigationControl({ showCompass: false }), "top-right");
      map.touchZoomRotate.disableRotation();
      const accent = getComputedStyle(el).getPropertyValue("--n-accent").trim();
      this.marker = new ml.Marker(accent ? { color: accent } : {}).setLngLat([lon, lat]).addTo(map);
      map.once("load", () => {
        clearTimeout(this.timer);
        if (this.status() === "loading") {
          this.status.set("shown");
        }
      });
      // A missing tile leaves a gap; only a style that can't load means no map.
      map.on("error", () => {
        if (!map.isStyleLoaded()) {
          this.fail();
        }
      });
    } catch {
      this.fail();
    }
  }

  private fail(): void {
    clearTimeout(this.timer);
    if (this.gone || this.status() === "shown") {
      return;
    }
    this.status.set("failed");
    this.map?.remove();
    this.map = undefined;
  }

  /** Links in the map's credits would navigate the app away; they stay as text. */
  keepInApp(e: Event): void {
    if ((e.target as Element | null)?.closest("a")) {
      e.preventDefault();
    }
  }

  async openInBrowser(): Promise<void> {
    const { lat, lon } = this.coord();
    try {
      await this.api.backend.OpenMap(lat, lon);
    } catch (e) {
      await this.feedback.error(e, { operation: "OpenMap", tab: "process" });
    }
  }
}
