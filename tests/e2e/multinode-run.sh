#!/usr/bin/env bash
# Executed inside the controller container by tests/e2e/run-multinode.sh.
set -euo pipefail
ARCH="${1:-arm64}"
apt-get update -qq
apt-get install -y -qq --no-install-recommends ca-certificates curl >/dev/null
install -m 755 "dist/e2e/stress-ng-linux-$ARCH" /usr/local/bin/stress-ng
install -m 755 "dist/e2e/snc-linux-$ARCH" /usr/local/bin/snc
snc scenarios pull --repo /work/dist/e2e/scenarios-repo --force >/dev/null
snc check --scenario ceph --config /work/dist/e2e/multi/nodes.yaml --yes --no-tui --duration 1m \
  --check-param memory.targetPercent=20 --check-param memory.workers=2 \
  --criteria /work/tests/e2e/ceph-short-criteria.yaml \
  --output /work/dist/e2e/ceph-multi.json
# Remote temp dirs are cleaned at the end of a run and their ledger entries dropped.
if [ -f /root/.local/state/snc/artifacts.json ] && grep -q 'remote-dir' /root/.local/state/snc/artifacts.json; then
  echo "remote-dir entry still recorded after successful cleanup"
  cat /root/.local/state/snc/artifacts.json
  exit 1
fi
