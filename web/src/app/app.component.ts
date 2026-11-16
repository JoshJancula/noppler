import { Component } from "@angular/core";
import { RouterLink, RouterLinkActive, RouterOutlet } from "@angular/router";
import { IonApp, IonIcon } from "@ionic/angular";
import { TranslatePipe } from "@ngx-translate/core";

@Component({
  selector: "app-root",
  standalone: true,
  imports: [
    IonApp,
    IonIcon,
    RouterOutlet,
    RouterLink,
    RouterLinkActive,
    TranslatePipe,
  ],
  templateUrl: "./app.component.html",
})
export class AppComponent {}
