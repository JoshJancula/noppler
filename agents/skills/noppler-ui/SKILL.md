---
name: noppler-ui
description: >-
  Build or change Noppler’s Angular interface while following visual, error
  modal, theme, i18n, accessibility, and test-layout conventions.
globs:
  - "web/src/app/**"
  - "web/src/styles/**"
  - "web/src/**/*.scss"
  - "web/src/**/*.html"
  - "web/src/**/*.ts"
---

# Noppler Angular UI

Inspect neighboring components and `web/src/styles/styles.spec.ts` when present.
Wails bindings: `noppler-desktop`. Strings: `noppler-i18n`.

## Product posture

- Backend owns processing. UI presents options, progress, and errors.
- Never claim output makes the user unlocatable.

## Visual and layout rules

- **Never** add a thick colored left/inline-start border to cards, panels, or
  callouts. Flat surfaces; tone via pills, icons, dots, or notices. Enforce with
  `web/src/styles/styles.spec.ts`.
- Theme and Language remain the **first two** Settings panels.
- Light / dark / system themes via `ThemeService` and `data-theme` tokens in
  `web/src/styles/_tokens.scss`.
- Keep the flat `app/` layout: `components/`, `pages/`, `services/`, `models/`,
  `pipes/`.
- No emoji in UI copy or assets you author.

## Responsive layout (the window is resizable)

The desktop window launches at 1100x760 but users resize, maximise, and use
ultrawide displays (min 880x600, no max). The launch size is a data point, never
the design target. Every layout must hold from 880px to 2560px wide.

- One column: `.page` is centred (`margin-inline: auto`) with
  `max-width: var(--n-content-max)`; the topbar and `.main` use `--n-inset` so
  header and content share the same centred column. Never left-align a capped
  page and leave the rest of the window empty.
- Scale with the window: `html` font-size is a `clamp()` driven by viewport
  width, so every rem scales. Size things in rem, `%`, `fr`, `minmax()`,
  `clamp()`, `min()`, `vh`. Do not set layout `width`/`min-width`/`max-width`
  in px (`styles.spec.ts` fails on it; `1px` hairlines are exempt).
- Grids reflow with `repeat(auto-fit, minmax(min(100%, Nrem), 1fr))` or step
  down at the shared breakpoints (<=1024 medium, <=900 stacked, <=720 compact).
  Use extra width: multi-item results go multi-column, not one stretched column.
- Scroll areas are viewport-relative (`min(18rem, 34vh)`), never fixed rem
  heights that crowd out the primary action on short windows.
- Do not read window size from JS to lay out; use CSS.
- All styling lives in `web/src/styles/*.scss` (CSP blocks inline styles).

## Theming (light and dark are both first-class)

- Dark is the approved reference look. Do not alter dark values when fixing or
  adding light styling: change only the light block of `_tokens.scss`, and give
  every new token a value in both blocks (a spec enforces parity).
- No colour literals outside `_tokens.scss` (spec enforced). Components pick a
  semantic role (`--n-option-bg`, `--n-field-bg`, `--n-well`, `--n-shadow-card`,
  `--n-accent-text`, ...), each theme maps the role to a value.
- Light needs separation that dark gets for free: cards/options use
  `--n-shadow-card`; amber text uses `--n-accent-text` (>=4.5:1), not
  `--n-accent`; never nest grey-on-white-on-grey; disabled uses tokens, not
  bare opacity on a dark fill.

## Buttons are always `ion-button`

**Never** use native `<button class="btn …">` or the old `.btn` / `.btn-*`
utility classes. Every actionable CTA is `<ion-button>`. Import `IonButton`
in the standalone component. Layout-only native buttons (segment chips,
mode cards, custom switches, drop zones) may stay `<button>` **without** any
`.btn` class — prefer Ionic controls when they fit.

## Semantic action colors (Ionic palette)

Design actions with Ionic's semantic color roles — **primary**, **secondary**,
**tertiary**, **success**, **warning**, **danger**, **medium**, **light**,
**dark** — via `color="…"` on `ion-button` / Ionic components. Agents keep
forgetting this; default to these roles on every control. Tokens in
`_tokens.scss` map `--ion-color-*` onto `--n-*` for both themes.

- Solid affirmative CTA: `<ion-button color="primary">` (default fill).
- Low emphasis: `<ion-button fill="clear">` (optionally `color="medium"`).
- Destructive / discard: `<ion-button fill="clear" color="danger">`.
- Outline: `<ion-button fill="outline">`.
- Product-specific tints (scrub / doppler / combo / process-more) may add
  `n-btn-tone-*` / `n-btn-more` classes on top of `ion-button` — never revive
  `.btn-*`.
- Icons: `slot="start"` beside labels; `slot="icon-only"` for icon-only.
- Meaning stays fixed: **primary** = main affirmative CTA; **danger** =
  destructive, discard, or “hide / collapse something that was opened”;
  **warning** = cautionary; **medium** = muted secondary chrome.
- Toggle / reveal pattern (required): collapsed control is `fill="clear"`
  (optional `color="medium"`); when open and the label is “Hide …”, set
  `color="danger"`. See Settings log retention, error modal Hide details, and
  scrub Hide values.

## Look and feel

Passing tests do not make a UI good. Check each rule against the screenshots.

- Dialogs and overlays fit the viewport at 880x640 and every wider size, never
  cut off. Cap the panel with `max-height` in `vh`/`dvh` and give the body the
  space left after the header and footer (flex column, body `overflow: auto`).
- One primary visual per view. To compare two images use a slider or a switch,
  not several large panels. No lopsided grids (a 2+1 of huge images): use one
  image, or an even row that reflows.
- Control labels never wrap. Keep them to a word or two, set
  `white-space: nowrap`, and put the explanation in a caption.
- Close is an icon-only `ion-button` (`close-outline`) with an `aria-label`,
  never a text button in the header, and Escape closes the dialog.
- A modal viewer dims and hides what is behind it. The editor must not show
  through the backdrop.
- While work is pending never show a state that looks like an error: solid
  black, an empty box, a broken image. Show an explicit processing state, then
  reveal the result in one step.
- Long work gets a progress screen with Cancel, like the existing processing
  views. Do not leave the user on a frozen control.
- Test content at real sizes: full-size photos, long file names, four faces,
  not a 40px mock. Look at the shots yourself; a layout that only breaks with
  real content is the usual failure.

## Verify visually (required for any UI change)

Run `scripts/util/ui-shots.mjs` (usage in [reference.md](reference.md)): light
and dark at 880, 1100, 1440, 1920 wide, with window-height viewports. For a new
feature, write a scenario that mocks its bridge calls with realistic content and
captures every state, including the pending one and each dialog. Open the
screenshots and look at them before reporting done; it prints `OVERFLOW` for a
dialog that does not fit, and any such line is a failure. Dark must match
before/after except for intended layout changes. A green unit test is not
verification of a visual change.

## Errors

- Use the shared error modal (`components/error-modal`) via `FeedbackService`
  for process/doctor/log failures. Include message, operation, stage, platform,
  locale, cause/stack, expandable JSON, and copy-relay.
- Dismiss is a top-right `ion-button` + `close-outline` icon only — no footer
  Dismiss CTA. View details is ghost; **Hide details uses danger**.
- Do not replace that path with toast-only errors for processing failures.

## Tests

- Place specs in a sibling `tests/` directory next to the unit under test
  (for example `services/theme.service.ts` → `services/tests/theme.service.ts`).
- Configure Jest `testMatch` for `**/tests/**/*.ts`.

## Verify

Run relevant Angular tests/lint/build. Sync locales after string changes.
