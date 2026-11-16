---
name: noppler-dsp
description: >-
  Implement or change Noppler pure-Go strip and destroy audio transforms that
  disrupt Doppler-style low-frequency geolocation signals.
globs:
  - "internal/dsp/**"
---

# Noppler DSP

Fixtures and checks: [reference.md](reference.md). Claims language:
`noppler-privacy`.

## Invariants

- No CGO. No `os/exec`. No FFmpeg filters for immunization.
- **strip:** STFT (or equivalent) hard-zero of bins outside the speech band
  (~300–3400 Hz by default). Soft attenuation alone is insufficient — attackers
  can boost residuals.
- **destroy:** break mathematical continuity in ~50–500 Hz via `noise`
  (default) or `warp` strategies while keeping ambient audio subjectively usable.
- Tunables (Hz, FFT size, hop, strategy) are explicit options, not hidden magic.
- Prove with synthetic tones/chirps in unit tests.

## Escalate

Stop if asked to “just lower the volume” of hum bands, or to move DSP into
FFmpeg filters / Angular.
