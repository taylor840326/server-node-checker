[English](test-report.md) | 简体中文

# QA 验证记录（G4）

| 项目 | 内容 |
|---|---|
| 版本 | v0.5.1（通过 `plugin.Data.Findings` 让外部单节点插件直接上报 findings；`plugins-v0.1.4` 新增十个插件：`amd-cpu`、`amd-memory`、`amd-numa`、`amd-iommu`、`sysdisk`、`datadisk`、`host-baseline`、`dmi`、`nic-link`、`ipmi`；`v1.1.0` 新增 `amd-epyc` 场景；含 v0.5.0 runner 集中式成对检查与 `iperf2`、v0.4.0 外部工具清单、v0.3.0 外部插件仓库、v0.2.0 `snc clean`；提交见 GitHub `taylor840326/server-node-checker`） |
| 验证日期 | 2026-12-27 |
| 结论 | **通过（附未验证项）**：v0.5.1 在插件结果协议中增加 `Data.Findings`，使外部单节点插件可上报逐规则 findings 与 SKIP 结论；新增十个插件（`plugins-v0.1.4`）和 `amd-epyc` 场景（`v1.1.0`）。`snc` 带 `-race` 单测、`go vet`/`gofmt`、15 插件仓库竞态/一致性测试、本地容器 e2e（单节点 + 双节点，example FAIL/PASS）以及非 AMD 主机上的 `amd-epyc` 容器运行（四个 AMD 检查经真实插件二进制报告 SKIP）均通过；真实 AMD/EPYC 硬件、真实 DMI/PCIe/IPMI/SMART 输出、新工具的 apt/dnf 安装和真实多节点 iperf2 打流尚未验证，列于下方 |
| 环境 | macOS arm64（OrbStack），Go 1.27.1，Ubuntu 24.04 容器（arm64），stress-ng 0.18.07（源码静态构建），场景仓库 `taylor840326/server-node-scenarios` @ `aa43c72` / Release `v1.1.0`（example 1.0.2 + amd-epyc 1.0.0），插件仓库 `taylor840326/server-node-checker-plugins` @ `c2ce2f4` / Release `plugins-v0.1.4`（15 个插件），主仓库 `taylor840326/server-node-checker` @ `3254cb4` / Release `v0.5.1`，生成物台账 `~/.local/state/snc/artifacts.json`（容器内） |

## 1. 单元测试与覆盖率

命令：`go test -race -count=1 ./...`（本地为 `go test ./...`；竞态在 CI 执行），`go vet ./...` 与 `gofmt -l` 无输出。

| 包 | 结果 | 覆盖率 | 覆盖重点 |
|---|---|---|---|
| `pkg/criteria` | PASS | 92.2% | 规则解析/校验、8 种操作符、缺失策略、合并与来源追溯、格式化 |
| `pkg/scenario` | PASS | 73.0% | 场景解析/校验、时长（d 单位）、查找顺序、本地/远端仓库拉取与错误 |
| `pkg/state` | PASS | 100.0% | 初始化、总体进度、runID、日志裁剪、订阅/取消、JSON 结构 |
| `pkg/report` | PASS | 81.2% | 退出码 0/1/2、总结论、Build、输出路径解析、原子写入、终端摘要 |
| `pkg/node` | PASS | 48.2% | nodes.yaml 解析（含按网卡 `nics` 地址）、SSH 覆盖优先级、sudo 封装（密码走 stdin、免密、root）、本地执行/流式/停止/复制、输出流排空 |
| `pkg/artifacts`（新增） | PASS | 81.8% | 台账路径（XDG）、哈希、记录/upsert/删除/并发、损坏台账、非法条目拒绝 |
| `pkg/deps` | PASS | 48.5% | 版本比较、平台探测、`manifest.json` 解析/校验（asset 名、sha256、paths 绝对路径）、`CollectTools` 按插件来源仓库解析与冲突报错、`Probe` 的 paths/versionArgs/versionPattern 与 `unknown` 状态、资产 URL/校验和、安装优先级与失败路径（下载/回退单测）、版本无法解析时 `deps install` 拒绝覆盖 |
| `pkg/plugin` | PASS | 67.1% | 判定等级排序/Worst、Base 默认 Analyze/Judge、注册表与重复注册 panic、协议 v1 编解码（含 `server`/`client` 操作与 ready 事件）、Provider 适配、成对计划/结果类型、`BuildFullMeshPlan`（网卡/网卡列表校验、显式控制节点、地址、端口/流数/阈值）、ethtool 输出解析、成对 finding |
| `pkg/pluginrepo` | PASS | 51.7% | 外部插件结果 findings 解码/Analyze（含 SKIP）、仓库注册表（默认 official/增删/冲突/重复）、repo 地址解析、catalog 校验（含 `pairwise`）、manifest 可选拉取/校验/缓存/缺失或移除时清理与回滚、本地/HTTP 拉取、下载与 sha256 校验、update/remove、外部插件 Describe/Collect 事件解码、`LookupTool` 按插件来源仓库、成对宿主（`PlanPairwise`、并发安全的 server 启停、client 运行与事件解析） |
| `pkg/plugin/pluginmain`、`repotest` | 无单测（由插件仓库 conformance 与 e2e 覆盖） | — | — |
| `pkg/api` | PASS | 73.1% | 鉴权 401/200、路由/方法、限流、安全头、SSE 事件、健康检查 |
| `pkg/cli` | PASS | 79.7% | 子命令与参数、退出码、JSON 输出、dry-run 与错误提示、`clean` 参数/帮助 |
| `pkg/app` | PASS | 48.6% | 场景/节点/评判加载与合并、计划构建、check-param 校验、过滤前应用 `--check-param <check>.enabled` 覆盖、摘要与 JSON、`clean` 规划/安全规则/JSON/扫描、`plugins add/update/remove` 与 `--yes` 规则、`deps check` JSON `path` |
| `pkg/runner` | PASS | 59.3% | 预检、外部插件按节点平台分发与 sha256 校验、工具依赖从 provider 解析、依赖缺失失败、并发执行与聚合、fail-fast、清理、超时/取消、台账记录、集中式成对调度（全节点并行启动 server、节点对/方向串行 client、ethtool 基线探测、动态超时/进度、SKIP/FAIL 排序与状态 pairs） |
| 插件仓库测试（独立仓库） | PASS | — | `server-node-checker-plugins`：`go test -race -count=1 ./...` 通过；connectivity/cpu/memory/iperf2 单元测试与五插件 Conformance（描述符、成对描述符标记、空数据 Analyze 无 finding、Judge 确定性/单调性） |
| `pkg/tui` | 未自动测试 | 0% | 交互 TUI 依赖 PTY；见未验证项 |
| `pkg/version`、`cmd/snc`、`pkg/web` | 无单测（`web` 资产由 API 测试加载；`version` 由 CLI 测试间接覆盖） | — | — |

说明：应用层/执行器覆盖率偏低主要来自 SSH 远程路径、交互 sudo 提示与 TUI 渲染；`snc clean` 的本地规划/扫描/安全规则由单元测试覆盖，远端路径由双节点容器 e2e 覆盖；`pkg/pluginrepo` 的剩余分支主要是 GitHub API/令牌与下载失败路径。覆盖率数据为 `go test -cover` 在 v0.5.0 提交上的测量值。

## 2. 容器 e2e（OrbStack，Ubuntu 24.04 arm64）

构建：`tests/e2e/run-local.sh arm64` 产出 `dist/e2e/snc-linux-arm64`；stress-ng 由插件仓库 `server-node-checker-plugins/scripts/build-stress-ng.sh 0.18.07` 静态编译；e2e 同时用 `tests/e2e/build-plugin-repo.sh` 从嵌套的插件仓库源码构建 `dist/e2e/plugins-repo`（含 amd64+arm64 五个插件二进制（包括 iperf2）与 `manifest.json`，并按实际产物重钉 catalog sha256）。`container-run.sh` 改为自包含（纯 bash `/dev/tcp` HTTP 请求，不依赖容器 apt/curl/外网），场景仓库与插件 fixture 从宿主挂载。本地运行设置 `SNC_E2E_USE_LOCAL_SCENARIO=1`，避免把本地场景检出（含 iperf2 的 example 1.0.2）重置为远端分支。

### 2.1 单节点（`tests/e2e/container-run.sh`）

| 场景 | 命令要点 | 结果 |
|---|---|---|
| FAIL 路径（默认 Example 规则，`memory.targetPercent=20`） | `snc check --scenario example --yes --no-tui --duration 1m --check-param memory.targetPercent=20 --check-param memory.workers=2` | 退出码 **1**；`FAIL memory`，finding `peak_mem_percent = 62.5 (expected >= 90)`（规则语义：指标须满足 `>= 90` 才通过，故压测目标 20% 时按预期判失败）；`PASS cpu` |
| PASS 路径（缩短判定 fixture `tests/e2e/example-short-criteria.yaml`，加 `--web`） | 同上 + `--criteria ... --web --web-addr 127.0.0.1:8787 --web-user admin --web-password secret` | 退出码 **0**；`connectivity/cpu/memory` 全 PASS；Web：`GET /api/v1/status` 无鉴权 **401**、带 Basic Auth **200**、`GET /` **200**（含 "Server Node Checker"）；最终状态 `passed`；`SIGINT` 后正常退出 |

记录：`/tmp/snc-e2e-v050-local.log`（`e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified, clean verified, plugins verified`，exit 0）。v0.5.0 追加 iperf2 配置校验块（见 §2.6）；v0.4.0 断言保留：`snc deps check --scenario example --json` 从本地插件仓库 fixture 的 `manifest.json` 解析 stress-ng 并输出 `"name": "stress-ng"`/`"status": "ok"`；默认 `snc clean` 后 `manifest.json` 缓存被删除。报告 `dist/e2e/example-fail.json`、`dist/e2e/example-pass.json`、`dist/e2e/example-iperf2-error.json` 已登记台账并由 `snc clean` 清理。

### 2.2 双节点 SSH（`tests/e2e/run-multinode.sh`，提交后加入仓库）

控制容器 `snc` 通过 SSH 连接 worker 容器（root + 密钥；`hostKeyPolicy: accept-new`），`nodes.yaml` 只列 worker，控制节点自动加入：

| 检查 | 结果 |
|---|---|
| 预检 | 控制节点 `local control node; root; binary sha256 verified`；worker `SSH key auth OK; root; snc binary dispatched, sha256 verified; stress-ng 0.18.07 (ok)` |
| cpu | 2 节点并发，PASS（各节点 1m） |
| memory | 2 节点并发，PASS（各节点 1m；规则 fixture 与单节点一致） |
| 汇总 | 退出码 **0**，`nodes 2/2 online`，`compute errors 0`，总时长 2m0s；`multi-node e2e OK: [('6cf0976f1758','online'), ('snc-w1','online')]`（iperf2 在 example 中默认禁用，未运行，见 §2.6） |

记录：`/tmp/snc-e2e-v050-multi.log`（`multi-node e2e OK: [('6cf0976f1758', 'online'), ('snc-w1', 'online')] {'connectivity': 'PASS', 'cpu': 'PASS', 'memory': 'PASS'}`，exit 0）。此用例验证了 SSH 免密预检、二进制分发与 sha256 校验、远端 stress-ng 执行、多节点聚合与清理。iperf2 在本 fixture 中保持禁用。

### 2.3 `snc clean` 清理验证（v0.2.0 新增）

单节点 e2e（`tests/e2e/container-run.sh`）在检查完成后追加清理断言，全部通过（`/tmp/snc-e2e-local-final.log`，结果行 `e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified, clean verified`）：

| 检查 | 结果 |
|---|---|
| 台账登记 | `artifacts.json` 记录 `/work/dist/e2e/example-fail.json`、`/work/dist/e2e/example-pass.json`、`scenarios/catalog.yaml`、`scenarios/example/scenario.yaml` |
| `snc clean --dry-run --json` | 退出码 **0**；`dryRun: true`、`schemaVersion: "1"`、列出待删报告；`kept: 0`、`errors: 0`；报告与场景目录仍存在（未删除） |
| `snc clean --yes --json` | 退出码 **0**；删除两份报告与 `/root/.config/snc/scenarios`；台账文件被删除；已安装的 `/usr/local/bin/stress-ng` 与 `/usr/local/bin/snc` 仍可执行（未误删） |
| 幂等 | 第二次 `snc clean --yes` 输出 `nothing to clean` |

双节点 e2e（`tests/e2e/run-multinode.sh` / `tests/e2e/multinode-run.sh`）验证远端清理与运行结束清理：

| 检查 | 结果 |
|---|---|
| 常规运行结束 | 产物通过 `multi-node e2e OK: [('e6c8fe146164', 'online'), ('snc-w1', 'online')] {'connectivity': 'PASS', 'cpu': 'PASS', 'memory': 'PASS'}`；worker 上 `/tmp/snc-*` 无残留，台账无 `remote-dir` 条目 |
| `snc clean --remote` | 在 worker 手工创建 `/tmp/snc-v0.2.0-20260101-000000-abcd` 并在台账追加对应 `remote-dir` 条目；执行 `snc clean --yes --remote --config nodes.yaml --scenarios --json` → 退出码 **0**，`removed: 5`（4 个场景文件 + 远端目录）、`kept: 0`、`errors: 0`；worker 上该目录被删除，报告文件保留 |

缺陷记录：双节点 e2e 首次运行 `snc clean --remote` 时，远端在用检测把候选路径作为 `sh -c` 参数传入，探测进程自身（及 SSH 包装 shell）的 `/proc/*/cmdline` 含该路径，导致目录恒被判 `in use`；修复为沿 PPID 链跳过自身与祖先进程（提交 `cdef9c0`），复测通过。

### 2.4 外部插件（v0.3.0 新增）

| 检查 | 结果 |
|---|---|
| 插件仓库 fixture 安装 | 单节点 e2e 内 `snc plugins add /work/dist/e2e/plugins-repo --name ci --yes` 登记本地仓库并下载五个插件（connectivity/cpu/memory/example/iperf2 的 amd64+arm64 二进制，sha256 按 fixture catalog 校验） |
| 插件执行 | example 检查的 connectivity/cpu/memory 通过外部插件二进制执行（控制节点本地路径，插件 `collect` NDJSON 事件）；e2e 断言与内置时一致（FAIL/PASS 路径、报告与退出码） |
| 来源展示 | `plugins list` 显示 `SOURCE`/`REPO` 列（`--json` 含 `source`、`repo`、`repoUrl`）；e2e 断言 list 显示仓库来源 |
| `plugins remove` 不级联删除 | 删除仓库登记后已下载插件二进制仍存在（断言文件保留），`list` 不再列出该仓库插件 |
| `clean` 清理插件 | `snc clean --yes --plugins --json` 删除已下载插件目录与台账 `plugin` 条目，`kept: 0`、`errors: 0`（默认本地清理类别已包含插件） |
| 真实官方仓库 | 宿主 darwin 二进制 `snc plugins update --yes --json`（XDG 目录指向工作区 `dist/verify/xdg`，经代理）从 `plugins-v0.1.0` Release 下载 8 个插件文件并校验 catalog sha256（首次下载 8/8 后中断重试：`downloaded: 1, skipped: 7`，全部由上一轮校验缓存跳过）；`snc plugins list` 显示 4 个插件、`SOURCE=official`、`REPO=taylor840326/server-node-checker-plugins`；在 Ubuntu 24.04 arm64 容器中运行已下载的 `snc-plugin-cpu-linux-arm64 describe` 输出 `stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout 2s`，并在容器内 `snc plugins list` 正常列出 |
| 真实官方仓库缺陷/重试 | 首次宿主下载在慢代理下 6 个文件后超时（`httpClient` 单请求 2min 超时）；重跑续传成功（已存在且 sha256 匹配的跳过），非代码缺陷（代理对 release-assets 慢） |

### 2.5 外部工具清单与依赖安装（v0.4.0 新增）

在 ubuntu:24.04（arm64）容器中验证真实官方插件仓库的 manifest 拉取与工具安装（日志 `/tmp/snc-deps-v040-real.log`）：

| 步骤 | 命令 | 结果 |
|---|---|---|
| 拉取插件仓库 | `snc plugins update --yes` | 退出码 **0**；缓存 `$XDG_DATA_HOME/snc/plugins/official/manifest.json`，`releaseTag=tools-stress-ng-0.18.07`，sha256 与旧主仓库工具清单一致（amd64 `29c72424…c5ac`、arm64 `3d9ce93b…5ba2`） |
| 安装前探测 | `snc deps check --scenario example --json` | 退出码 **1**，`stress-ng` `status: missing`（工具规格来自插件仓库 manifest） |
| 安装 | `snc deps install --scenario example --yes` | 退出码 **0**；动作 `stress-ng github ok`（从 `server-node-checker-plugins` 的 `tools-stress-ng-0.18.07` Release 下载，sha256 校验通过，安装到 `/usr/local/bin/stress-ng`） |
| 安装后探测 | `snc deps check --scenario example --json` | 退出码 **0**，`stress-ng 0.18.0 → 0.18.07 OK`，`status: ok`、`path: stress-ng`；`stress-ng --version` 输出 `stress-ng, version 0.18.07` |

宿主（darwin/arm64）另验证 `snc plugins update --yes` 下载 8 个插件并缓存 `manifest.json`；`snc plugins list --deps` 显示 `stress-ng >= 0.18.0`。

### 2.6 iperf2 成对检查与框架（v0.5.0 新增）

| 检查 | 结果 |
|---|---|
| 单元测试 | `pkg/plugin` 成对计划/ethtool/协议测试、`pkg/runner` 成对调度测试（并行启动 server、串行节点对、SKIP/FAIL 排序、超时/进度）与插件仓库 `plugins/iperf2` 测试（server/client、阈值、SKIP/FAIL、ready/端口占用）在 `-race` 下通过 |
| 单节点配置校验 | 容器 e2e 安装替身 `/usr/local/bin/iperf`（`iperf version 2.1.8`）与 `/usr/local/bin/ethtool`（`ethtool version 6.11`），执行 `snc check --scenario example --yes --no-tui --only-check iperf2 --check-param iperf2.enabled=true --duration 1m`；预检通过，检查退出码 **2**，输出 `ERROR iperf2 · iperf2 requires at least 2 nodes; got 1`（未启动 server 或打流） |
| 默认禁用 | example 场景 1.0.2 的 iperf2 为 `enabled: false`；单节点 FAIL/PASS 与双节点 e2e 仅运行 connectivity/cpu/memory 并通过 |
| 本环境未运行 | 真实 2+ 节点 iperf2 打流（显式可达 `role: control` 节点、按网卡 `nics` 地址、真实 `iperf >= 2.1.0`/`ethtool >= 1.0`）；见 §5 |

### 2.7 插件上报 findings 与 `amd-epyc`（v0.5.1 新增）

| 检查 | 结果 |
|---|---|
| 本地完整 e2e | `SNC_E2E_USE_LOCAL_SCENARIO=1 tests/e2e/run-local.sh arm64` 退出码 **0**；fixture 构建全部 15 个插件（amd64+arm64）；example FAIL/PASS、Web 认证/首页、clean 与 plugins 断言均通过；日志 `/tmp/snc-e2e-v051-local.log` 末尾为 `e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified, clean verified, plugins verified`。e2e 辅助脚本改为构建 `v0.5.1-e2e`，使新拉取的 `amd-epyc` 场景（minSncVersion v0.5.1）能通过校验 |
| 场景仓库 | `snc scenarios pull --repo /work/dist/e2e/scenarios-repo --force` 拉取 `example` 1.0.2 与 `amd-epyc` 1.0.0；`snc scenarios show amd-epyc` 列出 5 个启用检查（connectivity、amd-cpu、amd-memory、amd-numa、amd-iommu），profile fast 1m / durable 5m |
| 依赖清单 | `snc deps check --scenario amd-epyc --json` 退出码 **0**，仅 `amd-memory` 需要 `dmidecode >= 3.0`；容器内替身 `dmidecode 3.3` 下 `summary.ok=1`、status `ok`、`found 3.3` |
| 非 AMD 容器运行 | 通过 `snc plugins add /work/dist/e2e/plugins-repo --name local --yes` 安装 fixture 插件二进制（15 个）；Ubuntu 24.04 arm64 容器为 AMD 以外 CPU。`snc check --scenario amd-epyc --yes --no-tui --duration 1m --output /tmp/amd-epyc.json` 退出码 **0**；日志 `/tmp/snc-amd-epyc-v051.log`；报告 `/tmp/amd-epyc.json`：connectivity **PASS**；`amd-cpu`、`amd-memory`、`amd-numa`、`amd-iommu` **SKIP**；summary `checksPassed=1`、`checksSkipped=4`、`checksTotal=5`、`verdict=PASS`；findings `cpu_platform`、`x2apic`、`smt`、`governor`、`dimm_per_socket`、`nps_inference`、`l3_as_numa`、`hca_numa_affinity`、`pcie_numa`、`iommu_state` 全部 SKIP，消息 `non-AMD CPU (unknown)`（验证真实外部插件 `Data.Findings` 和 SKIP 汇总；未执行 AMD 检查逻辑） |
| 真实 AMD 硬件 | 未运行，见 §5 |

## 3. Schema 与构建产物检查

- 状态快照 schema：`docs/architecture/schemas/status.schema.json`（draft 2020-12）；`go run ./tests/schema/gen_status` 生成的快照经 `python3 jsonschema` 校验通过（CI 中重复执行）。
- 静态编译：`CGO_ENABLED=0 GOOS=linux GOARCH=amd64|arm64 go build -trimpath` 均成功；CI 执行 `readelf -d | grep NEEDED` 校验（无动态依赖），Release 额外校验无 `INTERP`。
- 场景仓库：`snc scenarios list --remote`（代理 `127.0.0.1:7890`）返回 example；`snc scenarios pull` 拉取 `catalog.yaml` + `example/*` 成功；`scenarios show example` 输出场景与 criteria 路径。

## 4. CI / Release 验证

| 项 | 运行 | 结果 |
|---|---|---|
| CI（首次推送，`1cc93ae`） | run `51768093322` | **success**：gofmt / vet / `go test -race -count=1` / amd64+arm64 静态交叉编译（`readelf` 无 NEEDED）/ status schema 校验 / 内嵌 Web 资产检查 |
| CI（含 e2e job，`6a813b2`） | run `51768970032` | **success**：`test & cross-compile` + `e2e shortened check (ubuntu-latest, sudo path)`；e2e 在 GitHub 托管的 Ubuntu 26.04 amd64（现 runner 镜像）上以非 root 用户通过 `sudo -n` 执行缩短版 example 检查并通过报告断言（connectivity/cpu/memory 全 PASS，退出码 0） |
| Release `v0.1.0` | run `51768970076` | **success**：资产 `snc-linux-amd64`（11,727,032 B，sha256 `0261b1e3f896c55c4019a894791817f3851c9b76d7ee300bdcc75d98ce74b118`）、`snc-linux-arm64`（11,075,768 B，sha256 `e8133e1f95d63cf5f4386a0880e7498ac05d2c9cb0043b90ff2a66512c5cc2b5`）、`SHA256SUMS`；无动态依赖（无 INTERP/NEEDED） |
| Release `v0.2.0` 首次构建（`62d9583`） | run `51777298508` | **failure**：`TestLocalStartAndStop` 偶发 `lines = []`（`pkg/node`）；修复于 `8a083dc`（见下） |
| CI（`8a083dc`，含 clean 增量与流修复） | run `51777507649` | **success**：`test & cross-compile` + `e2e shortened check` |
| Release `v0.2.0` | run `51777511987` | **success**：资产 `snc-linux-amd64`（11,858,104 B，sha256 `a85a8d39dc24691cb06285f9e863c40af7271ee6d319f809c4759a8d3e9f894b`）、`snc-linux-arm64`（11,141,304 B，sha256 `aa3ca5cbb945197274b6a20e99bbc2f5ef0193142b5f828cc81de0c9f28711c7`）、`SHA256SUMS` |
| CI（`cdef9c0`，远端在用检测修复） | run `51795963867` | **success**：`test & cross-compile` + `e2e shortened check` |
| Release `v0.2.1` | run `51795967469` | **success**：资产 `snc-linux-amd64`（11,858,104 B，sha256 `b240191165f1b6a75e29f9599e74a0da97320c85f7e9e337f697724728fcb251`）、`snc-linux-arm64`（11,141,304 B，sha256 `6edd556f42f998c50da6a7f485dc963174f51a4ad0fbbc4f6d2afbbab0d47abc`）、`SHA256SUMS` |
| CI（`b9b61d0`，v0.3.0 插件拆分） | run `51805915101` | **success**：`test & cross-compile` + `e2e shortened check`（e2e 克隆公开插件仓库构建 fixture 后执行） |
| Release `v0.3.0` | run `51805919952` | **success**（46s）：资产 `SHA256SUMS`（164 B，sha256 `c28079de8bff7cbe84ba0226a29a867ab2ddf9472168596db3b2cf40c813c53e`）、`snc-linux-amd64`（11,935,928 B，sha256 `5323c853733da100c12928edb77ca22086bbd672654330831531830722240484`）、`snc-linux-arm64`（11,272,376 B，sha256 `6c61fcaa3ee7e6789c35908a13f3522328703f24c0903c1514ef010cae26e030`）；静态无动态依赖 |
| 插件仓库 CI（`630e931`/`cb12b27`/`020b86b`） | runs `51805934161`、`51806346195` 等 | **success**：gofmt / vet / `go test -race` / 四插件双架构交叉编译 |
| 插件 Release `plugins-v0.1.0` 首次 | run `51806094542` | **failure**：`Pin catalog checksums on main` 阶段 `git pull --rebase` 报 `You have unstaged changes`（`go mod edit -replace` 改动了 go.mod，未还原）；修复 workflow（还原 go.mod/go.sum、release 上传幂等，提交 `cb12b27`）并重建 tag |
| 插件 Release `plugins-v0.1.0` | run `51806365452` | **success**：资产 `SHA256SUMS` 776 B、`snc-plugin-{connectivity,example}-linux-{amd64,arm64}`（3,391,672 / 3,276,984 B）、`cpu/memory-linux-{amd64,arm64}`（3,477,688 / 3,342,520 B）；catalog 已回填 sha256（提交 `392646f`） |
| Tools Release `tools-stress-ng-0.18.07` | run `51768438301` | **success**：`stress-ng-linux-amd64`（12,444,064 B）、`stress-ng-linux-arm64`（6,253,864 B）、`SHA256SUMS` 已发布；sha256 已回填 `tools/manifest.json`（amd64 `29c72424…c5ac`，arm64 `3d9ce93b…5ba2`） |
| CI（`f16b81c`，v0.4.0 工具清单迁移） | run `51812840513` | 首次执行 **failure**：e2e 下载 stress-ng 时插件仓库 `tools-stress-ng-0.18.07` Release 尚未发布（与插件工具工作流并行）返回 404；工具 Release 发布后 rerun **success**（`test & cross-compile` + `e2e shortened check` 全绿） |
| Release `v0.4.0` | run `51813660780` | **success**：资产 `SHA256SUMS`（164 B，sha256 `aeb8a5988380c3efc12067fe38ca9a836782c0e93ccc5286af58c03aeb029b70`）、`snc-linux-amd64`（11,960,504 B，sha256 `207b3800391d8e8b532ac979900df7195b5e851ce75a2c6d9ed6860b289a506e`）、`snc-linux-arm64`（11,272,376 B，sha256 `c9c35fecc87c550960ca3d2a7842150e414a8e92a81ed20a3bd4aa2f62e0ccf8`）；静态无动态依赖 |
| 插件仓库 CI（`6e43e5d`/`231340c`） | runs `51812521931`、`51813271472` | **success**：gofmt / vet / `go test -race` / 交叉编译 / catalog+manifest 校验 |
| 插件仓库 Tools Release `tools-stress-ng-0.18.07` 首次 | run `51812529073` | **failure**：`scripts/build-stress-ng.sh` 在 `cd` 后按相对路径 `dist/...` 安装，产出落到临时构建目录，Smoke test 找不到二进制；修复（提交 `231340c` 将输出路径转绝对路径） |
| 插件仓库 Tools Release `tools-stress-ng-0.18.07` | run `51813278731` | **success**：资产 `SHA256SUMS`（176 B）、`stress-ng-linux-amd64`（12,444,064 B）、`stress-ng-linux-arm64`（6,253,864 B），大小与 sha256 均与旧主仓库 Release 一致；manifest 已预钉扎无需再提交 |
| CI（`53fdac2`，v0.5.0） | run `51971847751` | **success**：`test & cross-compile` + `e2e shortened check`（e2e 克隆插件仓库 main 含 iperf2 fixture，场景仓库 main `v1.0.1` example 1.0.2） |
| Release `v0.5.0` | run `51971852431` | **success**：资产 `SHA256SUMS`（164 B，sha256 `2eb4e9a842748c68b6d884c52d230181a0a1698fc7637bcac3af8b757a2d40e7`）、`snc-linux-amd64`（12,136,632 B，sha256 `b5f9a2584a15252249ef3157130d7227e6da339486e7699dab7c8b134284d9a1`）、`snc-linux-arm64`（11,468,984 B，sha256 `d9ee2ce2c5a2b6c46c21bdc9fc7265ecdf602df65047f6a669b12b210b85133d`）；静态无动态依赖 |
| 插件仓库 CI（`a953659`） | run `51971795257` | 首次推送运行与主仓库推送竞态（checkout main SDK 时 v0.5.0 Pairwise API 尚未就绪）；主仓库推送后 rerun 又发现 `TestServeReadyAndBusyPort` 的测试内数据竞争（`ready` bool 跨 goroutine 读写，`-race` 报错；`iperf2.go` 本身无此问题） |
| 插件仓库 CI（`0237239`，测试竞争修复改用 `atomic.Bool`） | run `51972116516` | **success**：gofmt / vet / `go test -race -count=1` / 五插件双架构交叉编译 / catalog+manifest 校验 |
| 插件 Release `plugins-v0.1.3` | run `51971859091` | **success**：`SHA256SUMS` 968 B；iperf2 资产 `snc-plugin-iperf2-linux-amd64`（3,584,184 B，sha256 `7856b2cb7e868f8c18296e582f9990cf553bbe133c62817b44b8836bd11405df`）、`snc-plugin-iperf2-linux-arm64`（3,473,592 B，sha256 `d51051d959fbf2f308e13a1fa20b71e668256f82666beb595625c6a0b729551d`）；catalog 已在提交 `02e0fbf` 钉扎（releaseTag `plugins-v0.1.3`） |
| 场景仓库 Release `v1.0.1` | run `51971774895` | **success**：发布场景 `v1.0.1`，包含 example `1.0.2`（iperf2 默认禁用、fast 1m / durable 5m）与中英文变更说明 |

发布产物复核：

- 从 `v0.4.0` Release 获取资产元数据（如实记录大小与 sha256 摘要）；插件 `plugins-v0.1.0` Release 的资产大小与 catalog sha256 对齐；真实官方插件仓库 `snc plugins update --yes` 在宿主通过 SHA-256 校验并下载 8 个二进制与 manifest（见 §2.4、§2.5）。
- 历史 v0.1.0 复核：从 `v0.1.0` Release 下载后分别在 `linux/arm64` 与 `linux/amd64` 容器中运行：`snc version --json` 输出 `commit 6a813b2d`、`platform linux/arm64|amd64`；`snc plugins list` 列出 `connectivity 1.0.0`、`cpu 1.0.0`、`memory 1.0.0`。
- CI 发现并修复的缺陷：`pkg/node/local.go` 的 `Local.Start` 与 `pkg/node/ssh.go` 的 `SSH.Start` 用 `StdoutPipe`/`StderrPipe` 读取输出，而 `cmd.Wait()`/`sess.Wait()` 并发运行并在进程退出后关闭管道读端，快速退出的命令可能丢行（`TestLocalStartAndStop` 偶发 `lines = []`）。最终修复（`8a083dc`）改为 `lineCollector` 写入 `Stdout`/`Stderr`，由 `Wait` 排空 writer 后再关闭并发布结果；SSH 的 `__SNC_PID__` 拦截器在 `Start` 前安装以避免首行竞态。验证：`go test -race -count=30 ./pkg/node/ -run TestLocalStartAndStop`、`go test -race ./pkg/node/` 通过，后续 CI 全绿。

> 注：v0.5.0 最后一次绿色主仓库 CI 为 `53fdac2` / run `51971847751`（插件仓库 CI 为 `0237239` / run `51972116516`）；仓库后续如仅有文档提交，代码路径不变。

## 5. 未验证 / 已知限制

1. **真实物理机与 24h 全时长未运行**：CPU/内存检查仅用 1m 缩短时长验证命令路径与判定逻辑；fast 1h / durable 24h 为配置默认时长，未做 24h 持续运行。
2. **amd64 运行时未本地 e2e**：本机为 arm64；amd64 静态交叉编译通过，容器 e2e 仅在 arm64 执行（CI 可覆盖 amd64 构建）。
3. **交互式 sudo 密码未端到端验证**：`promptSudo` 需要真实 TTY；`TrySudoPassword`/`wrapSudo` 有单元测试（密码经 stdin、不落 argv、不落盘），但 `--sudo` 交互提示在自动化环境中未演练；容器用例为 root。
4. **TUI 交互未自动化**：bubbletea 渲染/按键/终端释放未做 PTY 自动化；非 TTY 路径（`--no-tui` 纯文本）已由 e2e 覆盖。
5. **依赖安装的 apt/dnf 回退与 RHEL/CentOS 未在 e2e 验证**：e2e 预先安装 stress-ng；`deps check/install` 的 GitHub 资产路径在单元测试与工具资产发布后的手工验证中覆盖（见第 6 节），apt/dnf 回退仅有单元级探测测试。
6. **SSH 节点失联/证书指纹不匹配/远端命令失败** 多数为单元测试覆盖；未做多节点故障注入 e2e。
7. **Web 远程暴露安全**：Basic Auth 走明文 HTTP，默认仅监听 `127.0.0.1`；远程使用需 TLS 反向代理。
8. **`pkg/app`、`pkg/runner`、`pkg/node`、`pkg/deps` 覆盖率偏低**（28–48%）：未覆盖分支集中在交互提示、SSH 往返细节与错误分支；`snc clean --remote` 的匹配/校验/删除路径已由双节点 e2e 覆盖。
9. **`snc clean --tools` 删除 root 属主工具（需 sudo）未在容器 e2e 覆盖**：本地 `TestCleanToolsLocal`、`TestCleanToolsKeepRules` 与 `TestPlanRemoteToolRules` 覆盖了路径/哈希/原本存在等规则；e2e 已验证 `clean` 不会误删 `/usr/local/bin/stress-ng` 与 `snc`。
10. **`snc clean` 对 v0.1.0 旧产物的内容扫描路径**（当前目录 `snc-*.json`、默认场景目录、临时目录严格命名残留）由单元测试覆盖（`TestCleanReportsScan`、`TestCleanScenariosScanAndPrune`、`TestCleanTempScan`、`TestCleanTempRunDirGuards`）；未在容器 e2e 中构造旧版无台账产物。
11. **外部插件真实 Release 端到端节点执行**：容器 e2e 使用本地源码构建的插件 fixture（与 Release 相同构建参数，但二进制由本地 Go 1.27.1 产生）；已下载的真实 `plugins-v0.1.0` linux/arm64 插件二进制在容器中验证了 `describe` 与 `plugins list`，未在容器中跑一次完整 `check`（Release 二进制 e2e 等价路径由本地 fixture e2e 覆盖）；私有插件仓库与 `GITHUB_TOKEN` 鉴权未实测（单测覆盖令牌传递/失败路径）。
12. **插件仓库删除后不级联删除文件**：e2e 已验证 `plugins remove` 后二进制仍在，`snc clean --plugins` 删除；跨仓库同名插件冲突由 `pkg/pluginrepo` 单测覆盖，未在容器 e2e 构造冲突仓库。
13. **真实多节点 iperf2 打流未运行**：成对检查由带伪 iperf/ethtool 输出的单元测试、runner 成对测试与单节点容器配置错误路径验证；未在 ≥2 节点、显式可达 `role: control` 节点、按网卡 `nics` 地址与真实 `iperf >= 2.1.0`/`ethtool >= 1.0` 上做 e2e（真实网卡吞吐、`-R`、`-P 32`、ethtool Speed 基线与 90% 判定仍待在物理机/虚机验证）。
14. **iperf2 的 apt/dnf 安装与多网卡未端到端验证**：manifest 声明了 iperf/ethtool 的 apt/dnf；容器 e2e 仅为配置校验使用替身二进制。多网卡全网状、N>2 串行时长与长时间运行仅由单元计划测试覆盖，未做真实打流。
15. **Web/TUI 的 iperf2 视图**：使用 fixture 状态渲染并在浏览器/TUI 设计 mockup（`design/demo/iperf2/`，模拟数据）中检查；未做自动化 PTY/浏览器交互测试。

## 6. 发布后补验（工具资产与依赖安装）

v0.4.0 后工具钉扎清单来自插件仓库 `manifest.json`（原主仓库 `tools/manifest.json` 已删除）；在 `ubuntu:24.04`（arm64）容器中验证插件仓库 Release 资产安装路径（日志 `/tmp/snc-deps-v040-real.log`，见 §2.5）。v0.3.0 时用主仓库清单的同类验证日志为 `/tmp/snc-deps-e2e.log`：

| 步骤 | 命令 | 结果 |
|---|---|---|
| 安装前探测 | `snc deps check --scenario example` | 退出码 **1**，`summary: 0 ok · 1 missing · 0 outdated · 0 errors`（`stress-ng` missing） |
| 安装 | `snc deps install --scenario example --yes` | 退出码 **0**；动作 `stress-ng github ok — install -m 0755 <downloaded:stress-ng> /usr/local/bin/stress-ng`；下载经 HTTPS 代理、sha256 与 manifest 一致后安装 |
| 安装后探测 | `snc deps check --scenario example` | 退出码 **0**，`stress-ng 0.18.0 → 0.18.07 OK`；`stress-ng --version` 输出 `stress-ng, version 0.18.07 (gcc 13.3.0, aarch64 Linux ...)`；`--json` 输出 schemaVersion 1 的 deps 结构 |

v0.5.0 无需新增工具 Release：`iperf`/`ethtool` 为仅 apt/dnf 的 manifest 条目（`iperf >= 2.1.0`、`ethtool >= 1.0`），容器 e2e 仅用替身二进制探测（见 §2.6）。该验证同时覆盖：`snc scenarios pull --force` 从公开场景仓库拉取、`deps` 从 GitHub Release 下载静态资产并以 manifest sha256 校验、安装到 `/usr/local/bin`、重新探测；代理通过 `HTTPS_PROXY`/`HTTP_PROXY` 传递。
