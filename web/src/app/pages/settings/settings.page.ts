import {
  Component,
  ElementRef,
  OnDestroy,
  OnInit,
  WritableSignal,
  computed,
  inject,
  signal,
  viewChild,
} from "@angular/core";
import { DomSanitizer, SafeHtml } from "@angular/platform-browser";
import { IonButton, IonIcon } from "@ionic/angular";
import { TranslatePipe, TranslateService } from "@ngx-translate/core";
import { LogPolicy } from "../../models/bridge";
import { ApiService } from "../../services/api.service";
import { FeedbackService } from "../../services/feedback.service";
import { LocaleService, SUPPORTED_LOCALES } from "../../services/locale.service";
import { ThemePreference, ThemeService } from "../../services/theme.service";
import {
  clampMatchIndex,
  highlightLogMatches,
  LogHighlight,
} from "./log-search";
import { LogView, renderReadableLog } from "./log-format";

const LOG_POLL_MS = 15_000;
const LOG_VIEW_KEY = "noppler.logView";
const DEFAULT_POLICY: LogPolicy = {
  RetainDays: 14,
  MaxTotalMB: 25,
  MaxDays: 1000,
  MaxMB: 25,
  MinDays: 1,
  MinMB: 1,
};

@Component({
  selector: "app-settings-page",
  standalone: true,
  imports: [IonButton, IonIcon, TranslatePipe],
  templateUrl: "./settings.page.html",
})
export class SettingsPage implements OnInit, OnDestroy {
  private readonly theme = inject(ThemeService);
  private readonly localeService = inject(LocaleService);
  private readonly api = inject(ApiService);
  private readonly feedback = inject(FeedbackService);
  private readonly translate = inject(TranslateService);
  private readonly sanitizer = inject(DomSanitizer);
  private readonly logView = viewChild<ElementRef<HTMLElement>>("logView");

  private unsubLogs: (() => void) | null = null;
  private pollTimer: ReturnType<typeof setInterval> | null = null;
  /** False until the first successful scroll-to-tail after logs appear. */
  private logTailReady = false;

  readonly preference = this.theme.preference;
  readonly locale = this.localeService.active;
  readonly version = signal("dev");
  readonly logText = signal("");
  readonly logQuery = signal("");
  readonly logViewMode = signal<LogView>(readLogView());
  readonly matchIndex = signal(0);
  readonly live = signal(false);
  readonly retainDays = signal(DEFAULT_POLICY.RetainDays);
  readonly maxTotalMB = signal(DEFAULT_POLICY.MaxTotalMB);
  /** The saved policy with its limits; edits live in the two signals above. */
  readonly policy = signal(DEFAULT_POLICY);
  readonly policyBusy = signal(false);
  readonly policyOpen = signal(false);

  readonly languages = SUPPORTED_LOCALES;
  readonly logViews: readonly LogView[] = ["readable", "raw"];
  readonly themes = [
    { value: "light", icon: "sunny-outline" },
    { value: "dark", icon: "moon-outline" },
    { value: "system", icon: "desktop-outline" },
  ] as const;
  readonly policyFields = [
    { key: "settings.logs_retain_days", value: this.retainDays, min: "MinDays", max: "MaxDays" },
    { key: "settings.logs_max_mb", value: this.maxTotalMB, min: "MinMB", max: "MaxMB" },
  ] as const;

  readonly policyDirty = computed(
    () =>
      this.retainDays() !== this.policy().RetainDays ||
      this.maxTotalMB() !== this.policy().MaxTotalMB,
  );

  readonly matchCount = computed(() => this.renderLog(this.logText(), -1).count);

  readonly logHtml = computed((): SafeHtml =>
    this.sanitizer.bypassSecurityTrustHtml(this.renderLog(this.logText(), this.matchIndex()).html),
  );

  readonly hasLogText = computed(() => this.logText().length > 0);

  ngOnInit(): void {
    try {
      void this.api.backend.GetVersion().then((v) => this.version.set(v));
    } catch {
      /* bridge optional in browser preview */
    }
    void this.loadLogPolicy();
    void this.refreshLogs(false);
    this.startLiveLogs();
  }

  ngOnDestroy(): void {
    this.unsubLogs?.();
    this.unsubLogs = null;
    if (this.pollTimer) {
      clearInterval(this.pollTimer);
      this.pollTimer = null;
    }
  }

  setTheme(value: ThemePreference): void {
    this.theme.setPreference(value);
  }

  onLangChange(event: Event): void {
    const select = event.target as HTMLSelectElement;
    void this.localeService.setLocale(select.value);
  }

  onLogQuery(event: Event): void {
    const input = event.target as HTMLInputElement;
    this.logQuery.set(input.value);
    this.matchIndex.set(0);
    this.queueScrollToActive();
  }

  clearLogQuery(): void {
    this.logQuery.set("");
    this.matchIndex.set(0);
  }

  onLogSearchKeydown(event: KeyboardEvent): void {
    if (!this.logQuery().trim() || this.matchCount() === 0) {
      return;
    }
    if (event.key === "ArrowDown" || (event.key === "Enter" && !event.shiftKey)) {
      event.preventDefault();
      this.stepMatch(1);
      return;
    }
    if (event.key === "ArrowUp" || (event.key === "Enter" && event.shiftKey)) {
      event.preventDefault();
      this.stepMatch(-1);
    }
  }

  stepMatch(delta: 1 | -1): void {
    const count = this.matchCount();
    if (count <= 0) {
      return;
    }
    this.matchIndex.set(clampMatchIndex(this.matchIndex() + delta, count));
    this.queueScrollToActive();
  }

  async exportLogs(): Promise<void> {
    try {
      // Cancelled save dialog returns "" with no error — do not toast.
      const dest = await this.api.backend.ExportLogs();
      if (!dest) {
        return;
      }
      await this.feedback.success(
        this.translate.instant("toast.logs_exported"),
      );
    } catch (e) {
      await this.feedback.error(e, { operation: "ExportLogs", tab: "settings" });
    }
  }

  toggleLogPolicy(): void {
    if (this.policyOpen()) {
      this.retainDays.set(this.policy().RetainDays);
      this.maxTotalMB.set(this.policy().MaxTotalMB);
      this.policyOpen.set(false);
      return;
    }
    this.policyOpen.set(true);
  }

  onPolicyInput(event: Event, target: WritableSignal<number>): void {
    const n = Number((event.target as HTMLInputElement).value);
    if (!Number.isFinite(n)) {
      return;
    }
    target.set(Math.round(n));
  }

  private async loadLogPolicy(): Promise<void> {
    try {
      const policy = await this.api.backend.GetLogPolicy();
      this.applyLogPolicy(policy);
    } catch {
      /* bridge optional in browser preview */
    }
  }

  async purgeLogs(): Promise<void> {
    if (this.policyBusy()) {
      return;
    }
    const ok = await this.feedback.confirm({
      header: this.translate.instant("settings.logs_purge_confirm_title"),
      message: this.translate.instant("settings.logs_purge_confirm_body"),
      confirmText: this.translate.instant("settings.logs_purge"),
      cancelText: this.translate.instant("process.cancel"),
      danger: true,
    });
    if (!ok) {
      return;
    }
    this.policyBusy.set(true);
    try {
      await this.api.backend.PurgeLogs();
      this.logTailReady = false;
      await this.refreshLogs(false);
      await this.feedback.success(this.translate.instant("settings.logs_purged"));
    } catch (e) {
      await this.feedback.error(e, { operation: "PurgeLogs", tab: "settings" });
    } finally {
      this.policyBusy.set(false);
    }
  }

  async saveLogPolicy(): Promise<void> {
    if (this.policyBusy() || !this.policyDirty()) {
      return;
    }
    const saved = this.policy();
    const days = this.clampInt(this.retainDays(), saved.MinDays, saved.MaxDays, saved.RetainDays);
    const mb = this.clampInt(this.maxTotalMB(), saved.MinMB, saved.MaxMB, saved.MaxTotalMB);
    this.retainDays.set(days);
    this.maxTotalMB.set(mb);
    this.policyBusy.set(true);
    try {
      const policy = await this.api.backend.SetLogPolicy({
        RetainDays: days,
        MaxTotalMB: mb,
      });
      this.applyLogPolicy(policy);
      await this.feedback.success(
        this.translate.instant("settings.logs_policy_saved"),
      );
    } catch (e) {
      await this.feedback.error(e, {
        operation: "SetLogPolicy",
        tab: "settings",
      });
      void this.loadLogPolicy();
    } finally {
      this.policyBusy.set(false);
    }
  }

  private applyLogPolicy(policy: LogPolicy): void {
    this.retainDays.set(policy.RetainDays);
    this.maxTotalMB.set(policy.MaxTotalMB);
    this.policy.set({
      ...policy,
      MinDays: policy.MinDays || DEFAULT_POLICY.MinDays,
      MaxDays: policy.MaxDays || DEFAULT_POLICY.MaxDays,
      MinMB: policy.MinMB || DEFAULT_POLICY.MinMB,
      MaxMB: policy.MaxMB || DEFAULT_POLICY.MaxMB,
    });
  }

  private clampInt(
    value: number,
    min: number,
    max: number,
    fallback: number,
  ): number {
    if (!Number.isFinite(value)) {
      return fallback;
    }
    return Math.min(max, Math.max(min, Math.round(value)));
  }

  async refreshLogs(showError = true): Promise<void> {
    try {
      const text = await this.api.backend.ReadLogs();
      this.applyLogText(text ?? "");
    } catch (e) {
      if (showError) {
        await this.feedback.error(e, { operation: "ReadLogs", tab: "settings" });
      }
    }
  }

  private startLiveLogs(): void {
    const on = window.runtime?.EventsOn;
    if (on) {
      this.unsubLogs = on<string>("noppler:logs", (data) => {
        if (typeof data === "string") {
          this.applyLogText(data);
          this.live.set(true);
        }
      });
      this.live.set(true);
    }
    this.pollTimer = setInterval(() => {
      void this.refreshLogs(false);
    }, LOG_POLL_MS);
  }

  private applyLogText(text: string): void {
    const searching = !!this.logQuery().trim();
    // First paint has no #logView yet (@if hasLogText); always open on the tail.
    const stickBottom =
      !searching && (!this.logTailReady || this.isNearBottom());
    this.logText.set(text);
    this.matchIndex.set(clampMatchIndex(this.matchIndex(), this.renderLog(text, -1).count));
    if (searching) {
      this.queueScrollToActive();
      return;
    }
    if (stickBottom) {
      this.queueScrollToBottom();
    }
  }

  setLogView(mode: LogView): void {
    this.logViewMode.set(mode);
    try {
      localStorage.setItem(LOG_VIEW_KEY, mode);
    } catch {
      /* storage unavailable: the choice lasts for this session */
    }
    this.matchIndex.set(clampMatchIndex(this.matchIndex(), this.matchCount()));
    if (this.logQuery().trim()) {
      this.queueScrollToActive();
    } else {
      this.queueScrollToBottom();
    }
  }

  // Both views count matches in the text they show, so the counts can differ.
  private renderLog(text: string, activeIndex: number): LogHighlight {
    const query = this.logQuery();
    if (this.logViewMode() === "raw") {
      return highlightLogMatches(text, query, activeIndex);
    }
    return renderReadableLog(text, query, activeIndex, (ymd) => this.localeService.formatDay(ymd));
  }

  private isNearBottom(): boolean {
    const el = this.logView()?.nativeElement;
    if (!el) {
      return true;
    }
    return el.scrollHeight - el.scrollTop - el.clientHeight < 48;
  }

  private queueScrollToActive(): void {
    requestAnimationFrame(() => {
      requestAnimationFrame(() => this.scrollToActive());
    });
  }

  private queueScrollToBottom(attempts = 0): void {
    requestAnimationFrame(() => {
      const el = this.logView()?.nativeElement;
      if (!el) {
        // ViewChild appears only after hasLogText flips true — retry briefly.
        if (attempts < 12) {
          this.queueScrollToBottom(attempts + 1);
        }
        return;
      }
      el.scrollTop = el.scrollHeight;
      this.logTailReady = true;
    });
  }

  private scrollToActive(): void {
    const root = this.logView()?.nativeElement;
    if (!root) {
      return;
    }
    const active = root.querySelector<HTMLElement>(".log-hit-active");
    active?.scrollIntoView({ block: "center", inline: "nearest" });
  }
}

function readLogView(): LogView {
  try {
    return localStorage.getItem(LOG_VIEW_KEY) === "raw" ? "raw" : "readable";
  } catch {
    return "readable";
  }
}
