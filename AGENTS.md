# Repository instructions

This file is the always-on orientation. It is already in context. Domain rules
live in `agents/skills/`. `scripts/util/sync-agent-assets.sh` copies those skills
and agents into each runtime. Do not hand-edit the generated copies. A skill
must state its own rules.

## Working agreements

- Implement the requested work in reviewable phases. Stop after each checkpoint
  for user testing. A plan does not authorize later phases.
- Do not perform Git writes (commit, push, tag, amend) or publish releases,
  workflows, repositories, or remote changes unless the user explicitly asks.
  The user owns all commits. Do not offer to commit.
- Ask before any Git operation that discards or rewrites repository-wide state.
- When spawning Cursor subagents, use only `inherit` (auto) or `composer-2.5`
  / `composer-2.5-fast`. Never premium models. Agent frontmatter
  `models.cursor` must be `auto` or `composer-2.5` only.
- Read the current files and their callers before editing. Coordinate overlapping
  files with any other active agent.
- Keep status, evidence, handoffs, and plans in ignored `local/planning/`. Read
  `local/planning/README.md` when it exists. Do not append checkpoint logs or
  test counts to this file.
- README.md is for end users (purpose, installation, first use). Developer
  tooling belongs in CONTRIBUTING.md. Human guides belong in `docs/`. Keep docs
  short and useful — no sprawl. Keep agent history and private test evidence out
  of public documentation.
- No emoji in code, comments, commits, docs, logs, UI copy, or agent text.
- Comments only for non-obvious intent. Do not narrate what the next line does.
- Project license is Apache-2.0 (LICENSE, NOTICE). Check new direct and
  transitive dependency licenses before adding them. Flag GPL, AGPL, and LGPL
  before use. Release archives carry every bundled license through
  `scripts/build/third-party-licenses.sh`; a dependency without a license file
  fails the release build.

## What this product is

Module `github.com/JoshJancula/noppler`. CLI binary `noppler` (`cmd/noppler`,
`internal/cli`).

- **Process** immunizes video files against Doppler-style audio geolocation by
  permanently breaking low-frequency continuity in the soundtrack.
- **Modes:** `strip` (hard-zero spectral content outside speech band) and
  `destroy` (noise or warp strategies on the low band). Go owns all processing.
- `desktop/` is a separate Wails module. `web/` is Angular: it presents progress
  and collects intent; it does not run DSP.
- Processing needs ffmpeg and ffprobe. Noppler uses, in order, the copies
  shipped beside its executable, the ones on PATH, then the Docker runtime image
  (`noppler` + `ffmpeg`). End users must not need Docker. Docker is a toolchain,
  not a privacy sandbox for untrusted code.

Never claim output is undetectable or that location leakage is impossible. Speak
in disruption of Doppler-style signals. Source media stays local unless the user
explicitly exports or shares it.

## Build

- `make build` — CGO-free CLI in `bin/`. Version via `VERSION` or `dev-<timestamp>`.
- `make test` and `make lint`, or `docker compose run --rm dev make test`.
- `make desktop` for the Wails app (host CGO).
- User-facing strings: edit `internal/i18n/locales`, then `make sync-locales`.
- Agents: edit `agents/`, then `make sync-agent-assets`.
- Scripts live under `scripts/build/`, `scripts/test/`, and `scripts/util/` —
  do not mix those roles.
- Pinned tool versions belong in the Dockerfile and CONTRIBUTING.md.
