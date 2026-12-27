English | [简体中文](test-report.zh-CN.md)

# QA Verification Record (G4)

| Item | Content |
|---|---|
| Version | v0.5.1 (plugin-reported findings via `plugin.Data.Findings` for external single-node plugins; ten new plugins in `plugins-v0.1.4`: `amd-cpu`, `amd-memory`, `amd-numa`, `amd-iommu`, `sysdisk`, `datadisk`, `host-baseline`, `dmi`, `nic-link`, `ipmi`; new `amd-epyc` scenario in `v1.1.0`; includes v0.5.0 runner-orchestrated pairwise checks + `iperf2`, v0.4.0 tool manifest, v0.3.0 external plugin repository, v0.2.0 `snc clean`; commits see GitHub `taylor840326/server-node-checker`) |
| Verification date | 2026-12-27 |
| Verdict | **Pass (with unverified items)**: v0.5.1 extends the plugin result protocol with `Data.Findings` so external single-node plugins can report per-rule findings and SKIP verdicts; adds ten plugins (`plugins-v0.1.4`) and the `amd-epyc` scenario (`v1.1.0`). `snc` unit tests with `-race`, `go vet`/`gofmt`, 15-plugin repository race/conformance tests, local container e2e (single + multi-node, example FAIL/PASS) and an `amd-epyc` container run on a non-AMD host (four AMD checks SKIP via real plugin binaries) pass. Real AMD/EPYC hardware, real DMI/PCIe/IPMI/SMART outputs, apt/dnf installation of the new tools and real multi-node iperf2 traffic are not verified, listed below |
| Environment | macOS arm64 (OrbStack), Go 1.27.1, Ubuntu 24.04 container (arm64), stress-ng 0.18.07 (static build from source), scenario repo `taylor840326/server-node-scenarios` @ `aa43c72` / Release `v1.1.0` (example 1.0.2 + amd-epyc 1.0.0), plugin repo `taylor840326/server-node-checker-plugins` @ `c2ce2f4` / Release `plugins-v0.1.4` (15 plugins), main repo `taylor840326/server-node-checker` @ `3254cb4` / Release `v0.5.1`, artifact ledger `~/.local/state/snc/artifacts.json` (inside container) |

## 1. Unit Tests and Coverage

Command: `go test -race -count=1 ./...` (locally `go test ./...`; race run in CI), `go vet ./...` and `gofmt -l` produce no output.

| Package | Result | Coverage | Coverage focus |
|---|---|---|---|
| `pkg/criteria` | PASS | 92.2% | rule parsing/validation, 8 operators, missing policy, merge and source tracing, formatting |
| `pkg/scenario` | PASS | 73.0% | scenario parsing/validation, duration (d unit), lookup order, local/remote repository fetch and errors |
| `pkg/state` | PASS | 100.0% | initialization, overall progress, runID, log trimming, subscribe/cancel, JSON structure |
| `pkg/report` | PASS | 81.2% | exit codes 0/1/2, overall verdict, Build, output path resolution, atomic write, terminal summary |
| `pkg/node` | PASS | 48.2% | nodes.yaml parsing including per-NIC `nics` addresses, SSH override priority, sudo wrapping (password via stdin, passwordless, root), local execution/streaming/stop/copy, output stream draining |
| `pkg/artifacts` (new) | PASS | 81.8% | ledger path (XDG), hashing, record/upsert/delete/concurrency, corrupted ledger, rejecting invalid entries |
| `pkg/deps` | PASS | 48.5% | version comparison, platform detection, `manifest.json` parsing/validation (asset names, sha256, absolute paths in paths), `CollectTools` resolving by plugin source repository and conflict errors, `Probe` paths/versionArgs/versionPattern and `unknown` status, asset URL/checksum, install priority and failure paths (download/fallback unit tests), `deps install` refuses to overwrite when version cannot be parsed |
| `pkg/plugin` | PASS | 67.3% | verdict level ordering/Worst, Base default Analyze/Judge, `Data.Findings` consumed before criteria rules (plugin-reported PASS/WARN/SKIP), registry and duplicate registration panic, protocol v1 encode/decode with `server`/`client` operations and ready events, Provider adaptation, pairwise plan/result types, `BuildFullMeshPlan`, ethtool output parsing, pair findings |
| `pkg/pluginrepo` | PASS | 51.7% | external plugin result findings decode/Analyze (including SKIP), repository registry (default official/add/remove/conflict/duplicate), repo address parsing, catalog validation including `pairwise`, manifest optional fetch/validation/cache/cleanup and rollback, local/HTTP fetch, download and sha256 verification, update/remove, external plugin Describe/Collect event decoding, `LookupTool` by plugin source repository, pairwise host (`PlanPairwise`, parallel-safe server start/stop, client run and event parsing) |
| `pkg/plugin/pluginmain`, `repotest` | no unit tests (covered by plugin repo conformance and e2e) | — | — |
| `pkg/api` | PASS | 73.1% | auth 401/200, routes/methods, rate limiting, security headers, SSE events, health check |
| `pkg/cli` | PASS | 79.7% | subcommands and flags, exit codes, JSON output, dry-run and error messages, `clean` flags/help |
| `pkg/app` | PASS | 48.6% | scenario/node/criteria loading and merging, plan building, check-param validation, `--check-param <check>.enabled` override before filtering, summary and JSON, `clean` planning/safety rules/JSON/scan, `plugins add/update/remove` and `--yes` rules, `deps check` JSON `path` |
| `pkg/runner` | PASS | 59.3% | preflight, external plugins dispatched by node platform and sha256 verification, tool dependencies resolved from provider, failure on missing dependency, concurrent execution and aggregation, fail-fast, cleanup, timeout/cancel, ledger recording, centralized pairwise scheduling (all-node parallel server start, serial node-pair/direction clients, ethtool baseline probe, dynamic timeout/progress, SKIP/FAIL sorting and state pairs) |
| plugin repository tests (separate repo) | PASS | — | `server-node-checker-plugins`: `go test -race -count=1 ./...` passes; 15 plugins. Existing connectivity/cpu/memory/example/iperf2 tests plus new `amd-*`, `sysdisk`, `datadisk`, `host-baseline`, `dmi`, `nic-link`, `ipmi` unit tests using mocked command outputs/sysfs fixtures; 15-plugin Conformance (descriptor, Analyze/Judge determinism/monotonicity); no real hardware |
| `pkg/tui` | not automatically tested | 0% | interactive TUI depends on PTY; see unverified items |
| `pkg/version`, `cmd/snc`, `pkg/web` | no unit tests (`web` assets loaded by API tests; `version` indirectly covered by CLI tests) | — | — |

Note: The lower application/runner coverage mainly comes from SSH remote paths, interactive sudo prompts, and TUI rendering; `snc clean` local planning/scanning/safety rules are covered by unit tests, and remote paths by multi-node container e2e; the remaining `pkg/pluginrepo` branches are mainly GitHub API/token and download failure paths. Coverage data are measurements from `go test -cover` on the v0.5.1 commit (0.3/0.8 pp changes in `pkg/plugin`/`pkg/pluginrepo` are the new `Data.Findings` tests).

## 2. Container e2e (OrbStack, Ubuntu 24.04 arm64)

Build: `tests/e2e/run-local.sh arm64` produces `dist/e2e/snc-linux-arm64`; stress-ng is statically compiled by plugin repo `server-node-checker-plugins/scripts/build-stress-ng.sh 0.18.07`; e2e also uses `tests/e2e/build-plugin-repo.sh` to build `dist/e2e/plugins-repo` from the nested plugin repo source (contains amd64+arm64 binaries for all 15 plugins (fixture builder loops over `cmd/snc-plugin-*` dynamically) and `manifest.json`, and re-pins catalog sha256 based on actual artifacts). `container-run.sh` is self-contained (pure bash `/dev/tcp` HTTP requests, no dependency on container apt/curl/external network); scenario repo and plugin fixture mounted from host. Local runs use `SNC_E2E_USE_LOCAL_SCENARIO=1` so the local scenario checkout (example 1.0.2 with iperf2) is not reset to the remote branch.

### 2.1 Single-node (`tests/e2e/container-run.sh`)

| Scenario | Command key points | Result |
|---|---|---|
| FAIL path (default Example rules, `memory.targetPercent=20`) | `snc check --scenario example --yes --no-tui --duration 1m --check-param memory.targetPercent=20 --check-param memory.workers=2` | exit code **1**; `FAIL memory`, finding `peak_mem_percent = 62.5 (expected >= 90)` (rule semantics: metric must satisfy `>= 90` to pass, so the 20% stress test target is expected to fail); `PASS cpu` |
| PASS path (shortened verdict fixture `tests/e2e/example-short-criteria.yaml`, add `--web`) | same as above + `--criteria ... --web --web-addr 127.0.0.1:8787 --web-user admin --web-password secret` | exit code **0**; `connectivity/cpu/memory` all PASS; Web: `GET /api/v1/status` without auth **401**, with Basic Auth **200**, `GET /` **200** (contains "Server Node Checker"); final state `passed`; clean exit after `SIGINT` |

Record: `/tmp/snc-e2e-v050-local.log` (`e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified, clean verified, plugins verified`, exit 0). v0.5.1 reran this e2e with all 15 plugins (`/tmp/snc-e2e-v051-local.log`, exit 0); v0.5.0 added the iperf2 config validation block (see §2.6); v0.4.0 assertions remain: `snc deps check --scenario example --json` resolves stress-ng from the local plugin repo fixture's `manifest.json` and outputs `"name": "stress-ng"`/`"status": "ok"`; after default `snc clean`, the `manifest.json` cache is deleted. Reports `dist/e2e/example-fail.json`, `dist/e2e/example-pass.json`, `dist/e2e/example-iperf2-error.json` are ledger-tracked and removed by `snc clean`.

### 2.2 Multi-node SSH (`tests/e2e/run-multinode.sh`, added to repo after commit)

Control container `snc` connects via SSH to worker container (root + key; `hostKeyPolicy: accept-new`), `nodes.yaml` lists only the worker; control node is added automatically:

| Check | Result |
|---|---|
| Preflight | control node `local control node; root; binary sha256 verified`; worker `SSH key auth OK; root; snc binary dispatched, sha256 verified; stress-ng 0.18.07 (ok)` |
| cpu | 2 nodes concurrent, PASS (1m each node) |
| memory | 2 nodes concurrent, PASS (1m each; rule fixture same as single-node) |
| Summary | exit code **0**, `nodes 2/2 online`, `compute errors 0`, total duration 2m0s; `multi-node e2e OK: [('6cf0976f1758','online'), ('snc-w1','online')]` (iperf2 is disabled by default in example and was not run; see §2.6) |

Record: `/tmp/snc-e2e-v050-multi.log` (`multi-node e2e OK: [('6cf0976f1758', 'online'), ('snc-w1', 'online')] {'connectivity': 'PASS', 'cpu': 'PASS', 'memory': 'PASS'}`, exit 0). This case verifies SSH passwordless preflight, binary dispatch and sha256 verification, remote stress-ng execution, multi-node aggregation and cleanup. The iperf2 check remains disabled in this fixture.

### 2.3 `snc clean` Cleanup Verification (new in v0.2.0)

Single-node e2e (`tests/e2e/container-run.sh`) adds cleanup assertions after checks complete, all pass (`/tmp/snc-e2e-local-final.log`, result line `e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified, clean verified`):

| Check | Result |
|---|---|
| Ledger registration | `artifacts.json` records `/work/dist/e2e/example-fail.json`, `/work/dist/e2e/example-pass.json`, `scenarios/catalog.yaml`, `scenarios/example/scenario.yaml` |
| `snc clean --dry-run --json` | exit code **0**; `dryRun: true`, `schemaVersion: "1"`, lists reports to delete; `kept: 0`, `errors: 0`; reports and scenario directory still exist (not deleted) |
| `snc clean --yes --json` | exit code **0**; deletes both reports and `/root/.config/snc/scenarios`; ledger file deleted; installed `/usr/local/bin/stress-ng` and `/usr/local/bin/snc` still executable (not mistakenly deleted) |
| Idempotence | second `snc clean --yes` outputs `nothing to clean` |

Multi-node e2e (`tests/e2e/run-multinode.sh` / `tests/e2e/multinode-run.sh`) verifies remote cleanup and end-of-run cleanup:

| Check | Result |
|---|---|
| Normal run end | artifacts pass via `multi-node e2e OK: [('e6c8fe146164', 'online'), ('snc-w1', 'online')] {'connectivity': 'PASS', 'cpu': 'PASS', 'memory': 'PASS'}`; no `/tmp/snc-*` residue on worker, no `remote-dir` entry in ledger |
| `snc clean --remote` | manually create `/tmp/snc-v0.2.0-20260101-000000-abcd` on worker and append corresponding `remote-dir` entry to ledger; run `snc clean --yes --remote --config nodes.yaml --scenarios --json` → exit code **0**, `removed: 5` (4 scenario files + remote directory), `kept: 0`, `errors: 0`; directory deleted on worker, report files kept |

Defect record: on first multi-node e2e run of `snc clean --remote`, remote in-use detection passed the candidate path as an argument to `sh -c`, so the probe process itself (and the SSH wrapper shell) had the path in `/proc/*/cmdline`, causing the directory to always be judged `in use`; fixed by skipping self and ancestor processes along the PPID chain (commit `cdef9c0`), retest passed.

### 2.4 External Plugins (new in v0.3.0)

| Check | Result |
|---|---|
| Plugin repo fixture install | inside single-node e2e, `snc plugins add /work/dist/e2e/plugins-repo --name ci --yes` registers the local repo and downloads five plugins (amd64+arm64 binaries of connectivity/cpu/memory/example/iperf2, sha256 verified against fixture catalog) |
| Plugin execution | example check's connectivity/cpu/memory executed via external plugin binaries (local path on control node, plugin `collect` NDJSON events); e2e assertions identical to built-in (FAIL/PASS paths, reports and exit codes) |
| Source display | `plugins list` shows `SOURCE`/`REPO` columns (`--json` contains `source`, `repo`, `repoUrl`); e2e asserts list shows repository source |
| `plugins remove` does not cascade-delete | after deleting repository registration, downloaded plugin binaries still exist (asserted files retained), `list` no longer lists that repo's plugins |
| `clean` cleans plugins | `snc clean --yes --plugins --json` deletes downloaded plugin directory and ledger `plugin` entries, `kept: 0`, `errors: 0` (default local cleanup category includes plugins) |
| Real official repository | host darwin binary `snc plugins update --yes --json` (XDG dirs pointed to workspace `dist/verify/xdg`, via proxy) downloads 8 plugin files from `plugins-v0.1.0` Release and verifies catalog sha256 (first download 8/8 then interrupt retry: `downloaded: 1, skipped: 7`, all skipped from previous-round verification cache); `snc plugins list` shows 4 plugins, `SOURCE=official`, `REPO=taylor840326/server-node-checker-plugins`; run downloaded `snc-plugin-cpu-linux-arm64 describe` in Ubuntu 24.04 arm64 container outputs `stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout 2s`, and `snc plugins list` in container lists normally |
| Real official repository defect/retry | first host download timed out after 6 files under slow proxy (`httpClient` single request 2min timeout); rerun resumed successfully (existing and sha256-matching skipped), not a code defect (proxy slow for release-assets) |

### 2.5 External Tool Manifest and Dependency Installation (new in v0.4.0)

Verified in ubuntu:24.04 (arm64) container real official plugin repo manifest fetch and tool install (log `/tmp/snc-deps-v040-real.log`):

| Step | Command | Result |
|---|---|---|
| Fetch plugin repository | `snc plugins update --yes` | exit code **0**; cache `$XDG_DATA_HOME/snc/plugins/official/manifest.json`, `releaseTag=tools-stress-ng-0.18.07`, sha256 consistent with old main repo tool manifest (amd64 `29c72424…c5ac`, arm64 `3d9ce93b…5ba2`) |
| Pre-install probe | `snc deps check --scenario example --json` | exit code **1**, `stress-ng` `status: missing` (tool spec from plugin repo manifest) |
| Install | `snc deps install --scenario example --yes` | exit code **0**; action `stress-ng github ok` (downloaded from `server-node-checker-plugins` `tools-stress-ng-0.18.07` Release, sha256 verified, installed to `/usr/local/bin/stress-ng`) |
| Post-install probe | `snc deps check --scenario example --json` | exit code **0**, `stress-ng 0.18.0 → 0.18.07 OK`, `status: ok`, `path: stress-ng`; `stress-ng --version` outputs `stress-ng, version 0.18.07` |

Host (darwin/arm64) additionally verified `snc plugins update --yes` downloads 8 plugins and caches `manifest.json`; `snc plugins list --deps` shows `stress-ng >= 0.18.0`.

### 2.6 iperf2 Pairwise Check and Framework (new in v0.5.0)

| Check | Result |
|---|---|
| Unit coverage | `pkg/plugin` pair plan/ethtool/protocol tests, `pkg/runner` pair scheduling tests (parallel server start, serial pairs, skip/fail sorting, timeout/progress) and plugin repo `plugins/iperf2` tests (server/client, threshold, SKIP/FAIL, ready/busy port) pass with `-race` |
| Single-node config validation | container e2e installs stand-in `/usr/local/bin/iperf` (`iperf version 2.1.8`) and `/usr/local/bin/ethtool` (`ethtool version 6.11`), then runs `snc check --scenario example --yes --no-tui --only-check iperf2 --check-param iperf2.enabled=true --duration 1m`; preflight passes and the check exits **2** with `ERROR iperf2 · iperf2 requires at least 2 nodes; got 1` (no server or traffic started) |
| Default disabled | example scenario 1.0.2 has iperf2 `enabled: false`; single-node FAIL/PASS and multi-node e2e run connectivity/cpu/memory only and pass |
| Not run here | real two-or-more-node iperf2 traffic with explicit reachable `role: control` node, per-NIC `nics` addresses, real `iperf >= 2.1.0`/`ethtool >= 1.0`; see §5 |

### 2.7 Plugin-Reported Findings and `amd-epyc` (new in v0.5.1)

| Check | Result |
|---|---|
| Local full e2e | `SNC_E2E_USE_LOCAL_SCENARIO=1 tests/e2e/run-local.sh arm64` exit **0**; fixture builds all 15 plugins (amd64+arm64); example FAIL/PASS, Web auth/index, clean and plugin checks pass; log `/tmp/snc-e2e-v051-local.log` ends `e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified, clean verified, plugins verified`. The e2e helper now builds `v0.5.1-e2e` so the newly pulled `amd-epyc` scenario (minSncVersion v0.5.1) validates |
| Scenario repository | `snc scenarios pull --repo /work/dist/e2e/scenarios-repo --force` pulls `example` 1.0.2 and `amd-epyc` 1.0.0; `snc scenarios show amd-epyc` lists 5 enabled checks (connectivity, amd-cpu, amd-memory, amd-numa, amd-iommu) with fast 1m / durable 5m |
| Dependency manifest | `snc deps check --scenario amd-epyc --json` exit **0** with only `dmidecode >= 3.0` required for `amd-memory`; against container stand-in `dmidecode 3.3`: `summary.ok=1`, status `ok`, `found 3.3` |
| Non-AMD container run | fixture plugin binaries (15 plugins) installed via `snc plugins add ... --name local --yes`; Ubuntu 24.04 arm64 container has non-AMD CPU. `snc check --scenario amd-epyc --yes --no-tui --duration 1m --output /tmp/amd-epyc.json` exits **0**; log `/tmp/snc-amd-epyc-v051.log`; report `/tmp/amd-epyc.json`: connectivity **PASS**; `amd-cpu`, `amd-memory`, `amd-numa`, `amd-iommu` **SKIP**; summary `checksPassed=1`, `checksSkipped=4`, `checksTotal=5`, `verdict=PASS`; findings `cpu_platform`, `x2apic`, `smt`, `governor`, `dimm_per_socket`, `nps_inference`, `l3_as_numa`, `hca_numa_affinity`, `pcie_numa`, `iommu_state` all SKIP with `non-AMD CPU (unknown)` message (proves real external plugin `Data.Findings` and SKIP aggregation; no AMD check logic exercised) |
| Real AMD hardware | not run; see §5 |

## 3. Schema and Build Artifact Checks

- Status snapshot schema: `docs/architecture/schemas/status.schema.json` (draft 2020-12); snapshot generated by `go run ./tests/schema/gen_status` passes `python3 jsonschema` validation (repeated in CI).
- Static compilation: `CGO_ENABLED=0 GOOS=linux GOARCH=amd64|arm64 go build -trimpath` all succeed; CI runs `readelf -d | grep NEEDED` verification (no dynamic deps), Release additionally verifies no `INTERP`.
- Scenario repository: `snc scenarios list --remote` returns example and amd-epyc; `snc scenarios pull --repo <checkout> --force` fetches `catalog.yaml` + `example/*` + `amd-epyc/*`; `scenarios show amd-epyc` displays 5 enabled checks and criteria path; repository Release `v1.1.0` published.

## 4. CI / Release Verification

| Item | Run | Result |
|---|---|---|
| CI (first push, `1cc93ae`) | run `51768093322` | **success**: gofmt / vet / `go test -race -count=1` / amd64+arm64 static cross-compile (`readelf` no NEEDED) / status schema validation / embedded Web asset check |
| CI (with e2e job, `6a813b2`) | run `51768970032` | **success**: `test & cross-compile` + `e2e shortened check (ubuntu-latest, sudo path)`; e2e runs shortened example check as non-root via `sudo -n` on GitHub-hosted Ubuntu 26.04 amd64 (current runner image) and passes report assertions (connectivity/cpu/memory all PASS, exit code 0) |
| Release `v0.1.0` | run `51768970076` | **success**: assets `snc-linux-amd64` (11,727,032 B, sha256 `0261b1e3f896c55c4019a894791817f3851c9b76d7ee300bdcc75d98ce74b118`), `snc-linux-arm64` (11,075,768 B, sha256 `e8133e1f95d63cf5f4386a0880e7498ac05d2c9cb0043b90ff2a66512c5cc2b5`), `SHA256SUMS`; no dynamic deps (no INTERP/NEEDED) |
| Release `v0.2.0` first build (`62d9583`) | run `51777298508` | **failure**: `TestLocalStartAndStop` flaky `lines = []` (`pkg/node`); fixed in `8a083dc` (see below) |
| CI (`8a083dc`, with clean increment and stream fix) | run `51777507649` | **success**: `test & cross-compile` + `e2e shortened check` |
| Release `v0.2.0` | run `51777511987` | **success**: assets `snc-linux-amd64` (11,858,104 B, sha256 `a85a8d39dc24691cb06285f9e863c40af7271ee6d319f809c4759a8d3e9f894b`), `snc-linux-arm64` (11,141,304 B, sha256 `aa3ca5cbb945197274b6a20e99bbc2f5ef0193142b5f828cc81de0c9f28711c7`), `SHA256SUMS` |
| CI (`cdef9c0`, remote in-use detection fix) | run `51795963867` | **success**: `test & cross-compile` + `e2e shortened check` |
| Release `v0.2.1` | run `51795967469` | **success**: assets `snc-linux-amd64` (11,858,104 B, sha256 `b240191165f1b6a75e29f9599e74a0da97320c85f7e9e337f697724728fcb251`), `snc-linux-arm64` (11,141,304 B, sha256 `6edd556f42f998c50da6a7f485dc963174f51a4ad0fbbc4f6d2afbbab0d47abc`), `SHA256SUMS` |
| CI (`b9b61d0`, v0.3.0 plugin split) | run `51805915101` | **success**: `test & cross-compile` + `e2e shortened check` (e2e clones public plugin repo to build fixture then runs) |
| Release `v0.3.0` | run `51805919952` | **success** (46s): assets `SHA256SUMS` (164 B, sha256 `c28079de8bff7cbe84ba0226a29a867ab2ddf9472168596db3b2cf40c813c53e`), `snc-linux-amd64` (11,935,928 B, sha256 `5323c853733da100c12928edb77ca22086bbd672654330831531830722240484`), `snc-linux-arm64` (11,272,376 B, sha256 `6c61fcaa3ee7e6789c35908a13f3522328703f24c0903c1514ef010cae26e030`); static no dynamic deps |
| Plugin repo CI (`630e931`/`cb12b27`/`020b86b`) | runs `51805934161`, `51806346195` etc. | **success**: gofmt / vet / `go test -race` / four-plugin dual-arch cross-compile |
| Plugin Release `plugins-v0.1.0` first | run `51806094542` | **failure**: in `Pin catalog checksums on main` stage `git pull --rebase` reports `You have unstaged changes` (`go mod edit -replace` modified go.mod, not restored); fix workflow (restore go.mod/go.sum, idempotent release upload, commit `cb12b27`) and rebuild tag |
| Plugin Release `plugins-v0.1.0` | run `51806365452` | **success**: assets `SHA256SUMS` 776 B, `snc-plugin-{connectivity,example}-linux-{amd64,arm64}` (3,391,672 / 3,276,984 B), `cpu/memory-linux-{amd64,arm64}` (3,477,688 / 3,342,520 B); catalog backfilled with sha256 (commit `392646f`) |
| Tools Release `tools-stress-ng-0.18.07` | run `51768438301` | **success**: `stress-ng-linux-amd64` (12,444,064 B), `stress-ng-linux-arm64` (6,253,864 B), `SHA256SUMS` published; sha256 backfilled into `tools/manifest.json` (amd64 `29c72424…c5ac`, arm64 `3d9ce93b…5ba2`) |
| CI (`f16b81c`, v0.4.0 tool manifest migration) | run `51812840513` | first run **failure**: when e2e downloads stress-ng, plugin repo `tools-stress-ng-0.18.07` Release not yet published (parallel with plugin tools workflow) returning 404; rerun after tool Release published **success** (`test & cross-compile` + `e2e shortened check` all green) |
| Release `v0.4.0` | run `51813660780` | **success**: assets `SHA256SUMS` (164 B, sha256 `aeb8a5988380c3efc12067fe38ca9a836782c0e93ccc5286af58c03aeb029b70`), `snc-linux-amd64` (11,960,504 B, sha256 `207b3800391d8e8b532ac979900df7195b5e851ce75a2c6d9ed6860b289a506e`), `snc-linux-arm64` (11,272,376 B, sha256 `c9c35fecc87c550960ca3d2a7842150e414a8e92a81ed20a3bd4aa2f62e0ccf8`); static no dynamic deps |
| Plugin repo CI (`6e43e5d`/`231340c`) | runs `51812521931`, `51813271472` | **success**: gofmt / vet / `go test -race` / cross-compile / catalog+manifest validation |
| Plugin repo Tools Release `tools-stress-ng-0.18.07` first | run `51812529073` | **failure**: `scripts/build-stress-ng.sh` installs by relative path `dist/...` after `cd`, output lands in temp build dir, Smoke test cannot find binary; fix (commit `231340c` converts output path to absolute) |
| Plugin repo Tools Release `tools-stress-ng-0.18.07` | run `51813278731` | **success**: assets `SHA256SUMS` (176 B), `stress-ng-linux-amd64` (12,444,064 B), `stress-ng-linux-arm64` (6,253,864 B), sizes and sha256 both consistent with old main repo Release; manifest already pre-pinned, no further commit needed |
| CI (`53fdac2`, v0.5.0) | run `51971847751` | **success**: `test & cross-compile` + `e2e shortened check` (e2e clones plugin repo main with iperf2 fixture and scenario repo main `v1.0.1` example 1.0.2) |
| Release `v0.5.0` | run `51971852431` | **success**: assets `SHA256SUMS` (164 B, sha256 `2eb4e9a842748c68b6d884c52d230181a0a1698fc7637bcac3af8b757a2d40e7`), `snc-linux-amd64` (12,136,632 B, sha256 `b5f9a2584a15252249ef3157130d7227e6da339486e7699dab7c8b134284d9a1`), `snc-linux-arm64` (11,468,984 B, sha256 `d9ee2ce2c5a2b6c46c21bdc9fc7265ecdf602df65047f6a669b12b210b85133d`); static no dynamic deps |
| Plugin repo CI (`a953659`) | run `51971795257` | first push run raced with the main repo push (checkout of main SDK before the v0.5.0 Pairwise APIs landed); after main push, the rerun failed on a test-only data race in `TestServeReadyAndBusyPort` (`ready` bool read/written across goroutines under `-race`; iperf2.go unaffected) |
| Plugin repo CI (`0237239`, test race fix with `atomic.Bool`) | run `51972116516` | **success**: gofmt / vet / `go test -race -count=1` / five-plugin dual-arch cross-compile / catalog+manifest validation |
| Plugin Release `plugins-v0.1.3` | run `51971859091` | **success**: `SHA256SUMS` 968 B; iperf2 assets `snc-plugin-iperf2-linux-amd64` (3,584,184 B, sha256 `7856b2cb7e868f8c18296e582f9990cf553bbe133c62817b44b8836bd11405df`), `snc-plugin-iperf2-linux-arm64` (3,473,592 B, sha256 `d51051d959fbf2f308e13a1fa20b71e668256f82666beb595625c6a0b729551d`); catalog pinned in commit `02e0fbf` (releaseTag `plugins-v0.1.3`) |
| Scenario Release `v1.0.1` | run `51971774895` | **success**: publishes scenario `v1.0.1` with example `1.0.2` (iperf2 check disabled by default, fast 1m / durable 5m) and bilingual changelog |
| CI (`23b0649`, v0.5.1-dev) | run `52120578243` | **success**: test & cross-compile + e2e shortened check (before plugin repo release; new catalog/plugins not yet published) |
| CI (`3254cb4`, v0.5.1) | run `52121167421` | **success**: test & cross-compile + e2e shortened check; e2e builds all 15 plugin binaries from the pinned `plugins-v0.1.4` catalog and clones scenario repo main with `amd-epyc` 1.0.0 |
| Release `v0.5.1` | run `52120384465` | **success**: assets `SHA256SUMS` (164 B, sha256 `2becacac69926fec6a8539ab7445de81839c878e3964da7134c73a4002302dd2`), `snc-linux-amd64` (12,132,536 B, sha256 `68078979fb631e3a29ebe5b3ca830f8339be1bb09cbd28f0bdb1d489892b9822`), `snc-linux-arm64` (11,468,984 B, sha256 `9a78a669bfb2c77cd51ed927f1472f748c3b7a928730f311bce9c3861387d3cf`); static no dynamic deps |
| Plugin repo CI (`f126b77`) | run `52120823041` | **success**: gofmt / vet / `go test -race -count=1` / 15-plugin dual-arch cross-compile / catalog+manifest validation / new release-notes check |
| Plugin Release `plugins-v0.1.4` | run `52120933477` | **success**: 30 plugin binaries + `SHA256SUMS` (2922 B, sha256 `92efa6eea356a2776387d753c31996bb6ab26c3b1f5cc03fcf7bf543c55a9641`); catalog pinned in commit `c2ce2f4` (releaseTag `plugins-v0.1.4`, minSncVersion `v0.5.1`) |
| Scenario Release `v1.1.0` | run `52121125726` | **success**: publishes `v1.1.0` with `amd-epyc` 1.0.0 (fast 1m / durable 5m; example 1.0.2 unchanged) and bilingual changelog |

Release artifact review:

- Obtained asset metadata from `v0.4.0` Release (sizes and sha256 digests recorded faithfully); plugin `plugins-v0.1.0` Release asset sizes align with catalog sha256; real official plugin repository `snc plugins update --yes` on host verifies SHA-256 and downloads 8 binaries and manifest (see §2.4, §2.5).
- Historical v0.1.0 review: after downloading from `v0.1.0` Release, run in `linux/arm64` and `linux/amd64` containers respectively: `snc version --json` outputs `commit 6a813b2d`, `platform linux/arm64|amd64`; `snc plugins list` lists `connectivity 1.0.0`, `cpu 1.0.0`, `memory 1.0.0`.
- Defect found and fixed by CI: `Local.Start` in `pkg/node/local.go` and `SSH.Start` in `pkg/node/ssh.go` use `StdoutPipe`/`StderrPipe` to read output, while `cmd.Wait()`/`sess.Wait()` run concurrently and close pipe read ends after process exit, so fast-exiting commands may lose lines (`TestLocalStartAndStop` flaky `lines = []`). Final fix (`8a083dc`) changed to `lineCollector` writing to `Stdout`/`Stderr`, with `Wait` draining writers before closing and publishing results; SSH's `__SNC_PID__` interceptor installed before `Start` to avoid first-line race. Verification: `go test -race -count=30 ./pkg/node/ -run TestLocalStartAndStop`, `go test -race ./pkg/node/` pass, subsequent CI all green.

> Note: For v0.5.1 the last green main CI before the release was `3254cb4` / run `52121167421` (plus the e2e script version fix commit that follows); plugin repo CI `f126b77` / run `52120823041`; scenario repo has no CI beyond the Release workflow. Release `v0.5.1` is built from `e6189f0` (tagged `v0.5.1`, with `Version=v0.5.1` injected by the release workflow); the current main branch adds only version/e2e-script/QA documentation commits after that tag.

## 5. Unverified / Known Limitations

1. **Real physical machines and full 24h duration not run**: CPU/memory checks only used 1m shortened duration to verify command paths and verdict logic; fast 1h / durable 24h are configured default durations, no 24h continuous run performed.
2. **amd64 runtime not locally e2e'd**: this machine is arm64; amd64 static cross-compile passes, container e2e only runs on arm64 (CI can cover amd64 build).
3. **Interactive sudo password not end-to-end verified**: `promptSudo` needs a real TTY; `TrySudoPassword`/`wrapSudo` have unit tests (password via stdin, not in argv, not on disk), but `--sudo` interactive prompt has not been exercised in automation environment; container cases run as root.
4. **TUI interaction not automated**: bubbletea render/keypress/terminal release not PTY-automated; non-TTY path (`--no-tui` plain text) covered by e2e.
5. **Dependency install apt/dnf fallback and RHEL/CentOS not verified in e2e**: e2e pre-installs stress-ng; `deps check/install` GitHub asset path covered by unit tests and manual verification after tool asset release (see section 6), apt/dnf fallback only has unit-level probe tests.
6. **SSH node disconnection/certificate fingerprint mismatch/remote command failure** mostly covered by unit tests; no multi-node fault-injection e2e.
7. **Web remote exposure security**: Basic Auth over plaintext HTTP, default listens only on `127.0.0.1`; remote use requires TLS reverse proxy.
8. **`pkg/app`, `pkg/runner`, `pkg/node`, `pkg/deps` coverage low** (28–48%): uncovered branches concentrated in interactive prompts, SSH round-trip details, and error branches; `snc clean --remote` match/validate/delete paths covered by multi-node e2e.
9. **`snc clean --tools` deleting root-owned tools (requires sudo) not covered in container e2e**: local `TestCleanToolsLocal`, `TestCleanToolsKeepRules`, and `TestPlanRemoteToolRules` cover path/hash/pre-existence rules; e2e verified `clean` does not mistakenly delete `/usr/local/bin/stress-ng` and `snc`.
10. **`snc clean` content-scan paths for v0.1.0 old artifacts** (current dir `snc-*.json`, default scenario dir, strictly named temp dir residue) covered by unit tests (`TestCleanReportsScan`, `TestCleanScenariosScanAndPrune`, `TestCleanTempScan`, `TestCleanTempRunDirGuards`); old-artifact without ledger not constructed in container e2e.
11. **External plugin real Release end-to-end node execution**: container e2e uses plugin fixture built from local source (same build params as Release, but binary produced by local Go 1.27.1); downloaded real `plugins-v0.1.0` linux/arm64 plugin binaries verified `describe` and `plugins list` in container, no full `check` run in container (Release binary e2e equivalent path covered by local fixture e2e); private plugin repository and `GITHUB_TOKEN` auth not tested (unit tests cover token passing/failure paths).
12. **Plugin repo removal does not cascade-delete files**: e2e verified binaries still exist after `plugins remove`, deleted by `snc clean --plugins`; cross-repo same-name plugin conflict covered by `pkg/pluginrepo` unit tests, no conflict repo constructed in container e2e.
13. **Real multi-node iperf2 traffic not run**: the pairwise check was verified by unit tests with fake iperf/ethtool output, runner pair tests and the single-node container config error path; no e2e run with ≥2 nodes, explicit reachable `role: control` node, per-NIC `nics` addresses and real `iperf >= 2.1.0`/`ethtool >= 1.0` was performed (real NIC throughput, `-R`, `-P 32`, ethtool Speed baseline and 90% verdict remain to be validated on physical/VM hosts).
14. **iperf2 apt/dnf installation and multi-NIC** not end-to-end verified: manifest declares iperf/ethtool with apt/dnf; container e2e uses stand-in binaries only for config validation. Multi-NIC full-mesh, N>2 serial duration and long runs are covered by unit plan tests, not by a live traffic run.
15. **Web/TUI iperf2 views**: rendered with fixture state and inspected in the browser/TUI design mockups (`design/demo/iperf2/`, simulated data); no automated PTY/browser interaction test.
16. **v0.5.1 new plugins tested with mocks only**: all ten new plugins were verified by unit tests feeding synthetic command outputs/sysfs fixtures plus 15-plugin conformance; no real AMD EPYC host, real `dmidecode` memory layout, real PCIe `_PXM`/SRAT NUMA topology, real `ipmitool` BMC/SDR/SEL/FRU, real SMART health or real NIC link/speed/MTU data was exercised. In particular `amd-cpu`/`amd-memory`/`amd-numa` PASS/WARN rules and PCIe anomaly classification are mock-tested only.
17. **`amd-epyc` container run covers only non-AMD SKIP**: the run on an Apple-silicon Ubuntu 24.04 container showed the four AMD plugins SKIP via `Data.Findings`; real AMD PASS/WARN/FAIL findings and `amd-numa` PCIe output were not executed on AMD hardware. The container's `dmidecode` was a stand-in version probe script.
18. **New tool installation not verified**: manifest declares `dmidecode >= 3.0`, `smartmontools >= 7.0`, `ethtool >= 5.0`, `ipmitool >= 1.8.18` (all apt/dnf, no GitHub asset); no e2e apt/dnf install or `snc deps install --scenario amd-epyc` was run. Container used stand-in `dmidecode 3.3`; no IPMI device exists in the container.
19. **Six standalone plugins not in any scenario**: `sysdisk`, `datadisk`, `host-baseline`, `dmi`, `nic-link`, `ipmi` passed unit/conformance tests only and are not wired into `amd-epyc` or `example`; their CLI invocation on real Linux hosts is unverified.
20. **Out of scope by confirmation**: no manual BIOS checklist, no `amd-rdma`/Mellanox/NCCL checks, no fio/elbencho performance tests, no TUI/Web code changes; TUI/Web still show plugin-reported findings through existing rendering (findings list; `evidenceShort` metrics only in TUI) and were not changed in v0.5.1.

## 6. Post-Release Supplementary Verification (Tool Assets and Dependency Installation)

After v0.4.0 the tool pinning manifest comes from plugin repo `manifest.json` (old main repo `tools/manifest.json` deleted); verified plugin repo Release asset install path in `ubuntu:24.04` (arm64) container (log `/tmp/snc-deps-v040-real.log`, see §2.5). At v0.3.0 the similar verification log using main repo manifest was `/tmp/snc-deps-e2e.log`:

| Step | Command | Result |
|---|---|---|
| Pre-install probe | `snc deps check --scenario example` | exit code **1**, `summary: 0 ok · 1 missing · 0 outdated · 0 errors` (`stress-ng` missing) |
| Install | `snc deps install --scenario example --yes` | exit code **0**; action `stress-ng github ok — install -m 0755 <downloaded:stress-ng> /usr/local/bin/stress-ng`; download via HTTPS proxy, sha256 matches manifest then installed |
| Post-install probe | `snc deps check --scenario example` | exit code **0**, `stress-ng 0.18.0 → 0.18.07 OK`; `stress-ng --version` outputs `stress-ng, version 0.18.07 (gcc 13.3.0, aarch64 Linux ...)`; `--json` outputs schemaVersion 1 deps structure |

For v0.5.0, no new tool Release was required: `iperf`/`ethtool` are apt/dnf-only manifest entries (`iperf >= 2.1.0`, `ethtool >= 1.0`) and the container e2e exercises only their probe with stand-in binaries (see §2.6). For v0.5.1, `dmidecode`, `smartmontools` and `ipmitool` are also apt/dnf-only manifest entries with no GitHub tool asset; the container `amd-epyc` run probed a stand-in `dmidecode 3.3` only (see §2.7) and real apt/dnf installation remains unverified. The v0.4.0 verification also covers: `snc scenarios pull --force` fetching from public scenario repo, `deps` downloading static assets from GitHub Release and verifying sha256 in manifest, installing to `/usr/local/bin`, re-probing; proxy passed via `HTTPS_PROXY`/`HTTP_PROXY`.
