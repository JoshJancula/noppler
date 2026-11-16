---
name: noppler-pipeline
description: >-
  Change Noppler Docker/ffmpeg probe, extract, remux, doctor, and host vs
  in-container execution. Use for internal/ffmpeg, Dockerfile runtime, compose.
globs:
  - "internal/ffmpeg/**"
  - "internal/pipeline/**"
  - "Dockerfile*"
  - "compose.yaml"
  - "scripts/build/**"
  - "scripts/test/**"
---

# Noppler pipeline (Docker / ffmpeg)

Details: [reference.md](reference.md). Privacy temp-dir rules: `noppler-privacy`.

## Invariants

- FFmpeg is for demux/remux/probe only. Immunization DSP stays in `internal/dsp`.
- Host path: ephemeral `docker run --rm` with a private work-dir bind mount.
- In-container path: direct `os/exec` when `NOPPLER_IN_CONTAINER=1` (or equivalent
  marker). Never nest Docker inside the runtime image.
- Image reference from version ldflag / `NOPPLER_FFMPEG_IMAGE` — validate; do not
  interpolate untrusted UI strings into `docker` args.
- `Doctor` checks Docker, image, and `ffmpeg -version` without processing media.
- Unit tests inject the command runner. Real Docker tests use build tag
  `integration`.

## Working method

1. Keep arg builders pure and tested.
2. Prefer file-based WAV/PCM exchange over giant stdin pipes for large videos.
3. Clean up work dirs on success; best-effort on failure after logging.
