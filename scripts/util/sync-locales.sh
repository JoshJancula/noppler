#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
mkdir -p "$ROOT/web/src/assets/i18n" "$ROOT/web/src/app/testing"
cp "$ROOT"/internal/i18n/locales/*.json "$ROOT/web/src/assets/i18n/"
cp "$ROOT/internal/i18n/locales/en.json" "$ROOT/web/src/app/testing/en.json"
echo "synced locales → web/src/assets/i18n"
