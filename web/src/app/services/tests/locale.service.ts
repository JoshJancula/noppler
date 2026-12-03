import { signal } from "@angular/core";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { LocaleService, SUPPORTED_LOCALES, matchLocale } from "../locale.service";

const localesDir = join(__dirname, "../../../../../internal/i18n/locales");

function catalog(code: string): Record<string, string> {
  return JSON.parse(readFileSync(join(localesDir, `${code}.json`), "utf8")) as Record<string, string>;
}

/** Plural groups: base keys with both .one and .other forms in English. */
function pluralBases(strings: Record<string, string>): string[] {
  return Object.keys(strings)
    .filter((k) => k.endsWith(".one"))
    .map((k) => k.slice(0, -".one".length))
    .filter((base) => `${base}.other` in strings);
}

function service(code: string, strings: Record<string, string>): LocaleService {
  const locale = Object.create(LocaleService.prototype) as LocaleService;
  const instant = (key: string, p: Record<string, unknown> = {}) =>
    key in strings ? strings[key].replace(/\{\{(\w+)\}\}/g, (_, v: string) => String(p[v])) : key;
  Object.defineProperty(locale, "translate", { value: { instant } });
  Object.defineProperty(locale, "active", { value: signal(code) });
  return locale;
}

describe("matchLocale", () => {
  it("prefers an exact match, then the base language, else English", () => {
    expect(matchLocale(["en-GB"])).toBe("en");
    expect(matchLocale(["pt-PT"])).toBe("pt-BR");
    expect(matchLocale(["xx", "uk-UA", "en"])).toBe("uk");
    expect(matchLocale(["DE-at"])).toBe("de");
    expect(matchLocale(["xx", "en"])).toBe("en");
    expect(matchLocale(["xx-YY"])).toBe("en");
    expect(matchLocale([])).toBe("en");
  });
});

describe("LocaleService.plural", () => {
  const strings = { "n.one": "{{count}} file", "n.other": "{{count}} files", plain: "No files" };

  it("picks the form for the count", () => {
    const l = service("en", strings);
    expect(l.plural("n", 1)).toBe("1 file");
    expect(l.plural("n", 2)).toBe("2 files");
    expect(l.plural("n", 1200)).toBe("1,200 files");
  });

  it("uses each language's own forms", () => {
    const uk = { "n.one": "{{count}} файл", "n.few": "{{count}} файли", "n.many": "{{count}} файлів", "n.other": "{{count}} файла" };
    const l = service("uk", uk);
    expect([1, 2, 5, 21, 1.5].map((n) => l.plural("n", n))).toEqual(["1 файл", "2 файли", "5 файлів", "21 файл", "1,5 файла"]);
  });

  it("falls back to other, then to the plain key", () => {
    const l = service("uk", strings);
    expect(l.plural("n", 3)).toBe("3 files");
    expect(l.plural("plain", 3)).toBe("No files");
  });
});

describe("locale catalogs", () => {
  const files = readdirSync(localesDir).map((f) => f.replace(/\.json$/, ""));

  it("has a catalog for every supported locale", () => {
    for (const { code } of SUPPORTED_LOCALES) {
      expect(files).toContain(code);
    }
  });

  it("gives every plural key each form its language uses for everyday counts", () => {
    const bases = pluralBases(catalog("en"));
    for (const code of files) {
      const strings = catalog(code);
      const rules = new Intl.PluralRules(code);
      // Forms used only for huge numbers (French "many" for millions) fall back to other.
      const categories = new Set(Array.from({ length: 1001 }, (_, n) => rules.select(n)));
      categories.add("other");
      for (const base of bases) {
        for (const category of categories) {
          expect(strings, `${code}: ${base}.${category}`).toHaveProperty([`${base}.${category}`]);
        }
      }
    }
  });
});
