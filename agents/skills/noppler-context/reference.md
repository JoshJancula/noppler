# Package map

| Path | Role |
|------|------|
| `cmd/noppler` | CLI entry |
| `internal/cli` | Cobra commands |
| `internal/dsp` | Pure-Go strip / destroy |
| `internal/ffmpeg` | Probe/extract/remux with bundled, PATH or Docker ffmpeg |
| `internal/pipeline` | Stage orchestration + progress |
| `internal/applog` | slog setup, file sink, export |
| `internal/i18n` | Canonical locale JSON + Go `T()` |
| `internal/desktop` | Wails Service adapter |
| `desktop/` | Wails host module (CGO) |
| `web/` | Angular UI |
| `scripts/build/` | Build and package scripts |
| `scripts/test/` | Integration / smoke scripts |
| `scripts/util/` | Agent sync, locale helpers, misc |

## CLI surface (target)

- `noppler process --mode strip|destroy [--strategy noise|warp] -i … -o …`
- `noppler doctor`
- `noppler logs show|export`
- `noppler ui`

## Modes

| Mode | Package | Effect |
|------|---------|--------|
| `strip` | `internal/dsp` | Hard-zero bins outside ~300–3400 Hz |
| `destroy` + `noise` | `internal/dsp` | Scramble 50–500 Hz with narrow-band noise |
| `destroy` + `warp` | `internal/dsp` | Micro pitch/time warp on low band |
