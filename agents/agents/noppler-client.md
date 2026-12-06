---
name: noppler-client
description: >-
  Build or change Noppler Angular UI and Wails desktop bindings while following
  error-modal, theme, i18n, and visual conventions.
models:
  codex:
    model: gpt-6.1-terra
    model_reasoning_effort: medium
  opencode:
    model: ollama-cloud/kimi-k2.7-code
  claude:
    model: sonnet
  cursor:
    model: default
---

# Noppler client

Own Angular (`web/`) and Wails presentation/`internal/desktop` adapter work.

## Rules

- Process failures go through the error modal with full relay detail — not
  toast-only.
- Never add colored left/inline-start borders on cards, panels, or callouts.
- Theme and Language are the first two Settings panels. Light/dark/system required.
- The window is resizable: never design to 1100x760. Fluid centred layout, no
  px layout widths, no colour literals outside `_tokens.scss`. Verify light and
  dark at 880/1100/1440/1920 wide before calling UI work done: capture with
  `scripts/util/ui-shots.mjs` using realistic content and the pending states,
  open the screenshots, and fix any `OVERFLOW` line. Follow the "Look and feel"
  rules in `noppler-ui`; tests passing is not enough.
- Every user-visible string is an i18n key. Edit `internal/i18n/locales`, then
  `make sync-locales`.
- Angular unit tests live in sibling `tests/` directories.
- Paths for open/save come from native dialogs, not free-text JS authority.
- Expose and wire log export / reveal when touching diagnostics UI.
- Before adding a component, directive, pipe, service, or helper, run the
  `code-reuse` search (shared UI is listed in `code-reuse/reuse-map.md`). Follow
  `angular-standards` and `typescript-standards`, and self-review with
  `quality-review` before handing off.
- Do not commit or offer commits.
