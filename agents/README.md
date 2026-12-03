# Agents and skills

This folder holds the source for Noppler's coding agents (`agents/`) and the
skills they load (`skills/`). Root [`AGENTS.md`](../AGENTS.md) is the short
orientation every agent reads; the domain rules live here.

Claude Code, Cursor, Codex and OpenCode each read their own folder
(`.claude/`, `.cursor/`, `.codex/`, `.opencode/`, plus `.agents/skills/` for
Codex). Those copies are generated and ignored by git, so edit only this folder,
then sync:

```bash
# copy agents and skills into each runtime's folder
make sync-agent-assets
# check the copies match this folder
make sync-agent-assets-check
```
