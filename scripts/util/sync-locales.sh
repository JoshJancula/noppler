#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
mkdir -p "$ROOT/web/src/assets/i18n"
cp "$ROOT"/internal/i18n/locales/*.json "$ROOT/web/src/assets/i18n/"
echo "synced locales → web/src/assets/i18n"
