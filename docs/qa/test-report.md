# QA 验证记录（G4）

| 项目 | 内容 |
|---|---|
| 版本 | v0.2.1（含 v0.2.0 `snc clean` 增量；提交见 GitHub `taylor840326/server-node-checker`） |
| 验证日期 | 2026-12-25 |
| 结论 | **通过（附未验证项）**：v0.1.0 基线验证之外，新增 `snc clean` 的单元测试与本地/双节点容器 e2e（含 `--remote` 远端目录清理）、Web 鉴权与 API 验证均通过；CI 暴露的输出流竞态与远端在用检测缺陷已修复；真机与 24h 全时长未验证，列入下方清单 |
| 环境 | macOS arm64（OrbStack），Go 1.27.1，Ubuntu 24.04 容器（arm64），stress-ng 0.18.07（源码静态构建），场景仓库 `taylor840326/server-node-scenarios` @ `87c9611`，生成物台账 `~/.local/state/snc/artifacts.json`（容器内） |

## 1. 单元测试与覆盖率

命令：`go test -race -count=1 ./...`（本地为 `go test ./...`；竞态在 CI 执行），`go vet ./...` 与 `gofmt -l` 无输出。

| 包 | 结果 | 覆盖率 | 覆盖重点 |
|---|---|---|---|
| `pkg/criteria` | PASS | 92.2% | 规则解析/校验、8 种操作符、缺失策略、合并与来源追溯、格式化 |
| `pkg/scenario` | PASS | 73.0% | 场景解析/校验、时长（d 单位）、查找顺序、本地/远端仓库拉取与错误 |
| `pkg/state` | PASS | 100.0% | 初始化、总体进度、runID、日志裁剪、订阅/取消、JSON 结构 |
| `pkg/report` | PASS | 81.2% | 退出码 0/1/2、总结论、Build、输出路径解析、原子写入、终端摘要 |
| `pkg/node` | PASS | 47.3% | nodes.yaml 解析、SSH 覆盖优先级、sudo 封装（密码走 stdin、免密、root）、本地执行/流式/停止/复制、输出流排空 |
| `pkg/artifacts`（新增） | PASS | 81.8% | 台账路径（XDG）、哈希、记录/upsert/删除/并发、损坏台账、非法条目拒绝 |
| `pkg/deps` | PASS | 28.2% | 版本比较、平台探测、资产 URL/校验和、安装优先级与失败路径（下载/回退单测）、安装路径与 existedBefore |
| `pkg/plugin` | PASS | 95.3% | 判定等级排序/Worst、Base 默认 Analyze/Judge、注册表与重复注册 panic |
| `pkg/api` | PASS | 73.1% | 鉴权 401/200、路由/方法、限流、安全头、SSE 事件、健康检查 |
| `pkg/cli` | PASS | 78.5% | 子命令与参数、退出码、JSON 输出、dry-run 与错误提示、`clean` 参数/帮助 |
| `pkg/app` | PASS | 47.3% | 场景/节点/评判加载与合并、计划构建、check-param 校验、过滤、摘要与 JSON、`clean` 规划/安全规则/JSON/扫描 |
| `pkg/runner` | PASS | 47.7% | 预检、依赖缺失失败、并发执行与聚合、fail-fast、清理、超时/取消、台账记录 |
| `plugins/connectivity` | PASS | 100.0% | 存活探测、错误传播、Describe |
| `plugins/cpu` | PASS | 89.1% | 命令参数/sudo、指标计算（busy 50%、load、workers）、错误识别、Describe、默认规则 |
| `plugins/memory` | PASS | 83.3% | 按 MemTotal 计算每 worker 字节数、峰值/OOM 指标、错误识别、Describe、默认规则 |
| `plugins`（Conformance） | PASS | — | connectivity/cpu/memory/example 描述符、空数据 Analyze 无 finding、Judge 确定性/单调性 |
| `pkg/tui` | 未自动测试 | 0% | 交互 TUI 依赖 PTY；见未验证项 |
| `pkg/version`、`cmd/snc`、`pkg/web` | 无单测（`web` 资产由 API 测试加载；`version` 由 CLI 测试间接覆盖） | — | — |

说明：应用层/执行器覆盖率偏低主要来自 SSH 远程路径、交互 sudo 提示与 TUI 渲染；`snc clean` 的本地规划/扫描/安全规则由单元测试覆盖，远端路径由双节点容器 e2e 覆盖。覆盖率数据为 `go test -cover` 在 v0.2.1 提交上的测量值。

## 2. 容器 e2e（OrbStack，Ubuntu 24.04 arm64）

构建：`tests/e2e/run-local.sh arm64` 产出 `dist/e2e/snc-linux-arm64`；stress-ng 由 `scripts/build-stress-ng.sh 0.18.07` 静态编译（`stress-ng 0.18.07`，`--cpu`/`--vm` 冒烟通过）。

### 2.1 单节点（`tests/e2e/container-run.sh`）

| 场景 | 命令要点 | 结果 |
|---|---|---|
| FAIL 路径（默认 Ceph 规则，`memory.targetPercent=20`） | `snc check --scenario ceph --yes --no-tui --duration 1m --check-param memory.targetPercent=20 --check-param memory.workers=2` | 退出码 **1**；`FAIL memory`，finding `peak_mem_percent = 62.5 (expected >= 90)`（规则语义：指标须满足 `>= 90` 才通过，故压测目标 20% 时按预期判失败）；`PASS cpu` |
| PASS 路径（缩短判定 fixture `tests/e2e/ceph-short-criteria.yaml`，加 `--web`） | 同上 + `--criteria ... --web --web-addr 127.0.0.1:8787 --web-user admin --web-password secret` | 退出码 **0**；`connectivity/cpu/memory` 全 PASS；Web：`GET /api/v1/status` 无鉴权 **401**、带 Basic Auth **200**、`GET /` **200**（含 "Server Node Checker"）；最终状态 `passed`；`SIGINT` 后正常退出 |

记录：`/tmp/snc-e2e4.log`（`e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified`）。报告 `dist/e2e/ceph-fail.json`、`dist/e2e/ceph-pass.json` 已人工核对字段与摘要。

### 2.2 双节点 SSH（`tests/e2e/run-multinode.sh`，提交后加入仓库）

控制容器 `snc` 通过 SSH 连接 worker 容器（root + 密钥；`hostKeyPolicy: accept-new`），`nodes.yaml` 只列 worker，控制节点自动加入：

| 检查 | 结果 |
|---|---|
| 预检 | 控制节点 `local control node; root; binary sha256 verified`；worker `SSH key auth OK; root; snc binary dispatched, sha256 verified; stress-ng 0.18.07 (ok)` |
| cpu | 2 节点并发，PASS（各节点 1m） |
| memory | 2 节点并发，PASS（各节点 1m；规则 fixture 与单节点一致） |
| 汇总 | 退出码 **0**，`nodes 2/2 online`，`compute errors 0`，总时长 2m0s；`multi-node e2e OK: [('5db70cae2c5f','online'), ('snc-w1','online')]` |

记录：`/tmp/snc-e2e-multi.log`。此用例验证了 SSH 免密预检、二进制分发与 sha256 校验、远端 stress-ng 执行、多节点聚合与清理。

### 2.3 `snc clean` 清理验证（v0.2.0 新增）

单节点 e2e（`tests/e2e/container-run.sh`）在检查完成后追加清理断言，全部通过（`/tmp/snc-e2e-local-final.log`，结果行 `e2e OK: FAIL path exit=1, PASS path exit=0, web auth/index verified, clean verified`）：

| 检查 | 结果 |
|---|---|
| 台账登记 | `artifacts.json` 记录 `/work/dist/e2e/ceph-fail.json`、`/work/dist/e2e/ceph-pass.json`、`scenarios/catalog.yaml`、`scenarios/ceph/scenario.yaml` |
| `snc clean --dry-run --json` | 退出码 **0**；`dryRun: true`、`schemaVersion: "1"`、列出待删报告；`kept: 0`、`errors: 0`；报告与场景目录仍存在（未删除） |
| `snc clean --yes --json` | 退出码 **0**；删除两份报告与 `/root/.config/snc/scenarios`；台账文件被删除；已安装的 `/usr/local/bin/stress-ng` 与 `/usr/local/bin/snc` 仍可执行（未误删） |
| 幂等 | 第二次 `snc clean --yes` 输出 `nothing to clean` |

双节点 e2e（`tests/e2e/run-multinode.sh` / `tests/e2e/multinode-run.sh`）验证远端清理与运行结束清理：

| 检查 | 结果 |
|---|---|
| 常规运行结束 | 产物通过 `multi-node e2e OK: [('e6c8fe146164', 'online'), ('snc-w1', 'online')] {'connectivity': 'PASS', 'cpu': 'PASS', 'memory': 'PASS'}`；worker 上 `/tmp/snc-*` 无残留，台账无 `remote-dir` 条目 |
| `snc clean --remote` | 在 worker 手工创建 `/tmp/snc-v0.2.0-20260101-000000-abcd` 并在台账追加对应 `remote-dir` 条目；执行 `snc clean --yes --remote --config nodes.yaml --scenarios --json` → 退出码 **0**，`removed: 5`（4 个场景文件 + 远端目录）、`kept: 0`、`errors: 0`；worker 上该目录被删除，报告文件保留 |

缺陷记录：双节点 e2e 首次运行 `snc clean --remote` 时，远端在用检测把候选路径作为 `sh -c` 参数传入，探测进程自身（及 SSH 包装 shell）的 `/proc/*/cmdline` 含该路径，导致目录恒被判 `in use`；修复为沿 PPID 链跳过自身与祖先进程（提交 `cdef9c0`），复测通过。

## 3. Schema 与构建产物检查

- 状态快照 schema：`docs/architecture/schemas/status.schema.json`（draft 2020-12）；`go run ./tests/schema/gen_status` 生成的快照经 `python3 jsonschema` 校验通过（CI 中重复执行）。
- 静态编译：`CGO_ENABLED=0 GOOS=linux GOARCH=amd64|arm64 go build -trimpath` 均成功；CI 执行 `readelf -d | grep NEEDED` 校验（无动态依赖），Release 额外校验无 `INTERP`。
- 场景仓库：`snc scenarios list --remote`（代理 `127.0.0.1:7890`）返回 ceph；`snc scenarios pull` 拉取 `catalog.yaml` + `ceph/*` 成功；`scenarios show ceph` 输出场景与 criteria 路径。

## 4. CI / Release 验证

| 项 | 运行 | 结果 |
|---|---|---|
| CI（首次推送，`1cc93ae`） | run `51768093322` | **success**：gofmt / vet / `go test -race -count=1` / amd64+arm64 静态交叉编译（`readelf` 无 NEEDED）/ status schema 校验 / 内嵌 Web 资产检查 |
| CI（含 e2e job，`6a813b2`） | run `51768970032` | **success**：`test & cross-compile` + `e2e shortened check (ubuntu-latest, sudo path)`；e2e 在 GitHub 托管的 Ubuntu 26.04 amd64（现 runner 镜像）上以非 root 用户通过 `sudo -n` 执行缩短版 ceph 检查并通过报告断言（connectivity/cpu/memory 全 PASS，退出码 0） |
| Release `v0.1.0` | run `51768970076` | **success**：资产 `snc-linux-amd64`（11,727,032 B，sha256 `0261b1e3f896c55c4019a894791817f3851c9b76d7ee300bdcc75d98ce74b118`）、`snc-linux-arm64`（11,075,768 B，sha256 `e8133e1f95d63cf5f4386a0880e7498ac05d2c9cb0043b90ff2a66512c5cc2b5`）、`SHA256SUMS`；无动态依赖（无 INTERP/NEEDED） |
| Release `v0.2.0` 首次构建（`62d9583`） | run `51777298508` | **failure**：`TestLocalStartAndStop` 偶发 `lines = []`（`pkg/node`）；修复于 `8a083dc`（见下） |
| CI（`8a083dc`，含 clean 增量与流修复） | run `51777507649` | **success**：`test & cross-compile` + `e2e shortened check` |
| Release `v0.2.0` | run `51777511987` | **success**：资产 `snc-linux-amd64`（11,858,104 B，sha256 `a85a8d39dc24691cb06285f9e863c40af7271ee6d319f809c4759a8d3e9f894b`）、`snc-linux-arm64`（11,141,304 B，sha256 `aa3ca5cbb945197274b6a20e99bbc2f5ef0193142b5f828cc81de0c9f28711c7`）、`SHA256SUMS` |
| CI（`cdef9c0`，远端在用检测修复） | run `51795963867` | **success**：`test & cross-compile` + `e2e shortened check` |
| Release `v0.2.1` | run `51795967469` | **success**：资产 `snc-linux-amd64`（11,858,104 B，sha256 `b240191165f1b6a75e29f9599e74a0da97320c85f7e9e337f697724728fcb251`）、`snc-linux-arm64`（11,141,304 B，sha256 `6edd556f42f998c50da6a7f485dc963174f51a4ad0fbbc4f6d2afbbab0d47abc`）、`SHA256SUMS` |
| Tools Release `tools-stress-ng-0.18.07` | run `51768438301` | **success**：`stress-ng-linux-amd64`（12,444,064 B）、`stress-ng-linux-arm64`（6,253,864 B）、`SHA256SUMS` 已发布；sha256 已回填 `tools/manifest.json`（amd64 `29c72424…c5ac`，arm64 `3d9ce93b…5ba2`） |

发布产物复核：

- 从 `v0.1.0` Release 下载后分别在 `linux/arm64` 与 `linux/amd64` 容器中运行：`snc version --json` 输出 `commit 6a813b2d`、`platform linux/arm64|amd64`；`snc plugins list` 列出 `connectivity 1.0.0`、`cpu 1.0.0`、`memory 1.0.0`。
- CI 发现并修复的缺陷：`pkg/node/local.go` 的 `Local.Start` 与 `pkg/node/ssh.go` 的 `SSH.Start` 用 `StdoutPipe`/`StderrPipe` 读取输出，而 `cmd.Wait()`/`sess.Wait()` 并发运行并在进程退出后关闭管道读端，快速退出的命令可能丢行（`TestLocalStartAndStop` 偶发 `lines = []`）。最终修复（`8a083dc`）改为 `lineCollector` 写入 `Stdout`/`Stderr`，由 `Wait` 排空 writer 后再关闭并发布结果；SSH 的 `__SNC_PID__` 拦截器在 `Start` 前安装以避免首行竞态。验证：`go test -race -count=30 ./pkg/node/ -run TestLocalStartAndStop`、`go test -race ./pkg/node/` 通过，后续 CI 全绿。

> 注：以上以最后一次绿色 CI（`cdef9c0` / run `51795963867`）为准；仓库后续如仅有文档提交，代码路径不变。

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

## 6. 发布后补验（工具资产与依赖安装）

在 `ubuntu:24.04`（arm64）容器中，用带已钉扎 `tools/manifest.json` 的 `snc` 构建验证 GitHub Release 资产安装路径（日志 `/tmp/snc-deps-e2e.log`）：

| 步骤 | 命令 | 结果 |
|---|---|---|
| 安装前探测 | `snc deps check --scenario ceph` | 退出码 **1**，`summary: 0 ok · 1 missing · 0 outdated · 0 errors`（`stress-ng` missing） |
| 安装 | `snc deps install --scenario ceph --yes` | 退出码 **0**；动作 `stress-ng github ok — install -m 0755 <downloaded:stress-ng> /usr/local/bin/stress-ng`；下载经 HTTPS 代理、sha256 与 manifest 一致后安装 |
| 安装后探测 | `snc deps check --scenario ceph` | 退出码 **0**，`stress-ng 0.18.0 → 0.18.07 OK`；`stress-ng --version` 输出 `stress-ng, version 0.18.07 (gcc 13.3.0, aarch64 Linux ...)`；`--json` 输出 schemaVersion 1 的 deps 结构 |

该验证同时覆盖：`snc scenarios pull --force` 从公开场景仓库拉取、`deps` 从 GitHub Release 下载静态资产并以 manifest sha256 校验、安装到 `/usr/local/bin`、重新探测；代理通过 `HTTPS_PROXY`/`HTTP_PROXY` 传递。
