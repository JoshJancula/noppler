#!/usr/bin/env bash
# Build noppler with the pinned Docker toolchain; optionally install on the host.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: scripts/build/build-with-docker.sh [--desktop] [--install] [--no-runtime-image]

Build the CGO-free noppler CLI with the pinned Docker toolchain, and the
Docker runtime image (noppler + ffmpeg) that video and audio processing needs.

  --desktop         Also build Angular in Docker, then the native desktop app
                    on the host (needs host Go + Xcode on macOS, or GTK/WebKit
                    on Linux).
  --no-runtime-image
                    Skip building the runtime image noppler:local (or $IMAGE).
                    It is built by default: without it the CLI and the desktop
                    app can only handle images. Docker caches it, so rebuilds
                    are quick. (--runtime-image is still accepted.)
  --install         Install CLI to ~/.local/bin (override with NOPPLER_INSTALL_DIR).
                    With --desktop on macOS, also copies bin/noppler.app to
                    ~/Applications (override with NOPPLER_APP_INSTALL_DIR).
                    On Linux, also installs noppler-desktop beside the CLI.

Examples:
  ./scripts/build/build-with-docker.sh --install
  ./scripts/build/build-with-docker.sh --desktop --install
EOF
}

install_binary=false
build_desktop=false
build_runtime_image=true
for argument in "$@"; do
  case "$argument" in
    --install) install_binary=true ;;
    --desktop) build_desktop=true ;;
    --runtime-image) build_runtime_image=true ;;
    --no-runtime-image) build_runtime_image=false ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done

case "$(uname -s)" in
  Darwin) target_os=darwin ;;
  Linux) target_os=linux ;;
  *) echo "unsupported operating system: $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  arm64|aarch64) target_arch=arm64 ;;
  x86_64|amd64) target_arch=amd64 ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

# A shell running under Rosetta reports x86_64 on Apple Silicon.
if [[ "$target_os" == darwin ]] && [[ "$(/usr/sbin/sysctl -n hw.optional.arm64 2>/dev/null || true)" == 1 ]]; then
  target_arch=arm64
fi

repo_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$repo_dir"

build_version="${VERSION:-dev-$(date +%s)}"

if [[ "$build_desktop" == true ]]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "--desktop requires Go on the host for the native desktop build." >&2
    exit 1
  fi
  if [[ "$target_os" == darwin ]]; then
    xcrun --find clang >/dev/null
    command -v codesign >/dev/null
    echo "Desktop: Docker builds Angular/CLI; host Go + Xcode builds the macOS app."
  else
    if ! command -v pkg-config >/dev/null 2>&1 || ! pkg-config --exists gtk+-3.0 webkit2gtk-4.1; then
      echo "--desktop requires host GTK3/WebKitGTK 4.1 development libraries and a C compiler." >&2
      exit 1
    fi
    echo "Desktop: Docker builds Angular/CLI; the host builds the native Linux window."
  fi
fi

build_targets=(build)
if [[ "$build_desktop" == true ]]; then
  build_targets+=(frontend)
fi

docker compose run --build --rm \
  -e GOOS="$target_os" \
  -e GOARCH="$target_arch" \
  dev make "${build_targets[@]}" "VERSION=$build_version"
docker image prune -f >/dev/null || true

./bin/noppler version

if [[ "$build_desktop" == true ]]; then
  # Frontend assets already produced in Docker; only package the native host.
  VERSION="$build_version" bash scripts/build/build-desktop.sh
fi

if [[ "$build_runtime_image" == true ]]; then
  VERSION="$build_version" IMAGE="${IMAGE:-noppler:local}" bash scripts/build/docker-image.sh
fi

if [[ "$install_binary" == true ]]; then
  install_dir="${NOPPLER_INSTALL_DIR:-$HOME/.local/bin}"
  mkdir -p "$install_dir"
  install -m 0755 ./bin/noppler "$install_dir/noppler"
  echo "installed $install_dir/noppler"

  if [[ "$build_desktop" == true ]]; then
    if [[ "$target_os" == darwin ]]; then
      app_dir="${NOPPLER_APP_INSTALL_DIR:-$HOME/Applications}"
      mkdir -p "$app_dir"
      /usr/bin/ditto ./bin/noppler.app "$app_dir/noppler.app"
      # ditto merges, so an ffmpeg bundled by an earlier install would stay;
      # replace it with the local build when there is one.
      if [[ -x build/ffmpeg/ffmpeg && -x build/ffmpeg/ffprobe ]]; then
        res="$app_dir/noppler.app/Contents/Resources"
        cp build/ffmpeg/ffmpeg build/ffmpeg/ffprobe "$res/"
        rm -rf "$res/licenses"
        cp -R build/ffmpeg/licenses "$res/licenses"
      fi
      codesign --force --sign - "$app_dir/noppler.app" >/dev/null 2>&1 || true
      touch "$app_dir/noppler.app"
      lsregister=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
      if [[ -x "$lsregister" ]]; then "$lsregister" -f "$app_dir/noppler.app" >/dev/null 2>&1 || true; fi
      echo "installed $app_dir/noppler.app"
    else
      install -m 0755 ./bin/noppler-desktop "$install_dir/noppler-desktop"
      echo "installed $install_dir/noppler-desktop"
    fi
  fi

  case ":$PATH:" in
    *":$install_dir:"*) ;;
    *) echo "add $install_dir to PATH to run: noppler" >&2 ;;
  esac
fi
