---
name: noppler-desktop
description: >-
  Change Noppler’s Wails desktop host, native dialogs, CSP/origins, desktop
  bindings, or log-export APIs safely.
globs:
  - "desktop/**"
  - "internal/desktop/**"
  - "scripts/build/**"
---

# Noppler desktop (Wails)

Binding notes: [reference.md](reference.md). UI rules: `noppler-ui`. Strings:
`noppler-i18n`. Logs: `noppler-logging`.

## Invariants

- `desktop/` is a **separate Go module** (Wails v2) with replace to the root
  module. Root CLI stays CGO-free; desktop may use host CGO/SDKs.
- Angular must not own DSP. Desktop exposes bindings; processing stays in
  `internal/pipeline` / `internal/dsp`.
- Preserve the strict CSP: `ContentSecurityPolicy` in
  `internal/desktop/openmap.go`, set by the `security` middleware in
  `desktop/main.go`. Its only third-party host is the map tile host
  (`MapTileHost`), for fetching only. Do not add hosts or relax other
  directives without the user's approval.
- The UI never passes URLs to the host to open. `OpenMap(lat, lon)` builds
  the OpenStreetMap link in Go.
- Online lookups other than map tiles go through Go, not the webview, so the
  CSP stays unchanged: `LookupAddress(lat, lon)` calls Photon from
  `internal/geocode`.
- Open/save of media paths uses **native dialogs**, not silent frontend paths.
- Expose diagnostics: `ExportLogs`, `ReadLogs` and the log policy calls.
- Process failures must surface enough detail for the Angular error modal.

## Working method

1. Prefer testable logic in `internal/desktop`.
2. Build: `make desktop` (runs frontend first). Service tests run in `go test ./internal/desktop`.
3. Keep Bridge TypeScript types in sync with exported Service methods by hand.

Escalate if asked to weaken CSP, embed secrets in the UI, or let JS invent
authoritative filesystem paths for processing.
