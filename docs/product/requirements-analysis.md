English | [简体中文](requirements-analysis.zh-CN.md)

# server-node-checker (snc) Requirements Analysis

| Item | Content |
|---|---|
| Document version | v0.9 (G0 requirements confirmed; incremental requirements for the v0.3.0 external plugin repository, the v0.4.0 external tool manifest migration into the plugin repository and the v0.5.0 Ethernet iperf2 full-mesh check confirmed; v0.1.2 plugin memory default target/threshold adjusted from 90% to 80%; CLI contract v1.4 frozen) |
| Date | 2026-12-26 |
| Status | **G0 passed** (confirmed item by item by the user on 2026-12-25: first/second rounds see §10.1–§10.2, `snc clean` increment see §10.3 D-38~D-46, external plugin repository increment see §10.4 D-47~D-58, external tool manifest migration into the plugin repository increment see §10.5 D-59~D-65, v0.5.0 iperf2 full-mesh check increment see §10.7 D-67~D-70); CLI contract `cli-reference.md` v1.4 frozen |
| Repository | `server-node-checker` (proposed, GitHub account `taylor840326`) |
| Related artifacts | Architecture design `docs/architecture/architecture.md`; CLI reference `docs/architecture/cli-reference.md`; frontend Demo `design/demo/index.html` |

> Notation convention: **[Confirmed]** = confirmed item by item by the user on 2026-12-25; **[Proposal]** = default option proposed in this document, pending user review and confirmation; **[v1]** = first-release scope; **[Reserved]** = only design/config slots retained in the first release, not implemented.

---

## 1. Background and Goals

### 1.1 Background

Before deploying servers (especially Example storage nodes), it is necessary to confirm that the hardware, kernel, network, storage and other environmental aspects meet the application's runtime requirements. Today, the checks are scattered, commands are inconsistent, and results are hard to trace. An **ALL IN ONE** pre-deployment hardware environment check command-line tool is needed: it initiates checks on other nodes from the control node and aggregates progress and results.

### 1.2 Product Goals

1. A statically compiled Linux single binary `snc` with a **framework + plugin** structure; plugins are responsible for one class of hardware checks (collect → analyze → judge).
2. The first release implements the **CPU check** and the **memory check**, each supporting **quick verification (fast)** and **durability verification (durable)** tiers, with customizable duration.
3. The first release includes a built-in **Example scenario** (planned to include CPU, memory, system disk, data disk, network; v1 enables only CPU and memory).
4. Multi-node: the control node orchestrates via SSH; `snc` is distributed by the control node; **the control node also participates in checks**.
5. Three presentation modes: **multi-color terminal TUI**, **status API**, **single-page Web** (`--web` explicitly enabled, basic authentication); the UI is uniformly in English.
6. Output a terminal summary + JSON report, with exit codes `0/1/2`.
7. Provide detection and installation capabilities for external dependencies (stress-ng, etc.): GitHub prebuilt static tools + apt/dnf fallback, support `HTTP_PROXY`/`HTTPS_PROXY`, installed to `/usr/local/bin` by default.
8. Target **Ubuntu 22.04/24.04/26.04**, **RHEL 8/9/10 + CentOS + Rocky**; **linux/amd64** and **linux/arm64**.
9. Plugin source is split into an independent GitHub repository `server-node-checker-plugins`; `snc` manages plugins through plugin repositories (official default + addable private/custom repositories), compiled plugin binaries are released with that repository's Release, and run locally on target nodes.

### 1.3 Non-goals (not in v1)

- Do not implement DMI, system disk, data disk, or RDMA (ib_send_bw/ib_write_bw) checks; only reserve them in the scenario/config schema. Ethernet iperf2 full-mesh throughput is implemented in v0.5.0 (FR-19).
- Do not compile from source or build third-party plugins at install time (v0.1/v0.2 compile into the single binary; since v0.3.0 plugins are split into an independent repository and loaded at runtime as precompiled static binaries + protocol v1, see FR-17).
- No Web-side write operations/remote management; no user system (Basic Auth only).
- No long-running monitoring/scheduling service (`snc` is a one-shot check process).

---

## 2. Terminology

| Term | Definition |
|---|---|
| Node | Linux host under check; the control node itself is also a node |
| Control node | The node running `snc`, which distributes binaries to other nodes and issues commands over SSH |
| Scenario | Orchestration definition of one check run: which checks are enabled, the parameters and default profile of each check, and the default judgement |
| Check | A set of checks for one class of hardware/environment, e.g. `cpu`, `memory`, `connectivity`; usually corresponds to one plugin |
| Profile | Check tier: `fast` (quick verification, default 1h) or `durable` (durability verification, default 24h) |
| Criteria | Metric thresholds and judgement rules; layered merge (plugin default < scenario < user custom) |
| Evidence | Raw data supporting the verdict: commands, exit codes, output summaries, metric samples |
| Run | One complete check run (one `snc check`), with a unique runId |

---

## 3. Users and Typical Flow

### 3.1 User Roles

- **Delivery/operations engineer**: runs `snc check` on the control node, views the TUI/Web, exports reports.
- **Reviewer/acceptor**: views JSON reports and verdict evidence.
- **Plugin developer**: implements new checks per the plugin protocol and compiles them into `snc`.

### 3.2 Typical Flow

1. The engineer prepares a scenario (`snc scenarios pull example` or `git clone` of the scenario repository) and the node list `nodes.yaml`, and ensures SSH key passwordless login is configured.
2. Run on the control node:
   ```bash
   snc check --scenario example --config nodes.yaml --profile fast --web --yes
   ```
3. The tool executes in order: preflight (SSH passwordless / sudo / dependencies) → CPU stress test → memory stress test → aggregation.
4. The terminal TUI shows progress in real time; opening `http://127.0.0.1:8787` in a browser (Basic Auth) shows the same status.
5. On completion, outputs a JSON report (including per-node evidence); exit code `0` (all passed)/`1` (some failed)/`2` (execution error).

### 3.3 User Stories

| ID | User story | Acceptance points |
|---|---|---|
| US-01 | As a delivery engineer, I want to complete multi-node CPU/memory checks with one command and see each node's progress in real time. | TUI shows overall progress, current check, and per-node progress; gives a verdict at the end. |
| US-02 | As a delivery engineer, I want to switch between quick verification (~1h) and durability verification (~24h) with the same command. | `--profile fast|durable` and `--duration` take effect; both default and overridden values appear in the report. |
| US-03 | As a delivery engineer, I want to see a nice check dashboard in the browser and access it from other machines. | `--web` starts the local Web; Basic Auth; shows total checks, current check, results and evidence. |
| US-04 | As an integrator, I want to get the current check status through the API. | `GET /api/v1/status` returns a JSON snapshot; `GET /api/v1/events` pushes status changes. |
| US-05 | As a delivery engineer, when stress-ng is missing I want the tool to detect and install it (proxy supported). | `snc deps check` / `snc deps install`; prefer GitHub prebuilt static tools, then apt/dnf; respect proxy environment variables. |
| US-06 | As a delivery engineer, I don't want an accidental stress test/disk write to affect production nodes. | `--yes` required before stress tests; v1 does not write to disk; conservative defaults that can be changed. |
| US-07 | As a plugin developer, I want to implement new check plugins per the public protocol. | Protocol document + example plugin + registration method + conformance test suite. |
| US-08 | As a reviewer, I want to trace the command and numeric evidence for every verdict from the JSON report. | The report contains rule source, threshold, actual value, command, exit code, timestamp. |

---

## 4. Confirmed Decisions (confirmed item by item by the user on 2026-12-25)

| ID | Decision | Notes |
|---|---|---|
| D-01 | `internal/` renamed to `pkg/` in the code structure | All internal packages live under `pkg/` |
| D-02 | First-release scope: **framework + CPU check + memory check** | Other hardware checks implemented in later versions |
| D-03 | Each check supports **fast / durable** two types, switched by parameter | fast defaults to 1h and is customizable; durable defaults to 24h and is customizable |
| D-04 | **CPU check**: each node saturates the CPU with stress-ng; passes if there are no computation errors within the configured duration | |
| D-05 | **Memory check**: use stress-ng to push memory usage to 80% and keep the data continuously replaced; passes if there are no computation errors within the configured duration (lowered from 90% to 80% on 2026-12-26 to avoid triggering OOM) | |
| D-06 | First release includes a built-in **Example scenario** (plan includes CPU, memory, system disk, data disk, network checks); v1 implements CPU and memory first; v0.5.0 adds the Ethernet `iperf2` check (disabled by default in Example) | System disk/data disk/RDMA reserved in the scenario |
| D-07 | Plugins compiled into the single binary; the plugin protocol is reserved for third-party development | No runtime external loading for now |
| D-08 | The control node orchestrates all nodes via SSH | Node list see D-32 (`-N` removed, provided only via `--config nodes.yaml`) |
| D-09 | `snc` is distributed by the control node; **the control node also participates in checks** | |
| D-10 | Ethernet/RDMA support full-mesh pairwise traffic across all nodes **N×(N-1)**; **serial** execution; the network uses **iperf2**; default port, with plugins supporting port changes; RDMA device numbers are listed per node in the plugin config | **Ethernet iperf2 implemented in v0.5.0 (FR-19); RDMA reserved for v2** |
| D-11 | Designed for **SSH key passwordless** login; SSH/permissions is a check; if unsatisfied, terminate execution with a hint | |
| D-12 | Regular users use `sudo <cmd>` for temporary privilege escalation; root executes directly; both root and regular-user login supported | Supports passwordless sudo and **interactive sudo password** (D-26) |
| D-13 | Destructive operations such as stress tests require **`--yes`** confirmation; defaults are conservative and modifiable | |
| D-14 | Third-party Go TUI libraries allowed; **UI uniformly in English** | |
| D-15 | Web/API require **`--web`** to be explicitly enabled; **basic authentication** provided; the rest follows engineering practice | |
| D-16 | Reports: JSON + terminal summary; written to the current directory by default, `--output` supported; exit codes `0/1/2` | 0 all passed; 1 some failed; 2 execution error |
| D-17 | Create a new independent GitHub repository `server-node-checker`; use local GitHub credentials; GitHub-hosted runners required | Account `taylor840326` (verified: gh is logged in, scopes include repo/workflow) |
| D-18 | Tools that cannot be built purely statically accept **apt/dnf** as a fallback; RHEL allows extended repositories such as **EPEL** | iperf2 on RHEL is not restricted in source and can come from the distribution repository/EPEL |
| D-19 | Distribution matrix: Ubuntu **22.04/24.04/26.04**; RHEL **8/9/10** and **CentOS, Rocky** | |
| D-20 | Local **OrbStack** can be used to provide the Linux environment for acceptance | OrbStack is running; Docker 29.4.0 (arm64) available |
| D-21 | Review the requirements analysis, architecture and frontend Demo before formal implementation, and wait for user confirmation | Current stage: review draft |
| D-22 | Scenarios are maintained in a **separate GitHub repository** | Scenario definitions + default criteria are not released with the `snc` source repository, and `snc` no longer embeds scenarios; obtain them via the scenario directory / `scenarios pull` (repository name P-17) |
| D-23 | `snc deps check|install` must take `--scenario <name>` | Derive the **plugin list** from the `plugin` field of checks enabled in the scenario config, then probe/install on nodes according to the dependency manifest declared by plugins (plugin metadata); dependencies are declared by plugins, and scenarios only reference plugin names |
| D-24 | Initial CLI subcommands as specified by the user | `snc check`, `snc deps check|install`, `snc plugins list`, `snc scenarios list`, `snc version`; full parameters are subject to review and freeze of `docs/architecture/cli-reference.md` |
| D-25 | **"Memory 80%" = 80% of whole-machine `MemTotal`** (user requested lowering from 90% to 80% on 2026-12-26, since OOM is otherwise easily triggered) | User confirmed (later adjustment) |
| D-26 | Regular users **support interactive sudo password** | User confirmed (overturns original P-16 proposal): when `sudo -n` fails, interactively enter the password in the terminal (echo off, stored only in process memory, never written to argv/logs/report); the same password can be reused for all nodes; input is passed via SSH stdin to `sudo -S -p ''`; non-interactive environments (no TTY/CI) do not fall back and directly FAIL with a hint to configure NOPASSWD |
| D-27 | Web defaults to `127.0.0.1:8787` + `admin` + random password printed only once | User confirmed (P-05) |
| D-28 | Missing dependencies error and exit by default; auto-install only with `--install-deps --yes` | User confirmed (P-08) |
| D-29 | The 24h tier only performs shortened-duration verification this phase | User confirmed (P-14) |
| D-30 | Documentation in Chinese (UI remains English, D-14) | User confirmed (P-09) |
| D-31 | Architecture plan approved (G1 passed) | User replied "no problem": plugin protocol `Descriptor/Collect/Analyze/Judge`, pure Go SSH without parsing `~/.ssh/config`, status snapshot schema and routes (no new `/api/v1/report`), scenario/criteria YAML structure and rule priority, "GitHub assets → apt → dnf" install order, and Demo visual and information architecture all follow `architecture.md` v0.2 |
| D-32 | **Node list provided only via `--config <nodes.yaml>`, `-N/--nodes` removed** | User confirmed (CLI §14-3): keep `--config`; without `--config`, check only the control node by default (local single node, §14-4) |
| D-33 | Scenario repository **`server-node-scenarios` is public**; **built-in** `snc scenarios list --remote` / `pull` / `show` subcommands | User confirmed (CLI §14-1, §14-2) |
| D-34 | **Duration uniformly uses only `--duration`** (overrides all enabled checks); `--cpu-duration`/`--memory-duration` not provided, no per-item duration override | User confirmed (CLI §14-5); `--check-param` is only for non-duration parameters (proposal retained) |
| D-35 | `deps` command **does not take `--profile`**; `deps install` **must take `--yes`**; `check --install-deps` **retained** | User confirmed (CLI §14-7, §14-8, §14-9) |
| D-36 | CLI suggestions (♦) not individually rejected → retained | `--skip-check`, `--only-check`, `--fail-fast`, `--node-concurrency`, `--no-tui`, `--no-report`, `--deps-source`, `--check-param` (non-duration), `completion`; see cli-reference §14-6 |
| D-37 | Items on which the user did not comment separately follow the proposal | Go module `github.com/taylor840326/server-node-checker`, Apache-2.0; tool Release assets in the same repository as the source; CPU/memory commands and judgement details (P-02, P-03; memory 80% definition D-25); implement accordingly unless objected |
| D-38 | The cleanup command only provides `snc clean` (no `cleanup` alias) | User confirmed (cleanup question 1 of 9); the command itself generates no new files |
| D-39 | `snc clean` cleans only local artifacts by default; remote leftovers require `--remote` (with `--config` and SSH parameters); installed tools require explicit `--tools` | User confirmed (question 2): apt/dnf installed packages and `~/.ssh/known_hosts` are never cleaned |
| D-40 | Accepts "artifact ledger + content-verified safe scan" for old artifacts generated before the upgrade (v0.1.0) | User confirmed (question 3): `snc-*.json` in the current directory (`tool.name == "server-node-checker"`), verifiable scenarios in the default scenario directory, strictly named leftovers in the default temp directory |
| D-41 | Files modified by the user after creation are kept and reported by default; only `--force` deletes registered entries; files that existed before generation are never auto-deleted | User confirmed (question 4) |
| D-42 | Installed tools: delete only binaries newly installed by `snc`, previously absent, and with unchanged sha256; originally present/replaced ones skipped; triggered only by `--tools` | User confirmed (question 5) |
| D-43 | Pulled scenarios are cleaned by default too, but only files unmodified per ledger/directory verification; manually modified ones skipped | User confirmed (question 6) |
| D-44 | Actual deletion requires `--yes`; `--dry-run` only previews; without `--yes` prints the plan and refuses with exit code `2` (no interactive confirmation) | User confirmed (question 7) |
| D-45 | The artifact ledger is at `$XDG_STATE_HOME/snc/artifacts.json` (default `~/.local/state/snc/artifacts.json`); when no entries remain after cleanup, delete the ledger file and empty directories | User confirmed (question 8) |
| D-46 | `snc clean` exit codes: `0` success / `1` some skipped or failed / `2` usage or execution error | User confirmed (question 9) |
| D-47 | The `plugins` directory is split into an independent GitHub repository `server-node-checker-plugins`; `connectivity`/`cpu`/`memory` (and example) plugin source moved out, logic unchanged; the main repository keeps the plugin SDK (`pkg/plugin`), stdio protocol, host and plugin repository management | User confirmed (external plugin questions 1, 4 and §10.4 Q1) |
| D-48 | Plugins are distributed as precompiled static binaries + protocol v1; not compiled from source at install time; plugin binaries run locally on target nodes by node architecture (linux/amd64, linux/arm64) (preflight distribution + sha256 verification) | User confirmed (§10.4 Q1, Q3) |
| D-49 | `snc plugins` adds `add <owner/repo\|URL\|local-dir>`, `update [name...]`, `remove <name>`; `list` outputs the plugin source repository (`source`/`repo`/`repoUrl`); all support `--json`; `add` supports `--name`/`--branch`/`--dry-run`, `update` supports `--dry-run` | User confirmed (original question 2, §10.4 Q2, Q4) |
| D-50 | Default preset official plugin repository `official` → `github.com/taylor840326/server-node-checker-plugins`; supports adding private/custom plugin repositories; `plugins remove` only deletes repository registration and catalog cache, does not cascade-delete downloaded plugin binaries/dependencies; cleaned uniformly by `snc clean` | User confirmed (§10.4 Q2, Q5) |
| D-51 | Each plugin repository publishes a Release per version (tag `plugins-v<version>`) with assets containing all plugins' linux/amd64 and linux/arm64 static binaries + catalog/manifest + checksums (sha256, protocolVersion, minSncVersion); the official repository releases connectivity/cpu/memory/example binaries | User confirmed (original question 3, §10.4 Q10) |
| D-52 | Plugin download and update require `--yes` (`--dry-run` preview; missing `--yes` prints the plan and refuses with exit code 2); downloaded files and catalog are recorded in the artifact ledger with `type=plugin` | User confirmed (§10.4 Q7) |
| D-53 | Plugin repository registry `$XDG_CONFIG_HOME/snc/plugins/repos.yaml` (default `~/.config/snc/plugins/repos.yaml`); plugin binaries and catalog cache `$XDG_DATA_HOME/snc/plugins/<repo>/...` (default `~/.local/share/snc/plugins/`); `SNC_PLUGIN_PATH` no longer supported | User confirmed (§10.4 Q8) |
| D-54 | Default `snc clean` local scope includes plugins (downloaded plugin binaries and cache); plugin repository registration is managed only by `snc plugins remove`; `--tools` remains an explicit switch | User confirmed (§10.4 Q6) |
| D-55 | Plugin names referenced by scenarios are resolved in the catalogs of registered plugin repositories; same-name plugin conflicts across repositories error; missing plugin/version/platform → exit 2 with hints `snc plugins update --yes` and `snc plugins list` | User confirmed (§10.4 Q11) |
| D-56 | When a plugin repository is unreachable or the catalog/verification fails, keep the old cache and exit 2, with no partial writes; plugin process crash/invalid output → that check is ERROR, exit 2; protocol version mismatch explicitly errors and exits 2 | User confirmed (§10.4 Q9, Q11) |
| D-57 | Catalog format is maintained by the plugin repository: `apiVersion snc/v1`, `kind PluginCatalog`, `protocolVersion=1`, `releaseTag`, `minSncVersion`, per-plugin platforms/assets (with sha256), default criteria and dependencies | User confirmed (§10.4 Q10) |
| D-58 | Plugin repositories and cache are shared by the local user running `snc` (not distinguished by SSH target user); different users are isolated by their own HOME/XDG | User confirmed (§10.4 Q12) |
| D-59 | The external tool manifest moves to the plugin repository root `manifest.json` (no longer embedded in `snc`); `plugins add/update` fetch/verify/cache it along with the catalog to `$XDG_DATA_HOME/snc/plugins/<repo>/manifest.json`; a missing manifest in the repository is allowed (treated as an empty set), and an invalid manifest causes `add/update` to fail and roll back | User confirmed (§10.5, v0.4.0 plan) |
| D-60 | Tool specs are resolved from the manifest of the repository that owns the plugin declaring the dependency; multiple source plugin repositories giving different definitions for the same tool error (no silent override), while identical definitions may be merged; missing entries are not an error and fall back to PATH probing and apt/dnf | User confirmed (§10.5) |
| D-61 | The main repository deletes `tools/`, `tools-release.yml` and `scripts/build-stress-ng.sh`; the tool release workflow and build script move to the plugin repository, the `tools-stress-ng-0.18.07` asset is published in the plugin repository (`repo` points to the plugin repository); the old main-repository Release is kept read-only for compatibility with the v0.3.0 binary | User confirmed (§10.5) |
| D-62 | Manifest tool entries add optional probe fields `paths` (absolute path candidates, probed in order before falling back to PATH), `versionArgs` (default `--version`), `versionPattern` (regex, capture group 1 or the whole match); when the executable exists but the version cannot be parsed and a minimum version is declared, the status is `unknown`, and `deps install` refuses to install and errors | User confirmed (§10.5) |
| D-63 | `manifest.json` asset downloads support only GitHub Release (`repo` + `releaseTag` + `assets` + `sha256`); local plugin repository fixtures cache the manifest but do not provide `file://` tool downloads; private repositories continue to use `GITHUB_TOKEN`/`tokenEnv` | User confirmed (§10.5) |
| D-64 | Plugin repository `remove` deletes both the cached catalog and manifest (plugin binaries retained); default `snc clean` cleans the manifest (`type=plugin` ledger entries and directories) | User confirmed (§10.5) |
| D-65 | Versions: main repository `v0.4.0`; the plugin repository this time only adds the manifest/tool release workflow/releases `tools-stress-ng-0.18.07`, with catalog and plugin binary versions unchanged (`minSncVersion` remains v0.3.0) | User confirmed (§10.5) |
| D-66 | Memory check default target and peak pass threshold lowered from 90% to 80% (to avoid OOM); memory plugin version 1.0.2, catalog default criteria, example scenario and docs adjusted accordingly, release `plugins-v0.1.2` | User request (2026-12-26, §10.6) |
| D-67 | Ethernet `iperf2` check implemented in v0.5.0: all nodes including the explicitly configured control node participate; pairs are ordered by `nodes.yaml`, executed serially (one group at a time), each pair tested in both directions (forward then reverse `-R`); TCP only, port 5001, streams 32, per-direction duration = the existing check duration; the runner centrally schedules pairwise tests (scheme B): start `iperf -i1 -s` servers on all nodes in parallel, run serial clients, collect, stop servers | User requirement (m05336) + confirmations m05369/m05373/m05377/m05381/m05428 (§10.7) |
| D-68 | NIC selection: **superseded by v0.7.0 (D-71~D-73)**: scenario options must provide `nics: {<node>: {<nic>: <IP or IP/CIDR>}}`; `nodes.yaml` `nics` and legacy `options.nic` / list-form `nics` are rejected; multi-NIC full-mesh remains supported; client binds its local address (`-B`); baseline is the initiator node's `ethtool <nic>` negotiated speed; utilization = iperf SUM bandwidth / negotiated speed, PASS when ≥ 90% (exactly 90% passes), FAIL below 90% (all tests continue, then low pairs are reported and need retest), invalid/missing ethtool Speed → SKIP with a retest note | User confirmations m05389/m05420/m05424 (§10.7); revised by m10009/m10034 (§10.12) |
| D-69 | `iperf2` safety and progress: control node must be explicitly configured in `nodes.yaml` with a reachable address (auto-added `127.0.0.1` is a configuration error); each node must provide an address for every tested NIC; fewer than 2 nodes is an error; port busy/server failure is an error; check timeout is dynamically extended to total test time + startup/cleanup buffer (~3 min per NIC); progress is reported per NIC → node pair → direction | User confirmations m05369/m05433/m05437/m05443 (§10.7) |
| D-70 | `iperf2` tooling and scenario: plugin `iperf2` in the plugins repository; dependencies `iperf >= 2.1.0` and `ethtool` from plugin repository `manifest.json` via apt/dnf (optional GitHub Release assets); Example scenario adds `iperf2` disabled by default (fast 1m per direction, durable 5m per direction), enable via `--check-param iperf2.enabled=true`; report/UI lists all node-pair/direction details with failures/low bandwidth first | User confirmations m05420/m05424 (+ approved demo) (§10.7) |

---

## 5. Functional Requirements

### FR-01 CLI and Run Entry **[v1]**

- Main command: `snc check --scenario <name> [--config nodes.yaml] [--criteria custom.yaml] [flags]`.
- For full parameters, defaults, exit codes and examples see **[cli-reference.md](../architecture/cli-reference.md)** (**v1.4 frozen**); only the highlights are listed here:

| Group | Parameters (default value) |
|---|---|
| Input | `-s, --scenario <name\|file>` (required; scenario name or scenario file); `--config <nodes.yaml>` (**the only source of the node list** + SSH defaults; `-N` removed); `--scenario-dir <dir>`; `--profile fast\|durable` (defaults to the scenario's `defaultProfile`, i.e. `fast`); `--duration <dur>` (overrides all enabled checks, 1m–168h; **duration only uses this parameter**); `--check-param <check>.<key>=<value>` (non-duration parameters only, e.g. `memory.target_percent=85`); `--criteria <file>` (repeatable, later ones take precedence) |
| Node / SSH | `--ssh-user` (config or current user), `--ssh-port` (22), `--ssh-key` (`~/.ssh/id_ed25519` → `id_rsa` / agent), `--ssh-timeout` (10s), `--ssh-host-key-policy accept-new\|strict` |
| Execution / safety | `--yes` (must be given explicitly for stress-test-type checks; when missing, refuse before establishing any SSH, exit 2), `--dry-run`, `--install-deps` (requires `--yes`), `--fail-fast` ♦, `--node-concurrency <n>` ♦ |
| Output / UI | `--output <path>` (default `./snc-<scenario>-<YYYYMMDD-HHMMSS>.json`; a directory or a path ending with `/` → default filename inside the directory; `-` → stdout and disables TUI), `--no-report` ♦, `--no-tui` ♦, `--web`, `--web-addr` (`127.0.0.1:8787`), `--web-user` (`admin`), `--web-password` (`SNC_WEB_PASSWORD`, otherwise random and printed once) |
| Global | `-v/--verbose`, `-q/--quiet`, `--no-color`, `--log-file <path>`, `-h/--help`, `--version` |

- When `--config` is not given: control node only (local single node) **[Confirmed]**.
- Other subcommands: `snc deps check` / `snc deps install` (both **must** take `--scenario <name>`, see FR-11, D-23), `snc plugins list [--deps] [--json]`, `snc scenarios list [--remote]`, `snc scenarios pull`, `snc scenarios show` (confirmed built-in), `snc version [--json]`.
- Exit codes: `0` all passed; `1` some failed (FAIL); `2` execution error (parameters/config/scenario/plugin/preflight/dependency/node loss/interruption, etc.). WARN does not affect 0 **[Proposal]**.
- **Acceptance**: invalid/empty node list, unknown scenario, unknown plugin, and missing `--yes` all fail before the stress test with actionable hints; `snc version` outputs the binary version and commit hash.

### FR-02 Preflight Check: Node Connectivity **[v1]**

- Checks (for each node):
  1. SSH key passwordless connectivity (`BatchMode`, no interactive password input);
  2. root: execute directly; regular user: first try `sudo -n true` (passwordless sudo); on failure with an interactive terminal, **prompt for the sudo password** (D-26: echo off; optional "use the same password for all nodes"; the password is kept only in process memory and never written to argv/logs/reports/history), verify via `sudo -S -p '' -v` (password passed through SSH stdin, then subsequent privileged commands run with `sudo -n`) and cache the credential; in non-interactive terminals (pipes/CI), do not prompt, directly FAIL with a hint to configure NOPASSWD;
  3. distribute the local `snc` binary to the node's temporary directory (`0700`) and verify sha256.
- If any node fails: this check is FAIL, **immediately terminate the entire run**, exit code `2`, output the failed nodes and reason/remediation hints; no stress test is started.
- This check is shown as a normal check in the TUI/Web/API/report.
- On run end or Ctrl-C, clean up the remote temporary directory and leftover stress-ng processes.
- **Acceptance**: real SSH verification between two OrbStack Linux machines: passing (root / passwordless sudo), the interactive-input success path when a regular user's sudo requires a password, and the failure paths of wrong key / no sudo privilege / non-interactive missing NOPASSWD.

### FR-03 Plugin Framework and Protocol **[v1; v1.2 external plugin extension]**

- A plugin corresponds to one check (e.g. `cpu`, `memory`); fixed lifecycle: **Collect → Analyze → Judge**.
- Judgement supports:
  - **Generic metric judgement**: the rule engine judges by metric name/operator/threshold;
  - **Customizable metric judgement**: scenario or user criteria override the rules; plugins can also implement custom Analyze/Judge (e.g. topology, matrix checks).
- Rule priority: **plugin default < scenario < user criteria**; the report records the source of each rule.
- v1.0 plugins are compiled into the single binary; since v0.3.0 (v1.2, FR-17) plugins are **precompiled static binaries** in independent repositories, and `snc` executes `describe`/`collect` locally on target nodes via protocol v1 (stdio NDJSON + `SNC_REQUEST_B64` request); the main repository keeps the SDK (`pkg/plugin`, `pluginmain`, `plugintest`) and host (`pkg/pluginrepo`).
- Public plugin protocol: interface definitions + developer guide + example plugin + conformance test suite; binaries built by third-party plugin repositories are released in plugin repository Releases, downloaded by `snc plugins` and then run.
- **Acceptance**: `snc plugins list` lists downloaded plugins and their source repositories; connectivity/cpu/memory/example in the independent repository pass the protocol conformance tests and can be executed by `snc check`; docs allow building a plugin repository from scratch.

### FR-04 CPU Check **[v1]**

- Each node runs stress-ng to saturate all CPUs for the configured duration (fast default 1h / durable default 24h, overridable via `--duration`).
- Judgement: **no computation errors** within the computation duration → PASS; computation errors occur → FAIL; cannot start/lost connection/timeout without finishing → ERROR.
- Collected evidence: node name, CPU model/core count, executed command, exit code, `compute_errors` count, CPU utilization samples, elapsed time.
- **Acceptance**: OrbStack multi-node (duration shortened to the minute level) passes the PASS path; artificially created errors/killed processes verify that FAIL/ERROR paths are recognized.

### FR-05 Memory Check **[v1]**

- Each node runs stress-ng, pushing memory usage up to **80%** (default since v0.1.2; previously 90%, lowered at the user's request to avoid OOM), and keeps the in-memory data **continuously replaced** (it cannot merely allocate without read/write), for the configured duration.
- Judgement: **no computation errors** within the configured duration and target usage achieved → PASS; errors occur → FAIL; OOM/lost connection/cannot start → ERROR/FAIL.
- Collected evidence: MemTotal, target bytes, measured peak usage %, worker count, command, exit code, `compute_errors` count.
- Safety: must not cause node OOM or kernel panic because of the test; enough memory must be reserved for the system (the specific command parameters are clarified in the P-04 proposal and verified on real Linux).
- **Acceptance**: runs through on an OrbStack Ubuntu node (with shortened duration); the report contains the memory usage curve/peak and error count.

### FR-06 Profiles and Duration **[v1]**

- `fast`: quick verification, default 1h per check; `durable`: durability verification, default 24h per check.
- Duration format: Go duration (`30m`, `1h`, `2h30m`), minimum 1m, maximum 168h **[Proposal]**.
- Priority: CLI `--duration` > scenario profile definition > plugin default; no per-item duration override is provided.
- **Acceptance**: defaults are used when no parameters are passed; after overriding the duration, the report and UI show the actual effective duration.

### FR-07 TUI **[v1]**

- Multi-color terminal UI: overall progress, current check, per-node status, check list and results, error messages.
- Uses a Go TUI library (bubbletea/lipgloss, static compilation); the UI is in **English**.
- Supports `NO_COLOR`; degrades to line-by-line log output without a TTY; `Ctrl-C` cancels and cleans up remote processes.
- **Acceptance**: real-time progress and status changes are observable during a multi-node OrbStack run; non-TTY environments (redirected output) complete normally and give a verdict.

### FR-08 Status API **[v1]**

- When `--web` is enabled, the following are provided at the same time:
  - `GET /api/v1/status` — current status snapshot JSON (`schemaVersion: "1"`);
  - `GET /api/v1/events` — SSE pushes status changes (**[Proposal]**, with heartbeat);
  - `GET /api/v1/healthz` — liveness probe (no authentication).
- Basic Auth is used for everything except healthz (same credentials as the Web).
- The snapshot contains at least: run metadata, check total/completed count, current check, per-check status/progress/duration/metrics/evidence/verdict, per-node status, overall verdict, timestamps.
- **Acceptance**: `curl -u admin:<pw> /api/v1/status` returns valid JSON; SSE events are observable during a run; 401 is returned without credentials.

### FR-09 Single-Page Web **[v1]**

- Explicitly enabled by `--web`; single-page application with embedded static assets (no CDN, no external links); **English UI**.
- Displays: overall progress/health score, check total and completed count, current check and per-node progress, result list and details (metrics/evidence/commands), activity log.
- Style follows the review-approved `design/demo/index.html`; responsive; basic authentication; restores the current state after a page refresh; after the check ends the page remains and shows the final verdict (until Ctrl-C) **[Proposal]**.
- **Acceptance**: start the Web with the real `snc` in the OrbStack environment, and verify login, real-time refresh and end-of-run result display in the browser.

### FR-10 Reports and Exit Codes **[v1]**

- Terminal summary: per-node/per-check verdicts, key values, report path.
- JSON report: run metadata, scenario/profile, duration, node list, per-check per-node metrics/evidence/rules (threshold, actual value, source)/verdict, timestamps.
- Written to the current directory as `snc-<scenario>-<YYYYMMDD-HHMMSS>.json` by default, changeable via `--output` **[Proposal]**.
- Exit codes: `0` all passed; `1` some failed; `2` execution error.
- **Acceptance**: the report passes JSON Schema validation; exit codes are verified in the pass/fail/error scenarios.

### FR-11 Dependency Management **[v1]**

- Plugins declare external dependencies (tool name, minimum version, platform, source); the dependency manifest comes from plugin metadata.
- `snc deps check --scenario <name>` / `snc deps install --scenario <name>`: **what to check is determined by the scenario config**—
  1. Load the scenario YAML and take the items with `enabled: true` in `checks[]`;
  2. Read each item's `plugin` field to get the plugin name list (deduplicated);
  3. Look up plugins in the downloaded catalogs of registered plugin repositories (default official repository `official`, addable via `snc plugins add`) (unknown plugin → exit 2 with hints `snc plugins update --yes` and `snc plugins list`);
  4. Merge the dependencies declared by plugins (same-name tool takes the highest minimum version) → probe/install on target nodes.
  - The dependency set is independent of `--profile`, so the `deps` command **does not provide** `--profile` (confirmed); the `connectivity` preflight plugin has no external dependencies.
- Node scope is the same as `snc check`: `--config nodes.yaml` / the control node is automatically added and deduplicated; without `--config`, only the control node (local).
- Install source priority: **GitHub Release prebuilt static assets (sha256 verified) → apt (Ubuntu) → dnf (RHEL family, EPEL if necessary)**; `--deps-source auto|github|apt|dnf` can force a source **[Proposal]**. The specific pinned tool specs come from the plugin repository `manifest.json` (since v0.4.0 see FR-18).
- Installed to `/usr/local/bin` by default (`--install-dir` changeable); sha256 verified; atomic replacement; `--dry-run`/`--force`; commands to be executed are printed before installation and require `--yes` confirmation (confirmed); supports `--json`.
- Proxy: downloads use Go `http.ProxyFromEnvironment` (`HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`); apt/dnf calls pass through proxy environment variables (including the `sudo` case).
- `deps check`: read-only probing; exit codes 0 all satisfied / 1 any MISSING/OLD/unsupported platform / 2 execution error; `deps install`: exit codes 0 all satisfied / 1 some installation failed / 2 execution error (including missing `--yes`).
- Default behavior when dependencies are missing while running checks: `check` errors and exits 2 with the hint `snc deps install --scenario <name> ...`; `--install-deps --yes` installs automatically (confirmed retained, D-28).
- **Acceptance**: after removing stress-ng from an OrbStack Ubuntu node, `snc deps check --scenario example` detects it and `snc deps install --scenario example --yes` installs it back; an unknown plugin referenced by a scenario gives an explicit error; the GitHub asset path works when an asset exists.

### FR-12 Security and Confirmation **[v1]**

- Stress-test-type checks (CPU/memory stress) require explicit `--yes`; when missing, refuse before the stress test (exit code 2).
- v1 does no disk write tests at all; future disk items will require `--yes` + an explicit device allowlist.
- Remote commands are constructed with parameters to avoid shell injection; temporary directory permissions `0700`; sensitive information such as passwords is not persisted in reports.
- sudo password (D-26): kept only in process memory, passed via SSH stdin to `sudo -S -p ''` (does not appear in argv, environment variables, logs, reports, shell history); input disables terminal echo; one input can be reused for all nodes.
- Cleanup (FR-16): `snc clean` deletes only this tool's artifacts that are registered in the ledger and pass verification; system packages, `known_hosts`, and files that existed before generation are never deleted; modified files require `--force`; deletion requires `--yes`.
- **Acceptance**: no stress test starts without `--yes`; no leftover processes in `ps`.

### FR-13 Multi-node and Future Network/RDMA (reserved) **[v1 basics / v2 extension]**

- v1: CPU/memory checks execute **concurrently** across all nodes (within the same check); checks run **serially** with one another.
- Reserved for v2: RDMA pairwise traffic with RDMA device numbers listed per node in the plugin config; Ethernet iperf2 full-mesh pairwise traffic across all nodes N×(N-1), **serial**, configurable NIC/port is implemented in v0.5.0 (FR-19).
- The config schema and state model support multi-node matrix results (node pairs, direction, bandwidth, verdicts, etc.); see FR-19 and cli-reference §17/§18.
- **Acceptance**: the v1 config schema can express reserved items without affecting v1 runs; iperf2 acceptance is specified in FR-19.

### FR-14 Scenario and Criteria Configuration **[v1]**

- Scenarios are maintained in the **independent public GitHub repository** `server-node-scenarios` (D-22, D-33), not embedded in `snc`; scenario file structure: `scenarios/<name>/scenario.yaml` + `criteria-default.yaml` + repository root `catalog.yaml` (see `cli-reference.md` §8).
- Example scenario (stored in the scenario repository): `connectivity`, `cpu`, `memory` enabled; `iperf2` added in v0.5.0 and disabled by default (enable with `--check-param iperf2.enabled=true`); `system-disk`, `data-disk` reserved and disabled; fast/durable default durations; each item references a plugin via the `plugin` field (since v0.3.0 plugin implementations live in the independent repository `server-node-checker-plugins`, and first use requires `snc plugins update --yes`).
- `--scenario <name>` resolution order: direct file path → `--scenario-dir` → `SNC_SCENARIO_DIR` → `./scenarios` → `~/.config/snc/scenarios`; not found or `minSncVersion` unsatisfied → exit 2 with a hint on how to pull.
- Users can override scenario and criteria with YAML; rule priority: plugin default < scenario < user criteria.
- Rule operators: `==`, `!=`, `>`, `>=`, `<`, `<=`, `in`, range; missing required metric is treated as ERROR **[Proposal]**.
- **Acceptance**: scenario/criteria file examples and validation error messages; the report shows the rule source; the `iperf2` check validates explicit control/NIC addresses and reports pair matrix results.

### FR-15 Distribution and Repositories **[v1]**

- New independent GitHub repository `server-node-checker` (account `taylor840326`); the scenario repository is the independent public repository `server-node-scenarios` (D-33).
- GitHub Actions (hosted runners): CI (lint, unit tests, build, schema validation), Release (`snc` multi-architecture binaries, prebuilt static tool assets, sha256, manifest).
- Go module path and license per proposal (D-37): `github.com/taylor840326/server-node-checker`, Apache-2.0.
- **Acceptance**: repository accessible; CI green; Release assets downloadable and verifiable.

### FR-16 Cleanup Command `snc clean` **[v1.1 / v0.2.0]**

> User-added requirement (m02319): "Add a cleanup command to clean any files generated by this tool. But be careful not to damage the system environment." 9 boundary questions confirmed one by one (D-38~D-46, see §10.3).

- Subcommand: only `snc clean` (no `cleanup` alias, D-38); the command itself generates no new files (nothing remains after the ledger is cleared and empty directories are deleted).
- **Artifact ledger**: `$XDG_STATE_HOME/snc/artifacts.json` (default `~/.local/state/snc/artifacts.json`; D-45). Each time `snc` generates an artifact, it registers `{type, path, root, node, address, user, port, local, runId, createdAt, sha256, size, existedBefore}`:

| Category | Registered/cleaned scope |
|---|---|
| `report` | JSON report written by `snc check` (current directory or the `--output` specified path/directory) |
| `log` | JSONL log written/appended by `--log-file` |
| `scenario` | `catalog.yaml` and scenario files pulled by `snc scenarios pull` (records the `root` scenario directory) |
| `remote-dir` | Temporary directory `/tmp/snc-<version>-<runId>` running on worker nodes (auto-cleaned with the entry removed on normal completion; abnormal leftovers cleaned by `snc clean --remote`) |
| `tool` | Tool binaries newly installed via GitHub assets by `snc deps install` / `check --install-deps` (records `existedBefore=false`, real path, sha256) |
| `plugin` | Plugin binaries and `catalog.yaml` downloaded by `snc plugins add` / `update` (`.local/share/snc/plugins/<repo>/...`) |

- **Scope and switches** (D-39, D-54): by default cleans local categories (reports, logs, pulled scenarios, **plugin binaries and cache**, local temporary leftovers); `--reports` / `--logs` / `--scenarios` / `--plugins` / `--temp` can be specified individually; `--tools` explicitly cleans installed tools; `--remote` requires `--config <nodes.yaml>` (reusing the `--ssh-*` parameters) to clean remote node leftover directories and remote tools; system packages installed via apt/dnf are **never uninstalled**, and `~/.ssh/known_hosts` is **never modified**.
- **Safe deletion rules** (D-40~D-44):
  - Ledger entries delete only regular files, never symlinks; refuse `/`, the home directory itself, `~/.ssh`, `~/.gnupg` and system directories such as `/etc`, `/usr`, `/var`, `/opt`, `/boot` (`os.TempDir()` and ordinary subpaths under the home directory are allowed); if verification fails, keep and report (`unsafe path`);
  - Verify sha256 against the ledger before deleting local files; **files modified by the user after creation are kept and reported by default** (`modified`), and only `--force` deletes registered entries; **files that existed before generation** (`existedBefore=true`, e.g. a user's existing report or log was overwritten/appended) are **never auto-deleted**;
  - Tool binaries are deleted only when newly installed by `snc`, previously nonexistent, and their sha256 matches the ledger; originally existing, replaced or upgraded ones are skipped; local deletion first tries plain `rm` and only uses sudo on failure; remote tools are likewise verified by sha256 before deletion (non-root nodes require sudo to be available or a TTY to enter the sudo password);
  - Pulled scenarios are cleaned by default too, but only unmodified files are deleted; manually modified ones are skipped; only scenario directories that become empty are removed (reclaimed at most up to `~/.config/snc`, never deleting parent user directories);
  - Remote directories accept only paths registered in the ledger and strictly matching `/tmp/snc-<version>-<runId>`, and check whether they are still in use by a process; skip if active;
  - Confirmation mechanism: actual deletion requires `--yes`; `--dry-run` only previews; without `--yes` and not dry-run, print the plan and refuse with exit code `2` (no interactive confirmation, D-44).
- **Old artifacts (no ledger, generated by v0.1.0, D-40)**: accepts "ledger + content-verified safe scan": reports in the current directory `snc-*.json` whose JSON has `tool.name == "server-node-checker"`; scenarios in the default scenario directory whose `catalog.yaml` parses and whose scenario `name`/`version` match and files are unmodified; strictly named `/tmp/snc-*` directories in the default temp directory (after expiry/active checks) and old temp files.
- **Output**: text (English) lists `remove`/`kept`/`errors` and reasons item by item; `--json` outputs `{schemaVersion:"1", dryRun, removed:[{type,path,node,reason}], kept:[...], errors:[{type,path,node,message}], summary:{removed,kept,errors}}`.
- **Ledger finalization (D-45)**: successfully deleted entries are removed from the ledger; when no entries remain, delete the ledger file and its empty directories.
- **Exit codes (D-46)**: `0` all cleanup succeeded or nothing to clean; `1` some skipped/kept/deletion failed; `2` usage or execution error (including missing `--yes`, SSH/config errors).
- **Acceptance**: unit tests cover the ledger/path guards/modified-file retention/`--force`/dry-run/JSON/old artifact scan/exit codes; OrbStack local and two-node e2e verify cleanup of reports, logs, pulled scenarios, tools, remote temporary directories and the `--yes`/`--dry-run` behavior; `snc clean` does not touch system packages or `known_hosts`.

### FR-17 Plugin Independent Repository and External Plugin Management **[v1.2 / v0.3.0]**

> User-added requirement (m03517): "Split the plugins directory into an independent GitHub repository; the `plugins` command not only lists, but can also add customized repository addresses to use other people's repositories (private plugins go in a separate repository); support the `update` subcommand to update specified plugin repository information; `list` outputs which customized plugin repository; can delete a specified repository, and deleting a repository does not need to cascade-delete installed dependencies, which can be cleaned uniformly via `clean`; the compiled plugin binary packages go to that independent plugins repository's Release; the connectivity, CPU and memory plugins can remain unchanged."
> 12 design and boundary questions confirmed one by one (D-47~D-58, see §10.4).

- **Repository split**: the main repository `server-node-checker` keeps `pkg/plugin` (SDK/protocol/registry), `pkg/plugin/pluginmain` (plugin entry), `pkg/plugin/plugintest` (conformance tests) and `pkg/pluginrepo` (repository management/external plugin host); plugin implementations move to the independent repository `server-node-checker-plugins`; v0.5.0 adds the `iperf2` plugin there (connectivity/cpu/memory/example logic otherwise unchanged).
- **Plugin repository layout**: `catalog.yaml` (`apiVersion: snc/v1`, `kind: PluginCatalog`, `protocolVersion: 1`, `releaseTag`, `minSncVersion`, `plugins[]` with per-platform `assets` sha256 / `defaultCriteria` / `requirements` / `defaults`), `manifest.json` (external tool manifest, since v0.4.0), `plugins/<name>/` source (connectivity/cpu/memory/example/iperf2), `cmd/snc-plugin-<name>/` entry (`pluginmain.Main`), `scripts/build-stress-ng.sh` and `.github/workflows/` (CI + release `plugins-v<version>` Release + manual tool release `tools-release.yml`). Release assets include linux/amd64 and linux/arm64 static binaries for all plugins, `catalog.yaml` (or manifest) and `SHA256SUMS`/checksums.
- **Plugin runtime**: the plugin process is a local static binary on the target node with subcommands `describe`/`collect` (and `server`/`client` for pairwise checks since v0.5.0); the request is passed via the environment variable `SNC_REQUEST_B64` (base64 JSON: `protocolVersion=1`, `node`, `profile`, `duration`, `options`, `runId`, `isControl`); stdout outputs NDJSON events (`metric`/`label`/`evidence`/`log`/`result`/`error`). The check framework distributes `snc-plugin-<name>` to target nodes by node platform during preflight (the control node uses the local cache path), verifies sha256, executes locally on the node and returns results; unsupported platform/missing binary → exit 2.
- **Plugin repository management commands**:
  - `snc plugins add <owner/repo|URL|local-dir> [--name <n>] [--branch <b>] [--dry-run] [--yes] [--json]`: register a plugin repository and download the catalog and plugin binaries for each platform; the default official repository `official` (`github.com/taylor840326/server-node-checker-plugins`) is preset in the registry; supports private repositories (uses `GITHUB_TOKEN` when downloading).
  - `snc plugins update [name...] [--dry-run] [--yes] [--json]`: refresh the catalog and download changed binaries; without names, updates all registered repositories.
  - `snc plugins remove <name> [--json]`: only deletes the registry registration and catalog cache, **does not delete** downloaded plugin binaries/dependencies; cleaned uniformly by `snc clean` (includes plugins by default) or `snc clean --plugins`.
  - `snc plugins list [--deps] [--json]`: lists downloaded plugins and outputs `name/version/source (repository name)/repo (repository URL)/description/checks`; `--deps` appends plugin-declared dependencies; when there are no plugins, hints `snc plugins add`/`update`.
- **Download confirmation (D-52)**: `plugins add`/`update` actually downloading plugin binaries requires `--yes`; `--dry-run` only fetches/verifies the catalog and gives a plan (writes no files); missing `--yes` outputs the plan and refuses with exit code 2.
- **Registry and cache paths (D-53)**: registry `$XDG_CONFIG_HOME/snc/plugins/repos.yaml` (default `~/.config/snc/plugins/repos.yaml`); catalog and binary cache `$XDG_DATA_HOME/snc/plugins/<repo>/...` (default `~/.local/share/snc/plugins/`); `SNC_PLUGIN_PATH` is no longer supported; repositories/cache are shared by the same local user and not distinguished by SSH target user (D-58).
- **Resolution and security**: a scenario check's `plugin` field is resolved by name in the catalogs of registered repositories (unknown/multi-repository conflict → exit 2, with hints `snc plugins update --yes` and `snc plugins list`); `add`/`update` write atomically, sha256 must match, and failure rolls back files and ledger entries written this time; when a repository is unreachable/invalid catalog/verification fails, keep the old cache and exit 2, with no partial writes; after `plugins remove`, the plugin immediately disappears from resolution (old binaries stay on disk until `snc clean`).
- **Artifact ledger**: downloaded plugin binaries and `catalog.yaml` are registered with `type=plugin`; `snc clean` by default cleans unmodified plugin files with matching hashes, while modified ones are kept by default and deleted only with `--force`.
- **Acceptance**: `snc plugins add` (local/remote repository) → `list --json` shows the source repository → `check --scenario example` uses external connectivity/cpu/memory plugins to pass local/multi-node e2e and cleans remote temporary directories; `plugins update` updates catalog/binaries; `plugins remove` retains downloaded files and `snc clean` can clean them; missing `--yes` exits 2; root plugin repository CI and `plugins-v*` Release assets/checksums are downloadable and verifiable.

### FR-18 External Tool Manifest Migrated into the Plugin Repository **[v1.3 / v0.4.0]**

> User request (m04713): "This tools-stress-ng-0.18.07 should be placed in the server-node-checker-plugins repository. The corresponding manifest.json too. When the plugins repository is added, the manifest.json file will be brought in along with the plugins; the main repository's snc deps command needs to adapt to this change." The plan was confirmed by the user ("OK, let's change it together", D-59~D-65).

- **Manifest location and fetching**: the plugin repository root `manifest.json` (`schemaVersion: "1"`, `tools.<name>` includes `minVersion`, `repo`, `releaseTag`, `assets`, `sha256`, `apt`/`dnf`/`epel`; v0.4.0 adds optional `paths`/`versionArgs`/`versionPattern`); `plugins add/update` fetch it along with the catalog (missing → empty manifest; present but invalid → fail without writing partial files) and cache it to `$XDG_DATA_HOME/snc/plugins/<repo>/manifest.json`; `remove` deletes both the cached catalog and manifest (binaries retained); default `snc clean` cleans it too.
- **Resolution rules**: for each tool dependency, `deps check|install` and `check --install-deps` take the spec from the manifest of the repository that owns the plugin declaring it; if multiple source repositories define it differently, exit 2 naming the repositories, and merge when definitions are identical; without a manifest entry it can still probe PATH and fall back to apt/dnf; `--deps-source github` is available only when the manifest pins the corresponding platform asset (`repo`/`releaseTag`/`assets`/`sha256` complete, sha256 is 64 lowercase hex characters, asset name contains no path separators).
- **Probe extension (D-62)**: probe in `paths` order (absolute paths), then fall back to PATH by tool name; `versionArgs` defaults to `--version`; `versionPattern` is a regex (capture group 1 preferred); when the executable exists but the version cannot be parsed and `minVersion` is declared, the status is `unknown`, and `deps install` refuses to continue installing and errors, without overwriting the existing executable; `deps check` counts `unknown` as errors and exits 2.
- **Main repository migration (D-61)**: delete `tools/` (`manifest.json`, `embed.go`), the main repository `.github/workflows/tools-release.yml` and `scripts/build-stress-ng.sh`; the tool build/release workflow moves to the plugin repository, and the `tools-stress-ng-0.18.07` asset is published in the plugin repository (`repo: taylor840326/server-node-checker-plugins`, sha256 identical to the old main repository Release); the old main repository `tools-stress-ng-0.18.07` Release is kept, not deleted, used only for compatibility with the v0.3.0 binary.
- **Acceptance**: after `plugins add` of a local plugin repository (with manifest.json), `snc deps check --scenario example --json` resolves `stress-ng` and outputs `ok`; after `plugins remove`, the manifest cache is deleted and `snc clean` leaves nothing; `snc plugins add` rolls back on verification failure; CI e2e reads the stress-ng pinning from the plugin repository `manifest.json` and can download and verify it; the main repository still builds/tests without the `tools/` directory; docs/CLI reference updated to v1.3/v0.8.

### FR-19 Ethernet Full-Mesh Throughput Check (`iperf2`) **[v1.4 / v0.5.0]**

> User requirement (m05336): add an Ethernet traffic test plugin using iperf2 between every pair of nodes; every node runs `iperf -i1 -s` as a server; for N nodes, node 1 tests 2..N, node 2 tests 3..N, and so on, in serial order, testing both upstream and downstream (with and without `-R`); baseline is the NIC negotiated speed from `ethtool`; iperf SUM bandwidth divided by the negotiated speed must be ≥ 90%; NIC name defaults to `eth0` and is configurable. Requirements were evaluated and confirmed item by item (D-67~D-70, §10.7), and the Web/TUI demo screenshots were approved before implementation.

- **Check and plugin**: scenario check name and plugin name are both `iperf2`; the plugin lives in `server-node-checker-plugins` (`plugins/iperf2`, `cmd/snc-plugin-iperf2`), declared as `pairwise: true` in `catalog.yaml`.
- **Participants and order**: all nodes including the control node participate; the node order is the order in `nodes.yaml`; all ordered pairs `i < j` are tested serially (one pair/direction group at a time globally); each pair runs forward (initiator `i` → target `j`) and reverse (same client with `-R`); TCP only.
- **Execution (scheme B)**: the runner centrally orchestrates — start `iperf -i1 -s` servers on all nodes in parallel (the plugin runs a `server` subcommand and reports ready); for each pair/direction run a `client` subcommand (`iperf -c <serverAddress> -B <clientAddress> -i 1 -t <duration> -P <streams> -p <port> -f m`, plus `-R` for reverse); collect results; stop all servers at the end (including on error/interrupt). No coordination port is used.
- **Duration/options**: per-direction duration comes from the existing check duration (scenario profile or `--duration`), no new duration flag; defaults `port: 5001`, `streams: 32`, `thresholdPercent: 90`, `mode: full-mesh-serial`; `options.nics` is required as `{<node>: {<nic>: <IP or IP/CIDR>}}` (v0.7.0); legacy `options.nic` and list/string `nics` are rejected; each configured NIC is tested full-mesh serially.
- **NIC configuration**: NIC addresses are configured only in scenario option `options.nics.<node>.<nic>` (or `--check-param` JSON); `nodes.yaml` `nics` is rejected with a migration hint; every tested node must have an address for each tested NIC; the client binds its local IP with `-B`.
- **Baseline and judgement**: negotiated speed is read from the **initiator node** via `ethtool <nic>` (`Speed:` in Mb/s, `G` converted); utilization = iperf SUM bandwidth / negotiated speed × 100; exactly 90% passes; below 90% marks that pair/direction FAIL, the run continues through all remaining tests, and the low pairs are listed for retest; an invalid/missing ethtool speed marks that pair/direction SKIP with a "retest required" note (no traffic is run for it); command/server/timeout failures are ERROR. The overall check verdict: FAIL if any FAIL, else SKIP if any SKIP, else PASS (ERROR if any error).
- **Control node and safety**: when iperf2 is enabled, the control node must be explicitly configured in `nodes.yaml` with a reachable address; the auto-added control node at `127.0.0.1` is a configuration error; fewer than 2 nodes is an error; a busy port / server startup failure is an error.
- **Timeout and progress**: check timeout is extended to `total directed test time + startup/cleanup buffer (~3 min per NIC)`; progress is reported per NIC → node pair → direction (`done/total`) and the current command/baseline is visible.
- **Results and report**: every node-pair/direction row is recorded in the state/report (NIC, traffic `from → to`, direction `forward`/`reverse -R`, SUM Mbps/Gbps, baseline Mbps/Gbps, utilization %, verdict, note); rows are sorted with failures/low bandwidth first (ERROR → FAIL → WARN → SKIP → PASS), followed by the overall summary; node verdicts reflect participation health (a low-bandwidth pair does not mark nodes unhealthy).
- **External tools**: `iperf >= 2.1.0` (for `-R`/`--reverse`) and `ethtool`; declared as `iperf`/`ethtool` tools in the plugin repository `manifest.json` (apt/dnf, optional GitHub Release static assets); `snc deps check|install` resolves them from the plugin repository.
- **Scenario**: `example` adds the disabled `iperf2` check (fast 1m / durable 5m per direction, options above) and criteria rules for `pairs_failed`, `pairs_error`, `pairs_skipped`; enable with `--check-param iperf2.enabled=true`; scenario version 1.0.2 requires snc v0.5.0.
- **UI**: Web and TUI add the iperf2 check/detail card/`IPERF2 RESULTS` table as approved in the demo (see `design/demo/iperf2/`); multi-NIC addresses are shown in node details.
- **Acceptance**: unit tests cover plan construction (order, directions, multi-NIC, validation), pair result sorting/metrics/findings, ethtool parsing, runner orchestration (servers start/serial clients/stop, progress, timeout extension), and enabled-parameter override; plugin tests cover iperf output parsing, ethtool speed parsing, threshold boundary, SKIP/FAIL logic; container e2e validates that iperf2 without an explicit control node exits 2; plugin release `plugins-v0.1.3` publishes dual-arch iperf2 binaries with pinned catalog sha; scenario release v1.0.1 publishes example 1.0.2; docs (requirements/architecture/CLI/README/QA) updated in English and Chinese.

---

## 6. Defaults and Proposals Pending Confirmation (please review)

| ID | Proposal | Rationale / notes |
|---|---|---|
| P-01 | Go module: `github.com/taylor840326/server-node-checker`; license: **Apache-2.0** | Repository ownership `taylor840326`; specify if an org should be used instead |
| P-02 | CPU check command: `stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout <dur>`; judgement: exit code 0 and no failure/error count in the output and per-node `compute_errors == 0`; also sample CPU utilization ≥ 95% as a WARN-level auxiliary metric | Requires hardware-engineer to verify stress-ng version behavior on OrbStack before finalizing |
| P-03 | Memory check definition: target is **80% of whole-machine `MemTotal`** (user requested lowering from 90% to 80% on 2026-12-26 to avoid OOM); `--vm-keep` keeps usage and continuously overwrites/verifies with different methods (data churn); worker count is computed by the plugin from the core count; target bytes = targetPercent% of whole-machine `MemTotal`, passed to stress-ng as the **sum** across all workers (0.18.x divides it internally among workers, so actual allocation per worker = target bytes / workers); pass conditions: exit code 0, no errors, measured peak usage ≥ 80% (plugin default criteria) | Verification in a real environment found that stress-ng 0.18.x divides `--vm-bytes` evenly among workers; passing the target per worker would make the total only 1/workers of the target (fixed in v0.1.1); v0.1.2 lowered the default target and peak threshold to 80% |
| P-04 | **Confirmed (D-34)**: duration uniformly uses only `--duration` (overrides all enabled checks; min 1m, max 168h); no per-item override | User confirmed |
| P-05 | Web defaults to `127.0.0.1:8787`; username `admin`, password prefers `--web-password` / env `SNC_WEB_PASSWORD`, otherwise randomly generated at startup and printed to the terminal (printed only once); after the check ends the Web remains until the user presses Ctrl-C | Need to confirm the env var name and default port |
| P-06 | Status push: `/api/v1/events` (SSE) + `/api/v1/status` snapshot; the frontend auto-reconnects on disconnect and falls back to polling | |
| P-07 | Report default filename `snc-<scenario>-<YYYYMMDD-HHMMSS>.json`, written to the current directory; `--output` specifies the path | |
| P-08 | Missing dependencies default to erroring out (2) with a hint; `--install-deps --yes` installs automatically | Avoid unintentionally modifying the node system |
| P-09 | UI in English (confirmed); **docs in Chinese** (used by the review and delivery teams), code comments/identifiers in English | Specify if English docs are needed |
| P-10 | Repository `server-node-checker` hosts both source and tool Release assets (`tools-<name>-<version>` tag, with `manifest.json` and sha256) | Specify if tools should live in a separate repository |
| P-11 | CI uses GitHub-hosted runners: `ubuntu-latest` (amd64) and `ubuntu-24.04-arm` (arm64, available for public repositories); release assets include at least `snc-linux-amd64`, `snc-linux-arm64` | Need to confirm arm64 runner availability |
| P-12 | Unit test coverage target ≥ 70% (core packages pkg/criteria, pkg/plugin, pkg/state, pkg/report, pkg/runner logic); integration tests use OrbStack multiple VMs | |
| P-13 | Error classification: config/parameter errors, SSH auth/connectivity, sudo unavailable, missing dependencies, check execution failure (ERROR), check failure (FAIL), interrupt (130/2) | Exit code mapping see FR-01 |
| P-14 | 24h durability tier: this phase verifies the process and default configuration with a shortened duration; the full 24h soak test is marked "unverified/pending real hardware" unless a sufficient time window is provided | Need to confirm the acceptance criteria |
| P-15 | Node list entry format (`nodes.yaml`): IP or hostname; optional `user@host` extension; SSH port specified by `--ssh-port` or node config (default 22) | `-N` removed (D-32) |
| P-16 | **Confirmed (D-26)**: regular users execute `sudo -n <cmd>`; when `sudo -n` fails, interactively enter the sudo password in the terminal (echo off, process memory only, reusable for all nodes, verified via SSH stdin `sudo -S -p '' -v` and the credential cached); non-interactive environments do not fall back, FAIL with a hint to configure NOPASSWD | Password is not persisted; passing the password directly on the command line is not supported |
| P-17 | **Confirmed (D-33)**: scenario independent public repository `github.com/taylor840326/server-node-scenarios`; structure `catalog.yaml` + `scenarios/<name>/scenario.yaml`, `criteria-default.yaml`; `SNC_SCENARIO_REPO` / `--repo` can override the address | Scenarios are separated from the `snc` source repository |
| P-18 | **Confirmed (D-33)**: `scenarios pull` / `scenarios show` / `scenarios list --remote` built-in; default pull directory `~/.config/snc/scenarios` | Still supports `git clone` + `--scenario-dir` |

---

## 7. Non-Functional Requirements

| ID | Requirement | Metric/constraint |
|---|---|---|
| NFR-01 | Static single binary | `CGO_ENABLED=0`, `-trimpath`; no dynamic library dependencies; `file` shows statically linked; estimated binary < 25MB |
| NFR-02 | Minimal external dependencies | The framework itself does not depend on external tools; plugins explicitly declare required tools; the SSH client is built-in (`golang.org/x/crypto/ssh`) |
| NFR-03 | Platform compatibility | linux/amd64, linux/arm64; Ubuntu 22.04/24.04/26.04; RHEL 8/9/10, CentOS, Rocky |
| NFR-04 | Reliability | Stable for 24h long runs; node loss must be marked ERROR and never misjudged as PASS; timeout and Ctrl-C can clean up remote processes; status updates do not lose events |
| NFR-05 | Performance | Startup < 1s; status update to TUI/API ≤ 1s; resident memory < 150MB; single-node sampling overhead negligible |
| NFR-06 | Security | Key-based passwordless access, no password storage; Web Basic Auth (constant-time comparison); listen on 127.0.0.1 only by default; output security headers; parameterized remote commands; temp directory 0700; report sanitization |
| NFR-07 | Maintainability | Plugins isolated from the framework; rule engine/state machine/report have complete unit tests; plugin protocol docs + examples + conformance tests; key decisions have ADRs |
| NFR-08 | Internationalization | UI (TUI/Web/report summary) in English; docs in Chinese (confirmed D-30) |
| NFR-09 | Observability | Structured logging (run log file optional `--log-file`); every check has start/end time and elapsed-time evidence |
| NFR-10 | No shell dependency | Remote execution does not depend on bash features; commands are passed via SSH exec, supporting minimal systems |

---

## 8. Constraints and Assumptions

- Integration verification environment: local macOS + OrbStack (Linux VM/container), with GitHub Actions (ubuntu-latest) when necessary. No real physical multi-node; multiple OrbStack Linux machines can simulate SSH multi-node and sudo.
- The control node must be able to SSH to all nodes (including local execution on itself); inter-node passwordless and sudo per D-11/D-12.
- Network time synchronization, DNS, etc. are out of v1 scope.
- GitHub-hosted runners must be available; arm64 runner availability must be verified in G1/G2.
- The first release completes functional acceptance in OrbStack with shortened durations (minute level); the full 1h/24h tiers only verify the default configuration and process capability.
- Real hardware CPU/memory error injection is infeasible; verification uses "normal pass + simulated errors (fake stress-ng/fault injection) + process killed" to verify the judgement paths.
- The review passed on 2026-12-25 (requirements, architecture and CLI all confirmed); implementation begins by creating the repository, pushing to GitHub and writing code.

---

## 9. First-Release Acceptance Criteria (Definition of Done)

1. **Build**: `linux/amd64` and `linux/arm64` static binaries produced; `snc version` works; no CGO dynamic dependency.
2. **Functionality**: framework + CPU check + memory check + Example scenario + fast/durable + custom duration + layered criteria + `--config nodes.yaml` node list + control node participation + scenario repository subcommands.
3. **Multi-node**: two or more OrbStack Linux nodes complete a full check via real SSH (shortened duration); when SSH passwordless/sudo is unsatisfied, terminate with hints.
4. **UI**: TUI (multi-color, real-time), `--web` single page (English, Basic Auth, consistent with the Demo style), `/api/v1/status` and `/api/v1/events`.
5. **Report**: JSON report passes schema validation, includes evidence and rule sources; exit codes 0/1/2 verified.
6. **Dependencies**: `snc deps check/install` installs stress-ng back on OrbStack Ubuntu and passes verification; proxy environment variable passthrough verified.
7. **Security**: refuses execution without `--yes`; no leftover stress-ng processes on nodes after Ctrl-C.
8. **CI/CD**: GitHub Actions green (lint, test, cross-compilation); Release assets and checksums downloadable.
9. **Docs**: README, usage guide, plugin protocol, scenario/criteria reference, architecture docs and ADRs.
10. **QA**: QA sign-off (G4); unverified items (such as a real 24h run, real hardware memory errors) are explicitly listed in the delivery notes.
11. **Cleanup** (FR-16): `snc clean` cleans reports/logs/pulled scenarios/plugin binaries and cache/temporary leftovers/remote temporary directories/installed tools, with ledger verification, `--dry-run`, `--yes` and dangerous-path protection; does not damage the system environment; local and two-node e2e verification passed.
12. **External plugins** (FR-17): the `plugins/` implementation is split into the independent repository `server-node-checker-plugins` and releases linux/amd64+arm64 plugin binaries in its Release; `snc plugins list/add/update/remove` supports official and custom/private repositories, scenarios execute via external plugins, and `plugins remove` does not cascade-delete downloaded files (cleaned by `snc clean`); main repository/plugin repository CI and multi-node e2e verification passed.

---

## 10. Review Confirmation Results (user replies on 2026-12-25)

### 10.1 First Round (requirements / architecture)

1. **Memory 80%**: computed as 80% of whole-machine `MemTotal` (since v0.1.2; previously 90%).
2. **Web defaults**: `127.0.0.1:8787`, `admin`, random password printed only once.
3. **Missing dependencies**: error and exit by default; auto-install only with `--install-deps --yes`.
4. **24h tier**: only shortened-duration verification this phase.
5. **Interactive sudo password**: **support required** (D-26).
6. **Documentation language**: Chinese.
7. **Architecture side**: the user replied "no problem" — plugin protocol, pure Go SSH, status schema and routes, scenario/criteria YAML and rule priority, install source order, Demo visual and information architecture all passed (D-31).

### 10.2 Second Round (CLI details, all confirmed)

| Question | Conclusion |
| --- | --- |
| Scenario repository name and visibility | `server-node-scenarios`, **public** repository (D-33) |
| Scenario fetching | **Built-in** `scenarios list --remote` / `pull` / `show` (D-33) |
| `--config` and `-N` | **Keep `--config`, remove `-N`** (D-32) |
| No node source given | **Check only the control node by default** (D-32) |
| Duration override | **Uniformly use only `--duration`**; no per-item duration override (D-34) |
| ♦ suggested items | Not individually rejected, retained (D-36) |
| `deps --profile` | **Not taken** (D-35) |
| `deps install --yes` | **Required** (D-35) |
| `check --install-deps` | **Retained** (D-35) |

Items on which the user did not comment separately (follow the proposals, D-37): Go module `github.com/taylor840326/server-node-checker`, Apache-2.0; tool Release assets in the same repository as the source; CPU/memory commands and judgement details (P-02, P-03).

### 10.3 Third Round (`snc clean` cleanup command, all 9 questions confirmed)

| # | Question | Conclusion | Decision |
| --- | --- | --- | --- |
| 1 | Command name/alias | Only `snc clean`, no `cleanup` alias | D-38 |
| 2 | Default scope | Local by default; `--remote` needs `--config` + SSH; `--tools` explicit; apt/dnf packages and `known_hosts` never cleaned | D-39 |
| 3 | Old artifacts (no ledger) | Accept "ledger + content-verification safe scan" | D-40 |
| 4 | Files modified after creation | Kept and reported by default; only `--force` deletes registered entries | D-41 |
| 5 | Installed tools | Delete only binaries newly installed by snc with unchanged sha256; originally present/replaced skipped | D-42 |
| 6 | Pulled scenarios | Cleaned by default too, only unmodified files deleted | D-43 |
| 7 | Confirmation mechanism | Deletion needs `--yes`; `--dry-run` previews; missing `--yes` prints the plan and exits 2 | D-44 |
| 8 | Ledger location | `$XDG_STATE_HOME/snc/artifacts.json`; delete ledger and empty directories when no entries remain | D-45 |
| 9 | Exit codes | 0 success / 1 skipped or failed / 2 usage or execution error | D-46 |

### 10.4 Fourth Round (external plugin repository, all 12 questions confirmed)

| # | Question | Conclusion | Decision |
| --- | --- | --- | --- |
| 1 | Plugin distribution form | Choose B: plugin protocol v1, precompiled binaries distributed via the plugin repository, not compiled from source at install time; plugin source split into the independent repository `server-node-checker-plugins`, connectivity/cpu/memory logic unchanged | D-47, D-48 |
| 2 | Default plugin repository and private repositories | Default official repository `server-node-checker-plugins` (`github.com/taylor840326/server-node-checker-plugins`, name `official`); supports adding private/custom repository addresses | D-49, D-50 |
| 3 | Plugin binary distribution location | Runs locally on the node: distributed to each node by target node platform and executed locally (including the control node); no remote execution proxied through the control node RPC | D-48 |
| 4 | `plugins` command set | `add` downloads binaries, `update` refreshes repository info; `add`/`update` support `--dry-run`; `remove`/`list` per the user request | D-49 |
| 5 | Remove repository semantics | Only delete repository registration and catalog cache, not downloaded plugin binaries/resources; cleaned uniformly by `snc clean` | D-50 |
| 6 | `clean` default scope | Default `snc clean` includes plugins (plugin binaries and cache); `--tools` still explicit; repository registration managed by `plugins remove` | D-54 |
| 7 | Download confirmation | `plugins add`/`update` downloads need `--yes`; `--dry-run` previews; missing `--yes` prints the plan and exits 2 | D-52 |
| 8 | Local paths | Registry `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`; cache `$XDG_DATA_HOME/snc/plugins/<repo>/`; `SNC_PLUGIN_PATH` no longer supported | D-53 |
| 9 | Offline/repository unreachable | Keep the old cache, exit 2, no partial modification | D-56 |
| 10 | Catalog and Release specification | Catalog maintained by the plugin repository (protocolVersion 1, releaseTag, minSncVersion, asset sha256); Release tag `plugins-v<version>` contains dual-architecture binaries + manifest/catalog + checksums | D-51, D-57 |
| 11 | Error handling | Repository unreachable/invalid keeps the old cache and exits 2; scenario missing plugin exits 2; plugin crash/invalid output → check ERROR and exit 2; protocol version mismatch, missing version/platform → explicit error and exit 2 | D-55, D-56 |
| 12 | Plugin repository sharing | The same local user shares repositories/cache (not distinguished by SSH target user); different users are isolated by HOME/XDG | D-58 |

### 10.5 Fifth Round (external tool manifest migrated into the plugin repository, plan confirmed)

The user (m04713) proposed moving the `tools-stress-ng-0.18.07` Release and `manifest.json` to the `server-node-checker-plugins` repository, with `manifest.json` brought in along with the plugin repository and the main repository's `snc deps` adapted; replied "OK, let's change it together" to the evaluation plan, confirming the following default options:

| # | Decision point | Conclusion | Decision |
| --- | --- | --- | --- |
| 1 | manifest filename/location | Plugin repository root `manifest.json`, fetched and cached along with the catalog on `plugins add/update` | D-59 |
| 2 | Missing/invalid manifest | Missing allowed (treated as empty); invalid causes add/update to fail, old cache untouched, and rolls back this write | D-59 |
| 3 | Tool resolution ownership | Manifest of the repository owning the declaring plugin; different definitions across repositories error, identical ones merge; no entry falls back to PATH and apt/dnf | D-60 |
| 4 | Main repository old manifest/old release | Delete the embedded manifest, `tools/`, release workflow and build script; the old main repository Release is kept read-only for v0.3.0 compatibility; the plugin repository releases `tools-stress-ng-0.18.07` | D-61 |
| 5 | Probe fields and unknown version | Add `paths` (absolute path candidates), `versionArgs`, `versionPattern`; exists but version unparseable and minimum version required → `unknown`, refuse installation and error | D-62 |
| 6 | Tool asset source and local repository | Only GitHub Release assets (repo/releaseTag/assets/sha256); local repository caches the manifest but does not support file:// tool downloads; private repositories use GITHUB_TOKEN/tokenEnv | D-63 |
| 7 | Cleanup semantics | `plugins remove` deletes manifest+catalog cache, keeps binaries; default `snc clean` cleans the manifest | D-64 |
| 8 | Version | Main repository v0.4.0; plugin repository catalog/plugin versions unchanged (minSncVersion still v0.3.0) | D-65 |

### 10.6 Sixth Round (memory default threshold adjustment)

| # | Decision point | Conclusion | Decision |
| --- | --- | --- | --- |
| 1 | Memory default target/threshold | User request (2026-12-26): "lower the mem plugin threshold to 80%, otherwise OOM is very easily triggered"; memory plugin default targetPercent 90% → 80%, default criteria `peak_mem_percent >= 80`; example scenario `targetPercent` and `criteria-default.yaml` adjusted to 80% accordingly; plugin memory version 1.0.2, release `plugins-v0.1.2` | D-66 |

### 10.7 Seventh Round (v0.5.0 Ethernet iperf2 full-mesh check confirmed)

| # | Decision point | Conclusion | Decision |
| --- | --- | --- | --- |
| 1 | Scope and participants | New Ethernet traffic-test plugin `iperf2` between every two nodes; every node runs `iperf -i1 -s`; the control node participates too | D-67 |
| 2 | Order and serialization | Follow the serial order specified in `nodes.yaml`; globally only one node-pair/direction group runs at a time; node i tests j > i, both forward and reverse (`-R`) | D-67 |
| 3 | Server lifecycle and architecture | Option A: servers `iperf -i1 -s` started on all nodes when the check starts, kept alive through the check, stopped at the end; scheme B: runner centrally schedules all-node server start, serial pair clients, result collection, server stop; no coordination port; port busy is an error | D-67, D-69 |
| 4 | Per-direction duration and options | Reuse existing check `duration` (scenario/`--duration`), no new duration parameter; default port 5001; `-P` default 32; TCP only; plugin/check name `iperf2` | D-67 |
| 5 | NIC and baseline | v0.7.0: required scenario option `options.nics.<node>.<nic>`; `nodes.yaml` `nics` and legacy `nic`/list `nics` rejected; baseline is the initiator node's `ethtool` negotiated Speed only | D-68, D-71~D-73 |
| 6 | Verdict thresholds | Exactly 90% = PASS; any pair/direction below 90% → continue all tests, then report the low pairs (retest later); invalid/missing ethtool speed → SKIP with a retest note; check FAIL on any FAIL, SKIP only when all are SKIP | D-68 |
| 7 | Report/UI | All node-pair/direction details are listed, with failures/low bandwidth prioritized, plus an overall summary; Web/TUI demo screenshots approved | D-70 |
| 8 | Control node and validation | Control node must be explicitly configured with a reachable address (auto-added `127.0.0.1` is an error); each node must have NIC addresses; fewer than 2 nodes is an error | D-69 |
| 9 | Timeout and progress | Check timeout auto-extended to total test time + startup/cleanup buffer (~3 min per NIC); progress per NIC → node pair → direction | D-69 |
| 10 | Tool dependency installation | `iperf >= 2.1.0` and `ethtool` declared in plugin repository `manifest.json`; install via apt/dnf (or GitHub Release assets when provided) | D-70 |
| 11 | Scenario integration | `example` adds `iperf2` disabled by default; per-direction 1m (fast) / 5m (durable); enable with `--check-param iperf2.enabled=true` | D-70 |
| 12 | Small node set | Fewer than 2 nodes when iperf2 is enabled → configuration/safety error (exit 2), consistent with the explicit control-node requirement | D-69 |

## 11. Requirements Traceability Matrix

| User requirement | Functional requirement | Status |
|---|---|---|
| 1. ALL IN ONE pre-deployment hardware check CLI; name snc | FR-01, FR-15 | v1 |
| 2. Go framework + plugins | FR-03 | v1 |
| 3. Each plugin covers one class of hardware checks | FR-03, FR-04, FR-05 | v1 (CPU/memory); others reserved |
| 4. Collect→analyze→judge; generic + customizable judgement | FR-03, FR-14 | v1 |
| 5. Linux amd64/arm64 static compilation, minimal dependencies | NFR-01~03, FR-15 | v1 |
| 6. Multi-color TUI, status API, single-page Web | FR-07, FR-08, FR-09 | v1 |
| 7. External tool dependencies (stress-ng/elbencho/iperf2/ib_*) | FR-04, FR-05, FR-11, FR-13, FR-19 | stress-ng (CPU/memory) + iperf/ethtool (iperf2) implemented; elbencho/ib_* reserved |
| 8. iperf2 pairwise node traffic | FR-13, FR-19 | Implemented in v0.5.0 (iperf2 plugin, disabled by default in example) |
| 9. RDMA pairwise node traffic | FR-13 | Reserved (v2) |
| 10. root/regular user passwordless SSH + sudo | FR-02, D-11, D-12 | v1 |
| 11. Dependency detection/installation, proxy support | FR-11 | v1 |
| 12. GitHub repository prebuilt static tools, default /usr/local/bin | FR-11, FR-15 | v1 |
| 13. Ubuntu 22.04+/RHEL 8+ | NFR-03, D-19 | v1 |
| User addition: fast/durable, 1h/24h, CPU/memory check methods | FR-04, FR-05, FR-06 | v1 |
| User addition: Example scenario | FR-14 | v1 (CPU/memory) |
| User addition: compilation inside plugins + public protocol | FR-03 | v1 |
| User addition: `-N` comma/file, control node participation, distribution | FR-01, FR-02 | v1 |
| User addition: full mesh, serial, iperf2, configurable port, RDMA device table | FR-13 | iperf2 implemented v0.5.0; RDMA reserved (v2) |
| User addition: SSH as a check, terminate on failure | FR-02 | v1 |
| User addition: `--yes`, conservative defaults, modifiable | FR-12, FR-06 | v1 |
| User addition: TUI library allowed, UI in English | FR-07, NFR-08 | v1 |
| User addition: `--web` + basic authentication | FR-09, FR-08 | v1 |
| User addition: reports/exit codes | FR-10 | v1 |
| User addition: GitHub-hosted runner, repository name, apt/dnf fallback, EPEL, distributions, OrbStack acceptance | FR-11, FR-15, NFR-03 | v1 |
| User addition: initial CLI subcommand set | FR-01, D-24 | v1 |
| User addition: scenarios maintained in an independent GitHub repository | FR-14, FR-15, D-22, P-17 | v1 |
| User addition: `deps check|install --scenario <name>`, deriving the plugin list and plugin dependencies from plugin names in the scenario | FR-11, D-23 | v1 |
| User confirmation: memory 80% = 80% of whole-machine MemTotal (lowered from 90% in v0.1.2) | FR-05, D-25 | v1 |
| User confirmation: interactive sudo password (required) | FR-02, FR-12, D-26 | v1 |
| User confirmation: Web defaults, dependency default behavior, 24h shortened verification, docs in Chinese, architecture plan | FR-08, FR-09, FR-11, FR-14, NFR-08, D-27~D-31 | v1 |
| User confirmation: scenario public repository + built-in pull/show/list --remote | FR-14, FR-15, D-33 | v1 |
| User confirmation: remove `-N`, only `--config nodes.yaml`; only control node by default | FR-01, FR-11, D-32 | v1 |
| User confirmation: duration uniformly `--duration`; deps has no `--profile`; `deps install --yes`; keep `--install-deps` | FR-01, FR-06, FR-11, D-34, D-35 | v1 |
| User addition: cleanup command (clean any files generated by this tool without damaging the system environment) | FR-16, FR-12, D-38~D-46 | v1.1 (v0.2.0) |
| User confirmation: `snc clean` boundaries (local only by default, tools only newly installed, modified files retained, `--yes` confirmation, ledger location, exit codes) | FR-16, D-38~D-46 | v1.1 (v0.2.0) |
| User addition: plugins directory split into an independent GitHub repository; compiled plugin binaries placed in that repository's Release | FR-03, FR-17, D-47, D-51 | v1.2 (v0.3.0) |
| User addition: `snc plugins` supports adding custom/private repositories, `update` updates specified repositories, `list` outputs the plugin source repository, removing a repository does not cascade-delete downloaded plugins (cleaned uniformly by `clean`) | FR-17, D-49, D-50 | v1.2 (v0.3.0) |
| User addition: connectivity, CPU, memory plugins may stay unchanged (migrated to the independent repository, logic unchanged) | FR-04, FR-05, FR-17, D-47 | v1.2 (v0.3.0) |
| User confirmation: plugin protocol v1 (precompiled binaries), default official plugin repository, node-local distribution and execution, `add/update --yes`, repository registration and cache paths, error handling and exit codes, default `clean` includes plugins | FR-17, FR-16, FR-12, D-47~D-58 | v1.2 (v0.3.0) |
| User addition: `tools-stress-ng-0.18.07` Release and `manifest.json` moved to the plugin repository, brought in with the plugin repository, `snc deps` adapted | FR-11, FR-18, FR-17, D-59~D-65 | v1.3 (v0.4.0) |
| User addition: Ethernet iperf2 full-mesh between every node pair; all nodes run servers; nodes.yaml serial order; forward + `-R`; ethtool negotiated speed baseline; SUM speed ≥ 90%; default `eth0`, configurable; demo approved | FR-19, FR-13, FR-14, D-67~D-70 | v1.4 (v0.5.0) |
| User adjustment: move NIC addresses from `nodes.yaml` `nics` to `iperf2` option `options.nics.<node>.<nic>` (node→NIC→address), reject `nodes.yaml` `nics`, remove legacy `nic` and list `nics`; unchanged Web/TUI pages with node NIC row hidden; JSON values for `--check-param`; main v0.7.0 + plugin `plugins-v0.1.10` (iperf2 2.0.0) + scenario example 1.0.3 | FR-19, D-71~D-73 | v1.5 (v0.7.0) |


### 10.12 Twelfth Round (v0.7.0 iperf2 NIC-option migration)

- User request: move `nodes.yaml` `nics` into the `iperf2` plugin option `options.nics.<node>.<nic>`; retire the old `options.nic`; keep the existing Web/TUI pages unchanged and present demo screenshots + a Markdown sample; confirm open points before coding.
- D-71: `options.nics` is a nested map `node -> NIC -> address` (`IP` or `IP/CIDR`; plain IP defaults `/24` IPv4, `/64` IPv6); every node in `nodes.yaml` must appear; `same-device` requires every configured NIC name on every node with same subnet; `cross-device` uses each node's configured NICs. `nodes.yaml` `nics` is rejected with a migration hint. The legacy `options.nic` and list/string `options.nics` are rejected (breaking change; iperf2 plugin 2.0.0).
- D-72: `--check-param` values beginning with `{` or `[` are parsed as JSON objects/arrays and passed to plugin options (enables nested `iperf2.nics` maps from CLI); malformed JSON exits 2.
- D-73: Web/TUI pages are unchanged; node NIC rows are hidden when empty and Markdown node NIC field shows `-`; per-pair NIC details remain. `nodes[].nics` stays in the JSON schema for backward compatibility but is always empty. Releases: main `v0.7.0`, plugin repo `plugins-v0.1.10` (iperf2 2.0.0), scenario repo `v1.2.0` (example 1.0.3, minSncVersion v0.7.0).
