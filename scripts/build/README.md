# Build scripts

| Script | Role |
|--------|------|
| [`build-with-docker.sh`](build-with-docker.sh) | Primary: Docker toolchain CLI (+ optional desktop / runtime image / install) |
| [`build-desktop.sh`](build-desktop.sh) | Native desktop app build for macOS, Linux or Windows (MSYS2) |
| [`docker-image.sh`](docker-image.sh) | Local `noppler:local` runtime image (CLI + ffmpeg) |
| [`build-ffmpeg.sh`](build-ffmpeg.sh) | Pinned LGPL ffmpeg and ffprobe for release archives |
| [`third-party-licenses.sh`](third-party-licenses.sh) | `THIRD_PARTY_LICENSES.txt` for release archives (Go modules, model weights, npm) |
| [`prebundled-npm-licenses.mjs`](prebundled-npm-licenses.mjs) | Licenses of npm packages compiled into another package's files (maplibre-gl), for `third-party-licenses.sh` |
| [`package-release.sh`](package-release.sh) | Release archives for the host platform, used by [`release.yml`](../../.github/workflows/release.yml) |

Do not put integration tests here — use [`scripts/test/`](../test/).
