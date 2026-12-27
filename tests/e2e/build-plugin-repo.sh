#!/usr/bin/env bash
# Builds a local plugin repository fixture (catalog + linux binaries) from the
# server-node-checker-plugins checkout nested in this workspace, for e2e runs.
# Usage: tests/e2e/build-plugin-repo.sh [arch] [output-dir]
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ARCH="${1:-arm64}"
OUT="${2:-$ROOT/dist/e2e/plugins-repo}"
SRC="$ROOT/dist/e2e/plugin-src"
PLUGIN_REPO="$ROOT/server-node-checker-plugins"
export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOPATH="$ROOT/.gopath" GOMODCACHE="$ROOT/.gopath/pkg/mod" GOCACHE="$ROOT/.gocache"
mkdir -p "$ROOT/dist/e2e"
rm -rf "$OUT" "$SRC"
mkdir -p "$OUT" "$SRC"
cp "$PLUGIN_REPO/catalog.yaml" "$OUT/catalog.yaml"
cp -f "$PLUGIN_REPO/manifest.json" "$OUT/manifest.json"
cp "$PLUGIN_REPO/go.mod" "$PLUGIN_REPO/go.sum" "$SRC/"
cp -R "$PLUGIN_REPO/plugins" "$PLUGIN_REPO/cmd" "$SRC/"
(cd "$SRC" && GOWORK=off go mod edit -replace=github.com/taylor840326/server-node-checker="$ROOT")
# The catalog declares both linux/amd64 and linux/arm64 assets; install the
# repository copies every declared platform, so build the full asset set.
for arch in amd64 arm64; do
  for dir in "$SRC"/cmd/snc-plugin-*; do
    name="${dir##*/snc-plugin-}"
    (cd "$SRC" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
      go build -trimpath -ldflags "-s -w" \
      -o "$OUT/snc-plugin-${name}-linux-${arch}" "./cmd/snc-plugin-${name}")
  done
done
# Re-pin the fixture catalog to the freshly built binaries (local builds carry
# a module replace path in their build info, so their digests differ from the
# release-built assets pinned in the upstream repository catalog).
python3 - "$OUT" <<'PY'
import hashlib, os, re, sys
out = sys.argv[1]
path = os.path.join(out, "catalog.yaml")
text = open(path).read()
def repl(m):
    f = m.group(2)
    h = hashlib.sha256(open(os.path.join(out, f), "rb").read()).hexdigest()
    return m.group(1) + f + "\n" + m.group(3) + h
text = re.sub(r"(\s+file: )(snc-plugin-[^\n]+)\n(\s+sha256: )[0-9a-f]+", repl, text)
open(path, "w").write(text)
PY

echo "plugin repo fixture: $OUT ($ARCH, amd64+arm64)"
