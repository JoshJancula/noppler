---
name: noppler-i18n
description: >-
  Add or change Noppler user-visible strings using canonical Go locales and
  make sync-locales. English-only is fine; every string must be keyed.
globs:
  - "internal/i18n/**"
  - "web/src/assets/i18n/**"
  - "web/src/app/**/*.html"
  - "web/src/app/**/*.ts"
---

# Noppler i18n

## Invariants

- Canonical locale files live in `internal/i18n/locales/` (start with `en.json`).
- Angular assets under `web/src/assets/i18n/` are generated. Do not edit them as
  the source of truth.
- After locale edits: `make sync-locales`.
- Every user-visible string in Angular and user-facing CLI/desktop copy uses an
  i18n key. Hard-coded English in templates is a defect.
- Additional languages are optional later; missing keys in new locales must not
  ship as raw English literals scattered in code.

## Working method

1. Add or change keys in `internal/i18n/locales/en.json`.
2. Run `make sync-locales`.
3. Use `translate` pipe / `TranslateService` in Angular; Go `i18n.T` where needed.
