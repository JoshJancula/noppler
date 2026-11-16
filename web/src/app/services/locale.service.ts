import { Injectable, inject, signal } from "@angular/core";
import { TranslateService } from "@ngx-translate/core";

const STORAGE_KEY = "noppler.locale";

@Injectable({ providedIn: "root" })
export class LocaleService {
  private readonly translate = inject(TranslateService);
  readonly active = signal("en");

  async init(): Promise<void> {
    const lang = this.read();
    this.active.set(lang);
    await new Promise<void>((resolve) => {
      this.translate.use(lang).subscribe({ next: () => resolve(), error: () => resolve() });
    });
  }

  async setLocale(lang: string): Promise<void> {
    const normalized = lang || "en";
    try {
      localStorage.setItem(STORAGE_KEY, normalized);
    } catch {
      /* ignore */
    }
    this.active.set(normalized);
    this.translate.use(normalized);
  }

  private read(): string {
    try {
      return localStorage.getItem(STORAGE_KEY) || "en";
    } catch {
      return "en";
    }
  }
}
