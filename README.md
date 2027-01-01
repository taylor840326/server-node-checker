English | [简体中文](README.zh-CN.md)

# Server Node Checker (snc)

<img src="design/icon/snc-icon-128.png" width="100" align="right" alt="snc icon">

**A hardware environment check framework for pre-deployment server validation**: a single static Go binary that turns "collect data → judge against scenario criteria → produce a PASS/FAIL verdict" into an extensible plugin system. Plugin implementations live in a separate repository (`server-node-checker-plugins`) and run locally on each node as precompiled binaries (connectivity / CPU / memory / example / iperf2 network plugins, plus the v0.5.1 AMD-EPYC and standalone storage/hardware/BMC plugins). The tool also provides multi-node SSH orchestration, a terminal TUI, a status API, and a read-only web console.

- GitHub repository: <https://github.com/taylor840326/server-node-checker>
- Scenario repository (public): <https://github.com/taylor840326/server-node-scenarios>
- Plugin repository (public): <https://github.com/taylor840326/server-node-checker-plugins> (`connectivity`, `stress-ng-cpu` (check `cpu`), `stress-ng-mem` (check `memory`), `example`, `iperf2`, plus v0.5.1 `amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu`, `sysdisk`/`datadisk`, `host-baseline`, `dmi`, `nic-link`, `ipmi` sources + `plugins-v*` Release plugin binaries)
- Scenario repository (public): <https://github.com/taylor840326/server-node-scenarios> (`example` 1.0.3 and v0.5.1 `amd-epyc` 1.0.0)
- Module path: `github.com/taylor840326/server-node-checker`, license Apache-2.0 ([LICENSE](LICENSE))
- Current status: **G0–G5 complete, v0.7.0 released** ([Release v0.7.0](https://github.com/taylor840326/server-node-checker/releases/tag/v0.7.0)): v0.7.0 moves iperf2 NIC addresses out of `nodes.yaml` into the scenario check option `options.nics.<node>.<nic>: <address>` (nested map, strictly validated; legacy `options.nic` and list/string forms rejected; `nodes.yaml` `nics` rejected with a migration hint), keeps TUI/Web pages unchanged (node NIC rows hidden, Markdown shows `-`), accepts JSON objects/arrays in `--check-param`, and ships `iperf2` 2.0.0 with plugin release `plugins-v0.1.10` and scenario release `v1.2.0` (`example` 1.0.3). Plugin release `plugins-v0.1.11` renames the `cpu` and `memory` plugins to `stress-ng-cpu` and `stress-ng-mem` (both 2.0.0; check IDs remain `cpu` and `memory`), with scenario release `v1.3.0` (`example` 1.0.4) updating the plugin references. v0.6.2 adds cross-node consistency rules (`Data.Consistency`, protocol extension only, no TUI/Web changes): a plugin can declare metric(s) that must agree across nodes, and only the outlier node(s) receive WARN findings (majority value used; tie/all-different => all nodes WARN; single-node runs yield a SKIP consistency finding). Companion plugin release `plugins-v0.1.9` ships `datadisk` 1.1.0 with regex/glob device patterns and cross-node data-disk count consistency. v0.6.1 added release update checks and self-upgrade (`snc version --check` / `snc version --upgrade`, one-line automatic notices, 24-hour check cache, Linux amd64/arm64), and each plugin now ships English/Chinese READMEs plus a bilingual Agent Skill (`skills/<name>/SKILL.md`). v0.6.0 made Markdown the default report format (`--report-format markdown|json`), printed per-check FAIL/ERROR reasons to stderr (replayed after TUI exit), and extended `iperf2` with bond/VLAN/veth NIC names, per-NIC `baselineMbps` overrides and `pairMode` (`same-device` default, `cross-device` for different-NIC/different-subnet pairs); plugin release `plugins-v0.1.5`. v0.5.1 extends the plugin result protocol with `Data.Findings` (external plugins can report their own findings and SKIP verdicts; no TUI/Web changes) and is accompanied by plugin release `plugins-v0.1.4` (10 new AMD-EPYC, storage, host, DMI, NIC-link and IPMI plugins) and scenario release `v1.1.0` (`amd-epyc` 1.0.0). History: v0.1.0 delivered the framework + CPU/memory checks + the Example scenario; v0.2.0 added the `snc clean` cleanup command; v0.2.1 fixed remote cleanup in-use detection and the command output stream race; v0.3.0 split plugins into an independent repository and added the external plugin protocol v1, `snc plugins add/update/remove/list`, and plugin repository management; v0.4.0 moved the external tool manifest `manifest.json` and the `tools-stress-ng-*` Release into the plugin repository, with `snc deps` resolving tool specs from plugin repositories and expanded path/version probe fields; v0.5.0 adds the Ethernet `iperf2` full-mesh throughput check (all node pairs, control node included, forward + `-R`, `ethtool` negotiated-speed baseline, 90% threshold, multi-NIC, runner-scheduled serial pairs) in a new `iperf2` plugin with `iperf >= 2.1.0`/`ethtool` dependencies, configurable NIC addresses in `nodes.yaml`, Web/TUI pair result tables, and the `example` scenario 1.0.2 with `iperf2` disabled by default (system disk/data disk/RDMA checks remain planned for v2)
  - v0.6.0: `snc check` reports default to Markdown (`.md`) and support `--report-format markdown|json`; per-check FAIL/ERROR reasons are printed to stderr (and replayed after TUI exit); the `iperf2` plugin accepts bond/VLAN/veth-style NIC names (`bond0`, `eth0.3100`, `eth0@if7`), supports per-NIC `baselineMbps` overrides, and adds `pairMode` (`same-device` default, or `cross-device` for different-NIC/different-subnet pairs).
- Plugin documentation: every plugin in `server-node-checker-plugins` has `docs/<name>/README.md` (English) and `docs/<name>/README.zh-CN.md` covering purpose, checks/verdicts, dependencies, options and usage examples, plus a bilingual Agent Skill at `skills/<name>/SKILL.md`.

## Why use it

- **Scenario-driven**: the same set of plugins is judged against the criteria of different scenarios (such as Example); scenarios and default judgement rules live in the separate public repository `server-node-scenarios`, so they can be updated without a new release.
- **One command across multiple nodes**: the control node uses pure-Go SSH (no system `ssh` dependency) to distribute its own binary and execute checks on each node; the control node itself participates in the checks.
- **Plugins are checks**: a plugin is a hardware check item (CPU, memory, system disk, data disk, Ethernet, RDMA, ...) with the minimal contract `Collect → Analyze → Judge`; it supports a generic metrics rule engine while allowing plugins to customise their own verdicts. Plugin implementations live in an independent repository and are pulled on demand as precompiled binaries from a plugin repository (official or private/custom) and executed locally on the target node.
- **Delivery-engineer friendly**: multi-colour terminal TUI, single-page web console (`--web`, Basic Auth), JSON status API (`/api/v1/status`, SSE `/api/v1/events`), Markdown/JSON reports (Markdown default), and terminal summaries.
- **Single binary, few dependencies**: statically compiled with `CGO_ENABLED=0`; supports Linux amd64/arm64 (Ubuntu 22.04/24.04/26.04, RHEL 8/9/10, CentOS/Rocky).

## Initial scope (v0.1.0, extended in v0.2.x / v0.3.0)

| Capability | Description |
| --- | --- |
| Framework | Plugin protocol v1 (external static binaries + stdio NDJSON), scenario/criteria YAML, rule engine (`== != > >= < <= in not_in between`, missing-value policy, traceable sources), state snapshots and event bus, reports, exit codes `0/1/2` |
| Plugins (separate repository) | `server-node-checker-plugins` provides `connectivity` (SSH key auth/privilege escalation/binary dispatch preflight), `stress-ng-cpu` (check `cpu`: all-core stress-ng stress test, judging compute errors), `stress-ng-mem` (check `memory`: stress-ng fills 80% of total MemTotal with sustained page churn, judging compute errors and OOM), `example`, `iperf2` (v0.5.0: full-mesh TCP throughput between every node pair, all nodes including control, serial order, forward + `-R`, initiator ethtool Speed baseline, pass at >= 90%, multi-NIC), and v0.5.1 `amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu`, `sysdisk`/`datadisk`, `host-baseline`, `dmi`, `nic-link`, `ipmi` (plugin release `plugins-v0.1.4`); `snc plugins add/update/remove/list` manages plugin repositories and sources |
| Ethernet iperf2 (v0.7.0) | Plugin/check `iperf2` 2.0.0: NIC addresses live only in the scenario check option `options.nics.<node>.<nic>: <IP or IP/CIDR>` (node → NIC → address; plain IP defaults to `/24` IPv4, `/64` IPv6); `nodes.yaml` must **not** contain `nics` (rejected with a migration hint). `same-device` (default) tests every NIC configured on all nodes with the same name and subnet; `cross-device` tests configured NICs whose names and subnets differ. The legacy `options.nic` and list/string `options.nics` forms are rejected. All nodes start `iperf -i1 -s` servers, runner runs directed clients serially, `-P 32`, port 5001, per-direction duration = check duration; forward then reverse `-R`; baseline is initiator `ethtool` negotiated speed or optional `baselineMbps` override (scalar or per-NIC map); exactly 90% passes, invalid speed → SKIP with retest note, below 90% → continue all tests then FAIL; timeout auto-extended; Web/TUI/Markdown no longer show node NIC rows (Markdown nodes show `-`); tools `iperf >= 2.1.0` + `ethtool` from the plugin manifest |
| External plugin management (v0.3.0) | The official repository `official` is pre-registered by default; supports adding private/custom repositories (`snc plugins add <owner/repo|URL|local-dir> --yes`), `update` to refresh, `remove` to delete only the registration and catalog (without cascading deletion of downloaded files), and `list` showing `SOURCE/REPO`; downloads require `--yes`; duplicate plugin names across repositories are rejected; binaries are dispatched to and executed locally on each target node after sha256 verification |
| Scenarios | `example` 1.0.4 (`fast` 1h / `durable` 24h, both overridable with `--duration` or in the scenario; v0.5.0 adds `iperf2` **disabled by default**, fast 1m / durable 5m per direction, enable via `--check-param iperf2.enabled=true`); v0.5.1 scenario repo v1.1.0 adds `amd-epyc` 1.0.0 (connectivity + `amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu`, fast 1m / durable 5m) |
| Multi-node | `--config nodes.yaml` specifies nodes; supports direct root execution, passwordless sudo for regular users, and **interactive sudo password** (masked input on TTY, kept in memory only, reusable across all nodes) |
| Dependencies | `snc deps check|install --scenario example [--yes]`; install priority: GitHub precompiled static assets (stress-ng, iperf2 and ethtool preferred; verified by sha256) → apt → dnf (EPEL); supports `HTTPS_PROXY`/`HTTP_PROXY`; tools include `stress-ng >= 0.18.0` (CPU/memory), `iperf >= 2.1.0` + `ethtool >= 1.0` when `iperf2` is enabled; v0.5.1 plugins additionally declare `dmidecode >= 3.0`, `smartmontools >= 7.0`, `ipmitool >= 1.8.18`, from the plugin repository `manifest.json` |
| Presentation | TUI (bubbletea/lipgloss, English multi-colour), `--web` read-only web console, status API, Markdown/JSON reports (Markdown default) + terminal summary |
| Cleanup (v0.2.0, fixed in v0.2.1, plugins included by default since v0.3.0) | `snc clean`: removes reports/logs/pulled scenarios/plugin binaries and caches/local temporary leftovers based on the artifact ledger; `--remote --config nodes.yaml` cleans remote temporary directories; `--tools` removes tool binaries newly installed by `snc`; `--dry-run` previews and `--yes` confirms; modified files require `--force`; system packages and `known_hosts` are never cleaned |
| Reserved | RDMA (`amd-rdma`/Mellanox) remains future work; `sysdisk`/`datadisk` are standalone plugins in catalog `plugins-v0.1.4` (not part of `example`); Ethernet `iperf2` is implemented in v0.5.0 |

## Installation

Download static binaries (Linux) from GitHub Releases:

```bash
curl -LO https://github.com/taylor840326/server-node-checker/releases/download/v0.7.0/snc-linux-amd64
# or snc-linux-arm64
chmod +x snc-linux-amd64
sudo mv snc-linux-amd64 /usr/local/bin/snc
snc version
snc version --check     # ask GitHub Releases whether a newer version exists
snc version --upgrade   # download, verify SHA-256 and replace the current binary (Linux amd64/arm64)
```

Build from source (Go ≥ 1.24):

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -X github.com/taylor840326/server-node-checker/pkg/version.Version=v0.7.0" \
  -o snc ./cmd/snc
```

## Quick start

```bash
# 1. Pull scenarios (by default from the public repository server-node-scenarios into ~/.config/snc/scenarios)
snc scenarios pull
snc scenarios list
snc scenarios show example

# 2. Pull the plugin repository (official repository by default → separate repository server-node-checker-plugins) and list plugins
snc plugins update --yes
snc plugins list --deps
snc plugins add <owner/repo|URL|local-dir> --name myplugins --yes   # optional: custom/private plugin repository

# 3. Check/install node dependencies (derived from the plugins enabled by the scenario: stress-ng >= 0.18.0, plus iperf >= 2.1.0 and ethtool when iperf2 is enabled)
snc deps check  --scenario example
snc deps install --scenario example --yes

# 4. Run the check (stress operations require explicit --yes)
snc check --scenario example --yes
snc check --scenario example --yes --duration 1m --no-tui   # shortened verification
snc check --scenario example --yes --config nodes.yaml --profile durable
snc check --scenario example --yes --web --web-addr 127.0.0.1:8787

# 5. Clean artifacts generated by this tool (preview first, then confirm; actual deletion requires --yes)
snc clean --dry-run
snc clean --yes                         # reports / logs / pulled scenarios / plugins / local temporary leftovers
snc clean --yes --reports --logs        # only the specified categories
snc clean --yes --tools                 # remove tool binaries newly installed by snc
snc clean --yes --remote --config nodes.yaml   # also clean remote temporary directories/tools
```

By default only the control node itself is checked; to run on multiple nodes, describe nodes with `--config nodes.yaml`:

```yaml
apiVersion: snc/v1
kind: NodeConfig
ssh:
  user: ubuntu            # optional, defaults to the current user
  port: 22
  key: ~/.ssh/id_ed25519  # optional, defaults to trying id_ed25519 / id_rsa / ssh-agent in order
  timeout: 10s
  hostKeyPolicy: accept-new   # accept-new (TOFU) or strict
nodes:
  - name: snc-01
    address: 10.24.8.11
    role: control         # control runs locally, worker runs over SSH
    labels: { rack: r1 }
  - name: snc-02
    address: 10.24.8.12
    role: worker
  - name: snc-03
    address: 10.24.8.13
    role: worker
```

- The control node orchestrates workers over SSH: the preflight phase verifies passwordless SSH and privilege escalation (root or `sudo -n`, or interactive sudo password on a TTY), distributes its own binary (`/tmp/snc-<version>-<runID>/snc`, removed after the run), and verifies its sha256.
- If node connectivity or passwordless SSH requirements are not met, the run aborts with an execution error (exit code 2) and prints remediation hints.
- Reports are written by default to the current directory in **Markdown** as `snc-<scenario>-<YYYYMMDD-HHMMSS>.md`; `--report-format markdown|json` selects the format (default `markdown`); `--output <file|dir|->` overrides the path; `-` writes the report to stdout (summary and failure reasons go to stderr). For failed/error checks, each `[FAIL]`/`[ERROR]` line with its check name, node, and reason is also printed to stderr as it happens (and replayed after TUI exit); `--quiet` still suppresses the normal summary but not these failure lines.
- Exit codes: `0` all passed; `1` at least one FAIL; `2` execution error (including interruption and SSH/dependency problems).
- Artifact cleanup: `snc clean --dry-run` previews and `snc clean --yes` removes files generated by this tool; the ledger lives at `$XDG_STATE_HOME/snc/artifacts.json` (default `~/.local/state/snc/artifacts.json`); system packages, `known_hosts`, files that existed before generation, and manually modified files are never deleted automatically.

Plugin repository management (v0.3.0):

```bash
snc plugins list --json                 # list downloaded plugins, including source / repo / repoUrl / dependencies
snc plugins update --yes                # refresh all repository catalogs and binaries (or snc plugins update <name> --yes)
snc plugins remove myplugins            # removes only the repo registration and catalog cache; downloaded binaries remain for snc clean
snc clean --dry-run                     # default local categories include plugins (use --plugins to select them alone)
```

For complete flags, defaults, and examples, see [docs/architecture/cli-reference.md](docs/architecture/cli-reference.md).

## Scenarios and judgement rules

Scenario repository layout:

```
server-node-scenarios/
├── catalog.yaml                     # scenario index: name / version / path / minSncVersion
└── scenarios/
    └── example/
        ├── scenario.yaml            # scenario definition: checks, profile durations, plugin options
        ├── criteria-default.yaml    # default judgement rules (overridable with --criteria)
        ├── README.md
        └── README.zh-CN.md
```

Judgement rule semantics: `rule = <metric> <op> <value> => <severity>`; **when the actual metric satisfies the condition, it passes**; otherwise the verdict is determined by `severity` (`fail`/`warn`). For example, `compute_errors == 0 fail` means compute errors must be zero, and `peak_mem_percent >= 80 fail` means memory must actually be stressed to 80% of total MemTotal. Merge order: plugin defaults `<` scenario `criteria-default.yaml` `<` user `--criteria` (same metric overrides; the source is recorded in `ruleFrom`). Missing metrics are governed by `missing: error|warn|ignore`.

Scenario lookup order: explicit path → `--scenario-dir` → `$SNC_SCENARIO_DIR` → `./scenarios` → `~/.config/snc/scenarios`.

## Plugin repository and external plugins

- Plugin implementations live in the separate repository [server-node-checker-plugins](https://github.com/taylor840326/server-node-checker-plugins): `plugins/{connectivity,stress-ng-cpu,stress-ng-mem,example}` sources + `cmd/snc-plugin-*/` entrypoints + `catalog.yaml` + `manifest.json`; the Release tag `plugins-v<version>` publishes linux/amd64/arm64 static binaries and checksums, and `tools-stress-ng-<version>` publishes static stress-ng assets for both architectures.
- `snc` pre-registers the official repository `official` by default (registry `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`, default `~/.config/snc/plugins/repos.yaml`); plugin catalogs and binary caches live under `$XDG_DATA_HOME/snc/plugins/<repo>/...` (default `~/.local/share/snc/plugins/`).
- Run `snc plugins update --yes` before the first check (without `--yes` it only prints the plan and exits 2); plugin names referenced by scenarios and `deps` must be in a downloaded catalog, otherwise the command exits 2 with a hint.
- Plugin protocol v1: during preflight, `snc` dispatches `snc-plugin-<name>` to each node according to the target node platform (workers receive it under `/tmp/snc-<version>-<runId>/plugins/`, verified by sha256), and the plugin process runs locally on the node (`describe`/`collect`, request passed via `SNC_REQUEST_B64`, stdout NDJSON events).
- `snc plugins remove <name>` does not delete downloaded plugin binaries/dependencies; use `snc clean` (plugins included by default) to clean them; plugin binaries and catalogs are recorded in the artifact ledger (`type=plugin`).

## Web console and API

`--web` explicitly enables the read-only console (default listen `127.0.0.1:8787`); Basic Auth uses user `admin` by default, and when `--web-password` is not specified a random password is generated and printed once at startup. After the run finishes, the web server stays open until `Ctrl-C` so the final verdict can be inspected; the page uses no external resources and is embedded in the binary via `go:embed`.

| Endpoint | Description |
| --- | --- |
| `GET /api/v1/healthz` | Liveness check (unauthenticated) |
| `GET /api/v1/status` | Current state snapshot JSON (schemaVersion `"1"`, structure in [status.schema.json](docs/architecture/schemas/status.schema.json)) |
| `GET /api/v1/events` | SSE state event stream (15s heartbeat, supports `Last-Event-ID`) |

> Security note: Basic Auth travels over plain HTTP and listens on localhost by default; put it behind a TLS reverse proxy for remote exposure. The API has per-IP rate limiting and security response headers.

## External tools and dependency distribution

- CPU/memory checks depend on `stress-ng >= 0.18.0`; the `iperf2` check additionally depends on `iperf >= 2.1.0` (for `-R`) and `ethtool >= 1.0`. v0.5.1 plugins declare `dmidecode >= 3.0` (`amd-memory`, `dmi`), `smartmontools >= 7.0` (`sysdisk`, `datadisk`), `ethtool >= 5.0` (`nic-link`) and `ipmitool >= 1.8.18` (`ipmi`); `amd-cpu`/`amd-numa`/`amd-iommu`/`host-baseline` have no external tool requirement. `snc deps install --scenario example --yes` tries, in order: plugin repository GitHub Release static assets (with sha256 verification; static Linux `amd64`/`arm64` assets are available for `stress-ng`, `iperf2` installed as `/usr/local/bin/iperf`, and `ethtool` installed as `/usr/local/bin/ethtool`) → `apt` → `dnf` (EPEL permitted on RHEL). If a static asset or its release is unavailable, it falls back to apt, then dnf. It can also be installed automatically during `snc check` with `--install-deps --yes`. When `iperf2` is disabled (the example default), `iperf`/`ethtool` are not part of the dependency set.
- The external tool manifest `manifest.json` is distributed with plugin repositories (since v0.4.0): when fetching the plugin `catalog.yaml`, `snc plugins add/update --yes` also fetches/validates and caches it at `~/.local/share/snc/plugins/<repo>/manifest.json`; `snc deps` resolves the tool spec from the repository that owns the plugin declaring the dependency (conflicting definitions across repositories raise an error; missing entries fall back to PATH and apt/dnf). The manifest supports optional `paths`/`versionArgs`/`versionPattern` probe fields; if an executable exists but its version cannot be parsed while a minimum version is required, its status is `unknown`, and `deps install` refuses to overwrite it.
- The manifest and tool publishing workflows are maintained in [server-node-checker-plugins](https://github.com/taylor840326/server-node-checker-plugins): its `manifest.json` pins `repo/releaseTag/assets/sha256`. `tools-release.yml` builds static `stress-ng` (amd64/arm64, `scripts/build-stress-ng.sh`) into `tools-stress-ng-<ver>`; `tools-release-iperf2-ethtool.yml` builds static iperf2 and ethtool (`scripts/build-iperf2.sh`, `scripts/build-ethtool.sh`) into separate `tools-iperf2-<ver>` and `tools-ethtool-<ver>` releases, runs static/version/loopback smoke tests, and backfills checksums in `manifest.json`. The main repository no longer embeds `tools/manifest.json`; the old main-repository `tools-stress-ng-0.18.07` Release is kept only for v0.3.0 compatibility.
- All dependency installs write to `/usr/local/bin` (overridable with `--install-dir`), with atomic replacement for temp files and downloads; supports `HTTP_PROXY`/`HTTPS_PROXY`.

## Development and testing

```bash
go test ./...                 # unit tests
go test -race ./...           # also executed in CI
go vet ./... && gofmt -l cmd pkg tests

# Shortened container e2e (Ubuntu 24.04 container, requires Docker/OrbStack; about 4 minutes)
# Automatically clones/updates server-node-checker-plugins and builds the local plugin repository fixture
tests/e2e/run-local.sh arm64

# State snapshot schema validation (requires python3 + jsonschema)
go run ./tests/schema/gen_status > /tmp/status.json
python3 -c 'import json,jsonschema; jsonschema.validate(json.load(open("/tmp/status.json")), json.load(open("docs/architecture/schemas/status.schema.json")))'
```

CI/CD (GitHub Actions):

- [ci.yml](.github/workflows/ci.yml): gofmt, `go vet`, `go test -race`, static cross-compilation for linux amd64/arm64, status schema validation, embedded web asset checks.
- [release.yml](.github/workflows/release.yml): builds and publishes `snc-linux-amd64`, `snc-linux-arm64`, and `SHA256SUMS` when a `v*` tag is pushed. Every release must ship a changelog at `.github/release-notes/<tag>.md` (bilingual English / Chinese); the workflow fails when it is missing and updates the release notes for existing releases.
- The plugin repository [server-node-checker-plugins](https://github.com/taylor840326/server-node-checker-plugins) `.github/workflows/`: `ci.yml` (gofmt / vet / test / dual-arch build / catalog and manifest validation), `release.yml` (builds and publishes plugin binaries, catalog, and checksums on `plugins-v*` tags, and backfills catalog sha256), `tools-release.yml` (manually triggered; builds static `stress-ng`, publishes the `tools-stress-ng-<ver>` Release, and backfills `manifest.json`), and `tools-release-iperf2-ethtool.yml` (manually triggered; builds static iperf2 and ethtool, publishes the separate `tools-iperf2-<ver>` / `tools-ethtool-<ver>` releases with stack/version/loopback smoke tests, and backfills `manifest.json`).

## Repository layout

```
cmd/snc/            entrypoint (initializes the external plugin host)
pkg/
  plugin/           plugin SDK and protocol v1 (contract, registry, stdio NDJSON, pluginmain entry, plugintest suite, pairwise SDK + ethtool parsing)
  pluginrepo/       plugin repository management (registry, catalog fetch/validation, download/update/remove, external plugin host)
  criteria/         rule engine (parse/merge/evaluate)
  scenario/         scenario loading, validation, remote repository pull
  state/            state snapshot, progress, logs, event subscription
  node/             Executor interface, local executor, SSH executor, sudo wrapper, nodes.yaml
  deps/             tool manifest parsing (from plugin repositories), probing, installation (GitHub→apt→dnf)
  artifacts/        artifact ledger (record/verify/remove artifacts generated by snc, used by snc clean)
  runner/           multi-node orchestration, preflight, concurrent execution, pairwise (iperf2) scheduling, aggregation, cleanup
  report/           Markdown/JSON reports, exit codes, terminal summary
  tui/              bubbletea TUI (incl. IPERF2 RESULTS table)
  api/              HTTP API / SSE / Basic Auth / rate limiting / security headers
  web/              go:embed single-page console (incl. iperf2 pair results)
  app/ cli/         application flows (including clean) and cobra commands
docs/               requirements analysis, architecture, CLI reference, status schema, QA record
design/demo/        frontend demo for review (visually consistent with the web console)
design/icon/        application icons (SVG / PNG 16–1024 / ICO / ICNS, see design/icon/README.md)
scripts/            tooling scripts (including build-icons.sh for generating icons)
tests/e2e/          container e2e scripts and shortened criteria fixtures (including build-plugin-repo.sh plugin repository fixture)
# plugin implementations (connectivity/stress-ng-cpu/stress-ng-mem/example sources, cmd/snc-plugin-*, catalog.yaml, manifest.json, Release/tools release workflows, build-stress-ng.sh)
# live in the separate repository: https://github.com/taylor840326/server-node-checker-plugins
```

## Documentation

- [Requirements analysis](docs/product/requirements-analysis.md) (G0 confirmed v0.9, D-01~D-70, including `snc clean` FR-16, external plugin repository FR-17, moving the tool manifest into the plugin repository FR-18, and the Ethernet iperf2 full-mesh check FR-19)
- [Architecture design](docs/architecture/architecture.md) (v1.0, including artifact ledger/cleanup ADR-013, plugin repository/external plugins ADR-014, external tool manifest ADR-015, runner-central pairwise scheduling ADR-016, and Ethernet iperf2 check ADR-017)
- [CLI reference](docs/architecture/cli-reference.md) (v1.4 frozen, including `snc clean`, external plugin repository commands, the external tool manifest, and the Ethernet iperf2 check)
- [Status snapshot schema](docs/architecture/schemas/status.schema.json)
- [QA verification record](docs/qa/test-report.md)
- [Frontend demo](design/demo/index.html) (for review, simulated data; the real console is `--web`; iperf2 Web/TUI review mockups and screenshots are in [design/demo/iperf2/](design/demo/iperf2/))
- [Icon assets](design/icon/README.md) (SVG / PNG 16–1024 / ICO / ICNS, regenerated with `scripts/build-icons.sh`)

## Known limitations (v0.5.1)

- Implemented checks: connectivity, CPU, memory and Ethernet iperf2 (disabled by default in `example`), plus the v0.5.1 plugin catalog additions (`amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu` used by the `amd-epyc` 1.0.0 scenario; `sysdisk`, `datadisk`, `host-baseline`, `dmi`, `nic-link`, `ipmi` are standalone plugins not included in any scenario). RDMA remains future work; the six standalone plugins have mock/fixture tests only and were not validated on real AMD/EPYC, IPMI, SMART or DMI hardware in this round.
- Full iperf2 execution requires at least two nodes, an explicit `role: control` node with a reachable (non-loopback) address and `iperf2` option `options.nics.<node>.<nic>` addresses for every tested NIC (`nodes.yaml` `nics` is rejected since v0.7.0); single-node runs with iperf2 enabled fail configuration validation with exit 2.
- `snc clean` only cleans artifacts of this tool that are recorded in the ledger or identifiable through content validation (plugin binaries and catalogs are included by default since v0.3.0); system packages installed via apt/dnf and `~/.ssh/known_hosts` are never cleaned; remote cleanup requires `--remote --config nodes.yaml`.
- Plugins are no longer embedded in the `snc` binary: on first use (or after an upgrade) run `snc plugins update --yes` to pull plugins from the official repository; if a scenario references a plugin that has not been downloaded, the command exits 2 with a hint; if the plugin repository is unreachable, old caches are kept.
- The plugin repository registry (`~/.config/snc/plugins/repos.yaml`) and cache (`~/.local/share/snc/plugins/`) are shared by the local user running `snc`, not distinguished per SSH target user.
- The plugin repository Release must first publish `plugins-v<version>` and backfill sha256 in the plugin repository catalog; the main repository CI e2e clones the public plugin repository `server-node-checker-plugins` to build the plugin fixture (including `iperf2`) and reads its `manifest.json` for stress-ng pinning.
- The external tool manifest is released with the plugin repository: since v0.4.0, `snc deps` can resolve pinned GitHub Release tool assets only after `snc plugins update --yes` has pulled the plugin repository (including `manifest.json`); local plugin repositories only cache the manifest, and tool downloads support GitHub Releases only.
- The 24h profile is verified only by shortened runs of the same code path; CI does not run a real 24h run. Use `--profile durable` on site as needed.
- Pure-Go SSH does not parse `~/.ssh/config`; use `nodes.yaml` or `--ssh-user/--ssh-key/--ssh-port`.
- `--config nodes.yaml` is mandatory; no `-N/--nodes` flag is provided (D-32).
- Interactive sudo password input is available only on a TTY; non-interactive environments need NOPASSWD or passwordless root.
- The UI (TUI/Web) is in English.
