#!/usr/bin/env bash
# Write the licenses of everything compiled into this platform's release
# binaries: Go's standard library, the Go modules the CLI and desktop app link,
# the model weights, GeoNames place names and the web UI's npm packages.
# ffmpeg's licenses ship separately in licenses/.
#
#   scripts/build/third-party-licenses.sh <out-file>
#
# Needs the web UI built first (make frontend), which writes the npm licenses
# and installs web/node_modules.
set -euo pipefail
[[ $# -eq 1 ]] || { echo "usage: $0 <out-file>" >&2; exit 2; }
out=$1
cd "$(dirname "$0")/../.."
npm_licenses=desktop/assets/build/3rdpartylicenses.txt
[[ -f "$npm_licenses" ]] || { echo "missing $npm_licenses; run make frontend first" >&2; exit 1; }
tags=production
[[ "$(go env GOOS)" == linux ]] && tags=production,webkit2_41

section() { printf '\n%s\n%s\n%s\n\n' "================================================================" "$1" "================================================================"; }

# modules lists "path@version dir" for every non-project module linked into
# the CLI and the desktop app.
modules() {
  local f='{{with .Module}}{{.Path}}@{{.Version}} {{with .Replace}}{{.Dir}}{{else}}{{.Dir}}{{end}}{{end}}'
  go list -deps -f "$f" ./cmd/noppler
  (cd desktop && go list -tags "$tags" -deps -f "$f" .)
}

{
  echo "Third-party licenses for Noppler. Noppler's own license is in LICENSE,"
  echo "and ffmpeg's licenses are in licenses/."
  section "Go standard library"
  goroot=$(go env GOROOT)
  # Homebrew keeps LICENSE one level above GOROOT.
  for f in LICENSE PATENTS; do
    if [[ -f "$goroot/$f" ]]; then cat "$goroot/$f"; else cat "$goroot/../$f"; fi
    echo
  done
  modules | grep -Ev '^github.com/JoshJancula/noppler(/desktop)?@' | grep -v '^ *$' | sort -u | while read -r mod dir; do
    files=$(find "$dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' \) | sort)
    [[ -n "$files" ]] || { echo "no license file for $mod in $dir" >&2; exit 1; }
    section "$mod"
    for f in $files; do cat "$f"; echo; done
  done
  section "YAMNet model weights (internal/dsp/yamnet)"
  cat internal/dsp/yamnet/NOTICE
  echo
  echo "Licensed under the Apache License, Version 2.0; the text is in LICENSE."
  section "YuNet face detection weights (internal/redact/yunet)"
  cat internal/redact/yunet/NOTICE
  echo
  cat internal/redact/yunet/LICENSE
  section "SFace face recognition weights (internal/redact/sface)"
  cat internal/redact/sface/NOTICE
  echo
  cat internal/redact/sface/LICENSE
  section "MobileFaceNet face recognition weights, used by the cloak (internal/redact/mbf)"
  cat internal/redact/mbf/NOTICE
  section "GeoNames place names (internal/places)"
  cat internal/places/NOTICE
  section "Web UI npm packages"
  cat "$npm_licenses"
  # maplibre-gl ships its dependencies compiled into its own files, so the
  # Angular build above lists only maplibre-gl itself.
  section "npm packages compiled into maplibre-gl"
  node scripts/build/prebundled-npm-licenses.mjs maplibre-gl
} >"$out"
echo "Wrote $out"
