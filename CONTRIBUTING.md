# Contributing

## Build

Host Go (CGO-free CLI in `bin/`; `VERSION=...` sets the version):

```bash
make build
make desktop          # Angular UI, then the Wails app (host CGO)
make docker-image     # noppler:local runtime image (CLI + ffmpeg)
```

A host build uses ffmpeg and ffprobe from PATH, or Docker when they are
missing. `make docker-image` builds that fallback image.

### Build with Docker 

[`build-with-docker.sh`](scripts/build/build-with-docker.sh)
builds the CLI with the pinned Go and Node versions from the
[`Dockerfile`](Dockerfile) `dev` stage, then builds `noppler:local` by default
(skip with `--no-runtime-image`). Inventory:
[`scripts/build/README.md`](scripts/build/README.md).

```bash
./scripts/build/build-with-docker.sh --install
./scripts/build/build-with-docker.sh --desktop --install
make build-with-docker ARGS='--install'   # same script
```

`--install` puts the CLI in `~/.local/bin` and, with `--desktop` on macOS, the
app in `~/Applications/noppler.app`. `--desktop` still needs host Go (and
Xcode on macOS, or GTK/WebKit on Linux) for the native window.

Run lint & tests:

```bash
docker compose run --rm dev make test
docker compose run --rm dev make lint
```

## Test

```bash
make test-quick                    # Go, skips the scene-level attacks (~2 min)
make test                          # Go, all packages (~11 min)
make lint                          # golangci-lint (PATH, GOPATH/bin, else the pinned version via go run)
npm test --prefix web              # Angular specs (sibling tests/ directories)
NOPPLER_ATTACK=full go test -run TestAttackerMatrix -timeout 2h ./internal/dsp
```

The full attack matrix takes about 45 minutes. `GOMAXPROCS=4` keeps the
machine usable meanwhile.

Real recordings: download AeroSonicDB v0.3 and FSD50K into the ignored
`local/datasets/`, then run
[`prepare-real-clips.sh`](scripts/test/prepare-real-clips.sh):

```bash
scripts/test/prepare-real-clips.sh local/datasets local/realclips
NOPPLER_CLIPS=local/realclips/manifest.csv go test -run TestRealClips -v ./internal/pipeline
```

`NOPPLER_CLIPS` takes an absolute path (`go test` runs in the package
directory). To score removal, run destroy (auto) and strip on every vehicle
clip and Analyze the result:

```bash
NOPPLER_CLIPS=$PWD/local/realclips/manifest_quick.csv NOPPLER_CLIPS_REMOVAL=1 \
  NOPPLER_CLIPS_REMOVAL_OUT=/tmp/removal.csv go test -run TestRealClipsRemoval -v ./internal/pipeline
```

A third-party detector, doppler-locate (`dopploc`, MIT), can attack the scene
matrix too. It is not a dependency; the test skips it when it cannot be
found. Install it or point `NOPPLER_DOPPLOC` at a command that runs it:

```bash
NOPPLER_EXTERNAL=dopploc NOPPLER_DOPPLOC="uv run --project <checkout> dopploc" \
  go test -run TestExternalDetectors -v -timeout 4h ./internal/dsp
```

AeroSonicDB is CC BY-NC 4.0: local, non-commercial testing only. Never commit
datasets or source media.

## Layout

[docs/architecture.md](docs/architecture.md) explains how the pieces fit
together: how a file is processed, where ffmpeg runs, the DSP stages and the
desktop flow. Read it before a change that touches more than one package.

| Path | Role |
|------|------|
| [`cmd/noppler`](cmd/noppler), [`internal/cli`](internal/cli) | CLI |
| [`internal/pipeline`](internal/pipeline) | Takes one file through probe, extract, DSP and remux |
| [`internal/dsp`](internal/dsp) | Strip, destroy and analyze in pure Go ([`yamnet`](internal/dsp/yamnet): sound classifier) |
| [`internal/ffmpeg`](internal/ffmpeg) | ffprobe and ffmpeg, in Docker or in the container |
| [`internal/scrub`](internal/scrub) | Photo, video and audio metadata removal |
| [`internal/desktop`](internal/desktop) | The service the desktop UI calls |
| [`internal/paths`](internal/paths), [`applog`](internal/applog), [`history`](internal/history), [`i18n`](internal/i18n) | Folders and atomic writes, logs, run history, strings |
| [`desktop/`](desktop) | Wails app (separate Go module) |
| [`web/`](web) | Angular UI (no DSP) |
| [`agents/`](agents) | Coding-agent skills and agents |

## Conventions

- User-facing strings: add the key to every file in
  [`internal/i18n/locales`](internal/i18n/locales), then run
  `make sync-locales`. Tests fail if a language is missing a key, a
  placeholder or a plural form. To add a language, follow "Adding a language"
  in [`agents/skills/noppler-i18n/SKILL.md`](agents/skills/noppler-i18n/SKILL.md).
- Agent skills: edit `agents/`, then `make sync-agent-assets`
  (`make sync-agent-assets-check` checks drift).
- Scripts are split by role: [`scripts/build`](scripts/build),
  [`scripts/test`](scripts/test), [`scripts/util`](scripts/util).
- Project license is Apache-2.0; contributions are accepted under it. Flag GPL,
  AGPL and LGPL dependencies before use. If a new dependency has its own
  NOTICE file, it ships automatically in `THIRD_PARTY_LICENSES.txt`.

## Releases

Commit messages and PR titles follow [Conventional Commits](https://www.conventionalcommits.org/)
(`feat:`, `fix:`, `perf:`, `docs:`, `refactor:`, `chore:` and so on). Only
`feat`, `fix`, `perf`, `security` and `revert` appear in the changelog. A
squash merge keeps only the PR title, so use rebase or merge commits when a
PR's individual commits should each reach the changelog.

[`ci.yml`](.github/workflows/ci.yml) runs on every PR: Go tests on Linux,
macOS and Windows, lint, a locale sync check, the web tests, and the release
archives for every platform the release ships.

1. Every push to `main` updates a Release Please PR with the next version and
   its `CHANGELOG.md` entry. Edit that entry in the PR if it needs rewording.
2. Merging the PR tags the release, and
   [`release.yml`](.github/workflows/release.yml) builds and publishes it:
   ffmpeg, the CLI and the desktop app on each platform, then checksums, SBOMs
   and a cosign signature. The release notes are the reviewed changelog entry.
3. The workflow then installs the release with `install.sh` and `install.ps1`
   and checks that `noppler doctor` uses the bundled ffmpeg.

ffmpeg and its codec libraries are pinned, with checksums, in
[`build-ffmpeg.sh`](scripts/build/build-ffmpeg.sh). The build is LGPL only
and fails if configure reports another license. Changing the script rebuilds
ffmpeg in CI; otherwise the cached build is reused. Building it needs cmake,
meson, ninja and, on x86, nasm. Video is re-encoded with the operating
system's H.264 and HEVC encoder (VideoToolbox, Media Foundation), or with
SVT-AV1 where there is none. To build the release
archives for your own platform with
[`package-release.sh`](scripts/build/package-release.sh):

```bash
scripts/build/build-ffmpeg.sh build/ffmpeg
make frontend
VERSION=0.0.0-dev FFMPEG_DIR=build/ffmpeg scripts/build/package-release.sh   # writes dist/
```
