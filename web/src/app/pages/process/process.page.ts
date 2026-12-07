import { NgTemplateOutlet } from "@angular/common";
import { takeUntilDestroyed } from "@angular/core/rxjs-interop";
import { NavigationStart, Router } from "@angular/router";
import { filter } from "rxjs";
import {
  Component,
  ElementRef,
  Injector,
  OnDestroy,
  OnInit,
  afterNextRender,
  computed,
  effect,
  inject,
  signal,
  untracked,
  viewChild,
} from "@angular/core";
import { IonButton, IonIcon, IonLabel, IonModal, IonPopover, IonProgressBar, IonSegment, IonSegmentButton, IonToggle } from "@ionic/angular";
import { TranslatePipe, TranslateService } from "@ngx-translate/core";
import {
  AnalyzeCompare,
  AnalyzeResult,
  FileItem,
  HistoryEntry,
  ProgressEvent as PipelineProgress,
  Redaction,
  VideoRedaction,
  RedactSaved,
  RefCheck,
  RedactStyle,
  RunRequest,
  RunResult,
  ScrubGroup,
  NearestPlace,
  ScrubItem,
  ScrubResult,
} from "../../models/bridge";
import { AudioChartsComponent } from "../../components/audio-charts/audio-charts.component";
import { CheckState } from "../../components/redact-check/check-model";
import { RedactCheckComponent } from "../../components/redact-check/redact-check.component";
import { RedactEditorComponent } from "../../components/redact-editor/redact-editor.component";
import { SavedVideo, VideoRedactEditorComponent } from "../../components/video-redact-editor/video-redact-editor.component";
import { VideoCheckComponent } from "../../components/video-check/video-check.component";
import { VideoResultComponent } from "../../components/video-result/video-result.component";
import { Coord, resolveCoords } from "../../components/scrub-map/gps";
import { ScrubMapComponent } from "../../components/scrub-map/scrub-map.component";
import { AddressLookupComponent } from "../../components/address-lookup/address-lookup.component";
import { mediaKind } from "../../components/audio-charts/chart-math";
import { ApiService } from "../../services/api.service";
import { PluralPipe } from "../../pipes/plural.pipe";
import { FeedbackService } from "../../services/feedback.service";
import { LocaleService } from "../../services/locale.service";

/** Photos the redaction editor can open; output is JPEG or PNG. */
const REDACT_EXT = new Set(["jpg", "jpeg", "png", "heic", "heif"]);

const IMAGE_EXT = new Set([
  "jpg",
  "jpeg",
  "png",
  "webp",
  "heic",
  "heif",
  "avif",
]);

type PageView = "form" | "success" | "redact" | "redact-video" | "video-result" | "redacted";

/** One photo's outcome in a redaction review. */
export interface RedactResult {
  /** The source file's name. */
  readonly name: string;
  readonly outcome: "saved" | "skipped" | "failed";
  readonly saved?: RedactSaved;
  /** The editor's preview of the original photo, for comparison. */
  readonly original?: { readonly preview: string; readonly width: number; readonly height: number };
}

/** How a saved result card shows the photo. */
export type ResultView = "redacted" | "original" | "side";
type StrengthLevel = "gentle" | "standard" | "strong";

// 0 lets the backend pick its default (0.85).
const STRENGTH_VALUES: Record<StrengthLevel, number> = {
  gentle: 0.5,
  standard: 0,
  strong: 1,
};
type SuccessKind = "inspect" | "scrub" | "doppler" | "both" | "analyze";
const SUCCESS_TITLE: Record<SuccessKind, string> = {
  inspect: "scrub.summary.found",
  scrub: "scrub.summary.removed",
  doppler: "process.success.doppler",
  both: "process.success.both",
  analyze: "analyze.summary",
};
const STRATEGY_ICONS: Record<string, string> = { auto: "sparkles-outline", warp: "swap-horizontal-outline", noise: "pulse-outline" };
const HISTORY_CATEGORIES = ["Location", "Device", "Time", "Other"] as const;
type CompareSide = "before" | "after";

/** Band levels at or below this are reported as silent. */
const SILENT_DB = -90;
/** Steady tone strength words, by rise over neighbouring sound (dB). */
const TONE_STRONG_DB = 10;
const TONE_CLEAR_DB = 6;

/** A range within 10 % reads better as one "about" figure. */
function narrow(lo: number, hi: number): boolean {
  return hi <= lo * 1.1;
}

function roundSpeed(v: number): number {
  return Math.max(5, Math.round(v / 5) * 5);
}

/** Distance rounded the way a person would say it. */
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
    PluralPipe,
    RedactCheckComponent,
    RedactEditorComponent,
    VideoRedactEditorComponent,
    VideoResultComponent,
    VideoCheckComponent,
    TranslatePipe,
    ScrubMapComponent,
    AddressLookupComponent,
  ],
  templateUrl: "./process.page.html",
})
export class ProcessPage implements OnInit, OnDestroy {
  private readonly api = inject(ApiService);
  private readonly feedback = inject(FeedbackService);
  private readonly translate = inject(TranslateService);
  private readonly locale = inject(LocaleService);
  private readonly injector = inject(Injector);
  private readonly redactEditor = viewChild(RedactEditorComponent);
  private readonly videoEditor = viewChild(VideoRedactEditorComponent);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private unsub: (() => void) | null = null;
  // The page stays alive behind Settings; a playing video must not keep playing there.
  private readonly pauseOnLeave = inject(Router)
    .events.pipe(
      filter((e) => e instanceof NavigationStart),
      takeUntilDestroyed(),
    )
    .subscribe(() => this.host.nativeElement.querySelectorAll("video").forEach((v) => v.pause()));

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
  readonly redact = signal(false);
  /** The style suggested and new boxes start with in the editor. */
  readonly redactStyle = signal<RedactStyle>("box");
  /** The cloak is for photos only. */
  readonly redactStyles = computed<readonly RedactStyle[]>(() =>
    this.redactVideo() ? ["box", "blur"] : ["box", "blur", "cloak"],
  );
  /** The photo open in the redaction editor. */
  readonly redaction = signal<Redaction | null>(null);
  readonly redactOpening = signal(false);
  /** File-list indices the editor steps through, and where it is. */
  readonly redactQueue = signal<readonly number[]>([]);
  readonly redactPos = signal(0);
  readonly redactPosition = computed(() => ({ n: this.redactPos() + 1, total: this.redactQueue().length }));
  /** What happened to each photo in the review, in list order. */
  readonly redactResults = signal<readonly RedactResult[]>([]);
  /** Each result card's view, by index; redacted when unset. */
  readonly resultViews = signal<ReadonlyMap<number, ResultView>>(new Map());
  /** Each saved copy's recognition check, by result index. */
  readonly redactChecks = signal<ReadonlyMap<number, CheckState>>(new Map());
  readonly resultViewOptions: readonly ResultView[] = ["redacted", "original", "side"];
  readonly redactSummary = computed(() => {
    const rs = this.redactResults();
    const count = (o: RedactResult["outcome"]) => rs.filter((r) => r.outcome === o).length;
    return { saved: count("saved"), skipped: count("skipped"), failed: count("failed") };
  });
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

  readonly dopplerBlockedReason = computed(() =>
    this.files().length && !this.dopplerAllowed() ? "process.doppler.not_media" : "",
  );

  /** Redaction opens JPEG, PNG, and HEIC photos, one after another, or one video on its own. */
  readonly redactAllowed = computed(() => {
    const fs = this.files();
    return (fs.length > 0 && fs.every((f) => isRedactablePath(f.Input))) || this.redactVideo();
  });

  /** The list is a single video, which redaction reviews on its own. */
  readonly redactVideo = computed(() => {
    const fs = this.files();
    return fs.length === 1 && mediaKind(fs[0].Input) === "video";
  });

  /** Some file in the list is a video, whose faces are best hidden after anti-Doppler. */
  readonly hasVideo = computed(() => this.files().some((f) => this.isVideo(f.Input)));

  readonly isVideo = (path: string) => mediaKind(path) === "video";

  /** A cloak chosen for photos becomes a blur when the list turns into a video. */
  private readonly videoStyle = effect(() => {
    if (this.redactVideo() && this.redactStyle() === "cloak") {
      untracked(() => this.redactStyle.set("blur"));
    }
  });

  /** The video open for review. */
  readonly videoRedaction = signal<VideoRedaction | null>(null);
  /** The last save of that video, shown in its result. */
  readonly videoSaved = signal<SavedVideo | null>(null);

  readonly redactBlockedReason = computed(() =>
    this.files().length && !this.redactAllowed() ? "process.redact.not_photo" : "",
  );

  /** Analyze reads video and audio; images in the list are only checked. */
  readonly analyzeAllowed = computed(() => this.files().some((f) => isMediaPath(f.Input)));

  readonly analyzeBlockedReason = computed(() =>
    this.files().length && !this.analyzeAllowed() ? "process.analyze.not_media" : "",
  );

  /** Orientation only matters when writing a scrubbed image copy. */
  readonly showOrientation = computed(() => this.scrub() && this.files().some((f) => isImagePath(f.Input)));

  readonly showOptions = computed(
    () => this.files().length > 0 && (this.showOrientation() || this.doppler() || this.redact()),
  );

  readonly showFileOutputs = computed(() => {
    if (this.inspect() || this.analyze() || this.redact() || (!this.scrub() && !this.doppler())) {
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
    if (this.busy() || this.redactOpening() || !this.files().length) {
      return false;
    }
    if (this.redact()) {
      return this.redactAllowed();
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
    if (this.redact()) {
      return this.redactOpening() ? "redact.opening" : "process.run.redact";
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

  readonly fixed = (n: number, digits: number) => this.locale.formatFixed(n, digits);
  readonly successTitleKey = computed(() => SUCCESS_TITLE[this.successKind()]);
  /** "Found 3 items in 2 files", with both counts pluralised for the language. */
  readonly scrubTitle = computed(() => this.scrubCountTitle(this.successKind() === "inspect" ? "inspect" : "scrub"));

  readonly actionOptions = [
    { id: "inspect", icon: "search-outline", on: this.inspect, toggle: () => this.toggleInspect() },
    { id: "scrub", icon: "brush-outline", on: this.scrub, toggle: () => this.toggleScrub() },
    {
      id: "doppler",
      icon: "pulse-outline",
      on: this.doppler,
      toggle: () => this.toggleDoppler(),
      allowed: this.dopplerAllowed,
      blocked: this.dopplerBlockedReason,
    },
    {
      id: "analyze",
      icon: "analytics-outline",
      on: this.analyze,
      toggle: () => this.toggleAnalyze(),
      allowed: this.analyzeAllowed,
      blocked: this.analyzeBlockedReason,
    },
    {
      id: "redact",
      icon: "eye-off-outline",
      on: this.redact,
      toggle: () => this.toggleRedact(),
      allowed: this.redactAllowed,
      blocked: this.redactBlockedReason,
    },
  ];
  readonly strategyIcons = STRATEGY_ICONS;
  readonly historyCategories = HISTORY_CATEGORIES;

  ngOnInit(): void {
    const on = window.runtime?.EventsOn;
    if (on) {
      this.unsub = on<PipelineProgress>("noppler:progress", (p) => {
        // The redaction editors show their own save progress.
        if (p.Stage === "cloak" || p.Stage === "render" || p.Stage === "check") {
          return;
        }
        const raw = Math.max(0, Math.min(100, Number(p.Percent) || 0));
        // Keep the meter non-decreasing within a busy run so remapped phases
        // never flash the bar backwards if a late child event slips through.
        const pct = this.busy() ? Math.max(this.progressPercent(), raw) : raw;
        this.progressPercent.set(pct);
        if (p.Stage === "detect") {
          this.progress.set(this.translate.instant("video.scanning", { percent: pct }));
          return;
        }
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

  /**
   * Opens the queued photo at pos in the editor. A photo that cannot be read
   * is reported and the queue moves on to the next one.
   */
  private async openRedactionAt(pos: number): Promise<void> {
    const queue = this.redactQueue();
    if (pos >= queue.length) {
      this.finishRedaction();
      return;
    }
    this.redactPos.set(pos);
    this.redactOpening.set(true);
    let opened = false;
    try {
      await this.guard("OpenRedaction", async () => {
        this.redaction.set(await this.api.backend.OpenRedaction(queue[pos]));
        this.view.set("redact");
        opened = true;
        // The run button sits low on the form; start each photo at the top of the page.
        afterNextRender(() => this.host.nativeElement.scrollIntoView?.({ block: "start" }), {
          injector: this.injector,
        });
      });
    } finally {
      this.redactOpening.set(false);
    }
    if (!opened) {
      const file = this.files()[queue[pos]]?.Input ?? "";
      this.redactResults.update((rs) => [...rs, { name: this.basename(file), outcome: "failed" }]);
      await this.openRedactionAt(pos + 1);
    }
  }

  /** Finds the faces in the one video in the list, with progress and Cancel, then opens the review. */
  private async openVideo(): Promise<void> {
    this.busy.set(true);
    this.progressPercent.set(0);
    this.progress.set(this.translate.instant("video.scanning", { percent: 0 }));
    try {
      const v = await this.api.backend.OpenVideoRedaction(0);
      if (v.Cancelled) {
        return;
      }
      this.videoRedaction.set(v);
      this.view.set("redact-video");
      afterNextRender(() => this.host.nativeElement.scrollIntoView?.({ block: "start" }), {
        injector: this.injector,
      });
    } catch (e) {
      await this.feedback.error(e, { operation: "OpenVideoRedaction", tab: "process" });
    } finally {
      this.busy.set(false);
      this.progress.set("");
      this.progressPercent.set(0);
    }
  }

  /** Shows the saved video; the review stays open behind it to go back to. */
  showVideoResult(saved: SavedVideo): void {
    this.videoSaved.set(saved);
    this.view.set("video-result");
    afterNextRender(() => this.host.nativeElement.scrollIntoView?.({ block: "start" }), {
      injector: this.injector,
    });
  }

  backToVideoReview(): void {
    this.view.set("redact-video");
  }

  /** Releases the open video and its review copy. */
  private releaseVideo(): void {
    const v = this.videoRedaction();
    if (v) {
      void this.api.backend.CloseVideoRedaction(v.SessionID).catch(() => undefined);
    }
    this.videoRedaction.set(null);
    this.videoSaved.set(null);
  }

  /** Leaves the video review for the form. */
  closeVideo(): void {
    this.releaseVideo();
    this.view.set("form");
    afterNextRender(
      () => this.host.nativeElement.querySelector<HTMLElement>('.mode-option[data-action="redact"]')?.focus(),
      { injector: this.injector },
    );
  }

  /** The editor saved (with the copy) or skipped (null) its photo: open the next, or finish. */
  nextRedaction(saved: RedactSaved | null): Promise<void> {
    const r = this.redaction();
    const name = r?.Name ?? "";
    const original = r ? { preview: r.Preview, width: r.PreviewWidth, height: r.PreviewHeight } : undefined;
    this.redactResults.update((rs) => [
      ...rs,
      saved ? { name, outcome: "saved", saved, original } : { name, outcome: "skipped" },
    ]);
    return this.openRedactionAt(this.redactPos() + 1);
  }

  /**
   * Ends the review: shows what was saved, or goes back to the form when
   * nothing was. The editor closes its session as it goes.
   */
  finishRedaction(): void {
    const wasOpen = this.view() === "redact";
    this.redaction.set(null);
    this.redactQueue.set([]);
    this.redactPos.set(0);
    if (this.redactSummary().saved > 0) {
      this.view.set("redacted");
      void this.runRedactChecks();
      afterNextRender(() => this.host.nativeElement.scrollIntoView?.({ block: "start" }), {
        injector: this.injector,
      });
      return;
    }
    this.view.set("form");
    if (wasOpen) {
      afterNextRender(
        () => this.host.nativeElement.querySelector<HTMLElement>('.mode-option[data-action="redact"]')?.focus(),
        { injector: this.injector },
      );
    }
  }

  /** Checks each saved copy in turn, one at a time: the check is heavy and its results arrive without moving anything. */
  private async runRedactChecks(): Promise<void> {
    const results = this.redactResults();
    this.redactChecks.set(new Map());
    const setState = (i: number, state: CheckState) => this.redactChecks.update((m) => new Map(m).set(i, state));
    for (const [i, r] of results.entries()) {
      if (!r.saved?.Path) continue;
      setState(i, { status: "loading" });
    }
    for (const [i, r] of results.entries()) {
      if (!r.saved?.Path) continue;
      try {
        const check = await this.api.backend.CheckRedactionSaved(r.saved.Path);
        if (this.redactResults() !== results) return;
        setState(i, { status: "ready", check });
      } catch (e) {
        if (this.redactResults() !== results) return;
        setState(i, { status: "failed" });
        await this.feedback.error(e, { operation: "CheckRedactionSaved", tab: "process" });
      }
    }
  }

  private readonly comparers = new Map<string, (faceIndex: number) => Promise<RefCheck>>();

  /** A stable compare function per saved copy, so the check component's input does not change on every render. */
  comparerFor(path: string): (faceIndex: number) => Promise<RefCheck> {
    let fn = this.comparers.get(path);
    if (!fn) {
      fn = (faceIndex) => this.api.backend.CompareRedactionReference(path, faceIndex);
      this.comparers.set(path, fn);
    }
    return fn;
  }

  resultCheck(index: number): CheckState | undefined {
    return this.redactChecks().get(index);
  }

  /** The editor's Save, shown in the page header beside the title. */
  readonly redactCanSave = computed(() => this.redactEditor()?.canSave() ?? false);
  readonly redactSaving = computed(() => this.redactEditor()?.saving() ?? false);

  saveRedaction(): Promise<void> {
    return this.redactEditor()?.save() ?? Promise.resolve();
  }

  /** The video review's Save, in the same place. */
  readonly videoCanSave = computed(() => this.videoEditor()?.canSave() ?? false);
  readonly videoSaving = computed(() => this.videoEditor()?.saving() ?? false);

  saveVideo(): Promise<void> {
    return this.videoEditor()?.save() ?? Promise.resolve();
  }

  ngOnDestroy(): void {
    this.releaseVideo();
    this.unsub?.();
  }

  /** Runs a backend call, reporting any failure in the error modal. */
  private async guard(operation: string, fn: () => Promise<void>): Promise<void> {
    try {
      await fn();
    } catch (e) {
      await this.feedback.error(e, { operation, tab: "process" });
    }
  }

  /** Turns off actions the current, non-empty file list no longer supports. */
  private dropBlockedActions(): void {
    if (this.files().length && !this.dopplerAllowed()) {
      this.doppler.set(false);
    }
    if (!this.analyzeAllowed()) {
      this.analyze.set(false);
    }
    if (!this.redactAllowed()) {
      this.redact.set(false);
    }
  }

  chooseFiles(): Promise<void> {
    return this.guard("SelectFiles", async () => {
      const picked = await this.api.backend.SelectFiles();
      if (picked?.length) {
        this.files.set(this.mergeFileFlags(picked));
        this.scrubResults.set([]);
        this.primaryOutput.set("");
        this.dropBlockedActions();
      }
    });
  }

  addMoreFiles(): Promise<void> {
    return this.guard("AddFiles", async () => {
      const picked = await this.api.backend.AddFiles();
      if (picked?.length) {
        this.files.set(this.mergeFileFlags(picked));
        this.dropBlockedActions();
      }
    });
  }

  clearFiles(): Promise<void> {
    return this.guard("ClearFiles", async () => {
      await this.api.backend.ClearFiles();
      this.files.set([]);
      this.resetResults();
      this.doppler.set(false);
      this.inspect.set(false);
      this.analyze.set(false);
      this.redact.set(false);
      this.analyzeResults.set([]);
      this.comparisons.set([]);
      this.scrub.set(true);
    });
  }

  removeFile(index: number): Promise<void> {
    return this.guard("RemoveFile", async () => {
      const left = await this.api.backend.RemoveFile(index);
      this.files.set(this.mergeFileFlags(left ?? []));
      this.scrubResults.set([]);
      this.primaryOutput.set("");
      this.dropBlockedActions();
    });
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

  chooseFileOutput(index: number): Promise<void> {
    return this.guard("SelectFileOutput", async () => {
      const path = await this.api.backend.SelectFileOutput(index, this.doppler());
      if (!path) {
        return;
      }
      this.files.update((list) =>
        list.map((item, i) => (i === index ? { ...item, Output: path } : item)),
      );
    });
  }

  clearFileOutput(index: number): Promise<void> {
    return this.guard("ClearFileOutput", async () => {
      await this.api.backend.ClearFileOutput(index);
      this.files.update((list) =>
        list.map((item, i) => (i === index ? { ...item, Output: "" } : item)),
      );
    });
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
      this.redact.set(false);
    }
  }

  toggleScrub(): void {
    const next = !this.scrub();
    this.scrub.set(next);
    if (next) {
      this.inspect.set(false);
      this.analyze.set(false);
      this.redact.set(false);
    }
  }

  /** A redacted copy is built from pixels alone, so it stands alone: scrubbing is built in. */
  toggleRedact(): void {
    if (!this.redactAllowed()) {
      return;
    }
    const next = !this.redact();
    this.redact.set(next);
    if (next) {
      this.inspect.set(false);
      this.scrub.set(false);
      this.doppler.set(false);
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
      this.redact.set(false);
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
      this.redact.set(false);
    }
  }

  resultView(index: number): ResultView {
    return this.resultViews().get(index) ?? "redacted";
  }

  setResultView(index: number, view: ResultView): void {
    this.resultViews.update((m) => new Map(m).set(index, view));
  }

  async processMore(): Promise<void> {
    this.releaseVideo();
    await this.clearFiles();
    this.redactResults.set([]);
    this.view.set("form");
    this.successKind.set("scrub");
    this.analyzeResults.set([]);
    this.comparisons.set([]);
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
    this.resetResults();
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
    await this.guard("ReuseInput", async () => {
      await this.api.backend.ReuseInput(input);
      this.files.set([{ Input: input, Output: "" }]);
      this.inspect.set(false);
      this.analyze.set(false);
      this.scrub.set(wantScrub);
      this.doppler.set(wantDoppler);
      this.view.set("form");
      this.resetResults();
    });
  }

  /**
   * Open face redaction on an anti-Doppler output. In this order the sound is
   * encoded once: redaction keeps the AAC anti-Doppler wrote, while
   * anti-Doppler after redaction re-encodes sound redaction already had to
   * convert (Opus, FLAC, PCM).
   */
  async hideFacesIn(path: string): Promise<void> {
    if (this.busy()) {
      return;
    }
    await this.guard("ReuseInput", async () => {
      await this.api.backend.ReuseInput(path);
      this.files.set([{ Input: path, Output: "" }]);
      this.inspect.set(false);
      this.scrub.set(false);
      this.doppler.set(false);
      this.analyze.set(false);
      this.redact.set(true);
      this.view.set("form");
      this.resetResults();
    });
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

  /** Clears the shown results, expanded cards and sections, and progress. */
  private resetResults(): void {
    this.shownMap.set(null);
    this.scrubResults.set([]);
    this.primaryOutput.set("");
    this.revealed.set(new Set());
    this.sectionOpen.set(new Set());
    this.clearProgress();
  }

  async run(): Promise<void> {
    if (!this.canRun()) {
      return;
    }
    if (this.redact() && this.redactVideo()) {
      await this.openVideo();
      return;
    }
    if (this.redact()) {
      this.redactQueue.set(this.files().map((_, i) => i));
      this.redactResults.set([]);
      this.resultViews.set(new Map());
      await this.openRedactionAt(0);
      return;
    }
    this.busy.set(true);
    this.resetResults();
    this.analyzeResults.set([]);
    this.comparisons.set([]);
    try {
      const fileReplace = this.files().map((f) => !!f.ReplaceOriginal);
      const res: RunResult = await this.api.backend.Run({
        Inspect: this.inspect(),
        Scrub: this.scrub(),
        Doppler: this.doppler(),
        Analyze: this.analyze(),
        Mode: this.mode(),
        Strategy: this.strategy(),
        KeepOrientation: this.keepOrientation(),
        ReplaceOriginal: fileReplace.some(Boolean),
        ReplaceFiles: fileReplace,
        ...this.dopplerSettings(),
      });
      this.applySuccess(res);
    } catch (e) {
      await this.feedback.error(e, { operation: "Run", tab: "process" });
    } finally {
      this.busy.set(false);
      this.clearProgress();
    }
  }

  private applySuccess(res: RunResult): void {
    if (res.AnalyzeResults && !res.InspectOnly) {
      this.showAnalysis(res.AnalyzeResults);
      return;
    }
    this.analyzeResults.set(res.AnalyzeResults ?? []);
    this.comparisons.set(res.Comparisons ?? []);
    this.compareSide.set(new Map());
    this.scrubResults.set(res.ScrubResults ?? []);
    this.primaryOutput.set(res.Output || "");
    this.openFirstCard();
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
    if (res.DidScrub || res.DidDoppler) {
      const kind = this.successKind();
      const toast = kind === "doppler" || kind === "both" ? kind : "scrub";
      void this.feedback.success(this.translate.instant(`process.success.${toast}_toast`));
    } else if (res.InspectOnly) {
      void this.feedback.success(
        this.scrubCountTitle("inspect"),
      );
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
    const n = (key: string, count: number) => this.locale.plural(key, count);
    const out: { text: string; warn: boolean }[] = [];
    const confirmed = a.Passes.filter((p) => !p.Possible);
    const moving = confirmed.filter((p) => !p.DenseComb).length;
    const rotors = confirmed.length - moving;
    const possible = a.Passes.length - confirmed.length;
    if (moving) {
      out.push({ text: n("analyze.take.passes", moving), warn: true });
    }
    if (rotors) {
      out.push({ text: t("analyze.take.rotor", { count: rotors }), warn: true });
    }
    if (possible) {
      out.push({ text: n("analyze.take.possible", possible), warn: false });
    }
    const noise = this.noiseCounts(a);
    if (noise.swells) {
      out.push({ text: n("analyze.take.noise", noise.swells), warn: true });
    }
    if (noise.distant) {
      out.push({ text: n("analyze.take.rumble_distant", noise.distant), warn: false });
    }
    if (noise.rumbles > noise.distant) {
      out.push({ text: n("analyze.take.rumble", noise.rumbles - noise.distant), warn: false });
    }
    const aircraft = a.Aircraft?.length ?? 0;
    if (aircraft) {
      out.push({ text: n("analyze.take.aircraft", aircraft), warn: false });
    }
    const clear = a.Lines.filter((l) => l.DB >= TONE_CLEAR_DB).length;
    if (clear) {
      out.push({ text: n(processed ? "analyze.take.tones_left" : "analyze.take.tones", clear), warn: true });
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
    const time = this.locale.formatFixed(p.ClosestSec, 1);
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
        secs: this.locale.formatFixed(p.BendSec ?? 0, 1),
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
      from: this.locale.formatFixed(e.FromSec, 1),
      to: this.locale.formatFixed(e.ToSec, 1),
      peak: this.locale.formatFixed(e.PeakSec, 1),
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
    const p = {
      from: this.locale.formatFixed(s.FromSec, 1),
      to: this.locale.formatFixed(s.ToSec, 1),
      peak: this.locale.formatFixed(s.PeakSec, 1),
      pct: Math.round(s.Score * 100),
    };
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
    return l.Hz >= 100 ? this.locale.formatNumber(l.Hz) : this.locale.formatFixed(l.Hz, 1);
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

  cancel(): Promise<void> {
    return this.guard("Cancel", () => this.api.backend.Cancel());
  }

  async refreshHistory(): Promise<void> {
    try {
      const entries = await this.api.backend.ListHistory();
      this.history.set(entries ?? []);
    } catch {
      this.history.set([]);
    }
  }

  private confirmHistory(action: "clear" | "delete"): Promise<boolean> {
    return this.feedback.confirm({
      header: this.translate.instant(`history.${action}_confirm_title`),
      message: this.translate.instant(`history.${action}_confirm_body`),
      confirmText: this.translate.instant(`history.${action}`),
      cancelText: this.translate.instant("process.cancel"),
    });
  }

  async clearHistory(): Promise<void> {
    if (!(await this.confirmHistory("clear"))) {
      return;
    }
    await this.guard("ClearHistory", async () => {
      await this.api.backend.ClearHistory();
      this.history.set([]);
    });
  }

  async deleteHistory(id: string): Promise<void> {
    if (!(await this.confirmHistory("delete"))) {
      return;
    }
    await this.guard("DeleteHistory", async () => {
      await this.api.backend.DeleteHistory(id);
      this.history.update((list) => list.filter((e) => e.ID !== id));
    });
  }

  reveal(path: string): Promise<void> {
    return this.guard("RevealPath", () => this.api.backend.RevealPath(path));
  }

  reuse(entry: HistoryEntry): Promise<void> {
    return this.guard("ReuseInput", async () => {
      await this.api.backend.ReuseInput(entry.Input);
      this.closeHistory();
      this.files.set([{ Input: entry.Input, Output: "" }]);
      this.view.set("form");
      this.scrubResults.set([]);
      this.primaryOutput.set("");
      // Prefer a write action so the output field is available after reuse.
      const action = entry.Action;
      this.inspect.set(false);
      this.analyze.set(action === "analyze");
      this.scrub.set(action !== "analyze" && action !== "doppler");
      this.doppler.set(action === "doppler" || action === "both");
      if (action === "analyze") {
        return;
      }
      if (entry.Mode === "destroy" || entry.Mode === "strip") {
        this.mode.set(entry.Mode);
      }
      if (entry.Strategy === "auto" || entry.Strategy === "warp" || entry.Strategy === "noise") {
        this.strategy.set(entry.Strategy);
      }
    });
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

  /**
   * The one location shown on a map. Maps load tiles from the network, so
   * one opens only when asked for and closes with its card.
   */
  readonly shownMap = signal<{ input: string; label: string; coord: Coord } | null>(null);

  readonly coordsOf = resolveCoords;

  /** "Near Indianapolis, Indiana, United States", or how far away when the position is outside the town. */
  placeLine(p: NearestPlace): string {
    const place = [p.Name, p.Region, p.Country].filter(Boolean).join(", ");
    if (p.Within) {
      return this.translate.instant("scrub.place.near", { place });
    }
    const km = this.fixed(p.Km, p.Km < 10 ? 1 : 0);
    return this.translate.instant("scrub.place.near_km", { place, km });
  }

  hasPlace(items: ScrubItem[]): boolean {
    return items.some((it) => !!it.Place);
  }

  isMapShown(input: string, label: string): boolean {
    const m = this.shownMap();
    return !!m && m.input === input && m.label === label;
  }

  toggleMap(input: string, item: ScrubItem): void {
    const coord = resolveCoords(item);
    this.shownMap.set(this.isMapShown(input, item.Label) || !coord ? null : { input, label: item.Label, coord });
  }

  isOpen(path: string): boolean {
    return this.revealed().has(path);
  }

  toggleCard(path: string): void {
    const next = new Set(this.revealed());
    if (!next.delete(path)) {
      next.add(path);
    } else if (this.shownMap()?.input === path) {
      this.shownMap.set(null);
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
    return ["inspect", "scrub", "both", "analyze", "redact"].includes(entry.Action)
      ? this.translate.instant(`history.action.${entry.Action}`)
      : this.modeLabel(entry);
  }

  kindLabel(entry: HistoryEntry): string {
    const kind = entry.Kind === "audio" || entry.Kind === "image" ? entry.Kind : "video";
    return this.translate.instant(`history.kind.${kind}`);
  }

  historyName(entry: HistoryEntry): string {
    return this.basename(entry.Output || entry.Input);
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

  private scrubCountTitle(kind: "inspect" | "scrub"): string {
    const { items, files } = this.scrubSummary();
    const filesKey = kind === "inspect" ? "scrub.summary.in_files" : "scrub.summary.from_files";
    return this.locale.plural(SUCCESS_TITLE[kind], items, { files: this.locale.plural(filesKey, files) });
  }

  /** Translates a scrub finding label; raw tag and field names show as they are. */
  scrubLabel(label: string): string {
    const key = `scrub.label.${label.toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^_|_$/g, "")}`;
    const text: string = this.translate.instant(key);
    return text === key ? label : text;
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
    return !r.Error && (this.showReport(r) || !!this.comparisonFor(r.Input) || !!this.analysisFor(r.Input));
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
    await this.guard("CopyMetadataJSON", async () => {
      await navigator.clipboard.writeText(JSON.stringify(payload, null, 2));
      await this.feedback.success(this.translate.instant("scrub.copied_json"));
    });
  }

  modeLabel(entry: HistoryEntry): string {
    if (entry.Mode === "destroy") {
      const strategy = entry.Strategy === "warp" || entry.Strategy === "noise" ? entry.Strategy : "auto";
      const strat = this.translate.instant(`process.strategy.${strategy}`);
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
    return this.locale.formatDate(d);
  }
}

function fileExt(path: string): string {
  const base = path.replace(/\\/g, "/").split("/").pop() || path;
  const i = base.lastIndexOf(".");
  return i > 0 ? base.slice(i + 1).toLowerCase() : "";
}

export function isMediaPath(path: string): boolean {
  return mediaKind(path) !== null;
}

export function isImagePath(path: string): boolean {
  return IMAGE_EXT.has(fileExt(path));
}

export function isRedactablePath(path: string): boolean {
  return REDACT_EXT.has(fileExt(path));
}
