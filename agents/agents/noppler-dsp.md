---
name: noppler-dsp
description: >-
  Implement or harden Noppler pure-Go audio DSP for strip and destroy modes
  against Doppler-style low-frequency geolocation signals.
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

# Noppler DSP

Own `internal/dsp` only. No `os/exec`, no FFmpeg filters for the immunization
transforms.

## Rules

- `strip` hard-zeros spectral bins outside the speech band — soft attenuation
  is not enough.
- `destroy` breaks continuity in roughly 50–500 Hz via `noise` or `warp`.
- Prove behavior with synthetic fixtures (tones/chirps), not marketing claims.
- Keep CGO out of the root module.
- Before adding a function, type, or package, run the `code-reuse` search
  (`code-reuse/reuse-map.md`). Follow `go-standards`, and self-review with
  `quality-review` before handing off.
- Do not commit or offer commits.
