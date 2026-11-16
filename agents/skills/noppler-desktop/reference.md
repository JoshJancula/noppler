# Desktop reference

## Target Service surface

| Method | Role |
|--------|------|
| `SelectInput` / `SelectOutput` | Native dialogs |
| `Process` / `Cancel` | Run/cancel pipeline |
| `Doctor` | Docker/ffmpeg readiness |
| `ExportLogs` / `RevealLogDir` | Diagnostics |
| `GetVersion` | Build version |

## Events

- `noppler:progress` — stage + percent for the UI.

## Layout

- Angular build output → `desktop/assets/build` (embedded).
- Hand-typed Bridge under `web/src/app/models` (or equivalent).
