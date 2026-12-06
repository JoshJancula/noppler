import { ChangeDetectionStrategy, Component, computed, inject, input, signal } from "@angular/core";
import { IonButton } from "@ionic/angular";
import { TranslatePipe } from "@ngx-translate/core";
import { RefCheck } from "../../models/bridge";
import { FeedbackService } from "../../services/feedback.service";
import { LocaleService } from "../../services/locale.service";
import { CheckState, VERDICT_MARK, appliedKey, faceVerdict, percentDigits, refEmphasis, refVerdict, splitAtVerdict } from "./check-model";
import { FaceCheck } from "../../models/bridge";
import { TranslateService } from "@ngx-translate/core";

/** The recognition check of one saved photo: what was applied to each face and how one test model scored it. */
@Component({
  selector: "app-redact-check",
  imports: [IonButton, TranslatePipe],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: "./redact-check.component.html",
})
export class RedactCheckComponent {
  private readonly locale = inject(LocaleService);
  private readonly feedback = inject(FeedbackService);

  readonly state = input.required<CheckState>();
  /** Compares the face at this index with another photo of the person (the backend opens its own file dialog). */
  readonly compare = input.required<(faceIndex: number) => Promise<RefCheck>>();
  /** True when the boxes changed since this check ran: the numbers are shown as out of date. */
  readonly stale = input(false);
  /** Shows the section's own heading; a dialog that already has a title turns it off. */
  readonly heading = input(true);
  /** Faces being compared, and each finished comparison, by face index. */
  protected readonly comparing = signal<ReadonlySet<number>>(new Set());
  protected readonly refs = signal<ReadonlyMap<number, RefCheck>>(new Map());

  protected readonly check = computed(() => {
    const s = this.state();
    return s.status === "ready" ? s.check : null;
  });
  protected readonly hasCloak = computed(() => !!this.check()?.Faces.some((f) => f.Covered && f.Style === "cloak"));
  private readonly translate = inject(TranslateService);
  protected readonly thresholdPct = computed(() => this.pct(this.check()?.Threshold ?? 0));
  protected readonly refVerdict = refVerdict;
  protected readonly refEmphasis = refEmphasis;
  protected readonly appliedKey = appliedKey;
  protected readonly faceVerdict = faceVerdict;

  /** A similarity as a percentage in the active language: a decimal only near the threshold, so 36% and 36.4% stay apart. */
  protected pct(similarity: number): string {
    const digits = percentDigits(similarity, this.check()?.Threshold ?? 0);
    return new Intl.NumberFormat(this.locale.active(), { style: "percent", minimumFractionDigits: digits, maximumFractionDigits: digits }).format(similarity);
  }

  /** The face's sentence, split around the word that is drawn as a pill. */
  protected sentence(f: FaceCheck): { before: string; after: string } {
    return splitAtVerdict(
      this.translate.instant("redact.check.line_found", {
        verdict: VERDICT_MARK,
        percent: this.pct(f.Similarity),
        threshold: this.thresholdPct(),
      }),
    );
  }

  protected opacityPercent(opacity: number): string {
    return this.locale.formatNumber(opacity * 100, 0);
  }

  /** Asks the backend (native dialog) for another photo of the person and compares this face with it. */
  protected async compareFace(index: number): Promise<void> {
    this.comparing.update((s) => new Set(s).add(index));
    try {
      const ref = await this.compare()(index);
      if (!ref.Cancelled) {
        this.refs.update((m) => new Map(m).set(index, ref));
      }
    } catch (e) {
      await this.feedback.error(e, { operation: "CompareRedaction", tab: "process" });
    } finally {
      this.comparing.update((s) => {
        const next = new Set(s);
        next.delete(index);
        return next;
      });
    }
  }
}
