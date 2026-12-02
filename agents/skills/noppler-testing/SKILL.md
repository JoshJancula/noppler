---
name: noppler-testing
description: >-
  Run or design Noppler tests: Go units, Angular tests/ layout, the attack matrix,
  and Docker integration smokes with benign fixtures only.
globs:
  - "**/*_test.go"
  - "web/**/tests/**"
  - "scripts/test/**"
  - "Makefile"
---

# Noppler testing

Command matrix: [reference.md](reference.md).

## Invariants

- Benign/synthetic media only in CI and committed fixtures.
- Go: standard `*_test.go` beside packages.
- Angular: specs under sibling `tests/` directories; Jest matches `**/tests/**/*.ts`.
- Integration tests that need Docker use build tag `integration` or scripts under
  `scripts/test/` — never fold them into `scripts/build/`.
- Report what was skipped (for example no Docker) honestly.

## UI changes

Styling or layout work is not done until the theme x width matrix in
`noppler-ui` (light and dark at 880, 1100, 1440, 1920) has been captured and
inspected. `web/src/styles/styles.spec.ts` guards tokens-only colours, no px
layout widths, and light/dark token parity.

## Working method

1. Narrowest failing test first.
2. Then package tests for the touched area, or `make test-quick` while
   iterating.
3. Then `make test` (full, includes the scene-level attacks) / frontend /
   `make desktop` before a checkpoint. `-short` skips the attacks that catch
   residue regressions, so it never stands in for the full run.
