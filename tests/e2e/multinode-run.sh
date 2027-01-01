#!/usr/bin/env bash
# Executed inside the controller container by tests/e2e/run-multinode.sh.
set -euo pipefail
ARCH="${1:-arm64}"
apt-get update -qq
apt-get install -y -qq --no-install-recommends ca-certificates curl openssh-client jq >/dev/null
install -m 755 "dist/e2e/stress-ng-linux-$ARCH" /usr/local/bin/stress-ng
install -m 755 "dist/e2e/snc-linux-$ARCH" /usr/local/bin/snc
snc scenarios pull --repo /work/dist/e2e/scenarios-repo --force >/dev/null
snc plugins add /work/dist/e2e/plugins-repo --name local --yes >/dev/null
snc check --scenario example --config /work/dist/e2e/multi/nodes.yaml --yes --no-tui --duration 1m \
  --check-param memory.targetPercent=20 --check-param memory.workers=2 \
  --criteria /work/tests/e2e/example-short-criteria.yaml --report-format json \
  --output /work/dist/e2e/example-multi.json
# Remote temp dirs are cleaned at the end of a run and their ledger entries dropped.
if [ -f /root/.local/state/snc/artifacts.json ] && grep -q 'remote-dir' /root/.local/state/snc/artifacts.json; then
  echo "remote-dir entry still recorded after successful cleanup"
  cat /root/.local/state/snc/artifacts.json
  exit 1
fi

echo "==> clean --remote removes a recorded remote temp directory"
RID=20260101-000000-abcd
RTMP="/tmp/snc-v0.2.0-$RID"
SSH_OPTS="-i /work/dist/e2e/multi/id_ed25519 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=/root/.ssh/known_hosts -o LogLevel=ERROR"
ssh $SSH_OPTS root@snc-e2e-w1 "mkdir -p $RTMP && echo stale > $RTMP/snc"
LEDGER=/root/.local/state/snc/artifacts.json
jq --arg p "$RTMP" --arg r "$RID" '.entries += [{"type":"remote-dir","path":$p,"node":"snc-w1","address":"snc-e2e-w1","user":"root","port":22,"runId":$r,"createdAt":"2026-12-25T00:00:00Z"}]' "$LEDGER" > /tmp/ledger.json
mv /tmp/ledger.json "$LEDGER"
if ! snc clean --yes --remote --config /work/dist/e2e/multi/nodes.yaml --scenarios --json > /tmp/clean-remote.json; then
  echo "clean --remote failed:"
  cat /tmp/clean-remote.json
  exit 1
fi
cat /tmp/clean-remote.json
if ssh $SSH_OPTS root@snc-e2e-w1 "[ -e $RTMP ]"; then
  echo "remote temp dir was not removed by snc clean --remote"
  exit 1
fi
grep -q '"type": "remote-dir"' /tmp/clean-remote.json
grep -q '"errors": 0' /tmp/clean-remote.json
[ -f /work/dist/e2e/example-multi.json ]
if [ -d /root/.local/share/snc/plugins/local/stress-ng-cpu ]; then
  : # plugin binaries are still installed here; only clean --plugins removes them
fi
