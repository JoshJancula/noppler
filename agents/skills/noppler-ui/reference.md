# UI reference

## Scaffold target

```
web/src/app/
  components/error-modal/
  pages/process/
  pages/settings/
  services/          # each with tests/
  models/
  core/
web/src/styles/_tokens.scss
web/src/assets/i18n/   # generated
```

## Error payload

Use `AppErrorPayload` in `web/src/app/models/app-error.ts`: message, context,
operation, tab, timestamp, platform, locale, userAgent, details, cause. Build
it with `appErrorFromUnknown`.

## Banned pattern

Thick `border-left` / `border-inline-start` accent edges on cards/panels/callouts.

## Buttons

Use `<ion-button>` only for CTAs. Banned: `<button class="btn…">`, `.btn`,
`.btn-primary`, `.btn-ghost`, `.btn-danger`, `.btn-icon`, `.btn-tone*`.

## Semantic colors (Ionic roles)

| Role | `ion-button` | Typical use |
|------|--------------|-------------|
| primary | `color="primary"` | Run, save, affirm |
| danger | `fill="clear" color="danger"` | Remove, clear, Hide … when open |
| clear / ghost | `fill="clear"` | View details, secondary chrome |
| medium | `fill="clear" color="medium"` | Low-emphasis / show values |
| warning | `color="warning"` | Cautionary only |
| secondary / tertiary | `color="secondary"` / `tertiary` (+ optional `n-btn-tone-*`) | Doppler / scrub product tints |

Hide/collapse toggles: clear when closed, **`color="danger"` when open**
(Settings retention, error modal details, scrub Hide values).

## Surface and token roles

| Role | Use | Light | Dark |
|------|-----|-------|------|
| `--n-canvas` | page background | ink-50 | ink-950 |
| `--n-surface` | cards, file rows | white | ink-900 |
| `--n-well` | panel that holds cards | ink-50 | sunken |
| `--n-option-bg` | options, switches, drop zone | white | sunken |
| `--n-field-bg` | text/select inputs | white | sunken |
| `--n-field-inset-bg` | field inside a card | tint | sunken |
| `--n-shadow-card` | card/option elevation | soft shadow | none |
| `--n-accent-text` | amber text/icons on surfaces | amber-700 | amber-400 |

## Layout recipes

- Centred column: `padding-inline: var(--n-inset)` on `.topbar`/`.main`.
- Responsive list: `grid-template-columns: repeat(auto-fit, minmax(min(100%, 38rem), 1fr))`
  and `grid-column: 1 / -1` for full-width children (see `.sc-results`).
- Breakpoints: medium <=1024, stacked <=900, compact <=720. Root font scales
  14px at 1100 to 17px at ~1900+ via `html { font-size: clamp(...) }`.

## Visual matrix recipe

`node scripts/util/ui-shots.mjs [out-dir]` (default `local/ui-shots`). It
serves a built app (`--app <dir>`, default `desktop/assets/build/browser`, or
`--build` to build `web/` first with Node >= 22.22), mocks
`window.go.desktop.Service` (`web/src/app/models/bridge.ts`), forces
`localStorage["noppler.theme"]`, and captures per theme and width at window
heights 640, 760, 900, 1080. It needs `playwright-core`: set `PLAYWRIGHT_DIR`
to a directory whose `node_modules` has it (`CHROME` picks the browser).

The default scenario is `scripts/util/ui-shots-default.mjs` (empty, files,
results, settings). For other states pass `--scenario <file>`: copy the default,
mock the feature's bridge calls, and call `shot(name)` at each state. Compare
dark shots against a baseline build; inspect light shots for white-on-grey
nesting, low-contrast amber text, and empty gutters on wide windows.
