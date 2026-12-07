import { NgTemplateOutlet } from "@angular/common";
import { Component, DestroyRef, computed, inject, input, output, signal } from "@angular/core";
import { IonButton, IonIcon, IonProgressBar } from "@ionic/angular";
import { TranslatePipe } from "@ngx-translate/core";
import { ProgressEvent, VideoCheck, VideoVisible } from "../../models/bridge";
import { PluralPipe } from "../../pipes/plural.pipe";
import { ApiService } from "../../services/api.service";
import { LocaleService } from "../../services/locale.service";
import { percentDigits } from "../redact-check/check-model";
import { SavedFace } from "../video-redact-editor/video-redact-editor.component";

/** One person's hidden faces, summed over the parts saved. */
export interface PersonCheck {
  readonly n: number;
  readonly style: SavedFace["style"];
  readonly added: boolean;
  readonly frames: number;
  readonly found: number;
  readonly matches: number;
  readonly similarity: number;
  readonly thumbnail?: string;
}

const VISIBLE_FIRST = 6;

type CheckStatus = "running" | "done" | "cancelled" | "failed";

/** Folds the per-part results into one row per person, in face order. */
export function personChecks(faces: readonly SavedFace[], check: VideoCheck): PersonCheck[] {
  const by = new Map<number, PersonCheck>();
  faces.forEach((f, i) => {
    const c = check.Faces[i];
    if (!c) {
      return;
    }
    const p = by.get(f.n);
    by.set(f.n, {
      n: f.n,
      style: p?.style ?? f.style,
      added: p?.added ?? f.added,
      frames: (p?.frames ?? 0) + c.Frames,
      found: (p?.found ?? 0) + c.Found,
      matches: (p?.matches ?? 0) + c.Matches,
      similarity: Math.max(p?.similarity ?? 0, c.Similarity),
      thumbnail: p?.thumbnail ?? c.Thumbnail,
    });
  });
  return [...by.values()].sort((a, b) => a.n - b.n);
}

/**
 * The recognition check of a saved video. It runs once the result shows:
 * each hidden face is scored on a few frames as a recognition system would
 * see a shared copy, and the saved video is searched for faces still in
 * view. It reads the whole video, so it shows progress and can be stopped.
 */
@Component({
  selector: "app-video-check",
  imports: [IonButton, IonIcon, IonProgressBar, NgTemplateOutlet, PluralPipe, TranslatePipe],
  templateUrl: "./video-check.component.html",
  host: { class: "vc" },
})
export class VideoCheckComponent {
  readonly path = input.required<string>();
  readonly faces = input.required<readonly SavedFace[]>();
  readonly frameRate = input.required<number>();
  /** Asks the player to show a frame. */
  readonly show = output<number>();

  private readonly api = inject(ApiService);
  private readonly locale = inject(LocaleService);

  readonly status = signal<CheckStatus>("running");
  readonly percent = signal<number | null>(null);
  readonly check = signal<VideoCheck | null>(null);
  readonly showPossible = signal(false);
  readonly showAll = signal(false);

  readonly people = computed(() => {
    const c = this.check();
    return c ? personChecks(this.faces(), c) : [];
  });
  readonly visible = computed(() => this.check()?.Visible.filter((v) => v.Likely) ?? []);
  /** A long list of faces in view starts with the first few. */
  readonly shownVisible = computed(() => (this.showAll() ? this.visible() : this.visible().slice(0, VISIBLE_FIRST)));
  readonly possible = computed(() => this.check()?.Visible.filter((v) => !v.Likely) ?? []);
  readonly recognised = computed(() => this.people().filter((p) => p.matches > 0).length);
  readonly allClear = computed(() => this.status() === "done" && !this.recognised() && !this.visible().length);

  constructor() {
    const unsub = window.runtime?.EventsOn<ProgressEvent>("noppler:progress", (p) => {
      if (p.Stage === "check" && this.status() === "running") {
        this.percent.set(Math.max(0, Math.min(100, Number(p.Percent) || 0)));
      }
    });
    inject(DestroyRef).onDestroy(() => unsub?.());
    queueMicrotask(() => void this.run());
  }

  async run(): Promise<void> {
    this.status.set("running");
    this.percent.set(null);
    try {
      const c = await this.api.backend.CheckVideoSaved(this.path());
      if (c.Cancelled) {
        this.status.set("cancelled");
        return;
      }
      this.check.set(c);
      this.status.set("done");
    } catch {
      this.status.set("failed");
    }
  }

  cancel(): Promise<void> {
    return this.api.backend.Cancel().catch(() => undefined);
  }

  /** As the photo check shows it: a decimal only near the threshold. */
  pct(similarity: number): string {
    const digits = percentDigits(similarity, this.check()?.Threshold ?? 0);
    return new Intl.NumberFormat(this.locale.active(), { style: "percent", minimumFractionDigits: digits, maximumFractionDigits: digits }).format(similarity);
  }

  span(v: VideoVisible): string {
    const fps = this.frameRate();
    return `${this.clock(v.Start / fps)} - ${this.clock((v.End + 1) / fps)}`;
  }

  private clock(seconds: number): string {
    const s = Math.max(0, seconds);
    const m = Math.floor(s / 60);
    return `${m}:${this.locale.formatFixed(s - 60 * m, 1).padStart(4, "0")}`;
  }
}
