import {
  Component,
  DestroyRef,
  ElementRef,
  computed,
  inject,
  input,
  linkedSignal,
  output,
  signal,
  viewChild,
} from "@angular/core";
import { IonButton, IonIcon } from "@ionic/angular";
import { TranslatePipe, TranslateService } from "@ngx-translate/core";
import { Redaction, RedactBox, RedactSaved, RedactStyle } from "../../models/bridge";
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

const DETECTION_KEYS = {
  suggestions: "redact.detect.suggestions",
  none: "redact.detect.none",
  unavailable: "redact.detect.unavailable",
} as const;

/**
 * Reviews and corrects the boxes over one opened photo, then saves a copy
 * through Go. The page steps it through several photos by changing the
 * redaction input. Box positions are integer photo pixels; the preview is for
 * display only.
 */
@Component({
  selector: "app-redact-editor",
  imports: [IonButton, IonIcon, TranslatePipe],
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
  protected readonly styles: readonly RedactStyle[] = ["box", "blur"];
  protected readonly fields = FIELDS;
  /** True while a save is in flight; the page's Save button reads it. */
  readonly saving = signal(false);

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
        blur: m.box.Style === "blur",
        // Blur sigma in % of the stage width (the stage is a size container).
        blurCqw: m.box.Blur * rect.width,
        weak: this.weak(m.box),
      };
    }),
  );
  protected readonly shownDraft = computed(() => {
    const d = this.draft();
    return d ? this.percent(d) : null;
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
  readonly canSave = computed(() => this.masks().length > 0 && !this.saving());
  protected readonly dirty = computed(() => !sameMasks(this.history().present, this.saved()));
  protected readonly previewSrc = computed(() => `data:image/jpeg;base64,${this.redaction().Preview}`);
  protected readonly aspect = computed(() => this.photo().width / this.photo().height);
  protected readonly detectionKey = computed(() => DETECTION_KEYS[this.redaction().Detection]);
  protected readonly heic = computed(() => /\.(heic|heif)$/i.test(this.redaction().Name));
  protected readonly zoomMaxed = computed(() => this.zoom() >= 8);
  protected readonly zoomFit = computed(() => this.zoom() <= 1);
  protected readonly multiple = computed(() => this.position().total > 1);

  constructor() {
    inject(DestroyRef).onDestroy(() => {
      void this.api.backend.CloseRedaction(this.redaction().SessionID).catch(() => undefined);
    });
  }

  /** A new box in the default style at the default strength. */
  private styled(g: Geometry): RedactBox {
    return { ...g, Style: this.defaultStyle(), Opacity: 1, Blur: this.redaction().BlurWarnBelow };
  }

  /** Below the measured thresholds recognition could likely still match the face. */
  private weak(b: RedactBox): boolean {
    const r = this.redaction();
    return b.Style === "blur" ? b.Blur < r.BlurWarnBelow : b.Opacity < r.OpacityWarnBelow;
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
    if (!this.saving() && mask.box.Style !== style) {
      this.replaceBox(mask.id, { ...mask.box, Style: style });
    }
  }

  /** Applies the opacity or blur slider of one mask. */
  protected setStrength(mask: Mask, event: Event): void {
    const v = (event.target as HTMLInputElement).valueAsNumber;
    if (this.saving() || !Number.isFinite(v)) {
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
    this.history.update((h) => commit(h, next));
  }

  protected select(id: number | null): void {
    this.selectedId.set(id);
  }

  protected addMask(): void {
    if (this.saving()) {
      return;
    }
    const mask = { id: this.nextId++, box: this.styled(centredBox(this.photo())) };
    this.apply([...this.history().present, mask]);
    this.selectedId.set(mask.id);
  }

  protected deleteMask(id: number): void {
    if (this.saving()) {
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
    if (!this.saving()) {
      this.history.update(undo);
    }
  }

  protected redo(): void {
    if (!this.saving()) {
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
    if (!g || this.saving()) {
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
    if (this.saving() || e.button !== 0) {
      return;
    }
    const p = this.point(e);
    this.drag = { kind: "draw", startX: p.x, startY: p.y, clientX: e.clientX, clientY: e.clientY };
    this.capture(e);
    e.preventDefault();
  }

  protected startMove(e: PointerEvent, mask: Mask): void {
    if (this.saving() || e.button !== 0) {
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
    if (this.saving() || e.button !== 0) {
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
    if (!sel || this.saving()) {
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
    const present = this.history().present;
    const boxes = present.map((m) => ({ ...m.box }));
    this.saving.set(true);
    try {
      const saved = await this.api.backend.ExportRedaction(this.redaction().SessionID, boxes);
      if (saved?.Path) {
        this.saved.set(present);
        const file = saved.Path.replace(/\\/g, "/").split("/").pop() ?? saved.Path;
        void this.feedback.success(this.translate.instant("redact.saved", { file }));
        this.done.emit(saved);
      }
    } catch (e) {
      await this.feedback.error(e, { operation: "ExportRedaction", tab: "process" });
    } finally {
      this.saving.set(false);
    }
  }

  /**
   * Whether the user may leave now. Asks first when boxes changed since the
   * photo was opened or last saved. Never while a save is running.
   */
  async confirmLeave(confirmKey = "redact.leave_confirm"): Promise<boolean> {
    if (this.saving()) {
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
