import { provideHttpClient } from "@angular/common/http";
import { bootstrapApplication } from "@angular/platform-browser";
import { RouteReuseStrategy, provideRouter } from "@angular/router";
import { provideIonicAngular } from "@ionic/angular";
import { provideTranslateService } from "@ngx-translate/core";
import { provideTranslateHttpLoader } from "@ngx-translate/http-loader";
import { AppComponent } from "./app/app.component";
import { routes } from "./app/app.routes";
import { KeepPagesStrategy } from "./app/keep-pages.strategy";
import { registerIcons } from "./app/icons";
import { LocaleService } from "./app/services/locale.service";
import { ThemeService } from "./app/services/theme.service";

registerIcons();

const theme = new ThemeService();
theme.init();

bootstrapApplication(AppComponent, {
  providers: [
    provideIonicAngular({ mode: "ios" }),
    provideHttpClient(),
    provideRouter(routes),
    { provide: RouteReuseStrategy, useClass: KeepPagesStrategy },
    provideTranslateService({
      fallbackLang: "en",
      lang: "en",
      loader: provideTranslateHttpLoader({
        prefix: "./assets/i18n/",
        suffix: ".json",
        enforceLoading: false,
        useHttpBackend: false,
        failOnError: false,
      }),
    }),
    { provide: ThemeService, useValue: theme },
  ],
})
  .then(async (ref) => {
    await ref.injector.get(LocaleService).init();
  })
  .catch((error) => console.error("Application startup failed", error));
