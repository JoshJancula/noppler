#!/usr/bin/env bash
# Build the LGPL ffmpeg and ffprobe that release archives ship, for the host
# platform (macOS, Linux, or Windows under an MSYS2 MINGW/CLANG shell).
#
#   scripts/build/build-ffmpeg.sh <out-dir> [<sources-dir>]
#
# <out-dir> receives ffmpeg, ffprobe and licenses/. Source tarballs are kept in
# <sources-dir> (default <out-dir>/../ffmpeg-sources) so a release can publish
# the exact sources, as the LGPL requires.
set -euo pipefail

# Under Rosetta, uname reports x86_64 while the compiler targets arm64, and
# ffmpeg's configure would mix the two. Build natively instead.
if [[ "$(uname -s)" == Darwin && "$(sysctl -n sysctl.proc_translated 2>/dev/null)" == 1 ]]; then
  exec arch -arm64 /bin/bash "$0" "$@"
fi

FFMPEG_VERSION=9.1
FFMPEG_SHA256=1a4d394ae63d190a526cd052eb4415c156b5c5e2df37efab41a7de0b8fde2433
LAME_VERSION=3.100
LAME_SHA256=ddfe36cab873794038ae2c1210557ad34857a4b6bdc515785d1da9e175b1da1e
OGG_VERSION=1.3.6
OGG_SHA256=5c8253428e181840cd20d41f3ca16557a9cc04bad4a3d04cce84808677fa1061
VORBIS_VERSION=1.3.7
VORBIS_SHA256=b33cc4934322bcbf6efcbacf49e3ca01aadbea4114ec9589d1b1e9d20f72954b
SVTAV1_VERSION=4.3.0
SVTAV1_SHA256=95ce8fc2381ba707e65ac8b9b2e165915bfbe9cd4d2f7b0f58d64ce31bd98f6d
DAV1D_VERSION=1.5.5
DAV1D_SHA256=ca96b1d0ba3f01f55de7231d775892b64994ba061aaeeaaa4f662a390b3abf9e

[[ $# -ge 1 ]] || { echo "usage: $0 <out-dir> [<sources-dir>]" >&2; exit 2; }
mkdir -p "$1"
out="$(cd "$1" && pwd)"
sources="${2:-$out/../ffmpeg-sources}"
mkdir -p "$sources"
sources="$(cd "$sources" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
prefix="$work/prefix"
jobs="$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)"

exe=""
extra_config=()
# The OS video encoders: the OS vendor licenses the H.264 and HEVC codecs, so
# the build stays LGPL with no codec of its own. Linux uses SVT-AV1 alone.
os_video=()
cmake_args=()
meson_args=()
case "$(uname -s)" in
Darwin)
  export MACOSX_DEPLOYMENT_TARGET=11.0
  os_video=(--enable-videotoolbox)
  # An Intel cmake under Rosetta would otherwise target x86_64.
  cmake_args=(-DCMAKE_OSX_ARCHITECTURES="$(uname -m)" -DCMAKE_SYSTEM_PROCESSOR="$(uname -m)")
  meson_args=(--cross-file="$work/darwin.ini")
  ;;
Linux) ;;
MINGW* | MSYS* | CLANG*)
  exe=".exe"
  os_video=(--enable-mediafoundation)
  cmake_args=(-G "MSYS Makefiles")
  # Static libgcc and winpthread, so the binaries need no MinGW DLLs.
  extra_config=(--extra-ldflags=-static)
  # The CLANG* MSYS2 environments, used for arm64, ship clang and no gcc.
  if [[ "${MSYSTEM:-}" == CLANG* ]]; then extra_config+=(--cc=clang); fi
  ;;
*) echo "unsupported platform: $(uname -s)" >&2; exit 1 ;;
esac

sha256() {
  if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

# fetch downloads url into the sources folder once, checks it and unpacks it.
fetch() {
  local url=$1 sum=$2 file
  file="$sources/$(basename "$url")"
  [[ -f "$file" ]] || curl -fsSL --retry 3 -o "$file" "$url"
  [[ "$(sha256 "$file")" == "$sum" ]] || { echo "checksum mismatch: $file" >&2; exit 1; }
  tar -xf "$file" -C "$work"
}

fetch "https://ffmpeg.org/releases/ffmpeg-$FFMPEG_VERSION.tar.xz" "$FFMPEG_SHA256"
fetch "https://downloads.sourceforge.net/project/lame/lame/$LAME_VERSION/lame-$LAME_VERSION.tar.gz" "$LAME_SHA256"
fetch "https://downloads.xiph.org/releases/ogg/libogg-$OGG_VERSION.tar.xz" "$OGG_SHA256"
fetch "https://downloads.xiph.org/releases/vorbis/libvorbis-$VORBIS_VERSION.tar.xz" "$VORBIS_SHA256"
fetch "https://gitlab.com/AOMediaCodec/SVT-AV1/-/archive/v$SVTAV1_VERSION/SVT-AV1-v$SVTAV1_VERSION.tar.gz" "$SVTAV1_SHA256"
fetch "https://downloads.videolan.org/pub/videolan/dav1d/$DAV1D_VERSION/dav1d-$DAV1D_VERSION.tar.xz" "$DAV1D_SHA256"

static_lib=(--prefix="$prefix" --disable-shared --enable-static --with-pic)

(
  cd "$work/lame-$LAME_VERSION"
  # lame 3.100 exports a symbol it no longer defines; newer linkers reject it.
  sed -i.bak '/lame_init_old/d' include/libmp3lame.sym
  ./configure "${static_lib[@]}" --disable-frontend --disable-decoder
  make -j"$jobs" install
)
(
  cd "$work/libogg-$OGG_VERSION"
  ./configure "${static_lib[@]}"
  make -j"$jobs" install
)
(
  cd "$work/libvorbis-$VORBIS_VERSION"
  # An Apple-only flag in 1.3.7's configure that current clang rejects.
  sed -i.bak 's/-force_cpusubtype_ALL//g' configure
  ./configure "${static_lib[@]}" --with-ogg="$prefix" --disable-examples --disable-docs
  make -j"$jobs" install
)

(
  cd "$work/SVT-AV1-v$SVTAV1_VERSION"
  cmake -S . -B build ${cmake_args[@]+"${cmake_args[@]}"} \
    -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$prefix" -DCMAKE_INSTALL_LIBDIR=lib \
    -DBUILD_SHARED_LIBS=OFF -DBUILD_APPS=OFF -DBUILD_TESTING=OFF
  cmake --build build -j"$jobs"
  cmake --install build
)

# dav1d decodes AV1: ffmpeg's own AV1 decoder needs hardware support.
if [[ "$(uname -s)" == Darwin ]]; then
  # An Intel meson under Rosetta would otherwise target x86_64.
  arch="$(uname -m)"
  cpu="$arch"
  [[ "$arch" == arm64 ]] && cpu=aarch64
  printf '%s\n' "[binaries]" "c = ['clang', '-arch', '$arch']" "ar = 'ar'" "strip = 'strip'" \
    "[host_machine]" "system = 'darwin'" "cpu_family = '$cpu'" "cpu = '$cpu'" "endian = 'little'" \
    >"$work/darwin.ini"
fi
(
  cd "$work/dav1d-$DAV1D_VERSION"
  meson setup build ${meson_args[@]+"${meson_args[@]}"} --prefix="$prefix" --libdir=lib \
    --buildtype=release --default-library=static -Denable_tools=false -Denable_tests=false
  ninja -C build install
)

features=(
  --disable-autodetect
  --disable-doc --disable-ffplay --disable-network --disable-debug
  --disable-x86asm
  --enable-libmp3lame --enable-libvorbis --enable-libsvtav1 --enable-libdav1d
  ${os_video[@]+"${os_video[@]}"}
)
config=(
  --prefix="$prefix"
  --pkg-config-flags=--static
  --extra-cflags="-I$prefix/include"
  --extra-ldflags="-L$prefix/lib"
  ${extra_config[@]+"${extra_config[@]}"}
  "${features[@]}"
)
(
  cd "$work/ffmpeg-$FFMPEG_VERSION"
  PKG_CONFIG_PATH="$prefix/lib/pkgconfig" ./configure "${config[@]}" | tee "$work/configure.log"
  grep -q "^License: LGPL" "$work/configure.log" || { echo "ffmpeg configured with a non-LGPL license" >&2; exit 1; }
  make -j"$jobs"
  cp "ffmpeg$exe" "ffprobe$exe" "$out/"
)

licenses="$out/licenses"
mkdir -p "$licenses"
cp "$work/ffmpeg-$FFMPEG_VERSION/COPYING.LGPLv2.1" "$licenses/ffmpeg-LGPL-2.1.txt"
cp "$work/lame-$LAME_VERSION/COPYING" "$licenses/lame-LGPL.txt"
cp "$work/libogg-$OGG_VERSION/COPYING" "$licenses/libogg-BSD.txt"
cp "$work/libvorbis-$VORBIS_VERSION/COPYING" "$licenses/libvorbis-BSD.txt"
cp "$work/SVT-AV1-v$SVTAV1_VERSION/LICENSE.md" "$licenses/svt-av1-BSD-3-Clause-Clear.txt"
cp "$work/SVT-AV1-v$SVTAV1_VERSION/PATENTS.md" "$licenses/svt-av1-AOM-patent-license.txt"
cp "$work/dav1d-$DAV1D_VERSION/COPYING" "$licenses/dav1d-BSD-2-Clause.txt"
cat >"$licenses/README.txt" <<EOF
ffmpeg and ffprobe in this archive are FFmpeg $FFMPEG_VERSION, licensed under
the LGPL 2.1 or later, built with LAME $LAME_VERSION (LGPL), libogg
$OGG_VERSION and libvorbis $VORBIS_VERSION (BSD), SVT-AV1 $SVTAV1_VERSION
(BSD 3-Clause Clear, with the Alliance for Open Media patent licence) and
dav1d $DAV1D_VERSION (BSD 2-Clause). H.264 and HEVC video is encoded with the
operating system's encoder where there is one (VideoToolbox on macOS, Media
Foundation on Windows). They are separate programs that Noppler runs; Noppler
itself is licensed under the Apache License 2.0.

The exact sources (ffmpeg-sources.tar) and the build script are published
with each Noppler release at https://github.com/JoshJancula/noppler/releases.

Configure options: ${features[*]}
EOF
"$out/ffmpeg$exe" -hide_banner -version | head -n 1
echo "Built $out"
