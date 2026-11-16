# Build scripts

| Script | Role |
|--------|------|
| `build-with-docker.sh` | Primary: Docker toolchain CLI (+ optional desktop / runtime image / install) |
| `build-desktop.sh` | Native Wails packaging (host CGO); usually via `build-with-docker.sh --desktop` |
| `docker-image.sh` | Local `noppler:local` runtime image (CLI + ffmpeg) |

Do not put integration tests here — use `scripts/test/`.
