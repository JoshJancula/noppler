#!/bin/sh
# Install Noppler from GitHub Releases:
#
#   curl -fsSL https://raw.githubusercontent.com/JoshJancula/noppler/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/JoshJancula/noppler/main/install.sh | sh -s -- --desktop
#
# Set NOPPLER_VERSION to pin a release, or NOPPLER_RELEASE_URL to download
# from a mirror. Source with NOPPLER_INSTALL_SOURCE_ONLY=1
# to exercise helper functions without installing anything.
set -eu

REPO="JoshJancula/noppler"

fail() { printf '%s\n' "noppler install: $*" >&2; exit 1; }

detect_os() {
  case "$(uname -s)" in
    Darwin) printf '%s\n' darwin ;;
    Linux) printf '%s\n' linux ;;
    *) fail "unsupported operating system: $(uname -s) (on Windows use install.ps1)" ;;
  esac
}

detect_arch() {
  # A Rosetta shell reports x86_64 on Apple silicon; ask for the hardware.
  if [ "$(uname -s)" = Darwin ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ]; then
    printf '%s\n' arm64; return
  fi
  case "$(uname -m)" in
    x86_64|amd64) printf '%s\n' amd64 ;;
    arm64|aarch64) printf '%s\n' arm64 ;;
    *) fail "unsupported architecture: $(uname -m)" ;;
  esac
}

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | awk '{print $1}'
  else fail "need sha256sum or shasum to verify the release"; fi
}

# verify_checksum uses its own variable names: POSIX sh has no local
# variables, and assigning the caller's $archive here would change it.
verify_checksum() {
  verify_file=$1 verify_sums=$2
  expected=$(awk -v name="$(basename "$verify_file")" '$2 == name || $2 == "*"name {print $1; exit}' "$verify_sums")
  [ -n "$expected" ] || fail "checksum missing for $(basename "$verify_file")"
  actual=$(sha256_file "$verify_file")
  [ "$actual" = "$expected" ] || fail "checksum verification failed"
}

release_version() {
  if [ -n "${NOPPLER_VERSION:-}" ]; then printf '%s\n' "${NOPPLER_VERSION#v}"; return; fi
  curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"v\{0,1\}\([^"]*\)".*/\1/p' | head -n 1
}

# webkit_hint prints how to install WebKitGTK when the desktop app cannot
# find it, using the distribution's package manager.
webkit_hint() {
  if command -v ldconfig >/dev/null 2>&1 && ldconfig -p 2>/dev/null | grep -q 'libwebkit2gtk-4\.1'; then return; fi
  # shellcheck source=/dev/null
  [ -r /etc/os-release ] && . /etc/os-release
  case " ${ID:-} ${ID_LIKE:-} " in
    *" debian "*|*" ubuntu "*) cmd="sudo apt install libwebkit2gtk-4.1-0" ;;
    *" fedora "*|*" rhel "*) cmd="sudo dnf install webkit2gtk4.1" ;;
    *" arch "*) cmd="sudo pacman -S webkit2gtk-4.1" ;;
    *" suse "*|*" opensuse "*) cmd="sudo zypper install libwebkit2gtk-4_1-0" ;;
    *) cmd="install WebKitGTK 4.1 (libwebkit2gtk-4.1) with your package manager" ;;
  esac
  printf '%s\n' "The desktop app needs WebKitGTK 4.1, which was not found. Install it with:" "  $cmd"
}

main() {
  desktop=0
  for arg in "$@"; do
    case "$arg" in
      --desktop) desktop=1 ;;
      *) fail "unknown option: $arg (supported: --desktop)" ;;
    esac
  done
  command -v curl >/dev/null 2>&1 || fail "curl is required"
  # Separate assignments, so a failed detect_os stops the script under set -e.
  os=$(detect_os)
  arch=$(detect_arch)
  version=$(release_version)
  [ -n "$version" ] || fail "could not determine latest release; set NOPPLER_VERSION"
  kind=noppler
  [ "$desktop" = 1 ] && kind=noppler-desktop
  archive="${kind}_${version}_${os}_${arch}.tar.gz"
  base="${NOPPLER_RELEASE_URL:-https://github.com/$REPO/releases/download/v$version}"
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/noppler.XXXXXX")
  trap 'rm -rf "$tmp"' EXIT HUP INT TERM
  curl -fL "$base/$archive" -o "$tmp/$archive"
  curl -fL "$base/checksums.txt" -o "$tmp/checksums.txt"
  verify_checksum "$tmp/$archive" "$tmp/checksums.txt"
  if command -v cosign >/dev/null 2>&1; then
    curl -fsSL "$base/checksums.txt.sigstore.json" -o "$tmp/checksums.txt.sigstore.json" || fail "cosign bundle download failed"
    # Signed from the version's tag on a tag push, or from main when the
    # auto-version workflow calls the release workflow.
    escaped_version=$(printf '%s' "$version" | sed 's/[.]/\\./g')
    cosign verify-blob \
      --bundle "$tmp/checksums.txt.sigstore.json" \
      --certificate-identity-regexp "^https://github\\.com/$REPO/\\.github/workflows/release\\.yml@refs/(tags/v$escaped_version|heads/main)\$" \
      --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
      "$tmp/checksums.txt" >/dev/null || fail "cosign verification failed"
  fi
  mkdir -p "$tmp/x"
  tar -xzf "$tmp/$archive" -C "$tmp/x"

  bindir="${NOPPLER_INSTALL_DIR:-$HOME/.local/bin}"
  mkdir -p "$bindir"
  if [ "$os" = darwin ] && [ "$desktop" = 1 ]; then
    appdir="${NOPPLER_APP_INSTALL_DIR:-$HOME/Applications}"
    mkdir -p "$appdir"
    rm -rf "$appdir/noppler.app"
    mv "$tmp/x/noppler.app" "$appdir/noppler.app"
    cli="$appdir/noppler.app/Contents/Resources/noppler"
    printf '%s\n' "Noppler v$version app installed to $appdir/noppler.app"
  else
    home="${NOPPLER_HOME:-$HOME/.local/share/noppler}"
    mkdir -p "$(dirname "$home")"
    rm -rf "$home"
    mv "$tmp/x" "$home"
    cli="$home/noppler"
    if [ "$desktop" = 1 ]; then
      apps="$HOME/.local/share/applications"
      mkdir -p "$apps"
      cat >"$apps/noppler.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Noppler
Exec=$home/noppler-desktop
Icon=$home/icon.png
Categories=AudioVideo;
EOF
      printf '%s\n' "Noppler v$version app installed to $home (find it in your applications menu)"
      webkit_hint
    fi
  fi
  ln -sf "$cli" "$bindir/noppler"
  printf '%s\n' "Noppler v$version CLI installed to $bindir/noppler"
  case ":$PATH:" in *":$bindir:"*) ;; *) printf '%s\n' "warning: $bindir is not on your PATH; add: export PATH=\"$bindir:\$PATH\"" >&2;; esac
  printf '%s\n' "Get started: noppler doctor"
}

[ "${NOPPLER_INSTALL_SOURCE_ONLY:-}" = 1 ] || main "$@"
