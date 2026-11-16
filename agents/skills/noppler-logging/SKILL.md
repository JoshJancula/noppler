---
name: noppler-logging
description: >-
  Add or change Noppler structured logging, log file location, and user-facing
  log export/reveal for debugging.
globs:
  - "internal/applog/**"
  - "internal/pipeline/**"
  - "internal/desktop/**"
  - "internal/cli/**"
  - "desktop/**"
---

# Noppler logging

## Invariants

- Use `log/slog` as the structured logger.
- Write rotating or capped files under the app state/logs directory (platform
  conventional path). Console mirrors at configured level.
- Pipeline stages log at Info; docker argv and bulky detail at Debug.
- Do not log entire media payloads. Paths in logs are OK for local diagnostics;
  export is user-triggered only — no automatic upload.
- CLI: `noppler logs show|export`. Desktop: Export / Reveal log directory.
- No emoji in log lines.

## Working method

1. Centralize setup in `internal/applog`.
2. Pass loggers via context or explicit deps — avoid hidden globals where tests
   need isolation.
3. When adding a failure path users will hit, ensure enough context lands in the
   log for support without opening the media file.
