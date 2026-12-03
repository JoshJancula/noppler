---
name: noppler-context
description: >-
  Orient in Noppler’s product model, package map, and process-mode boundaries
  before changing behavior. Use for cross-cutting work or whenever strip,
  destroy, Docker/ffmpeg, desktop, or module layout is involved.
globs:
  - "internal/**"
  - "cmd/**"
  - "desktop/**"
  - "web/**"
  - "Dockerfile*"
  - "compose.yaml"
  - "Makefile"
---

# Noppler product context

Read the callers you are about to change. Package map: [reference.md](reference.md).
How a run flows through the packages: `docs/architecture.md`.
Privacy: `noppler-privacy`.

## Decision tree

1. **Process / strip** — extract audio → hard-zero non-speech bands in pure Go →
   remux. Goal: nothing left to amplify in propeller/hum bands.
2. **Process / destroy** — extract audio → noise or warp low-band continuity →
   remux. Ambient audio remains subjectively usable.
3. **Doctor** — which ffmpeg runs (bundled, PATH or Docker), its version, log
   paths. Never “fixes” media.
4. **Logs** — show/export/reveal diagnostics for support. No automatic upload.
5. **UI** — Wails + Angular present options/progress/errors; Go owns processing.

## Hard product rules

- Never claim undetectable output or guaranteed anti-geolocation.
- Source media stays local unless the user explicitly shares it.
- Go owns DSP and pipeline decisions. Angular collects intent and displays
  results.
- `desktop/` is a separate Wails module. Root CLI stays CGO-free.
- Processing uses bundled ffmpeg, else ffmpeg on PATH, else the Docker runtime
  image. End users must not need Docker.

## Before editing

1. Name which flow above you are in.
2. Read owning packages in [reference.md](reference.md) and the surface skill.
3. Prefer the smallest change that preserves invariants.
