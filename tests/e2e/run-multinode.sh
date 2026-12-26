#!/usr/bin/env bash
# Two-node e2e: control container runs snc, a second container acts as an SSH
# worker (root + key auth). Validates SSH preflight, binary dispatch, remote
# stress-ng execution and multi-node aggregation.
#
# Usage: tests/e2e/run-multinode.sh [arch]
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

NET=snc-e2e-net
WORKER=snc-e2e-w1
rm -rf dist/e2e/multi && mkdir -p dist/e2e/multi
rm -f dist/e2e/example-multi.json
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
CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -ldflags "-s -w -X github.com/taylor840326/server-node-checker/pkg/version.Version=v0.5.0-e2e" -o "dist/e2e/snc-linux-$ARCH" ./cmd/snc
echo "==> building plugin repository fixture (linux/$ARCH)"
bash tests/e2e/build-plugin-repo.sh "$ARCH"
if [ ! -f "dist/e2e/stress-ng-linux-$ARCH" ]; then
  docker run --rm --platform "linux/$ARCH" -v "$ROOT":/work -w /work ubuntu:24.04 \
    bash -c "apt-get update -qq && apt-get install -y -qq --no-install-recommends ca-certificates curl >/dev/null && bash server-node-checker-plugins/scripts/build-stress-ng.sh 0.18.07 dist/e2e/stress-ng-linux-$ARCH"
fi
ssh-keygen -q -t ed25519 -N "" -f dist/e2e/multi/id_ed25519
cat > dist/e2e/multi/nodes.yaml <<YAML
apiVersion: snc/v1
kind: NodeConfig
ssh:
  user: root
  port: 22
  key: /work/dist/e2e/multi/id_ed25519
  timeout: 10s
  hostKeyPolicy: accept-new
nodes:
  - name: snc-w1
    address: $WORKER
    role: worker
YAML

cleanup() {
  docker rm -f "$WORKER" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
}
trap cleanup EXIT
docker network rm "$NET" >/dev/null 2>&1 || true
docker network create "$NET" >/dev/null
docker run -d --name "$WORKER" --network "$NET" --platform "linux/$ARCH" -v "$ROOT":/work ubuntu:24.04 sleep infinity >/dev/null
docker exec "$WORKER" bash -c "
set -e
apt-get update -qq
apt-get install -y -qq --no-install-recommends openssh-server >/dev/null
mkdir -p /root/.ssh && chmod 700 /root/.ssh
install -m 600 /work/dist/e2e/multi/id_ed25519.pub /root/.ssh/authorized_keys
ssh-keygen -A >/dev/null
sed -i 's/^#*PermitRootLogin.*/PermitRootLogin yes/' /etc/ssh/sshd_config
grep -q '^PermitRootLogin yes' /etc/ssh/sshd_config
service ssh start >/dev/null || /usr/sbin/sshd
install -m 755 /work/dist/e2e/stress-ng-linux-$ARCH /usr/local/bin/stress-ng
"

docker run --rm --network "$NET" --platform "linux/$ARCH" -v "$ROOT":/work -w /work ubuntu:24.04 \
  bash tests/e2e/multinode-run.sh "$ARCH"

if docker exec "$WORKER" sh -c 'ls -d /tmp/snc-* >/dev/null 2>&1'; then
  echo "worker temp dir was not cleaned"
  exit 1
fi
python3 - <<'PY'
import json
r = json.load(open("dist/e2e/example-multi.json"))
assert r["exitCode"] == 0 and r["verdict"] == "PASS", (r["exitCode"], r["verdict"])
assert len(r["nodes"]) == 2 and all(n["state"] == "online" for n in r["nodes"]), r["nodes"]
cpu = next(c for c in r["checks"] if c["id"] == "cpu")
assert cpu["verdict"] == "PASS" and len(cpu["nodeVerdicts"]) == 2, cpu
mem = next(c for c in r["checks"] if c["id"] == "memory")
assert mem["verdict"] == "PASS" and len(mem["nodeVerdicts"]) == 2, mem
print("multi-node e2e OK:", [(n["name"], n["state"]) for n in r["nodes"]],
      {c["id"]: c["verdict"] for c in r["checks"]})
PY
