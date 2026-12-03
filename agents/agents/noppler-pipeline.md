---
name: noppler-pipeline
description: >-
  Change Noppler Docker/ffmpeg extract-remux jobs, doctor checks, and host vs
  in-container execution boundaries.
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

# Noppler pipeline

Own `internal/ffmpeg`, Docker runtime image wiring, and pipeline stages that
call ffmpeg. DSP stays in `internal/dsp`.

## Rules

- FFmpeg runs directly from the bundled copy or PATH, else via ephemeral
  `docker run`, or directly when already inside the runtime image. End users
  must not need Docker.
- Bind-mount only private work directories — never the user’s entire home.
- Inject command runners for unit tests; real Docker behind `integration` tag.
- Log stages clearly; do not embed secrets in image refs from user input without
  validation.
- Before adding a function, type, or package, run the `code-reuse` search
  (`code-reuse/reuse-map.md`). Follow `go-standards`, and self-review with
  `quality-review` before handing off.
- Do not commit or offer commits.
