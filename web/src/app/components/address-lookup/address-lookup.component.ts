import { Component, inject, input, signal } from "@angular/core";
import { IonButton, IonIcon } from "@ionic/angular";
import { TranslatePipe } from "@ngx-translate/core";
import { ApiService } from "../../services/api.service";
import { Coord } from "../scrub-map/gps";

type LookupState =
  | { kind: "idle" }
  | { kind: "loading" }
  | { kind: "found"; lines: string[] }
  | { kind: "none" }
  | { kind: "failed"; message: string };

/**
 * Looks up the street address at a position, only when the user clicks.
 * The lookup sends the exact position to Photon, so the button says so
 * before it is pressed. The map toggle is projected into the same row, and
 * one note says what either button sends before it is pressed.
 */
@Component({
  selector: "app-address-lookup",
  imports: [IonButton, IonIcon, TranslatePipe],
  templateUrl: "./address-lookup.component.html",
  host: { class: "sc-address" },
})
export class AddressLookupComponent {
  readonly coord = input.required<Coord>();
  /** True while the Show map button beside this one is closed; its disclosure joins this one. */
  readonly mapClosed = input(false);
  readonly state = signal<LookupState>({ kind: "idle" });

  private readonly api = inject(ApiService);

  async lookup(): Promise<void> {
    if (this.state().kind === "loading") {
      return;
    }
    this.state.set({ kind: "loading" });
    const { lat, lon } = this.coord();
    try {
      const a = await this.api.backend.LookupAddress(lat, lon);
      this.state.set(a.Found ? { kind: "found", lines: a.Lines } : { kind: "none" });
    } catch (e) {
      this.state.set({ kind: "failed", message: e instanceof Error ? e.message : String(e) });
    }
  }
}
