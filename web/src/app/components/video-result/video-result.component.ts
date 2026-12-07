import { Component, ElementRef, computed, input, signal, viewChild } from "@angular/core";
import { TranslatePipe } from "@ngx-translate/core";

/** How the result shows the video, as for photos. */
export type VideoResultView = "redacted" | "original" | "side";

/** Seconds the original may drift from the saved copy, side by side, before it is pulled back. */
const MAX_DRIFT = 0.15;

/**
 * Plays a saved redacted video beside, or instead of, the original. Side by
 * side the saved copy has the controls and the original follows it, muted.
 */
@Component({
  selector: "app-video-result",
  imports: [TranslatePipe],
  templateUrl: "./video-result.component.html",
  host: { class: "vr" },
})
export class VideoResultComponent {
  /** Plays the saved file. */
  readonly savedUrl = input.required<string>();
  /** Plays the review copy of the original. */
  readonly originalUrl = input.required<string>();
  readonly width = input.required<number>();
  readonly height = input.required<number>();

  readonly views: readonly VideoResultView[] = ["redacted", "original", "side"];
  readonly view = signal<VideoResultView>("redacted");
  readonly savedError = signal(false);
  readonly aspect = computed(() => this.width() / this.height());

  private readonly saved = viewChild<ElementRef<HTMLVideoElement>>("saved");
  private readonly original = viewChild<ElementRef<HTMLVideoElement>>("original");

  /** Switches view, keeping the place in the video. */
  setView(v: VideoResultView): void {
    if (v === this.view()) {
      return;
    }
    const from = this.view() === "original" ? this.original() : this.saved();
    const at = from?.nativeElement.currentTime ?? 0;
    from?.nativeElement.pause();
    this.view.set(v);
    // The players that show next are the same elements; set both.
    for (const el of [this.saved(), this.original()]) {
      if (el) {
        el.nativeElement.currentTime = at;
      }
    }
  }

  /** Shows frame f of both videos, paused, for a face the check points at. */
  seek(f: number, fps: number): void {
    const at = (f + 0.5) / fps;
    for (const el of [this.saved(), this.original()]) {
      if (el) {
        el.nativeElement.pause();
        el.nativeElement.currentTime = at;
      }
    }
    this.saved()?.nativeElement.scrollIntoView?.({ block: "nearest" });
  }

  /** Side by side, the original follows the saved copy. */
  follow(): void {
    if (this.view() !== "side") {
      return;
    }
    const s = this.saved()?.nativeElement;
    const o = this.original()?.nativeElement;
    if (!s || !o) {
      return;
    }
    if (Math.abs(o.currentTime - s.currentTime) > MAX_DRIFT) {
      o.currentTime = s.currentTime;
    }
    o.playbackRate = s.playbackRate;
    if (s.paused && !o.paused) {
      o.pause();
    } else if (!s.paused && o.paused) {
      void o.play().catch(() => undefined);
    }
  }
}
