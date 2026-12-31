[English](requirements-analysis.md) | 简体中文

# server-node-checker (snc) 需求分析

| 项目 | 内容 |
|---|---|
| 文档版本 | v0.9（G0 需求已确认；v0.3.0 外部插件仓库 + v0.4.0 外部工具清单迁入插件仓库 + v0.5.0 以太网 iperf2 全网检查增量需求确认，v0.1.2 插件内存默认目标/阈值由 90% 调整为 80%；CLI 契约 v1.4 已冻结） |
| 日期 | 2026-12-26 |
| 状态 | **G0 已通过**（用户 2026-12-25 逐条确认：首轮/第二轮见 §10.1–§10.2，`snc clean` 增量见 §10.3 D-38~D-46，外部插件仓库增量见 §10.4 D-47~D-58，外部工具清单迁入插件仓库增量见 §10.5 D-59~D-65，v0.5.0 iperf2 全网检查增量见 §10.7 D-67~D-70）；CLI 契约 `cli-reference.zh-CN.md` v1.4 已冻结 |
| 对应仓库 | `server-node-checker`（拟定，GitHub 账号 `taylor840326`） |
| 相关产物 | 架构设计 `docs/architecture/architecture.zh-CN.md`；CLI 参数说明 `docs/architecture/cli-reference.zh-CN.md`；前端 Demo `design/demo/index.html` |

> 标记约定：**【已确认】** = 用户 2026-12-25 逐条确认；**【提案】** = 本文提出的默认方案，需用户评审确认；**【v1】** = 首版范围；**【预留】** = 首版只保留设计/配置位，不实现。

---

## 1. 背景与目标

### 1.1 背景

服务器（尤其是 Example 存储节点）在部署上线前，需要确认硬件、内核、网络、存储等环境满足应用运行要求。现状是检查项分散、命令不统一、结果难追溯。需要一个 **ALL IN ONE** 的部署前硬件环境检查命令行工具：在控制节点上对其他节点发起检查，汇总展示进度与结果。

### 1.2 产品目标

1. 一个静态编译的 Linux 单二进制 `snc`，**框架 + 插件**结构；插件负责一类硬件检查项（采集 → 分析 → 判定）。
2. 首版实现 **CPU 检查** 与 **内存检查**，每项支持 **快速验证（fast）** 与 **耐久验证（durable）** 两档，时长可定制。
3. 首版内置 **Example 场景**（规划包含 CPU、内存、系统盘、数据盘、网络；v1 仅启用 CPU、内存）。
4. 多节点：控制节点通过 SSH 编排，`snc` 由控制节点分发，**控制节点也参与检查**。
5. 三种呈现方式：**多色终端 TUI**、**状态 API**、**单页 Web**（`--web` 显式开启，基础鉴权）；界面统一英文。
6. 输出终端摘要 + JSON 报告，退出码 `0/1/2`。
7. 提供外部依赖（stress-ng 等）的检测与安装能力：GitHub 预编译静态工具 + apt/dnf 回退，支持 `HTTP_PROXY`/`HTTPS_PROXY`，默认装到 `/usr/local/bin`。
8. 面向 **Ubuntu 22.04/24.04/26.04**、**RHEL 8/9/10 + CentOS + Rocky**；**linux/amd64** 与 **linux/arm64**。
9. 插件源码拆分为独立 GitHub 仓库 `server-node-checker-plugins`；`snc` 通过插件仓库（官方默认 + 可添加私有/定制仓库）管理插件，编译后的插件二进制随该仓库 Release 发布，在目标节点本地运行。

### 1.3 非目标（v1 不做）

- 不实现 DMI、系统盘、数据盘、RDMA（ib_send_bw/ib_write_bw）检查项；只在场景/配置 schema 中预留。以太网 iperf2 全网吞吐已在 v0.5.0 实现（FR-19）。
- 不从源码编译或安装时构建第三方插件（v0.1/v0.2 为编译进单二进制；v0.3.0 起插件拆分为独立仓库，以预编译静态二进制 + 协议 v1 运行时加载，见 FR-17）。
- 不做 Web 端写操作/远程管理；不做用户体系（仅 Basic Auth）。
- 不做长期常驻的监控/调度服务（`snc` 是一次性检查进程）。

---

## 2. 术语

| 术语 | 定义 |
|---|---|
| 节点（Node） | 被检查的 Linux 主机；控制节点本身也是节点 |
| 控制节点（Control node） | 运行 `snc` 的节点，通过 SSH 向其他节点分发二进制并下发命令 |
| 场景（Scenario） | 一次检查的编排定义：启用哪些检查项、各检查的参数与默认 profile、默认评判 |
| 检查项（Check item） | 面向一类硬件/环境的一组检查，例如 `cpu`、`memory`、`connectivity`；通常对应一个插件 |
| Profile | 检查档位：`fast`（快速验证，默认 1h）或 `durable`（耐久验证，默认 24h） |
| 评判标准（Criteria） | 指标阈值与判定规则；分层合并（插件默认 < 场景 < 用户自定义） |
| 证据（Evidence） | 支撑结论的原始数据：命令、退出码、输出摘要、指标采样值 |
| Run | 一次完整的检查运行（一次 `snc check`），有唯一 runId |

---

## 3. 用户与典型流程

### 3.1 用户角色

- **交付/运维工程师**：在控制节点上执行 `snc check`，查看 TUI/Web，导出报告。
- **评审/验收人**：查看 JSON 报告与结论证据。
- **插件开发者**：按插件协议实现新检查项并编译进 `snc`。

### 3.2 典型流程

1. 工程师准备场景（`snc scenarios pull example` 或 `git clone` 场景仓库）与节点清单 `nodes.yaml`，确保 SSH 密钥免密登录已配置。
2. 在控制节点执行：
   ```bash
   snc check --scenario example --config nodes.yaml --profile fast --web --yes
   ```
3. 工具依次执行：前置检查（SSH 免密 / sudo / 依赖）→ CPU 压测 → 内存压测 → 汇总。
4. 终端 TUI 实时展示；浏览器打开 `http://127.0.0.1:8787`（Basic Auth）可看到同一份状态。
5. 结束后输出 JSON 报告（含每节点证据），退出码 `0`（全通过）/`1`（有不通过项）/`2`（执行异常）。

### 3.3 用户故事

| 编号 | 用户故事 | 验收要点 |
|---|---|---|
| US-01 | 作为交付工程师，我想一条命令完成多节点 CPU/内存检查，并实时看到每个节点的进度。 | TUI 显示总进度、当前检查、每节点进度；结束时给出结论。 |
| US-02 | 作为交付工程师，我想用同一命令在快速验证（约 1h）和耐久验证（约 24h）之间切换。 | `--profile fast|durable` 与 `--duration` 生效，默认值与覆盖值均出现在报告里。 |
| US-03 | 作为交付工程师，我想在浏览器里看到漂亮的检查仪表盘，并能从其他机器访问。 | `--web` 启动本地 Web；Basic Auth；显示总检查项、当前检查项、结果与证据。 |
| US-04 | 作为集成方，我想通过 API 获取当前检查状态。 | `GET /api/v1/status` 返回 JSON 快照；`GET /api/v1/events` 推送状态变更。 |
| US-05 | 作为交付工程师，我想在缺少 stress-ng 时让工具检测并安装它（可走代理）。 | `snc deps check` / `snc deps install`；优先 GitHub 预编译静态工具，其次 apt/dnf；尊重代理环境变量。 |
| US-06 | 作为交付工程师，我不想因为误操作压测/写盘而影响线上节点。 | 压测前必须 `--yes`；v1 不写盘；默认值保守可改。 |
| US-07 | 作为插件开发者，我想按公开协议实现新的检查插件。 | 协议文档 + 示例插件 + 注册方式 + 一致性测试。 |
| US-08 | 作为评审人，我想从 JSON 报告里追溯每个结论的命令与数值证据。 | 报告含规则来源、阈值、实际值、命令、退出码、时间戳。 |

---

## 4. 已确认决策（用户 2026-12-25 逐条确认）

| 编号 | 决策 | 说明 |
|---|---|---|
| D-01 | 代码结构中 `internal/` 改名为 `pkg/` | 所有内部包位于 `pkg/` |
| D-02 | 首版范围：**框架 + CPU 检查 + 内存检查** | 其余硬件检查项后续版本实现 |
| D-03 | 每个检查项支持 **fast / durable** 两种类型，参数开关切换 | fast 默认 1h 可定制；durable 默认 24h 可定制 |
| D-04 | **CPU 检查**：每个节点用 stress-ng 打满 CPU，设定时长内无计算错误即通过 | |
| D-05 | **内存检查**：用 stress-ng 把内存占用推到 80% 且数据持续更替，设定时长内无计算错误即通过（2026-12-26 由 90% 下调至 80%，避免触发 OOM） | |
| D-06 | 首版内置 **Example 场景**（规划含 CPU、内存、系统盘、数据盘、网络测试项）；v1 先实现 CPU、内存；v0.5.0 新增以太网 `iperf2` 检查（Example 中默认禁用） | 系统盘/数据盘/RDMA 在场景中预留 |
| D-07 | 插件编译进单二进制；同时留出插件协议方便第三方开发 | 暂不做运行时外部加载 |
| D-08 | 控制节点通过 SSH 编排所有节点 | 节点清单见 D-32（`-N` 已去掉，只通过 `--config nodes.yaml` 提供） |
| D-09 | `snc` 由控制节点分发；**控制节点也参与检查** | |
| D-10 | 以太网/RDMA 支持全节点两两互打 **N×(N-1)**；**串行**执行；网络用 **iperf2**；默认端口、插件支持改端口；RDMA 设备号在插件配置中按节点列出 | **以太网 iperf2 已在 v0.5.0 实现（FR-19）；RDMA 预留 v2** |
| D-11 | 按 **SSH 密钥免密**设计；SSH/权限作为一个检查项，不满足则终止执行并提示 | |
| D-12 | 普通用户用 `sudo <cmd>` 临时提权；root 直接执行；root 与普通用户两种登录都支持 | 支持免密 sudo 与 **sudo 交互密码**（D-26） |
| D-13 | 压测等破坏性操作需要 **`--yes`** 确认；默认值内置保守、可修改 | |
| D-14 | 允许使用 Go 第三方 TUI 库；**界面统一英文** | |
| D-15 | Web/API 需要 **`--web`** 显式开启；提供**基础鉴权**；其余按工程经验 | |
| D-16 | 报告：JSON + 终端摘要；默认写当前目录，支持 `--output`；退出码 `0/1/2` | 0 全部通过；1 有不通过；2 执行异常 |
| D-17 | 新建独立 GitHub 仓库 `server-node-checker`；使用本地 GitHub 凭据；必须 GitHub 托管 runner | 账号 `taylor840326`（已核实 gh 已登录，scope 含 repo/workflow） |
| D-18 | 无法纯静态构建的工具接受 **apt/dnf** 备选；RHEL 允许 **EPEL** 等扩展源 | iperf2 在 RHEL 上不限定来源，可由发行版源/EPEL 提供 |
| D-19 | 发行版矩阵：Ubuntu **22.04/24.04/26.04**；RHEL **8/9/10** 以及 **CentOS、Rocky** | |
| D-20 | 验收可用本机 **OrbStack** 提供 Linux 环境 | OrbStack 已运行，Docker 29.4.0 (arm64) 可用 |
| D-21 | 正式实现前先评审需求分析、架构和前端 Demo，等用户确认 | 当前阶段：评审稿 |
| D-22 | 场景（scenarios）由**独立的 GitHub 仓库**维护 | 场景定义 + 默认 criteria 不随 `snc` 源码仓库发布，`snc` 不再内嵌场景；通过场景目录 / `scenarios pull` 获取（仓库名 P-17） |
| D-23 | `snc deps check|install` 必须带 `--scenario <名称>` | 由场景配置中启用检查项的 `plugin` 字段得到**插件列表**，再按插件声明的依赖清单（插件元数据）在节点上探测 / 安装；依赖由插件声明，场景只引用插件名 |
| D-24 | 初始 CLI 子命令按用户指定 | `snc check`、`snc deps check|install`、`snc plugins list`、`snc scenarios list`、`snc version`；完整参数以 `docs/architecture/cli-reference.zh-CN.md` 评审冻结为准 |
| D-25 | **「内存 80%」= 整机 `MemTotal` 的 80%**（2026-12-26 用户要求由 90% 下调至 80%，避免非常容易触发 OOM） | 用户确认（后续调整） |
| D-26 | 普通用户 **支持 sudo 交互密码** | 用户确认（推翻 P-16 原提案）：`sudo -n` 失败时在终端交互输入密码（回显关闭、只存进程内存、不写入 argv/日志/报告）；可将同一密码复用于全部节点；输入经 SSH stdin 传给 `sudo -S -p ''`；非交互环境（无 TTY/CI）不回退，直接 FAIL 并提示配置 NOPASSWD |
| D-27 | Web 默认 `127.0.0.1:8787` + `admin` + 随机密码仅打印一次 | 用户确认（P-05） |
| D-28 | 依赖缺失默认报错退出，需 `--install-deps --yes` 才自动安装 | 用户确认（P-08） |
| D-29 | 24h 档本期只做缩短时长验证 | 用户确认（P-14） |
| D-30 | 文档使用中文（界面英文不变，D-14） | 用户确认（P-09） |
| D-31 | 架构方案确认通过（G1 通过） | 用户回复「没有问题」：插件协议 `Descriptor/Collect/Analyze/Judge`、纯 Go SSH 不解析 `~/.ssh/config`、状态快照 schema 与路由（不新增 `/api/v1/report`）、场景/评判 YAML 结构与规则优先级、「GitHub 资产 → apt → dnf」安装顺序、Demo 视觉与信息架构均按 `architecture.zh-CN.md` v0.2 执行 |
| D-32 | **节点清单只通过 `--config <nodes.yaml>` 提供，去掉 `-N/--nodes`** | 用户确认（CLI §14-3）：保留 `--config`；未给 `--config` 时默认只查控制节点（本地单节点，§14-4） |
| D-33 | 场景仓库 **`server-node-scenarios` 为公开仓库**；**内置** `snc scenarios list --remote` / `pull` / `show` 子命令 | 用户确认（CLI §14-1、§14-2） |
| D-34 | **时长统一只用 `--duration`**（覆盖全部启用检查项）；不提供 `--cpu-duration`/`--memory-duration`，不支持按项覆盖时长 | 用户确认（CLI §14-5）；`--check-param` 仅用于非时长参数（保留提案） |
| D-35 | `deps` 命令**不带 `--profile`**；`deps install` **必须 `--yes`**；`check --install-deps` **保留** | 用户确认（CLI §14-7、§14-8、§14-9） |
| D-36 | CLI 建议项（♦）未逐项否决 → 按保留处理 | `--skip-check`、`--only-check`、`--fail-fast`、`--node-concurrency`、`--no-tui`、`--no-report`、`--deps-source`、`--check-param`（非时长）、`completion`；见 cli-reference §14-6 |
| D-37 | 用户未单独表态项按提案执行 | Go module `github.com/taylor840326/server-node-checker`、Apache-2.0；工具 Release 资产与源码同仓库；CPU/内存命令与判定细节（P-02、P-03；内存 80% 口径 D-25）；如无异议即按此实现 |
| D-38 | 清理命令仅提供 `snc clean`（不增加 `cleanup` 别名） | 用户确认（清理 9 问第 1 条）；命令本身不生成新文件 |
| D-39 | `snc clean` 默认只清理本地产物；远端残留需 `--remote`（配 `--config` 与 SSH 参数），已安装工具需显式 `--tools` | 用户确认（第 2 条）：apt/dnf 安装的软件包与 `~/.ssh/known_hosts` 永不清理 |
| D-40 | 接受「台账 + 内容校验的安全扫描」处理升级前（v0.1.0）生成的旧产物 | 用户确认（第 3 条）：当前目录 `snc-*.json`（`tool.name == "server-node-checker"`）、默认场景目录可校验场景、默认临时目录严格命名残留 |
| D-41 | 创建后被用户修改过的文件默认保留并报告；仅 `--force` 才删除已登记条目；生成前已存在的文件永不自动删除 | 用户确认（第 4 条） |
| D-42 | 已安装工具仅删除 `snc` 新装、原本不存在且 sha256 未变的二进制；原本存在/被替换的跳过；仅 `--tools` 触发 | 用户确认（第 5 条） |
| D-43 | 拉取的场景默认一并清理，但只删台账/目录校验未改动的文件；手改过的跳过 | 用户确认（第 6 条） |
| D-44 | 真正删除必须 `--yes`；`--dry-run` 仅预览；不带 `--yes` 打印计划并以退出码 `2` 拒绝（不做交互式确认） | 用户确认（第 7 条） |
| D-45 | 生成物台账位于 `$XDG_STATE_HOME/snc/artifacts.json`（默认 `~/.local/state/snc/artifacts.json`）；清理完无剩余条目时删除台账文件及空目录 | 用户确认（第 8 条） |
| D-46 | `snc clean` 退出码：`0` 成功 / `1` 有跳过或失败 / `2` 用法或执行错误 | 用户确认（第 9 条） |
| D-47 | `plugins` 目录拆分为独立 GitHub 仓库 `server-node-checker-plugins`；`connectivity`/`cpu`/`memory`（及示例）插件源码迁出，逻辑不变；主仓库保留插件 SDK（`pkg/plugin`）、stdio 协议、宿主与插件仓库管理 | 用户确认（外部插件第 1、4 条及 §10.4 Q1） |
| D-48 | 插件以预编译静态二进制 + 协议 v1 分发；不在安装时源码编译；插件二进制按节点架构（linux/amd64、linux/arm64）在目标节点本地运行（预检分发 + sha256 校验） | 用户确认（§10.4 Q1、Q3） |
| D-49 | `snc plugins` 增加 `add <owner/repo\|URL\|local-dir>`、`update [name...]`、`remove <name>`；`list` 输出插件来源仓库（`source`/`repo`/`repoUrl`）；均支持 `--json`；`add` 支持 `--name`/`--branch`/`--dry-run`、`update` 支持 `--dry-run` | 用户确认（原始第 2 条、§10.4 Q2、Q4） |
| D-50 | 默认预置官方插件仓库 `official` → `github.com/taylor840326/server-node-checker-plugins`；支持添加私有/定制插件仓库；`plugins remove` 只删除仓库登记与 catalog 缓存，不级联删除已下载插件二进制/依赖，统一由 `snc clean` 清理 | 用户确认（§10.4 Q2、Q5） |
| D-51 | 每个插件仓库按版本发布 Release（tag `plugins-v<version>`），资产包含全部插件 linux/amd64、linux/arm64 静态二进制 + catalog/manifest + checksums（sha256、protocolVersion、minSncVersion）；官方仓库发布 connectivity/cpu/memory/example 二进制 | 用户确认（原始第 3 条、§10.4 Q10） |
| D-52 | 插件下载与更新需 `--yes`（`--dry-run` 预览；缺少 `--yes` 打印计划并以退出码 2 拒绝）；下载文件与 catalog 记录到生成物台账 `type=plugin` | 用户确认（§10.4 Q7） |
| D-53 | 插件仓库注册表 `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`（默认 `~/.config/snc/plugins/repos.yaml`）；插件二进制与 catalog 缓存 `$XDG_DATA_HOME/snc/plugins/<repo>/...`（默认 `~/.local/share/snc/plugins/`）；不再支持 `SNC_PLUGIN_PATH` | 用户确认（§10.4 Q8） |
| D-54 | 默认 `snc clean` 本地范围包含插件（下载的插件二进制与缓存）；插件仓库登记仅由 `snc plugins remove` 管理；`--tools` 仍为显式开关 | 用户确认（§10.4 Q6） |
| D-55 | 场景引用的插件名在已登记插件仓库的 catalog 中解析；多仓库同名插件冲突报错；缺失插件/版本/平台 → 退出 2 并提示 `snc plugins update --yes` 与 `snc plugins list` | 用户确认（§10.4 Q11） |
| D-56 | 插件仓库不可达或 catalog/校验失败时保留旧缓存并退出 2，不做部分写入；插件进程崩溃/输出非法 → 该检查 ERROR、退出 2；协议版本不匹配显式报错退出 2 | 用户确认（§10.4 Q9、Q11） |
| D-57 | catalog 格式由插件仓库维护：`apiVersion snc/v1`、`kind PluginCatalog`、`protocolVersion=1`、`releaseTag`、`minSncVersion`、每个插件声明 platforms/assets（含 sha256）、默认 criteria 与依赖 | 用户确认（§10.4 Q10） |
| D-58 | 插件仓库与缓存为运行 `snc` 的本地用户共享（不按 SSH 目标用户区分）；不同用户通过各自 HOME/XDG 隔离 | 用户确认（§10.4 Q12） |
| D-59 | 外部工具清单迁至插件仓库根目录 `manifest.json`（不再内嵌于 `snc`）；`plugins add/update` 随 catalog 一并拉取/校验/缓存到 `$XDG_DATA_HOME/snc/plugins/<repo>/manifest.json`；仓库无 manifest 允许（视为空集合），manifest 非法则 `add/update` 失败回滚 | 用户确认（§10.5，v0.4.0 方案） |
| D-60 | 工具规格按「声明该依赖的插件所属仓库」的 manifest 解析；多个来源插件仓库对同一工具给出不同定义时报错（不静默覆盖），定义完全一致时可合并；缺失条目不报错，回退 PATH 探测与 apt/dnf | 用户确认（§10.5） |
| D-61 | 主仓库删除 `tools/`、`tools-release.yml` 与 `scripts/build-stress-ng.sh`；工具发布工作流与构建脚本迁至插件仓库，`tools-stress-ng-0.18.07` 资产发布在插件仓库（`repo` 指向插件仓库）；主仓库旧 Release 保留只读以兼容 v0.3.0 二进制 | 用户确认（§10.5） |
| D-62 | manifest 工具项新增可选探测字段 `paths`（绝对路径候选，按序探测后再回退 PATH）、`versionArgs`（默认 `--version`）、`versionPattern`（正则，捕获组 1 或整体匹配）；可执行文件存在但版本无法解析且声明最低版本时状态为 `unknown`，`deps install` 拒绝安装并报错 | 用户确认（§10.5） |
| D-63 | `manifest.json` 资产下载仅支持 GitHub Release（`repo` + `releaseTag` + `assets` + `sha256`）；本地插件仓库 fixture 缓存 manifest 但不提供 `file://` 工具下载；私有仓库沿用 `GITHUB_TOKEN`/`tokenEnv` | 用户确认（§10.5） |
| D-64 | 插件仓库 `remove` 同时删除缓存 catalog 与 manifest（插件二进制保留）；默认 `snc clean` 清理 manifest（`type=plugin` 台账条目与目录） | 用户确认（§10.5） |
| D-65 | 版本：主仓库 `v0.4.0`；插件仓库本次仅新增 manifest/工具发布工作流/发布 `tools-stress-ng-0.18.07`，catalog 与插件二进制版本不变（`minSncVersion` 仍为 v0.3.0） | 用户确认（§10.5） |
| D-66 | 内存检查默认目标与峰值通过阈值由 90% 下调为 80%（避免 OOM）；memory 插件版本 1.0.2，catalog 默认 criteria、example 场景与文档同步调整，发布 `plugins-v0.1.2` | 用户要求（2026-12-26，§10.6） |
| D-67 | 以太网 `iperf2` 检查在 v0.5.0 实现：全部节点（含显式配置的控制节点）参与；节点对按 `nodes.yaml` 顺序，串行执行（同一时刻只跑一组），每对测双向（先正向再反向 `-R`）；仅 TCP，端口 5001，流数 32，单方向时长 = 现有检查时长；runner 集中调度节点对测试（方案 B）：所有节点并行启动 `iperf -i1 -s` 服务端，串行运行客户端，收集结果，停止服务端 | 用户需求（m05336）+ 确认 m05369/m05373/m05377/m05381/m05428（§10.7） |
| D-68 | 网卡选择：**由 v0.7.0 修订（D-71~D-73）**：场景参数必须提供 `nics: {<节点>: {<NIC>: <IP 或 IP/CIDR>}}`；`nodes.yaml` 的 `nics`、旧 `options.nic` 与列表形式 `nics` 均被拒绝；仍支持多网卡全网互打；客户端绑定本端地址（`-B`）；基线取发起节点的 `ethtool <nic>` 协商速率；利用率 = iperf SUM 带宽 / 协商速率，≥ 90% 为 PASS（恰好 90% 通过），低于 90% 为 FAIL（继续全部测试，之后列出低带宽节点对并需复测），速率无效/缺失 → SKIP 并提示复测 | 用户确认 m05389/m05420/m05424（§10.7）；m10009/m10034 修订（§10.12） |
| D-69 | `iperf2` 安全与进度：控制节点必须在 `nodes.yaml` 中显式配置且地址可达（自动添加的 `127.0.0.1` 属配置错误）；每个节点必须为每个被测网卡提供地址；少于 2 个节点为错误；端口被占用/服务端失败为错误；检查超时动态延长为总测试时长 + 启动/清理缓冲（每网卡约 3 分钟）；进度按 网卡 → 节点对 → 方向 上报 | 用户确认 m05369/m05433/m05437/m05443（§10.7） |
| D-70 | `iperf2` 工具与场景：插件 `iperf2` 位于插件仓库；依赖 `iperf >= 2.1.0` 与 `ethtool`，由插件仓库 `manifest.json` 经 apt/dnf 提供（可选 GitHub Release 资产）；Example 场景新增 `iperf2` 并默认禁用（fast 每方向 1m，durable 每方向 5m），用 `--check-param iperf2.enabled=true` 启用；报告/界面列出全部节点对/方向明细，失败/低带宽项优先展示 | 用户确认 m05420/m05424（+ 已批准 Demo）（§10.7） |

---

## 5. 功能需求

### FR-01 CLI 与运行入口【v1】

- 主命令：`snc check --scenario <name> [--config nodes.yaml] [--criteria custom.yaml] [flags]`。
- 完整参数、默认值、退出码与示例见 **[cli-reference.zh-CN.md](../architecture/cli-reference.zh-CN.md)**（**v1.4 已冻结**），这里只列要点：

| 分组 | 参数（默认值） |
|---|---|
| 输入 | `-s, --scenario <name\|file>`（必填；场景名或场景文件）；`--config <nodes.yaml>`（**节点清单唯一来源** + SSH 默认值；`-N` 已去掉）；`--scenario-dir <dir>`；`--profile fast\|durable`（默认场景 `defaultProfile`，即 `fast`）；`--duration <dur>`（覆盖全部启用检查项，1m–168h；**时长只用此参数**）；`--check-param <check>.<key>=<value>`（仅非时长参数，如 `memory.target_percent=85`）；`--criteria <file>`（可重复，后者优先） |
| 节点 / SSH | `--ssh-user`（配置或当前用户）、`--ssh-port`（22）、`--ssh-key`（`~/.ssh/id_ed25519` → `id_rsa` / agent）、`--ssh-timeout`（10s）、`--ssh-host-key-policy accept-new\|strict` |
| 执行 / 安全 | `--yes`（压测类检查必须显式给出，缺失时在建立任何 SSH 前拒绝，退出 2）、`--dry-run`、`--install-deps`（需配合 `--yes`）、`--fail-fast` ♦、`--node-concurrency <n>` ♦ |
| 输出 / 界面 | `--output <path>`（默认 `./snc-<scenario>-<YYYYMMDD-HHMMSS>.json`；目录或以 `/` 结尾 → 目录内默认文件名；`-` → stdout 并关闭 TUI）、`--no-report` ♦、`--no-tui` ♦、`--web`、`--web-addr`（`127.0.0.1:8787`）、`--web-user`（`admin`）、`--web-password`（`SNC_WEB_PASSWORD`，否则随机打印一次） |
| 全局 | `-v/--verbose`、`-q/--quiet`、`--no-color`、`--log-file <path>`、`-h/--help`、`--version` |

- 未给 `--config` 时：仅控制节点（本地单节点）【已确认】。
- 其他子命令：`snc deps check` / `snc deps install`（均**必须**带 `--scenario <名称>`，见 FR-11、D-23）、`snc plugins list [--deps] [--json]`、`snc scenarios list [--remote]`、`snc scenarios pull`、`snc scenarios show`（已确认内置）、`snc version [--json]`。
- 退出码：`0` 全部通过；`1` 存在不通过项（FAIL）；`2` 执行异常（参数/配置/场景/插件/前置/依赖/节点失联/中断等）。WARN 不影响 0【提案】。
- **验收**：非法/空节点清单、未知场景、未知插件、缺少 `--yes` 均在压测前失败并给出可操作提示；`snc version` 输出二进制版本与提交号。

### FR-02 前置检查：Node Connectivity【v1】

- 检查内容（对每个节点）：
  1. SSH 密钥免密连通（`BatchMode`，禁止交互输入密码）；
  2. root：直接执行；普通用户：先试 `sudo -n true`（免密 sudo）；失败且终端可交互时**提示输入 sudo 密码**（D-26：关闭回显；可选「对全部节点使用同一密码」；密码仅存进程内存，不写入 argv/日志/报告/历史），通过 `sudo -S -p '' -v`（密码经 SSH stdin 传入，再以 `sudo -n` 执行后续特权命令）验证并缓存凭据；终端不可交互（管道/CI）时不提示，直接 FAIL 并提示配置 NOPASSWD；
  3. 将本机 `snc` 二进制分发到节点临时目录（`0700`），校验 sha256。
- 任何节点不满足：该检查项 FAIL，**立即终止整次运行**，退出码 `2`，输出失败节点与原因/修复提示；不启动任何压测。
- 该检查项在 TUI/Web/API/报告中作为普通检查项展示。
- 运行结束或 Ctrl-C 时清理远端临时目录与残留 stress-ng 进程。
- **验收**：在 OrbStack 两台 Linux 机器间真实 SSH 验证：通过（root / 免密 sudo）、普通用户 sudo 需密码时的交互输入成功路径、以及错误密钥 / 无 sudo 权限 / 非交互缺 NOPASSWD 的失败路径。

### FR-03 插件框架与协议【v1；v1.2 外部插件扩展】

- 插件对应一个检查项（如 `cpu`、`memory`）；固定生命周期：**Collect（采集）→ Analyze（分析）→ Judge（判定）**。
- 评判支持：
  - **通用指标评判**：由规则引擎按指标名/操作符/阈值判定；
  - **可定制指标评判**：场景或用户 criteria 覆盖规则；插件也可实现自定义 Analyze/Judge（如拓扑、矩阵类检查）。
- 规则优先级：**插件默认 < 场景 < 用户 criteria**；报告中记录每条规则来源。
- v1.0 插件编译进单二进制；v0.3.0（v1.2，FR-17）起插件改为独立仓库中的**预编译静态二进制**，`snc` 通过协议 v1（stdio NDJSON + `SNC_REQUEST_B64` 请求）在目标节点本地执行 `describe`/`collect`；主仓库保留 SDK（`pkg/plugin`、`pluginmain`、`plugintest`）与宿主（`pkg/pluginrepo`）。
- 公开插件协议：接口定义 + 开发指南 + 示例插件 + 一致性测试套件；第三方插件仓库构建的二进制在插件仓库 Release 发布，由 `snc plugins` 下载后运行。
- **验收**：`snc plugins list` 列出已下载插件及其来源仓库；独立仓库的 connectivity/cpu/memory/example 通过协议一致性测试并可被 `snc check` 执行；文档可从零搭建一个插件仓库。

### FR-04 CPU 检查【v1】

- 每节点执行 stress-ng 打满全部 CPU，持续设定时长（fast 默认 1h / durable 默认 24h，`--duration` 可改）。
- 判定：在计算时长内**没有计算错误** → PASS；出现计算错误 → FAIL；无法启动/失联/超时未结束 → ERROR。
- 采集证据：节点名、CPU 型号/核数、执行的命令、退出码、`compute_errors` 计数、CPU 利用率采样、耗时。
- **验收**：OrbStack 多节点（时长缩短到分钟级）跑通 PASS 路径；人为制造错误/杀进程验证 FAIL/ERROR 路径可被识别。

### FR-05 内存检查【v1】

- 每节点执行 stress-ng，将内存占用推高到 **80%**（v0.1.2 起默认值；此前为 90%，用户要求下调以避免 OOM），并让内存中的数据**持续更替**（不能只分配不读写），持续设定时长。
- 判定：设定时长内**没有计算错误**、目标占用达成 → PASS；出现错误 → FAIL；OOM/失联/无法启动 → ERROR/FAIL。
- 采集证据：MemTotal、目标字节、实测峰值占用%、workers 数、命令、退出码、`compute_errors` 计数。
- 安全：不得因测试导致节点 OOM 或内核 panic；需保留足够内存给系统（具体命令参数在 P-04 提案中明确，并在真实 Linux 上验证）。
- **验收**：OrbStack Ubuntu 节点上跑通（时长缩短）；报告中有内存占用曲线/峰值与错误计数。

### FR-06 Profiles 与时长【v1】

- `fast`：快速验证，默认每项 1h；`durable`：耐久验证，默认每项 24h。
- 时长格式：Go duration（`30m`、`1h`、`2h30m`），最小 1m、最大 168h【提案】。
- 优先级：CLI `--duration` > 场景 profile 定义 > 插件默认；不提供按项时长覆盖。
- **验收**：不传参数时使用默认值；覆盖时长后报告与界面显示实际生效时长。

### FR-07 TUI【v1】

- 多色终端界面：总进度、当前检查项、各节点状态、检查项列表与结果、错误信息。
- 使用 Go TUI 库（bubbletea/lipgloss，静态编译）；界面**英文**。
- 支持 `NO_COLOR`、无 TTY 降级为逐行日志输出；`Ctrl-C` 取消并清理远端进程。
- **验收**：在 OrbStack 多节点运行中可观察到实时进度与状态变化；无 TTY 环境（重定向输出）可正常完成并给结论。

### FR-08 状态 API【v1】

- `--web` 开启后同时提供：
  - `GET /api/v1/status` — 当前状态快照 JSON（`schemaVersion: "1"`）；
  - `GET /api/v1/events` — SSE 推送状态变更（【提案】，带心跳）；
  - `GET /api/v1/healthz` — 存活探针（免鉴权）。
- 除 healthz 外使用 Basic Auth（与 Web 相同凭据）。
- 快照至少包含：run 元信息、检查项总数/完成数、当前检查项、各检查状态/进度/时长/指标/证据/结论、各节点状态、总体结论、时间戳。
- **验收**：`curl -u admin:<pw> /api/v1/status` 返回合法 JSON；运行期间 SSE 可观察到事件；未带凭据返回 401。

### FR-09 单页 Web【v1】

- `--web` 显式开启；单页应用，静态资源内嵌（无 CDN、无外链）；**英文界面**。
- 展示：总体进度/健康分、检查项总数与完成数、当前检查项与各节点进度、结果列表与详情（指标/证据/命令）、活动日志。
- 风格以评审通过的 `design/demo/index.html` 为准；响应式；基础鉴权；页面刷新后恢复当前状态；检查结束后页面保留并显示最终结论（直到 Ctrl-C）【提案】。
- **验收**：在 OrbStack 环境用真实 `snc` 启动 Web，浏览器验证登录、实时刷新、结束后结果展示。

### FR-10 报告与退出码【v1】

- 终端摘要：每节点/每检查结论、关键数值、报告路径。
- JSON 报告：run 元信息、场景/profile、时长、节点清单、每检查每节点的指标/证据/规则（阈值、实际值、来源）/结论、时间戳。
- 默认写当前目录 `snc-<scenario>-<YYYYMMDD-HHMMSS>.json`，`--output` 可改【提案】。
- 退出码：`0` 全部通过；`1` 有不通过项；`2` 执行异常。
- **验收**：报告通过 JSON Schema 校验；退出码在通过/失败/异常三种场景下验证。

### FR-11 依赖管理【v1】

- 插件声明外部依赖（工具名、最低版本、平台、来源）；依赖清单来自插件元数据。
- `snc deps check --scenario <name>` / `snc deps install --scenario <name>`：**由场景配置决定要查什么**——
  1. 加载场景 YAML，取 `checks[]` 中 `enabled: true` 的项；
  2. 读取每项的 `plugin` 字段得到插件名列表（去重）；
  3. 在已登记插件仓库（默认官方仓库 `official`，可用 `snc plugins add` 增加）的已下载 catalog 中查插件（未知插件 → 退出 2 并提示 `snc plugins update --yes` 与 `snc plugins list`）；
  4. 合并插件声明的依赖（同名工具取最高最低版本）→ 在目标节点探测 / 安装。
  - 依赖集合与 `--profile` 无关，因此 `deps` 命令**不提供** `--profile`（已确认）；`connectivity` 预检插件无外部依赖。
- 节点范围与 `snc check` 相同：`--config nodes.yaml` / 控制节点自动加入并去重；未给 `--config` 时仅控制节点（本地）。
- 安装来源优先级：**GitHub Release 预编译静态资产（sha256 校验）→ apt（Ubuntu）→ dnf（RHEL 系，必要时 EPEL）**；`--deps-source auto|github|apt|dnf` 可强制【提案】。工具具体钉扎规格来自插件仓库 `manifest.json`（v0.4.0 起见 FR-18）。
- 默认安装到 `/usr/local/bin`（`--install-dir` 可改）；校验 sha256；原子替换；`--dry-run`/`--force`；安装前打印将执行的命令并需 `--yes` 确认（已确认）；支持 `--json`。
- 代理：下载走 Go `http.ProxyFromEnvironment`（`HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`）；apt/dnf 调用时透传代理环境变量（含 `sudo` 场景）。
- `deps check`：只读探测，退出码 0 全部满足 / 1 有 MISSING/OLD/平台不支持 / 2 执行异常；`deps install`：退出码 0 全部满足 / 1 部分安装失败 / 2 执行异常（含缺 `--yes`）。
- 运行检查时依赖缺失的默认行为：`check` 报错退出 2 并提示 `snc deps install --scenario <name> ...`；`--install-deps --yes` 时自动安装（已确认保留，D-28）。
- **验收**：OrbStack Ubuntu 节点删掉 stress-ng 后，`snc deps check --scenario example` 能检出、`snc deps install --scenario example --yes` 能装回；场景引用未知插件时给出明确报错；GitHub 资产路径在有资产时可用。

### FR-12 安全与确认【v1】

- 压测类检查（CPU/内存 stress）必须显式 `--yes`；缺失时在压测前拒绝（退出码 2）。
- v1 不做任何磁盘写入测试；未来磁盘项需 `--yes` + 显式设备白名单。
- 远程命令采用参数化构造，避免 shell 注入；临时目录权限 `0700`；报告中不落盘密码等敏感信息。
- sudo 密码（D-26）：仅保存在进程内存，经 SSH stdin 传给 `sudo -S -p ''`（不出现在 argv、环境变量、日志、报告、shell 历史）；输入关闭终端回显；支持一次输入复用到全部节点。
- 清理（FR-16）：`snc clean` 只删除台账登记并通过校验的本工具产物；系统软件包、`known_hosts`、生成前已存在的文件永不删除；修改过的文件需 `--force`；删除必须 `--yes`。
- **验收**：无 `--yes` 不启动任何压测；`ps` 无残留进程。

### FR-13 多节点与后续网络/RDMA（预留）【v1 基础 / v2 扩展】

- v1：CPU/内存检查在所有节点**并发**执行（同一检查内）；检查项之间**串行**。
- v2 预留：RDMA 两两互打，RDMA 设备号在插件配置中按节点列出；以太网 iperf2 全节点两两互打 N×(N-1)，**串行**，网卡/端口可配置，已在 v0.5.0 实现（FR-19）。
- 配置 schema 与状态模型支持多节点矩阵结果（节点对、方向、带宽、结论等）；见 FR-19 与 cli-reference §17/§18。
- **验收**：v1 配置 schema 能表达预留项且不影响 v1 运行；iperf2 验收标准见 FR-19。

### FR-14 场景与评判配置【v1】

- 场景维护在**独立 GitHub 公开仓库** `server-node-scenarios`（D-22、D-33），不内嵌进 `snc`；场景文件结构 `scenarios/<name>/scenario.yaml` + `criteria-default.yaml` + 仓库根 `catalog.yaml`（详见 `cli-reference.zh-CN.md` §8）。
- Example 场景（存放在场景仓库）：`connectivity`、`cpu`、`memory` 启用；`iperf2` 于 v0.5.0 新增并默认禁用（用 `--check-param iperf2.enabled=true` 启用）；`system-disk`、`data-disk` 预留禁用；fast/durable 默认时长；每项通过 `plugin` 字段引用插件（v0.3.0 起插件实现位于独立仓库 `server-node-checker-plugins`，首次使用前需 `snc plugins update --yes`）。
- `--scenario <name>` 解析顺序：直接文件路径 → `--scenario-dir` → `SNC_SCENARIO_DIR` → `./scenarios` → `~/.config/snc/scenarios`；未找到或 `minSncVersion` 不满足 → 退出 2 并提示拉取方式。
- 用户可用 YAML 覆盖场景与 criteria；规则优先级：插件默认 < 场景 < 用户 criteria。
- 规则操作符：`==`、`!=`、`>`、`>=`、`<`、`<=`、`in`、区间；必需指标缺失按 ERROR 处理【提案】。
- **验收**：场景/评判文件示例与校验错误提示；报告显示规则来源；`iperf2` 检查校验显式控制节点/网卡地址并给出节点对矩阵结果。

### FR-15 分发与仓库【v1】

- 新独立 GitHub 仓库 `server-node-checker`（账号 `taylor840326`）；场景仓库为独立的公开仓库 `server-node-scenarios`（D-33）。
- GitHub Actions（托管 runner）：CI（lint、单测、构建、schema 校验）、Release（`snc` 多架构二进制、预编译静态工具资产、sha256、manifest）。
- Go module 路径与 license 按提案（D-37）：`github.com/taylor840326/server-node-checker`、Apache-2.0。
- **验收**：仓库可访问；CI 绿灯；Release 资产可下载并校验。

### FR-16 清理命令 `snc clean`【v1.1 / v0.2.0】

> 用户新增需求（m02319）：「增加清理命令，用于清理该工具生成的任何文件。但是一定要注意不要破坏系统环境。」9 个边界问题已逐条确认（D-38~D-46，见 §10.3）。

- 子命令：仅 `snc clean`（不提供 `cleanup` 别名，D-38）；命令本身不生成新文件（台账清空且空目录删除后无残留）。
- **生成物台账**：`$XDG_STATE_HOME/snc/artifacts.json`（默认 `~/.local/state/snc/artifacts.json`；D-45）。`snc` 每次生成产物后登记 `{type, path, root, node, address, user, port, local, runId, createdAt, sha256, size, existedBefore}`：

| 类别 | 登记/清理范围 |
|---|---|
| `report` | `snc check` 写出的 JSON 报告（当前目录或 `--output` 指定路径/目录） |
| `log` | `--log-file` 写入/追加的 JSONL 日志 |
| `scenario` | `snc scenarios pull` 拉取的 `catalog.yaml` 与各场景文件（记录 `root` 场景目录） |
| `remote-dir` | worker 节点上运行的临时目录 `/tmp/snc-<version>-<runId>`（正常结束自动清理并删除条目；异常残留由 `snc clean --remote` 清理） |
| `tool` | `snc deps install` / `check --install-deps` 通过 GitHub 资产新安装的工具二进制（记 `existedBefore=false`、真实路径、sha256） |
| `plugin` | `snc plugins add` / `update` 下载的插件二进制与 `catalog.yaml`（`.local/share/snc/plugins/<repo>/...`） |

- **范围与开关**（D-39、D-54）：默认清理本地类别（报告、日志、拉取场景、**插件二进制与缓存**、本地临时残留）；`--reports` / `--logs` / `--scenarios` / `--plugins` / `--temp` 可单独指定；`--tools` 显式清理已安装工具；`--remote` 需要 `--config <nodes.yaml>`（沿用 `--ssh-*` 参数）才清理远端节点残留目录与远端工具；apt/dnf 安装的系统软件包**永不卸载**，`~/.ssh/known_hosts` **永不修改**。
- **安全删除规则**（D-40~D-44）：
  - 台账条目只删普通文件、不删符号链接；拒绝 `/`、家目录本身、`~/.ssh`、`~/.gnupg` 以及 `/etc`、`/usr`、`/var`、`/opt`、`/boot` 等系统目录（`os.TempDir()` 与家目录下普通子路径允许），校验不过则保留并报告（`unsafe path`）；
  - 本地文件删除前校验 sha256 与登记一致；**创建后被用户修改过的文件默认保留并报告**（`modified`），仅 `--force` 才删除已登记条目；**生成前已存在的文件**（`existedBefore=true`，例如覆盖/追加了用户已有报告或日志）**永不自动删除**；
  - 工具二进制仅当由 `snc` 新装、原本不存在且 sha256 与台账一致时删除；原本存在、被替换/升级过的跳过；本地删除先尝试普通 `rm`，失败才用 sudo；远端工具同样校验 sha256 后删除（非 root 节点需要 sudo 可用或 TTY 输入 sudo 密码）；
  - 拉取场景默认一并清理，但只删未改动文件；手工修改过的跳过；只移除变空的场景目录（最多回收至 `~/.config/snc`，不删除上级用户目录）；
  - 远端目录只接受台账登记且严格匹配 `/tmp/snc-<version>-<runId>` 的路径，并检查是否仍被进程使用，活跃则跳过；
  - 确认机制：真正删除必须 `--yes`；`--dry-run` 仅预览；不带 `--yes` 且非 dry-run 时打印计划并以退出码 `2` 拒绝（不做交互式确认，D-44）。
- **旧产物（无台账，v0.1.0 生成，D-40）**：接受「台账 + 内容校验的安全扫描」：当前目录 `snc-*.json` 且 JSON 内 `tool.name == "server-node-checker"` 的报告；默认场景目录中 `catalog.yaml` 可解析且场景 `name`/`version` 匹配、文件未改动的场景；默认临时目录中严格命名的 `/tmp/snc-*` 目录（经过期/活跃检查）与旧临时文件。
- **输出**：文本（英文）逐条列出 `remove`/`kept`/`errors` 与原因；`--json` 输出 `{schemaVersion:"1", dryRun, removed:[{type,path,node,reason}], kept:[...], errors:[{type,path,node,message}], summary:{removed,kept,errors}}`。
- **台账收尾（D-45）**：清理成功删除的条目从台账移除；无剩余条目时删除台账文件及其空目录。
- **退出码（D-46）**：`0` 全部清理成功或无可清理项；`1` 有跳过/保留/删除失败；`2` 用法或执行错误（含缺 `--yes`、SSH/配置错误）。
- **验收**：单测覆盖台账/路径守卫/修改文件保留/`--force`/dry-run/JSON/旧产物扫描/退出码；OrbStack 本地与双节点 e2e 验证报告、日志、拉取场景、工具、远端临时目录清理及 `--yes`/`--dry-run` 行为；`snc clean` 不触及系统包与 `known_hosts`。

### FR-17 插件独立仓库与外部插件管理【v1.2 / v0.3.0】

> 用户新增需求（m03517）：「plugins 目录拆分到独立的 GitHub 仓库；`plugins` 命令不仅列出，还可以增加定制化仓库地址应用别人的仓库（私有插件放单独仓库）；支持 `update` 子命令更新指定插件仓库信息；`list` 输出哪个定制化插件仓库；可以删除指定仓库，删除仓库已安装的依赖不用级联删除，可通过 `clean` 统一清理；plugins 编译的二进制文件包放到该独立 plugins 仓库的 Release；connectivity、CPU、memory 插件可以不动。」
> 12 个设计与边界问题已逐条确认（D-47~D-58，见 §10.4）。

- **仓库拆分**：主仓库 `server-node-checker` 保留 `pkg/plugin`（SDK/协议/注册表）、`pkg/plugin/pluginmain`（插件入口）、`pkg/plugin/plugintest`（一致性测试）与 `pkg/pluginrepo`（仓库管理/外部插件宿主）；插件实现迁至独立仓库 `server-node-checker-plugins`；v0.5.0 在该仓库新增 `iperf2` 插件（其余 connectivity/cpu/memory/example 逻辑不变）。
- **插件仓库布局**：`catalog.yaml`（`apiVersion: snc/v1`、`kind: PluginCatalog`、`protocolVersion: 1`、`releaseTag`、`minSncVersion`、`plugins[]` 含 `assets` 每平台 sha256 / `defaultCriteria` / `requirements` / `defaults`）、`manifest.json`（外部工具清单，v0.4.0 起）、`plugins/<name>/` 源码（connectivity/cpu/memory/example/iperf2）、`cmd/snc-plugin-<name>/` 入口（`pluginmain.Main`）、`scripts/build-stress-ng.sh` 与 `.github/workflows/`（CI + 发布 `plugins-v<version>` Release + 手动工具发布 `tools-release.yml`）。发布资产包含全部插件的 linux/amd64、linux/arm64 静态二进制、`catalog.yaml`（或 manifest）与 `SHA256SUMS`/checksums。
- **插件运行时**：插件进程为目标节点本地静态二进制，子命令 `describe`/`collect`（v0.5.0 起节点对检查还支持 `server`/`client`）；请求经环境变量 `SNC_REQUEST_B64`（base64 JSON：`protocolVersion=1`、`node`、`profile`、`duration`、`options`、`runId`、`isControl`）传入；stdout 输出 NDJSON 事件（`metric`/`label`/`evidence`/`log`/`result`/`error`）。检测框架在预检阶段按节点平台分发 `snc-plugin-<name>` 到目标节点（控制节点本地使用缓存路径），校验 sha256 后在节点本地执行并回传结果；不支持的平台/缺少二进制 → 退出 2。
- **插件仓库管理命令**：
  - `snc plugins add <owner/repo|URL|local-dir> [--name <n>] [--branch <b>] [--dry-run] [--yes] [--json]`：登记插件仓库并下载 catalog 与各平台插件二进制；默认官方仓库 `official`（`github.com/taylor840326/server-node-checker-plugins`）预置在注册表中；支持私有仓库（下载时使用 `GITHUB_TOKEN`）。
  - `snc plugins update [name...] [--dry-run] [--yes] [--json]`：刷新 catalog 并下载变更的二进制；无名称时更新全部已登记仓库。
  - `snc plugins remove <name> [--json]`：只删除注册表登记与 catalog 缓存，**不删除**已下载插件二进制/依赖，由 `snc clean`（默认含插件）或 `snc clean --plugins` 统一清理。
  - `snc plugins list [--deps] [--json]`：列出已下载插件，输出 `name/version/source（仓库名）/repo（仓库地址）/description/checks`，`--deps` 追加插件声明的依赖；无插件时提示 `snc plugins add`/`update`。
- **下载确认（D-52）**：`plugins add`/`update` 实际下载插件二进制必须带 `--yes`；`--dry-run` 只拉取/校验 catalog 并给出计划（不写文件）；缺 `--yes` 时输出计划并以退出码 2 拒绝。
- **注册表与缓存路径（D-53）**：注册表 `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`（默认 `~/.config/snc/plugins/repos.yaml`）；catalog 与二进制缓存 `$XDG_DATA_HOME/snc/plugins/<repo>/...`（默认 `~/.local/share/snc/plugins/`）；不再支持 `SNC_PLUGIN_PATH`；同一本地用户的仓库/缓存共享，不按 SSH 目标用户区分（D-58）。
- **解析与安全**：场景 check 的 `plugin` 字段在已登记仓库的 catalog 中按名解析（未知/多仓库冲突 → 退出 2，提示 `snc plugins update --yes` 与 `snc plugins list`）；`add`/`update` 原子写入、sha256 必须匹配、失败回滚本次写入的文件与台账；仓库不可达/catalog 非法/校验失败时保留旧缓存并退出 2，不做部分写入；`plugins remove` 后插件立即从解析结果中消失（旧二进制留在磁盘直到 `snc clean`）。
- **生成物台账**：下载的插件二进制与 `catalog.yaml` 以 `type=plugin` 登记，`snc clean` 默认清理未修改且哈希一致的插件文件，修改过的默认保留、`--force` 才删。
- **验收**：`snc plugins add`（本地/远程仓库）→ `list --json` 显示来源仓库 → `check --scenario example` 使用外部 connectivity/cpu/memory 插件在本地/多节点 e2e 跑通并清理远端临时目录；`plugins update` 更新 catalog/二进制；`plugins remove` 保留已下载文件且 `snc clean` 可清理；缺少 `--yes` 退出 2；独立插件仓库 CI 与 `plugins-v*` Release 资产/校验和可下载验证。

### FR-18 外部工具清单迁入插件仓库【v1.3 / v0.4.0】

> 用户要求（m04713）：「这个 tools-stress-ng-0.18.07 应该放在 server-node-checker-plugins 仓库中。对应的 manifest.json 也是。当 plugins 仓库添加进来后 manifest.json 文件也会随着插件引入，主仓库的 snc deps 命令需要适配这个改动。」方案经用户确认（「可以，一起改吧」，D-59~D-65）。

- **工具清单位置与拉取**：插件仓库根目录 `manifest.json`（`schemaVersion: "1"`，`tools.<name>` 含 `minVersion`、`repo`、`releaseTag`、`assets`、`sha256`、`apt`/`dnf`/`epel`，v0.4.0 新增可选 `paths`/`versionArgs`/`versionPattern`）；`plugins add/update` 随 catalog 一并拉取（缺失 → 空清单；存在但非法 → 失败且不写部分文件）并缓存到 `$XDG_DATA_HOME/snc/plugins/<repo>/manifest.json`；`remove` 同时删缓存 catalog 与 manifest（二进制保留）；默认 `snc clean` 一并清理。
- **解析规则**：`deps check|install` 与 `check --install-deps` 对每个工具依赖，从声明它的插件所属仓库的 manifest 取规格；多个来源仓库定义不同则退出 2 并指明仓库，定义一致则合并；没有 manifest 条目时仍可按 PATH 探测并回退 apt/dnf；`--deps-source github` 仅在 manifest 钉扎了对应平台资产时可用（`repo`/`releaseTag`/`assets`/`sha256` 齐全，sha256 64 位小写十六进制，资产名不含路径分隔符）。
- **探测扩展（D-62）**：按 `paths` 顺序（绝对路径）探测，未命中再回退按工具名查 PATH；`versionArgs` 默认 `--version`；`versionPattern` 为正则（优先使用捕获组 1）；可执行文件存在但版本无法解析且声明了 `minVersion` 时状态为 `unknown`，`deps install` 拒绝继续安装并报错，不覆盖已有可执行文件；`deps check` 将 `unknown` 计入 errors 并退出 2。
- **主仓库迁移（D-61）**：删除 `tools/`（`manifest.json`、`embed.go`）、主仓库 `.github/workflows/tools-release.yml` 与 `scripts/build-stress-ng.sh`；工具构建/发布工作流迁至插件仓库，`tools-stress-ng-0.18.07` 资产发布在插件仓库（`repo: taylor840326/server-node-checker-plugins`，sha256 与旧主仓库 Release 一致）；主仓库旧 `tools-stress-ng-0.18.07` Release 保留不删，仅用于兼容 v0.3.0 二进制。
- **验收**：本地插件仓库（含 manifest.json）`plugins add` 后 `snc deps check --scenario example --json` 能解析 `stress-ng` 并输出 `ok`；`plugins remove` 后 manifest 缓存删除、`snc clean` 不残留；`snc plugins add` 校验失败回滚；CI e2e 从插件仓库 `manifest.json` 读取 stress-ng 钉扎信息并可下载校验；主仓库无 `tools/` 目录仍可构建/测试通过；文档/CLI 参考更新到 v1.3/v0.8。


### FR-19 以太网全网吞吐检查（`iperf2`）【v1.4 / v0.5.0】

> 用户需求（m05336）：新增以太网打流插件，用 iperf2 在每两个节点之间互打；每个节点以 `iperf -i1 -s` 作服务端；N 个节点中，节点 1 测 2..N、节点 2 测 3..N，依此类推，串行执行，各测上行与下行（带与不带 `-R`）；基线取 `ethtool` 的网卡协商速率；iperf SUM 带宽除以协商速率须 ≥ 90%；网卡名默认 `eth0` 可配置。需求已逐条评估确认（D-67~D-70，§10.7），Web/TUI Demo 截图在实现前已批准。

- **检查与插件**：场景检查名与插件名均为 `iperf2`；插件位于 `server-node-checker-plugins`（`plugins/iperf2`、`cmd/snc-plugin-iperf2`），在 `catalog.yaml` 中声明 `pairwise: true`。
- **参与节点与顺序**：含控制节点在内的全部节点参与；节点顺序为 `nodes.yaml` 中的顺序；所有有序对 `i < j` 串行测试（全局同一时刻只跑一个节点对/方向组）；每对先测正向（发起方 `i` → 目标 `j`）再测反向（同一客户端加 `-R`）；仅 TCP。
- **执行方式（方案 B）**：runner 集中编排——在所有节点并行启动 `iperf -i1 -s` 服务端（插件运行 `server` 子命令并上报就绪）；对每个节点对/方向运行 `client` 子命令（`iperf -c <serverAddress> -B <clientAddress> -i 1 -t <duration> -P <streams> -p <port> -f m`，反向另加 `-R`）；收集结果；结束时停止全部服务端（含错误/中断时）。不使用协调端口。
- **时长/选项**：单方向时长来自现有检查时长（场景 profile 或 `--duration`），不新增时长参数；默认 `port: 5001`、`streams: 32`、`thresholdPercent: 90`、`mode: full-mesh-serial`；`options.nics` 为必填映射 `{<节点>: {<NIC>: <IP 或 IP/CIDR>}}`（v0.7.0）；旧 `options.nic` 与列表/字符串形式 `nics` 均被拒绝；每块已配置网卡均串行做全网测试。
- **网卡配置**：网卡地址只配置在场景参数 `options.nics.<node>.<nic>`（或 `--check-param` JSON）；`nodes.yaml` 的 `nics` 被拒绝并提示迁移；每个被测节点必须为每块被测网卡提供地址；客户端用 `-B` 绑定本端 IP。
- **基线与判定**：协商速率从**发起节点**通过 `ethtool <nic>` 读取（`Speed:` 单位 Mb/s，`G` 换算）；利用率 = iperf SUM 带宽 / 协商速率 × 100；恰好 90% 通过；低于 90% 将该节点对/方向标记 FAIL，运行继续完成全部剩余测试，并列出低带宽节点对供复测；ethtool 速率无效/缺失则将该节点对/方向标记 SKIP 并注明「需复测」（不进行打流）；命令/服务端/超时失败为 ERROR。检查总体结论：有任意 FAIL 则 FAIL，否则有任意 SKIP 则 SKIP，否则 PASS（有任意错误则 ERROR）。
- **控制节点与安全**：启用 iperf2 时，控制节点必须在 `nodes.yaml` 中显式配置且地址可达；自动添加的 `127.0.0.1` 控制节点属配置错误；少于 2 个节点为错误；端口被占用/服务端启动失败为错误。
- **超时与进度**：检查超时延长为「有向测试总时长 + 启动/清理缓冲（每网卡约 3 分钟）」；进度按 网卡 → 节点对 → 方向（`done/total`）上报，并展示当前命令/基线。
- **结果与报告**：每个节点对/方向行记录到状态/报告（网卡、流量方向 `from → to`、方向 `forward`/`reverse -R`、SUM Mbps/Gbps、基线 Mbps/Gbps、利用率 %、结论、备注）；行按失败/低带宽优先排序（ERROR → FAIL → WARN → SKIP → PASS），其后为总体摘要；节点结论反映参与健康度（低带宽节点对不会把节点标为不健康）。
- **外部工具**：`iperf >= 2.1.0`（用于 `-R`/`--reverse`）与 `ethtool`；在插件仓库 `manifest.json` 中声明为 `iperf`/`ethtool` 工具（apt/dnf，可选 GitHub Release 静态资产）；`snc deps check|install` 从插件仓库解析。
- **场景**：`example` 新增默认禁用的 `iperf2` 检查（fast 每方向 1m / durable 每方向 5m，使用上述选项）及针对 `pairs_failed`、`pairs_error`、`pairs_skipped` 的评判规则；用 `--check-param iperf2.enabled=true` 启用；场景版本 1.0.2 要求 snc v0.5.0。
- **界面**：Web 与 TUI 按已批准 Demo 增加 iperf2 检查/详情卡片/`IPERF2 RESULTS` 表（见 `design/demo/iperf2/`）；多网卡地址在节点详情中展示。
- **验收**：单元测试覆盖计划构建（顺序、方向、多网卡、校验）、节点对结果排序/指标/findings、ethtool 解析、runner 编排（服务端启动/串行客户端/停止、进度、超时延长）与启用参数覆盖；插件测试覆盖 iperf 输出解析、ethtool 速率解析、阈值边界、SKIP/FAIL 逻辑；容器 e2e 验证未显式配置控制节点的 iperf2 以退出码 2 结束；插件发布 `plugins-v0.1.3` 发布双架构 iperf2 二进制并钉扎 catalog sha；场景发布 v1.0.1 发布 example 1.0.2；文档（需求/架构/CLI/README/QA）中英文同步更新。

---
## 6. 默认值与待确认提案（请评审）

| 编号 | 提案 | 理由 / 备注 |
|---|---|---|
| P-01 | Go module：`github.com/taylor840326/server-node-checker`；license：**Apache-2.0** | 仓库归属 `taylor840326`；若需改用 org 请指定 |
| P-02 | CPU 检查命令：`stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout <dur>`；判定：退出码 0 且输出无失败/错误计数且每节点 `compute_errors == 0`；同时采样 CPU 利用率 ≥ 95% 作为 WARN 级辅助指标 | 需 hardware-engineer 在 OrbStack 验证 stress-ng 版本行为后定稿 |
| P-03 | 内存检查口径：目标为**整机 `MemTotal` 的 80%**（2026-12-26 用户要求由 90% 下调至 80%，避免 OOM）；`--vm-keep` 保持占用并持续用不同 method 覆写/校验（数据更替）；worker 数由插件按核数计算；目标字节为整机 `MemTotal` 的 targetPercent%，作为所有 worker 的**合计值**传给 stress-ng（0.18.x 内部均分给各 worker，每 worker 实际分配 = 目标字节 / workers）；通过条件：退出码 0、无错误、实测峰值占用 ≥ 80%（插件默认 criteria） | 真实环境验证发现 stress-ng 0.18.x 会把 `--vm-bytes` 按 worker 均分；若按每 worker 传目标值会导致总量只有目标值的 1/workers（v0.1.1 已修复）；v0.1.2 下调默认目标与峰值阈值到 80% |
| P-04 | **已确认（D-34）**：时长统一只用 `--duration`（覆盖所有启用的检查项；最小 1m、最大 168h）；不提供按项覆盖 | 用户确认 |
| P-05 | Web 默认 `127.0.0.1:8787`；用户名 `admin`，密码优先 `--web-password` / 环境变量 `SNC_WEB_PASSWORD`，否则启动时随机生成并打印到终端（只打印一次）；检查结束后 Web 保留，直到用户 Ctrl-C | 需确认环境变量名与默认端口 |
| P-06 | 状态推送：`/api/v1/events`（SSE）+ `/api/v1/status` 快照；前端断线自动重连并回退轮询 | |
| P-07 | 报告默认文件名 `snc-<scenario>-<YYYYMMDD-HHMMSS>.json`，写当前目录；`--output` 指定路径 | |
| P-08 | 依赖缺失时默认报错退出（2）并提示；`--install-deps --yes` 自动安装 | 避免无意修改节点系统 |
| P-09 | 界面英文（已确认）；**文档用中文**（评审与交付团队使用），代码注释/标识符英文 | 若需英文文档请说明 |
| P-10 | 仓库 `server-node-checker` 同时承载源码与工具 Release 资产（`tools-<name>-<version>` tag，含 `manifest.json` 与 sha256） | 若希望工具独立仓库请说明 |
| P-11 | CI 使用 GitHub 托管 runner：`ubuntu-latest`（amd64）与 `ubuntu-24.04-arm`（arm64，公开仓库可用）；发布资产至少含 `snc-linux-amd64`、`snc-linux-arm64` | 需确认 arm64 runner 可用性 |
| P-12 | 单测覆盖率目标 ≥ 70%（核心包 pkg/criteria、pkg/plugin、pkg/state、pkg/report、pkg/runner 逻辑）；集成测试用 OrbStack 多 VM | |
| P-13 | 错误分类：配置/参数错误、SSH 认证/连通、sudo 不可用、依赖缺失、检查执行失败（ERROR）、检查不通过（FAIL）、中断（130/2） | 退出码映射见 FR-01 |
| P-14 | 24h 耐久档：本期以缩短时长验证流程与默认配置；完整 24h 浸泡测试标记为「未验证/待真机」，除非提供足够时间窗口 | 需确认验收口径 |
| P-15 | 节点清单条目格式（`nodes.yaml`）：IP 或主机名；可选 `user@host` 扩展；SSH 端口由 `--ssh-port` 或节点配置指定（默认 22） | `-N` 已去掉（D-32） |
| P-16 | **已确认（D-26）**：普通用户执行 `sudo -n <cmd>`；`sudo -n` 失败时在终端交互输入 sudo 密码（回显关闭、仅进程内存、可复用到全部节点，经 SSH stdin `sudo -S -p '' -v` 验证并缓存凭据）；非交互环境不回退，FAIL 并提示配置 NOPASSWD | 密码不落盘；不支持在命令行直接传密码 |
| P-17 | **已确认（D-33）**：场景独立公开仓库 `github.com/taylor840326/server-node-scenarios`；结构 `catalog.yaml` + `scenarios/<name>/scenario.yaml`、`criteria-default.yaml`；`SNC_SCENARIO_REPO` / `--repo` 可覆盖地址 | 场景与 `snc` 源码仓库分离 |
| P-18 | **已确认（D-33）**：`scenarios pull` / `scenarios show` / `scenarios list --remote` 内置；默认拉取目录 `~/.config/snc/scenarios` | 仍支持 `git clone` + `--scenario-dir` |

---

## 7. 非功能需求

| 编号 | 需求 | 指标/约束 |
|---|---|---|
| NFR-01 | 静态单二进制 | `CGO_ENABLED=0`、`-trimpath`；无动态库依赖；`file` 显示 statically linked；预计二进制 < 25MB |
| NFR-02 | 最少外部依赖 | 框架自身不依赖外部工具；插件显式声明所需工具；SSH 客户端内建（`golang.org/x/crypto/ssh`） |
| NFR-03 | 平台兼容 | linux/amd64、linux/arm64；Ubuntu 22.04/24.04/26.04；RHEL 8/9/10、CentOS、Rocky |
| NFR-04 | 可靠性 | 24h 长时运行稳定；节点失联必须标 ERROR，不能误判 PASS；超时与 Ctrl-C 能清理远端进程；状态更新不丢事件 |
| NFR-05 | 性能 | 启动 < 1s；状态更新到 TUI/API ≤ 1s；常驻内存 < 150MB；单节点采样开销可忽略 |
| NFR-06 | 安全性 | 密钥免密、不存储密码；Web Basic Auth（常量时间比较）；默认只监听 127.0.0.1；输出安全头；参数化远程命令；临时目录 0700；报告脱敏 |
| NFR-07 | 可维护性 | 插件与框架隔离；规则引擎/状态机/报告有完整单测；插件协议文档 + 示例 + 一致性测试；关键决策有 ADR |
| NFR-08 | 国际化 | 界面（TUI/Web/报告摘要）英文；文档中文（已确认 D-30） |
| NFR-09 | 可观测性 | 结构化日志（运行日志文件可选 `--log-file`）；每检查有开始/结束时间与耗时的证据 |
| NFR-10 | 无 shell 依赖 | 远程执行不依赖 bash 特性；命令通过 SSH exec 传递，支持最小化系统 |

---

## 8. 约束与假设

- 集成验证环境：本机 macOS + OrbStack（Linux VM/容器），必要时 GitHub Actions（ubuntu-latest）。无真实物理多节点；OrbStack 多台 Linux 机器可模拟 SSH 多节点与 sudo。
- 控制节点必须能 SSH 到所有节点（含自身本地执行）；节点间免密与 sudo 按 D-11/D-12。
- 网络时间同步、DNS 等不在 v1 范围。
- GitHub 托管 runner 必须可用；arm64 runner 可用性需在 G1/G2 验证。
- 首版以 OrbStack 内缩短时长（分钟级）完成功能验收；完整 1h/24h 档位仅验证默认值配置与过程能力。
- 真实硬件 CPU/内存错误注入不可行，采用「正常通过 + 模拟错误（假 stress-ng/故障注入）+ 进程被杀」验证判定路径。
- 评审已于 2026-12-25 通过（需求、架构、CLI 均已确认）；开始实现即建仓库、推送 GitHub 并编写代码。

---

## 9. 首版验收标准（Definition of Done）

1. **构建**：`linux/amd64` 与 `linux/arm64` 静态二进制产出；`snc version` 正常；无 CGO 动态依赖。
2. **功能**：框架 + CPU 检查 + 内存检查 + Example 场景 + fast/durable + 自定义时长 + 评判分层 + `--config nodes.yaml` 节点清单 + 控制节点参与 + 场景仓库子命令。
3. **多节点**：OrbStack 两台及以上 Linux 节点经真实 SSH 跑通一次完整检查（时长缩短）；SSH 免密/sudo 不满足时终止并给出提示。
4. **界面**：TUI（多色、实时）、`--web` 单页（英文、Basic Auth、与 Demo 风格一致）、`/api/v1/status` 与 `/api/v1/events`。
5. **报告**：JSON 报告通过 schema 校验，含证据与规则来源；退出码 0/1/2 验证。
6. **依赖**：`snc deps check/install` 在 OrbStack Ubuntu 上装回 stress-ng 验证通过；代理环境变量透传验证。
7. **安全**：无 `--yes` 拒绝执行；Ctrl-C 后节点无残留 stress-ng 进程。
8. **CI/CD**：GitHub Actions 绿灯（lint、test、交叉编译）；Release 资产与校验和可下载。
9. **文档**：README、使用说明、插件协议、场景/评判参考、架构文档与 ADR。
10. **QA**：QA 签发（G4）；未验证项（如 24h 实跑、真实硬件内存错误）在交付说明中显式列出。
11. **清理**（FR-16）：`snc clean` 清理报告/日志/拉取场景/插件二进制与缓存/临时残留/远端临时目录/已安装工具，具备台账校验、`--dry-run`、`--yes` 与危险路径防护；不破坏系统环境；本地与双节点 e2e 验证通过。
12. **外部插件**（FR-17）：`plugins/` 实现拆分为独立仓库 `server-node-checker-plugins` 并在其 Release 发布 linux/amd64+arm64 插件二进制；`snc plugins list/add/update/remove` 支持官方与定制/私有仓库，场景通过外部插件执行，`plugins remove` 不级联删除下载文件（由 `snc clean` 清理）；主仓库/插件仓库 CI 与多节点 e2e 验证通过。

---

## 10. 评审确认结果（2026-12-25 用户回复）

### 10.1 第一轮（需求 / 架构）

1. **内存 80%**：按整机 `MemTotal` 的 80% 计算（v0.1.2 起；此前为 90%）。
2. **Web 默认**：`127.0.0.1:8787`、`admin`、随机密码仅打印一次。
3. **依赖缺失**：默认报错退出；`--install-deps --yes` 才自动安装。
4. **24h 档**：本期只做缩短时长验证。
5. **sudo 交互密码**：**需要支持**（D-26）。
6. **文档语言**：中文。
7. **架构侧**：用户回复「没有问题」——插件协议、纯 Go SSH、状态 schema 与路由、场景/评判 YAML 与规则优先级、安装来源顺序、Demo 视觉与信息架构全部通过（D-31）。

### 10.2 第二轮（CLI 细节，全部确认）

| 问题 | 结论 |
| --- | --- |
| 场景仓库名与可见性 | `server-node-scenarios`，**公开**仓库（D-33） |
| 场景拉取 | **内置** `scenarios list --remote` / `pull` / `show`（D-33） |
| `--config` 与 `-N` | **保留 `--config`，去掉 `-N`**（D-32） |
| 未给节点来源 | **默认只查控制节点**（D-32） |
| 时长覆盖 | **统一只用 `--duration`**；不提供按项时长覆盖（D-34） |
| ♦ 建议项 | 未逐项否决，按保留处理（D-36） |
| `deps --profile` | **不带**（D-35） |
| `deps install --yes` | **需要**（D-35） |
| `check --install-deps` | **保留**（D-35） |

用户未单独表态项（按提案执行，D-37）：Go module `github.com/taylor840326/server-node-checker`、Apache-2.0；工具 Release 资产与源码同仓库；CPU/内存命令与判定细节（P-02、P-03）。

### 10.3 第三轮（`snc clean` 清理命令，9 问全部确认）

| # | 问题 | 结论 | 决策 |
| --- | --- | --- | --- |
| 1 | 命令名/别名 | 只使用 `snc clean`，不提供 `cleanup` 别名 | D-38 |
| 2 | 默认范围 | 默认本地；`--remote` 需 `--config` + SSH；`--tools` 显式；apt/dnf 包与 `known_hosts` 永不清理 | D-39 |
| 3 | 旧产物（无台账） | 接受「台账 + 内容校验安全扫描」 | D-40 |
| 4 | 创建后被修改文件 | 默认保留并报告，`--force` 才删已登记条目 | D-41 |
| 5 | 已安装工具 | 仅删 snc 新装且 sha256 未变的二进制；原存在/被替换跳过 | D-42 |
| 6 | 拉取场景 | 默认一并清理，只删未改动文件 | D-43 |
| 7 | 确认机制 | 删除需 `--yes`；`--dry-run` 预览；缺 `--yes` 打印计划退出 2 | D-44 |
| 8 | 台账位置 | `$XDG_STATE_HOME/snc/artifacts.json`，无剩余条目时删台账与空目录 | D-45 |
| 9 | 退出码 | 0 成功 / 1 跳过或失败 / 2 用法或执行错误 | D-46 |

### 10.4 第四轮（外部插件仓库，12 问全部确认）

| # | 问题 | 结论 | 决策 |
| --- | --- | --- | --- |
| 1 | 插件分发形态 | 选择 B：插件协议 v1，预编译二进制经插件仓库分发，不在安装时源码编译；插件源码拆到独立仓库 `server-node-checker-plugins`，connectivity/cpu/memory 逻辑不变 | D-47、D-48 |
| 2 | 默认插件仓库与私有仓库 | 默认官方仓库 `server-node-checker-plugins`（`github.com/taylor840326/server-node-checker-plugins`，name `official`）；支持添加私有/定制仓库地址 | D-49、D-50 |
| 3 | 插件二进制分发位置 | 节点本地运行：按目标节点平台分发到各节点并本地执行（含控制节点）；不通过控制节点 RPC 代理远端执行 | D-48 |
| 4 | `plugins` 命令集合 | `add` 下载二进制、`update` 刷新仓库信息；`add`/`update` 支持 `--dry-run`；`remove`/`list` 按用户需求 | D-49 |
| 5 | 删除仓库语义 | 仅删除仓库登记与 catalog 缓存，不删除已下载插件二进制/资源；由 `snc clean` 统一清理 | D-50 |
| 6 | `clean` 默认范围 | 默认 `snc clean` 就包含插件（插件二进制与缓存）；`--tools` 仍显式；仓库登记由 `plugins remove` 管理 | D-54 |
| 7 | 下载确认 | `plugins add`/`update` 下载需要 `--yes`；`--dry-run` 预览；缺 `--yes` 打印计划退出 2 | D-52 |
| 8 | 本地路径 | 注册表 `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`；缓存 `$XDG_DATA_HOME/snc/plugins/<repo>/`；不再支持 `SNC_PLUGIN_PATH` | D-53 |
| 9 | 离线/仓库不可达 | 保留旧缓存，退出 2，不做部分修改 | D-56 |
| 10 | catalog 与 Release 规范 | catalog 由插件仓库维护（protocolVersion 1、releaseTag、minSncVersion、资产 sha256）；Release tag `plugins-v<version>` 含双架构二进制 + manifest/catalog + checksums | D-51、D-57 |
| 11 | 错误处理 | 仓库不可达/非法保留旧缓存退出 2；场景缺插件退出 2；插件崩溃/非法输出 → 检查 ERROR 退出 2；协议版本不匹配、版本/平台缺失 → 显式报错退出 2 | D-55、D-56 |
| 12 | 插件仓库共享 | 同一本地用户共享仓库/缓存（不按 SSH 目标用户区分），不同用户由 HOME/XDG 隔离 | D-58 |

### 10.5 第五轮（外部工具清单迁入插件仓库，方案确认）

用户（m04713）提出将 `tools-stress-ng-0.18.07` Release 与 `manifest.json` 迁到 `server-node-checker-plugins` 仓库，`manifest.json` 随插件仓库引入，主仓库 `snc deps` 适配；对评估方案回复「可以，一起改吧」，确认如下默认选项：

| # | 决策点 | 结论 | 决策 |
| --- | --- | --- | --- |
| 1 | manifest 文件名/位置 | 插件仓库根目录 `manifest.json`，随 catalog 在 `plugins add/update` 拉取并缓存 | D-59 |
| 2 | 缺失/非法 manifest | 缺失允许（视为空）；非法导致 add/update 失败、旧缓存不动、回滚本次写入 | D-59 |
| 3 | 工具解析归属 | 按声明插件所属仓库的 manifest；多仓库不同定义报错，一致则合并；无条目回退 PATH 与 apt/dnf | D-60 |
| 4 | 主仓库旧清单/旧发布 | 删除内嵌 manifest、`tools/`、发布工作流与构建脚本；旧主仓库 Release 保留只读兼容 v0.3.0；插件仓库发布 `tools-stress-ng-0.18.07` | D-61 |
| 5 | 探测字段与未知版本 | 新增 `paths`（绝对路径候选）、`versionArgs`、`versionPattern`；存在但版本不可解析且要求最低版本 → `unknown`，拒绝安装并报错 | D-62 |
| 6 | 工具资产来源与本地仓库 | 只支持 GitHub Release 资产（repo/releaseTag/assets/sha256）；本地仓库缓存 manifest 但不支持 file:// 工具下载；私有仓库沿用 GITHUB_TOKEN/tokenEnv | D-63 |
| 7 | 清理语义 | `plugins remove` 删 manifest+catalog 缓存、保留二进制；默认 `snc clean` 清理 manifest | D-64 |
| 8 | 版本 | 主仓库 v0.4.0；插件仓库 catalog/插件版本不变（minSncVersion 仍 v0.3.0） | D-65 |

### 10.6 第六轮（内存默认阈值调整）

| # | 决策点 | 结论 | 决策 |
| --- | --- | --- | --- |
| 1 | 内存默认目标/阈值 | 用户要求（2026-12-26）：「mem插件把阈值降低到80%，否则非常容易触发OOM」；memory 插件默认 targetPercent 90% → 80%，默认 criteria `peak_mem_percent >= 80`；example 场景 `targetPercent` 与 `criteria-default.yaml` 同步调整为 80%；插件 memory 版本 1.0.2，发布 `plugins-v0.1.2` | D-66 |

### 10.7 第七轮（v0.5.0 以太网 iperf2 全网检查确认）

| # | 决策点 | 结论 | 决策 |
| --- | --- | --- | --- |
| 1 | 范围与参与节点 | 每两个节点之间新增以太网打流插件 `iperf2`；每个节点运行 `iperf -i1 -s`；控制节点同样参与 | D-67 |
| 2 | 顺序与串行 | 按 `nodes.yaml` 指定的顺序串行执行；全局同一时刻只跑一个节点对/方向组；节点 i 测 j > i，正反向（`-R`）都测 | D-67 |
| 3 | 服务端生命周期与架构 | 方案 A：检查开始时在所有节点启动 `iperf -i1 -s` 服务端并保持到结束，最后停止；方案 B：runner 集中调度——全节点服务端启动、串行节点对客户端、结果收集、服务端停止；不使用协调端口；端口被占用为错误 | D-67、D-69 |
| 4 | 单方向时长与选项 | 复用现有检查 `duration`（场景/`--duration`），不新增时长参数；默认端口 5001；`-P` 默认 32；仅 TCP；插件/检查名 `iperf2` | D-67 |
| 5 | 网卡与基线 | v0.7.0：场景参数必须配置 `options.nics.<node>.<nic>`；`nodes.yaml` 的 `nics`、旧 `nic`/列表 `nics` 均被拒绝；基线仅取发起节点的 `ethtool` 协商速率 | D-68、D-71~D-73 |
| 6 | 判定阈值 | 恰好 90% = PASS；任意节点对/方向低于 90% → 继续全部测试，之后报告低带宽节点对（后续复测）；ethtool 速率无效/缺失 → SKIP 并提示复测；检查有任意 FAIL 则 FAIL，仅当全部为 SKIP 才 SKIP | D-68 |
| 7 | 报告/界面 | 列出全部节点对/方向明细，失败/低带宽优先，并附总体摘要；Web/TUI Demo 截图已批准 | D-70 |
| 8 | 控制节点与校验 | 控制节点必须显式配置且地址可达（自动添加的 `127.0.0.1` 为错误）；每个节点必须有网卡地址；少于 2 个节点为错误 | D-69 |
| 9 | 超时与进度 | 检查超时自动延长为总测试时长 + 启动/清理缓冲（每网卡约 3 分钟）；进度按 网卡 → 节点对 → 方向 | D-69 |
| 10 | 工具依赖安装 | `iperf >= 2.1.0` 与 `ethtool` 在插件仓库 `manifest.json` 中声明；经 apt/dnf 安装（如提供则用 GitHub Release 资产） | D-70 |
| 11 | 场景集成 | `example` 新增默认禁用的 `iperf2`；单方向 1m（fast）/ 5m（durable）；用 `--check-param iperf2.enabled=true` 启用 | D-70 |
| 12 | 少量节点 | 启用 iperf2 时少于 2 个节点 → 配置/安全错误（退出码 2），与显式控制节点要求一致 | D-69 |

## 11. 需求追溯矩阵

| 用户需求 | 功能需求 | 状态 |
|---|---|---|
| 1. ALL IN ONE 部署前硬件检查 CLI；名称 snc | FR-01、FR-15 | v1 |
| 2. Go 框架 + 插件 | FR-03 | v1 |
| 3. 每个插件一类硬件检查项 | FR-03、FR-04、FR-05 | v1（CPU/内存）；其余预留 |
| 4. 采集→分析→判定；通用+可定制评判 | FR-03、FR-14 | v1 |
| 5. Linux amd64/arm64 静态编译、最少依赖 | NFR-01~03、FR-15 | v1 |
| 6. 多色 TUI、状态 API、单页 Web | FR-07、FR-08、FR-09 | v1 |
| 7. 依赖外部工具（stress-ng/elbencho/iperf2/ib_*） | FR-04、FR-05、FR-11、FR-13、FR-19 | 已实现 stress-ng（CPU/内存）+ iperf/ethtool（iperf2）；elbencho/ib_* 预留 |
| 8. iperf2 节点两两互打 | FR-13、FR-19 | 已在 v0.5.0 实现（iperf2 插件，example 中默认禁用） |
| 9. RDMA 节点互打 | FR-13 | 预留（v2） |
| 10. root/普通用户免密 SSH + sudo | FR-02、D-11、D-12 | v1 |
| 11. 依赖检测/安装，支持代理 | FR-11 | v1 |
| 12. GitHub 仓库预编译静态工具，默认 /usr/local/bin | FR-11、FR-15 | v1 |
| 13. Ubuntu 22.04+/RHEL 8+ | NFR-03、D-19 | v1 |
| 用户补充：fast/durable、1h/24h、CPU/内存检查方式 | FR-04、FR-05、FR-06 | v1 |
| 用户补充：Example 场景 | FR-14 | v1（CPU/内存） |
| 用户补充：插件内编译 + 公开协议 | FR-03 | v1 |
| 用户补充：`-N` 逗号/文件、控制节点参与、分发 | FR-01、FR-02 | v1 |
| 用户补充：全互联、串行、iperf2、端口可改、RDMA 设备表 | FR-13 | iperf2 已在 v0.5.0 实现；RDMA 预留（v2） |
| 用户补充：SSH 作为检查项、失败终止 | FR-02 | v1 |
| 用户补充：`--yes`、保守默认、可改 | FR-12、FR-06 | v1 |
| 用户补充：TUI 库允许、界面英文 | FR-07、NFR-08 | v1 |
| 用户补充：`--web` + 基础鉴权 | FR-09、FR-08 | v1 |
| 用户补充：报告/退出码 | FR-10 | v1 |
| 用户补充：GitHub 托管 runner、仓库名、apt/dnf 回退、EPEL、发行版、OrbStack 验收 | FR-11、FR-15、NFR-03 | v1 |
| 用户补充：初始 CLI 子命令集合 | FR-01、D-24 | v1 |
| 用户补充：场景由独立 GitHub 仓库维护 | FR-14、FR-15、D-22、P-17 | v1 |
| 用户补充：`deps check|install --scenario <名称>`，由场景中的插件名得到插件列表与插件依赖 | FR-11、D-23 | v1 |
| 用户确认：内存 80% = 整机 MemTotal 的 80%（v0.1.2 由 90% 下调） | FR-05、D-25 | v1 |
| 用户确认：sudo 交互密码（需要） | FR-02、FR-12、D-26 | v1 |
| 用户确认：Web 默认、依赖默认行为、24h 缩短验证、文档中文、架构方案 | FR-08、FR-09、FR-11、FR-14、NFR-08、D-27~D-31 | v1 |
| 用户确认：场景公开仓库 + 内置 pull/show/list --remote | FR-14、FR-15、D-33 | v1 |
| 用户确认：去掉 `-N`，只用 `--config nodes.yaml`；默认仅控制节点 | FR-01、FR-11、D-32 | v1 |
| 用户确认：时长统一 `--duration`；deps 无 `--profile`；`deps install --yes`；保留 `--install-deps` | FR-01、FR-06、FR-11、D-34、D-35 | v1 |
| 用户补充：清理命令（清理该工具生成的任何文件且不破坏系统环境） | FR-16、FR-12、D-38~D-46 | v1.1（v0.2.0） |
| 用户确认：`snc clean` 边界（仅本地默认、工具仅新装、修改保留、`--yes` 确认、台账位置、退出码） | FR-16、D-38~D-46 | v1.1（v0.2.0） |
| 用户补充：plugins 目录拆分到独立 GitHub 仓库；编译后的插件二进制放到该仓库 Release | FR-03、FR-17、D-47、D-51 | v1.2（v0.3.0） |
| 用户补充：`snc plugins` 支持添加定制/私有仓库、`update` 更新指定仓库、`list` 输出插件来源仓库、删除仓库不级联删除已下载插件（由 `clean` 统一清理） | FR-17、D-49、D-50 | v1.2（v0.3.0） |
| 用户补充：connectivity、CPU、memory 插件可不动（迁移到独立仓库，逻辑不变） | FR-04、FR-05、FR-17、D-47 | v1.2（v0.3.0） |
| 用户确认：插件协议 v1（预编译二进制）、默认官方插件仓库、节点本地分发执行、`add/update --yes`、仓库登记与缓存路径、错误处理与退出码、默认 `clean` 含插件 | FR-17、FR-16、FR-12、D-47~D-58 | v1.2（v0.3.0） |
| 用户补充：`tools-stress-ng-0.18.07` Release 与 `manifest.json` 迁入插件仓库，随插件仓库引入，`snc deps` 适配 | FR-11、FR-18、FR-17、D-59~D-65 | v1.3（v0.4.0） |
| 用户补充：每两个节点之间的以太网 iperf2 全网打流；所有节点运行服务端；按 nodes.yaml 顺序串行；正向 + `-R`；ethtool 协商速率基线；SUM 速率 ≥ 90%；默认 `eth0` 可配置；Demo 已批准 | FR-19、FR-13、FR-14、D-67~D-70 | v1.4（v0.5.0） |
| 用户调整：将 `nodes.yaml` 的 `nics` 移到 `iperf2` 参数 `options.nics.<node>.<nic>`（节点→NIC→地址），拒绝 `nodes.yaml` 的 `nics`，废弃 `nic` 与列表 `nics`；Web/TUI 页面不调整但隐藏节点 NIC 行；`--check-param` 支持 JSON 值；主程序 v0.7.0 + 插件 `plugins-v0.1.10`（iperf2 2.0.0）+ 场景 example 1.0.3 | FR-19、D-71~D-73 | v1.5（v0.7.0） |


### 10.12 第十二轮（v0.7.0 iperf2 网卡参数迁移）

- 用户需求：把 `nodes.yaml` 中的 `nics` 移到 `iperf2` 插件参数 `options.nics.<node>.<nic>`；废弃旧 `options.nic`；现有 Web/TUI 页面保持不变，并提供 demo 截图与 Markdown 结果样例；确认后再实现。
- D-71：`options.nics` 为嵌套映射 `节点 -> NIC -> 地址`（`IP` 或 `IP/CIDR`；纯 IP 默认 IPv4 `/24`、IPv6 `/64`）；`nodes.yaml` 中每个节点都必须出现；`same-device` 要求每个节点都有每个已配置 NIC 名且同网段；`cross-device` 使用各节点已配置的 NIC。`nodes.yaml` 中的 `nics` 被拒绝并提示迁移；旧 `options.nic` 与列表/字符串形式 `options.nics` 均被拒绝（破坏性变更；iperf2 插件 2.0.0）。
- D-72：`--check-param` 中以 `{` 或 `[` 开头的值按 JSON 对象/数组解析并传给插件参数（支持从命令行传嵌套 `iperf2.nics` 映射）；JSON 非法退出 2。
- D-73：Web/TUI 页面不调整；节点 NIC 行为空时隐藏，Markdown 节点 NIC 字段显示 `-`；每对 NIC 明细保留。`nodes[].nics` 为向后兼容保留在 JSON schema 中但始终为空。发布：主程序 `v0.7.0`、插件仓库 `plugins-v0.1.10`（iperf2 2.0.0）、场景仓库 `v1.2.0`（example 1.0.3，minSncVersion v0.7.0）。
