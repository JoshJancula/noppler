---
name: noppler-i18n
description: >-
  Add or change Noppler user-visible strings, plurals, number and date
  formatting, or languages. Canonical catalogs live in internal/i18n/locales;
  every desktop string is keyed and every language stays in sync.
globs:
  - "internal/i18n/**"
  - "web/src/assets/i18n/**"
  - "web/src/app/**/*.html"
  - "web/src/app/**/*.ts"
---

# Noppler i18n

## Invariants

- Canonical catalogs are `internal/i18n/locales/<code>.json`, one flat
  key-to-string map per language. `en.json` is the reference.
- `web/src/assets/i18n/` is generated. After any catalog edit run
  `make sync-locales`; CI fails if the copies drift.
- Every user-visible string in the desktop app is keyed: Angular templates and
  TS, native dialog titles and filters (`desktop/main.go`), and errors the user
  can cause (`Service.errorf` in `internal/desktop`). Hard-coded English there
  is a defect.
- CLI help and output stay English. Technical errors (ffmpeg, pipeline,
  programmer errors) stay English and show in the error modal's details.
- Every language has exactly the keys of `en.json` and the same `{{name}}`
  placeholders per key. `internal/i18n/i18n_test.go` enforces this.
- Interpolation is `{{name}}` on both sides: ngx-translate in Angular,
  `i18n.T(lang, key, vars)` in Go.

## Plurals

- A count string is a plural group: `key.one` and `key.other` in English, plus
  whatever forms the language uses (`few`, `many` for Ukrainian, Russian,
  Polish). `web/src/app/services/tests/locale.service.ts` checks each language
  has the forms `Intl.PluralRules` uses for everyday counts.
- Templates use `{{ "key" | plural: n }}`; TS uses `LocaleService.plural(key,
  n, params)`. Both pass `count`, already formatted, and fall back to
  `.other`, then the plain key.
- Never write "file(s)". Never build a sentence from separately translated
  fragments, except where a count needs its own noun form (see
  `scrub.summary.in_files` and `from_files`).

## Numbers, dates, labels

- Format displayed numbers with `LocaleService.formatFixed(n, digits)` or
  `formatNumber(n, maxDigits)`, dates with `formatDate` (or `formatDay` for a
  calendar day alone), never `toFixed`,
  `toLocaleString` or the `date` pipe. Chart frequency labels use
  `freqLabel(hz, locale)`.
- Scrub finding labels come from Go in English. The UI translates descriptive
  ones through `scrub.label.<slug>` (`ProcessPage.scrubLabel`) and shows raw
  tag and field names as they are.

## Adding a language

1. Copy `en.json` to `<code>.json` and translate every value. Keep "Noppler",
   "Doppler", "ffmpeg", "EXIF", "GPS", "Hz" and "dB". Follow `noppler-privacy`:
   never promise undetectable output.
2. Add the plural forms the language needs.
3. Add `{ code, name }` to `SUPPORTED_LOCALES` in
   `web/src/app/services/locale.service.ts`, with the name in that language.
4. Run `make sync-locales`, `go test ./internal/i18n` and `npm test --prefix web`.
5. Check the process and settings pages at 880 px for overflow.
