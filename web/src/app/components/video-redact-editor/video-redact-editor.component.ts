import { NgTemplateOutlet } from "@angular/common";
import {
  Component,
  DestroyRef,
  afterNextRender,
  afterRenderEffect,
  ElementRef,
  computed,
  effect,
  Injector,
  inject,
  input,
  output,
  signal,
  viewChild,
} from "@angular/core";
import { IonButton, IonIcon, IonProgressBar } from "@ionic/angular";
import { TranslatePipe, TranslateService } from "@ngx-translate/core";
import { ProgressEvent, RedactStyle, VideoFace, VideoRedaction, VideoSaved } from "../../models/bridge";
import { PluralPipe } from "../../pipes/plural.pipe";
import { ApiService } from "../../services/api.service";
import { FeedbackService } from "../../services/feedback.service";
import { LocaleService } from "../../services/locale.service";
import {
  FrameBox,
  Person,
  ReviewTrack,
  VideoStyle,
  addTrack,
  boxAt,
  deleteTrack,
  frameAt,
  initialTracks,
  people,
  separate,
  setKey,
  setRange,
  timeOf,
  updatePerson,
} from "./video-model";

/** A face as saved, in the order sent to Go: its number in the review and how it was hidden. */
export interface SavedFace {
  readonly n: number;
  readonly style: VideoStyle;
  readonly added: boolean;
}

/** A save, with the faces it hid, for the result and its check. */
export interface SavedVideo {
  readonly saved: VideoSaved;
  readonly faces: readonly SavedFace[];
}

/** A box being drawn, in video pixels. */
interface Draw {
  readonly x0: number;
  readonly y0: number;
  readonly x1: number;
  readonly y1: number;
}

/** Video pixels a drawn box must reach on both sides to count. */
const MIN_BOX = 8;

/** Pixel blocks across a blurred face in the live preview; the saved blur is smoother. */
const PREVIEW_BLOCKS = 6;

/** How the video is shown: as it will be saved, or with outlines so the faces under the boxes show. */
export type VideoView = "result" | "outlines";

/**
 * Reviews the faces found in one video: plays a small copy with the boxes
 * drawn on, lists each face on a timeline, and lets the user remove faces,
 * change their style, move where they start and end, and add faces the
 * detector missed.
 */
@Component({
  selector: "app-video-redact-editor",
  imports: [IonButton, IonIcon, IonProgressBar, NgTemplateOutlet, PluralPipe, TranslatePipe],
  templateUrl: "./video-redact-editor.component.html",
  host: {
    class: "re rv",
    "(document:keydown)": "handleKey($event)",
  },
})
export class VideoRedactEditorComponent {
  private readonly api = inject(ApiService);
  private readonly feedback = inject(FeedbackService);
  private readonly translate = inject(TranslateService);
  private readonly locale = inject(LocaleService);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly injector = inject(Injector);

  readonly video = input.required<VideoRedaction>();
  /** The style faces start with; the cloak is photo-only, so it starts as blur. */
  readonly defaultStyle = input<RedactStyle>("box");
  /** False while the page shows the saved result; the editor keeps its state but ignores keys. */
  readonly active = input(true);
  /** Emitted when the user leaves (after confirming). The page closes the session. */
  readonly closed = output<void>();
  /** Emitted after a save, to show the result. */
  readonly saved = output<SavedVideo>();

  private readonly player = viewChild.required<ElementRef<HTMLVideoElement>>("player");
  private readonly overlay = viewChild.required<ElementRef<HTMLCanvasElement>>("overlay");

  readonly styles: readonly VideoStyle[] = ["box", "blur"];
  readonly views: readonly VideoView[] = ["result", "outlines"];

  readonly tracks = signal<readonly ReviewTrack[]>([]);
  private readonly past = signal<readonly (readonly ReviewTrack[])[]>([]);
  private readonly future = signal<readonly (readonly ReviewTrack[])[]>([]);
  readonly frame = signal(0);
  readonly playing = signal(false);
  readonly selectedId = signal<number | null>(null);
  readonly view = signal<VideoView>("result");
  /** Drawing a new face: the next drag on the video adds one. */
  readonly adding = signal(false);
  private readonly draw = signal<Draw | null>(null);
  /** The preview copy could not be played. */
  readonly playError = signal(false);
  /** A save is running; editing waits for it. */
  readonly saving = signal(false);
  /** Percent of the save done, once Go reports it. */
  readonly saveProgress = signal<number | null>(null);
  /** Where the last save went. */
  readonly savedPath = signal("");
  /** The faces as last saved, so leaving without changes does not ask. */
  private readonly savedTracks = signal<readonly ReviewTrack[] | null>(null);
  readonly savedName = computed(() => this.savedPath().split(/[\\/]/).pop() ?? "");
  readonly canSave = computed(() => this.hasFaces() && !this.saving());

  readonly startStyle = computed<VideoStyle>(() => (this.defaultStyle() === "box" ? "box" : "blur"));
  readonly aspect = computed(() => this.video().Width / this.video().Height);
  readonly selected = computed(() => this.tracks().find((t) => t.id === this.selectedId()) ?? null);
  readonly canUndo = computed(() => this.past().length > 0);
  readonly canRedo = computed(() => this.future().length > 0);
  /** One row per person; possible faces are listed apart, folded away. */
  readonly people = computed(() => people(this.tracks()));
  readonly listed = computed(() => this.people().filter((p) => !p.possible));
  readonly possiblePeople = computed(() => this.people().filter((p) => p.possible));
  readonly showPossible = signal(false);
  readonly selectedPerson = computed(() => {
    const t = this.selected();
    return t ? (this.people().find((p) => p.key === t.person) ?? null) : null;
  });
  readonly found = computed(() => this.listed().filter((p) => p.kind === "found").length);
  readonly toCheck = computed(() => this.people().filter((p) => p.review).length);
  /** Possible faces still turned off. */
  readonly possibleOff = computed(() => this.possiblePeople().filter((p) => p.removed).length);
  readonly hasFaces = computed(() => this.tracks().some((t) => !t.removed));
  /** Faces on the current frame, for the screen reader status. */
  readonly onFrame = computed(() => {
    const f = this.frame();
    const v = this.video();
    return this.tracks().filter((t) => boxAt(t, f, v.Tracks) !== null).length;
  });
  /** The selected face is one the user added and covers the current frame, or could be extended to it. */
  readonly canPlace = computed(() => this.selected()?.kind === "added" && !this.playing());
  readonly timeLabel = computed(() => `${this.clock(this.frame() / this.video().FrameRate)} / ${this.clock(this.video().DurationSec)}`);

  private rvfc = 0;

  constructor() {
    effect(() => {
      const v = this.video();
      this.tracks.set(initialTracks(v.Tracks, this.startStyle()));
      this.past.set([]);
      this.future.set([]);
      this.selectedId.set(null);
      this.frame.set(0);
    });
    // Redraw when anything drawn changes; playback redraws on each frame.
    afterRenderEffect(() => {
      this.tracks();
      this.selectedId();
      this.view();
      this.draw();
      this.frame();
      this.paint();
    });
    // Keep the selected person's row in view in the scrolling list.
    afterRenderEffect(() => {
      if (this.selected()?.person !== undefined) {
        this.host.nativeElement.querySelector(".rv-row.is-selected")?.scrollIntoView?.({ block: "nearest" });
      }
    });
    const unsub = window.runtime?.EventsOn<ProgressEvent>("noppler:progress", (p) => {
      if (p.Stage === "render" && this.saving()) {
        this.saveProgress.set(Math.max(0, Math.min(100, Number(p.Percent) || 0)));
      }
    });
    inject(DestroyRef).onDestroy(() => {
      unsub?.();
      this.stopFrameLoop();
    });
  }

  /** Percent of the timeline where frame f starts. */
  pos(f: number): number {
    return (100 * f) / Math.max(1, this.video().Frames);
  }

  trackLabel(t: ReviewTrack): string {
    const n = this.people().find((p) => p.key === t.person)?.n ?? t.id;
    return this.translate.instant(t.kind === "added" ? "video.track_added" : "video.track", { n });
  }

  trackTime(t: ReviewTrack): string {
    const fps = this.video().FrameRate;
    return `${this.clock(t.start / fps)} - ${this.clock((t.end + 1) / fps)}`;
  }

  private clock(seconds: number): string {
    const s = Math.max(0, seconds);
    const m = Math.floor(s / 60);
    const rest = this.locale.formatFixed(s - 60 * m, 1).padStart(4, "0");
    return `${m}:${rest}`;
  }

  // Playback

  togglePlay(): void {
    const v = this.player().nativeElement;
    if (v.paused) {
      this.adding.set(false);
      void v.play().catch(() => this.playError.set(true));
    } else {
      v.pause();
    }
  }

  onPlay(): void {
    this.playing.set(true);
    this.startFrameLoop();
  }

  onPause(): void {
    this.playing.set(false);
    this.stopFrameLoop();
    this.syncFrame();
  }

  onSeeked(): void {
    this.syncFrame();
  }

  onLoaded(): void {
    this.playError.set(false);
    this.seek(this.frame());
  }

  step(by: number): void {
    const v = this.player().nativeElement;
    v.pause();
    this.seek(this.frame() + by);
  }

  /** Shows frame f, paused or not. */
  seek(f: number): void {
    const n = Math.min(this.video().Frames - 1, Math.max(0, Math.round(f)));
    this.frame.set(n);
    const v = this.player().nativeElement;
    v.currentTime = timeOf(n, this.video().FrameRate);
  }

  onScrub(e: Event): void {
    this.seek(Number((e.target as HTMLInputElement).value));
  }

  /** A click on the timeline seeks to where it landed. */
  seekTimeline(e: MouseEvent, el: HTMLElement): void {
    const r = el.getBoundingClientRect();
    if (r.width <= 0) {
      return;
    }
    const frac = (e.clientX - r.left) / r.width;
    this.seek(frac * this.video().Frames);
  }

  private syncFrame(): void {
    const v = this.player().nativeElement;
    this.frame.set(frameAt(v.currentTime, this.video().FrameRate, this.video().Frames));
  }

  private startFrameLoop(): void {
    const v = this.player().nativeElement as HTMLVideoElement & {
      requestVideoFrameCallback?: (cb: (now: number, meta: { mediaTime: number }) => void) => number;
    };
    const tick = (seconds: number) => {
      this.frame.set(frameAt(seconds, this.video().FrameRate, this.video().Frames));
      if (this.playing()) {
        schedule();
      }
    };
    const schedule = () => {
      this.rvfc = v.requestVideoFrameCallback
        ? v.requestVideoFrameCallback((_, meta) => tick(meta.mediaTime))
        : requestAnimationFrame(() => tick(v.currentTime));
    };
    schedule();
  }

  private stopFrameLoop(): void {
    const v = this.player().nativeElement as HTMLVideoElement & { cancelVideoFrameCallback?: (h: number) => void };
    if (v.cancelVideoFrameCallback) {
      v.cancelVideoFrameCallback(this.rvfc);
    } else {
      cancelAnimationFrame(this.rvfc);
    }
  }

  // Drawing

  private paint(): void {
    const canvas = this.overlay().nativeElement;
    const ctx = canvas.getContext("2d");
    if (!ctx) {
      return;
    }
    const v = this.video();
    const k = canvas.width / v.Width;
    ctx.clearRect(0, 0, canvas.width, canvas.height);
    const css = getComputedStyle(this.host.nativeElement);
    const colour = (name: string) => css.getPropertyValue(name).trim() || "#000";
    const solid = colour("--n-redact-solid");
    const edge = colour("--n-redact-edge");
    const warn = colour("--n-warn-text");
    const accent = colour("--n-accent");
    const f = this.frame();
    const player = this.player().nativeElement;
    const outlines = this.view() === "outlines";
    const numbers = new Map(this.people().map((p) => [p.key, p.n]));
    // Tags are sized in CSS pixels so they read the same at any video size.
    const px = canvas.width / (canvas.clientWidth || canvas.width);
    const tags: { n: number; x: number; y: number; fill: string }[] = [];
    for (const t of this.tracks()) {
      const selected = t.person === this.selected()?.person;
      // Turned-off faces show dashed in Outlines, so they can be found and turned on.
      const b = boxAt(t, f, v.Tracks, outlines || selected);
      if (!b) {
        continue;
      }
      if (t.removed) {
        ctx.lineWidth = selected ? 3 : 2;
        ctx.strokeStyle = selected ? accent : edge;
        ctx.setLineDash([6, 4]);
        ctx.strokeRect(b.x * k + 1, b.y * k + 1, Math.max(0, b.w * k - 2), Math.max(0, b.h * k - 2));
        ctx.setLineDash([]);
        tags.push({ n: numbers.get(t.person) ?? 0, x: b.x * k, y: b.y * k, fill: selected ? accent : edge });
        continue;
      }
      const x = b.x * k;
      const y = b.y * k;
      const w = b.w * k;
      const h = b.h * k;
      if (this.view() === "result") {
        if (t.style === "box") {
          ctx.fillStyle = solid;
          ctx.fillRect(x, y, w, h);
        } else {
          this.pixelate(ctx, player, x, y, w, h, canvas.width / player.videoWidth || 1, colour("--n-redact-fill"));
        }
      }
      const stroke = selected ? accent : t.review ? warn : edge;
      if (outlines || selected) {
        ctx.lineWidth = selected ? 3 : 2;
        ctx.strokeStyle = stroke;
        ctx.strokeRect(x + 1, y + 1, Math.max(0, w - 2), Math.max(0, h - 2));
      }
      tags.push({ n: numbers.get(t.person) ?? 0, x, y, fill: stroke });
    }
    // Each face's number from the list, drawn last so no box covers one.
    this.drawTags(ctx, tags, px, solid);
    const d = this.draw();
    if (d) {
      ctx.lineWidth = 2;
      ctx.strokeStyle = accent;
      ctx.setLineDash([6, 4]);
      ctx.strokeRect(Math.min(d.x0, d.x1) * k, Math.min(d.y0, d.y1) * k, Math.abs(d.x1 - d.x0) * k, Math.abs(d.y1 - d.y0) * k);
      ctx.setLineDash([]);
    }
  }

  /** Number tags above each box's top-left corner, or inside it at the top of the video. */
  private drawTags(ctx: CanvasRenderingContext2D, tags: readonly { n: number; x: number; y: number; fill: string }[], px: number, ink: string): void {
    const size = 12 * px;
    const pad = 4 * px;
    ctx.font = `600 ${size}px system-ui, sans-serif`;
    ctx.textBaseline = "middle";
    ctx.textAlign = "center";
    for (const tag of tags) {
      const text = String(tag.n);
      const h = size + pad;
      const w = Math.max(h, ctx.measureText(text).width + 2 * pad);
      const y = tag.y - h >= 0 ? tag.y - h : tag.y;
      ctx.fillStyle = tag.fill;
      ctx.fillRect(tag.x, y, w, h);
      ctx.fillStyle = ink;
      ctx.fillText(text, tag.x + w / 2, y + h / 2);
    }
    ctx.textAlign = "start";
  }

  /** A blur stand-in: the region drawn at a few blocks across, then scaled back up smoothly. */
  private pixelate(
    ctx: CanvasRenderingContext2D,
    src: HTMLVideoElement,
    x: number,
    y: number,
    w: number,
    h: number,
    scale: number,
    fallback: string,
  ): void {
    // Before the first frame has loaded there is nothing to blur; cover it.
    if (!src.videoWidth || w < 2 || h < 2) {
      ctx.fillStyle = fallback;
      ctx.fillRect(x, y, w, h);
      return;
    }
    const bw = PREVIEW_BLOCKS;
    const bh = Math.max(1, Math.round((PREVIEW_BLOCKS * h) / w));
    const tmp = (this.scratch ??= document.createElement("canvas"));
    tmp.width = bw;
    tmp.height = bh;
    const t = tmp.getContext("2d");
    if (!t) {
      return;
    }
    t.drawImage(src, x / scale, y / scale, w / scale, h / scale, 0, 0, bw, bh);
    ctx.imageSmoothingEnabled = true;
    ctx.drawImage(tmp, 0, 0, bw, bh, x, y, w, h);
  }

  private scratch?: HTMLCanvasElement;

  /** Pointer position in video pixels, clamped to the frame. */
  private toVideo(e: PointerEvent): { x: number; y: number } {
    const r = this.overlay().nativeElement.getBoundingClientRect();
    const v = this.video();
    const x = ((e.clientX - r.left) / Math.max(1, r.width)) * v.Width;
    const y = ((e.clientY - r.top) / Math.max(1, r.height)) * v.Height;
    return { x: Math.min(v.Width, Math.max(0, x)), y: Math.min(v.Height, Math.max(0, y)) };
  }

  startDraw(e: PointerEvent): void {
    if (this.playing() || !(this.adding() || this.canPlace())) {
      this.selectAt(e);
      return;
    }
    (e.target as HTMLElement).setPointerCapture?.(e.pointerId);
    const p = this.toVideo(e);
    this.draw.set({ x0: p.x, y0: p.y, x1: p.x, y1: p.y });
  }

  moveDraw(e: PointerEvent): void {
    const d = this.draw();
    if (d) {
      const p = this.toVideo(e);
      this.draw.set({ ...d, x1: p.x, y1: p.y });
    }
  }

  endDraw(): void {
    const d = this.draw();
    this.draw.set(null);
    if (!d) {
      return;
    }
    const box: FrameBox = {
      x: Math.round(Math.min(d.x0, d.x1)),
      y: Math.round(Math.min(d.y0, d.y1)),
      w: Math.round(Math.abs(d.x1 - d.x0)),
      h: Math.round(Math.abs(d.y1 - d.y0)),
    };
    if (box.w < MIN_BOX || box.h < MIN_BOX) {
      return;
    }
    const v = this.video();
    const sel = this.selected();
    if (this.adding()) {
      const next = addTrack(this.tracks(), this.frame(), box, v.Frames, v.FrameRate, this.startStyle());
      this.commit(next);
      this.selectedId.set(next[next.length - 1].id);
      this.adding.set(false);
    } else if (sel?.kind === "added") {
      this.commit(setKey(this.tracks(), sel.id, this.frame(), box));
    }
  }

  /** A click on the video selects the face under it, the smallest when several overlap. */
  private selectAt(e: PointerEvent): void {
    const p = this.toVideo(e);
    const v = this.video();
    const hits = this.tracks()
      .map((t) => ({ t, b: boxAt(t, this.frame(), v.Tracks, this.view() === "outlines") }))
      .filter((h): h is { t: ReviewTrack; b: FrameBox } => !!h.b && p.x >= h.b.x && p.x <= h.b.x + h.b.w && p.y >= h.b.y && p.y <= h.b.y + h.b.h)
      .sort((a, b) => a.b.w * a.b.h - b.b.w * b.b.h);
    this.selectedId.set(hits[0]?.t.id ?? null);
  }

  // Editing

  startAdding(): void {
    this.player().nativeElement.pause();
    this.adding.update((a) => !a);
  }

  /** Opens or folds the possible faces; opening brings them into view. */
  togglePossible(): void {
    this.showPossible.update((v) => !v);
    if (this.showPossible()) {
      afterNextRender(
        () => {
          const list = this.host.nativeElement.querySelector(".rv-timeline");
          const fold = list?.querySelector(".rv-row-fold");
          if (list && fold) {
            list.scrollTop += fold.getBoundingClientRect().top - list.getBoundingClientRect().top;
          }
        },
        { injector: this.injector },
      );
    }
  }

  /** Selects a person: their part at the current frame, or the next one, or the last. */
  selectPerson(p: Person): void {
    const f = this.frame();
    this.select(p.tracks.find((t) => f <= t.end) ?? p.tracks[p.tracks.length - 1]);
  }

  /** A click on a person's timeline: go there and select the part nearest it. */
  seekPerson(e: MouseEvent, lane: HTMLElement, p: Person): void {
    this.seekTimeline(e, lane);
    const f = this.frame();
    const dist = (t: ReviewTrack) => (f < t.start ? t.start - f : f > t.end ? f - t.end : 0);
    this.selectedId.set([...p.tracks].sort((a, b) => dist(a) - dist(b))[0].id);
  }

  select(t: ReviewTrack): void {
    if (t.possible) {
      this.showPossible.set(true);
    }
    this.selectedId.set(t.id);
    if (this.frame() < t.start || this.frame() > t.end) {
      this.player().nativeElement.pause();
      this.seek(t.start);
    }
  }

  /** Style, Remove and Restore apply to every part of the person. */
  setStyle(t: ReviewTrack, style: VideoStyle): void {
    if (t.style !== style) {
      this.commit(updatePerson(this.tracks(), t.person, { style }));
    }
  }

  toggleRemoved(t: ReviewTrack): void {
    this.commit(updatePerson(this.tracks(), t.person, { removed: !t.removed }));
  }

  remove(t: ReviewTrack): void {
    if (t.kind === "added") {
      this.commit(deleteTrack(this.tracks(), t.id));
      this.selectedId.set(null);
    } else if (!t.removed) {
      this.toggleRemoved(t);
    }
  }

  /** Splits the selected part off when grouping joined two people. */
  separate(t: ReviewTrack): void {
    this.commit(separate(this.tracks(), t.id));
  }

  setEdge(t: ReviewTrack, edge: "start" | "end"): void {
    this.player().nativeElement.pause();
    this.commit(setRange(this.tracks(), t.id, edge, this.frame()));
  }

  undo(): void {
    const p = this.past();
    if (!p.length) {
      return;
    }
    this.future.update((f) => [this.tracks(), ...f]);
    this.tracks.set(p[p.length - 1]);
    this.past.set(p.slice(0, -1));
  }

  redo(): void {
    const f = this.future();
    if (!f.length) {
      return;
    }
    this.past.update((p) => [...p, this.tracks()]);
    this.tracks.set(f[0]);
    this.future.set(f.slice(1));
  }

  private commit(next: readonly ReviewTrack[]): void {
    if (this.saving()) {
      return;
    }
    this.past.update((p) => [...p, this.tracks()]);
    this.future.set([]);
    this.tracks.set(next);
  }

  handleKey(e: KeyboardEvent): void {
    if (this.saving() || !this.active()) {
      return;
    }
    const target = e.target as HTMLElement | null;
    if (target?.closest("input, textarea, select, [contenteditable], dialog")) {
      return;
    }
    const mod = e.metaKey || e.ctrlKey;
    if (mod && e.key.toLowerCase() === "z") {
      e.preventDefault();
      if (e.shiftKey) {
        this.redo();
      } else {
        this.undo();
      }
      return;
    }
    switch (e.key) {
      case " ":
        e.preventDefault();
        this.togglePlay();
        break;
      case "ArrowLeft":
        e.preventDefault();
        this.step(e.shiftKey ? -Math.round(this.video().FrameRate) : -1);
        break;
      case "ArrowRight":
        e.preventDefault();
        this.step(e.shiftKey ? Math.round(this.video().FrameRate) : 1);
        break;
      case "Escape":
        this.adding.set(false);
        this.draw.set(null);
        break;
      case "Delete":
      case "Backspace": {
        const t = this.selected();
        if (t) {
          e.preventDefault();
          this.remove(t);
        }
        break;
      }
    }
  }

  /** The faces as Go takes them: everything not removed, in video pixels. */
  faces(): VideoFace[] {
    const v = this.video();
    return this.tracks()
      .filter((t) => !t.removed)
      .map((t) => ({
        Track: t.kind === "found" ? (t.source ?? -1) : -1,
        Keys: (t.keys ?? []).map((k) => {
          const x = Math.min(Math.max(0, k.box.x), v.Width - 1);
          const y = Math.min(Math.max(0, k.box.y), v.Height - 1);
          return { Frame: k.frame, X: x, Y: y, Width: Math.max(1, Math.min(k.box.w, v.Width - x)), Height: Math.max(1, Math.min(k.box.h, v.Height - y)) };
        }),
        Start: t.start,
        End: t.end,
        Style: t.style,
      }));
  }

  /** Writes the redacted copy; Go asks where, shows progress, and never replaces a file. */
  async save(): Promise<void> {
    if (!this.canSave()) {
      return;
    }
    this.player().nativeElement.pause();
    this.adding.set(false);
    this.saving.set(true);
    this.saveProgress.set(null);
    const tracks = this.tracks();
    const numbers = new Map(this.people().map((p) => [p.key, p.n]));
    const labels = tracks.filter((t) => !t.removed).map((t) => ({ n: numbers.get(t.person) ?? t.id, style: t.style, added: t.kind === "added" }));
    try {
      const r = await this.api.backend.SaveVideoRedaction(this.video().SessionID, this.faces());
      if (r.Path) {
        this.savedPath.set(r.Path);
        this.savedTracks.set(tracks);
        this.saved.emit({ saved: r, faces: labels });
      }
    } catch (e) {
      await this.feedback.error(e, { operation: "SaveVideoRedaction", tab: "process" });
    } finally {
      this.saving.set(false);
      this.saveProgress.set(null);
    }
  }

  cancelSave(): Promise<void> {
    return this.api.backend.Cancel().catch(() => undefined);
  }

  reveal(): Promise<void> {
    return this.api.backend.RevealPath(this.savedPath()).catch((e) => this.feedback.error(e, { operation: "RevealPath", tab: "process" }));
  }

  /** Leaving throws away the scan, which takes minutes to redo, so it asks unless what is on screen was just saved. */
  async confirmLeave(): Promise<boolean> {
    if (this.saving()) {
      return false;
    }
    if (this.savedTracks() === this.tracks()) {
      return true;
    }
    return this.feedback.confirm({
      header: this.translate.instant("video.leave_title"),
      message: this.translate.instant("video.leave_body"),
      confirmText: this.translate.instant("redact.leave_confirm"),
      cancelText: this.translate.instant("process.cancel"),
    });
  }

  protected async leave(): Promise<void> {
    if (await this.confirmLeave()) {
      this.closed.emit();
    }
  }
}
