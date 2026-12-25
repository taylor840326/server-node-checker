#!/usr/bin/env bash
# Executed inside an Ubuntu 24.04 container by tests/e2e/run-local.sh.
# Expects the repository mounted at /work and architecture binaries under
# dist/e2e/{snc,stress-ng}-linux-<arch>.
set -euo pipefail
ARCH="${1:-arm64}"

apt-get update -qq
apt-get install -y -qq --no-install-recommends ca-certificates curl >/dev/null
install -m 0755 "dist/e2e/stress-ng-linux-$ARCH" /usr/local/bin/stress-ng
install -m 0755 "dist/e2e/snc-linux-$ARCH" /usr/local/bin/snc
# The scenario repo is cloned on the host and mounted at /work/dist/e2e/scenarios-repo,
# so the e2e does not depend on GitHub raw access from the container.
snc scenarios pull --repo /work/dist/e2e/scenarios-repo --force >/dev/null

echo "==> FAIL path (memory target 20% violates default >=90% rule)"
set +e
snc check --scenario ceph --yes --no-tui --duration 1m \
  --check-param memory.targetPercent=20 --check-param memory.workers=2 \
  --output /work/dist/e2e/ceph-fail.json > /tmp/fail.log 2>&1
FAIL_EXIT=$?
set -e
if [ "$FAIL_EXIT" -ne 1 ]; then
  echo "expected exit 1, got $FAIL_EXIT"
  cat /tmp/fail.log
  exit 1
fi
grep -q 'FAIL memory' /tmp/fail.log
grep -q 'exit=1' /tmp/fail.log

echo "==> PASS path (relaxed criteria) with Web console & API"
snc check --scenario ceph --yes --no-tui --duration 1m \
  --check-param memory.targetPercent=20 --check-param memory.workers=2 \
  --criteria /work/tests/e2e/ceph-short-criteria.yaml \
  --web --web-addr 127.0.0.1:8787 --web-user admin --web-password secret \
  --output /work/dist/e2e/ceph-pass.json > /tmp/pass.log 2>&1 &
PID=$!

READY=0
for _ in $(seq 1 40); do
  if curl -s -o /dev/null http://127.0.0.1:8787/api/v1/healthz; then
    READY=1
    break
  fi
  sleep 1
done
if [ "$READY" -ne 1 ]; then
  echo "web console did not become ready"
  cat /tmp/pass.log
  exit 1
fi

CODE401=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8787/api/v1/status)
CODE200=$(curl -s -o /tmp/status.json -w '%{http_code}' -u admin:secret http://127.0.0.1:8787/api/v1/status)
INDEX=$(curl -s -o /tmp/index.html -w '%{http_code}' -u admin:secret http://127.0.0.1:8787/)
echo "web: status-no-auth=$CODE401 status-auth=$CODE200 index=$INDEX"
[ "$CODE401" = 401 ] && [ "$CODE200" = 200 ] && [ "$INDEX" = 200 ]
grep -q 'Server Node Checker' /tmp/index.html
grep -q '"schemaVersion":"1"' /tmp/status.json

STATE=""
for _ in $(seq 1 200); do
  STATE=$(curl -s -u admin:secret http://127.0.0.1:8787/api/v1/status \
    | grep -o '"state": *"[a-z]*"' | head -1 | sed 's/.*"\([a-z]*\)"$/\1/')
  if [ -n "$STATE" ] && [ "$STATE" != running ]; then
    break
  fi
  sleep 1
done
echo "final state: ${STATE:-unknown}"
if [ "$STATE" = running ] || [ -z "$STATE" ]; then
  kill -9 "$PID" 2>/dev/null || true
  echo "run did not finish in time"
  cat /tmp/pass.log
  exit 1
fi
[ "$STATE" = passed ]

kill -INT "$PID"
set +e
wait "$PID"
PASS_EXIT=$?
set -e
if [ "$PASS_EXIT" -ne 0 ]; then
  echo "expected exit 0, got $PASS_EXIT"
  cat /tmp/pass.log
  exit 1
fi
grep -q 'PASS memory' /tmp/pass.log

echo "==> clean command (ledger-backed, dry-run preview, safe removal)"
LEDGER=/root/.local/state/snc/artifacts.json
[ -f "$LEDGER" ]
grep -q '/work/dist/e2e/ceph-fail.json' "$LEDGER"
grep -q '/work/dist/e2e/ceph-pass.json' "$LEDGER"
grep -q 'scenarios/catalog.yaml' "$LEDGER"
grep -q 'scenarios/ceph/scenario.yaml' "$LEDGER"

if ! snc clean --dry-run --json > /tmp/clean-dry.json; then
  echo "clean --dry-run exited non-zero:"
  cat /tmp/clean-dry.json
  exit 1
fi
grep -q '"dryRun": true' /tmp/clean-dry.json
grep -q '"schemaVersion": "1"' /tmp/clean-dry.json
grep -q '/work/dist/e2e/ceph-pass.json' /tmp/clean-dry.json
grep -q '"kept": 0' /tmp/clean-dry.json
grep -q '"errors": 0' /tmp/clean-dry.json
[ -f /work/dist/e2e/ceph-pass.json ]
[ -f /root/.config/snc/scenarios/catalog.yaml ]

if ! snc clean --yes --json > /tmp/clean.json; then
  echo "clean --yes exited non-zero:"
  cat /tmp/clean.json
  exit 1
fi
grep -q '"dryRun": false' /tmp/clean.json
grep -q '"kept": 0' /tmp/clean.json
grep -q '"errors": 0' /tmp/clean.json
[ ! -e /work/dist/e2e/ceph-pass.json ]
[ ! -e /work/dist/e2e/ceph-fail.json ]
[ ! -e /root/.config/snc/scenarios ]
[ ! -e "$LEDGER" ]
[ -x /usr/local/bin/stress-ng ]
[ -x /usr/local/bin/snc ]
# Second clean is a no-op.
snc clean --yes > /tmp/clean2.log
grep -q 'nothing to clean' /tmp/clean2.log

echo "e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified, clean verified"
