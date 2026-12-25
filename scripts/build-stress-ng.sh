#!/usr/bin/env bash
# Build a statically linked stress-ng binary for the current Linux architecture.
# Used by .github/workflows/tools-release.yml and locally via Docker.
#
# Usage: scripts/build-stress-ng.sh <version> <output-path>
#   version      stress-ng release version, e.g. 0.18.07 (tag V0.18.07)
#   output-path  destination file, e.g. dist/stress-ng-linux-amd64
set -euo pipefail

VERSION="${1:?usage: build-stress-ng.sh <version> <output-path>}"
OUT="${2:?usage: build-stress-ng.sh <version> <output-path>}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TARBALL_URL="${STRESS_NG_URL:-https://github.com/ColinIanKing/stress-ng/archive/refs/tags/V${VERSION}.tar.gz}"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

# Static link needs the C toolchain plus make; optional feature libraries are
# detected by stress-ng's Makefile.config and only linked when present, so a
# minimal build environment yields a portable binary that still implements the
# CPU and VM stressors snc relies on.
if command -v apt-get >/dev/null 2>&1; then
  if ! command -v make >/dev/null 2>&1 || ! command -v cc >/dev/null 2>&1; then
    apt-get update -qq
    apt-get install -y -qq --no-install-recommends build-essential ca-certificates curl
  fi
elif command -v dnf >/dev/null 2>&1; then
  if ! command -v make >/dev/null 2>&1 || ! command -v gcc >/dev/null 2>&1; then
    dnf install -y gcc make glibc-static
  fi
fi

echo "==> downloading stress-ng V${VERSION}"
curl -fsSL --retry 3 -o "$WORK/stress-ng.tar.gz" "$TARBALL_URL"
mkdir -p "$WORK/src"
tar -xzf "$WORK/stress-ng.tar.gz" -C "$WORK/src" --strip-components=1

echo "==> building static stress-ng (CC=${CC:-cc})"
cd "$WORK/src"
make -j"$(nproc)" STATIC=1 LDFLAGS="-s" stress-ng

mkdir -p "$(dirname "$ROOT_DIR/$OUT")"
install -m 0755 stress-ng "$ROOT_DIR/$OUT"
echo "==> built $OUT"
file "$OUT" 2>/dev/null || true
