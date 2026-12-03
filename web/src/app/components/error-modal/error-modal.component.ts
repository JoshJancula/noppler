import { JsonPipe } from "@angular/common";
import { Component, Input, OnInit, inject, signal } from "@angular/core";
import { IonButton, IonIcon, ModalController } from "@ionic/angular";
import { TranslatePipe, TranslateService } from "@ngx-translate/core";
import { AppErrorPayload } from "../../models/app-error";
import { LocaleService } from "../../services/locale.service";

@Component({
  selector: "app-error-modal",
  standalone: true,
  imports: [IonButton, IonIcon, JsonPipe, TranslatePipe],
  templateUrl: "./error-modal.component.html",
})
export class ErrorModalComponent implements OnInit {
  private readonly modal = inject(ModalController);
  private readonly translate = inject(TranslateService);
  protected readonly locale = inject(LocaleService);

  @Input() error: AppErrorPayload | string | null = null;

  readonly showExtraDetails = signal(false);
  readonly showRawJson = signal(false);
  readonly copied = signal(false);

  payload: AppErrorPayload = {
    message: "",
    timestamp: new Date().toISOString(),
  };

  ngOnInit(): void {
    if (typeof this.error === "string" || this.error == null) {
      this.payload = {
        message:
          typeof this.error === "string" && this.error
            ? this.error
            : this.translate.instant("error.generic"),
        timestamp: new Date().toISOString(),
      };
      return;
    }
    this.payload = {
      ...this.error,
      message: this.error.message || this.translate.instant("error.generic"),
      timestamp: this.error.timestamp || new Date().toISOString(),
    };
  }

  dismiss(): void {
    void this.modal.dismiss(undefined, "cancel");
  }

  toggleDetails(): void {
    this.showExtraDetails.update((v) => !v);
  }

  toggleRawJson(): void {
    this.showRawJson.update((v) => !v);
  }

  relayObject(): Record<string, unknown> {
    return { ...this.payload };
  }

  async copyRelay(): Promise<void> {
    const text = JSON.stringify(this.relayObject(), null, 2);
    try {
      await navigator.clipboard.writeText(text);
      this.copied.set(true);
      window.setTimeout(() => this.copied.set(false), 2000);
    } catch {
      const area = document.createElement("textarea");
      area.value = text;
      document.body.appendChild(area);
      area.select();
      document.execCommand("copy");
      document.body.removeChild(area);
      this.copied.set(true);
      window.setTimeout(() => this.copied.set(false), 2000);
    }
  }
}
