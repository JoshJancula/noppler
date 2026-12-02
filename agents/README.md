# Noppler agents and skills

Canonical sources for coding agents. Root [`AGENTS.md`](../AGENTS.md) is the
slim always-on orientation. This tree holds domain rules for Cursor, Claude
Code, OpenCode, and Codex. `scripts/util/sync-agent-assets.sh` places them.

## Edit → sync → use

1. Edit only under `agents/agents/` and `agents/skills/`.
2. Run `make sync-agent-assets` (or `scripts/util/sync-agent-assets.sh`).
3. Runtimes refresh under gitignored `.{cursor,claude,opencode,codex}/`.

Do **not** hand-edit runtime copies. Drift check: `make sync-agent-assets-check`.

## Agents

| Agent | Role |
|-------|------|
| `noppler-implementer` | Bounded implementation across the stack |
| `noppler-qa` | Test strategy and failure diagnosis |
| `noppler-reviewer` | Independent severity-ordered review |
| `noppler-client` | Angular, Wails desktop, copy |
| `noppler-pipeline` | Docker / ffmpeg job model |
| `noppler-dsp` | Signal processing / Doppler immunization |

Canonical agent frontmatter uses a per-runtime `models` map. Sync emits each runtime's own model field. Repository skills are discovered by the runtime; agent definitions do not preload or enumerate shared skills. Codex discovers project skills under `.agents/skills/`. Agent-specific skill isolation is runtime-dependent and is not implemented by this sync.

## Skills

Each skill is `agents/skills/<name>/SKILL.md` plus optional `reference.md`.

| Skill | Focus |
|-------|-------|
| `noppler-context` | Product model and package map |
| `noppler-privacy` | Local-first processing and honest claims |
| `noppler-testing` | Command matrix and fixtures |
| `noppler-ui` | Angular visual and product-language rules |
| `noppler-i18n` | Canonical locales + `make sync-locales` |
| `noppler-desktop` | Wails bindings, CSP, native dialogs, log export |
| `noppler-pipeline` | Docker + ffmpeg extract/remux |
| `noppler-dsp` | Strip / destroy transforms and golden tests |
| `noppler-logging` | slog, log files, export/reveal |
| `code-reuse` | Reuse-first workflow, duplication rules, this repo's `reuse-map.md` |
| `quality-review` | Review procedure, smell catalog, severity, report format |
| `go-standards` | Idiomatic Go 1.26 for implementation and review |
| `typescript-standards` | TypeScript 6 for implementation and review |
| `angular-standards` | Angular 22 for implementation and review |

`code-reuse`, `quality-review` and the `*-standards` skills are shared verbatim
with noppler, quarantini, mota and jevkit; only `code-reuse/reuse-map.md` is
repo-specific. Improve the shared text in all four repositories together.

## Authoring rules

- Agents = role and posture. Skills = domain playbooks with trigger-rich
  descriptions.
- Keep `SKILL.md` concise. Put dense maps and checklists in `reference.md`.
- A skill states its own rules. Do not send the agent back to root `AGENTS.md`
  for a boundary, command, or product rule.
- Prefer concrete package paths over vague advice.
- Do not weaken a skill invariant from another skill or from an agent body.
  Do not paste domain rules back into root `AGENTS.md`.
- No emoji in agent or skill text.
