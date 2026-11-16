# Testing matrix (target)

| Command | Covers |
|---------|--------|
| `go test ./internal/dsp/...` | Strip / destroy units |
| `go test ./internal/ffmpeg/...` | Fake runner units |
| `go test -tags=integration ./internal/...` | Real Docker when available |
| `npm test --prefix web` | Angular `tests/` specs |
| `make test` | Aggregate Go (+ frontend when wired) |
| `NOPPLER_ATTACK=full go test -run TestAttackerMatrix ./internal/dsp` | Full attacker scene matrix (~45 min) |
| `scripts/test/*` | Smoke / integration shells |

## Angular layout example

```
web/src/app/services/theme.service.ts
web/src/app/services/tests/theme.service.ts
```
