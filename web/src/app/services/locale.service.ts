import { Injectable, inject, signal } from "@angular/core";
import { TranslateService } from "@ngx-translate/core";
import { ApiService } from "./api.service";

const STORAGE_KEY = "noppler.locale";
const DEFAULT_LOCALE = "en";

/** Languages the app ships, each named in its own language. */
export const SUPPORTED_LOCALES = [
  { code: "en", name: "English" },
  { code: "de", name: "Deutsch" },
  { code: "es", name: "Español" },
  { code: "fr", name: "Français" },
  { code: "pl", name: "Polski" },
  { code: "pt-BR", name: "Português (Brasil)" },
  { code: "ru", name: "Русский" },
  { code: "uk", name: "Українська" },
] as const;

export type LocaleCode = (typeof SUPPORTED_LOCALES)[number]["code"];

/**
 * Picks the supported locale for a list of BCP 47 tags: an exact match first,
 * then the same base language, else English.
 */
export function matchLocale(tags: readonly string[]): LocaleCode {
  const codes: readonly string[] = SUPPORTED_LOCALES.map((l) => l.code);
  const lower = codes.map((c) => c.toLowerCase());
  for (const tag of tags) {
    const t = tag.toLowerCase();
    const exact = lower.indexOf(t);
    if (exact >= 0) return codes[exact] as LocaleCode;
    const base = t.split("-")[0];
    const sameBase = lower.findIndex((c) => c.split("-")[0] === base);
    if (sameBase >= 0) return codes[sameBase] as LocaleCode;
  }
  return DEFAULT_LOCALE;
}

@Injectable({ providedIn: "root" })
export class LocaleService {
  private readonly translate = inject(TranslateService);
  private readonly api = inject(ApiService);
  readonly active = signal<LocaleCode>(DEFAULT_LOCALE);

  async init(): Promise<void> {
    await this.apply(this.read());
  }

  async setLocale(lang: string): Promise<void> {
    const code = matchLocale([lang]);
    try {
      localStorage.setItem(STORAGE_KEY, code);
    } catch {
      /* storage unavailable: the choice lasts for this session */
    }
    await this.apply(code);
  }

  /**
   * Translates key by the plural category of count (`key.one`, `key.few`, ...).
   * Falls back to `key.other`, then to key itself for keys with no plural forms.
   */
  plural(key: string, count: number, params: Record<string, unknown> = {}): string {
    // Keep any fraction so the shown number matches the form chosen for it.
    const values = { ...params, count: this.formatNumber(count, 3) };
    const category = new Intl.PluralRules(this.active()).select(count);
    for (const candidate of [`${key}.${category}`, `${key}.other`]) {
      const text: string = this.translate.instant(candidate, values);
      if (text !== candidate) return text;
    }
    return this.translate.instant(key, values);
  }

  formatNumber(n: number, maxDigits = 0): string {
    return new Intl.NumberFormat(this.active(), { maximumFractionDigits: maxDigits }).format(n);
  }

  /** Formats n with exactly digits fraction digits, like toFixed. */
  formatFixed(n: number, digits: number): string {
    return new Intl.NumberFormat(this.active(), {
      minimumFractionDigits: digits,
      maximumFractionDigits: digits,
    }).format(n);
  }

  formatDate(value: string | number | Date): string {
    return new Intl.DateTimeFormat(this.active(), { dateStyle: "medium", timeStyle: "medium" }).format(
      new Date(value),
    );
  }

  /** Formats a "2026-12-02" calendar day as a long date, with no time zone shift. */
  formatDay(ymd: string): string {
    const date = new Date(`${ymd}T00:00:00Z`);
    if (Number.isNaN(date.getTime())) return ymd;
    return new Intl.DateTimeFormat(this.active(), { dateStyle: "full", timeZone: "UTC" }).format(date);
  }

  // The signal changes only once the catalog has loaded, so anything computed
  // from it re-renders with the new strings rather than the old ones.
  private async apply(code: LocaleCode): Promise<void> {
    await new Promise<void>((resolve) => {
      this.translate.use(code).subscribe({ next: () => resolve(), error: () => resolve() });
    });
    this.active.set(code);
    document.documentElement.lang = code;
    try {
      await this.api.backend.SetLocale(code);
    } catch {
      /* no desktop bridge (browser preview): only the UI changes language */
    }
  }

  private read(): LocaleCode {
    try {
      const stored = localStorage.getItem(STORAGE_KEY);
      if (stored) return matchLocale([stored]);
    } catch {
      /* storage unavailable: fall back to the system language */
    }
    return matchLocale(navigator.languages ?? [navigator.language]);
  }
}
