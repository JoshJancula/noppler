---
name: noppler-privacy
description: >-
  Enforce Noppler local-first processing, honest anti-Doppler claims language,
  and boundaries that keep source media and processing decisions under user
  control.
globs:
  - "internal/**"
  - "web/src/**"
  - "desktop/**"
  - "README.md"
  - "docs/**"
---

# Noppler privacy

## Invariants

- Processing is local-first. Do not upload source or output media unless the
  user explicitly chooses an external share path outside this app.
- Angular must not own processing decisions, trust hashes, or filesystem
  authority for open/save of media.
- Copy and UI must not promise “undetectable,” “anonymous,” or guaranteed
  anti-geolocation. Prefer: disrupts Doppler-style low-frequency matching.
- Temp work dirs are private, rooted, and cleaned up after success or failure
  when safe.
- Log export is user-triggered. Do not phone home diagnostics.

## Escalate

Stop and report if asked to add silent network exfil of media, weaken claims
into guarantees, or let the frontend authorize processing paths without native
dialogs.
