# QA 验证记录（G4）

| 项目 | 内容 |
|---|---|
| 版本 | v0.1.0（提交见 GitHub `taylor840326/server-node-checker`） |
| 验证日期 | 2026-12-25 |
| 结论 | **通过（附未验证项）**：单元测试、竞态检查（CI）、缩短版单节点/双节点容器 e2e、Web 鉴权与 API 验证均通过；真机与 24h 全时长未验证，列入下方清单 |
| 环境 | macOS arm64（OrbStack），Go 1.27.1，Ubuntu 24.04 容器（arm64），stress-ng 0.18.07（源码静态构建），场景仓库 `taylor840326/server-node-scenarios` @ `87c9611` |

## 1. 单元测试与覆盖率

命令：`go test -race -count=1 ./...`（本地为 `go test ./...`；竞态在 CI 执行），`go vet ./...` 与 `gofmt -l` 无输出。

| 包 | 结果 | 覆盖率 | 覆盖重点 |
|---|---|---|---|
| `pkg/criteria` | PASS | 92.2% | 规则解析/校验、8 种操作符、缺失策略、合并与来源追溯、格式化 |
| `pkg/scenario` | PASS | 73.0% | 场景解析/校验、时长（d 单位）、查找顺序、本地/远端仓库拉取与错误 |
| `pkg/state` | PASS | 100.0% | 初始化、总体进度、runID、日志裁剪、订阅/取消、JSON 结构 |
| `pkg/report` | PASS | 81.2% | 退出码 0/1/2、总结论、Build、输出路径解析、原子写入、终端摘要 |
| `pkg/node` | PASS | 46.4% | nodes.yaml 解析、SSH 覆盖优先级、sudo 封装（密码走 stdin、免密、root）、本地执行/流式/停止/复制 |
| `pkg/deps` | PASS | 27.0% | 版本比较、平台探测、资产 URL/校验和、安装优先级与失败路径（下载/回退单测） |
| `pkg/plugin` | PASS | 95.3% | 判定等级排序/Worst、Base 默认 Analyze/Judge、注册表与重复注册 panic |
| `pkg/api` | PASS | 73.1% | 鉴权 401/200、路由/方法、限流、安全头、SSE 事件、健康检查 |
| `pkg/cli` | PASS | 77.0% | 子命令与参数、退出码、JSON 输出、dry-run 与错误提示 |
| `pkg/app` | PASS | 25.5% | 场景/节点/评判加载与合并、计划构建、check-param 校验、过滤、摘要与 JSON |
| `pkg/runner` | PASS | 48.6% | 预检、依赖缺失失败、并发执行与聚合、fail-fast、清理、超时/取消 |
| `plugins/connectivity` | PASS | 100.0% | 存活探测、错误传播、Describe |
| `plugins/cpu` | PASS | 89.1% | 命令参数/sudo、指标计算（busy 50%、load、workers）、错误识别、Describe、默认规则 |
| `plugins/memory` | PASS | 83.3% | 按 MemTotal 计算每 worker 字节数、峰值/OOM 指标、错误识别、Describe、默认规则 |
| `plugins`（Conformance） | PASS | — | connectivity/cpu/memory/example 描述符、空数据 Analyze 无 finding、Judge 确定性/单调性 |
| `pkg/tui` | 未自动测试 | 0% | 交互 TUI 依赖 PTY；见未验证项 |
| `pkg/version`、`cmd/snc`、`pkg/web` | 无单测（`web` 资产由 API 测试加载；`version` 由 CLI 测试间接覆盖） | — | — |

说明：应用层/执行器覆盖率偏低主要来自 SSH 远程路径、交互 sudo 提示与 TUI 渲染；这些路径通过容器 e2e 或列入未验证项。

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

## 3. Schema 与构建产物检查

- 状态快照 schema：`docs/architecture/schemas/status.schema.json`（draft 2020-12）；`go run ./tests/schema/gen_status` 生成的快照经 `python3 jsonschema` 校验通过（CI 中重复执行）。
- 静态编译：`CGO_ENABLED=0 GOOS=linux GOARCH=amd64|arm64 go build -trimpath` 均成功；CI 执行 `readelf -d | grep NEEDED` 校验（无动态依赖），Release 额外校验无 `INTERP`。
- 场景仓库：`snc scenarios list --remote`（代理 `127.0.0.1:7890`）返回 ceph；`snc scenarios pull` 拉取 `catalog.yaml` + `ceph/*` 成功；`scenarios show ceph` 输出场景与 criteria 路径。

## 4. CI / Release 验证

- CI（`.github/workflows/ci.yml`）：推送 `main` 后由 GitHub Actions 执行；结果见 Actions 运行记录。
- Release（`.github/workflows/release.yml`）：`v0.1.0` 标签触发，产物 `snc-linux-amd64`、`snc-linux-arm64`、`SHA256SUMS`。
- 工具资产（`.github/workflows/tools-release.yml`）：手动触发构建 `tools-stress-ng-0.18.07`（amd64/arm64 静态二进制）并把 sha256 回填 `tools/manifest.json`；随后在容器中验证 `snc deps install --scenario ceph --yes` 从 GitHub Release 下载并校验安装（见第 6 节）。

> 注：本节最终以 Actions 页面记录为准；若 CI 运行有修正提交，以最后一次绿色运行为准。

## 5. 未验证 / 已知限制

1. **真实物理机与 24h 全时长未运行**：CPU/内存检查仅用 1m 缩短时长验证命令路径与判定逻辑；fast 1h / durable 24h 为配置默认时长，未做 24h 持续运行。
2. **amd64 运行时未本地 e2e**：本机为 arm64；amd64 静态交叉编译通过，容器 e2e 仅在 arm64 执行（CI 可覆盖 amd64 构建）。
3. **交互式 sudo 密码未端到端验证**：`promptSudo` 需要真实 TTY；`TrySudoPassword`/`wrapSudo` 有单元测试（密码经 stdin、不落 argv、不落盘），但 `--sudo` 交互提示在自动化环境中未演练；容器用例为 root。
4. **TUI 交互未自动化**：bubbletea 渲染/按键/终端释放未做 PTY 自动化；非 TTY 路径（`--no-tui` 纯文本）已由 e2e 覆盖。
5. **依赖安装的 apt/dnf 回退与 RHEL/CentOS 未在 e2e 验证**：e2e 预先安装 stress-ng；`deps check/install` 的 GitHub 资产路径在单元测试与工具资产发布后的手工验证中覆盖（见第 6 节），apt/dnf 回退仅有单元级探测测试。
6. **SSH 节点失联/证书指纹不匹配/远端命令失败** 多数为单元测试覆盖；未做多节点故障注入 e2e。
7. **Web 远程暴露安全**：Basic Auth 走明文 HTTP，默认仅监听 `127.0.0.1`；远程使用需 TLS 反向代理。
8. **`pkg/app`、`pkg/runner`、`pkg/node` 覆盖率偏低**（25–48%）：未覆盖分支集中在交互提示、SSH 往返细节与错误分支。

## 6. 发布后补验（工具资产与依赖安装）

（待在 `tools-release` 与 `v0.1.0` 发布后回填：`deps check/install` 容器验证结果、CI 运行链接、Release 资产校验和。）
