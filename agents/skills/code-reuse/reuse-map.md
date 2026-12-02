# Noppler reuse map

This file is specific to this repository. Search these locations before
writing new code. The full package map is in `noppler-context`. Update this
file when you add, move, or consolidate shared code.

## Go (module root, `desktop/` is the Wails host module)

| Need | Use | Notes |
|------|-----|-------|
| Config, state, or log directory | `internal/paths`: `ConfigDir`, `StateDir`, `LogDir` | Take `getenv` / `goos` parameters so tests need no globals. |
| Non-clobbering output name (`-1`, `-2` suffix) | `paths.Unused(path)` | |
| Logger setup, log files, export, retention | `internal/applog` | Configure `slog` only here; pass loggers in. |
| Go-facing translated strings | `internal/i18n` (`T()`) | Canonical locale JSON is shared with the UI; run `make sync-locales`. |
| ffmpeg or Docker probe, extract, remux | `internal/ffmpeg` | Never `exec` ffmpeg or docker anywhere else. |
| Stage orchestration and progress | `internal/pipeline` | |
| DSP transforms | `internal/dsp` | Pure Go. Never reimplemented in Angular. |
| Metadata scrubbing | `internal/scrub` | |
| Recent-runs persistence | `internal/history` | |
| Atomic file write | `scrub.writeAtomic` (unexported) | It is the only robust version (unique temp name, chmod, close, Windows rename fallback). See known duplication. |
| Wails-bound API surface | `internal/desktop` (`Service`) | UI calls go through this adapter only. |

New shared Go code goes in the `internal/` package that owns the concept. If
a second package needs a helper that is currently private (for example
`writeAtomic`), move it to a small named package such as `internal/fsx` or
`internal/atomicfile` and delete the private copies. Do not create
`internal/util`.

## Angular (`web/src/app`)

| Need | Use |
|------|-----|
| Calls to the Go backend (Wails bindings) | `services/api.service.ts` (`ApiService`); add methods here, never call bindings from components |
| Success, confirm, and error feedback | `services/feedback.service.ts` (`success`, `confirm`, `error`), backed by `components/error-modal` and `components/confirm-modal` |
| Normalising an unknown error into the app error shape | `models/app-error.ts` (`appErrorFromUnknown`, `AppErrorPayload`) |
| Bridge types | `models/bridge.ts` |
| Locale switching | `services/locale.service.ts` |
| Theme preference | `services/theme.service.ts` |
| Chart maths | `components/audio-charts/chart-math.ts` |
| Styles | `src/styles/_tokens.scss` (colours and spacing), `_mixins.scss`, `_buttons.scss`, `_forms.scss`, `_ui.scss` |
| Test translations | `src/app/testing/en.json` |

## Repo rules that override the generic skills

- Angular specs live in sibling `tests/` directories, not next to the source.
  This overrides the angular.dev colocation advice.
- Component files keep the `.component.ts` / `.component.html` suffixes.
- UI copy goes through i18n keys. Colours come from tokens only. No left
  accent borders on cards.
- Go owns all processing. Angular presents. Native dialogs choose paths.

## Checks

```bash
make lint                                   # golangci-lint run ./cmd/... ./internal/...
make test-quick                             # go test -short ./...
go test ./internal/<pkg>/...
golangci-lint run -c "${TMPDIR:-/tmp}/dupl.yml" --issues-exit-code=0 ./cmd/... ./internal/...   # config in code-reuse/reference.md
go fix -diff ./internal/<pkg>/...
cd web && npm run lint && npm test
cd web && npx jscpd@latest --min-tokens 50 --reporters console --ignore "**/tests/**" src/app
```

## Known duplication (consolidate when you touch it)

Recorded 2026-11-30. Remove an entry once it is fixed.

- **Atomic writes:** `applog/policy.go` (`SavePolicy`) and
  `history/history.go` (`writeLocked`) each hand-write `os.WriteFile(path +
  ".tmp")` followed by `os.Rename`. The temp name is fixed, so concurrent
  writers can collide. There is no fsync and no Windows rename fallback, which
  `scrub.writeAtomic` already handles. Consolidate onto one shared atomic
  writer.
- `dupl` at threshold 100 reports no token clones. The duplication above is
  type 4 (same behaviour, different code), which only the search in `code-reuse`
  finds.
