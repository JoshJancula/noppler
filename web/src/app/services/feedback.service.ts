import { Injectable, inject } from "@angular/core";
import { ModalController, ToastController } from "@ionic/angular";
import { ConfirmModalComponent } from "../components/confirm-modal/confirm-modal.component";
import { ErrorModalComponent } from "../components/error-modal/error-modal.component";
import { AppErrorPayload, appErrorFromUnknown } from "../models/app-error";
import { ApiService } from "./api.service";
import { LocaleService } from "./locale.service";

@Injectable({ providedIn: "root" })
export class FeedbackService {
  private readonly toastCtrl = inject(ToastController);
  private readonly modalCtrl = inject(ModalController);
  private readonly api = inject(ApiService);
  private readonly locale = inject(LocaleService);
  private presentingError = false;

  async success(message: string): Promise<void> {
    const toast = await this.toastCtrl.create({
      message,
      duration: 3200,
      position: "bottom",
      color: "success",
      icon: "checkmark-circle-outline",
      cssClass: "n-toast-success",
    });
    await toast.present();
  }

  async confirm(opts: {
    header: string;
    message: string;
    confirmText: string;
    cancelText: string;
    danger?: boolean;
  }): Promise<boolean> {
    const dialog = await this.modalCtrl.create({
      component: ConfirmModalComponent,
      componentProps: {
        header: opts.header,
        message: opts.message,
        confirmText: opts.confirmText,
        cancelText: opts.cancelText,
        danger: opts.danger ?? true,
      },
      cssClass: "n-confirm-modal",
      backdropDismiss: true,
    });
    await dialog.present();
    const { data, role } = await dialog.onDidDismiss<boolean>();
    return data === true || role === "confirm";
  }

  async error(
    error: unknown,
    extras: Partial<AppErrorPayload> = {},
  ): Promise<void> {
    if (this.presentingError) {
      return;
    }
    this.presentingError = true;

    let platform = extras.platform ?? "";
    if (!platform) {
      try {
        platform = await this.api.backend.Platform();
      } catch {
        platform = "";
      }
    }

    const payload = appErrorFromUnknown(error, {
      locale: extras.locale ?? this.locale.active(),
      userAgent:
        extras.userAgent ??
        (typeof navigator !== "undefined" ? navigator.userAgent : undefined),
      ...extras,
      platform,
    });

    try {
      const dialog = await this.modalCtrl.create({
        component: ErrorModalComponent,
        componentProps: { error: payload },
        cssClass: "n-error-modal",
        backdropDismiss: true,
      });
      await dialog.present();
      void dialog.onDidDismiss().finally(() => {
        this.presentingError = false;
      });
    } catch {
      this.presentingError = false;
    }
  }
}
