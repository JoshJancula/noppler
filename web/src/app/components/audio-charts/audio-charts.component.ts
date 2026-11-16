import {
  AfterViewInit,
  Component,
  ElementRef,
  Input,
  OnChanges,
  OnDestroy,
  QueryList,
  SimpleChanges,
  ViewChild,
  ViewChildren,
  inject,
  signal,
} from "@angular/core";
import { TranslatePipe, TranslateService } from "@ngx-translate/core";
import { AnalyzePass, AnalyzeResult, MediaPreview, PassDetail } from "../../models/bridge";
import { ApiService } from "../../services/api.service";
import {
  RGBA,
  columnAt,
  cssColor,
  decodeLevels,
  freqLabel,
  freqTicks,
  logHz,
  logPos,
  mediaKind,
  mix,
  parseColor,
  passingKey,
  rangeTicks,
  spectrumAt,
  timeTicks,
} from "./chart-math";

const SPEECH_LO = 300;
const SPEECH_HI = 3400;
const GUTTER_LEFT = 44;
const GUTTER_BOTTOM = 20;
const GUTTER_TOP = 6;
/** Spectrum y-axis span below its loudest point, dB. */
const SPECTRUM_RANGE_DB = 60;

interface Palette {
  surface: RGBA;
  heat: RGBA;
  curve: RGBA;
  band: RGBA;
  fg: RGBA;
  muted: RGBA;
  grid: RGBA;
  font: string;
}

interface Hover {
  chart: "gram" | "spectrum";
  x: number;
  y: number;
}

/**
 * Spectrogram (with found Doppler pass curves) and average spectrum (with
 * steady tones and mains harmonics marked) for one analysis. Drawn on canvas
 * in theme tokens; repaints on resize and theme change. Hover shows a
 * readout. The lists beside it carry the same findings as text.
 *
 * When the file can be played, a player sits above the charts: the
 * spectrogram follows it with a playhead (click to seek) and the spectrum
 * adds the sound at the play position over the clip average.
 */
@Component({
  selector: "app-audio-charts",
  standalone: true,
  imports: [TranslatePipe],
  templateUrl: "./audio-charts.component.html",
})
export class AudioChartsComponent implements AfterViewInit, OnChanges, OnDestroy {
  private readonly host = inject(ElementRef<HTMLElement>);
  private readonly translate = inject(TranslateService);
  private readonly api = inject(ApiService);

  @Input({ required: true }) analysis!: AnalyzeResult;

  @ViewChild("gram") private gramRef?: ElementRef<HTMLCanvasElement>;
  @ViewChild("spectrum") private spectrumRef?: ElementRef<HTMLCanvasElement>;
  @ViewChild("probe") private probeRef?: ElementRef<HTMLElement>;
  @ViewChild("player") private playerRef?: ElementRef<HTMLMediaElement>;
  @ViewChildren("closeup") private closeupRefs?: QueryList<ElementRef<HTMLCanvasElement>>;

  readonly preview = signal<MediaPreview | null>(null);
  /** The player kind, known from the file name before its URL arrives, so the
   * player's space is reserved from the first paint. */
  readonly kind = signal<"video" | "audio" | null>(null);
  readonly playError = signal(false);
  private previewFor = "";
  private frame = 0;

  private levels: Uint8Array = new Uint8Array(0);
  private heatImage: HTMLCanvasElement | null = null;
  private closeupImages = new Map<PassDetail, HTMLCanvasElement>();
  private palette: Palette | null = null;
  private hover: Hover | null = null;
  private resize?: ResizeObserver;
  private themeWatch?: MutationObserver;
  private media?: MediaQueryList;
  private readonly onMedia = () => this.repaint(true);

  get hasGram(): boolean {
    const g = this.analysis?.Spectrogram;
    return !!g && g.Rows > 0 && g.Cols > 0;
  }

  /** Passes with a close-up, in time order. */
  get closeups(): AnalyzePass[] {
    return (this.analysis?.Passes ?? []).filter((p) => !!p.Detail && p.Detail.Rows > 0 && p.Detail.Cols > 0);
  }

  /** The close-ups' canvases have no size while folded; draw them on opening. */
  onZoomToggle(): void {
    this.repaint(false);
  }

  closeupLabel(p: AnalyzePass): string {
    const d = p.Detail!;
    return this.translate.instant("analyze.chart.closeup_label", {
      from: d.FromSec.toFixed(1),
      to: d.ToSec.toFixed(1),
      lo: Math.round(d.LoHz),
      hi: Math.round(d.HiHz),
    });
  }

  get hasSpectrum(): boolean {
    return !!this.analysis?.Spectrum?.DB?.length;
  }

  ngOnChanges(changes: SimpleChanges): void {
    this.levels = decodeLevels(this.analysis?.Spectrogram?.Levels);
    this.heatImage = null;
    this.closeupImages.clear();
    if (changes["analysis"] && this.analysis?.Input !== this.previewFor) {
      void this.loadPreview(this.analysis?.Input ?? "");
    }
    this.repaint(false);
  }

  private async loadPreview(path: string): Promise<void> {
    this.previewFor = path;
    this.playError.set(false);
    const kind = mediaKind(path);
    if (kind !== this.kind()) {
      // A different player element; the old one cannot carry over.
      this.preview.set(null);
      this.kind.set(kind);
    }
    if (!kind) {
      return;
    }
    // The current player stays until the new URL arrives, so switching
    // between files never collapses its space.
    try {
      const m = await this.api.backend.PreviewMedia(path);
      if (this.previewFor === path) {
        this.preview.set(m);
      }
    } catch {
      if (this.previewFor === path) {
        this.preview.set(null);
        this.playError.set(true);
      }
    }
  }

  ngAfterViewInit(): void {
    this.resize = new ResizeObserver(() => this.repaint(false));
    this.resize.observe(this.host.nativeElement);
    this.themeWatch = new MutationObserver(() => this.repaint(true));
    this.themeWatch.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    this.media = window.matchMedia?.("(prefers-color-scheme: dark)");
    this.media?.addEventListener("change", this.onMedia);
    this.repaint(true);
  }

  ngOnDestroy(): void {
    cancelAnimationFrame(this.frame);
    this.resize?.disconnect();
    this.themeWatch?.disconnect();
    this.media?.removeEventListener("change", this.onMedia);
  }

  onMove(chart: "gram" | "spectrum", ev: MouseEvent): void {
    const rect = (ev.target as HTMLCanvasElement).getBoundingClientRect();
    this.hover = { chart, x: ev.clientX - rect.left, y: ev.clientY - rect.top };
    this.draw();
  }

  onLeave(): void {
    this.hover = null;
    this.draw();
  }

  /** Clicking the spectrogram moves the player to that moment. */
  onSeek(ev: MouseEvent): void {
    const player = this.playerRef?.nativeElement;
    const g = this.analysis?.Spectrogram;
    if (!player || !g || !this.preview() || this.playError()) {
      return;
    }
    const canvas = ev.target as HTMLCanvasElement;
    const x = ev.clientX - canvas.getBoundingClientRect().left;
    const pw = canvas.clientWidth - GUTTER_LEFT - 4;
    if (x < GUTTER_LEFT || x > GUTTER_LEFT + pw) {
      return;
    }
    player.currentTime = Math.max(0, Math.min(g.Seconds, ((x - GUTTER_LEFT) / pw) * g.Seconds));
    this.draw();
  }

  /** Click in a close-up: jump to that moment of its time span. */
  onSeekCloseup(ev: MouseEvent, pass: AnalyzePass): void {
    const player = this.playerRef?.nativeElement;
    const d = pass.Detail;
    if (!player || !d || !this.preview() || this.playError()) {
      return;
    }
    const canvas = ev.target as HTMLCanvasElement;
    const x = ev.clientX - canvas.getBoundingClientRect().left;
    const pw = canvas.clientWidth - GUTTER_LEFT - 4;
    if (x < GUTTER_LEFT || x > GUTTER_LEFT + pw) {
      return;
    }
    player.currentTime = d.FromSec + ((x - GUTTER_LEFT) / pw) * (d.ToSec - d.FromSec);
    this.draw();
  }

  onPlay(): void {
    cancelAnimationFrame(this.frame);
    const tick = () => {
      this.draw();
      if (this.playerRef && !this.playerRef.nativeElement.paused) {
        this.frame = requestAnimationFrame(tick);
      }
    };
    this.frame = requestAnimationFrame(tick);
  }

  onTick(): void {
    if (this.playerRef?.nativeElement.paused) {
      this.draw();
    }
  }

  onMediaError(): void {
    cancelAnimationFrame(this.frame);
    this.playError.set(true);
    this.draw();
  }

  /** The play position, or null before playback has started. */
  private now(): number | null {
    const player = this.playerRef?.nativeElement;
    if (!player || this.playError() || (player.paused && player.currentTime === 0)) {
      return null;
    }
    return player.currentTime;
  }

  /** Summary for screen readers; the findings lists carry the detail. */
  gramLabel(): string {
    return this.translate.instant("analyze.chart.gram_label", {
      seconds: Math.round(this.analysis?.Spectrogram?.Seconds ?? 0),
      passes: this.analysis?.Passes?.length ?? 0,
    });
  }

  spectrumLabel(): string {
    return this.translate.instant("analyze.chart.spectrum_label", {
      tones: this.analysis?.Lines?.length ?? 0,
    });
  }

  private repaint(themeChanged: boolean): void {
    if (themeChanged) {
      this.palette = null;
      this.heatImage = null;
      this.closeupImages.clear();
    }
    queueMicrotask(() => this.draw());
  }

  private readPalette(): Palette | null {
    const probe = this.probeRef?.nativeElement;
    if (!probe) {
      return null;
    }
    const read = (token: string): RGBA => {
      probe.style.color = `var(${token})`;
      return parseColor(getComputedStyle(probe).color);
    };
    const p: Palette = {
      surface: read("--n-surface"),
      heat: read("--n-chart-heat"),
      curve: read("--n-chart-curve"),
      band: read("--n-chart-band"),
      fg: read("--n-fg"),
      muted: read("--n-muted"),
      grid: read("--n-divider"),
      font: `11px ${getComputedStyle(this.host.nativeElement).fontFamily}`,
    };
    probe.style.color = "";
    return p;
  }

  private draw(): void {
    if (!this.palette) {
      this.palette = this.readPalette();
    }
    const p = this.palette;
    if (!p) {
      return;
    }
    if (this.hasGram && this.gramRef) {
      this.drawGram(this.gramRef.nativeElement, p);
    }
    if (this.hasSpectrum && this.spectrumRef) {
      this.drawSpectrum(this.spectrumRef.nativeElement, p);
    }
    const passes = this.closeups;
    this.closeupRefs?.forEach((ref, i) => {
      if (passes[i]) {
        this.drawCloseup(ref.nativeElement, passes[i].Detail!, p);
      }
    });
  }

  /** A close-up's level image at one pixel per cell, built once per data and theme. */
  private closeupHeat(d: PassDetail, p: Palette): HTMLCanvasElement {
    const cached = this.closeupImages.get(d);
    if (cached) {
      return cached;
    }
    const levels = decodeLevels(d.Levels);
    const img = document.createElement("canvas");
    img.width = d.Cols;
    img.height = d.Rows;
    const ctx = img.getContext("2d")!;
    const data = ctx.createImageData(d.Cols, d.Rows);
    const ramp: RGBA[] = [];
    for (let i = 0; i < 256; i++) {
      ramp.push(mix(p.surface, p.heat, Math.pow(i / 255, 1.3)));
    }
    for (let r = 0; r < d.Rows; r++) {
      const y = d.Rows - 1 - r;
      for (let c = 0; c < d.Cols; c++) {
        const col = ramp[levels[r * d.Cols + c] ?? 0];
        const o = (y * d.Cols + c) * 4;
        data.data[o] = col[0];
        data.data[o + 1] = col[1];
        data.data[o + 2] = col[2];
        data.data[o + 3] = 255;
      }
    }
    ctx.putImageData(data, 0, 0);
    this.closeupImages.set(d, img);
    return img;
  }

  /** One pass up close: linear frequency, the fitted curve dashed over it. */
  private drawCloseup(canvas: HTMLCanvasElement, d: PassDetail, p: Palette): void {
    const prep = this.prepare(canvas);
    if (!prep) {
      return;
    }
    const { ctx, w, h } = prep;
    const x0 = GUTTER_LEFT;
    const y0 = GUTTER_TOP;
    const pw = w - x0 - 4;
    const ph = h - y0 - GUTTER_BOTTOM;
    const span = d.ToSec - d.FromSec;
    const xOf = (t: number) => x0 + ((t - d.FromSec) / span) * pw;
    const yOf = (hz: number) => y0 + ph - ((hz - d.LoHz) / (d.HiHz - d.LoHz)) * ph;
    ctx.imageSmoothingEnabled = false;
    ctx.drawImage(this.closeupHeat(d, p), x0, y0, pw, ph);

    const scale = d.Scale ?? [];
    const colSec = span / d.Cols;
    ctx.save();
    ctx.beginPath();
    ctx.rect(x0, y0, pw, ph);
    ctx.clip();
    ctx.strokeStyle = cssColor(p.curve);
    ctx.lineWidth = 1.5;
    ctx.setLineDash([5, 5]);
    for (const hz of d.Lines ?? []) {
      ctx.beginPath();
      scale.forEach((s, c) => {
        const x = xOf(d.FromSec + (c + 0.5) * colSec);
        const y = yOf(hz * s);
        if (c === 0) {
          ctx.moveTo(x, y);
        } else {
          ctx.lineTo(x, y);
        }
      });
      ctx.stroke();
    }
    ctx.restore();

    this.axes(ctx, p, x0, y0, pw, ph, rangeTicks(d.LoHz, d.HiHz, 4).map((f) => [yOf(f), freqLabel(f)]), "y");
    this.axes(ctx, p, x0, y0, pw, ph, rangeTicks(d.FromSec, d.ToSec, 5).map((t) => [xOf(t), `${+t.toFixed(1)}s`]), "x");

    const now = this.now();
    if (now !== null && now >= d.FromSec && now <= d.ToSec) {
      const x = Math.round(xOf(now)) + 0.5;
      ctx.strokeStyle = cssColor(p.fg);
      ctx.lineWidth = 2;
      ctx.beginPath();
      ctx.moveTo(x, y0);
      ctx.lineTo(x, y0 + ph);
      ctx.stroke();
    }
  }

  /** Sizes the canvas to its box at device resolution; returns the context. */
  private prepare(canvas: HTMLCanvasElement): { ctx: CanvasRenderingContext2D; w: number; h: number } | null {
    const w = canvas.clientWidth;
    const h = canvas.clientHeight;
    if (!w || !h) {
      return null;
    }
    const dpr = window.devicePixelRatio || 1;
    if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(h * dpr);
    }
    const ctx = canvas.getContext("2d");
    if (!ctx) {
      return null;
    }
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);
    return { ctx, w, h };
  }

  /** The level image at one pixel per cell, built once per data and theme. */
  private heat(p: Palette): HTMLCanvasElement {
    if (this.heatImage) {
      return this.heatImage;
    }
    const g = this.analysis.Spectrogram!;
    const img = document.createElement("canvas");
    img.width = g.Cols;
    img.height = g.Rows;
    const ctx = img.getContext("2d")!;
    const data = ctx.createImageData(g.Cols, g.Rows);
    // Quiet cells fall back towards the surface so loud ones stand out.
    const ramp: RGBA[] = [];
    for (let i = 0; i < 256; i++) {
      ramp.push(mix(p.surface, p.heat, Math.pow(i / 255, 1.6)));
    }
    for (let r = 0; r < g.Rows; r++) {
      const y = g.Rows - 1 - r; // row 0 is the lowest frequency, drawn at the bottom
      for (let c = 0; c < g.Cols; c++) {
        const col = ramp[this.levels[r * g.Cols + c] ?? 0];
        const o = (y * g.Cols + c) * 4;
        data.data[o] = col[0];
        data.data[o + 1] = col[1];
        data.data[o + 2] = col[2];
        data.data[o + 3] = 255;
      }
    }
    ctx.putImageData(data, 0, 0);
    this.heatImage = img;
    return img;
  }

  private drawGram(canvas: HTMLCanvasElement, p: Palette): void {
    const prep = this.prepare(canvas);
    if (!prep) {
      return;
    }
    const { ctx, w, h } = prep;
    const g = this.analysis.Spectrogram!;
    const x0 = GUTTER_LEFT;
    const y0 = GUTTER_TOP;
    const pw = w - x0 - 4;
    const ph = h - y0 - GUTTER_BOTTOM;
    const xOf = (t: number) => x0 + (t / g.Seconds) * pw;
    const yOf = (hz: number) => y0 + ph - logPos(hz, g.LoHz, g.HiHz) * ph;

    // Crisp cells: smoothing blurred the clip's edges and short streaks.
    ctx.imageSmoothingEnabled = false;
    ctx.drawImage(this.heat(p), x0, y0, pw, ph);

    // Speech band edges, recessive.
    ctx.strokeStyle = cssColor(p.muted);
    ctx.lineWidth = 1;
    ctx.setLineDash([3, 4]);
    for (const f of [SPEECH_LO, SPEECH_HI]) {
      if (f > g.LoHz && f < g.HiHz) {
        ctx.beginPath();
        ctx.moveTo(x0, Math.round(yOf(f)) + 0.5);
        ctx.lineTo(x0 + pw, Math.round(yOf(f)) + 0.5);
        ctx.stroke();
      }
    }
    ctx.setLineDash([]);

    // Region names, inside the plot at its left edge.
    const regions: [string, number, number][] = [
      ["analyze.chart.voice", SPEECH_LO, SPEECH_HI],
      ["analyze.chart.rumble", g.LoHz, SPEECH_LO],
      ["analyze.chart.hiss", SPEECH_HI, g.HiHz],
    ];
    for (const [key, lo, hi] of regions) {
      const top = yOf(Math.min(hi, g.HiHz));
      const bottom = yOf(Math.max(lo, g.LoHz));
      if (bottom - top >= 16) {
        this.tag(ctx, p, x0 + 6, top + 4, this.translate.instant(key));
      }
    }

    // Pass curves: each line along its Doppler scale, over the searched span.
    const colSec = g.Seconds / g.Cols;
    for (const pass of this.analysis.Passes ?? []) {
      const scale = pass.Scale ?? [];
      if (!scale.length) {
        continue;
      }
      ctx.strokeStyle = cssColor(p.curve);
      ctx.lineWidth = 2;
      ctx.setLineDash(pass.DenseComb ? [5, 4] : []);
      // The close-up's lines when there are some: a slow pass is removed
      // at every harmonic, which would fill the chart with curves.
      for (const hz of pass.Detail?.Lines?.length ? pass.Detail.Lines : distinct(pass.Lines ?? [])) {
        ctx.beginPath();
        let started = false;
        for (let c = 0; c < scale.length; c++) {
          const t = (c + 0.5) * colSec;
          if (t < (pass.CurveFromSec ?? 0) || t > (pass.CurveToSec ?? g.Seconds)) {
            continue;
          }
          const f = hz * scale[c];
          if (f < g.LoHz || f > g.HiHz) {
            started = false;
            continue;
          }
          if (started) {
            ctx.lineTo(xOf(t), yOf(f));
          } else {
            ctx.moveTo(xOf(t), yOf(f));
            started = true;
          }
        }
        ctx.stroke();
      }
      ctx.setLineDash([]);
    }

    this.axes(ctx, p, x0, y0, pw, ph, freqTicks(g.LoHz, g.HiHz).map((f) => [yOf(f), freqLabel(f)]), "y");
    this.axes(ctx, p, x0, y0, pw, ph, timeTicks(g.Seconds).map((t) => [xOf(t), `${t}s`]), "x");

    const now = this.now();
    if (now !== null && now <= g.Seconds) {
      const x = Math.round(xOf(now)) + 0.5;
      ctx.strokeStyle = cssColor(p.fg);
      ctx.lineWidth = 2;
      ctx.beginPath();
      ctx.moveTo(x, y0);
      ctx.lineTo(x, y0 + ph);
      ctx.stroke();
      const passing = (this.analysis.Passes ?? []).find(
        (pass) => now >= (pass.CurveFromSec ?? 0) && now <= (pass.CurveToSec ?? 0),
      );
      const label = passing
        ? `${now.toFixed(1)} s  ${this.translate.instant(passingKey(passing))}`
        : `${now.toFixed(1)} s`;
      ctx.font = p.font;
      const tw = ctx.measureText(label).width + 8;
      this.tag(ctx, p, Math.min(x + 4, x0 + pw - tw), y0 + ph - 20, label);
    }

    if (this.hover?.chart === "gram") {
      const { x, y } = this.hover;
      if (x >= x0 && x <= x0 + pw && y >= y0 && y <= y0 + ph) {
        const t = ((x - x0) / pw) * g.Seconds;
        const hz = logHz((y0 + ph - y) / ph, g.LoHz, g.HiHz);
        const c = Math.min(g.Cols - 1, Math.floor((t / g.Seconds) * g.Cols));
        const r = Math.min(g.Rows - 1, Math.floor(logPos(hz, g.LoHz, g.HiHz) * g.Rows));
        const level = this.levels[r * g.Cols + c] ?? 0;
        const db = (level / 255) * g.RangeDB - g.RangeDB;
        this.crosshair(ctx, p, x, y, x0, y0, pw, ph);
        this.readout(ctx, p, x0 + pw, y0, `${t.toFixed(1)} s  ${freqLabel(hz)} Hz  ${db.toFixed(0)} dB`);
      }
    }
  }

  private drawSpectrum(canvas: HTMLCanvasElement, p: Palette): void {
    const prep = this.prepare(canvas);
    if (!prep) {
      return;
    }
    const { ctx, w, h } = prep;
    const s = this.analysis.Spectrum!;
    const db = s.DB ?? [];
    const x0 = GUTTER_LEFT;
    const y0 = GUTTER_TOP;
    const pw = w - x0 - 4;
    const ph = h - y0 - GUTTER_BOTTOM;
    const top = Math.ceil(Math.max(...db) / 10) * 10;
    const bottom = top - SPECTRUM_RANGE_DB;
    const xOf = (hz: number) => x0 + logPos(hz, s.LoHz, s.HiHz) * pw;
    const yOf = (v: number) => y0 + ((top - Math.max(bottom, Math.min(top, v))) / SPECTRUM_RANGE_DB) * ph;

    // Speech band, what strip keeps.
    ctx.fillStyle = cssColor(p.band);
    const bx0 = xOf(Math.max(SPEECH_LO, s.LoHz));
    ctx.fillRect(bx0, y0, xOf(Math.min(SPEECH_HI, s.HiHz)) - bx0, ph);

    // Grid at 20 dB steps, recessive.
    ctx.strokeStyle = cssColor(p.grid);
    ctx.lineWidth = 1;
    const yTicks: [number, string][] = [];
    for (let v = top; v >= bottom; v -= 20) {
      const y = Math.round(yOf(v)) + 0.5;
      ctx.beginPath();
      ctx.moveTo(x0, y);
      ctx.lineTo(x0 + pw, y);
      ctx.stroke();
      yTicks.push([y, `${v > 0 ? "+" : ""}${v}`]);
    }

    // Mains harmonics: short ticks along the bottom.
    if (this.analysis.MainsHz > 0) {
      ctx.strokeStyle = cssColor(p.muted);
      for (let f = this.analysis.MainsHz; f <= s.HiHz; f += this.analysis.MainsHz) {
        if (f < s.LoHz) {
          continue;
        }
        const x = Math.round(xOf(f)) + 0.5;
        ctx.beginPath();
        ctx.moveTo(x, y0 + ph);
        ctx.lineTo(x, y0 + ph - 6);
        ctx.stroke();
      }
    }

    // The spectrum line.
    ctx.strokeStyle = cssColor(p.fg);
    ctx.lineWidth = 2;
    ctx.lineJoin = "round";
    ctx.beginPath();
    db.forEach((v, i) => {
      const hz = logHz((i + 0.5) / db.length, s.LoHz, s.HiHz);
      if (i === 0) {
        ctx.moveTo(xOf(hz), yOf(v));
      } else {
        ctx.lineTo(xOf(hz), yOf(v));
      }
    });
    ctx.stroke();

    // The sound at the play position, from the spectrogram column there.
    const now = this.now();
    const g = this.analysis.Spectrogram;
    const col = now !== null && g ? columnAt(this.levels, g, now) : null;
    if (col && g) {
      ctx.strokeStyle = cssColor(p.heat);
      ctx.lineWidth = 2;
      ctx.beginPath();
      let started = false;
      col.forEach((v, r) => {
        const hz = logHz((r + 0.5) / col.length, g.LoHz, g.HiHz);
        if (hz < s.LoHz || hz > s.HiHz) {
          return;
        }
        if (started) {
          ctx.lineTo(xOf(hz), yOf(v));
        } else {
          ctx.moveTo(xOf(hz), yOf(v));
          started = true;
        }
      });
      ctx.stroke();
      this.tag(ctx, p, x0 + 6, y0 + 4, this.translate.instant("analyze.player.at", { time: now!.toFixed(1) }));
    }

    // Steady tones: rings on the line, with a surface gap; the strongest
    // three are labelled with their pitch.
    const labelled = new Set(
      [...(this.analysis.Lines ?? [])].sort((a, b) => b.DB - a.DB).slice(0, 3).map((l) => l.Hz),
    );
    for (const l of this.analysis.Lines ?? []) {
      if (l.Hz < s.LoHz || l.Hz > s.HiHz) {
        continue;
      }
      const x = xOf(l.Hz);
      const y = yOf(spectrumAt(db, s.LoHz, s.HiHz, l.Hz));
      ctx.beginPath();
      ctx.arc(x, y, 5, 0, Math.PI * 2);
      ctx.fillStyle = cssColor(p.surface);
      ctx.fill();
      ctx.lineWidth = 2;
      ctx.strokeStyle = cssColor(p.curve);
      ctx.stroke();
      if (labelled.has(l.Hz)) {
        ctx.font = p.font;
        ctx.fillStyle = cssColor(p.fg);
        ctx.textAlign = "center";
        ctx.textBaseline = "bottom";
        ctx.fillText(`${freqLabel(l.Hz)} Hz`, x, Math.max(y0 + 12, y - 8));
      }
    }

    this.axes(ctx, p, x0, y0, pw, ph, yTicks, "y");
    this.axes(ctx, p, x0, y0, pw, ph, freqTicks(s.LoHz, s.HiHz).map((f) => [xOf(f), freqLabel(f)]), "x");

    if (this.hover?.chart === "spectrum") {
      const { x } = this.hover;
      if (x >= x0 && x <= x0 + pw) {
        const hz = logHz((x - x0) / pw, s.LoHz, s.HiHz);
        const v = spectrumAt(db, s.LoHz, s.HiHz, hz);
        this.crosshair(ctx, p, x, yOf(v), x0, y0, pw, ph);
        this.readout(ctx, p, x0 + pw, y0, `${freqLabel(hz)} Hz  ${v > 0 ? "+" : ""}${v.toFixed(0)} dB`);
      }
    }
  }

  private axes(
    ctx: CanvasRenderingContext2D,
    p: Palette,
    x0: number,
    y0: number,
    pw: number,
    ph: number,
    ticks: [number, string][],
    axis: "x" | "y",
  ): void {
    ctx.font = p.font;
    ctx.fillStyle = cssColor(p.muted);
    if (axis === "y") {
      ctx.textAlign = "right";
      ctx.textBaseline = "middle";
      for (const [y, label] of ticks) {
        ctx.fillText(label, x0 - 6, Math.max(y0 + 5, Math.min(y0 + ph - 5, y)));
      }
      return;
    }
    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    for (const [x, label] of ticks) {
      ctx.fillText(label, Math.max(x0 + 8, Math.min(x0 + pw - 10, x)), y0 + ph + 5);
    }
  }

  private crosshair(
    ctx: CanvasRenderingContext2D,
    p: Palette,
    x: number,
    y: number,
    x0: number,
    y0: number,
    pw: number,
    ph: number,
  ): void {
    ctx.strokeStyle = cssColor(p.fg);
    ctx.globalAlpha = 0.5;
    ctx.lineWidth = 1;
    ctx.beginPath();
    ctx.moveTo(Math.round(x) + 0.5, y0);
    ctx.lineTo(Math.round(x) + 0.5, y0 + ph);
    ctx.moveTo(x0, Math.round(y) + 0.5);
    ctx.lineTo(x0 + pw, Math.round(y) + 0.5);
    ctx.stroke();
    ctx.globalAlpha = 1;
  }

  /** A small label on a surface chip, so it reads over the heat map. */
  private tag(ctx: CanvasRenderingContext2D, p: Palette, x: number, y: number, text: string): void {
    ctx.font = p.font;
    const w = ctx.measureText(text).width + 8;
    ctx.fillStyle = cssColor([p.surface[0], p.surface[1], p.surface[2], 0.8]);
    ctx.fillRect(x, y, w, 16);
    ctx.fillStyle = cssColor(p.fg);
    ctx.textAlign = "left";
    ctx.textBaseline = "middle";
    ctx.fillText(text, x + 4, y + 8);
  }

  /** A readout box in the plot's top right corner, in text ink on the surface. */
  private readout(ctx: CanvasRenderingContext2D, p: Palette, right: number, top: number, text: string): void {
    ctx.font = p.font;
    const w = ctx.measureText(text).width + 12;
    ctx.fillStyle = cssColor(p.surface);
    ctx.fillRect(right - w - 4, top + 4, w, 20);
    ctx.strokeStyle = cssColor(p.grid);
    ctx.strokeRect(right - w - 4 + 0.5, top + 4.5, w - 1, 19);
    ctx.fillStyle = cssColor(p.fg);
    ctx.textAlign = "left";
    ctx.textBaseline = "middle";
    ctx.fillText(text, right - w + 2, top + 14);
  }
}

/** Lines more than 1 % apart (a pass reports some lines twice). */
function distinct(lines: number[]): number[] {
  const out: number[] = [];
  for (const f of [...lines].sort((a, b) => a - b)) {
    if (!out.length || f > out[out.length - 1] * 1.01) {
      out.push(f);
    }
  }
  return out;
}
