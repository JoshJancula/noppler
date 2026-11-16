import { Component, Input, inject } from "@angular/core";
import { IonButton, ModalController } from "@ionic/angular";

@Component({
  selector: "app-confirm-modal",
  standalone: true,
  imports: [IonButton],
  templateUrl: "./confirm-modal.component.html",
})
export class ConfirmModalComponent {
  private readonly modal = inject(ModalController);

  @Input() header = "";
  @Input() message = "";
  @Input() confirmText = "";
  @Input() cancelText = "";
  @Input() danger = true;

  cancel(): void {
    void this.modal.dismiss(false, "cancel");
  }

  confirm(): void {
    void this.modal.dismiss(true, "confirm");
  }
}
