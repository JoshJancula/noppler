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
`noppler-ui` (light and dark at 880, 1100, 1440, 1920) has been captured with
`scripts/util/ui-shots.mjs` and you have opened and inspected the screenshots
yourself. Report any `OVERFLOW` line it prints. Use realistic content sizes and
capture pending states too (a placeholder that looks like an error is a bug).
`web/src/styles/styles.spec.ts` guards tokens-only colours, no px layout
widths, and light/dark token parity.

## Real-face fixtures (pending approval)

Nothing here is committed or usable yet. The shortlist of public-domain photos
is in the ignored `local/planning/agent-tooling/face-fixture-candidates.md`.
Only after the user approves specific photos and their addition to the repo
(never anything in `local/redact-fixtures/`, which holds private photos):

- UI checks: serve an approved photo through the mocked bridge in a
  `ui-shots.mjs` scenario so editors and dialogs are judged on real face sizes.
- Detector sanity: a Go test that the detector finds the expected face count
  in each approved photo (several faces, profile, small background face),
  with tolerant bounds, not exact boxes.

## Working method

1. Narrowest failing test first.
2. Then package tests for the touched area, or `make test-quick` while
   iterating.
3. Then `make test` (full, includes the scene-level attacks) / frontend /
   `make desktop` before a checkpoint. `-short` skips the attacks that catch
   residue regressions, so it never stands in for the full run.
