#!/usr/bin/env bash
# Shortened end-to-end smoke test of snc against the public Example scenario,
# executed inside an Ubuntu 24.04 container (OrbStack/Docker on any host).
#
# Usage: tests/e2e/run-local.sh [arch]   (default: arm64 on arm hosts, amd64 otherwise)
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"
ARCH="${1:-}"
if [ -z "$ARCH" ]; then
  case "$(uname -m)" in
    arm64|aarch64) ARCH=arm64 ;;
    *) ARCH=amd64 ;;
  esac
fi

export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOPATH="$ROOT/.gopath" GOMODCACHE="$ROOT/.gopath/pkg/mod" GOCACHE="$ROOT/.gocache"

echo "==> cross-compiling snc (linux/$ARCH)"
mkdir -p dist/e2e
CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath \
  -ldflags "-s -w -X github.com/taylor840326/server-node-checker/pkg/version.Version=v0.5.0-e2e" \
  -o "dist/e2e/snc-linux-$ARCH" ./cmd/snc

if [ "${SNC_E2E_USE_LOCAL_SCENARIO:-0}" = "1" ]; then
  echo "==> using local scenario repository (SNC_E2E_USE_LOCAL_SCENARIO=1)"
  if [ ! -d dist/e2e/scenarios-repo/.git ]; then
    echo "local scenario repository dist/e2e/scenarios-repo not found" >&2
    exit 1
  fi
elif [ ! -d dist/e2e/scenarios-repo/.git ]; then
  echo "==> cloning scenario repository"
  rm -rf dist/e2e/scenarios-repo
  git clone --depth 1 https://github.com/taylor840326/server-node-scenarios dist/e2e/scenarios-repo
else
  git -C dist/e2e/scenarios-repo fetch --depth 1 origin main >/dev/null 2>&1 || true
  git -C dist/e2e/scenarios-repo reset --hard origin/main >/dev/null 2>&1 || true
fi

echo "==> building plugin repository fixture (linux/$ARCH)"
bash tests/e2e/build-plugin-repo.sh "$ARCH"

if [ ! -f "dist/e2e/stress-ng-linux-$ARCH" ]; then
  echo "==> building static stress-ng asset (linux/$ARCH)"
  docker run --rm --platform "linux/$ARCH" -v "$ROOT":/work -w /work ubuntu:24.04 \
    bash -c "apt-get update -qq && apt-get install -y -qq --no-install-recommends ca-certificates curl >/dev/null && bash server-node-checker-plugins/scripts/build-stress-ng.sh 0.18.07 dist/e2e/stress-ng-linux-$ARCH"
fi

echo "==> running e2e in ubuntu:24.04 container (linux/$ARCH)"
rm -f dist/e2e/example-fail.json dist/e2e/example-pass.json dist/e2e/example-iperf2-error.json
docker run --rm --platform "linux/$ARCH" -v "$ROOT":/work -w /work ubuntu:24.04 \
  bash tests/e2e/container-run.sh "$ARCH"
