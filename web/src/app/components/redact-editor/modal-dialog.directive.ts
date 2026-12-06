import { AfterViewInit, Directive, ElementRef, OnDestroy, inject } from "@angular/core";

/**
 * Opens a native `<dialog>` as a modal when it is created and closes it when it
 * is destroyed. The browser puts a modal in the top layer, so it centres in the
 * window and dims everything behind it however deeply it is nested, instead of
 * being clipped by an ancestor.
 */
@Directive({ selector: "dialog[appModalDialog]" })
export class ModalDialogDirective implements AfterViewInit, OnDestroy {
  private readonly el = inject<ElementRef<HTMLDialogElement>>(ElementRef).nativeElement;

  ngAfterViewInit(): void {
    if (typeof this.el.showModal === "function") {
      this.el.showModal();
    } else {
      this.el.setAttribute("open", "");
    }
  }

  ngOnDestroy(): void {
    if (this.el.open && typeof this.el.close === "function") {
      this.el.close();
    }
  }
}
