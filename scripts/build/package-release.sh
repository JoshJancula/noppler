#!/usr/bin/env bash
# Build the release archives for the host platform into dist/:
#
#   noppler_<version>_<os>_<arch>          CLI with ffmpeg and ffprobe
#   noppler-desktop_<version>_<os>_<arch>  desktop app, CLI, ffmpeg and ffprobe
#
# Each carries LICENSE, NOTICE, THIRD_PARTY_LICENSES.txt and ffmpeg's licenses/.
#
# Archives are .tar.gz, or .zip on Windows. Needs VERSION (without the v),
# FFMPEG_DIR (the output of build-ffmpeg.sh) and the web UI already built
# (make frontend).
set -euo pipefail
cd "$(dirname "$0")/../.."
: "${VERSION:?set VERSION, for example 0.1.0}"
: "${FFMPEG_DIR:?set FFMPEG_DIR to the build-ffmpeg.sh output}"
ffmpeg_dir="$(cd "$FFMPEG_DIR" && pwd)"
goos="$(go env GOOS)"
goarch="$(go env GOARCH)"
exe=""
[[ "$goos" == windows ]] && exe=".exe"
dist="$PWD/dist"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
mkdir -p "$dist"

# add_bundled copies ffmpeg, ffprobe and every license file into a folder.
add_bundled() {
  cp "$ffmpeg_dir/ffmpeg$exe" "$ffmpeg_dir/ffprobe$exe" "$1/"
  cp -R "$ffmpeg_dir/licenses" "$1/"
  cp LICENSE NOTICE "$stage/THIRD_PARTY_LICENSES.txt" "$1/"
}

# pack archives the contents of a staged folder as dist/<name>.
pack() {
  local name=$1 dir=$2
  if [[ "$goos" == windows ]]; then
    (cd "$dir" && 7z a -tzip -bso0 "$dist/$name.zip" .)
  else
    tar -czf "$dist/$name.tar.gz" -C "$dir" .
  fi
}

VERSION="$VERSION" bash scripts/build/build-desktop.sh
bash scripts/build/third-party-licenses.sh "$stage/THIRD_PARTY_LICENSES.txt"

cli="$stage/cli"
mkdir -p "$cli"
cp README.md "$cli/"
if [[ "$goos" == darwin ]]; then
  cp bin/noppler.app/Contents/Resources/noppler "$cli/"
else
  cp "bin/noppler$exe" "$cli/"
fi
add_bundled "$cli"
pack "noppler_${VERSION}_${goos}_${goarch}" "$cli"

desk="$stage/desktop"
mkdir -p "$desk"
case "$goos" in
darwin)
  # The CLI inside the app finds ffmpeg in Resources too, so the installer can
  # link it instead of shipping a second copy.
  cp -R bin/noppler.app "$desk/"
  add_bundled "$desk/noppler.app/Contents/Resources"
  codesign --force --deep --sign - "$desk/noppler.app"
  ;;
linux)
  cp "bin/noppler" "bin/noppler-desktop" desktop/resources/icon.png "$desk/"
  add_bundled "$desk"
  ;;
windows)
  cp bin/noppler.exe bin/noppler-desktop.exe "$desk/"
  add_bundled "$desk"
  ;;
esac
pack "noppler-desktop_${VERSION}_${goos}_${goarch}" "$desk"
ls -l "$dist"
