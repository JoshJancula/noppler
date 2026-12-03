# Desktop reference

## Target Service surface

| Method | Role |
|--------|------|
| `SelectFiles` / `AddFiles` / `SelectFileOutput` | Native dialogs |
| `Run` / `Cancel` | Run/cancel inspect, scrub, anti-doppler, analyze |
| `ExportLogs` / `ReadLogs` | Diagnostics |
| `GetVersion` | Build version |

Bind only what `web/src/app/models/bridge.ts` declares and the UI calls.

## Events

- `noppler:progress` — stage + percent for the UI.

## Layout

- Angular build output → `desktop/assets/build` (embedded).
- Hand-typed Bridge under `web/src/app/models` (or equivalent).
