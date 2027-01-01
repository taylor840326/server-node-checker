[English](README.md) | 简体中文

# Server Node Checker (snc)

<img src="design/icon/snc-icon-128.png" width="100" align="right" alt="snc icon">

**面向服务器交付前的硬件环境检查框架**：单个静态 Go 二进制，把「采集数据 → 按场景标准评判 → 给出 PASS/FAIL 结论」做成可扩展的插件体系；插件实现独立成仓库（`server-node-checker-plugins`），以预编译二进制在节点本地运行（连通性 / CPU / 内存 / 示例 / iperf2 网络插件，以及 v0.5.1 的 AMD-EPYC 与独立的存储/主机/硬件/BMC 插件），随工具提供多节点 SSH 编排、终端 TUI、状态 API 与只读 Web 控制台。

- GitHub 仓库：<https://github.com/taylor840326/server-node-checker>
- 场景仓库（公开）：<https://github.com/taylor840326/server-node-scenarios>
- 插件仓库（公开）：<https://github.com/taylor840326/server-node-checker-plugins>（`connectivity`、`stress-ng-cpu`（检查 `cpu`）、`stress-ng-mem`（检查 `memory`）、`example`、`iperf2` 及 v0.5.1 的 `amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu`、`sysdisk`/`datadisk`、`host-baseline`、`dmi`、`nic-link`、`ipmi` 源码 + `plugins-v*` Release 插件二进制）
- 场景仓库（公开）：<https://github.com/taylor840326/server-node-scenarios>（`example` 1.0.4 与 v0.5.1 的 `amd-epyc` 1.0.0）
- 模块路径：`github.com/taylor840326/server-node-checker`，许可证 Apache-2.0（[LICENSE](LICENSE)）
- 当前状态：**G0–G5 完成，v0.7.0 已发布**（[Release v0.7.0](https://github.com/taylor840326/server-node-checker/releases/tag/v0.7.0)）：v0.7.0 将 iperf2 的网卡地址从 `nodes.yaml` 迁入场景检查项参数 `options.nics.<node>.<nic>: <address>`（嵌套映射、严格校验；废弃的 `options.nic` 与列表/字符串形式均报错；`nodes.yaml` 中的 `nics` 报错并给出迁移提示），TUI/Web 页面保持不变（隐藏节点网卡行，Markdown 显示 `-`），`--check-param` 支持 JSON 对象/数组值，并发布 `iperf2` 2.0.0、插件 Release `plugins-v0.1.10` 与场景 Release `v1.2.0`（`example` 1.0.3）。插件 Release `plugins-v0.1.11` 将 `cpu` 与 `memory` 插件更名为 `stress-ng-cpu` 与 `stress-ng-mem`（均为 2.0.0；检查项 ID 仍为 `cpu` 与 `memory`），配套场景 Release `v1.3.0`（`example` 1.0.4）更新插件引用。v0.6.2 新增跨节点一致性规则（`Data.Consistency`，仅协议扩展，TUI/Web 无变化）：插件可声明需要在节点间保持一致的指标，只有偏离多数的异常节点会收到 WARN finding（以多数值为准；票数相同/全不相同则所有节点 WARN；单节点运行时从而产生一条 SKIP 一致性 finding）。配套插件 Release `plugins-v0.1.9` 发布 `datadisk` 1.1.0，支持正则/通配符设备模式与跨节点数据盘数量一致性。v0.6.1 新增版本更新检查与自升级（`snc version --check` / `snc version --upgrade`、交互式终端自动提示、24 小时检查缓存，支持 Linux amd64/arm64），并为每个插件提供中英文 README 与双语 Agent Skill（`skills/<name>/SKILL.md`）。v0.6.0 将报告默认格式改为 Markdown（`--report-format markdown|json`），把每个 FAIL/ERROR 检查项的原因实时打印到 stderr（TUI 退出后补打），并扩展 `iperf2`：支持 bond/VLAN/veth 网卡名、按 NIC 配置 `baselineMbps` 覆盖与 `pairMode`（默认 `same-device`，`cross-device` 测不同网卡且不同网段的配对）；配套插件 Release `plugins-v0.1.5`。v0.5.1 扩展插件结果协议 `Data.Findings`（外部插件可上报自身生成的 findings 与 SKIP 判定；TUI/Web 无变化），配套发布插件 Release `plugins-v0.1.4`（新增 10 个 AMD-EPYC、存储、主机、DMI、网卡链路与 IPMI 插件）与场景 Release `v1.1.0`（`amd-epyc` 1.0.0）。历史：v0.1.0 交付框架 + CPU/内存检查 + Example 场景；v0.2.0 新增 `snc clean` 清理命令；v0.2.1 修复远端清理的在用检测与命令输出流竞态；v0.3.0 将插件拆分为独立仓库，新增外部插件协议 v1、`snc plugins add/update/remove/list` 与插件仓库管理；v0.4.0 将外部工具清单 `manifest.json` 与 `tools-stress-ng-*` Release 迁入插件仓库，`snc deps` 从插件仓库解析工具规格并扩展路径/版本探测字段；v0.5.0 新增以太网 `iperf2` 全网吞吐检查（覆盖全部节点对、含控制节点、正向 + `-R`、`ethtool` 协商速率基线、90% 阈值、多网卡、runner 串行调度节点对）——作为新插件 `iperf2` 提供，依赖 `iperf >= 2.1.0`/`ethtool`，`nodes.yaml` 支持配置网卡地址，Web/TUI 增加节点对结果表，`example` 场景 1.0.2 默认禁用 `iperf2`（系统盘/数据盘/RDMA 检查仍为 v2 规划）
  - v0.6.0：`snc check` 报告默认改为 Markdown（`.md`），支持 `--report-format markdown|json`；每个失败/错误检查项的 `[FAIL]`/`[ERROR]` 原因实时打印到 stderr（TUI 退出后补打）；`iperf2` 插件支持 bond/VLAN/veth 风格网卡名（`bond0`、`eth0.3100`、`eth0@if7`）、按 NIC 配置 `baselineMbps` 覆盖，并新增 `pairMode`（默认 `same-device`，可选 `cross-device` 进行不同网卡、不同网段的配对打流）。
- 插件文档：`server-node-checker-plugins` 中每个插件都有 `docs/<name>/README.md`（英文）与 `docs/<name>/README.zh-CN.md`（中文），说明用途、检查项与判定、依赖、参数及使用示例，并在 `skills/<name>/SKILL.md` 提供双语 Agent Skill。

## 为什么用它

- **场景驱动**：同一套插件按不同场景（如 Example）的标准评判；场景和默认判定规则放在独立公开仓库 `server-node-scenarios`，不重新发版即可更新。
- **一条命令多节点**：控制节点通过纯 Go SSH（不依赖系统 ssh）分发自身二进制并在节点上执行检查，控制节点自身参与检查。
- **插件即检查项**：插件 = 一个硬件检查项（CPU、内存、系统盘、数据盘、以太网、RDMA…），最小能力为 `Collect → Analyze → Judge`；支持通用指标规则引擎，也允许插件自定义判定。插件实现独立成仓库、按需从插件仓库（官方或私有/定制）拉取预编译二进制并在目标节点本地执行。
- **对交付工程师友好**：多色终端 TUI、单页 Web 控制台（`--web`，Basic Auth）、JSON 状态 API（`/api/v1/status`、SSE `/api/v1/events`）、Markdown/JSON 报告（默认 Markdown）与终端摘要。
- **单二进制、少依赖**：`CGO_ENABLED=0` 静态编译，支持 Linux amd64/arm64（Ubuntu 22.04/24.04/26.04、RHEL 8/9/10 及 CentOS/Rocky）。

## 首版范围（v0.1.0，v0.2.x / v0.3.0 增量补充）

| 能力 | 说明 |
| --- | --- |
| 框架 | 插件协议 v1（外部静态二进制 + stdio NDJSON）、场景/评判 YAML、规则引擎（`== != > >= < <= in not_in between`、缺失策略、来源可追溯）、状态快照与事件总线、报告、退出码 `0/1/2` |
| 插件（独立仓库） | `server-node-checker-plugins` 提供 `connectivity`（SSH 免密/提权/二进制分发预检）、`stress-ng-cpu`（检查 `cpu`：stress-ng 全核压测，判定计算错误）、`stress-ng-mem`（检查 `memory`：stress-ng 填充整机 MemTotal 的 80%，持续换页，判定计算错误与 OOM）、`example`、`iperf2`（v0.5.0：全部节点对之间的全网 TCP 吞吐，含控制节点全部参与，串行执行，正向 + `-R`，发起节点 `ethtool` 速率基线，≥ 90% 通过，多网卡）以及 v0.5.1 的 `amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu`、`sysdisk`/`datadisk`、`host-baseline`、`dmi`、`nic-link`、`ipmi`（插件 Release `plugins-v0.1.4`）；`snc plugins add/update/remove/list` 管理插件仓库与来源 |
| 以太网 iperf2（v0.7.0） | 插件/检查项 `iperf2` 2.0.0：网卡地址只配置在场景检查项参数 `options.nics.<node>.<nic>: <IP 或 IP/CIDR>`（节点 → 网卡 → 地址；不带前缀默认 IPv4 `/24`、IPv6 `/64`）；`nodes.yaml` 中**禁止**再写 `nics`（报错并提示迁移）。`same-device`（默认）对每个节点都配置且同名同网段的 NIC 做全网互打；`cross-device` 测试已配置且网卡名、网段不同的组合。旧参数 `options.nic` 与列表/字符串形式的 `options.nics` 均被拒绝。所有节点启动 `iperf -i1 -s` 服务端，runner 串行运行有向客户端，`-P 32`、端口 5001、单方向时长 = 检查时长；先正向再反向 `-R`；基线取发起节点 `ethtool` 协商速率，也可用 `baselineMbps` 覆盖（标量或按 NIC 映射）；恰好 90% 通过，速率无效 → SKIP 并提示复测，低于 90% → 继续全部测试后 FAIL；超时自动延长；Web/TUI/Markdown 不再显示节点 NIC 行（Markdown 节点显示 `-`）；工具 `iperf >= 2.1.0` + `ethtool` 来自插件清单 |
| 外部插件管理（v0.3.0） | 默认预置官方仓库 `official`；支持添加私有/定制仓库（`snc plugins add <owner/repo|URL|local-dir> --yes`）、`update` 刷新、`remove` 只删登记与 catalog（不级联删已下载文件）、`list` 输出 `SOURCE/REPO`；下载需 `--yes`；多仓库同名冲突报错；二进制在每个目标节点本地分发并校验 sha256 执行 |
| 场景 | `example` 1.0.4（`fast` 1h / `durable` 24h，均可 `--duration` 或场景内覆盖；v0.5.0 新增默认禁用的 `iperf2`，fast 每方向 1m / durable 每方向 5m，可用 `--check-param iperf2.enabled=true` 启用）；v0.5.1 场景仓库 v1.1.0 新增 `amd-epyc` 1.0.0（connectivity + `amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu`，fast 1m / durable 5m） |
| 多节点 | `--config nodes.yaml` 指定节点；支持 root 直接执行、普通用户免密 sudo、以及 **sudo 交互密码**（TTY 下掩码输入、仅存内存、可复用全部节点） |
| 依赖 | `snc deps check|install --scenario example [--yes]`；安装优先级：GitHub 预编译静态资产（优先 stress-ng、iperf2、ethtool，sha256 校验）→ apt → dnf(EPEL)；支持 `HTTPS_PROXY`/`HTTP_PROXY`；工具包括 `stress-ng >= 0.18.0`（CPU/内存），启用 `iperf2` 时还包括 `iperf >= 2.1.0` + `ethtool >= 1.0`；v0.5.1 插件另外声明 `dmidecode >= 3.0`、`smartmontools >= 7.0`、`ipmitool >= 1.8.18`，均由插件仓库 `manifest.json` 提供 |
| 呈现 | TUI（bubbletea/lipgloss，英文多色）、`--web` 只读 Web 控制台、状态 API、Markdown/JSON 报告（默认 Markdown）+ 终端摘要 |
| 清理（v0.2.0，v0.2.1 修复，v0.3.0 默认含插件） | `snc clean`：按生成物台账清理报告/日志/拉取场景/插件二进制与缓存/本地临时残留；`--remote --config nodes.yaml` 清理远端临时目录，`--tools` 删除 `snc` 新装的工具二进制；`--dry-run` 预览、`--yes` 确认；修改过的文件需 `--force`；系统软件包与 `known_hosts` 永不清理 |
| 预留 | RDMA（`amd-rdma`/Mellanox）仍为后续工作；`sysdisk`/`datadisk` 已作为独立插件列入 catalog `plugins-v0.1.4`（不在 `example` 中）；以太网 `iperf2` 已在 v0.5.0 实现 |

## 安装

从 GitHub Release 下载静态二进制（Linux）：

```bash
curl -LO https://github.com/taylor840326/server-node-checker/releases/download/v0.7.0/snc-linux-amd64
# 或 snc-linux-arm64
chmod +x snc-linux-amd64
sudo mv snc-linux-amd64 /usr/local/bin/snc
snc version
snc version --check     # 询问 GitHub Releases 是否有新版本
snc version --upgrade   # 下载、校验 SHA-256 并替换当前二进制（Linux amd64/arm64）
```

从源码构建（Go ≥ 1.24）：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -X github.com/taylor840326/server-node-checker/pkg/version.Version=v0.7.0" \
  -o snc ./cmd/snc
```

## 快速开始

```bash
# 1. 拉取场景（默认从公开仓库 server-node-scenarios 拉取到 ~/.config/snc/scenarios）
snc scenarios pull
snc scenarios list
snc scenarios show example

# 2. 拉取插件仓库（默认官方仓库 official → 独立仓库 server-node-checker-plugins），列出插件
snc plugins update --yes
snc plugins list --deps
snc plugins add <owner/repo|URL|local-dir> --name myplugins --yes   # 可选：定制/私有插件仓库

# 3. 检查/安装节点依赖（按场景启用的插件推导：stress-ng >= 0.18.0，启用 iperf2 时另有 iperf >= 2.1.0 与 ethtool）
snc deps check  --scenario example
snc deps install --scenario example --yes

# 4. 执行检查（压测类操作必须显式 --yes）
snc check --scenario example --yes
snc check --scenario example --yes --duration 1m --no-tui   # 缩短验证
snc check --scenario example --yes --config nodes.yaml --profile durable
snc check --scenario example --yes --web --web-addr 127.0.0.1:8787

# 5. 清理本工具生成的产物（先预览，再确认；真删必须 --yes）
snc clean --dry-run
snc clean --yes                         # 报告 / 日志 / 拉取场景 / 插件 / 本地临时残留
snc clean --yes --reports --logs        # 只清指定类别
snc clean --yes --tools                 # 清理 snc 新装的工具二进制
snc clean --yes --remote --config nodes.yaml   # 连同远端临时目录/工具
```

默认只检查控制节点自身；要在多节点上执行，用 `--config nodes.yaml` 描述节点：

```yaml
apiVersion: snc/v1
kind: NodeConfig
ssh:
  user: ubuntu            # 可选，默认当前用户
  port: 22
  key: ~/.ssh/id_ed25519  # 可选，默认依次尝试 id_ed25519 / id_rsa / ssh-agent
  timeout: 10s
  hostKeyPolicy: accept-new   # accept-new（TOFU）或 strict
nodes:
  - name: snc-01
    address: 10.24.8.11
    role: control         # control 使用本地执行，worker 通过 SSH
    labels: { rack: r1 }
  - name: snc-02
    address: 10.24.8.12
    role: worker
  - name: snc-03
    address: 10.24.8.13
    role: worker
```

- 控制节点通过 SSH 编排 worker：预检阶段验证 SSH 免密、提权能力（root 或 `sudo -n`，或 TTY 下交互输入 sudo 密码）、分发自身二进制（`/tmp/snc-<version>-<runID>/snc`，运行后清理）并校验 sha256。
- 节点连通性/SSH 免密不满足时运行中止，按执行错误退出（退出码 2）并给出修复提示。
- 报告默认以 **Markdown** 写到当前目录 `snc-<scenario>-<YYYYMMDD-HHMMSS>.md`；`--report-format markdown|json` 选择格式（默认 `markdown`）；`--output <file|dir|->` 可改路径；`-` 将报告输出到 stdout（摘要与失败原因走 stderr）。失败或错误的检查项会在发生时把 `[FAIL]`/`[ERROR]` 行（检查名、节点与原因）实时打印到 stderr，TUI 退出后再补打一次；`--quiet` 仍会抑制普通摘要，但不抑制这些失败行。
- 退出码：`0` 全部通过；`1` 存在 FAIL；`2` 执行错误（含中断、SSH/依赖问题）。
- 产物清理：`snc clean --dry-run` 预览、`snc clean --yes` 清理本工具生成的文件；台账位于 `$XDG_STATE_HOME/snc/artifacts.json`（默认 `~/.local/state/snc/artifacts.json`）；系统软件包、`known_hosts`、生成前已存在的文件与手工修改过的文件不会被自动删除。

插件仓库管理（v0.3.0）：

```bash
snc plugins list --json                 # 列出已下载插件，含 source / repo / repoUrl / dependencies
snc plugins update --yes                # 刷新所有仓库 catalog 与二进制（或 snc plugins update <name> --yes）
snc plugins remove myplugins            # 只删仓库登记与 catalog 缓存；已下载二进制保留给 snc clean 清理
snc clean --dry-run                     # 默认本地类别包含插件（--plugins 可单独指定）
```

完整参数、默认值与示例见 [docs/architecture/cli-reference.zh-CN.md](docs/architecture/cli-reference.zh-CN.md)。

## 场景与评判规则

场景仓库结构：

```
server-node-scenarios/
├── catalog.yaml                     # 场景目录：name / version / path / minSncVersion
└── scenarios/
    └── example/
        ├── scenario.yaml            # 场景定义：checks、profile 时长、插件选项
        ├── criteria-default.yaml    # 默认评判规则（可被 --criteria 覆盖）
        ├── README.md
        └── README.zh-CN.md
```

评判规则语义：`规则 = <metric> <op> <value> => <severity>`，**实际指标满足条件则通过**，不满足时按 `severity`（`fail`/`warn`）给出结论；例如 `compute_errors == 0 fail` 表示计算错误必须为 0，`peak_mem_percent >= 80 fail` 表示内存必须真正压到整机 MemTotal 的 80%。规则合并顺序：插件默认 `<` 场景 `criteria-default.yaml` `<` 用户 `--criteria`（同 metric 覆盖，来源记录在 `ruleFrom`）。指标缺失由 `missing: error|warn|ignore` 决定。

场景查找顺序：显式路径 → `--scenario-dir` → `$SNC_SCENARIO_DIR` → `./scenarios` → `~/.config/snc/scenarios`。

## 插件仓库与外部插件

- 插件实现位于独立仓库 [server-node-checker-plugins](https://github.com/taylor840326/server-node-checker-plugins)：`plugins/{connectivity,stress-ng-cpu,stress-ng-mem,example}` 源码 + `cmd/snc-plugin-*/` 入口 + `catalog.yaml` + `manifest.json`；Release tag `plugins-v<version>` 发布 linux/amd64/arm64 静态二进制与 checksums，`tools-stress-ng-<version>` 发布 stress-ng 双架构静态资产。
- `snc` 默认预置官方仓库 `official`（注册表 `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`，默认 `~/.config/snc/plugins/repos.yaml`）；插件 catalog 与二进制缓存位于 `$XDG_DATA_HOME/snc/plugins/<repo>/...`（默认 `~/.local/share/snc/plugins/`）。
- 首次检查前执行 `snc plugins update --yes`（缺 `--yes` 只打印计划并退出 2）；场景与 `deps` 引用的插件名必须在已下载 catalog 中，否则退出 2 并提示。
- 插件协议 v1：`snc` 在预检阶段按目标节点平台把 `snc-plugin-<name>` 分发到节点（worker 到 `/tmp/snc-<version>-<runId>/plugins/`，sha256 校验），插件进程在节点本地执行（`describe`/`collect`，`SNC_REQUEST_B64` 传请求，stdout NDJSON 事件）。
- `snc plugins remove <name>` 不删除已下载的插件二进制/依赖，统一由 `snc clean`（默认含插件）清理；插件二进制与 catalog 登记到生成物台账（`type=plugin`）。

## Web 控制台与 API

`--web` 显式开启（只读，默认监听 `127.0.0.1:8787`），Basic Auth 默认用户 `admin`：未指定 `--web-password` 时生成随机密码并在启动时打印一次。运行结束后 Web 保持打开直到 `Ctrl-C`，便于查看最终结论；页面无外部资源、由 `go:embed` 内嵌在二进制中。

| 端点 | 说明 |
| --- | --- |
| `GET /api/v1/healthz` | 存活检查（免鉴权） |
| `GET /api/v1/status` | 当前状态快照 JSON（schemaVersion `"1"`，结构见 [status.schema.json](docs/architecture/schemas/status.schema.json)） |
| `GET /api/v1/events` | SSE 状态事件流（15s 心跳，支持 `Last-Event-ID`） |

> 安全提示：Basic Auth 走明文 HTTP，默认只监听本机；远程暴露请放在 TLS 反向代理之后。API 有每 IP 限流与安全响应头。

## 外部工具与依赖分发

- CPU/内存检查依赖 `stress-ng >= 0.18.0`；`iperf2` 检查另需 `iperf >= 2.1.0`（用于 `-R`）与 `ethtool >= 1.0`。v0.5.1 插件声明 `dmidecode >= 3.0`（`amd-memory`、`dmi`）、`smartmontools >= 7.0`（`sysdisk`、`datadisk`）、`ethtool >= 5.0`（`nic-link`）与 `ipmitool >= 1.8.18`（`ipmi`）；`amd-cpu`/`amd-numa`/`amd-iommu`/`host-baseline` 无外部工具依赖。`snc deps install --scenario example --yes` 会按顺序尝试：插件仓库 GitHub Release 静态资产（带 sha256 校验；`stress-ng`、`iperf2`（安装为 `/usr/local/bin/iperf`）与 `ethtool`（安装为 `/usr/local/bin/ethtool`）均提供 `linux/amd64`、`linux/arm64` 静态资产）→ `apt` → `dnf`（RHEL 允许 EPEL）。资产或对应 Release 不可用时，依次回退到 apt、dnf。也可在 `snc check` 时用 `--install-deps --yes` 自动安装。当 `iperf2` 禁用（example 默认）时，`iperf`/`ethtool` 不属于依赖集。
- 外部工具清单 `manifest.json` 随插件仓库分发（v0.4.0 起）：`snc plugins add/update --yes` 在拉取插件 `catalog.yaml` 时一并拉取/校验并缓存到 `~/.local/share/snc/plugins/<repo>/manifest.json`；`snc deps` 按声明该依赖的插件所属仓库解析工具规格（多仓库不同定义会报错；缺失条目回退 PATH 与 apt/dnf）。manifest 可选 `paths`/`versionArgs`/`versionPattern` 探测字段；可执行文件存在但版本无法解析且要求最低版本时为 `unknown`，`deps install` 拒绝覆盖安装。
- 清单与工具发布流程维护在 [server-node-checker-plugins](https://github.com/taylor840326/server-node-checker-plugins)：其 `manifest.json` 钉扎 `repo/releaseTag/assets/sha256`。`tools-release.yml` 构建静态 `stress-ng`（amd64/arm64，`scripts/build-stress-ng.sh`）并发布 `tools-stress-ng-<ver>`；`tools-release-iperf2-ethtool.yml` 构建静态 iperf2 与 ethtool（`scripts/build-iperf2.sh`、`scripts/build-ethtool.sh`），分别发布 `tools-iperf2-<ver>` 与 `tools-ethtool-<ver>`，执行静态链接/版本/回环冒烟测试并回填 `manifest.json` 校验和。主仓库不再内嵌 `tools/manifest.json`；旧 `tools-stress-ng-0.18.07` 主仓库 Release 仅保留兼容 v0.3.0。
- 所有依赖安装写入 `/usr/local/bin`（`--install-dir` 可改），临时目录与下载内容原子替换；支持 `HTTP_PROXY`/`HTTPS_PROXY`。

## 开发与测试

```bash
go test ./...                 # 单元测试
go test -race ./...           # CI 同样执行
go vet ./... && gofmt -l cmd pkg tests

# 缩短版容器 e2e（Ubuntu 24.04 容器，需 Docker/OrbStack；约 4 分钟）
# 自动克隆/更新 server-node-checker-plugins 并构建本地插件仓库 fixture
tests/e2e/run-local.sh arm64

# 状态快照 schema 校验（需要 python3 + jsonschema）
go run ./tests/schema/gen_status > /tmp/status.json
python3 -c 'import json,jsonschema; jsonschema.validate(json.load(open("/tmp/status.json")), json.load(open("docs/architecture/schemas/status.schema.json")))'
```

CI/CD（GitHub Actions）：

- [ci.yml](.github/workflows/ci.yml)：gofmt、`go vet`、`go test -race`、linux amd64/arm64 静态交叉编译、status schema 校验、内嵌 Web 资产检查。
- [release.yml](.github/workflows/release.yml)：推送 `v*` 标签时构建并发布 `snc-linux-amd64`、`snc-linux-arm64` 与 `SHA256SUMS`。每次发布必须在 `.github/release-notes/<tag>.md` 提供中英文变更说明，缺少该文件时工作流直接失败；已存在的 Release 会同步更新说明。
- 插件仓库 [server-node-checker-plugins](https://github.com/taylor840326/server-node-checker-plugins) 的 `.github/workflows/`：`ci.yml`（gofmt / vet / test / 双架构构建 / catalog 与 manifest 校验）、`release.yml`（推送 `plugins-v*` tag 时构建并发布插件二进制、catalog 与 checksums，并回填 catalog sha256）、`tools-release.yml`（手动触发，构建静态 `stress-ng`、发布 `tools-stress-ng-<ver>` Release 并回填 `manifest.json`）与 `tools-release-iperf2-ethtool.yml`（手动触发，构建静态 iperf2/ethtool，分别发布 `tools-iperf2-<ver>`、`tools-ethtool-<ver>`，执行静态链接/版本/回环冒烟测试并回填 `manifest.json`）。

## 仓库结构

```
cmd/snc/            入口（初始化外部插件宿主）
pkg/
  plugin/           插件 SDK 与协议 v1（契约、注册表、stdio NDJSON、pluginmain 入口、plugintest 套件、节点对 SDK + ethtool 解析）
  pluginrepo/       插件仓库管理（注册表、catalog 拉取校验、下载/更新/移除、外部插件宿主）
  criteria/         规则引擎（解析/合并/评判）
  scenario/         场景加载、校验、远端仓库拉取
  state/            状态快照、进度、日志、事件订阅
  node/             Executor 接口、本地执行器、SSH 执行器、sudo 封装、nodes.yaml
  deps/             工具清单解析（来自插件仓库）、探测、安装（GitHub→apt→dnf）
  artifacts/        生成物台账（记录/校验/移除 snc 生成的产物，供 snc clean 使用）
  runner/           多节点编排、预检、并发执行、节点对（iperf2）调度、聚合、清理
  report/           Markdown/JSON 报告、退出码、终端摘要
  tui/              bubbletea TUI（含 IPERF2 RESULTS 表）
  api/              HTTP API / SSE / Basic Auth / 限流 / 安全头
  web/              go:embed 单页控制台（含 iperf2 节点对结果）
  app/ cli/         应用流程（含 clean）与 cobra 命令
docs/               需求分析、架构、CLI 参数说明、状态 schema、QA 记录
design/demo/        评审用前端 Demo（与 Web 端视觉一致）
design/icon/        应用图标（SVG / PNG 16–1024 / ICO / ICNS，见 design/icon/README.md）
scripts/            工具构建脚本（含 build-icons.sh 生成图标集）
tests/e2e/          容器 e2e 脚本与缩短判定 fixture（含 build-plugin-repo.sh 插件仓库 fixture）
# 插件实现（connectivity/stress-ng-cpu/stress-ng-mem/example/iperf2 源码、cmd/snc-plugin-*、catalog.yaml、manifest.json、Release/工具发布工作流、build-stress-ng.sh）
# 位于独立仓库：https://github.com/taylor840326/server-node-checker-plugins
```

## 文档

- [需求分析](docs/product/requirements-analysis.zh-CN.md)（G0 已确认 v0.9，D-01~D-70，含 `snc clean` FR-16、外部插件仓库 FR-17、工具清单迁入插件仓库 FR-18 与以太网 iperf2 全网检查 FR-19）
- [架构设计](docs/architecture/architecture.zh-CN.md)（v1.0，含生成物台账/清理 ADR-013、插件仓库/外部插件 ADR-014、外部工具清单 ADR-015、runner 集中节点对调度 ADR-016 与以太网 iperf2 检查 ADR-017）
- [CLI 参数说明](docs/architecture/cli-reference.zh-CN.md)（v1.4 冻结，含 `snc clean`、外部插件仓库命令、外部工具清单与以太网 iperf2 检查）
- [状态快照 schema](docs/architecture/schemas/status.schema.json)
- [QA 验证记录](docs/qa/test-report.zh-CN.md)
- [前端 Demo](design/demo/index.html)（评审用，模拟数据；真实控制台为 `--web`；iperf2 Web/TUI 评审稿与截图见 [design/demo/iperf2/](design/demo/iperf2/)）
- [图标资产](design/icon/README.md)（SVG / PNG 16–1024 / ICO / ICNS，`scripts/build-icons.sh` 重新生成）

## 已知限制（v0.5.1）

- 已实现检查：连通性、CPU、内存与以太网 iperf2（`example` 中默认禁用），以及 v0.5.1 插件 catalog 新增项（`amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu` 用于 `amd-epyc` 1.0.0 场景；`sysdisk`、`datadisk`、`host-baseline`、`dmi`、`nic-link`、`ipmi` 为独立插件，不包含在任何场景中）。RDMA 仍为后续工作；六个独立插件本轮仅有 mock/fixture 测试，未在真实 AMD/EPYC、IPMI、SMART 或 DMI 硬件上验证。
- 完整执行 iperf2 需要至少 2 个节点、一个显式配置且地址可达（非回环）的 `role: control` 节点，以及每个被测网卡对应的 `iperf2` 参数 `options.nics.<node>.<nic>` 地址（v0.7.0 起 `nodes.yaml` 中的 `nics` 会被拒绝）；启用 iperf2 的单节点运行在配置校验阶段失败，退出码 2。
- `snc clean` 只清理有台账记录或能通过内容校验识别的本工具产物（v0.3.0 起默认包含插件二进制与 catalog）；apt/dnf 安装的系统软件包与 `~/.ssh/known_hosts` 永不清理；远端清理需要 `--remote --config nodes.yaml`。
- 插件不再内嵌在 `snc` 二进制中：首次使用（或升级后）需执行 `snc plugins update --yes` 拉取官方仓库插件；场景引用的插件未下载时退出 2 并给出提示；插件仓库不可达时保留旧缓存。
- 插件仓库注册表（`~/.config/snc/plugins/repos.yaml`）与缓存（`~/.local/share/snc/plugins/`）按运行 `snc` 的本地用户共享，不按 SSH 目标用户区分。
- 插件仓库 Release 需先发布 `plugins-v<version>` 并在插件仓库 catalog 回填 sha256；主仓库 CI 的 e2e 会克隆公开插件仓库 `server-node-checker-plugins` 构建插件 fixture（含 `iperf2`），并读取其 `manifest.json` 获取 stress-ng 钉扎信息。
- 外部工具清单随插件仓库发布：v0.4.0 起需先 `snc plugins update --yes` 拉取插件仓库（含 `manifest.json`）后 `snc deps` 才能解析钉扎的 GitHub Release 工具资产；本地插件仓库只缓存 manifest，工具下载仅支持 GitHub Release。
- 24h 档只做相同代码路径的缩短验证，未在 CI 中真实运行 24h；交付现场按需用 `--profile durable`。
- 纯 Go SSH 不解析 `~/.ssh/config`，请用 `nodes.yaml` 或 `--ssh-user/--ssh-key/--ssh-port`。
- 强制使用 `--config nodes.yaml`，不提供 `-N/--nodes`（D-32）。
- 交互式 sudo 密码仅在 TTY 下可用；非交互环境需配置 NOPASSWD 或改用 root 免密。
- 界面（TUI/Web）为英文。
