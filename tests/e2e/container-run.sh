#!/usr/bin/env bash
# Executed inside an Ubuntu 24.04 container by tests/e2e/run-local.sh.
# Expects the repository mounted at /work and architecture binaries under
# dist/e2e/{snc,stress-ng}-linux-<arch>.
set -euo pipefail
ARCH="${1:-arm64}"

# Self-contained: no apt/network access is required (the scenario repo and the
# plugin repository fixture are mounted from the host).
cat > /tmp/http_get.sh <<'SH'
# http_get URL [AUTH_B64] [OUTFILE] -> prints HTTP status code
http_get() {
  local url="$1" auth="${2:-}" out="${3:-/dev/null}"
  local rest="${url#http://}"
  local host="${rest%%/*}" path="/${rest#*/}"
  local hostname="${host%%:*}" port="${host##*:}"
  exec 3<>"/dev/tcp/${hostname}/${port}" || { echo 000; return 0; }
  {
    printf 'GET %s HTTP/1.0\r\nHost: %s\r\n' "$path" "$hostname"
    [ -n "$auth" ] && printf 'Authorization: Basic %s\r\n' "$auth"
    printf 'Connection: close\r\n\r\n'
  } >&3
  local first="" code=""
  IFS= read -r first <&3 || true
  code=$(printf '%s' "$first" | tr -d '\r' | awk '{print $2}')
  while IFS= read -r line <&3; do
    line=$(printf '%s' "$line" | tr -d '\r')
    [ -z "$line" ] && break
  done
  cat <&3 > "$out"
  exec 3<&-
  printf '%s\n' "${code:-000}"
}
SH
. /tmp/http_get.sh
AUTH_B64=$(printf 'admin:secret' | base64)
install -m 0755 "dist/e2e/stress-ng-linux-$ARCH" /usr/local/bin/stress-ng
install -m 0755 "dist/e2e/snc-linux-$ARCH" /usr/local/bin/snc
# The scenario repo is cloned on the host and mounted at /work/dist/e2e/scenarios-repo,
# so the e2e does not depend on GitHub raw access from the container.
snc scenarios pull --repo /work/dist/e2e/scenarios-repo --force >/dev/null
snc plugins add /work/dist/e2e/plugins-repo --name local --yes >/dev/null

echo "==> deps check resolves tool manifest from the plugin repository"
snc deps check --scenario example --json > /tmp/deps-check.json
grep -q '"name": "stress-ng"' /tmp/deps-check.json
grep -q '"status": "ok"' /tmp/deps-check.json

echo "==> iperf2 config validation (single node must fail before traffic)"
# Install minimal stand-ins so the dependency preflight passes and the
# pairwise plan validation (the path under test) is reached. No traffic runs:
# with fewer than 2 nodes the plan is rejected before any iperf server starts.
cat > /usr/local/bin/iperf <<'SH'
#!/bin/sh
echo "iperf version 2.1.8"
SH
cat > /usr/local/bin/ethtool <<'SH'
#!/bin/sh
echo "ethtool version 6.11"
SH
chmod 0755 /usr/local/bin/iperf /usr/local/bin/ethtool
set +e
snc check --scenario example --yes --no-tui --only-check iperf2 \
  --check-param iperf2.enabled=true --duration 1m --report-format json \
  --output /work/dist/e2e/example-iperf2-error.json > /tmp/iperf2-error.log 2>&1
IPERF_EXIT=$?
set -e
if [ "$IPERF_EXIT" -ne 2 ]; then
  echo "expected exit 2 for iperf2 on a single node (no explicit control node / NIC addresses), got $IPERF_EXIT"
  cat /tmp/iperf2-error.log
  exit 1
fi
grep -q 'iperf2 requires at least 2 nodes' /tmp/iperf2-error.log
grep -q 'iperf 2.1.8 (ok)' /tmp/iperf2-error.log

echo "==> FAIL path (memory target 20% violates default >=80% rule)"
set +e
snc check --scenario example --yes --no-tui --duration 1m \
  --check-param memory.targetPercent=20 --check-param memory.workers=2 --report-format json \
  --output /work/dist/e2e/example-fail.json > /tmp/fail.log 2>&1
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
snc check --scenario example --yes --no-tui --duration 1m \
  --check-param memory.targetPercent=20 --check-param memory.workers=2 \
  --criteria /work/tests/e2e/example-short-criteria.yaml --report-format json \
  --web --web-addr 127.0.0.1:8787 --web-user admin --web-password secret \
  --output /work/dist/e2e/example-pass.json > /tmp/pass.log 2>&1 &
PID=$!

READY=0
for _ in $(seq 1 40); do
  if [ "$(http_get http://127.0.0.1:8787/api/v1/healthz)" = 200 ]; then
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

CODE401=$(http_get http://127.0.0.1:8787/api/v1/status)
CODE200=$(http_get http://127.0.0.1:8787/api/v1/status "$AUTH_B64" /tmp/status.json)
INDEX=$(http_get http://127.0.0.1:8787/ "$AUTH_B64" /tmp/index.html)
echo "web: status-no-auth=$CODE401 status-auth=$CODE200 index=$INDEX"
[ "$CODE401" = 401 ] && [ "$CODE200" = 200 ] && [ "$INDEX" = 200 ]
grep -q 'Server Node Checker' /tmp/index.html
grep -q '"schemaVersion":"1"' /tmp/status.json

STATE=""
for _ in $(seq 1 200); do
  http_get http://127.0.0.1:8787/api/v1/status "$AUTH_B64" /tmp/status.json >/dev/null
  STATE=$(grep -o '"state": *"[a-z]*"' /tmp/status.json | head -1 | sed 's/.*"\([a-z]*\)"$/\1/')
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
grep -q '/work/dist/e2e/example-fail.json' "$LEDGER"
grep -q '/work/dist/e2e/example-pass.json' "$LEDGER"
grep -q '/work/dist/e2e/example-iperf2-error.json' "$LEDGER"
grep -q 'scenarios/catalog.yaml' "$LEDGER"
grep -q 'scenarios/example/scenario.yaml' "$LEDGER"
grep -q '"type": "plugin"' "$LEDGER"

if ! snc clean --dry-run --json > /tmp/clean-dry.json; then
  echo "clean --dry-run exited non-zero:"
  cat /tmp/clean-dry.json
  exit 1
fi
grep -q '"dryRun": true' /tmp/clean-dry.json
grep -q '"schemaVersion": "1"' /tmp/clean-dry.json
grep -q '/work/dist/e2e/example-pass.json' /tmp/clean-dry.json
grep -q '"kept": 0' /tmp/clean-dry.json
grep -q '"errors": 0' /tmp/clean-dry.json
[ -f /work/dist/e2e/example-pass.json ]
[ -f /root/.config/snc/scenarios/catalog.yaml ]

if ! snc clean --yes --json > /tmp/clean.json; then
  echo "clean --yes exited non-zero:"
  cat /tmp/clean.json
  exit 1
fi
grep -q '"dryRun": false' /tmp/clean.json
grep -q '"kept": 0' /tmp/clean.json
grep -q '"errors": 0' /tmp/clean.json
[ ! -e /work/dist/e2e/example-pass.json ]
[ ! -e /work/dist/e2e/example-fail.json ]
[ ! -e /work/dist/e2e/example-iperf2-error.json ]
[ ! -e /root/.config/snc/scenarios ]
[ ! -e /root/.local/share/snc/plugins/local/catalog.yaml ]
[ ! -e /root/.local/share/snc/plugins/local/manifest.json ]
[ ! -e /root/.local/share/snc/plugins/local/stress-ng-cpu ]
[ ! -e "$LEDGER" ]
[ -x /usr/local/bin/stress-ng ]
[ -x /usr/local/bin/snc ]
# Second clean is a no-op.
snc clean --yes > /tmp/clean2.log
grep -q 'nothing to clean' /tmp/clean2.log

echo "==> plugin commands (list shows repo, remove keeps binaries, clean removes plugins)"
# clean removed binaries but keeps repo registration; unregister before re-adding
snc plugins remove local >/dev/null
snc plugins add /work/dist/e2e/plugins-repo --name local --yes >/dev/null
snc plugins list --json > /tmp/plugins.json
grep -q '"name": "stress-ng-cpu"' /tmp/plugins.json
grep -q '"source": "local"' /tmp/plugins.json
snc plugins remove local >/dev/null
[ -f /root/.local/share/snc/plugins/local/stress-ng-cpu/2.0.0/linux/$ARCH/snc-plugin-stress-ng-cpu-linux-$ARCH ]
if snc plugins list --json | grep -q '"name": "stress-ng-cpu"'; then
  echo "plugins list still shows stress-ng-cpu after remove"
  exit 1
fi
snc clean --yes --plugins --json > /tmp/clean-plugins.json
grep -q '"errors": 0' /tmp/clean-plugins.json
[ ! -e /root/.local/share/snc/plugins/local ]

echo "e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified, clean verified, plugins verified"
