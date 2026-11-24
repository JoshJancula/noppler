import { NgTemplateOutlet } from "@angular/common";
import { Component, OnDestroy, OnInit, computed, inject, signal } from "@angular/core";
import { IonButton, IonIcon, IonLabel, IonModal, IonPopover, IonProgressBar, IonSegment, IonSegmentButton, IonToggle } from "@ionic/angular";
import { TranslatePipe, TranslateService } from "@ngx-translate/core";
import {
  AnalyzeCompare,
  AnalyzeResult,
  FileItem,
  HistoryEntry,
  ProgressEvent as PipelineProgress,
  RunRequest,
  RunResult,
  ScrubGroup,
  ScrubResult,
} from "../../models/bridge";
import { AudioChartsComponent } from "../../components/audio-charts/audio-charts.component";
import { ApiService } from "../../services/api.service";
import { FeedbackService } from "../../services/feedback.service";

const MEDIA_EXT = new Set([
  "mp4",
  "m4v",
  "mov",
  "mkv",
  "webm",
  "avi",
  "wav",
  "mp3",
  "m4a",
  "aac",
  "flac",
  "ogg",
  "aiff",
  "aif",
]);

const IMAGE_EXT = new Set([
  "jpg",
  "jpeg",
  "png",
  "webp",
  "heic",
  "heif",
  "avif",
]);

type PageView = "form" | "success";
type StrengthLevel = "gentle" | "standard" | "strong";

// 0 lets the backend pick its default (0.85).
const STRENGTH_VALUES: Record<StrengthLevel, number> = {
  gentle: 0.5,
  standard: 0,
  strong: 1,
};
type SuccessKind = "inspect" | "scrub" | "doppler" | "both" | "analyze";
type CompareSide = "before" | "after";

/** Band levels at or below this are reported as silent. */
const SILENT_DB = -90;
/** Steady tone strength words, by rise over neighbouring sound (dB). */
const TONE_STRONG_DB = 10;
const TONE_CLEAR_DB = 6;

/** Distance rounded the way a person would say it. */
/** A range within 10 % reads better as one "about" figure. */
function narrow(lo: number, hi: number): boolean {
  return hi <= lo * 1.1;
}

function roundSpeed(v: number): number {
  return Math.max(5, Math.round(v / 5) * 5);
}

function roundDistance(m: number): number {
  if (m < 20) {
    return Math.max(1, Math.round(m));
  }
  if (m < 200) {
    return Math.round(m / 5) * 5;
  }
  return Math.round(m / 50) * 50;
}

@Component({
  selector: "app-process-page",
  standalone: true,
  imports: [
    AudioChartsComponent,
    IonButton,
    IonIcon,
    IonLabel,
    IonModal,
    IonPopover,
    IonProgressBar,
    IonSegment,
    IonSegmentButton,
    IonToggle,
    NgTemplateOutlet,
    TranslatePipe,
  ],
  templateUrl: "./process.page.html",
})
export class ProcessPage implements OnInit, OnDestroy {
  private readonly api = inject(ApiService);
  private readonly feedback = inject(FeedbackService);
  private readonly translate = inject(TranslateService);
  private unsub: (() => void) | null = null;

  readonly view = signal<PageView>("form");
  readonly successKind = signal<SuccessKind>("scrub");
  readonly files = signal<FileItem[]>([]);
  readonly inspect = signal(false);
  readonly scrub = signal(true);
  readonly doppler = signal(false);
  readonly analyze = signal(false);
  readonly analyzeResults = signal<AnalyzeResult[]>([]);
  /** Before/after cues of an anti-doppler run, and which side each card shows. */
  readonly comparisons = signal<AnalyzeCompare[]>([]);
  private readonly compareSide = signal<Map<string, CompareSide>>(new Map());
  readonly keepOrientation = signal(true);
  readonly mode = signal<"strip" | "destroy">("strip");
  readonly strategy = signal<"auto" | "noise" | "warp">("auto");
  readonly strength = signal<StrengthLevel>("standard");
  readonly decoy = signal(false);
  readonly mono = signal(true);
  readonly busy = signal(false);
  readonly progress = signal("");
  readonly progressPercent = signal(0);
  readonly primaryOutput = signal("");
  readonly history = signal<HistoryEntry[]>([]);
  readonly historyOpen = signal(false);
  readonly scrubResults = signal<ScrubResult[]>([]);
  /** Result cards shown expanded, by input path; the first opens by default. */
  readonly revealed = signal<ReadonlySet<string>>(new Set());
  /** Analyze cue sections expanded, keyed by `${input}::${section}`. */
  readonly sectionOpen = signal<ReadonlySet<string>>(new Set());
  /** When true, scrubbed report values render with strikethrough. */
  readonly strikeRemoved = signal(true);
  readonly scrubbingInput = signal("");

  /** Audio analyses keyed by input, so each file's check card can carry its own. */
  private readonly analysisByInput = computed(
    () => new Map(this.analyzeResults().map((a) => [a.Input, a])),
  );

  /** Analyses with no metadata card for the same file get a card of their own. */
  readonly unpairedAnalyses = computed(() => {
    const checked = new Set(this.scrubResults().map((r) => r.Input));
    return this.analyzeResults().filter((a) => !checked.has(a.Input));
  });

  readonly anyReplaceOriginal = computed(() =>
    this.files().some((f) => !!f.ReplaceOriginal),
  );

  readonly dopplerAllowed = computed(() => {
    const fs = this.files();
    return fs.length > 0 && fs.every((f) => isMediaPath(f.Input));
  });

  readonly dopplerBlockedReason = computed(() => {
    const fs = this.files();
    if (fs.length === 0) {
      return "";
    }
    if (!this.dopplerAllowed()) {
      return "process.doppler.not_media";
    }
    return "";
  });

  /** Analyze reads video and audio; images in the list are only checked. */
  readonly analyzeAllowed = computed(() => this.files().some((f) => isMediaPath(f.Input)));

  readonly analyzeBlockedReason = computed(() =>
    this.files().length && !this.analyzeAllowed() ? "process.analyze.not_media" : "",
  );

  /** Orientation only matters when writing a scrubbed image copy. */
  readonly showOrientation = computed(() => {
    if (!this.scrub()) {
      return false;
    }
    return this.files().some((f) => isImagePath(f.Input));
  });

  readonly showOptions = computed(
    () => this.files().length > 0 && (this.showOrientation() || this.doppler()),
  );

  readonly showFileOutputs = computed(() => {
    if (this.inspect() || this.analyze() || (!this.scrub() && !this.doppler())) {
      return false;
    }
    return this.files().length > 0;
  });

  readonly showOutputNote = computed(
    () => this.showFileOutputs() && this.files().some((f) => !f.ReplaceOriginal),
  );

  readonly showReplaceAll = computed(
    () => this.showFileOutputs() && this.files().length > 1,
  );

  /** Master switch is on only when every selected file replaces its original. */
  readonly allReplaceOriginal = computed(
    () =>
      this.files().length > 1 && this.files().every((f) => !!f.ReplaceOriginal),
  );

  readonly canRun = computed(() => {
    if (this.busy() || !this.files().length) {
      return false;
    }
    if (this.analyze() && !this.analyzeAllowed()) {
      return false;
    }
    if (!this.inspect() && !this.scrub() && !this.doppler() && !this.analyze()) {
      return false;
    }
    if (this.doppler() && !this.dopplerAllowed()) {
      return false;
    }
    return true;
  });

  readonly runLabelKey = computed(() => {
    if (this.busy()) {
      return "process.running";
    }
    if (this.analyze()) {
      return this.inspect() ? "process.run.check_analyze" : "process.run.analyze";
    }
    if (this.inspect()) {
      return "scrub.inspect";
    }
    if (this.scrub() && this.doppler()) {
      return "process.run.scrub_doppler";
    }
    if (this.doppler()) {
      return "process.run";
    }
    return "scrub.run";
  });

  readonly pendingScrubResults = computed(() =>
    this.scrubResults().filter((r) => !r.Error && !r.Output && this.itemCount(r) > 0),
  );

  readonly showScrubAll = computed(
    () =>
      this.view() === "success" &&
      this.successKind() === "inspect" &&
      this.pendingScrubResults().length > 1,
  );

  readonly scrubSummary = computed(() => {
    const rs = this.scrubResults();
    let items = 0;
    let location = 0;
    let failed = 0;
    let scrubbed = 0;
    for (const r of rs) {
      if (r.Error) {
        failed++;
        continue;
      }
      items += this.itemCount(r);
      if (r.HasLocation) {
        location++;
      }
      if (r.Output) {
        scrubbed++;
      }
    }
    return { files: rs.length - failed, items, location, failed, scrubbed };
  });

  readonly successTitleKey = computed(() => {
    switch (this.successKind()) {
      case "inspect":
        return "scrub.summary.found";
      case "doppler":
        return "process.success.doppler";
      case "both":
        return "process.success.both";
      case "analyze":
        return "analyze.summary";
      default:
        return "scrub.summary.removed";
    }
  });

  ngOnInit(): void {
    const on = window.runtime?.EventsOn;
    if (on) {
      this.unsub = on<PipelineProgress>("noppler:progress", (p) => {
        const raw = Math.max(0, Math.min(100, Number(p.Percent) || 0));
        // Keep the meter non-decreasing within a busy run so remapped phases
        // never flash the bar backwards if a late child event slips through.
        const pct = this.busy() ? Math.max(this.progressPercent(), raw) : raw;
        this.progressPercent.set(pct);
        if (p.Stage === "scrub") {
          this.progress.set(
            this.translate.instant("scrub.progress", {
              percent: pct,
              file: p.Message,
            }),
          );
          return;
        }
        if (p.Message) {
          this.progress.set(
            this.translate.instant("process.progress_file", {
              percent: pct,
              file: p.Message,
              stage: p.Stage,
            }),
          );
          return;
        }
        this.progress.set(
          this.translate.instant("process.progress", {
            percent: pct,
            stage: p.Stage,
          }),
        );
      });
    }
    void this.refreshHistory();
  }

  ngOnDestroy(): void {
    this.unsub?.();
  }

  async chooseFiles(): Promise<void> {
    try {
      const picked = await this.api.backend.SelectFiles();
      if (picked?.length) {
        this.files.set(this.mergeFileFlags(picked));
        this.scrubResults.set([]);
        this.primaryOutput.set("");
        if (!picked.every((f) => isMediaPath(f.Input))) {
          this.doppler.set(false);
        }
        if (!this.analyzeAllowed()) {
          this.analyze.set(false);
        }
      }
    } catch (e) {
      await this.feedback.error(e, { operation: "SelectFiles", tab: "process" });
    }
  }

  async addMoreFiles(): Promise<void> {
    try {
      const picked = await this.api.backend.AddFiles();
      if (picked?.length) {
        this.files.set(this.mergeFileFlags(picked));
        if (!this.files().every((f) => isMediaPath(f.Input))) {
          this.doppler.set(false);
        }
        if (!this.analyzeAllowed()) {
          this.analyze.set(false);
        }
      }
    } catch (e) {
      await this.feedback.error(e, { operation: "AddFiles", tab: "process" });
    }
  }

  async clearFiles(): Promise<void> {
    try {
      await this.api.backend.ClearFiles();
      this.files.set([]);
      this.scrubResults.set([]);
      this.primaryOutput.set("");
      this.clearProgress();
      this.revealed.set(new Set());
      this.sectionOpen.set(new Set());
      this.doppler.set(false);
      this.inspect.set(false);
      this.analyze.set(false);
      this.analyzeResults.set([]);
      this.comparisons.set([]);
      this.scrub.set(true);
    } catch (e) {
      await this.feedback.error(e, { operation: "ClearFiles", tab: "process" });
    }
  }

  async removeFile(index: number): Promise<void> {
    try {
      const left = await this.api.backend.RemoveFile(index);
      this.files.set(this.mergeFileFlags(left ?? []));
      this.scrubResults.set([]);
      this.primaryOutput.set("");
      if (!left.every((f) => isMediaPath(f.Input))) {
        this.doppler.set(false);
      }
      if (!this.analyzeAllowed()) {
        this.analyze.set(false);
      }
    } catch (e) {
      await this.feedback.error(e, { operation: "RemoveFile", tab: "process" });
    }
  }

  setFileReplace(index: number, replace: boolean): void {
    this.files.update((list) =>
      list.map((item, i) =>
        i === index ? { ...item, ReplaceOriginal: replace } : item,
      ),
    );
  }

  setReplaceAll(replace: boolean): void {
    this.files.update((list) =>
      list.map((item) => ({ ...item, ReplaceOriginal: replace })),
    );
  }

  /** Keep per-file ReplaceOriginal when the backend refreshes Input/Output only. */
  private mergeFileFlags(next: FileItem[]): FileItem[] {
    const prev = new Map(this.files().map((f) => [f.Input, f]));
    return next.map((f) => ({
      ...f,
      ReplaceOriginal: prev.get(f.Input)?.ReplaceOriginal ?? !!f.ReplaceOriginal,
    }));
  }

  async chooseFileOutput(index: number): Promise<void> {
    try {
      const path = await this.api.backend.SelectFileOutput(index, this.doppler());
      if (!path) {
        return;
      }
      this.files.update((list) =>
        list.map((item, i) => (i === index ? { ...item, Output: path } : item)),
      );
    } catch (e) {
      await this.feedback.error(e, {
        operation: "SelectFileOutput",
        tab: "process",
      });
    }
  }

  async clearFileOutput(index: number): Promise<void> {
    try {
      await this.api.backend.ClearFileOutput(index);
      this.files.update((list) =>
        list.map((item, i) => (i === index ? { ...item, Output: "" } : item)),
      );
    } catch (e) {
      await this.feedback.error(e, {
        operation: "ClearFileOutput",
        tab: "process",
      });
    }
  }

  defaultOutputHint(input: string): string {
    const suffix = this.doppler() ? "_noppler" : "_clean";
    const name = this.basename(input);
    const i = name.lastIndexOf(".");
    if (i <= 0) {
      return `${name}${suffix}`;
    }
    return `${name.slice(0, i)}${suffix}${name.slice(i)}`;
  }

  toggleInspect(): void {
    const next = !this.inspect();
    this.inspect.set(next);
    if (next) {
      this.scrub.set(false);
      this.doppler.set(false);
    }
  }

  toggleScrub(): void {
    const next = !this.scrub();
    this.scrub.set(next);
    if (next) {
      this.inspect.set(false);
      this.analyze.set(false);
    }
  }

  toggleDoppler(): void {
    if (!this.dopplerAllowed()) {
      return;
    }
    const next = !this.doppler();
    this.doppler.set(next);
    if (next) {
      this.inspect.set(false);
      this.analyze.set(false);
    }
  }

  /** Analyze only reads, so it pairs with a metadata check, not with writes. */
  toggleAnalyze(): void {
    if (!this.analyzeAllowed()) {
      return;
    }
    const next = !this.analyze();
    this.analyze.set(next);
    if (next) {
      this.scrub.set(false);
      this.doppler.set(false);
    }
  }

  async processMore(): Promise<void> {
    await this.clearFiles();
    this.view.set("form");
    this.successKind.set("scrub");
    this.analyzeResults.set([]);
    this.comparisons.set([]);
    this.scrubbingInput.set("");
    this.revealed.set(new Set());
    this.sectionOpen.set(new Set());
  }

  /** Return to the form with scrub selected for every file still pending after inspect. */
  scrubAllPending(): void {
    if (this.busy() || !this.pendingScrubResults().length) {
      return;
    }
    this.inspect.set(false);
    this.scrub.set(true);
    this.doppler.set(false);
    this.view.set("form");
    this.scrubResults.set([]);
    this.primaryOutput.set("");
    this.scrubbingInput.set("");
    this.revealed.set(new Set());
    this.sectionOpen.set(new Set());
    this.clearProgress();
  }

  /** Open the form for one inspected file with the chosen write actions preselected. */
  async continueFromCheck(
    input: string,
    actions: { scrub?: boolean; doppler?: boolean },
  ): Promise<void> {
    if (this.busy()) {
      return;
    }
    const wantDoppler = !!actions.doppler && isMediaPath(input);
    const wantScrub = !!actions.scrub || !wantDoppler;
    try {
      await this.api.backend.ReuseInput(input);
      this.files.set([{ Input: input, Output: "" }]);
      this.inspect.set(false);
      this.analyze.set(false);
      this.scrub.set(wantScrub);
      this.doppler.set(wantDoppler);
      this.view.set("form");
      this.scrubResults.set([]);
      this.primaryOutput.set("");
      this.scrubbingInput.set("");
      this.revealed.set(new Set());
      this.sectionOpen.set(new Set());
      this.clearProgress();
    } catch (e) {
      await this.feedback.error(e, { operation: "ReuseInput", tab: "process" });
    }
  }

  canProcessResult(r: ScrubResult): boolean {
    return (
      this.successKind() === "inspect" &&
      !r.Error &&
      !r.Output &&
      isMediaPath(r.Input) &&
      this.files().some((f) => f.Input === r.Input)
    );
  }

  private dopplerSettings(): Pick<RunRequest, "Mono" | "Strength" | "Decoy"> {
    return {
      Mono: this.mono(),
      Strength: STRENGTH_VALUES[this.strength()],
      Decoy: this.decoy(),
    };
  }

  private clearProgress(): void {
    this.progress.set("");
    this.progressPercent.set(0);
  }

  async run(opts?: { fromInspect?: boolean }): Promise<void> {
    if (!this.canRun() && !opts?.fromInspect) {
      return;
    }
    if (opts?.fromInspect && (!this.files().length || this.busy())) {
      return;
    }
    this.busy.set(true);
    this.clearProgress();
    this.primaryOutput.set("");
    if (!opts?.fromInspect) {
      this.scrubResults.set([]);
      this.analyzeResults.set([]);
      this.comparisons.set([]);
      this.revealed.set(new Set());
      this.sectionOpen.set(new Set());
    }
    try {
      const fileReplace = this.files().map((f) => !!f.ReplaceOriginal);
      const res: RunResult = await this.api.backend.Run({
        Inspect: opts?.fromInspect ? false : this.inspect(),
        Scrub: opts?.fromInspect ? true : this.scrub(),
        Doppler: opts?.fromInspect ? false : this.doppler(),
        Analyze: opts?.fromInspect ? false : this.analyze(),
        Mode: this.mode(),
        Strategy: this.strategy(),
        KeepOrientation: this.keepOrientation(),
        ReplaceOriginal: fileReplace.some(Boolean),
        ReplaceFiles: fileReplace,
        ...this.dopplerSettings(),
      });
      this.applySuccess(res, opts?.fromInspect);
    } catch (e) {
      await this.feedback.error(e, { operation: "Run", tab: "process" });
    } finally {
      this.busy.set(false);
      this.clearProgress();
    }
  }

  private applySuccess(res: RunResult, fromInspect = false): void {
    if (res.AnalyzeResults && !res.InspectOnly) {
      this.showAnalysis(res.AnalyzeResults);
      return;
    }
    this.analyzeResults.set(res.AnalyzeResults ?? []);
    this.comparisons.set(res.Comparisons ?? []);
    this.compareSide.set(new Map());
    this.scrubResults.set(res.ScrubResults ?? []);
    this.primaryOutput.set(res.Output || "");
    if (!fromInspect) {
      this.openFirstCard();
    }
    if (res.InspectOnly) {
      this.successKind.set("inspect");
    } else if (res.DidDoppler && res.DidScrub) {
      this.successKind.set("both");
    } else if (res.DidDoppler) {
      this.successKind.set("doppler");
    } else {
      this.successKind.set("scrub");
    }
    this.view.set("success");
    void this.refreshHistory();
    if (fromInspect || res.DidScrub || res.DidDoppler) {
      void this.feedback.success(this.translate.instant(this.successToastKey()));
    } else if (res.InspectOnly) {
      void this.feedback.success(
        this.translate.instant("scrub.summary.found", {
          count: this.scrubSummary().items,
          files: this.scrubSummary().files,
        }),
      );
    }
  }

  private successToastKey(): string {
    switch (this.successKind()) {
      case "doppler":
        return "process.success.doppler_toast";
      case "both":
        return "process.success.both_toast";
      case "scrub":
        return "process.success.scrub_toast";
      default:
        return "process.success.scrub_toast";
    }
  }

  private showAnalysis(results: AnalyzeResult[]): void {
    this.scrubResults.set([]);
    this.primaryOutput.set("");
    this.comparisons.set([]);
    this.analyzeResults.set(results);
    this.successKind.set("analyze");
    this.openFirstCard();
    this.view.set("success");
    void this.refreshHistory();
    void this.feedback.success(this.translate.instant("analyze.toast"));
  }

  /** Analyze a history entry's file: the processed output when there is one. */
  async analyzeEntry(entry: HistoryEntry): Promise<void> {
    const path = this.historyAnalyzeTarget(entry);
    if (!path || this.busy()) {
      return;
    }
    this.closeHistory();
    this.busy.set(true);
    this.clearProgress();
    try {
      const res = await this.api.backend.AnalyzePath(path);
      this.showAnalysis([res]);
    } catch (e) {
      await this.feedback.error(e, { operation: "AnalyzePath", tab: "process" });
    } finally {
      this.busy.set(false);
      this.clearProgress();
    }
  }

  openHistory(): void {
    this.historyOpen.set(true);
  }

  closeHistory(): void {
    this.historyOpen.set(false);
  }

  historyAnalyzeTarget(entry: HistoryEntry): string {
    if (entry.Output && isMediaPath(entry.Output)) {
      return entry.Output;
    }
    return isMediaPath(entry.Input) ? entry.Input : "";
  }

  analysisFor(input: string): AnalyzeResult | undefined {
    return this.analysisByInput().get(input);
  }

  /** The before/after cues for a processed file, by its original path. */
  comparisonFor(input: string): AnalyzeCompare | undefined {
    return this.comparisons().find((c) => c.Input === input);
  }

  /** The comparison shown on the single-output card of a doppler-only run. */
  primaryComparison(): AnalyzeCompare | undefined {
    const out = this.primaryOutput();
    return this.comparisons().find((c) => c.Output === out) ?? this.comparisons()[0];
  }

  side(input: string): CompareSide {
    return this.compareSide().get(input) ?? "after";
  }

  setSide(input: string, value: unknown): void {
    if (value !== "before" && value !== "after") {
      return;
    }
    const next = new Map(this.compareSide());
    next.set(input, value);
    this.compareSide.set(next);
  }

  analyzeFailed(): number {
    return this.analyzeResults().filter((r) => !!r.Error).length;
  }

  /**
   * Plain-language summary of an analysis, most important first. processed
   * marks the after side of a comparison, where advice to run anti-doppler
   * would read as if it had not run.
   */
  takeaways(a: AnalyzeResult, processed = false): { text: string; warn: boolean }[] {
    const t = (key: string, params?: Record<string, unknown>) => this.translate.instant(key, params);
    const out: { text: string; warn: boolean }[] = [];
    const confirmed = a.Passes.filter((p) => !p.Possible);
    const moving = confirmed.filter((p) => !p.DenseComb).length;
    const rotors = confirmed.length - moving;
    const possible = a.Passes.length - confirmed.length;
    if (moving) {
      out.push({ text: t("analyze.take.passes", { count: moving }), warn: true });
    }
    if (rotors) {
      out.push({ text: t("analyze.take.rotor", { count: rotors }), warn: true });
    }
    if (possible) {
      out.push({ text: t("analyze.take.possible", { count: possible }), warn: false });
    }
    const noise = this.noiseCounts(a);
    if (noise.swells) {
      out.push({ text: t("analyze.take.noise", { count: noise.swells }), warn: true });
    }
    if (noise.distant) {
      out.push({ text: t("analyze.take.rumble_distant", { count: noise.distant }), warn: false });
    }
    if (noise.rumbles > noise.distant) {
      out.push({ text: t("analyze.take.rumble", { count: noise.rumbles - noise.distant }), warn: false });
    }
    const aircraft = a.Aircraft?.length ?? 0;
    if (aircraft) {
      out.push({ text: t("analyze.take.aircraft", { count: aircraft }), warn: false });
    }
    const clear = a.Lines.filter((l) => l.DB >= TONE_CLEAR_DB).length;
    if (clear) {
      out.push({ text: t(processed ? "analyze.take.tones_left" : "analyze.take.tones", { count: clear }), warn: true });
    }
    if (a.MainsHz) {
      out.push({ text: t("analyze.take.mains", { hz: a.MainsHz }), warn: true });
    }
    if (a.Stereo && !a.StereoIdentical) {
      out.push({ text: t(processed ? "analyze.take.stereo_left" : "analyze.take.stereo"), warn: true });
    }
    if (!out.length) {
      out.push({ text: t("analyze.take.none"), warn: false });
    } else if (!moving && !noise.swells) {
      out.unshift({ text: t("analyze.take.no_passes"), warn: false });
    }
    return out;
  }

  passLabel(p: AnalyzeResult["Passes"][number]): string {
    const t = (key: string, params?: object) => this.translate.instant(key, params);
    const time = p.ClosestSec.toFixed(1);
    if (p.Voice) {
      return t("analyze.pass_voice", { time });
    }
    if (p.Faint) {
      return t("analyze.pass_faint", { time });
    }
    if (p.Weak) {
      return t("analyze.pass_weak", { time });
    }
    if (p.Possible) {
      return t("analyze.pass_sharp", {
        time,
        drop: Math.round((p.PitchDrop ?? 0) * 100),
        secs: (p.BendSec ?? 0).toFixed(1),
      });
    }
    if (p.Partial) {
      return t("analyze.pass_partial");
    }
    if (!p.SpeedClear) {
      return t("analyze.pass_unclear", { time });
    }
    const vLo = (p.SpeedLoMS ?? p.SpeedMS) * 3.6;
    const vHi = (p.SpeedHiMS ?? p.SpeedMS) * 3.6;
    const kmhLo = roundSpeed(vLo);
    const kmhHi = roundSpeed(vHi);
    const speed =
      narrow(vLo, vHi) || kmhLo === kmhHi
        ? t("analyze.pass_speed_about", { kmh: roundSpeed((vLo + vHi) / 2), mph: roundSpeed((vLo + vHi) / 2 / 1.609) })
        : t("analyze.pass_speed_range", { kmhLo, kmhHi, mphLo: roundSpeed(vLo / 1.609), mphHi: roundSpeed(vHi / 1.609) });
    let distance = t("analyze.pass_distance_unclear");
    if (p.DistanceClear) {
      const dLo = p.DistanceLoM ?? p.DistanceM;
      const dHi = p.DistanceHiM ?? p.DistanceM;
      const lo = roundDistance(dLo);
      const hi = roundDistance(dHi);
      distance =
        narrow(dLo, dHi) || lo === hi
          ? t("analyze.pass_distance_about", { m: roundDistance((dLo + dHi) / 2) })
          : t("analyze.pass_distance_range", { lo, hi });
    }
    return t("analyze.pass", { speed, distance, time });
  }

  /** Engine-noise swells (counted), slow rumbles (possible) and those of them shaped like a distant aircraft. */
  noiseCounts(a: AnalyzeResult): { swells: number; rumbles: number; distant: number } {
    const all = a.Noise ?? [];
    const rumbles = all.filter((e) => e.Slow).length;
    const distant = all.filter((e) => e.Slow && e.Distant).length;
    return { swells: all.length - rumbles, rumbles, distant };
  }

  noiseLabel(e: NonNullable<AnalyzeResult["Noise"]>[number]): string {
    const p = {
      from: e.FromSec.toFixed(1),
      to: e.ToSec.toFixed(1),
      peak: e.PeakSec.toFixed(1),
      db: Math.round(e.RiseDB),
      secs: Math.round(e.ToSec - e.FromSec),
    };
    if (e.Whole) {
      return this.translate.instant("analyze.noise_whole_distant", p);
    }
    if (e.Slow) {
      return this.translate.instant(e.Distant ? "analyze.noise_rumble_distant" : "analyze.noise_rumble", p);
    }
    return this.translate.instant("analyze.noise_swell", p);
  }

  noiseGuess(e: NonNullable<AnalyzeResult["Noise"]>[number]): string {
    if (e.Slow) {
      return this.translate.instant(e.Distant ? "analyze.guess_rumble_distant" : "analyze.guess_rumble");
    }
    return this.translate.instant("analyze.guess_noise");
  }

  aircraftLabel(s: NonNullable<AnalyzeResult["Aircraft"]>[number]): string {
    const p = { from: s.FromSec.toFixed(1), to: s.ToSec.toFixed(1), peak: s.PeakSec.toFixed(1), pct: Math.round(s.Score * 100) };
    return this.translate.instant(s.Traffic ? "analyze.aircraft_label_traffic" : "analyze.aircraft_label", p);
  }

  aircraftGuess(s: NonNullable<AnalyzeResult["Aircraft"]>[number]): string {
    return this.translate.instant(s.Traffic ? "analyze.guess_aircraft_traffic" : "analyze.guess_aircraft");
  }

  /** Passes the report counts as vehicles, and those it lists as possible. */
  passCounts(a: AnalyzeResult): { confirmed: number; possible: number } {
    const possible = a.Passes.filter((p) => p.Possible).length;
    return { confirmed: a.Passes.length - possible, possible };
  }

  passGuess(p: AnalyzeResult["Passes"][number]): string {
    if (p.Voice) {
      return this.translate.instant("analyze.guess_voice");
    }
    if (p.Possible) {
      return this.translate.instant("analyze.guess_unconfirmed");
    }
    if (!p.Kind || p.Kind === "unknown") {
      return this.translate.instant("analyze.guess_unknown");
    }
    const kind = this.translate.instant(`analyze.kind.${p.Kind}`);
    return this.translate.instant(p.KindLikely ? "analyze.guess_likely" : "analyze.guess_possible", { kind });
  }

  passDetail(p: AnalyzeResult["Passes"][number]): string {
    let s = this.translate.instant("analyze.pass_detail", { harmonics: p.Harmonics });
    if (p.FundamentalHz > 0) {
      s += " " + this.translate.instant("analyze.pass_fundamental", { hz: Math.round(p.FundamentalHz) });
    }
    return s;
  }

  lineHz(l: AnalyzeResult["Lines"][number]): string {
    return l.Hz >= 100 ? String(Math.round(l.Hz)) : l.Hz.toFixed(1);
  }

  lineStrengthKey(l: AnalyzeResult["Lines"][number]): string {
    return l.DB >= TONE_STRONG_DB
      ? "analyze.tone.strong"
      : l.DB >= TONE_CLEAR_DB
        ? "analyze.tone.clear"
        : "analyze.tone.faint";
  }

  lineWhen(l: AnalyzeResult["Lines"][number]): string {
    return l.Segments >= l.Of
      ? this.translate.instant("analyze.tone.throughout")
      : this.translate.instant("analyze.tone.part", { segments: l.Segments, of: l.Of });
  }

  lineDb(l: AnalyzeResult["Lines"][number]): number {
    return Math.round(l.DB);
  }

  lineLabel(l: AnalyzeResult["Lines"][number]): string {
    return this.translate.instant("analyze.line", {
      hz: this.lineHz(l),
      strength: this.translate.instant(this.lineStrengthKey(l)),
      db: this.lineDb(l),
      when: this.lineWhen(l),
    });
  }

  bandLabel(db: number): string {
    if (db <= SILENT_DB) {
      return this.translate.instant("analyze.band.silent");
    }
    const r = Math.round(db);
    return `${r > 0 ? "+" : ""}${r} dB`;
  }

  /** How much there is in a band compared with the voice range, in words. */
  bandWords(db: number): string {
    if (db <= SILENT_DB) {
      return this.translate.instant("analyze.amount.none");
    }
    if (db > 0) {
      return this.translate.instant("analyze.amount.more");
    }
    if (db > -20) {
      return this.translate.instant("analyze.amount.some");
    }
    if (db > -40) {
      return this.translate.instant("analyze.amount.little");
    }
    return this.translate.instant("analyze.amount.trace");
  }

  stereoLabel(r: AnalyzeResult): string {
    if (!r.Stereo) {
      return this.translate.instant("analyze.stereo.mono");
    }
    if (r.StereoIdentical) {
      return this.translate.instant("analyze.stereo.identical");
    }
    return this.translate.instant("analyze.stereo.differ");
  }

  async cancel(): Promise<void> {
    try {
      await this.api.backend.Cancel();
    } catch (e) {
      await this.feedback.error(e, { operation: "Cancel", tab: "process" });
    }
  }

  async refreshHistory(): Promise<void> {
    try {
      const entries = await this.api.backend.ListHistory();
      this.history.set(entries ?? []);
    } catch {
      this.history.set([]);
    }
  }

  async clearHistory(): Promise<void> {
    const ok = await this.feedback.confirm({
      header: this.translate.instant("history.clear_confirm_title"),
      message: this.translate.instant("history.clear_confirm_body"),
      confirmText: this.translate.instant("history.clear"),
      cancelText: this.translate.instant("process.cancel"),
    });
    if (!ok) {
      return;
    }
    try {
      await this.api.backend.ClearHistory();
      this.history.set([]);
    } catch (e) {
      await this.feedback.error(e, {
        operation: "ClearHistory",
        tab: "process",
      });
    }
  }

  async deleteHistory(id: string): Promise<void> {
    const ok = await this.feedback.confirm({
      header: this.translate.instant("history.delete_confirm_title"),
      message: this.translate.instant("history.delete_confirm_body"),
      confirmText: this.translate.instant("history.delete"),
      cancelText: this.translate.instant("process.cancel"),
    });
    if (!ok) {
      return;
    }
    try {
      await this.api.backend.DeleteHistory(id);
      this.history.update((list) => list.filter((e) => e.ID !== id));
    } catch (e) {
      await this.feedback.error(e, {
        operation: "DeleteHistory",
        tab: "process",
      });
    }
  }

  async reveal(path: string): Promise<void> {
    try {
      await this.api.backend.RevealPath(path);
    } catch (e) {
      await this.feedback.error(e, { operation: "RevealPath", tab: "process" });
    }
  }

  async reuse(entry: HistoryEntry): Promise<void> {
    try {
      await this.api.backend.ReuseInput(entry.Input);
      this.closeHistory();
      this.files.set([{ Input: entry.Input, Output: "" }]);
      this.view.set("form");
      this.scrubResults.set([]);
      this.primaryOutput.set("");
      // Prefer a write action so the output field is available after reuse.
      if (entry.Action === "analyze") {
        this.inspect.set(false);
        this.scrub.set(false);
        this.doppler.set(false);
        this.analyze.set(true);
        return;
      }
      this.analyze.set(false);
      if (entry.Action === "doppler") {
        this.inspect.set(false);
        this.scrub.set(false);
        this.doppler.set(true);
      } else if (entry.Action === "both") {
        this.inspect.set(false);
        this.scrub.set(true);
        this.doppler.set(true);
      } else {
        this.inspect.set(false);
        this.scrub.set(true);
        this.doppler.set(false);
      }
      if (entry.Mode === "destroy" || entry.Mode === "strip") {
        this.mode.set(entry.Mode);
      }
      if (entry.Strategy === "auto" || entry.Strategy === "warp" || entry.Strategy === "noise") {
        this.strategy.set(entry.Strategy);
      }
    } catch (e) {
      await this.feedback.error(e, { operation: "ReuseInput", tab: "process" });
    }
  }

  canScrubResult(r: ScrubResult): boolean {
    return (
      this.successKind() === "inspect" &&
      !r.Error &&
      !r.Output &&
      this.itemCount(r) > 0 &&
      this.files().some((f) => f.Input === r.Input)
    );
  }

  isScrubbed(r: ScrubResult): boolean {
    return !!r.Output && !r.Error;
  }

  isOpen(path: string): boolean {
    return this.revealed().has(path);
  }

  toggleCard(path: string): void {
    const next = new Set(this.revealed());
    if (!next.delete(path)) {
      next.add(path);
    }
    this.revealed.set(next);
  }

  sectionKey(input: string, section: string): string {
    return `${input}::${section}`;
  }

  infoTriggerId(input: string, section: string): string {
    return `an-help-${section}-${input.replace(/[^a-zA-Z0-9_-]/g, "_")}`;
  }

  isSectionOpen(input: string, section: string): boolean {
    const on = this.sectionOpen().has(this.sectionKey(input, section));
    // Passes and engine noise start expanded; membership means the user
    // collapsed them.
    return section === "passes" || section === "noise" ? !on : on;
  }

  toggleSection(input: string, section: string): void {
    const key = this.sectionKey(input, section);
    const next = new Set(this.sectionOpen());
    if (!next.delete(key)) {
      next.add(key);
    }
    this.sectionOpen.set(next);
  }

  /** Opens the first result card (in display order) and collapses the rest. */
  private openFirstCard(): void {
    const first =
      this.unpairedAnalyses()[0]?.Input ??
      this.scrubResults()[0]?.Input ??
      this.comparisons()[0]?.Output ??
      (this.primaryOutput() || undefined);
    this.revealed.set(new Set(first ? [first] : []));
    this.sectionOpen.set(new Set());
  }

  showReport(r: ScrubResult): boolean {
    return !r.Error && this.itemCount(r) > 0;
  }


  reportScrubbed(r: ScrubResult): boolean {
    return this.isScrubbed(r) || this.successKind() === "scrub" || this.successKind() === "both";
  }

  toggleStrikeRemoved(): void {
    this.strikeRemoved.update((on) => !on);
  }

  openTarget(r: ScrubResult): string {
    return r.Output || this.primaryOutput();
  }

  actionLabel(entry: HistoryEntry): string {
    switch (entry.Action) {
      case "inspect":
        return this.translate.instant("history.action.inspect");
      case "scrub":
        return this.translate.instant("history.action.scrub");
      case "both":
        return this.translate.instant("history.action.both");
      case "analyze":
        return this.translate.instant("history.action.analyze");
      case "doppler":
        return this.modeLabel(entry);
      default:
        return this.modeLabel(entry);
    }
  }

  kindLabel(entry: HistoryEntry): string {
    switch (entry.Kind) {
      case "audio":
        return this.translate.instant("history.kind.audio");
      case "image":
        return this.translate.instant("history.kind.image");
      default:
        return this.translate.instant("history.kind.video");
    }
  }

  historyName(entry: HistoryEntry): string {
    if (entry.Output) {
      return this.basename(entry.Output);
    }
    return this.basename(entry.Input);
  }

  historyHasSummary(entry: HistoryEntry): boolean {
    if (entry.Action === "analyze") {
      return false;
    }
    return (
      entry.Action === "inspect" ||
      entry.Action === "scrub" ||
      entry.Action === "both" ||
      entry.Items > 0 ||
      entry.Location > 0
    );
  }

  basename(path: string): string {
    const parts = path.replace(/\\/g, "/").split("/");
    return parts[parts.length - 1] || path;
  }

  ext(path: string): string {
    const name = this.basename(path);
    const i = name.lastIndexOf(".");
    return i > 0 ? name.slice(i + 1, i + 6) : "file";
  }

  itemCount(r: ScrubResult): number {
    return (r.Groups ?? []).reduce((n, g) => n + g.Items.length, 0);
  }

  summaryKey(r: ScrubResult): string {
    if (this.itemCount(r) === 0) {
      return "scrub.nothing";
    }
    if (this.isScrubbed(r) || this.successKind() !== "inspect") {
      return "scrub.removed_n";
    }
    return "scrub.found_n";
  }

  groups(r: ScrubResult): ScrubGroup[] {
    return r.Groups ?? [];
  }

  /** Drop chart arrays so the clipboard dump stays readable for debugging. */
  private slimAnalysis(a: AnalyzeResult): Omit<AnalyzeResult, "Spectrum" | "Spectrogram"> {
    const { Spectrum: _s, Spectrogram: _g, ...rest } = a;
    return rest;
  }

  canCopyReport(r: ScrubResult): boolean {
    if (r.Error) {
      return false;
    }
    return (
      (this.itemCount(r) > 0 && this.showReport(r)) ||
      !!this.comparisonFor(r.Input) ||
      !!this.analysisFor(r.Input)
    );
  }

  async copyMetadataJSON(r: ScrubResult): Promise<void> {
    const metadata: Record<string, Record<string, string | null>> = {};
    for (const g of this.groups(r)) {
      const entries: Record<string, string | null> = {};
      for (const it of g.Items) {
        entries[it.Label] = it.Value ? it.Value : null;
      }
      metadata[g.Category] = entries;
    }
    const compare = this.comparisonFor(r.Input);
    const analysis = this.analysisFor(r.Input);
    const payload: Record<string, unknown> = {
      file: this.basename(r.Input),
      input: r.Input,
      output: r.Output || undefined,
      format: r.Format || undefined,
      scrubbed: this.isScrubbed(r),
      hasLocation: r.HasLocation,
      verified: r.Verified,
    };
    if (Object.keys(metadata).length) {
      payload["metadata"] = metadata;
    }
    if (compare) {
      payload["analysis"] = {
        before: this.slimAnalysis(compare.Before),
        after: this.slimAnalysis(compare.After),
      };
    } else if (analysis) {
      payload["analysis"] = this.slimAnalysis(analysis);
    }
    try {
      await navigator.clipboard.writeText(JSON.stringify(payload, null, 2));
      await this.feedback.success(this.translate.instant("scrub.copied_json"));
    } catch (e) {
      await this.feedback.error(e, { operation: "CopyMetadataJSON", tab: "process" });
    }
  }

  modeLabel(entry: HistoryEntry): string {
    if (entry.Mode === "destroy") {
      const strat =
        entry.Strategy === "warp"
          ? this.translate.instant("process.strategy.warp")
          : entry.Strategy === "noise"
            ? this.translate.instant("process.strategy.noise")
            : this.translate.instant("process.strategy.auto");
      return `${this.translate.instant("process.mode.destroy")} · ${strat}`;
    }
    return this.translate.instant("process.mode.strip");
  }

  whenLabel(iso: string): string {
    if (!iso) {
      return "";
    }
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) {
      return iso;
    }
    return d.toLocaleString();
  }
}

function fileExt(path: string): string {
  const base = path.replace(/\\/g, "/").split("/").pop() || path;
  const i = base.lastIndexOf(".");
  return i > 0 ? base.slice(i + 1).toLowerCase() : "";
}

export function isMediaPath(path: string): boolean {
  return MEDIA_EXT.has(fileExt(path));
}

export function isImagePath(path: string): boolean {
  return IMAGE_EXT.has(fileExt(path));
}
