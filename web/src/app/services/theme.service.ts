import { Injectable, signal } from "@angular/core";

export type ThemePreference = "light" | "dark" | "system";
export type ResolvedTheme = "light" | "dark";

const STORAGE_KEY = "noppler.theme";

@Injectable({ providedIn: "root" })
export class ThemeService {
  readonly preference = signal<ThemePreference>(this.readPreference());
  readonly resolved = signal<ResolvedTheme>("light");

  private media: MediaQueryList | null = null;
  private readonly onMediaChange = (): void => {
    if (this.preference() === "system") {
      this.apply(this.preference());
    }
  };

  init(): void {
    if (typeof window !== "undefined" && window.matchMedia) {
      this.media = window.matchMedia("(prefers-color-scheme: dark)");
      this.media.addEventListener("change", this.onMediaChange);
    }
    this.apply(this.preference());
  }

  setPreference(value: ThemePreference): void {
    this.preference.set(value);
    try {
      localStorage.setItem(STORAGE_KEY, value);
    } catch {
      /* ignore */
    }
    this.apply(value);
  }

  private readPreference(): ThemePreference {
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      if (raw === "light" || raw === "dark" || raw === "system") {
        return raw;
      }
    } catch {
      /* ignore */
    }
    return "system";
  }

  private resolve(preference: ThemePreference): ResolvedTheme {
    if (preference === "light" || preference === "dark") {
      return preference;
    }
    return this.media?.matches ? "dark" : "light";
  }

  private apply(preference: ThemePreference): void {
    const resolved = this.resolve(preference);
    this.resolved.set(resolved);
    const root = document.documentElement;
    root.setAttribute("data-theme", resolved);
    root.classList.toggle("ion-palette-dark", resolved === "dark");
  }
}
