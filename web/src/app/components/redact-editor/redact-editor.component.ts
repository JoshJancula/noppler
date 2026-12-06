import {
  Component,
  DestroyRef,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  linkedSignal,
  output,
  signal,
  untracked,
  viewChild,
} from "@angular/core";
import { IonButton, IonIcon, IonProgressBar } from "@ionic/angular";
import { TranslatePipe, TranslateService } from "@ngx-translate/core";
import { CloakPreview, ProgressEvent, Redaction, RedactBox, RedactLevelId, RedactSaved, RedactStyle, RefCheck } from "../../models/bridge";
import { ModalDialogDirective } from "./modal-dialog.directive";
import { CheckState } from "../redact-check/check-model";
import { RedactCheckComponent } from "../redact-check/redact-check.component";
import { PluralPipe } from "../../pipes/plural.pipe";
import { ApiService } from "../../services/api.service";
import { FeedbackService } from "../../services/feedback.service";
import {
  Corner,
  Geometry,
  Mask,
  MaskHistory,
  PhotoSize,
  boxFromFields,
  boxFromPoints,
  centredBox,
  commit,
  moveBox,
  redo,
  resizeBox,
  sameMasks,
  screenStep,
  startHistory,
  toPhoto,
  undo,
  zoomIn,
  zoomOut,
} from "./mask-model";

type BoxField = keyof Geometry;

/** A pointer gesture in progress on the photo. */
type Drag =
  | { kind: "draw"; startX: number; startY: number; clientX: number; clientY: number }
  | { kind: "move"; id: number; startX: number; startY: number; from: RedactBox }
  | { kind: "resize"; id: number; corner: Corner; from: RedactBox };

const CORNERS: readonly Corner[] = ["nw", "ne", "sw", "se"];

const FIELDS: readonly { key: BoxField; label: string }[] = [
  { key: "X", label: "redact.field.left" },
  { key: "Y", label: "redact.field.top" },
  { key: "Width", label: "redact.field.width" },
  { key: "Height", label: "redact.field.height" },
];

/** Screen pixels a press must travel before it draws a box instead of deselecting. */
const DRAW_THRESHOLD_PX = 3;

/** Quiet time after the last change to a cloak box before asking Go whether a face is in it. */
const CLOAK_CHECK_DELAY_MS = 300;

/** The level a new cloak box starts at, when it is on offer. */
const DEFAULT_LEVEL: RedactLevelId = "standard";

/** Where a cloak box stands on whether a face the cloak can work on is inside it. */
type CloakCheck = "pending" | "ok" | "noface";

interface CloakTarget {
  readonly id: number;
  /** Geometry of the box when it was asked about; a moved box has a new key. */
  readonly key: string;
  readonly box: RedactBox;
}

const sameTargets = (a: readonly CloakTarget[], b: readonly CloakTarget[]): boolean =>
  a.length === b.length && a.every((t, i) => t.id === b[i].id && t.key === b[i].key);

const DETECTION_KEYS = {
  suggestions: "redact.detect.suggestions",
  none: "redact.detect.none",
  unavailable: "redact.detect.unavailable",
} as const;

function geometryKey(b: Geometry): string {
  return `${b.X},${b.Y},${b.Width},${b.Height}`;
}

/** What a computed cloak depends on: where the box is, its level, its faint blur and its pattern. */
function previewKey(b: RedactBox): string {
  return `${geometryKey(b)},${b.Level},${b.FaintBlur},${b.Variant}`;
}

/** A computed cloak of one box, and the settings it was computed for. */
interface CloakResult {
  readonly key: string;
  readonly data: CloakPreview;
}

/** How much faster three cloaks at a time run than one at a time, for the time estimate. */
const PARALLEL_SPEEDUP = 1.8;

/**
 * Reviews and corrects the boxes over one opened photo, then saves a copy
 * through Go. The page steps it through several photos by changing the
 * redaction input. Box positions are integer photo pixels; the preview is for
 * display only.
 */
@Component({
  selector: "app-redact-editor",
  imports: [IonButton, IonIcon, IonProgressBar, ModalDialogDirective, PluralPipe, RedactCheckComponent, TranslatePipe],
  templateUrl: "./redact-editor.component.html",
  host: {
    class: "re",
    "(document:keydown)": "handleKey($event)",
  },
})
export class RedactEditorComponent {
  private readonly api = inject(ApiService);
  private readonly feedback = inject(FeedbackService);
  private readonly translate = inject(TranslateService);

  readonly redaction = input.required<Redaction>();
  /** The style suggested and new boxes start with; each box can change it. */
  readonly defaultStyle = input<RedactStyle>("box");
  /** Where this photo is in the list being reviewed. */
  readonly position = input<{ n: number; total: number }>({ n: 1, total: 1 });
  /** Emitted after this photo was saved (with the copy) or skipped (null). */
  readonly done = output<RedactSaved | null>();
  /** Emitted when the user leaves the editor (after confirming if needed). */
  readonly closed = output<void>();

  private readonly stage = viewChild.required<ElementRef<HTMLElement>>("stage");

  private nextId = 0;
  /** The suggestions as opened, in the default style. Ids are handed out once per opened photo. */
  private readonly opened = computed<readonly Mask[]>(() =>
    (this.redaction().Masks ?? []).map((box) => ({ id: this.nextId++, box: this.styled(box) })),
  );
  private readonly history = linkedSignal<readonly Mask[], MaskHistory>({
    source: this.opened,
    computation: (masks) => startHistory(masks),
  });
  /** The masks as last saved (or as opened), to tell whether there are edits to lose. */
  private readonly saved = linkedSignal<readonly Mask[]>(() => this.opened());
  private drag: Drag | null = null;

  /** A mask being moved or resized, shown before the gesture is committed. */
  private readonly live = signal<Mask | null>(null);
  protected readonly draft = signal<Geometry | null>(null);
  /**
   * Masks whose effect is hidden in the preview only, by id. Hiding is not an
   * edit: it is not in undo history and never changes what is saved. It
   * resets for each photo.
   */
  private readonly hidden = linkedSignal<Redaction, ReadonlySet<number>>({
    source: this.redaction,
    computation: () => new Set(),
  });
  protected readonly selectedId = linkedSignal<Redaction, number | null>({
    source: this.redaction,
    computation: () => null,
  });
  protected readonly zoom = linkedSignal<Redaction, number>({ source: this.redaction, computation: () => 1 });
  protected readonly corners = CORNERS;
  protected readonly fields = FIELDS;
  /** True while a save is in flight; the page's Save button reads it. */
  readonly saving = signal(false);
  /** True while cloaks are being computed (a preview, a pattern, or a batch). */
  protected readonly cloaking = signal(false);
  /** Edits are locked while Go works on a save or a cloak. */
  protected readonly locked = computed(() => this.saving() || this.cloaking());
  /** Computed cloaks by box id, each with the settings it was computed for. */
  protected readonly cloaked = linkedSignal<Redaction, ReadonlyMap<number, CloakResult>>({
    source: this.redaction,
    computation: () => new Map(),
  });
  /** The box shown in the viewer, and whether it is open. */
  private readonly viewerId = signal<number | null>(null);
  protected readonly preview = computed(() => {
    const id = this.viewerId();
    const r = id === null ? undefined : this.cloaked().get(id);
    return r ? { id, ...r } : null;
  });
  protected readonly viewerOpen = signal(false);
  /** Cloak boxes with a current result, in box order: the faces the viewer steps through. */
  protected readonly viewerFaces = computed(() =>
    this.shown()
      .filter((s) => s.cloakState === "done" || s.mask.id === this.viewerId())
      .map((s) => s.mask),
  );
  protected readonly viewerIndex = computed(() => this.viewerFaces().findIndex((m) => m.id === this.viewerId()));
  protected readonly viewerMask = computed(() => this.history().present.find((m) => m.id === this.viewerId()) ?? null);
  /**
   * True from opening a photo with blurred faces until the photo is decoded
   * and painted, so the stage is revealed with every blur in place and never
   * shows a placeholder first.
   */
  protected readonly blurPending = linkedSignal<readonly Mask[], boolean>({
    source: this.opened,
    computation: (masks) => masks.some((m) => m.box.Style === "blur"),
  });
  protected readonly blurCount = computed(() => this.opened().filter((m) => m.box.Style === "blur").length);
  /** The recognition check dialog: its result, the boxes it was run for, and whether it is open. */
  protected readonly checkResult = linkedSignal<Redaction, { state: CheckState; key: string } | null>({
    source: this.redaction,
    computation: () => null,
  });
  protected readonly checkOpen = signal(false);
  /** The boxes as they are now, to tell a check from before an edit. */
  private readonly boxesKey = computed(() => JSON.stringify(this.history().present.map((m) => m.box)));
  protected readonly checkStale = computed(() => {
    const r = this.checkResult();
    return !!r && r.state.status === "ready" && r.key !== this.boxesKey();
  });
  protected readonly canCheck = computed(() => this.masks().length > 0 && !this.locked() && !this.cloakUnresolved());
  /** The face comparison the check component runs, against the boxes as they are now. */
  protected readonly compareFace = (faceIndex: number): Promise<RefCheck> =>
    this.api.backend.CompareRedaction(this.redaction().SessionID, this.history().present.map((m) => ({ ...m.box })), faceIndex);
  /** The "we found N faces" question, asked once when the photo opens ready to cloak. */
  protected readonly askCloak = linkedSignal<Redaction, boolean>({
    source: this.redaction,
    computation: (r) =>
      this.defaultStyle() === "cloak" && this.levels().length > 0 && (r.Masks?.length ?? 0) > 0,
  });
  /** What the viewer's stage shows: the before/after wipe, or the magnified change. */
  protected readonly viewerMode = signal<"compare" | "change">("compare");
  /** Where the wipe divider stands, in percent from the left. */
  protected readonly wipe = signal(50);
  /** While held, the stage shows the whole original. */
  protected readonly holdingBefore = signal(false);
  private wiping = false;
  /** Face being cloaked while saving, from the progress events; null before the first one. */
  protected readonly cloakProgress = signal<{ item: number; items: number; percent: number } | null>(null);
  /** A short note kept after a save was cancelled. */
  protected readonly cancelledNote = signal(false);
  /** Faces found (or not) per cloak box id, for the geometry asked about. */
  private readonly checks = linkedSignal<Redaction, ReadonlyMap<number, { key: string; ok: boolean }>>({
    source: this.redaction,
    computation: () => new Map(),
  });

  protected readonly photo = computed<PhotoSize>(() => ({
    width: this.redaction().Width,
    height: this.redaction().Height,
  }));
  protected readonly masks = computed(() => {
    const live = this.live();
    const present = this.history().present;
    return live ? present.map((m) => (m.id === live.id ? live : m)) : present;
  });
  /** Masks and the draft as percentages of the photo, so zoom and window size never move them. */
  protected readonly shown = computed(() =>
    this.masks().map((m) => {
      const rect = this.percent(m.box);
      return {
        mask: m,
        rect,
        selected: m.id === this.selectedId(),
        hidden: this.hidden().has(m.id),
        cloak: m.box.Style === "cloak",
        // The faint blur of a cloak box previews like the blur style.
        // A computed cloak shows its own result, so only a pending one previews the faint blur.
        blur: m.box.Style === "blur" || (m.box.Style === "cloak" && m.box.FaintBlur && !this.cloakDone(m)),
        cloakState: m.box.Style !== "cloak" ? ("none" as const) : this.cloakDone(m) ? ("done" as const) : ("todo" as const),
        overlay: this.overlayOf(m),
        // Blur sigma in % of the stage width (the stage is a size container).
        blurCqw: (m.box.Style === "cloak" ? this.redaction().FaintBlur : m.box.Blur) * rect.width,
        weak: this.weak(m.box),
        check: this.checkOf(m),
      };
    }),
  );
  protected readonly shownDraft = computed(() => {
    const d = this.draft();
    return d ? this.percent(d) : null;
  });
  /** Styles on offer: cloak only when Go sent at least one level. */
  protected readonly styles = computed<readonly RedactStyle[]>(() =>
    this.levels().length ? ["box", "blur", "cloak"] : ["box", "blur"],
  );
  /** A cloak saves the photo at the sharing size, so the note only applies to larger photos. */
  protected readonly sharingResize = computed(() => {
    const r = this.redaction();
    return r.SharingEdge > 0 && Math.max(r.Width, r.Height) > r.SharingEdge;
  });
  protected readonly levels = computed(() => this.redaction().Levels ?? []);
  /** Cloak boxes of the saved state, with where they are. */
  private readonly cloakTargets = computed(
    () =>
      this.history()
        .present.filter((m) => m.box.Style === "cloak")
        .map<CloakTarget>((m) => ({ id: m.id, key: geometryKey(m.box), box: m.box })),
    { equal: sameTargets },
  );
  /** Cloak boxes with no result for their current settings, and not known to lack a face. */
  protected readonly cloakTodo = computed(() =>
    this.shown()
      .filter((s) => s.cloakState === "todo" && s.check !== "noface")
      .map((s) => s.mask),
  );
  /** What the "found N faces" dialog offers: how many, and about how long cloaking them all takes. */
  protected readonly askInfo = computed(() => {
    const masks = this.history().present.filter((m) => m.box.Style === "cloak");
    const total = masks.reduce((sum, m) => sum + this.estimateSeconds(m), 0);
    return { count: masks.length, seconds: Math.ceil(total / PARALLEL_SPEEDUP) };
  });
  protected readonly selected = computed(
    () => this.masks().find((m) => m.id === this.selectedId()) ?? null,
  );
  /** True when at least one current mask shows its effect in the preview. */
  protected readonly anyShown = computed(() => this.masks().some((m) => !this.hidden().has(m.id)));
  /** True when at least one current mask is hidden in the preview. */
  protected readonly anyHidden = computed(() => this.masks().some((m) => this.hidden().has(m.id)));
  protected readonly canUndo = computed(() => this.history().past.length > 0);
  protected readonly canRedo = computed(() => this.history().future.length > 0);
  /** True while a cloak box has no face or has not been looked at yet; Save waits. */
  protected readonly cloakUnresolved = computed(() => this.shown().some((s) => s.cloak && s.check !== "ok"));
  protected readonly hasCloak = computed(() => this.history().present.some((m) => m.box.Style === "cloak"));
  readonly canSave = computed(() => this.masks().length > 0 && !this.locked() && !this.cloakUnresolved());
  protected readonly dirty = computed(() => !sameMasks(this.history().present, this.saved()));
  protected readonly previewSrc = computed(() => `data:image/jpeg;base64,${this.redaction().Preview}`);
  protected readonly aspect = computed(() => this.photo().width / this.photo().height);
  protected readonly detectionKey = computed(() => DETECTION_KEYS[this.redaction().Detection]);
  protected readonly heic = computed(() => /\.(heic|heif)$/i.test(this.redaction().Name));
  protected readonly zoomMaxed = computed(() => this.zoom() >= 8);
  protected readonly zoomFit = computed(() => this.zoom() <= 1);
  protected readonly multiple = computed(() => this.position().total > 1);

  constructor() {
    const destroy = inject(DestroyRef);
    destroy.onDestroy(() => {
      void this.api.backend.CloseRedaction(this.redaction().SessionID).catch(() => undefined);
    });
    const unsub = window.runtime?.EventsOn<ProgressEvent>("noppler:progress", (p) => {
      if (p.Stage === "cloak" && this.locked()) {
        this.cloakProgress.set({
          item: p.Item,
          items: p.Items,
          percent: Math.max(0, Math.min(100, Number(p.Percent) || 0)),
        });
      }
    });
    destroy.onDestroy(() => unsub?.());

    // Ask Go about each cloak box once it stops changing.
    effect((onCleanup) => {
      const targets = this.cloakTargets();
      const sessionID = this.redaction().SessionID;
      const todo = untracked(() => targets.filter((t) => this.checks().get(t.id)?.key !== t.key));
      if (!todo.length) {
        return;
      }
      const timer = setTimeout(() => void this.checkCloaks(sessionID, todo), CLOAK_CHECK_DELAY_MS);
      onCleanup(() => clearTimeout(timer));
    });
  }

  /** A new box in the default style at the default strength. */
  private styled(g: Geometry): RedactBox {
    const base = { ...g, Opacity: 1, Blur: this.redaction().BlurWarnBelow };
    const style = this.defaultStyle();
    if (style === "cloak" && this.levels().length) {
      return { ...base, ...this.cloakFields(style) };
    }
    return { ...base, Style: style === "cloak" ? "box" : style, Level: "", FaintBlur: false, Variant: 0 };
  }

  /** The style and its cloak fields: the starting level for a cloak, none otherwise. */
  private cloakFields(style: RedactStyle): Pick<RedactBox, "Style" | "Level" | "FaintBlur" | "Variant"> {
    const levels = this.levels();
    const level = levels.find((l) => l.ID === DEFAULT_LEVEL) ?? levels[0];
    return { Style: style, Level: style === "cloak" && level ? level.ID : "", FaintBlur: false, Variant: 0 };
  }

  /** The photo is decoded; two frames later the blurs are painted and the stage can be shown. */
  protected async photoReady(img: HTMLImageElement | null): Promise<void> {
    if (!this.blurPending()) {
      return;
    }
    try {
      await img?.decode?.();
    } catch {
      /* a photo that cannot be decoded is shown as it is */
    }
    requestAnimationFrame(() => requestAnimationFrame(() => this.blurPending.set(false)));
  }

  /** Whether a cloak box has a result for exactly its current settings. */
  private cloakDone(m: Mask): boolean {
    return this.cloaked().get(m.id)?.key === previewKey(m.box);
  }

  /** The computed face crop drawn over the photo, as percentages of it. */
  private overlayOf(m: Mask): { src: string; left: number; top: number; width: number; height: number } | null {
    const r = this.cloaked().get(m.id);
    if (m.box.Style !== "cloak" || !r || r.key !== previewKey(m.box)) {
      return null;
    }
    const { width: Width, height: Height } = this.photo();
    return {
      src: `data:image/jpeg;base64,${r.data.After}`,
      left: (r.data.X / Width) * 100,
      top: (r.data.Y / Height) * 100,
      width: (r.data.Width / Width) * 100,
      height: (r.data.Height / Height) * 100,
    };
  }

  /** Below the measured thresholds recognition could likely still match the face. */
  private weak(b: RedactBox): boolean {
    const r = this.redaction();
    switch (b.Style) {
      case "blur":
        return b.Blur < r.BlurWarnBelow;
      case "box":
        return b.Opacity < r.OpacityWarnBelow;
      case "cloak":
        return false;
    }
  }

  private checkOf(m: Mask): CloakCheck {
    const c = this.checks().get(m.id);
    if (!c || c.key !== geometryKey(m.box)) {
      return "pending";
    }
    return c.ok ? "ok" : "noface";
  }

  /** Records whether each box holds a face. A failed check leaves the verdict to the save. */
  private async checkCloaks(sessionID: string, targets: readonly CloakTarget[]): Promise<void> {
    let found: boolean[];
    try {
      found = await this.api.backend.CheckCloak(sessionID, targets.map((t) => ({ ...t.box })));
    } catch (e) {
      found = targets.map(() => true);
      await this.feedback.error(e, { operation: "CheckCloak", tab: "process" });
    }
    if (sessionID !== this.redaction().SessionID) {
      return;
    }
    this.checks.update((prev) => {
      const next = new Map(prev);
      targets.forEach((t, i) => next.set(t.id, { key: t.key, ok: found[i] !== false }));
      return next;
    });
  }

  /** Shows or hides one mask's effect in the preview. */
  protected toggleHidden(id: number): void {
    this.hidden.update((h) => {
      const next = new Set(h);
      if (!next.delete(id)) {
        next.add(id);
      }
      return next;
    });
  }

  /** Hides every mask in the preview while any is shown; otherwise shows them all. */
  protected toggleAllHidden(): void {
    this.hidden.set(this.anyShown() ? new Set(this.masks().map((m) => m.id)) : new Set());
  }

  protected setStyle(mask: Mask, style: RedactStyle): void {
    if (!this.locked() && mask.box.Style !== style) {
      this.replaceBox(mask.id, { ...mask.box, ...this.cloakFields(style) });
    }
  }

  protected setLevel(mask: Mask, level: RedactLevelId): void {
    if (!this.locked() && mask.box.Level !== level) {
      this.replaceBox(mask.id, { ...mask.box, Level: level });
    }
  }

  protected toggleFaintBlur(mask: Mask): void {
    if (!this.locked()) {
      this.replaceBox(mask.id, { ...mask.box, FaintBlur: !mask.box.FaintBlur });
    }
  }

  /** Applies the opacity or blur slider of one mask. */
  protected setStrength(mask: Mask, event: Event): void {
    const v = (event.target as HTMLInputElement).valueAsNumber;
    if (this.locked() || !Number.isFinite(v)) {
      return;
    }
    const box = mask.box.Style === "blur" ? { ...mask.box, Blur: v } : { ...mask.box, Opacity: v };
    this.replaceBox(mask.id, box);
  }

  private replaceBox(id: number, box: RedactBox): void {
    this.apply(this.history().present.map((m) => (m.id === id ? { ...m, box } : m)));
  }

  private percent(b: Geometry): { left: number; top: number; width: number; height: number } {
    const { width, height } = this.photo();
    return {
      left: (b.X / width) * 100,
      top: (b.Y / height) * 100,
      width: (b.Width / width) * 100,
      height: (b.Height / height) * 100,
    };
  }

  private apply(next: readonly Mask[]): void {
    this.cancelledNote.set(false);
    this.history.update((h) => commit(h, next));
  }

  protected select(id: number | null): void {
    this.selectedId.set(id);
  }

  protected addMask(): void {
    if (this.locked()) {
      return;
    }
    const mask = { id: this.nextId++, box: this.styled(centredBox(this.photo())) };
    this.apply([...this.history().present, mask]);
    this.selectedId.set(mask.id);
  }

  protected deleteMask(id: number): void {
    if (this.locked()) {
      return;
    }
    this.apply(this.history().present.filter((m) => m.id !== id));
    if (this.selectedId() === id) {
      this.selectedId.set(null);
    }
    // A box restored by undo comes back visible.
    if (this.hidden().has(id)) {
      this.toggleHidden(id);
    }
  }

  protected undo(): void {
    if (!this.locked()) {
      this.history.update(undo);
    }
  }

  protected redo(): void {
    if (!this.locked()) {
      this.history.update(redo);
    }
  }

  protected zoomIn(): void {
    this.zoom.update(zoomIn);
  }

  protected zoomOut(): void {
    this.zoom.update(zoomOut);
  }

  protected zoomToFit(): void {
    this.zoom.set(1);
  }

  /** Applies a typed number field to one mask. */
  protected setField(mask: Mask, field: BoxField, event: Event): void {
    const el = event.target as HTMLInputElement;
    const b = { ...mask.box, [field]: el.valueAsNumber };
    const g = boxFromFields(b.X, b.Y, b.Width, b.Height, this.photo());
    if (!g || this.locked()) {
      el.value = String(mask.box[field]);
      return;
    }
    this.replaceBox(mask.id, { ...mask.box, ...g });
    el.value = String(g[field]);
  }

  private point(e: PointerEvent): { x: number; y: number } {
    return toPhoto(e.clientX, e.clientY, this.stage().nativeElement.getBoundingClientRect(), this.photo());
  }

  protected startDraw(e: PointerEvent): void {
    if (this.locked() || e.button !== 0) {
      return;
    }
    const p = this.point(e);
    this.drag = { kind: "draw", startX: p.x, startY: p.y, clientX: e.clientX, clientY: e.clientY };
    this.capture(e);
    e.preventDefault();
  }

  protected startMove(e: PointerEvent, mask: Mask): void {
    if (this.locked() || e.button !== 0) {
      return;
    }
    e.stopPropagation();
    e.preventDefault();
    this.selectedId.set(mask.id);
    const p = this.point(e);
    this.drag = { kind: "move", id: mask.id, startX: p.x, startY: p.y, from: mask.box };
    this.capture(e);
  }

  protected startResize(e: PointerEvent, mask: Mask, corner: Corner): void {
    if (this.locked() || e.button !== 0) {
      return;
    }
    e.stopPropagation();
    e.preventDefault();
    this.drag = { kind: "resize", id: mask.id, corner, from: mask.box };
    this.capture(e);
  }

  /** Keeps receiving the gesture's events when the pointer leaves the photo. */
  private capture(e: PointerEvent): void {
    try {
      this.stage().nativeElement.setPointerCapture?.(e.pointerId);
    } catch {
      // A synthetic or already-released pointer cannot be captured; the
      // gesture still works while the pointer stays over the photo.
    }
  }

  protected trackPointer(e: PointerEvent): void {
    const d = this.drag;
    if (!d) {
      return;
    }
    const p = this.point(e);
    switch (d.kind) {
      case "draw":
        if (Math.hypot(e.clientX - d.clientX, e.clientY - d.clientY) >= DRAW_THRESHOLD_PX) {
          this.draft.set(boxFromPoints(d.startX, d.startY, p.x, p.y, this.photo()));
        }
        break;
      case "move":
        this.live.set({ id: d.id, box: moveBox(d.from, p.x - d.startX, p.y - d.startY, this.photo()) });
        break;
      case "resize":
        this.live.set({ id: d.id, box: resizeBox(d.from, d.corner, p.x, p.y, this.photo()) });
        break;
    }
  }

  protected endPointer(): void {
    const d = this.drag;
    this.drag = null;
    if (!d) {
      return;
    }
    if (d.kind === "draw") {
      const box = this.draft();
      this.draft.set(null);
      if (!box) {
        this.selectedId.set(null);
        return;
      }
      const mask = { id: this.nextId++, box: this.styled(box) };
      this.apply([...this.history().present, mask]);
      this.selectedId.set(mask.id);
      return;
    }
    const live = this.live();
    this.live.set(null);
    if (live) {
      this.apply(this.history().present.map((m) => (m.id === live.id ? live : m)));
    }
  }

  /** Keyboard shortcuts. Ignored while typing in a field or a dialog is open. */
  handleKey(e: KeyboardEvent): void {
    // The viewer and the question own the keyboard while they are open.
    if (this.viewerOpen() || this.askCloak() || this.checkOpen()) {
      if (e.key === "Escape") {
        if (this.viewerOpen()) {
          this.closeViewer();
        } else if (this.checkOpen()) {
          void this.closeCheck();
        }
      }
      return;
    }
    const target = e.target as HTMLElement | null;
    // Closed inline modals stay in the page with .overlay-hidden; only a shown one blocks shortcuts.
    if (target?.closest?.("input, textarea, select, ion-modal") || document.querySelector("ion-modal:not(.overlay-hidden)")) {
      return;
    }
    const mod = e.ctrlKey || e.metaKey;
    const key = e.key.toLowerCase();
    if (mod && (key === "z" || key === "y")) {
      e.preventDefault();
      if (key === "y" || e.shiftKey) {
        this.redo();
      } else {
        this.undo();
      }
      return;
    }
    if (mod && (key === "+" || key === "=")) {
      e.preventDefault();
      this.zoomIn();
      return;
    }
    if (mod && key === "-") {
      e.preventDefault();
      this.zoomOut();
      return;
    }
    if (mod && key === "0") {
      e.preventDefault();
      this.zoomToFit();
      return;
    }
    if (mod) {
      return;
    }
    if (key === "escape") {
      this.selectedId.set(null);
      return;
    }
    const sel = this.selected();
    if (!sel || this.locked()) {
      return;
    }
    if (key === "delete" || key === "backspace") {
      e.preventDefault();
      this.deleteMask(sel.id);
      return;
    }
    const dirs: Record<string, [number, number]> = {
      arrowleft: [-1, 0],
      arrowright: [1, 0],
      arrowup: [0, -1],
      arrowdown: [0, 1],
    };
    const dir = dirs[key];
    if (!dir) {
      return;
    }
    e.preventDefault();
    const step =
      screenStep(this.stage().nativeElement.getBoundingClientRect().width, this.photo()) * (e.shiftKey ? 10 : 1);
    const box = moveBox(sel.box, dir[0] * step, dir[1] * step, this.photo());
    this.apply(this.history().present.map((m) => (m.id === sel.id ? { ...m, box } : m)));
  }

  /** Saves a copy with the current boxes. Edits are locked until Go answers. */
  async save(): Promise<void> {
    if (!this.canSave()) {
      return;
    }
    const todo = this.cloakTodo();
    if (todo.length && !(await this.runCloak(todo))) {
      return;
    }
    if (this.cloakTodo().length) {
      return;
    }
    const present = this.history().present;
    const boxes = present.map((m) => ({ ...m.box }));
    this.cancelledNote.set(false);
    this.cloakProgress.set(null);
    this.saving.set(true);
    try {
      const saved = await this.api.backend.ExportRedaction(this.redaction().SessionID, boxes);
      if (saved?.Cancelled) {
        this.cancelledNote.set(true);
      } else if (saved?.Path) {
        this.saved.set(present);
        const file = saved.Path.replace(/\\/g, "/").split("/").pop() ?? saved.Path;
        void this.feedback.success(this.translate.instant("redact.saved", { file }));
        this.done.emit(saved);
      }
    } catch (e) {
      await this.feedback.error(e, { operation: "ExportRedaction", tab: "process" });
    } finally {
      this.saving.set(false);
      this.cloakProgress.set(null);
    }
  }

  protected readonly round = Math.round;

  protected estimateSeconds(m: Mask): number {
    return this.levels().find((l) => l.ID === m.box.Level)?.EstimateSeconds ?? 0;
  }

  /** Photo pixels to sharing-copy pixels, which is the scale of the preview crops. */
  protected readonly previewScale = computed(() => {
    const r = this.redaction();
    const long = Math.max(r.Width, r.Height);
    return r.SharingEdge > 0 && long > r.SharingEdge ? r.SharingEdge / long : 1;
  });

  /** Computes cloak boxes together, three at a time; false when cancelled, failed or a box has no result. */
  private async runCloak(masks: readonly Mask[]): Promise<boolean> {
    const sessionID = this.redaction().SessionID;
    this.cancelledNote.set(false);
    this.cloakProgress.set(null);
    this.cloaking.set(true);
    try {
      const res = await this.api.backend.CloakBoxes(sessionID, masks.map((m) => ({ ...m.box })));
      if (res.Cancelled) {
        this.cancelledNote.set(true);
        return false;
      }
      if (sessionID !== this.redaction().SessionID) {
        return false;
      }
      let ok = true;
      masks.forEach((m, i) => {
        const r = res.Results[i];
        if (r && !r.Reason) {
          this.storeCloak(m, r.Preview);
        } else {
          ok = false;
          // A box that cannot be cloaked is reported like one with no face in it.
          this.checks.update((prev) => new Map(prev).set(m.id, { key: geometryKey(m.box), ok: false }));
        }
      });
      return ok;
    } catch (e) {
      await this.feedback.error(e, { operation: "CloakBoxes", tab: "process" });
      return false;
    } finally {
      this.cloaking.set(false);
      this.cloakProgress.set(null);
    }
  }

  private storeCloak(m: Mask, data: CloakPreview): void {
    this.cloaked.update((c) => new Map(c).set(m.id, { key: previewKey(m.box), data }));
  }

  /** Cloaks every cloak box that has no result for its current settings; never one that has. */
  protected async cloakAll(): Promise<void> {
    const todo = this.cloakTodo();
    if (!this.locked() && todo.length) {
      await this.runCloak(todo);
    }
  }

  /** The "found N faces" question: cloak them all now, or review the boxes first. */
  protected async answerAsk(cloakNow: boolean): Promise<void> {
    this.askCloak.set(false);
    if (cloakNow) {
      await this.cloakAll();
    }
  }

  /** Computes one box (the engine answers a repeat from its cache); optionally opens the viewer on it. */
  private async computeOne(m: Mask, open: boolean): Promise<void> {
    if (this.locked() || this.checkOf(m) !== "ok") {
      return;
    }
    if (this.cloakDone(m)) {
      this.showViewer(m.id, open);
      return;
    }
    this.cancelledNote.set(false);
    this.cloakProgress.set(null);
    this.cloaking.set(true);
    try {
      const data = await this.api.backend.PreviewCloak(this.redaction().SessionID, { ...m.box });
      if (data?.Cancelled) {
        this.cancelledNote.set(true);
      } else if (data) {
        this.storeCloak(m, data);
        this.showViewer(m.id, open);
      }
    } catch (e) {
      await this.feedback.error(e, { operation: "PreviewCloak", tab: "process" });
    } finally {
      this.cloaking.set(false);
      this.cloakProgress.set(null);
    }
  }

  private showViewer(id: number, open: boolean): void {
    if (open) {
      this.viewerId.set(id);
      this.holdingBefore.set(false);
      this.viewerMode.set("compare");
      this.wipe.set(50);
      this.viewerOpen.set(true);
    }
  }

  /** Opens this box's cloak in the before/after viewer, computing it first if needed. */
  protected previewCloak(m: Mask): Promise<void> {
    return this.computeOne(m, true);
  }

  /** The same strength with a different pattern, computed for this box only. */
  protected async anotherPattern(m: Mask): Promise<void> {
    if (this.locked() || this.checkOf(m) !== "ok") {
      return;
    }
    this.replaceBox(m.id, { ...m.box, Variant: m.box.Variant + 1 });
    const next = this.history().present.find((x) => x.id === m.id);
    if (next) {
      await this.computeOne(next, false);
    }
  }

  protected openViewer(): void {
    this.viewerOpen.set(true);
  }

  protected closeViewer(): void {
    this.viewerOpen.set(false);
  }

  /** Opens the recognition check, running it first unless a current result is in hand. */
  protected async openCheck(): Promise<void> {
    if (!this.canCheck()) {
      return;
    }
    this.checkOpen.set(true);
    const r = this.checkResult();
    if (!r || r.state.status !== "ready" || r.key !== this.boxesKey()) {
      await this.runCheck();
    }
  }

  /** Renders what a save would write (cloaks come from the cache) and scores each face against it. */
  protected async runCheck(): Promise<void> {
    if (this.cloaking()) {
      return;
    }
    const sessionID = this.redaction().SessionID;
    const key = this.boxesKey();
    const boxes = this.history().present.map((m) => ({ ...m.box }));
    this.cancelledNote.set(false);
    this.cloakProgress.set(null);
    this.cloaking.set(true);
    this.checkResult.set({ state: { status: "loading" }, key });
    try {
      const check = await this.api.backend.CheckRedaction(sessionID, boxes);
      if (sessionID !== this.redaction().SessionID) {
        return;
      }
      if (check.Cancelled) {
        this.checkResult.set(null);
        this.checkOpen.set(false);
        this.cancelledNote.set(true);
      } else {
        this.checkResult.set({ state: { status: "ready", check }, key });
      }
    } catch (e) {
      this.checkResult.set({ state: { status: "failed" }, key });
      await this.feedback.error(e, { operation: "CheckRedaction", tab: "process" });
    } finally {
      this.cloaking.set(false);
      this.cloakProgress.set(null);
    }
  }

  /** Back to editing: closes the dialog (a running check is cancelled first). */
  protected async closeCheck(): Promise<void> {
    if (this.cloaking()) {
      await this.cancelSave();
      return;
    }
    this.checkOpen.set(false);
  }

  /** Steps the viewer to the previous (-1) or next (1) cloaked face. */
  protected stepFace(delta: number): void {
    const faces = this.viewerFaces();
    const next = faces[this.viewerIndex() + delta];
    if (next) {
      this.viewerId.set(next.id);
      this.holdingBefore.set(false);
    }
  }

  /** Moves the wipe divider by the pointer, while the primary button is down on the stage. */
  protected wipeFromPointer(e: PointerEvent, type: "down" | "move" | "up"): void {
    if (type === "up") {
      this.wiping = false;
      return;
    }
    if (type === "down") {
      this.wiping = true;
      (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
    }
    if (!this.wiping) {
      return;
    }
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    if (rect.width > 0) {
      this.wipe.set(Math.max(0, Math.min(100, ((e.clientX - rect.left) / rect.width) * 100)));
    }
  }

  /** Arrow keys move the divider by 5%, Home and End send it to either side. */
  protected wipeKey(e: KeyboardEvent): void {
    const step = e.shiftKey ? 20 : 5;
    const moves: Record<string, number> = { ArrowLeft: -step, ArrowDown: -step, ArrowRight: step, ArrowUp: step };
    if (e.key in moves) {
      this.wipe.update((w) => Math.max(0, Math.min(100, w + moves[e.key])));
    } else if (e.key === "Home") {
      this.wipe.set(0);
    } else if (e.key === "End") {
      this.wipe.set(100);
    } else {
      return;
    }
    e.preventDefault();
  }

  /** Natural size of a crop in the sharing copy, which is the size it will be posted at. */
  protected readonly viewerSize = computed(() => {
    const p = this.preview();
    const k = this.previewScale();
    return p ? { w: Math.round(p.data.Width * k), h: Math.round(p.data.Height * k) } : { w: 1, h: 1 };
  });

  /** Another pattern for the face in the viewer, computed while the viewer stays open. */
  protected async viewerAnother(): Promise<void> {
    const m = this.viewerMask();
    if (m) {
      await this.anotherPattern(m);
    }
  }

  /** Stops a save or preview in progress; Go answers the pending call with Cancelled. */
  protected async cancelSave(): Promise<void> {
    try {
      await this.api.backend.Cancel();
    } catch (e) {
      await this.feedback.error(e, { operation: "Cancel", tab: "process" });
    }
  }

  /**
   * Whether the user may leave now. Asks first when boxes changed since the
   * photo was opened or last saved. Never while a save is running.
   */
  async confirmLeave(confirmKey = "redact.leave_confirm"): Promise<boolean> {
    if (this.locked()) {
      return false;
    }
    if (!this.dirty()) {
      return true;
    }
    return this.feedback.confirm({
      header: this.translate.instant("redact.leave_title"),
      message: this.translate.instant("redact.leave_body"),
      confirmText: this.translate.instant(confirmKey),
      cancelText: this.translate.instant("process.cancel"),
    });
  }

  /** Moves on to the next photo without saving this one. */
  protected async skip(): Promise<void> {
    if (await this.confirmLeave("redact.skip")) {
      this.done.emit(null);
    }
  }

  protected async leave(): Promise<void> {
    if (await this.confirmLeave()) {
      this.closed.emit();
    }
  }
}
