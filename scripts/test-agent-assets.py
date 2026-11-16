#!/usr/bin/env python3
"""Check that generated agents retain role instructions without shared-skill preloads."""
from pathlib import Path

root = Path(__file__).resolve().parent.parent
sources = root / "agents" / "agents"
for source in sources.glob("*.md"):
    text = source.read_text()
    assert "\nskills:" not in text, source
    role = text.split("---", 2)[2].strip()
    for runtime in ("claude", "cursor", "opencode"):
        rendered = (root / f".{runtime}" / "agents" / source.name).read_text()
        assert role in rendered, f"{runtime}/{source.name}: missing role body"
        assert "\nmodel:" in rendered and "\nskills:" not in rendered
    rendered = (root / ".codex" / "agents" / f"{source.stem}.toml").read_text()
    assert role in rendered, f"codex/{source.name}: missing role body"
print("Generated agents retain their roles without shared skill lists.")
