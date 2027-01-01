English | [简体中文](architecture.zh-CN.md)

# server-node-checker (snc) Architecture Design

| Item | Content |
|---|---|
| Document version | v1.0 (G0–G5 complete + v0.2.0 `snc clean` increment + v0.3.0 external plugin repository increment + v0.4.0 external tool manifest moved into plugin repository increment + v0.5.0 Ethernet iperf2 full-mesh check increment + v0.5.1 plugin-reported findings increment + v0.6.2 cross-node consistency rules increment + v1.6 working-tree Markdown report / iperf2 NIC & pairing / terminal failure lines increment + v0.1.2 memory default 80% adjustment + v0.7.0 iperf2 `options.nics` option migration increment) |
| Date | 2026-12-26 |
| Status | **G0 requirements, G1 architecture, and G2 CLI contract confirmed and frozen** (increment v1.1: `snc clean`; v1.2: external plugin repository; v1.3: tool manifest moved into plugin repository; v1.4: Ethernet iperf2 full-mesh check; v1.5: plugin-reported findings increment; v1.6 working tree: Markdown default report + `--report-format`, iperf2 NIC/pairMode/baselineMbps, terminal failure lines); G3 implementation complete, G4 verification records in `docs/qa/test-report.md`, G5 release process in `.github/workflows/` (repositories `taylor840326/server-node-checker` and standalone plugin repository `taylor840326/server-node-checker-plugins`) |
| Input | `docs/product/requirements-analysis.md` v0.9 |
| CLI contract reference | `docs/architecture/cli-reference.md` (**v1.4 frozen + v1.5/v1.6 extensions**: v1.0 + `snc clean` + external plugin repository + tool manifest + Ethernet iperf2 check + plugin-reported findings + v1.6 Markdown report / iperf2 NIC & pairing / terminal failure lines) |
| Visual baseline | `design/demo/index.html` (review-approved; the runtime console `pkg/web/index.html` follows the same visual design) |

---

## 1. Design Goals and Principles

1. **Single static binary**: `snc` is compiled by Go with `CGO_ENABLED=0` and embeds web assets; no runtime dependencies except external tools explicitly declared by plugins; inspection plugins themselves are static binaries released from an independent repository and managed by `snc` (since v0.3.0).
2. **Thin, stable framework; self-contained plugins**: the framework only handles orchestration, state, the judgement engine, presentation, and reporting; hardware-related logic, commands, and metric parsing are all encapsulated in plugins; plugin source and releases (`server-node-checker-plugins`) are independent of the main repository and run locally on target nodes via protocol v1.
3. **Evidence-driven**: every verdict can be traced to "command + raw output/metrics + threshold + rule source".
4. **Predictable failure**: unmet preconditions, missing dependencies, and unreachable nodes must fail explicitly before starting a stress test or within a check — never silently pass.
5. **Minimal intrusion and safety**: non-destructive first (v1 does not write to disk); stress tests require `--yes`; listen on `127.0.0.1` by default; no sensitive information written to disk.
6. **Evolvable**: the first release implements only CPU/memory checks, but scenarios, criteria, state, API, and the multi-node model all reserve room for disk/network/RDMA.
7. **Pure Go first**: core logic does not depend on system shell features (remote commands are passed via SSH exec), making it easier to support different distributions.

---

## 2. System Context

```
                    ┌──────────────────────────────┐
   engineer ──────► │ snc (control node, local)    │
   (terminal)       │  CLI / TUI / API / Web       │
   browser ───────► │  ┌────────────────────────┐  │
   (Basic Auth)     │  │ runner / state / report│  │
                    │  └───────────┬────────────┘  │
                    └──────────────┼───────────────┘
                                   │ SSH (x/crypto/ssh, key auth)
                   ┌───────────────┼────────────────┐
                   ▼               ▼                ▼
             ┌───────────┐   ┌───────────┐    ┌───────────┐
             │ node-01   │   │ node-02   │ …  │ node-N    │
             │ (control, │   │ snc copy  │    │ snc copy  │
             │  local)   │   │ stress-ng │    │ stress-ng │
             └───────────┘   └───────────┘    └───────────┘

   Dependencies:   GitHub Release assets (precompiled static tools)
                   └─ fallback: apt (Ubuntu) / dnf + EPEL (RHEL family)
                   (through HTTP_PROXY / HTTPS_PROXY if set)
```

- The control node is both orchestrator and inspected node: local execution uses `os/exec` directly, remote nodes execute via SSH.
- The `snc` binary is distributed by the control node to remote nodes (same version), ensuring consistent behavior.

---

## 3. Code Structure (`pkg/`, D-01)

```
server-node-checker/
├── cmd/
│   └── snc/main.go            # Entry point: only calls pkg/app
├── pkg/
│   ├── app/                   # Assembly and lifecycle (dependency injection, startup order, signal handling)
│   ├── cli/                   # cobra commands and argument parsing, help text, argument validation
│   ├── plugin/                # Plugin SDK/contract, registry, provider, stdio protocol v1, plugin entry helper
│   │   ├── protocol.go        #   Protocol v1: Request/Event/NDJSON, SNC_REQUEST_B64 encode/decode
│   │   ├── provider.go        #   Provider / BinaryProvider interfaces (external plugin resolution)
│   │   ├── pluginmain/        #   Plugin binary entry (describe / collect)
│   │   └── plugintest/        #   Plugin protocol conformance test helpers
│   ├── pluginrepo/            # Plugin repository management: registry, catalog fetch/validation, download/update/remove, external plugin host (ADR-014)
│   ├── criteria/              # Metric rules engine, rule merging and source tagging
│   ├── scenario/              # Scenario loading/validation, search-path resolution, scenario repository fetch (no longer embeds scenarios)
│   ├── runner/                # Run orchestration, preflight, node plugin distribution, scheduling, check execution, cancellation and cleanup
│   ├── state/                 # Run/Check/Node state model, snapshots, event bus
│   ├── node/                  # Executor abstraction: local / ssh / binary distribution / sudo
│   ├── deps/                  # Tool manifest parsing (from plugin repository), probing, GitHub asset download, apt/dnf install, proxy
│   ├── artifacts/             # Artifact ledger: record/verify/remove local and remote artifacts generated by snc (ADR-013)
│   ├── report/                # Markdown/JSON report (Markdown default since v1.6), terminal summary, exit code mapping, failure lines
│   ├── tui/                   # bubbletea interface
│   ├── api/                   # HTTP server, Basic Auth, SSE, /api/v1/*
│   ├── web/                   # go:embed static single page (build output)
│   └── version/               # Version, commit hash, build time (injected via ldflags)
├── tests/fixtures/scenarios/  # Scenarios and criteria samples for unit/e2e tests (same structure as the standalone scenario repository)
│   └── example/{scenario.yaml, criteria-default.yaml}
├── tests/e2e/                 # Container/multi-node e2e (including build-plugin-repo.sh local plugin repository fixture)
├── design/demo/               # Frontend visual demo (review baseline)
├── docs/
│   ├── product/               # Requirements analysis, clarifications
│   ├── architecture/          # Architecture, ADRs, contracts (G2 frozen)
│   └── qa/                    # Test strategy and QA conclusions
├── deploy/                    # Build scripts, Docker/OrbStack test environment, release scripts
├── tests/e2e/                 # OrbStack integration test scripts
└── .github/workflows/         # CI / Release
```

> `internal/` is no longer used; all internal implementations live under `pkg/`.
> **Plugin implementations (connectivity/stress-ng-cpu/stress-ng-mem/example, and iperf2 since v0.5.0) have been maintained since v0.3.0 in the standalone GitHub repository `server-node-checker-plugins`** (ADR-014): `plugins/<name>/` source + `cmd/snc-plugin-<name>/` entry (`pluginmain.Main`) + `catalog.yaml` + `manifest.json` + `scripts/build-stress-ng.sh` + `.github/workflows/` (CI + `plugins-v*` Release + manual tool release `tools-release.yml`); this repository keeps the plugin SDK/protocol/host (`pkg/plugin`, `pkg/pluginrepo`) and the main flow. The main repository no longer compiles any built-in inspection plugins, nor embeds a tool manifest. The v0.5.0 `iperf2` plugin is declared `pairwise: true` in the catalog and its binary supports the `server`/`client` subcommands. v0.5.1 adds the `Data.Findings` protocol extension: external plugins may return their own findings/verdict (including SKIP) and the host uses them instead of criteria rules when present; v0.6.2 adds `Data.Consistency`: after per-node collection the runner compares each declared metric across nodes, adds a PASS/SKIP `*_consistency` finding, and raises only minority nodes (or all nodes on a tie) to WARN; plugin repo `plugins-v0.1.4` adds `amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu`, `sysdisk`, `datadisk`, `host-baseline`, `dmi`, `nic-link`, `ipmi`.
> **Scenarios (scenario + default criteria) are maintained in the standalone GitHub repository `server-node-scenarios`** (D-22 / P-17), not placed in this repository and not embedded in the binary; this repository only keeps test samples under `tests/fixtures/scenarios/`.

---

## 4. Core Domain Model and Plugin Protocol

### 4.1 Plugin Protocol (`pkg/plugin`, frozen as v1 in G2)

```go
package plugin

type Profile string // "fast" | "durable"

type Requirement struct {
    Tool       string   // e.g. "stress-ng"
    MinVersion string   // e.g. "0.15.0"
    Platforms  []string // "linux/amd64","linux/arm64"
}

type Progress struct {
    Percent  float64             // 0..100
    Message  string              // e.g. "cpu stress running"
    Metrics  map[string]float64  // live metrics (cpu_busy_percent, etc.)
    Evidence []Evidence          // optional intermediate evidence
}

type Env struct {
    Node     NodeRef        // node name, address, role
    Exec     Executor       // remote/local executor (see §6)
    Profile  Profile
    Duration time.Duration  // effective duration of this check
    Options  map[string]any // plugin options passed from scenario/CLI
    Report   func(Progress) // progress callback (thread-safe, writes to state)
    Logf     func(format string, args ...any)
}

type Data struct {            // Collect output
    Metrics  map[string]float64 // e.g. cpu_busy_percent, compute_errors, cpu_cores
    Labels   map[string]string  // e.g. cpu_model, stress_ng_version
    Evidence string             // command output / evidence text
    Pairs    []PairResult       // pairwise checks (iperf2 since v0.5.0)
    Findings []Finding          // plugin-computed findings (v0.5.1): non-empty => host uses directly
    Consistency []ConsistencyRule // cross-node consistency rules (v0.6.2): metrics that must agree across nodes
}

type ConsistencyRule struct { // v0.6.2 protocol extension
    Metric string // metric key whose collected value is compared across nodes
    Label  string // optional human-readable name used in finding messages
}

type Finding struct {         // Analyze output (single rule hit)
    Metric   string
    Actual   string
    Expected string
    Verdict  Verdict // PASS / WARN / FAIL / ERROR / SKIP
    RuleFrom string  // plugin | scenario | user
    Message  string
}

type Verdict string

const (
    VerdictPass  Verdict = "PASS"
    VerdictWarn  Verdict = "WARN"
    VerdictFail  Verdict = "FAIL"
    VerdictError Verdict = "ERROR"
    VerdictSkip  Verdict = "SKIP"
)

type Plugin interface {
    Descriptor() Descriptor
    Collect(ctx context.Context, env *Env) (Data, error)
    Analyze(ctx context.Context, data Data, c criteria.Criteria) ([]Finding, error)
    Judge(ctx context.Context, findings []Finding, c criteria.Criteria) (Verdict, error)
}
```

- `Descriptor` contains: `Name`, `Category` (dmi/cpu/memory/sysdisk/datadisk/ethernet/rdma/network…), `Version`, `Description`, `Requirements`, `Defaults map[Profile]ProfileSpec` (default duration, default options, default rules), `Order` (check order), and since v0.5.0 `Pairwise bool` (declares that the plugin is orchestrated as a runner-scheduled pairwise check).
- Registration: in v0.1/v0.2, `cmd/snc/main.go` blank-imported `plugins/*` and registered via `plugin.Register`; since v0.3.0 plugin implementations moved to the standalone repository, the main repository registers no built-in plugins, and instead `plugin.Provider` resolves downloaded external plugins from `pkg/pluginrepo.Manager` (plugin names referenced by a scenario must be in the catalog of a registered plugin repository).
- Common implementation: `plugin.Base` provides default `Analyze`/`Judge` based on `criteria.Rules`; since v0.5.1 `Base.Analyze` returns `Data.Findings` unchanged when non-empty (criteria are ignored; plugins must emit a finding for every sub-check including PASS/SKIP) and `Base.Judge` returns the worst finding verdict (all-SKIP => SKIP, mixed PASS+SKIP => PASS); plugins may implement only `Collect`; plugins needing special logic may override `Analyze`/`Judge`.
- External plugins: `plugin.Provider` (`Get`/`List`) and `plugin.BinaryProvider` (`Binary(platform) (Binary, bool)`) are implemented by `pluginrepo.Manager`; `cmd/snc-plugin-<name>` exposes `describe`/`collect` subcommands via `pluginmain.Main(New)` and communicates with `snc` over the stdio NDJSON protocol v1 (§4.3); since v0.5.0 plugin binaries also accept `server`/`client` subcommands for runner-scheduled pairwise checks (§6.4).
- Verdict aggregation rule: `Judge` returns the check verdict; severity priority is `ERROR > FAIL > WARN > PASS`; SKIP (rank 0) is used when all findings are SKIP (e.g. non-AMD node, missing optional tool, no device), while an explicit PASS finding wins over SKIP.
- Conformance tests: `pkg/plugin/plugintest` provides `Conformance(t, plugin)`, verifying Descriptor completeness, that Collect returns within the timeout, that Analyze/Judge behave correctly on empty data/missing metrics, and that they do not panic.

### 4.2 Plugin Lifecycle

```
Collect(ctx, env) ──► Data{Metrics, Labels, Evidence, Pairs?, Findings?}
        │  (long-running; periodically calls env.Report(Progress))
        ▼
Analyze(ctx, data, criteria) ──► []Finding (plugin Findings directly, or one per rule)
        │
        ▼
Judge(ctx, findings, criteria) ──► Verdict
        │
        ▼
runner aggregates into CheckResult (node-level + check-level), writes to state
```

- For the same check, **all nodes run their own `Collect/Analyze/Judge` concurrently**; checks run **serially**.
- A single-node failure does not block other nodes from completing: wait for all nodes to return or time out, then aggregate; any node ERROR/FAIL is reflected in the check verdict.
- ctx cancellation: runner cancels the check ctx → plugin stops child processes → executor sends TERM/KILL and cleans up; plugins must ensure `Collect` respects ctx.

### 4.3 Plugin Repository and External Plugin Distribution (v0.3.0 increment, ADR-014)

**Repository and release**

- The standalone repository `server-node-checker-plugins` maintains plugin source, `catalog.yaml`, the external tool manifest `manifest.json`, and release workflows; `connectivity`/`cpu`/`memory` were moved from the main repository with unchanged logic.
- Plugins are released as `snc-plugin-<name>` static binaries (`CGO_ENABLED=0`, supporting `linux/amd64`, `linux/arm64`, with the module depending on the main repository SDK `github.com/taylor840326/server-node-checker`).
- Release convention: tag `plugins-v<version>`; assets include dual-architecture static binaries for all plugins, `catalog.yaml` (or manifest), and checksum files (`SHA256SUMS`/checksums, containing sha256, `protocolVersion`, `minSncVersion`); the official repository also releases binaries for all connectivity/stress-ng-cpu/stress-ng-mem/example plugins. The main repository's `.github/workflows/release.yml` releases `snc` for `v*` tags; the plugin repository's release workflow backfills `releaseTag`/asset sha256 in `catalog.yaml` after the Release and commits to its `main`.
- catalog (`apiVersion: snc/v1`, `kind: PluginCatalog`, `protocolVersion: 1`, `minSncVersion`, `releaseTag`, `plugins[]`): each plugin contains `name/category/version/description/checks/order/defaults/requirements/platforms/assets/defaultCriteria`; `assets` is keyed by platform (must cover linux/amd64 and linux/arm64), each entry is `{file, url?, sha256}` (filename is a bare filename, sha256 is 64 lowercase hex characters); parsing uses strict YAML (unknown fields are errors), and incompatible protocol version or `minSncVersion` is explicitly rejected with an error.
- Tool manifest `manifest.json` (v0.4.0, ADR-015): at the repository root, schema identical to the old main-repository version (`schemaVersion: "1"`, `tools.<name>.{minVersion,repo,releaseTag,assets,sha256,apt,dnf,epel}`); v0.4.0 adds optional probing fields `paths` (absolute path candidates, probed in order then falling back to PATH), `versionArgs` (default `--version`), `versionPattern` (regex; capture group 1 preferred). `plugins add/update --yes` fetches it together with the catalog (missing is allowed and treated as empty; present but invalid fails without writing partial files), caches it to `$XDG_DATA_HOME/snc/plugins/<repo>/manifest.json`, and registers a `type=plugin` ledger entry; `plugins remove` deletes the cached catalog+manifest (plugin binaries are kept).

**Local state and commands**

- Registry: `$XDG_CONFIG_HOME/snc/plugins/repos.yaml` (default `~/.config/snc/plugins/repos.yaml`; kind `PluginRepos`); when the file does not exist, only the official repository `official` → `github.com/taylor840326/server-node-checker-plugins` (branch `main`) exists by default; once it exists, the file contents take effect (deleting the official repository is persisted).
- Cache/binaries: `$XDG_DATA_HOME/snc/plugins/<repo>/catalog.yaml` and `<repo>/<plugin>/<version>/<platform>/<file>`; `SNC_PLUGIN_PATH` is no longer supported. The same local user shares repositories/cache (not distinguished by SSH target user); different users are isolated by their own HOME/XDG.
- `snc plugins add <owner/repo|URL|local-dir> [--name] [--branch] [--dry-run] [--yes] [--json]`: resolves the address (GitHub repository or local directory/file://), fetches and validates the catalog, downloads missing/changed plugin binaries (sha256 verified), writes atomically, and registers a ledger entry (`type=plugin`). Actual download requires `--yes`; `--dry-run` only fetches/validates the catalog and prints the plan without writing files; missing `--yes` prints the plan and refuses with exit code 2.
- `snc plugins update [name...] [--dry-run] [--yes] [--json]`: refreshes the catalog/manifest/binaries of the specified or all repositories, keeping the old cache until all writes in this run pass verification; on failure, atomically rolls back this change and exits 2.
- `snc plugins remove <name>`: deletes only the registry entry and the `catalog.yaml`/`manifest.json` cache, **does not delete** downloaded plugin binaries/dependencies; those are cleaned by `snc clean` (plugins included by default) or `snc clean --plugins`.
- `snc plugins list [--deps] [--json]`: outputs plugin name, version, source repository name (`source`), repository address (`repo`/`repoUrl`), description, checks, and dependencies.
- If multiple repositories provide a plugin with the same name → error, exit 2; if a plugin referenced by a scenario is not installed/has no asset for the platform → exit 2 and prompt `snc plugins update --yes` / `snc plugins list`.

**Runtime protocol v1 and node-local execution**

- Request: `snc` base64-encodes JSON `plugin.Request{ProtocolVersion:1, Node, Profile, Duration, Options, RunID, IsControl}` and passes it to the plugin process via the environment variable `SNC_REQUEST_B64`; the plugin process runs with the `describe` (print description) or `collect` (perform collection) subcommand.
- Events: the plugin writes `plugin.Event` NDJSON line by line to stdout (`metric`/`label`/`evidence`/`log`/`result`/`error`); `snc` strictly parses the protocol version (mismatch → error exit 2); plugin crash or invalid output → that check is ERROR (exit 2).
- Node-local: during preflight the runner selects the plugin binary for each node's target platform (`Binary(platform)`) and verifies the local cache sha256; worker nodes receive it via `node.Executor.Copy` to `/tmp/snc-<version>-<runId>/plugins/<name>` and verify sha256 again; the control node uses the local cache path directly. The plugin process runs locally on the target node (the plugin uses `node.NewLocal` to execute stress commands/read local files), not proxied through control-node RPC; if a node lacks the platform asset or the binary is unavailable → preflight fails, exit 2.
- Remote plugin files are cleaned up with the `/tmp/snc-<version>-<runId>` directory at run end/interruption; local artifacts (catalog/binaries) are registered as `artifacts.KindPlugin`, and default `snc clean` removes unmodified files with matching hashes (modified files are kept; only `--force` deletes them).

### 4.4 Pairwise Check Protocol (v0.5.0, iperf2)

- Additive protocol extension; existing `describe`/`collect` behaviour is unchanged. `Request` gains `operation` (`collect` default, `server`, `client`) and `pair *PairTest`; events gain `ready` (the server process has bound its port and is listening).
- SDK types (`pkg/plugin/pair.go`): `PairNode{Name, Address, Role, Nics}`, `PairTest{Index, Total, NIC, ClientNIC, ServerNIC, Client, Server, ClientAddress, ServerAddress, Reverse, Port, Streams, DurationSec, BaselineMbps, BaselineNote, Command}` (with `Source()`/`Target()`/`Direction()` helpers), `PairResult{NIC, ClientNIC, ServerNIC, From, To, Reverse, Client, Server, SumMbps, BaselineMbps, UtilizationPercent, ThresholdPercent, Verdict, Note}`, `PairPlan{PairMode, NICs, Tests, ThresholdPercent, Port, Streams, DurationSec}`, `PairServerHandle{WaitReady(ctx) error; Stop() error}`.
- Plugin-side interfaces: `PairwiseExecutor{PlanPairwise(nodes, options, duration) (PairPlan, error); StartPairServer(ctx, env) (PairServerHandle, error); RunPairClient(ctx, env, test) (Data, error)}`; `PairServerPlugin{Base; Serve(ctx, env) error}` and `PairClientPlugin{Base; Client(ctx, env, test) (PairResult, error)}`; `pluginmain` uses these for the `server`/`client` subcommands.
- `plugin.BuildFullMeshPlan(nodes, options, duration)` validates and builds the plan: v0.7.0 removes `PairNode.Nics` and requires `options.nics` as `{<node>: {<nic>: <IP or IP/CIDR>}}`; defaults `pairMode=same-device`, `port=5001`, `streams=32`, `thresholdPercent=90`, `mode=full-mesh-serial`. `options.nic` is rejected as deprecated; list/string `options.nics`, unknown/missing nodes, non-map node/NIC values, empty NIC names or addresses, invalid IP/CIDR and loopback addresses are rejected. NIC names accept bond/VLAN/veth forms; CIDR defaults `/24` (IPv4) and `/64` (IPv6). `same-device` derives the union of configured NIC names and requires every node to have an address for each (missing NIC or subnet mismatch errors); `cross-device` uses each node's configured NICs and generates only pairs whose client NIC name differs from the server NIC name **and** whose subnets differ. Invalid port/streams/threshold/pairMode/baselineMbps, fewer than 2 nodes, and cross-device selections with no different-NIC/different-subnet pair are rejected. `same-device` generates, in `nodes.yaml` order, `i < j` forward then reverse tests for each shared NIC; each test records `ClientNIC`/`ServerNIC` (`NIC` is the direction's source NIC). Commands are `iperf -c <serverAddr> -B <clientAddr> -i 1 -t <sec> -P <streams> -p <port> -f m` plus `-R` for reverse. `DurationSec` is the check duration rounded up to at least 1 second. `baselineMbps` (scalar or per-NIC map) overrides the initiator ethtool baseline; explicit `PairTest.BaselineMbps` wins first. `nodes.yaml` `nics` is rejected by node config parsing with a migration hint.
- `plugin.FindingsFromPairs` converts non-PASS pair results into findings (`metric: iperf2_pair`, expected `>= <threshold>% of negotiated link speed`, verdict/note preserved); metrics `pairs_total/passed/failed/skipped/error` are reported by the runner.
- `plugin.ParseEthtoolSpeed` parses `Speed:` lines (`Mb/s`, `Gb/s`); `ProbeEthtoolSpeed` normalizes `name@ifN` to `name` and strips VLAN suffixes (`.3100`) to probe the parent interface when the literal name fails. Missing/`Unknown!`/invalid values return a note and cause the runner to SKIP that test with a retest note rather than launch iperf (unless a baseline override is supplied).
- External plugin host (`pkg/pluginrepo/pair.go`): `ExternalPlugin.PlanPairwise` requires `Descriptor.Pairwise`; otherwise returns `plugin.ErrNotPairwise` (the runner falls back to normal per-node collection). It starts the plugin binary with `server` (request `operation=server`), waits for the `ready` event, stops by killing the process; each client test starts the binary with `client` and the encoded `PairTest`, parses NDJSON metrics/pairs/evidence and returns `Data`.


---

## 5. State Model, State Machine, and Events

### 5.1 State Machine

```
Run:    pending ─► running ─► completed(verdict) | aborted
Check:  pending ─► running ─► passed | failed | warn | error | skipped
Node×Check: pending ─► running ─► passed | failed | warn | error | skipped
```

- `Run.status`: `running` (before finish) → `passed` / `failed` (FAIL exists) → `aborted` on exception (exit code 2).
- `Check.status`: aggregation of node-level verdicts; node-level `error` (unreachable/unable to execute) makes the check `error`; whether the overall run is considered failed/abnormal is decided by the runner.
- `state.Run` holds an immutable snapshot generator: each update does `seq++` and publishes an event; subscribers (TUI, API SSE, report) read snapshots.

### 5.2 State Snapshot (`GET /api/v1/status`, schemaVersion "1")

```json
{
  "schemaVersion": "1",
  "runId": "20261225-100000-7c1e",
  "scenario": "example",
  "profile": "fast",
  "status": "running",
  "startedAt": "2026-12-25T10:00:00+08:00",
  "updatedAt": "2026-12-25T10:31:00+08:00",
  "finishedAt": null,
  "elapsedSeconds": 1860,
  "summary": {
    "totalChecks": 3,
    "passed": 1,
    "failed": 0,
    "running": 1,
    "pending": 1,
    "error": 0,
    "skipped": 0,
    "computeErrors": 0,
    "overallProgress": 0.46
  },
  "currentCheck": "cpu",
  "nodes": [
    {
      "name": "snc-01",
      "address": "10.24.8.11",
      "role": "control",
      "reachable": true,
      "status": "passed"
    },
    {
      "name": "snc-02",
      "address": "10.24.8.12",
      "role": "worker",
      "reachable": true,
      "status": "running"
    }
  ],
  "checks": [
    {
      "id": "connectivity",
      "name": "Node Connectivity",
      "category": "preflight",
      "status": "passed",
      "startedAt": "2026-12-25T10:00:00+08:00",
      "finishedAt": "2026-12-25T10:00:02+08:00",
      "durationSeconds": 2,
      "progress": 1,
      "nodes": {
        "snc-01": {"status": "passed", "message": "SSH key auth OK (control, local)", "metrics": {}},
        "snc-02": {"status": "passed", "message": "SSH key auth OK; sudo OK (passwordless)", "metrics": {}}
      },
      "findings": []
    },
    {
      "id": "cpu",
      "name": "CPU Stress",
      "category": "cpu",
      "status": "running",
      "startedAt": "2026-12-25T10:00:03+08:00",
      "finishedAt": null,
      "durationSeconds": 3600,
      "progress": 0.51,
      "method": "stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout 1h",
      "nodes": {
        "snc-01": {
          "status": "running",
          "progress": 0.51,
          "elapsedSeconds": 1836,
          "remainingSeconds": 1764,
          "message": "CPU stress running",
          "metrics": {"cpu_busy_percent": 99.8, "compute_errors": 0, "workers": 64},
          "evidence": []
        }
      },
      "findings": []
    }
  ]
}
```

- v0.5.0 additions (schema `status.schema.json`): `nodes[].nics` (reserved and always empty since v0.7.0; addresses moved to `options.nics.<node>.<nic>`); `checks[].thresholdPercent`, `checks[].nics` (planned tested NIC names), `checks[].pairs[]` (`PairInfo`: index, nic, from, to, reverse, client, server, state, sumMbps, baselineMbps, utilizationPercent, verdict, note, command); pairwise checks report progress per NIC → node pair → direction and list all pair rows (ERROR → FAIL → WARN → SKIP → PASS ordering, failures/low bandwidth first) with node verdicts reflecting participation health.
- The full schema (field types, required fields, enums) was frozen in G2 at `docs/architecture/schemas/status.schema.json`.
- State update frequency: progress updates every ≤1s; sampled metrics every 2s (configurable); events carry a monotonically increasing `seq`.

### 5.3 Events (`GET /api/v1/events`, SSE)

```
event: state
id: 17
data: {"seq":17,"type":"check.progress","check":"cpu","node":"snc-02","progress":0.63,...}
```

- Event types: `run.started`, `check.started`, `check.progress`, `check.finished`, `run.finished`, `log`.
- Every 15s a `: heartbeat` comment line is sent; reconnecting clients can resume from seq using `Last-Event-ID` (the server keeps a ring buffer of the most recent N events). The frontend also polls `/api/v1/status` as a fallback.
- Basic Auth credentials are kept in the browser's `sessionStorage` after login and placed in the `Authorization` header (fetch); SSE uses streaming fetch (EventSource does not support custom headers).

### 5.4 Persistence

- The run directory (temporary, optionally `--work-dir`) stores the `run.json` snapshot (periodic atomic writes) and `events.jsonl` for report generation and troubleshooting; run logs/reports are retained after process exit, while the temporary run directory is cleaned by default (`--keep-work-dir` keeps it).
- The `snc` copy and temporary files on remote nodes are cleaned up at the end.

---

## 6. Multi-Node Execution Model (`pkg/node`, `pkg/runner`)

### 6.1 Node Resolution

- The node list is **provided only via `--config nodes.yaml`** (D-32: `-N` was removed); entries are IPs or hostnames, optionally in `user@host` form (P-15), with `name` defaulting to the address.
- Without `--config`: control node only (local single node, D-32).
- The control node is automatically added to the list (`role: control`): entries marked `role: control` in the list execute locally (LocalExecutor); if none is marked, the local machine is automatically added by `hostname` and deduplicated.
- v0.5.0 adds per-NIC addresses: each node entry may define `nics: {eth0: 10.0.0.11, eth1: 10.1.0.11}`; NIC names must be non-empty and values valid IP addresses or IP/CIDR prefixes (CIDR selects same-subnet/cross-device pairs; no prefix defaults to `/24` IPv4 / `/64` IPv6). NIC names accept bond/VLAN/veth forms such as `bond0`, `eth0.3100`, `eth0@if7`. When `iperf2` is enabled, the control node must be explicitly configured with a reachable address (an auto-added control node at `127.0.0.1` is rejected by the pairwise plan).
- Validation: empty list, duplicate node, invalid address, invalid NIC name/address → argument error (exit code 2).

### 6.2 Executor Abstraction

```go
package node

type Executor interface {
    Name() string
    Run(ctx context.Context, argv []string, opts RunOptions) (Result, error)
    Start(ctx context.Context, argv []string, opts RunOptions, onLine func(string)) (Handle, error)
    Copy(ctx context.Context, localPath, remotePath string, mode fs.FileMode) error
    Close() error
}

type Result struct {
    ExitCode int
    Stdout   string
    Stderr   string
    Duration time.Duration
}
```

- `LocalExecutor`: runs directly via `os/exec` (the control node itself).
- `SSHExecutor`: based on `golang.org/x/crypto/ssh`; one persistent connection per node (reused), commands use new sessions; supports `SSH_AUTH_SOCK` agent and `--ssh-key` (defaults to trying `~/.ssh/id_ed25519`, `id_rsa`, `id_ecdsa`); host key verification defaults to `accept-new` (recorded to `~/.ssh/known_hosts` on first connect, mismatch fails), can be set to `strict`; `--ssh-user` (default root or `$USER`), `--ssh-port` (default 22). **v1 does not parse Host aliases from `~/.ssh/config`** (recorded as a known limitation; use `user@host` and explicit parameters when needed).
- **sudo** (D-26): when run as a non-root user, `Executor` automatically prefixes commands requiring privileges with `sudo -n`; explicitly marked by `RunOptions{Sudo: bool}`. All commands are passed as argv, avoiding shell concatenation.
- **Interactive sudo password** (D-26): preflight first tries `sudo -n true`; if that fails and stdin is a terminal, it prompts for the password via TUI/terminal (echo off, kept only in process memory; optionally "use the same password for all nodes"). Credentials are verified with `sudo -S -p '' -v` (password passed via SSH session stdin, one line at a time); once cached (sudo timestamp), subsequent privileged commands still run with `sudo -n`; the password never enters argv, environment variables, logs, reports, or history files. Non-interactive environments (no TTY/CI) do not prompt but FAIL directly and prompt to configure NOPASSWD.
- **Distribution**: after preflight passes, `Copy` writes the current executable (or the one specified by `--binary`) to the remote `/tmp/snc-<version>-<runId>/snc` (directory 0700, file 0755) and verifies sha256; when `snc` is given a node via `--target`, it can simply "send commands" (no re-orchestration remotely).
- **Cleanup**: each remote process starts in its own process group (`setsid` or equivalent `SysProcAttr`); on cancellation, `kill -TERM -<pgid>`, then after a 5s grace period `kill -KILL`; the temporary directory is deleted at run end. `snc` itself performs the same cleanup flow on SIGINT/SIGTERM.
- Disconnection handling: an interrupted SSH connection is treated as check ERROR for that node (no reconnect/retry for long stress tests; only limited retries for preflight/short commands).

### 6.3 Run Flow (sequence)

```
1. Parse args → load scenario (built-in/file) → merge criteria (plugin defaults < scenario < user)
2. Validate --yes (required for stress-type checks); build RunPlan (nodes, checks, durations, commands, dependencies)
3. Initialize state, TUI (if TTY), API/Web (if --web; configure auth before starting)
4. Preflight check (Node Connectivity):
      a. Per-node SSH key authentication (failure → check FAIL, abort, exit code 2)
      b. root? Otherwise sudo -n true; on failure and stdin is a TTY → prompt for sudo password (masked, memory only, reusable across all nodes),
         verify and cache via `sudo -S -p '' -v` (password via SSH stdin); non-interactive → FAIL and prompt for NOPASSWD;
         verification failure → FAIL, abort
      c. Copy snc and verify; control node verifies locally
      d. External plugin distribution: distribute `snc-plugin-*` per node platform and verify sha256 (control node uses local cache path); missing/unsupported platform → fail, exit 2
      e. Dependency check: missing and installation not permitted → fail and prompt `snc deps check/install`
5. For each enabled check (scenario order, serial):
      a. state: check running (nodes running)
      b. If the plugin implements PairwiseExecutor (iperf2): build PairPlan; start pair servers on all nodes in parallel; wait ready; probe initiator ethtool speed; run directed client tests serially (nodes.yaml order, forward + reverse, per NIC); emit per-pair progress/metrics; stop all servers; aggregate pair findings → check verdict
      c. Otherwise (CPU/memory/connectivity): all nodes concurrently plugin.Collect → Analyze → Judge (progress/metrics/evidence written to state in real time)
      d. Aggregate node results → check status; state: check finished
6. Summary: all PASS/WARN → exit code 0; any FAIL → 1; any ERROR/interruption → 2
7. Generate Markdown report by default (or JSON with `--report-format json`), terminal summary; any FAIL/ERROR check also emits immediate failure lines to stderr (and replays them after TUI); keep Web up (until Ctrl-C, proposal P-05); exit
```

- Cancellation: SIGINT/SIGTERM → cancel ctx → clean up remote processes → write partial report (with cancelled status) → exit code 2.
- During stress tests, `--web` and TUI read snapshots concurrently and safely.
- Exit code mapping is implemented in one place in `pkg/report`; the TUI/Web "verdict" and the process exit code come from the same RunResult.

### 6.4 Pairwise Network Scheduling Model (v0.5.0 iperf2; RDMA reserved)

- **Runner-central orchestration (scheme B, D-67)**: the runner owns the pairwise schedule. When an iperf2 check starts it starts `iperf -i1 -s` servers on **all nodes in parallel** via the plugin `server` operation, waits for each server's `ready` event (bounded), probes the initiator's `ethtool <nic>` negotiated speed (or uses the configured baseline override), then runs the plan's directed tests **serially** (one client at a time, globally). In `same-device` mode (default) tests are per NIC, `i < j`, forward then reverse; in `cross-device` mode (`pairMode: cross-device`) only different-NIC/different-subnet pairs are generated, each forward then reverse. All servers stay alive across the whole check and are stopped at the end (also on error/interrupt). No coordination port is used; the iperf port must be free on each node or server startup fails with an error.
- **Participants and control node**: all nodes, including the control node, participate. Because the auto-added control node uses `127.0.0.1`, an explicit `role: control` node with a reachable address is required when iperf2 is enabled; every tested node needs `nics.<nic>` addresses (IP or IP/CIDR). `same-device` requires matching NIC names and subnets on both nodes; `cross-device` pairs only different NIC names with different subnets. Fewer than 2 nodes or no valid pair is a configuration error (exit 2).
- **Timeout and progress**: check timeout is extended to `sum(directed tests) × per-direction duration + startup/cleanup buffer (~3 min per NIC)`; progress is reported as NIC → node pair → direction (done/total), with elapsed/remaining and current command/baseline. `--duration`/profile duration sets the per-direction duration; no separate duration flag.
- **NIC/baseline/verdict**: the initiator's negotiated speed (or explicit `baselineMbps`) is the baseline (Mb/s; Gb/s converted); utilization = iperf SUM bandwidth / baseline × 100; exactly `thresholdPercent` (default 90) passes; below → FAIL (all remaining tests still run), invalid/missing ethtool Speed → SKIP with retest note, command/timeout/server error → ERROR. Results are sorted ERROR → FAIL → WARN → SKIP → PASS (failures/low bandwidth first); node verdicts reflect participation health and remain PASS for completed nodes even if a pair fails.
- **State/report/UI**: `checks[].pairs[]` (including `clientNIC`/`serverNIC`), `thresholdPercent`, and `nics` carry the matrix to the report, Web console and TUI (`IPERF2 RESULTS` table). v0.7.0 keeps `nodes[].nics` in the schema/report only for backward compatibility but always leaves it empty; Web/TUI hide the node NIC row and Markdown shows `-`. `snc check --check-param` accepts JSON object/array values (for example a nested `options.nics` map). RDMA remains reserved for a future version with the same pairwise framework.

---

## 7. Scenarios and Judgement

### 7.1 Scenario YAML (example `scenarios/example/scenario.yaml` in the standalone scenario repository `server-node-scenarios`)

```yaml
apiVersion: snc/v1
kind: Scenario
metadata:
  name: example
  version: 1.0.0
  description: Example storage node pre-deployment hardware check
  minSncVersion: v0.1.0
spec:
  defaultProfile: fast
  profiles:
    fast:    { defaultDuration: 1h }
    durable: { defaultDuration: 24h }
  checks:
    - name: connectivity
      plugin: connectivity          # framework built-in (SSH/sudo/distribution)
      enabled: true
    - name: cpu
      plugin: stress-ng-cpu
      enabled: true
      profiles:
        fast:    { duration: 1h }
        durable: { duration: 24h }
    - name: memory
      plugin: stress-ng-mem
      enabled: true
      options:
        targetPercent: 80
      profiles:
        fast:    { duration: 1h }
        durable: { duration: 24h }
    # ---- planned for v2 (disabled in v1) ----
    - name: system-disk
      plugin: sysdisk
      enabled: false
    - name: data-disk
      plugin: datadisk
      enabled: false
    # iperf2 (v0.5.0): disabled by default; enable with --check-param iperf2.enabled=true
    - name: iperf2
      plugin: iperf2
      enabled: false
      profiles:
        fast:    { duration: 1m }
        durable: { duration: 5m }
      options:
        nics:                     # node -> NIC -> address (IP or IP/CIDR); required
          node-a: { eth0: 10.0.0.11, eth1: 10.1.0.11 }
          node-b: { eth0: 10.0.0.12, eth1: 10.1.0.12 }
        pairMode: same-device      # or cross-device
        port: 5001
        streams: 32
        thresholdPercent: 90
        mode: full-mesh-serial
    # rdma reserved: options.devices: {node-a: [mlx5_0], ...}
```

- Scenario repository structure: `catalog.yaml` (scenario index: name / version / description / minSncVersion / path) + `scenarios/<name>/scenario.yaml` + `criteria-default.yaml` + `README.md` + `README.zh-CN.md` (see `cli-reference.md` §8). Default repository `github.com/taylor840326/server-node-scenarios`, overridable via `SNC_SCENARIO_REPO`.
- Scenario loading (no built-in scenarios): a value containing `/` or `.yaml` is treated as a file path; otherwise resolve in order `--scenario-dir` → `$SNC_SCENARIO_DIR` → `./scenarios` → `~/.config/snc/scenarios` (the default target of `snc scenarios pull`). After loading, perform schema validation (unknown fields are errors) and `minSncVersion` validation.
- **Scenario → plugin → dependency**: `checks[].plugin` only references plugin names; plugins (since v0.3.0, external binaries from the catalog of a registered plugin repository, see §4.3) declare dependencies via `Descriptor`; `snc deps check|install --scenario <name>` derives the dependency list along this chain; `deps` does not distinguish profiles.
- Checks with `enabled: false` **do not appear** in state snapshots, to avoid misleading progress and statistics; planned items are described in documentation/scenario references.

### 7.2 Criteria YAML (example `scenarios/example/criteria-default.yaml` in the scenario repository)

```yaml
apiVersion: snc/v1
kind: Criteria
metadata:
  name: example-default
spec:
  checks:
    cpu:
      rules:
        - metric: compute_errors
          op: "=="
          value: 0
          severity: fail
        - metric: cpu_busy_percent
          op: ">="
          value: 95
          severity: warn
        - metric: exit_code
          op: "=="
          value: 0
          severity: fail
      missing: error            # verdict ERROR when a required metric is missing
    memory:
      rules:
        - metric: compute_errors
          op: "=="
          value: 0
          severity: fail
        - metric: peak_mem_percent
          op: ">="
          value: 90
          severity: fail
        - metric: oom_events
          op: "=="
          value: 0
          severity: fail
      missing: error
```

### 7.3 Rules Engine (`pkg/criteria`)

- Structure: `Criteria.Checks[checkID].Rules []Rule{Metric, Op, Value, Values, Severity, Message, Unit}`; operators `== != > >= < <= in not_in between`.
- Merging: starting from plugin built-in default rules → overridden by scenario `criteria` section (keyed by metric) → overridden by user `--criteria`; each result's `RuleFrom` records the source; multiple rules for the same metric are aggregated by severity.
- Judging: each rule produces a Finding; aggregation is `ERROR > FAIL > WARN > PASS`; metrics without configured rules are only recorded and do not participate in judging (unless the plugin has a custom Judge).
- Missing metric: `missing: error` (default); can be set to `warn` / `ignore`.
- The rules engine outputs pure data (`[]Finding`), reused directly by reports and UI.

### 7.4 First-Version Check Definitions (proposal; to be frozen after hardware-engineer verifies on OrbStack)

| Check | Collect | Analyze/Judge (default rules) |
|---|---|---|
| connectivity | SSH key authentication + sudo (passwordless `sudo -n` or interactive password `sudo -S -v`) + distribution verification (per node) | Any node failure → FAIL (run aborts) |
| cpu | Per node: `stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout <dur>`; sample `/proc/stat`; parse failure counts from exit code/output | `exit_code == 0`; `compute_errors == 0`; `cpu_busy_percent >= 95` (WARN); `duration_sec == expected` |
| memory | Per node: `stress-ng --vm <workers> --vm-bytes <targetBytes> --vm-keep --vm-method all --metrics-brief --timeout <dur>`; `targetBytes = targetPercent% × MemTotal`, passed as the **sum across all workers** (stress-ng 0.18.x internally does `vm_bytes /= num_instances` to split evenly among workers); default `targetPercent=80` (lowered from 90 in v0.1.2 to avoid OOM); sample `/proc/meminfo` and stress-ng process RSS | `exit_code == 0`; `compute_errors == 0`; `peak_mem_percent >= 80` (default FAIL threshold); `oom_events == 0` |
| iperf2 (v0.5.0; v1.6 extensions) | All nodes run `iperf -i1 -s` servers (plugin `server` op); serial clients `iperf -c <serverAddr> -B <clientAddr> -i 1 -t <dur> -P <streams> -p <port> -f m` with `-R` for reverse; `pairMode: same-device` (default, same NIC/same subnet) or `cross-device` (different NIC and different subnet); initiator `ethtool <nic>` (parent fallback for VLAN/veth) or `baselineMbps` baseline; parse iperf SUM bandwidth | PASS if SUM/baseline ≥ `thresholdPercent` (default 90; exactly 90 passes); FAIL below (all remaining tests continue); SKIP when ethtool Speed invalid/missing and no baseline override (retest note); ERROR on command/server/timeout failure or invalid/no pair; metrics pairs_total/passed/failed/skipped/error |

> Note: `stress-ng`'s percentage semantics, error-count output format, and exit codes differ across versions; G3 first performs version detection and command calibration (expected 0.17/0.18 series), and writes the calibration results into plugin default criteria and documentation.

---

## 8. State API and Web (`pkg/api`, `pkg/web`)

### 8.1 HTTP Server

- Enabled by: `--web`; default listen `127.0.0.1:8787` (changeable via `--web-addr`). `--web-addr 0.0.0.0:8787` means the user explicitly takes on the exposure risk.
- Authentication: HTTP Basic Auth; username `--web-user` (default `admin`), password `--web-password` or `SNC_WEB_PASSWORD`, otherwise a random password (16 chars) is generated at startup and printed once (not written to reports/log files); comparison uses `subtle.ConstantTimeCompare`. `/api/v1/healthz` is unauthenticated.
- Routes:
  - `GET /`, `GET /assets/*` — embedded static single page
  - `GET /api/v1/status` — snapshot
  - `GET /api/v1/events` — SSE event stream
  - `GET /api/v1/healthz` — liveness
  - `GET /api/v1/report` — downloadable JSON report after finish (optional, to be decided in G2)
- Response headers: `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'`.
- Graceful server shutdown: kept up after the run ends (until Ctrl-C) or `--web-exit-on-finish` (decided in G2; default keeps it up per P-05).

### 8.2 Single-Page Web (visual baseline: `design/demo/index.html`)

- Pure static assets (HTML/CSS/JS, native ES modules, no framework CDN), embedded into `snc` via `go:embed`; the frontend consumes `/api/v1/status` + `/api/v1/events` directly, **using the same data structures and visual language as the Demo**.
- Page structure:
  - Top bar: brand, run metadata (scenario, profile), connection status, export JSON;
  - Overview: overall progress ring, checks completed, nodes online, compute errors, elapsed/remaining time;
  - Scenario coverage bar: current scenario checks (v1 enables CPU/memory; planned items marked Planned);
  - Left node cards: node name/address/role/CPU/memory/current status and progress;
  - Main area: check list (method, profile, node, status, elapsed) + current check details (command, progress bar, metric blocks, per-node progress);
  - Right column: activity log, run info;
  - Finished state: verdict banner (ALL CHECKS PASSED / FAILED / ERROR), health score, export report entry;
  - Login: browser-native Basic Auth dialog or in-page login box (decided in G2).
- Accessibility: color is not the only status indicator (icon + text); `prefers-reduced-motion` degradation; responsive (≥1280 three columns, <1100 two columns, <760 single column).
- Values in the Demo are mock data for demonstration; interactions (pause, fast-forward, mode switch, export) are only for reviewing visuals and information architecture, and do not represent the final feature scope.

### 8.3 TUI (`pkg/tui`)

- `bubbletea` + `lipgloss`; English UI; multicolor status (PASS green / FAIL red / WARN yellow / RUNNING blue-cyan / PENDING gray).
- Views: Header (run/scenario/profile/duration) → overall progress bar → current check (command, progress, timing) → node status table → check results table → bottom event/error line.
- Keys: `q`/Ctrl-C cancel (requires confirmation), `l` toggle log, `?` help. Non-TTY environment: line-by-line plain text output (with status prefix), still pipeable.
- Shares the `state` event subscription with Web/API; the TUI does not block the runner.

---

## 9. Dependency Management and Tool Distribution (`pkg/deps`)

### 9.1 Dependency Manifest

- Plugins declare tools via `Descriptor.Requirements` (name/minimum version/platform); concrete installation specs come from the `manifest.json` of the repository the plugin belongs to (since v0.4.0, ADR-015): tool name, version, `repo`, `releaseTag`, GitHub Release asset names for `linux/amd64`/`linux/arm64`, sha256, apt/dnf package names, EPEL requirement, plus optional `paths`/`versionArgs`/`versionPattern`. The main repository no longer embeds `tools/manifest.json`.
- **Dependency set source (D-23)**: `--scenario <name>` → scenario YAML → items with `enabled: true` in `checks[]` → `plugin` field yields the plugin name list → catalog of a registered plugin repository (default official repository `official`) → merge dependencies declared by each plugin (for same-named tools take the highest minimum version) → probe on target nodes. The v0.5.0 `iperf2` plugin contributes `iperf >= 2.1.0` and `ethtool`; the example scenario leaves iperf2 disabled, so `deps` includes them only when it is enabled. Unknown plugin or unknown scenario → exit 2 and prompt `snc plugins update --yes` and `snc plugins list`. Dependencies are independent of `--profile`; `deps` does not offer `--profile`; the `connectivity` preflight plugin has no external dependencies.
- **Tool spec resolution (D-60)**: for each tool dependency, `deps check|install` and `check --install-deps` obtains the spec from the cached manifest of the repository of the plugin that declares it (`deps.ToolResolver` implemented by `pluginrepo.Manager`); if two source plugin repositories give different definitions for the same tool, exit 2 and name the repositories (identical definitions are merged); with no manifest entry, it can still probe PATH and fall back to apt/dnf.
- Probing (D-62): probe absolute paths in `paths` order (`versionArgs`, default `--version`; `versionPattern` regex extracts version, capture group 1 preferred); if not found, look up PATH by tool name; if the executable exists but its version cannot be parsed and `minVersion` is declared, status is `unknown`, `deps install` refuses to install and reports an error (does not overwrite the existing executable), `deps check` counts it as errors and exits 2; cache per-node probe results; `--json` outputs structured results (including `path`).
- Commands (node scope same as `snc check`: `--config nodes.yaml` / control node auto-added and deduplicated; without `--config`, control node only; `deps` has no `--profile`, `install` requires `--yes` — D-32, D-35):
  - `snc deps check --scenario example --config nodes.yaml` (read-only; exit codes 0/1/2)
  - `snc deps install --scenario example --config nodes.yaml --yes` (default `/usr/local/bin`, changeable via `--install-dir`; `--dry-run` / `--force` / `--deps-source auto|github|apt|dnf`)

### 9.2 Installation Strategy

```
1. If the manifest.json of the owning plugin repository pins a GitHub Release asset suitable for linux/<arch> for the tool (repo/releaseTag/assets/sha256 complete):
     download → verify sha256 → extract (if compressed) → atomically install to <install-dir>/<tool> → version check
2. Otherwise (or forced with --source apt|dnf): fall back by distribution
   Ubuntu: sudo env DEBIAN_FRONTEND=noninteractive HTTP_PROXY=... HTTPS_PROXY=... apt-get update? (default no update, optional) && apt-get install -y <pkg>
   RHEL/CentOS/Rocky: sudo ... dnf install -y epel-release if needed; sudo ... dnf install -y <pkg>
3. Failure: clear error (network/proxy/package missing/permission), never silent.
```

- Proxy: Go downloads use `http.ProxyFromEnvironment` (reading `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`, case-insensitive); when invoking apt/dnf, explicitly pass `HTTP_PROXY`/`HTTPS_PROXY`/`http_proxy`/`https_proxy`/`NO_PROXY` via `sudo env KEY=VALUE ...` (avoiding sudo clearing the environment).
- Safety: sha256 always verified; downloads over HTTPS; temp files 0600/0700; atomic replacement; print commands to be executed; `--dry-run` only prints; `--force` reinstalls.
- Version policy: manifest pins the version; `snc deps install` by default does not upgrade nodes that already satisfy the minimum version; installation is refused when version status is `unknown`.
- Safety/source: tool assets only support GitHub Release downloads (`https://github.com/<repo>/releases/download/<releaseTag>/<asset>`); private repositories use `GITHUB_TOKEN`/`tokenEnv`; local plugin repository fixtures cache the manifest but do not support `file://` tool downloads (D-63).
- Default path: `/usr/local/bin` (D-12 user requirement).

### 9.3 Tool Build and GitHub Hosting

- Repository `server-node-checker` (GitHub account `taylor840326`):
  - `ci.yml`: `golangci-lint`, `go test ./... -race`, `go build` (linux/amd64, linux/arm64, `CGO_ENABLED=0`), schema validation, frontend asset build check.
  - `release.yml`: triggered by `v*` tags, builds `snc-linux-amd64`, `snc-linux-arm64`, generates `SHA256SUMS`, creates a GitHub Release with bilingual release notes.
  - the plugin repository `server-node-checker-plugins` hosts manually triggered tool workflows on GitHub-hosted runners (`ubuntu-latest`, `ubuntu-24.04-arm`): `tools-release.yml` builds static `stress-ng` (`scripts/build-stress-ng.sh`) into `tools-stress-ng-<ver>` (assets `stress-ng-linux-{amd64,arm64}` + `SHA256SUMS`); `tools-release-iperf2-ethtool.yml` builds static iperf2 and ethtool (`scripts/build-iperf2.sh`, `scripts/build-ethtool.sh`), publishes separate `tools-iperf2-<ver>` (assets `iperf2-linux-{amd64,arm64}`) and `tools-ethtool-<ver>` (assets `ethtool-linux-{amd64,arm64}`) releases with `SHA256SUMS`, validates static linking, versions and loopback operation, and backfills `releaseTag`/assets/sha256 in `manifest.json` at that repository's root. `snc` prefers these static assets for iperf/ethtool and falls back to apt/dnf when unavailable; the old `tools-stress-ng-0.18.07` Release in the main repository is kept read-only for compatibility with v0.3.0 binaries (D-61).
- arm64 runner: availability of GitHub-hosted `ubuntu-24.04-arm` is verified before G2; if unavailable, cross-compile with `ubuntu-latest` (QEMU verification if needed).
- stress-ng static build risk: requires static linking in a container (musl or glibc-static), trimming optional libraries one by one; if constrained, tool releases only provide x86_64 static packages, with arm64 going through apt/dnf (Ubuntu arm64 official sources include stress-ng). This risk is registered in §13.

---

## 10. Security Design

| Aspect | Measures |
|---|---|
| SSH | Public-key authentication only; host key verification (`accept-new`/`strict`); does not reuse the user's plaintext password; does not modify user SSH configuration |
| Privileges | Preflight explicitly verifies `sudo -n` (or, after interactive password entry, `sudo -S -p '' -v` verification and caching); least privilege (sudo only for stress test/install commands); `snc` itself can run as non-root (root can also execute directly) |
| sudo password (D-26) | Kept only in process memory; passed over SSH stdin to `sudo -S -p ''`; echo off; never written to argv / environment variables / logs / reports / history; no fallback in non-interactive environments; does not pass passwords via command-line arguments |
| Command execution | argv array arguments, no shell string concatenation; remote temp directory 0700; binary sha256 verification |
| External tool manifest (v0.4.0) | Manifest is fetched and verified with the plugin repository (`manifest.json`); assets may only download from GitHub Release, verifying repo/releaseTag/asset name/64-char lowercase sha256; no embedded manifest fallback; local repositories do not support file:// tool downloads; private repository tokens are used only for download and never written to disk |
| Web/API | 127.0.0.1 by default; Basic Auth constant-time comparison; security response headers; no external resources; passwords not written to logs/reports |
| Data | Reports contain no passwords/keys; logs are redacted; crashes do not leak environment variables |
| Misoperation | Stress tests require `--yes`; v1 does not write to disk; conservative defaults; Ctrl-C cleans up remote processes |
| Cleanup (FR-16) | Only deletes this tool's own artifacts registered in the ledger and verified (including plugin binaries/catalog); path blacklist/home-directory sensitive-directory protection, never deletes symlinks; modified files are kept (deleted only with `--force`), files that existed before generation are never auto-deleted; system packages and `known_hosts` are never cleaned; deletion requires `--yes` (without it, print plan and exit 2) |
| Supply chain | Tool assets pinned by sha256; GitHub Release assets are the sole source; CI permissions minimized (explicit `permissions`); plugin downloads and node distribution are both sha256-verified, catalog strictly validates protocol/min version/platform/hash; private repository tokens are used only during download and not passed to plugins |
| Plugins (v0.3.0) | Plugin binaries are Release assets of the standalone repository; `plugins add/update` require `--yes`; `plugins remove` deletes only registry and catalog, not downloaded binaries; plugins run as local static binaries on target nodes, receiving requests via `SNC_REQUEST_B64` and returning events via stdout NDJSON; SSH keys/sudo passwords/tokens are not exposed to plugins; plugin output is strictly validated (invalid output/crash → ERROR, exit 2) |

- v0.5.0 pairwise execution: iperf/ethtool commands are passed as argv (no shell interpolation); `ethtool` runs with sudo when needed and only reads speed; iperf servers bind the configured port only during the check and are stopped on completion/error/interrupt; explicit control node/NIC address validation prevents accidental loopback traffic; no coordination port or new daemon is introduced.

### 10.1 Artifact Ledger and `snc clean` (v0.2.0 increment, ADR-013)

- **Ledger**: `pkg/artifacts` maintains `$XDG_STATE_HOME/snc/artifacts.json` (default `~/.local/state/snc/artifacts.json`), schema `{schemaVersion:"1", entries:[...]}`; entry fields `type(report|log|scenario|remote-dir|tool) / path / root / node / address / user / port / local / runId / createdAt / sha256 / size / existedBefore`. After each write/append/fetch/install, upsert (keyed by `type+path+node`, keeping the first `createdAt`); local files record sha256 after write, remote entries record binary sha256 or empty; file lock prevents concurrent writes.
- **Registration points**:
  - `pkg/app`: Markdown/JSON report of `check` (the real path resolved from `--output`; Markdown default since v1.6) and `--log-file` logs (record whether it already existed before writing → `existedBefore`);
  - `snc scenarios pull`: `catalog.yaml` and each scenario file (`root` is the scenario directory);
  - `pkg/deps/install.go`: new installation via GitHub asset path → `InstallAction{Path, ExistedBefore}`; after `app.DepsInstall` and `runner` preflight installation succeed, register `tool` (only when `existedBefore=false`; apt/dnf are not registered and never uninstalled);
  - `pkg/runner`: worker distribution directory `/tmp/snc-<version>-<runId>` (register `remote-dir` after success; remove the entry when normal end/interruption cleanup succeeds; keep on failure for the next `clean --remote`).
- **`snc clean` (`pkg/app/clean.go`)**:
  - Default categories = reports+logs+scenarios+plugins+temp (D-54); `--plugins` can be specified alone or alongside the default cleanup; `--tools` explicit; `--remote` requires `--config` and `--config` is accepted only with `--remote`; `--reports/--logs/--scenarios/--plugins/--temp` are individually selectable.
  - Pre-deletion verification: path safety (reject `/`, the home directory itself and `~/.ssh`/`~/.gnupg`, system directories `/etc` `/usr` `/var` `/opt` `/boot` etc.; `os.TempDir()` and ordinary subpaths under the home directory are allowed; symlinks are not deleted), file sha256 (mismatch → `kept modified`, deleted only with `--force`), `existedBefore` never deleted; scenario directories are reclaimed only when empty (up to `~/.config/snc`); tools are deleted only when sha256 matches (local uses plain `rm` first, sudo on failure; same for remote); remote directories must strictly match `/tmp/snc-<version>-<runId>` and pass an in-process use check; active/undeterminable ones are skipped.
  - Legacy artifact scan (no ledger): `snc-*.md` in the current directory with the `<!-- snc-report schema=1 run=... -->` marker, or `snc-*.json` with `tool.name=="server-node-checker"`; parseable `catalog.yaml` in the default scenario directory with matching `name`/`version`; strictly named old directories/temp files in the default temp directory (must pass mtime/in-use checks).
  - Output: text + `--json {schemaVersion:"1",dryRun,removed,kept,errors,summary:{removed,kept,errors}}`; exit codes 0 all succeeded/nothing to clean, 1 some kept/failed, 2 usage or execution error; missing `--yes` prints the plan then exits 2; after the ledger becomes empty, delete the ledger file and empty directories.

---

## 11. Error Handling, Logging, and Exit Codes

- Error layers:
  - **Usage/Config**: argument, scenario/criteria parsing failures → exit code 2, exit immediately and print usage hint;
  - **Preflight**: SSH auth, sudo, distribution, missing dependencies → check FAIL/ERROR, abort, exit code 2;
  - **Check**: plugin returns FAIL (not passed) → exit code 1; returns error (execution exception/unreachable/timeout) → exit code 2;
  - **Interrupt**: SIGINT/SIGTERM → after cleanup write partial report, exit code 2 (or 130, to be decided in G2);
- Logging: structured (zerolog/slog optional, leaning toward the `log/slog` standard library to reduce dependencies); `--log-file` optional; terminal logs are separated from the TUI (when the TUI is open, logs go to file/event stream without breaking the interface).
- Error message requirements: identify node, command, cause, recommended action (e.g., when stress-ng is missing, show `snc deps install ...` and `--install-deps --yes` hints).
- All returned errors carry context (`fmt.Errorf("node %s: %w", ...)`); no panics (plugin panics are recovered in the runner and converted to ERROR).
- Cleanup command `snc clean`: 0 all deletions succeeded or nothing to clean; 1 some kept (modified/unsafe path/active, etc.) or deletion failed; 2 usage error (missing `--yes`, `--remote` missing `--config`) or SSH/config error.
- Plugin repository commands: `plugins add/update/remove/list` 0 success; `plugins add/update/remove` 1 repository missing/duplicate registration/unknown plugin; 2 usage error (including `add`/`update` missing `--yes`), network/download/sha256 verification failure, invalid catalog or incompatible protocol/version. `check`/`deps` referencing an unknown plugin or a plugin lacking a platform asset → 2.

---

## 12. Testing Strategy

| Layer | Method | Coverage |
|---|---|---|
| Unit tests | `go test ./...`; pure Go, no external tools | criteria rules engine (operators/merging/missing), scenario/criteria parsing and validation, state snapshots and events, plugin Conformance, report schema and exit codes, deps version parsing, node argv construction/sudo prefix |
| Result parsing tests | Fixed stdout/stderr samples (stress-ng outputs across versions) | Error count parsing, metrics parsing |
| HTTP tests | `httptest` | Basic Auth 401/200, state snapshot, SSE events, security headers |
| Frontend tests | Build-time schema validation (demo aligned with status schema); manual browser verification | Login, real-time refresh, finished state, responsiveness |
| Integration (OrbStack) | `tests/e2e/` scripts: create 2–3 Linux machines (Ubuntu 22.04/24.04/26.04, Rocky/CentOS as applicable), configure passwordless SSH + sudo (including one node where a normal user's sudo requires a password), run a real `snc check` with shortened duration (minutes) | SSH preflight (success/failure/interactive password), binary distribution, multi-node CPU/memory checks, cancellation cleanup, Web/API, dependency install (apt), exit codes |
| CI | GitHub Actions | lint, unit tests (including race), cross-compile amd64/arm64, schema validation, single-node e2e (ubuntu-latest) |
| Release verification | Download Release assets, sha256 verification, `file` static-linking check | Dual architecture |
| Cleanup verification | Unit tests + OrbStack e2e | Ledger read/write/corruption/lock, path protection, modified file retention and `--force`, `existedBefore` never deleted, legacy artifact scan, JSON/exit codes; local report/log/scenario/plugin/tool cleanup and two-node remote directory cleanup |
| Plugin repository verification | Unit tests + standalone plugin repository CI + OrbStack e2e (local plugin repository fixture) | Registry defaults/add/remove, catalog validation (protocol/platform/sha256), `plugins add/update/remove/list`, `--yes` confirmation, multi-repository conflicts, node-local distribution and sha256 verification, external connectivity/cpu/memory execution on single/multiple nodes, `clean` cleaning plugins by default |
| iperf2 / v1.6 verification (working tree) | Unit tests (`pkg/plugin/ethtool_test.go`, `pkg/plugin/pair_test.go`, `pkg/runner/pair_cross_test.go`, `pkg/report/report_test.go`, `pkg/app/clean_test.go`, `pkg/cli/cli_test.go`) + plugin tests (`server-node-checker-plugins/plugins/iperf2/iperf2_test.go`) | Markdown default report/JSON format flag/clean marker, failure lines stderr/TUI replay/quiet, NIC name forms & CIDR parsing, cross-device pair matrix & validations, baselineMbps override, ethtool parent fallback |

- Test doubles: fake `node.Executor` (injectable delay, output, failure, ctx cancellation) for framework/plugin unit tests; stress-ng is verified with the real tool in e2e.
- Coverage target: core packages ≥ 70% (proposal P-12).
- 24h profile: verified via the same code path with shortened timeouts; real 24h runs are marked "unverified/pending real hardware" in the delivery notes.

---

## 13. Risk Register

| ID | Risk | Impact | Mitigation |
|---|---|---|---|
| R-01 | Static building of stress-ng (musl/glibc) requires complex dependency trimming; arm64 static package may fail | Dependency installation chain is limited | Verify first; on failure, the tool repository only releases for available architectures and the rest go through apt/dnf (available in official Ubuntu/RHEL sources) |
| R-02 | stress-ng memory 80% semantics combined with multiple workers may cause OOM | Node anomaly/false verdict | G3 calibrates command and worker count on OrbStack; v0.1.2 lowers default target/threshold from 90% to 80% to retain kernel headroom; OOM event monitoring as verdict evidence |
| R-03 | "Compute error" determination depends on stress-ng output format, which differs across versions | Misjudgement | Version detection + sample parsing tests + plugin declares minimum version; raw output retained as evidence |
| R-04 | Normal user `sudo` requires a password (non-NOPASSWD) | Interactive runs can continue; non-interactive preflight fails | Interactive password entry (masked, memory only, reusable for all nodes, passed via stdin to `sudo -S`); non-interactive environments get a NOPASSWD hint; e2e covers interactive success and failure paths (D-26) |
| R-05 | SSH jitter during 24h long runs | Node ERROR | Reconnect is only used for status queries; if the stress connection drops, mark ERROR (never falsely PASS); verdict and evidence remain traceable |
| R-06 | Package name/EPEL availability changes on new distributions (Ubuntu 26.04, RHEL 10) | Installation failure | Runtime probing and hints for dependency installation; e2e matrix coverage; documentation lists known sources |
| R-07 | Local OrbStack is arm64; amd64 integration verification needs QEMU or CI | Incomplete verification | Logic unit tests and cross-compilation fully cover it; amd64 e2e is delegated to GitHub Actions |
| R-08 | GitHub-hosted arm64 runner availability/quota | Build failure | Verify before G2; cross-compilation as fallback |
| R-09 | Pure Go SSH does not parse `~/.ssh/config`, inconsistent with user habits | Usability | Provide `--ssh-user/--ssh-key/--ssh-port` and `user@host`; document it; future versions may parse config |
| R-10 | Web Basic Auth over plaintext HTTP is only suitable for localhost/trusted networks | Security | 127.0.0.1 only by default; documentation warns that remote exposure requires adding a TLS reverse proxy |
| R-11 | 24h real-time progress/SSE long connections and browser memory | Frontend stability | Event ring buffer, snapshot polling fallback, frontend retains only the most recent N log lines |
| R-12 | Different sudo passwords across nodes / password entry unavailable in non-interactive sessions | Preflight failure | Prompt for per-node entry or configure NOPASSWD; explicit error in non-interactive environments |
| R-13 | `snc clean` mistakenly deletes user files/system files | Data loss | Ledger + sha256 verification, `existedBefore` never deleted, modified files kept (deleted only with `--force`), path blacklist/home-directory sensitive-directory rejection, no symlink deletion, apt/dnf and `known_hosts` never touched, `--yes` confirmation + dry-run; covered by e2e/unit tests |
| R-14 | External plugin supply-chain/compatibility risks (tampered plugin binaries, protocol version drift, missing platform assets, unreachable repositories) | Untrustworthy check results or run failure | sha256 verified on both download and node distribution; catalog strictly validates `protocolVersion`/`minSncVersion`/platform/hash; same-name conflicts across repositories error; `add/update` writes atomically and preserves old cache; requires `--yes`; plugins released with standalone repository CI + checksums |

---

## 14. Milestones and Phase Deliverables

| Phase | Deliverable | Status |
|---|---|---|
| G0 Requirements confirmation | Requirements analysis (this repository `docs/product/requirements-analysis.md` v0.4) + frontend Demo + user confirmation | **Completed** (§10 confirmation record) |
| G1 Architecture review | This document + ADR + risk register + user confirmation | **Completed** (§15 confirmation record) |
| G2 Contract freeze | CLI contract (`docs/architecture/cli-reference.md` v1.0 frozen), plugin protocol v1, scenario/criteria schemas, state/API schema (`docs/architecture/schemas/status.schema.json`), error codes/exit codes | **Completed** |
| G3 Implementation | `pkg/` framework, connectivity/CPU/memory plugins, TUI, API/Web, deps, report, unit tests, shortened e2e | **Completed** (`cmd/snc` single binary, Linux amd64/arm64) |
| G4 QA sign-off | Test report, coverage, single-node/two-node e2e records, list of unverified items | **Completed** (`docs/qa/test-report.md`) |
| G5 Release | GitHub repository creation and push, CI/Release, static tool assets and checksums, scenario repository, README/user docs | **Completed** (CI/Release see Actions; `server-node-scenarios` commit `87c9611`) |
| Increment v0.2.0 (`snc clean`) | Requirements/architecture/CLI increment confirmation (D-38~D-46), `pkg/artifacts` ledger, `snc clean` implementation and unit tests, local + two-node e2e, CI/Release | **Completed** (G2 increment contract = cli-reference v1.1) |
| Increment v0.3.0 (external plugin repository) | Requirements/architecture/CLI increment confirmation (D-47~D-58), main-repository plugin split and SDK protocol v1, `pkg/pluginrepo`, `snc plugins add/update/remove/list`, standalone repository `server-node-checker-plugins` + `plugins-v*` Release, clean includes plugins by default, unit tests and local + two-node e2e, CI/Release | **Completed** (G2 increment contract = cli-reference v1.2) |
| Increment v0.4.0 (tool manifest moved into plugin repository) | Requirements/architecture/CLI increment confirmation (D-59~D-65), `plugins add/update` fetch/validate/cache manifest, `pkg/deps` resolves tools by owning plugin repository and adds `paths`/`versionArgs`/`versionPattern`/`unknown`, remove main-repository `tools/` and tool release workflow, plugin repository adds `manifest.json` + `tools-release.yml` + `tools-stress-ng-0.18.07` Release, unit tests and e2e, CI/Release | **Completed** (G2 increment contract = cli-reference v1.3) |
| Increment v0.5.0 (Ethernet iperf2 full-mesh check) | Requirements/architecture/CLI increment confirmation (D-67~D-70), plugin protocol/SDK pairwise extension, runner-central orchestration (servers, serial pairs, progress, timeout), `pkg/plugin/ethtool.go`/`pair.go`, node `nics` config, Web/TUI pair result views, plugin repository `iperf2` plugin + `plugins-v0.1.3` Release, scenario repository example 1.0.2 (`iperf2` disabled by default) + v1.0.1 Release, unit tests and e2e, CI/Release | **Completed** (G2 increment contract = cli-reference v1.4) |

> Key decision records (ADR summary; numbers and full text were completed before G2):
> - ADR-001: `pkg/` replaces `internal/` (user requirement D-01).
> - ADR-002: plugins are compile-time registered into the single binary + public protocol (D-07).
> - ADR-003: pure Go SSH (`x/crypto/ssh`) rather than invoking system ssh, for a static single binary and controllable cleanup; the cost is not parsing `~/.ssh/config`.
> - ADR-004: the control node orchestrates via SSH while itself using LocalExecutor (D-08/D-09).
> - ADR-005: run state exposed externally via immutable snapshots + monotonic event stream (shared by TUI/API/Web).
> - ADR-006: judgement uses "declarative rules engine + optional plugin custom Judge", with traceable rule sources.
> - ADR-007: dependency installation priority "GitHub precompiled static assets → apt → dnf(EPEL)".
> - ADR-008: TUI uses bubbletea/lipgloss; Web uses native static assets + go:embed, maintainable without a frontend build chain.
> - ADR-009: scenarios (including default criteria) are maintained in the standalone GitHub repository `server-node-scenarios`; `snc` does not embed scenarios and obtains them via search paths / `scenarios pull` (D-22).
> - ADR-010: `deps check|install` takes `--scenario` as entry, deriving the tool list from enabled scenario checks → plugin name → plugin-declared dependencies (D-23).
> - ADR-011: normal users are supported with interactive sudo passwords (D-26): the password is kept only in memory, passed over SSH stdin to `sudo -S -p '' -v` for verification and caching, then `sudo -n` is used afterward; non-interactive environments do not prompt and FAIL directly (the original "no interactive password support" proposal is void).
> - ADR-012: the node list is provided only via `--config nodes.yaml` (`-N` removed, D-32); duration is uniformly specified only with `--duration` (D-34); the scenario repository is public and includes built-in pull/show (D-33).
> - ADR-013: add a local artifact ledger (`pkg/artifacts`) and `snc clean`; delete only this tool's own artifacts that are traceable and verified (sha256 + path safety + `existedBefore`); system packages/`known_hosts` are never cleaned; satisfies "clean any file generated by this tool without damaging the system environment" (D-38~D-46).
> - ADR-015: the external tool manifest (`manifest.json`) is distributed and cached with the plugin repository; tool resolution follows the repository of the declaring plugin (conflicts error); the main repository removes the embedded manifest and tool release workflow, keeping only the old Release for v0.3.0 compatibility; probing supports `paths`/`versionArgs`/`versionPattern` and the `unknown` status (D-59~D-65).
> - ADR-016: pairwise network checks are scheduled centrally by the runner (scheme B) rather than by a plugin-side coordinator: the runner starts servers on all nodes in parallel, runs directed client tests serially in `nodes.yaml` order (forward then reverse, per NIC), and stops servers; the plugin binary exposes `server`/`client` operations and reports readiness via the `ready` event; no coordination port is introduced. This keeps scheduling/progress/timeout/state in one place and allows the same framework to host future pairwise checks.
- ADR-017: the v0.5.0 Ethernet check is named `iperf2`; defaults are `nic=eth0` (or `nics`), port 5001, `-P 32`, TCP only, `thresholdPercent=90` using the initiator's ethtool negotiated speed baseline; invalid/missing speed SKIP with retest note, below threshold FAIL while all tests continue, results sorted failures/low bandwidth first; the control node must be explicitly configured with a reachable address and each node must supply `nics` addresses; tool dependencies are `iperf >= 2.1.0` and `ethtool`.
- ADR-014: the `plugins` implementation is split into the standalone repository `server-node-checker-plugins`; plugins are released to its `plugins-v*` Release as precompiled static binaries + protocol v1 (stdio NDJSON, `SNC_REQUEST_B64`); `snc plugins add/update/remove/list` manage plugin repositories (default official repository `official`, registry `~/.config/snc/plugins/repos.yaml`, cache `~/.local/share/snc/plugins/`); plugins are distributed and executed locally on target nodes with double sha256 verification; `remove` does not cascade-delete binaries (cleaned by `snc clean` by default); download/update require `--yes` (D-47~D-58).
- ADR-018 (v1.6 working tree): `snc check` reports default to Markdown and keep JSON via `--report-format markdown|json`; all Markdown/JSON report fields are complete; Markdown files carry an HTML marker for `snc clean` legacy scanning; every FAIL/ERROR check emits an immediate stderr failure line and replays it after TUI (independent of `--quiet`); iperf2 accepts bond/VLAN/veth NIC names and CIDR-qualified node NIC addresses, supports optional `baselineMbps` and `pairMode: same-device|cross-device` (default same-device: same NIC + same subnet; cross-device: different NIC + different subnet), and records `clientNIC`/`serverNIC` per pair.

---

## 15. Items Pending Review and Confirmation (Architecture Level)

**The user replied "no issues" on 2026-12-25**; items 1–7 below are approved according to the approach in this document (G1 passed):

1. The plugin protocol interface shapes (`Descriptor/Collect/Analyze/Judge`, `Progress`, `Env`) follow this document; v1 does not provide plugin-custom CLI arguments.
2. Accept "pure Go SSH, not parsing `~/.ssh/config`" (R-09).
3. The state snapshot/event schema and `/api/v1/*` routes (`/status`, `/events`, `/healthz`) follow this document; no `GET /api/v1/report` is added.
4. The scenario/criteria YAML structure and rule priority follow this document (scenarios moved to a standalone repository, D-22).
5. Missing dependencies error by default + `--install-deps --yes`, and the order "GitHub assets → apt → dnf" are approved.
6. Repository `server-node-checker` hosting both source and tool Release assets proceeds as proposed.
7. The Demo's visuals and information architecture do not need adjustment before G2.

**Incorporated change**: interactive sudo password for normal users (D-26, see §5, §10, R-04, R-12, ADR-011).

**Second round of CLI confirmation (all passed, see requirements analysis §10.2)**:

8. The scenario repository `server-node-scenarios` is a **public** repository; **built-in** `scenarios list --remote` / `pull` / `show` (D-33).
9. The node list **keeps only `--config nodes.yaml`** and **removes `-N`**; without a node source, only the control node is inspected by default (D-32).
10. Duration is **uniformly specified only with `--duration`** (no per-check duration override); `deps` has no `--profile`; `deps install` requires `--yes`; `check --install-deps` is retained (D-34, D-35).
11. ♦ Suggested items were not individually rejected → treated as retained (D-36).
12. Items the user did not comment on separately proceed as proposed: Go module `github.com/taylor840326/server-node-checker`, Apache-2.0; tool Release assets in the same repository as source; P-02/P-03 command and judgement details (D-37).

**Third increment confirmation (`snc clean`, 2026-12-25, see requirements analysis §10.3)**:

13. Only `snc clean` is provided; local scope by default, `--remote` requires `--config` + SSH, `--tools` explicit; apt/dnf packages and `known_hosts` are never cleaned (D-38, D-39).
14. Accept the ledger + content verification security scan to handle legacy artifacts; modified files are kept by default, `--force` can delete registered entries; tools only delete binaries newly installed by snc and unchanged; pulled scenarios only delete unmodified files (D-40~D-43).
15. Deletion requires `--yes`; without `--yes`, print the plan and exit 2; ledger at `$XDG_STATE_HOME/snc/artifacts.json`, deleted when empty; exit codes 0/1/2 (D-44~D-46).

> CLI contract frozen version: `cli-reference.md` **v1.4** (v1.0 + `snc clean` increment + external plugin repository increment + tool manifest moved into plugin repository increment + Ethernet iperf2 check increment).

**Fourth increment confirmation (external plugin repository, 2026-12-25, see requirements analysis §10.4)**:

16. Plugin source is split into the standalone repository `server-node-checker-plugins`, plugin protocol v1 (precompiled static binaries), connectivity/cpu/memory logic unchanged; the default official repository `official` is preconfigured, and private/custom repositories can be added (D-47~D-50).
17. Plugin binaries are distributed to each target node and run locally (distributed by node platform + sha256 verified); `plugins add/update` downloads require `--yes`, `--dry-run` previews; `plugins remove` deletes only repository registration and catalog cache, not downloaded binaries (D-48, D-49, D-52).
18. Local paths: registry `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`, cache `$XDG_DATA_HOME/snc/plugins/<repo>/...`, `SNC_PLUGIN_PATH` no longer supported; default `snc clean` includes plugins (D-53, D-54).
19. Plugin repository Release convention (tag `plugins-v<version>`, dual-architecture binaries + manifest/catalog + checksums), error handling and exit codes, the same local user sharing repositories/cache (D-51, D-55~D-58).

**Fifth increment confirmation (external tool manifest moved into plugin repository, 2026-12-25, see requirements analysis §10.5)**:

20. `manifest.json` is placed at the plugin repository root and fetched/cached with `plugins add/update` (missing allowed, invalid fails); tools are resolved by the repository of the declaring plugin, conflicts error; the main repository removes `tools/` and the tool release workflow, keeping the old Release for v0.3.0 compatibility; probing adds `paths`/`versionArgs`/`versionPattern` and the `unknown` status; `plugins remove`/default `clean` clean the manifest cache (D-59~D-65).

**Seventh increment confirmation (v0.5.0 Ethernet iperf2 full-mesh check, 2026-12-26, see requirements analysis §10.7)**:

21. Checks run between all node pairs including the control node; nodes.yaml order and global serial execution; servers started on all nodes and kept alive through the check; scheme B (runner-central scheduling, no coordination port); forward + `-R`; TCP only; port 5001, `-P 32`; per-direction duration = existing check duration; v0.7.0: required `options.nics` node→NIC→address map (legacy `options.nic` and list `nics` rejected), `nodes.yaml` `nics` rejected, node NIC rows hidden in Web/TUI and `-` in Markdown; initiator ethtool negotiated speed baseline; exactly 90% PASS, below 90% continue then FAIL/report low pairs, invalid speed SKIP with retest note; explicit reachable control node and NIC addresses; timeout auto-extension and per-NIC/pair/direction progress; all pair details listed failures first; `iperf >= 2.1.0` + `ethtool` via plugin manifest (static GitHub assets preferred, apt/dnf fallback); example `iperf2` disabled by default (D-67~D-70).

**Eighth increment confirmation (v1.6 working tree, 2026-12-31)**:

22. (a) `--report-format` accepts only `markdown` (default) or `json`; Markdown includes the full report contents. (b) iperf2 NIC names accept bond/VLAN/veth forms; ethtool baseline automatically probes the parent interface, plus optional `baselineMbps` override (scalar or per-NIC map). (c) `pairMode` defaults to `same-device` (same NIC + same subnet); `cross-device` tests only different NIC names **and** different subnets, using explicit IP/CIDR (default `/24` IPv4, `/64` IPv6). (d) FAIL and ERROR checks write immediate failure lines to stderr (replayed after TUI); `--quiet` keeps failure lines; report stdout (`--output -`) stays clean.
