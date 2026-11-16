#!/usr/bin/env bash
# Build the local runtime image (noppler + ffmpeg).
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
VERSION="${VERSION:-dev}"
IMAGE="${IMAGE:-noppler:local}"
docker build \
	--target runtime \
	--build-arg "VERSION=${VERSION}" \
	-t "${IMAGE}" \
	"$ROOT"
# Drop untagged leftovers from retagging noppler:local (and sibling rebuilds).
docker image prune -f >/dev/null || true
echo "built ${IMAGE} version=${VERSION}"
