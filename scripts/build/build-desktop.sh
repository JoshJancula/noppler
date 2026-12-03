#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
version="${VERSION:-dev-$(date +%s)}"
ldflags="-X main.version=$version"
flags=(-buildvcs=false -trimpath -ldflags "$ldflags")
# Info.plist needs a numeric version; dev builds report 0.0.0.
plist_version=0.0.0
[[ "$version" =~ ^v?([0-9]+\.[0-9]+\.[0-9]+) ]] && plist_version="${BASH_REMATCH[1]}"
case "$(uname -s)" in
Darwin)
  app="bin/noppler.app"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  if [ ! -f desktop/resources/AppIcon.icns ] || [ ! -f desktop/resources/icon.png ]; then
    ./scripts/util/generate-app-icon.sh
  fi
  (cd desktop && CGO_ENABLED=1 CGO_LDFLAGS="${CGO_LDFLAGS:-} -framework UniformTypeIdentifiers -framework Cocoa" go build -tags production "${flags[@]}" \
    -o "../$app/Contents/MacOS/noppler-desktop" .)
  CGO_ENABLED=0 go build "${flags[@]}" -o "$app/Contents/Resources/noppler" ./cmd/noppler
  cp desktop/resources/AppIcon.icns "$app/Contents/Resources/AppIcon.icns"
  cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>Noppler</string>
<key>CFBundleDisplayName</key><string>Noppler</string>
<key>CFBundleIdentifier</key><string>com.noppler.desktop</string>
<key>CFBundleExecutable</key><string>noppler-desktop</string>
<key>CFBundleIconFile</key><string>AppIcon</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>$plist_version</string>
<key>CFBundleVersion</key><string>0</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
  codesign --force --sign - "$app" || true
  # Nudge Launch Services so Dock/Finder pick up the new icon.
  /System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f "$app" 2>/dev/null || true
  echo "Built $app"
  ;;
Linux)
  mkdir -p bin
  CGO_ENABLED=0 go build "${flags[@]}" -o bin/noppler ./cmd/noppler
  (cd desktop && CGO_ENABLED=1 go build -tags 'production,webkit2_41' "${flags[@]}" -o ../bin/noppler-desktop .)
  echo "Built bin/noppler-desktop"
  ;;
MINGW* | MSYS* | CLANG* | CYGWIN*)
  mkdir -p bin
  CGO_ENABLED=0 go build "${flags[@]}" -o bin/noppler.exe ./cmd/noppler
  # windowsgui: no console window behind the app.
  (cd desktop && go build -tags production -buildvcs=false -trimpath -ldflags "$ldflags -H windowsgui" -o ../bin/noppler-desktop.exe .)
  echo "Built bin/noppler-desktop.exe"
  ;;
*)
  echo "Build the desktop app on macOS, Linux or Windows (MSYS2) with this script." >&2
  exit 1
  ;;
esac
