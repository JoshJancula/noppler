# Contributing

## Build

```bash
make build            # CGO-free CLI in bin/ (VERSION=... sets the version)
make docker-image     # noppler:local runtime image (noppler + ffmpeg)
make desktop          # Angular UI, then the Wails app (host CGO)
./scripts/build/build-with-docker.sh [--desktop] [--install]   # pinned toolchain
```

## Test

```bash
make test-quick                    # Go, skips the scene-level attacks (~2 min)
make test                          # Go, all packages (~11 min)
make lint                          # golangci-lint
npm test --prefix web              # Angular specs (sibling tests/ directories)
NOPPLER_ATTACK=full go test -run TestAttackerMatrix -timeout 2h ./internal/dsp
```

The full attack matrix takes about 45 minutes. `GOMAXPROCS=4` keeps the
machine usable meanwhile.

Real recordings: download AeroSonicDB v0.3 and FSD50K into the ignored
`local/datasets/`, then

```bash
scripts/test/prepare-real-clips.sh local/datasets local/realclips
NOPPLER_CLIPS=local/realclips/manifest.csv go test -run TestRealClips -v ./internal/pipeline
```

AeroSonicDB is CC BY-NC 4.0: local, non-commercial testing only. Never commit
datasets or source media.

## Layout

| Path | Role |
|------|------|
| `cmd/noppler`, `internal/cli` | CLI |
| `internal/dsp` | Pure-Go strip / destroy / analyze |
| `internal/ffmpeg` | Docker or in-container probe, extract, remux |
| `internal/pipeline` | Orchestration |
| `internal/scrub` | Photo and video metadata removal |
| `internal/desktop` | Wails service adapter |
| `desktop/` | Wails host (separate module) |
| `web/` | Angular UI (no DSP) |
| `agents/` | Coding-agent skills and agents |

## Conventions

- User-facing strings: edit `internal/i18n/locales/en.json`, then
  `make sync-locales`.
- Agent skills: edit `agents/`, then `make sync-agent-assets`
  (`make sync-agent-assets-check` checks drift).
- Scripts are split by role: `scripts/build`, `scripts/test`, `scripts/util`.
- Project license is MIT. Flag GPL, AGPL and LGPL dependencies before use.
