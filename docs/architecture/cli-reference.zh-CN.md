[English](cli-reference.md) | 简体中文

# snc 命令行参数说明（CLI Reference）

> 状态：**v1.4 冻结 + v1.5/v1.6 扩展**（2026-12-31；v1.4 冻结于 2026-12-26：v1.0 + `snc clean` + 外部插件仓库管理 + 外部工具清单迁入插件仓库 + 以太网 iperf2 全互连检查；v1.5 增加 §19 插件上报 findings；v1.6 增加 §20 Markdown 默认报告、`--report-format`、`iperf2.pairMode`/网卡格式/`baselineMbps` 与 stderr 失败行；v1.7 增加 §21 跨节点一致性规则；CLI 参数变化为 `--report-format`）｜适用二进制：`snc`（Server Node Checker）
> 关联：[需求分析](../product/requirements-analysis.zh-CN.md) v0.9 · [架构设计](architecture.zh-CN.md) v1.0 · [前端 Demo](../../design/demo/index.html)（iperf2 Demo：`design/demo/iperf2/`）
> `x-status: frozen`。v1.0 契约已于 2026-12-25 冻结（§14）；v1.1 增量新增 `snc clean`（§15）；v1.2 增量新增外部插件仓库命令与 `plugins list` 来源字段（§16）；v1.3 增量将外部工具清单迁入插件仓库并扩展依赖探测字段（§17）；v1.4 增量新增以太网 iperf2 全互连检查、节点 NIC 地址映射与成对插件协议操作（§18）；v1.5 增量仅增加插件上报 findings 的协议扩展（§19）；v1.6 新增 Markdown 默认报告、`--report-format`、iperf2 NIC/配对选项与终端失败行（§20）。标 **♦** 的为初始子命令之外的**建议新增项**（用户未否决，按保留处理）。

## 0. 设计约定

- 命令形态：`snc [全局参数] <子命令> [子命令参数]`。
- 参数风格：GNU 长参数 `--flag value` 或 `--flag=value`；短参数 `-s`、`-v`、`-q`、`-h`；除 `snc version` 外不带位置参数。
- 优先级：**命令行参数 > 环境变量 > 配置文件（`--config`）> 场景 / 插件默认值**。
- 时长格式：整数 + 单位（`s` / `m` / `h` / `d`），可拼接，如 `30m`、`1h`、`1h30m`、`24h`、`2d`；允许范围 `1m` ~ `168h`。
- 界面/输出/报错统一英文；本文档中文。
- 未知参数、未知子命令、非法取值：打印错误 + 用法提示，退出码 `2`。
- 任何层级支持 `--help`（如 `snc check --help`、`snc deps install --help`）；`snc --help` 列出全部子命令。
- `-v` 与 `-q` 互斥，同时给出报错退出 `2`。

## 1. 命令总览

```
snc
├── check                     执行一次场景检查（压测 / 巡检）
├── deps
│   ├── check                 按场景的插件列表检查各节点依赖（只读）
│   └── install               按场景的插件列表安装 / 补齐各节点依赖
├── plugins                   插件仓库与插件管理（v1.2）
│   ├── list                  列出已下载插件及其来源仓库（名称、版本、来源、仓库地址、描述、依赖）
│   ├── add          ♦        添加插件仓库并下载插件二进制（--name/--branch/--dry-run/--yes/--json）
│   ├── update       ♦        刷新指定或全部插件仓库的 catalog 与二进制（--dry-run/--yes/--json）
│   └── remove       ♦        删除插件仓库登记（不删除已下载插件文件；由 snc clean 清理）
├── scenarios                 场景（维护在独立 GitHub 仓库）
│   ├── list                  列出可用场景（本地场景目录）
│   ├── pull     ♦            拉取 / 更新场景到本地场景目录
│   └── show     ♦            查看某个场景的详细内容
├── clean             ♦       清理 snc 生成的产物（台账校验；--dry-run / --yes；--remote / --tools）
├── version                   版本信息
└── completion   ♦           生成 shell 补全脚本（低优先级）
```

> 你给出的初始子命令：`snc check`、`snc deps check|install`、`snc plugins list`、`snc scenarios list`、`snc version` —— 已全部保留，签名为其超集。

## 2. 全局参数（所有子命令可用）

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `-h, --help` | — | 显示帮助 |
| `-v, --verbose` | 关 | 详细日志（debug 级）；与 `-q` 互斥 |
| `-q, --quiet` | 关 | 只输出错误与最终摘要 |
| `--no-color` | 自动 | 关闭彩色输出；也可用 `NO_COLOR` 环境变量；stdout 非 TTY 时自动关闭 |
| `--log-file <path>` | 无 | 写结构化运行日志到文件（不包含密码、密钥、token） |
| `--version` | — | 顶层等价于 `snc version` |

## 3. `snc check`

```
snc check --scenario <name> [--config nodes.yaml] [--criteria custom.yaml] [flags]
```

执行一次场景检查。按场景定义的检查项顺序串行执行（示例：`connectivity` 预检 → `cpu` → `memory`，启用时还有 `iperf2`）；同一检查项内 CPU/内存节点并发（可用 `--node-concurrency` 限制），而成对检查（`iperf2`）按 §18 所述串行运行节点对客户端测试。

### 3.1 输入与选择

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `-s, --scenario <name\|file>` | **必填** | 场景名，或场景 YAML 文件路径（含 `/` 或以 `.yaml` / `.yml` 结尾时按文件路径处理）。场景名按 §8 顺序解析 |
| `--scenario-dir <dir>` | 见 §8 | 场景搜索目录（优先级最高） |
| `--profile <fast\|durable>` | 场景 `defaultProfile`（`fast`） | 档位；fast 默认 1h、durable 默认 24h（时长可在场景中配置并覆盖）。未知档位报错并列出可用档位 |
| `--duration <dur>` | 档位默认值 | 覆盖**所有启用检查项**的时长（如 `30m`、`2h`），范围 `1m` ~ `168h`。**时长统一只用本参数**：不提供 `--cpu-duration`/`--memory-duration` 等按项参数，也不支持按项覆盖时长。对 `iperf2`，这是**每个方向**的时长（`iperf -t`） |
| `--check-param <check>.<key>=<value>` | 无 | 可重复。仅用于**非时长**参数，如 `--check-param memory.target_percent=85`、`--check-param memory.workers=8`（`<check>.duration` 被拒绝并提示改用 `--duration`）。v1.4 起，`<check>.enabled=true|false` 可在过滤前开关场景检查项（如 `--check-param iperf2.enabled=true` 启用默认禁用的 iperf2；布尔值非法或检查项未知则报错退出 2）。v0.7.0 起，以 `{` 或 `[` 开头的值按 JSON（对象或数组）解析并作为结构化数据传给插件参数；JSON 非法则退出 2 |
| `--config <nodes.yaml>` | 无 | 节点清单与 SSH 默认配置（格式见 §9）；**节点清单只能通过本参数提供**（已去掉 `-N`） |
| `--criteria <file>` | 无 | 用户评判规则 YAML（最高优先级，覆盖场景规则）；可重复，后者覆盖前者 |
| `--skip-check <name>` ♦ | 无 | 跳过指定检查（按场景中的检查 `name`），可重复 |
| `--only-check <name>` ♦ | 无 | 只执行指定检查（与 `--skip-check` 互斥；未知检查名报错） |

> 未给 `--config` 时：节点集合 = 控制节点自身（本地执行，单节点检查）【已确认】。

### 3.2 节点与 SSH

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `--ssh-user <user>` | 配置文件 `ssh.user`，否则当前用户 | 远程登录用户；节点条目里的 `user@host` 优先 |
| `--ssh-port <port>` | 配置 `ssh.port`，否则 `22` | SSH 端口（1–65535） |
| `--ssh-key <path>` | 配置 `ssh.key`，否则 `~/.ssh/id_ed25519` → `~/.ssh/id_rsa` | 私钥路径；均不存在时尝试 ssh-agent（`SSH_AUTH_SOCK`） |
| `--ssh-timeout <dur>` | `10s` | 连接 / 握手超时 |
| `--ssh-host-key-policy <accept-new\|strict>` | `accept-new` | `accept-new`：未知主机密钥接受并记录（TOFU），密钥变更拒绝；`strict`：必须在 `known_hosts` 中 |

### 3.3 执行与安全

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `--yes` | 关 | **压测类检查必须显式给出**；缺失时在建立任何 SSH 连接前拒绝，退出码 `2`。`--dry-run` 不需要 |
| `--dry-run` | 关 | 校验配置并打印执行计划（节点、检查顺序、时长、命令、依赖状态、规则来源），不连接节点、不写报告、不压测；退出 `0`（配置非法则 `2`） |
| `--install-deps` | 关 | 检查前对目标节点自动安装缺失 / 版本不满足的插件依赖（必须同时给 `--yes`，否则拒绝退出 `2`）；等价于先执行一次 `snc deps install --scenario <name>` |
| `--fail-fast` ♦ | 关 | 首个 FAIL / ERROR 后不再启动后续检查；默认全部跑完，一次看全 |
| `--node-concurrency <n>` ♦ | `0`（全部） | 单个检查内并发操作的节点数上限，`0` 表示不限制 |

### 3.4 报告、终端与 Web

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `--output <path>` | `./snc-<scenario>-<YYYYMMDD-HHMMSS>.md`（`--report-format json` 时为 `.json`） | 报告路径；`<path>` 为目录或以 `/` 结尾时写入该目录下的默认文件名（扩展名随 `--report-format`）；`-` 表示输出到 stdout（自动关闭 TUI） |
| `--report-format <markdown\|json>` | `markdown` | 报告格式；非法值报错（退出 `2`）。v1.6 起默认 Markdown；JSON 保持 schema 兼容 |
| `--no-report` ♦ | 关 | 不写报告文件（仅终端摘要） |
| `--no-tui` ♦ | 非 TTY 自动关闭 | 关闭 TUI，逐行输出 |
| `--web` | 关 | 开启 Web 控制台 + `/api/v1/*` HTTP API（含 Basic Auth） |
| `--web-addr <host:port>` | `127.0.0.1:8787` | 监听地址；`0.0.0.0:8787` 需显式指定（暴露风险自负） |
| `--web-user <name>` | `admin` | Basic Auth 用户名 |
| `--web-password <pw>` | 环境变量 `SNC_WEB_PASSWORD`；否则随机 16 位并打印一次 | 不写入报告 / 日志 / 文件 |

### 3.5 运行行为

1. 解析参数 → 按 §8 加载并校验场景（含 `minSncVersion`）、节点配置、criteria 合并。
2. 非 `--dry-run` 且缺少 `--yes`：立即拒绝（退出 `2`），不发起任何 SSH、不改动任何节点。
3. 预检 `connectivity`（SSH 免密、sudo/root、分发 `snc` 与 sha256 校验）：任一节点不满足 → 该检查 FAIL，**立即终止整次运行，退出 `2`**，不启动任何压测。
   - **sudo 交互密码（已确认，D-26）**：普通用户先试 `sudo -n true`；失败且 stdin 是终端时，在这一步提示输入 sudo 密码（关闭回显；可输入一次并选择对全部节点复用同一密码），经 SSH stdin 传给 `sudo -S -p '' -v` 验证并缓存，后续特权命令仍用 `sudo -n`。
   - 密码只保存在进程内存：不提供把密码放进命令行参数的选项，密码不出现在 argv、环境变量、日志、报告、shell 历史中。
   - 终端不可交互（stdin 非 TTY / CI / 管道）时**不提示**，直接 FAIL（退出 `2`）并提示配置 NOPASSWD；`--no-tui` 只影响界面渲染，不改变是否可提示（取决于 stdin 是否为 TTY）。
4. 各检查执行前按插件依赖探测节点；缺失且未给 `--install-deps --yes` → 退出 `2`，提示 `snc deps install --scenario <name> ...`。
5. 检查项之间串行；FAIL 不自动中断后续检查（除非 `--fail-fast`）；节点在检查中途失联 → 该节点该检查记为 ERROR。
5a. 成对检查（`iperf2`，v1.4）：runner 集中地在所有节点并行启动 `iperf -i1 -s` 服务端，按 `nodes.yaml` 顺序串行运行配对客户端（默认 `pairMode: same-device`：每个 NIC、`i < j`、先正向再反向 `-R`；`pairMode: cross-device`：只测网卡名不同且网段不同的配对，先正向再反向 `-R`），探测发起端 `ethtool <nic>` 协商速率（或用 `baselineMbps` 覆盖），记录全部配对结果，结束时停止全部服务端。缺少显式可达控制节点 / NIC 地址 / 节点少于 2 个 / 端口占用 / 无有效配对 → 打流前即 ERROR 且退出 `2`；低于阈值的配对继续执行其余测试并使检查项 FAIL（退出 `1`）；`ethtool` 速率非法为 SKIP；检查超时 = `全部有向测试总时长 + 启动/清理缓冲（每 NIC 约 3 分钟）`。
6. 结束或 Ctrl-C：清理远端临时目录与残留 stress-ng/iperf 进程；Ctrl-C 视为执行异常，退出 `2`。
7. Web 开启后：检查结束后保留服务，直到 Ctrl-C。
8. 终端结束时打印摘要（每检查 PASS/FAIL/ERROR、每节点关键指标、报告路径）。任一检查项到达 FAIL 或 ERROR 时，还会立即向 **stderr** 写出 `[FAIL]`/`[ERROR]` 行（检查名、节点、失败原因）；TUI 退出后补打一次；`--quiet` 不会抑制失败行。

### 3.6 退出码（`check`）

| 码 | 含义 |
| --- | --- |
| `0` | 所有启用检查项 PASS（WARN 不影响 0） |
| `1` | 至少一个检查项 FAIL（无 ERROR） |
| `2` | 执行异常：参数/配置/场景错误、未知插件、SSH 连通/权限失败、依赖缺失、节点失联（ERROR）、被中断等；同时存在 FAIL 与 ERROR 时为 `2` |

### 3.7 示例

```bash
# 单节点本地快速检查：fast 档默认 1h，这里覆盖为 30m
snc check --scenario example --duration 30m --yes

# 3 节点 + 自定义节点配置 + 自定义评判 + Web 控制台
snc check --scenario example --config nodes.yaml --criteria custom.yaml \
  --profile fast --web --yes --output ./reports/

# 使用 --config 清单、durable 档但只跑 2h，关闭 TUI 便于 CI，报告输出到 stdout
snc check --scenario example --config nodes.yaml --profile durable --duration 2h \
  --yes --no-tui --output -

# 只预览执行计划（不发 SSH、不压测）
snc check --scenario example --config nodes.yaml --dry-run

# 直接使用场景文件路径
snc check --scenario ./server-node-scenarios/scenarios/example/scenario.yaml --config nodes.yaml --yes

# 启用 iperf2 全互连检查（需显式控制节点 + options.nics.<node>.<nic>；每方向时长来自 --duration）
snc check --scenario example --config nodes.yaml --only-check iperf2 \
  --check-param iperf2.enabled=true --duration 1m --yes
```

## 4. `snc deps check` / `snc deps install`

```
snc deps check   --scenario <name> [--config nodes.yaml] [flags]
snc deps install --scenario <name> [--config nodes.yaml] [--yes] [flags]
```

### 4.1 插件与依赖的解析链路（本次新增的核心逻辑）

```
--scenario <name>
  → 加载场景 YAML
  → 取 checks[] 中 enabled: true 的检查项
  → 读取每项的 plugin 字段，得到插件名列表（去重）
  → 在已登记插件仓库（默认官方仓库 official；可用 plugins add 增加）的已下载 catalog 中按名查插件
    （未知插件 → 错误退出 2，并提示 `snc plugins update --yes` 与 `snc plugins list`）
  → 合并这些插件声明的依赖（工具名、最低版本、支持平台；同名工具取最高最低版本）
  → 从声明该依赖的插件所属仓库的 manifest.json 解析工具规格（repo/releaseTag/assets/sha256/apt/dnf 与 paths/versionArgs/versionPattern；多仓库定义冲突 → 退出 2；无条目回退 PATH 与 apt/dnf）
  → 在目标节点探测：按 paths 候选与 PATH 查可执行文件、实际版本 / 平台是否支持
```

- 依赖由**插件**声明（插件 catalog 元数据），场景只按**插件名**引用插件，不在场景中重复写依赖。
- 插件是独立仓库发布、由 `snc plugins add/update` 下载的静态二进制（协议 v1）；首次使用前需 `snc plugins update --yes`（或 `plugins add <repo> --yes`）拉取官方/定制仓库插件。
- 外部工具清单 `manifest.json` 位于插件仓库根目录，随 `plugins add/update` 一并拉取并缓存到 `$XDG_DATA_HOME/snc/plugins/<repo>/manifest.json`（缺失允许，视为空清单；存在但非法则 `add/update` 失败回滚）；主仓库不再内嵌 `tools/manifest.json`（v1.3 起）。
- 探测状态（v1.3）：`ok` / `missing` / `old` / `unknown` / `unsupported_platform` / `error`；可执行文件存在但版本无法解析且声明了 `minVersion` 时为 `unknown`（`deps check` 计入 errors 并退出 2，`deps install` 拒绝覆盖安装并报错）。
- 依赖与 `--profile` 无关（档位只改时长 / 阈值），因此 `deps` 命令**没有** `--profile`。
- 框架预检 `connectivity` 无外部工具依赖，在 `deps` 中不产生探测项。
- 场景中引用了未安装/不存在的插件：退出 `2`，列出未知插件名并提示 `snc plugins update --yes` 与 `snc plugins list`；多仓库提供同名插件也会报错退出 `2`。

### 4.2 两个命令共用的参数

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `-s, --scenario <name\|file>` | **必填** | 场景名或场景文件路径（解析规则同 `snc check`） |
| `--scenario-dir <dir>` | 见 §8 | 场景搜索目录 |
| `--config <nodes.yaml>` | 无 | 节点清单与 SSH 配置（格式见 §9）；节点清单只能通过本参数提供 |
| `--ssh-user / --ssh-port / --ssh-key / --ssh-timeout / --ssh-host-key-policy` | 同 `snc check` | SSH 参数 |
| `--json` | 关 | 输出机器可读 JSON（两个命令均支持） |
| 全局参数 | — | `-v` / `-q` / `--no-color` / `--log-file` |

目标节点集合与 `snc check` 一致：控制节点自动加入并去重；未给 `--config` 时仅控制节点（本地）。

### 4.3 `snc deps install` 专属参数

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `--yes` | 关 | **必填**（会修改节点系统）；缺失时拒绝执行，退出 `2` |
| `--dry-run` | 关 | 只打印各节点将执行的动作与命令，不安装 |
| `--force` | 关 | 已满足最低版本也重新安装 / 升级 |
| `--install-dir <dir>` | `/usr/local/bin` | 工具二进制安装目录 |
| `--deps-source <auto\|github\|apt\|dnf>` ♦ | `auto` | `auto` 顺序：GitHub Release 静态资产 → apt → dnf（RHEL 系必要时 `epel-release`）；代理变量透传（`sudo env HTTP_PROXY=...`） |

### 4.4 行为与输出

- `deps check`：只读探测；输出每节点 / 每工具的 `TOOL · REQUIRED · FOUND · STATUS`（`OK` / `MISSING` / `OLD` / `UNKNOWN` / `UNSUPPORTED_PLATFORM` / `ERROR`），JSON 的每个工具可带 `path`（命中路径）。
- `deps install`：先打印计划 → `--yes` 确认 → 对缺失 / 过旧项按策略安装 → 复检并输出结果；即使部分失败也继续完成其余项后汇总。
- `--json` 输出（schemaVersion 1）示例：

```json
{
  "schemaVersion": "1",
  "scenario": "example",
  "plugins": ["cpu", "memory"],
  "dependencies": [{ "name": "stress-ng", "minVersion": "0.18.0" }],
  "nodes": [
    {
      "name": "snc-01", "address": "10.24.8.11", "reachable": true,
      "tools": [{ "name": "stress-ng", "required": "0.18.0", "found": "0.18.02", "status": "ok", "path": "/usr/local/bin/stress-ng" }]
    }
  ],
  "summary": { "ok": 3, "missing": 0, "outdated": 0, "errors": 0 }
}
```

### 4.5 退出码（`deps`）

| 命令 | `0` | `1` | `2` |
| --- | --- | --- | --- |
| `deps check` | 全部依赖满足 | 存在 MISSING / OLD / 平台不支持 | 场景 / 插件未知、工具规格冲突、参数错误、SSH 失败、探测异常（含 UNKNOWN） |
| `deps install` | 安装后全部满足 | 至少一个节点 / 工具安装失败或仍不满足 | 缺少 `--yes`、场景 / 插件未知、工具规格冲突、参数 / 配置错误、SSH 失败 |

### 4.6 示例

```bash
# 查看 example 场景（由插件名推导）所需依赖在 3 个节点上的状态
snc deps check --scenario example --config nodes.yaml
snc deps check --scenario example --config nodes.yaml --json

# 安装依赖：先 dry-run 看命令，再执行
snc deps install --scenario example --config nodes.yaml --dry-run
snc deps install --scenario example --config nodes.yaml --yes
```

## 5. `snc plugins`（v1.2：仓库管理与插件列表）

插件实现（connectivity、stress-ng-cpu、stress-ng-mem、example）自 v0.3.0 起维护在独立仓库
`github.com/taylor840326/server-node-checker-plugins`，编译后的插件二进制在其 Release
（tag `plugins-v*`）发布；`snc` 通过插件仓库管理这些二进制。详见 §16。

### 5.1 `snc plugins list`

```
snc plugins list [--deps] [--json]
```

列出本机已下载/可用的插件，并显示其来源仓库。

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `--deps` | 关 | 同时输出每个插件声明的依赖（工具名、最低版本、平台） |
| `--json` | 关 | 机器可读输出 |

表格列（默认）：`NAME · VERSION · SOURCE · REPO · DESCRIPTION`；`--deps` 追加 `DEPENDENCIES` 列。`SOURCE` 为注册的插件仓库名（如 `official`），`REPO` 为仓库地址。无插件时提示先执行 `snc plugins add` / `snc plugins update --yes`。

```json
{
  "schemaVersion": "1",
  "plugins": [
    {
      "name": "stress-ng-cpu", "version": "2.0.0",
      "source": "official",
      "repo": "taylor840326/server-node-checker-plugins",
      "repoUrl": "taylor840326/server-node-checker-plugins",
      "description": "CPU saturation stress check",
      "checks": ["cpu"],
      "dependencies": [
        { "name": "stress-ng", "minVersion": "0.18.0",
          "platforms": ["linux/amd64", "linux/arm64"],
          "apt": "stress-ng", "dnf": "stress-ng" }
      ]
    }
  ]
}
```

### 5.2 `snc plugins add`

```
snc plugins add <owner/repo | URL | local-dir> [--name <n>] [--branch <b>] [--dry-run] [--yes] [--json]
```

登记一个插件仓库（默认官方仓库 `official` 已预置，也可添加私有/定制仓库），拉取其 `catalog.yaml` 与可选 `manifest.json` 并下载各平台插件二进制（下载前校验 sha256）。实际下载必须 `--yes`。

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `<owner/repo \| URL \| local-dir>` | **必填** | GitHub 仓库（`owner/repo`、https/ssh URL）或本地目录/`file://`（离线测试） |
| `--name <n>` | 由地址推导 | 仓库登记名（`[A-Za-z0-9][A-Za-z0-9._-]*`，最长 64） |
| `--branch <b>` | `main` | 仓库分支 |
| `--dry-run` | 关 | 只拉取/校验 catalog 并输出计划，不写注册表/catalog/二进制 |
| `--yes` | 关 | 确认下载插件二进制；缺 `--yes` 且非 `--dry-run`：打印计划后以退出码 `2` 拒绝 |
| `--json` | 关 | 机器可读输出 |

### 5.3 `snc plugins update`

```
snc plugins update [name...] [--dry-run] [--yes] [--json]
```

刷新已登记仓库的 catalog / manifest 并下载缺失/更新版本的插件二进制；不指定名称时更新全部已登记仓库。实际下载必须 `--yes`（缺省打印计划退出 `2`）；`--dry-run` 仅拉取/校验 catalog/manifest 并显示计划。

### 5.4 `snc plugins remove`

```
snc plugins remove <name> [--json]
```

只删除注册表登记与 catalog 缓存，**不删除**已下载的插件二进制（由 `snc clean`（默认含插件）或 `snc clean --plugins` 清理）；仓库非注册名返回退出码 `1`。输出 `removed plugin repository <name> ...`；`--json` 输出 `{"schemaVersion":"1","removed":"<name>"}`。

### 5.5 输出与退出码

- 文本输出（add/update）：`repo <name>  <repo>  plugins=N downloaded=N updated=N skipped=N`，随后每个插件一行 `  plugin <name>`；无仓库时输出 `no plugin repositories registered`。
- `--json`（add/update）：`{"schemaVersion":"1","results":[{"name","repo","plugins":[],"downloaded","updated","skipped","dryRun"?}]}`。
- 退出码：`0` 成功；`1` 仓库不存在/重复登记/未知仓库；`2` 用法错误（含缺 `--yes`）、下载/校验失败、catalog 非法或协议/版本不兼容。`plugins list` 失败返回 `2`。

## 6. `snc scenarios list`

```
snc scenarios list [--scenario-dir <dir>] [--json] [--remote] [--repo <url>]
```

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `--scenario-dir <dir>` | 见 §8 | 场景搜索目录 |
| `--json` | 关 | 机器可读输出 |
| `--remote` | 关 | 查询远端场景仓库的 `catalog.yaml`（需网络；可用 `--repo` 或 `SNC_SCENARIO_REPO` 指定仓库地址）【已确认内置】 |
| `--repo <url>` | `SNC_SCENARIO_REPO` 或默认仓库 | 场景仓库地址 |

输出本地场景（按 §8 解析顺序扫描）：`NAME · VERSION · SOURCE · DESCRIPTION`；同名场景按搜索优先级取先者，被遮蔽项标注 shadowed。`--remote` 时输出远端 catalog 条目（NAME · VERSION · DESCRIPTION · MIN_SNC · PATH）。

```json
{
  "schemaVersion": "1",
  "scenarios": [
    { "name": "example", "version": "1.0.0", "source": "local",
      "path": "~/.config/snc/scenarios/example/scenario.yaml",
      "description": "Example storage node pre-deployment hardware check" }
  ]
}
```

### 6.1 `snc scenarios pull` / `snc scenarios show`（已确认内置）

由于场景维护在**独立 GitHub 仓库**，`snc` 内置拉取与查看能力（也可直接 `git clone` 场景仓库后用 `--scenario-dir` 指向其 `scenarios/` 目录）：

```
snc scenarios pull [<name>...] [--repo <url>] [--scenario-dir <dir>] [--force]
snc scenarios show <name> [--scenario-dir <dir>] [--json]
```

- `pull`：从场景仓库下载 `catalog.yaml` 与所选场景目录（缺省 = 全部），写入本地场景目录（`--scenario-dir` 或默认 `~/.config/snc/scenarios`，原子替换；`--force` 覆盖本地修改）；`--json` 可选。
- `show`：显示场景元数据、档位、启用的检查项 / 插件、默认时长、默认 criteria 位置；`--json` 输出场景原文结构化结果。
- 退出码：`0` 成功；`1` 场景未找到 / 不满足 `minSncVersion`；`2` 网络 / 参数 / IO 错误。

## 7. `snc version`

```
snc version [--json] [--check] [--upgrade]
```

```text
snc v0.1.0 (commit 1a2b3c4, built 2026-12-25T17:00:00Z, go1.27.1 linux/amd64)
```

```json
{ "version": "v0.1.0", "commit": "1a2b3c4", "buildDate": "2026-12-25T17:00:00Z", "goVersion": "go1.27.1", "platform": "linux/amd64" }
```

- 不带参数：输出构建信息（版本、提交、构建时间、Go 版本、平台）。
- `--json`：机器可读输出；与 `--check`/`--upgrade` 一起使用时，在构建信息之外附带下列字段。
- `--check`：立即查询 GitHub Releases API（`taylor840326/server-node-checker`），绕过缓存。人类可读输出打印当前版本、`latest release: <tag>`，以及 `snc is up to date` 或 `update available: <latest> (current <current>)` 并附 `upgrade: run 'snc version --upgrade'` 与 Release 页面地址。JSON 额外包含 `latestVersion`、`updateAvailable`、`releaseUrl`、`checkedAt`、`source`。
- `--upgrade`：立即检查；若有更新版本，则下载该 tag 的 `snc-linux-<amd64|arm64>` 与 `SHA256SUMS`，校验资产的 SHA-256 与 ELF 头，然后原子替换当前可执行文件（同目录临时文件、fsync、保留权限、rename；不保留备份）。成功时输出 `upgraded: <current> -> <latest> (<installPath>)` 并提示重新执行 `snc version` 确认；已是最新版本时输出 `already up to date (<latest>)`。JSON 额外包含 `latestVersion`、`updateAvailable`、`releaseUrl`、`checkedAt`、`source`、`upgraded`（仅当确实替换时为 true）与 `installPath`。仅支持 Linux amd64/arm64；其他平台/架构会报错并提示手动下载。二进制所在目录不可写时，错误信息会建议执行 `sudo snc version --upgrade`。
- `--check` 与 `--upgrade` 互斥（退出码 `2`）。
- 自动更新提示：交互式命令结束时若 stderr 是终端，`snc` 以 1.5 秒网络超时与 24 小时缓存执行检查，发现新版本时向 stderr 打印一行提示：`snc: new version <latest> is available (current <current>); upgrade with 'snc version --upgrade' or see <releaseUrl>`。使用 `--quiet`、help/completion、首个参数为选项的命令，以及显式执行 `snc version --check`/`--upgrade` 时会跳过；设置 `SNC_NO_UPDATE_CHECK` 为 `1`/`true`/`yes`/`on` 时禁用。检查失败完全静默，不影响退出码，失败结果也缓存 24 小时，避免离线主机每条命令都等待超时。缓存文件为 `$XDG_CACHE_HOME/snc/update-check.json`（未设置时使用系统用户缓存目录，Linux 通常为 `~/.cache/snc/update-check.json`）。

`--check`/`--upgrade` 的 JSON 字段：

| 字段 | 说明 |
| --- | --- |
| `version`、`commit`、`buildDate`、`goVersion`、`platform` | 当前构建信息 |
| `latestVersion` | GitHub 最新 Release tag |
| `updateAvailable` | 最新 Release 比当前版本新时为 `true` |
| `releaseUrl` | Release 页面地址 |
| `checkedAt` | 成功检查的 RFC 3339 时间戳（UTC） |
| `source` | `network`（实时查询）或 `cache`（缓存结果） |
| `upgraded`、`installPath` | 仅 `--upgrade`：是否已替换可执行文件及其解析后的路径 |

退出码：`0` 成功（含“已是最新”或升级成功）；`1` `--check` 失败（网络/HTTP/版本号非法）或 `--upgrade` 失败（下载/校验和/ELF 检查/平台不支持/写权限）；`2` 参数冲突或内部错误。

## 8. 场景仓库与场景解析

### 8.1 独立场景仓库 `server-node-scenarios`（已确认，公开）

- 场景（scenario 定义 + 默认 criteria + 文档）维护在**独立的 GitHub 仓库** `server-node-scenarios`（**公开**仓库），不随 `server-node-checker` 源码发布；`snc` 二进制不再内嵌场景。
- 默认仓库地址：`https://github.com/taylor840326/server-node-scenarios`（可用 `SNC_SCENARIO_REPO` 或 `--repo` 覆盖）。
- 仓库结构：

```text
server-node-scenarios/
├── catalog.yaml                     # 场景索引
├── scenarios/
│   └── example/
│       ├── scenario.yaml            # 场景定义：档位、检查项、插件名、参数
│       ├── criteria-default.yaml    # 该场景的默认评判规则
│       ├── README.md
│       └── README.zh-CN.md
├── README.md
└── README.zh-CN.md
```

`catalog.yaml`：

```yaml
apiVersion: snc/v1
kind: Catalog
scenarios:
  - name: example
    version: 1.0.2
    description: Example storage node pre-deployment hardware validation
    minSncVersion: v0.5.0
    path: scenarios/example/scenario.yaml
```

`scenarios/example/scenario.yaml`：

```yaml
apiVersion: snc/v1
kind: Scenario
metadata:
  name: example
  version: 1.0.2
  description: Example storage node pre-deployment hardware check
  minSncVersion: v0.5.0
spec:
  defaultProfile: fast
  profiles:
    fast:    { defaultDuration: 1h }
    durable: { defaultDuration: 24h }
  checks:
    - name: connectivity
      plugin: connectivity            # 框架预检，无外部依赖
      enabled: true
    - name: cpu
      plugin: stress-ng-cpu           # 插件 stress-ng-cpu 声明依赖 stress-ng
      enabled: true
      profiles:
        fast:    { duration: 1h }
        durable: { duration: 24h }
      options:
        method: all
        workers: 0
    - name: memory
      plugin: stress-ng-mem           # 插件 stress-ng-mem 声明依赖 stress-ng
      enabled: true
      profiles:
        fast:    { duration: 1h }
        durable: { duration: 24h }
      options:
        targetPercent: 80
        workers: 16
    # ---- 后续版本预留（v1 disabled）----
    - name: system-disk
      plugin: sysdisk
      enabled: false
    - name: data-disk
      plugin: datadisk
      enabled: false
    # iperf2 默认禁用；用 --check-param iperf2.enabled=true 启用。
    - name: iperf2
      plugin: iperf2
      enabled: false
      profiles:
        fast:    { duration: 1m }
        durable: { duration: 5m }
      options:
        nics:                     # 节点 -> NIC -> 地址（必填）
          node-a: { eth0: 10.0.0.11, eth1: 10.1.0.11 }
          node-b: { eth0: 10.0.0.12, eth1: 10.1.0.12 }
        port: 5001
        streams: 32
        thresholdPercent: 90
        mode: full-mesh-serial
```

### 8.2 场景名解析顺序（`--scenario <name>`）

1. 若 `<name>` 含 `/` 或以 `.yaml` / `.yml` 结尾 → 直接作为场景文件路径（必须存在）。
2. `--scenario-dir <dir>`：`<dir>/<name>/scenario.yaml` 或 `<dir>/<name>.yaml`。
3. `SNC_SCENARIO_DIR` 环境变量指向的目录（同上两种布局）。
4. 当前目录下的 `./scenarios`（同上）。
5. `$XDG_CONFIG_HOME/snc/scenarios`（默认 `~/.config/snc/scenarios`，即 `snc scenarios pull` 的默认目标目录）。

全部未找到 → 退出 `2`，报错中列出已搜索的路径，并提示 `snc scenarios pull <name>` 或克隆场景仓库后用 `--scenario-dir` 指向。场景 `minSncVersion` 高于当前二进制版本 → 退出 `2`，给出双方版本号。

### 8.3 criteria 合并优先级

插件内置默认规则 < 场景 `criteria-default.yaml` < 用户 `--criteria`（可多次，后者优先）；报告中记录每条规则的来源。

## 9. 节点配置文件 `nodes.yaml`（`--config`）

```yaml
apiVersion: snc/v1
kind: NodeConfig
ssh:                                  # 所有节点的 SSH 默认值
  user: root
  port: 22
  key: ~/.ssh/id_ed25519
  timeout: 10s
  hostKeyPolicy: accept-new
nodes:
  - name: snc-01                      # 可选；默认取主机名或地址
    address: 10.24.8.11
    role: control                     # control（本地执行）| worker（默认）
    user: root                        # 可选，覆盖全局 ssh.user
    port: 22
    key: ~/.ssh/id_ed25519
    labels: { rack: r1 }
    rdmaDevices: [mlx5_0]             # 预留（v2 网络 / RDMA 插件）
    nics:                             # v0.5.0：按 NIC 地址（iperf2 必需）
      eth0: 10.24.8.11
      eth1: 10.25.8.11
  - name: snc-02
    address: 10.24.8.12
    nics: { eth0: 10.24.8.12, eth1: 10.25.8.12 }
  - name: snc-03
    address: 10.24.8.13
```

规则：

- `address` 必填；`name` 缺省取地址（避免重复时用 `name` 区分）。
- **控制节点**：清单中标记 `role: control` 的条目在本地执行（不走 SSH 回环）；若清单中没有任何 `role: control`，自动把本机以 `role: control` 加入节点集合（名称取本机 hostname）。**启用 `iperf2` 时，必须显式配置一个具有可达地址的 `role: control` 节点**：自动加入的控制节点（`127.0.0.1`）会被配置错误拒绝（退出 2），因为远端节点无法访问回环地址。
- **NIC 地址（v0.5.0）**：`nics` 为每节点可选的 `<nic-name>: <IP>` 映射；NIC 名必须非空，值必须为合法 IP 地址。每个参与 `iperf2` 的节点都必须为每个被测 NIC 提供地址；回环/不可达地址会被 iperf2 计划拒绝。客户端用 `iperf -B` 绑定其配置的 NIC 地址。
- SSH 参数优先级：节点条目（`user@host` / 节点 `user`、`port`、`key`）> `--ssh-*` 参数 > 配置 `ssh:` > 默认值。
- 未知字段报错（避免拼写错误静默生效）；`rdmaDevices` 在 v1 仅保存不校验。

## 10. 环境变量

| 变量 | 适用命令 | 说明 |
| --- | --- | --- |
| `SNC_SCENARIO_DIR` | check / deps / scenarios | 默认场景搜索目录（`--scenario-dir` 优先） |
| `SNC_SCENARIO_REPO` | scenarios pull / list --remote | 场景仓库地址（默认 `https://github.com/taylor840326/server-node-scenarios`） |
| `SNC_WEB_PASSWORD` | check --web | Web Basic Auth 密码（`--web-password` 优先） |
| `SNC_NO_UPDATE_CHECK` | 全部（自动更新提示） | 设为 `1`/`true`/`yes`/`on`（不区分大小写）时禁用自动版本检查；显式 `snc version --check`/`--upgrade` 仍可用 |
| `GITHUB_TOKEN` | deps install / scenarios pull / plugins add / plugins update | 可选；访问 GitHub API / 下载 Release 资产与私有插件仓库（限流或私有库） |
| `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY`（含小写） | deps / scenarios / check --install-deps | 下载走代理；调用远端 apt/dnf 时通过 `sudo env` 透传 |
| `SSH_AUTH_SOCK` | check / deps | 无 `--ssh-key` 时使用 ssh-agent |
| `NO_COLOR` | 全部 | 关闭彩色输出 |
| `XDG_STATE_HOME` | check / deps / scenarios / clean | 生成物台账目录；台账为 `$XDG_STATE_HOME/snc/artifacts.json`（未设置时 `~/.local/state/snc/artifacts.json`） |
| `XDG_CONFIG_HOME` | plugins / clean | 插件仓库注册表 `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`（默认 `~/.config/snc/plugins/repos.yaml`） |
| `XDG_DATA_HOME` | plugins / deps / check / clean | 插件 catalog、manifest 与二进制缓存 `$XDG_DATA_HOME/snc/plugins/<repo>/...`（默认 `~/.local/share/snc/plugins/`） |
| `XDG_CACHE_HOME` | 全部（版本更新检查） | 更新检查缓存目录；缓存文件 `$XDG_CACHE_HOME/snc/update-check.json`（默认系统用户缓存目录） |

## 11. 退出码汇总

| 命令 | `0` | `1` | `2` |
| --- | --- | --- | --- |
| `check` | 全部检查 PASS（WARN 允许） | 存在 FAIL | 执行异常（参数 / 配置 / 场景 / 插件 / SSH / 依赖 / 节点失联 / 中断） |
| `deps check` | 依赖全部满足 | 存在缺失 / 过旧 / 平台不支持 | 执行异常 |
| `deps install` | 全部满足 | 部分安装失败 | 执行异常（含缺 `--yes`） |
| `plugins list` / `scenarios list` / `version` | 成功 | — | 执行异常 |
| `version --check` / `version --upgrade` | 成功（含已是最新或升级成功） | 检查或升级失败（网络、版本号非法、下载/校验和/权限、平台不支持） | 参数冲突（`--check` + `--upgrade`）或内部错误 |
| `plugins add` / `plugins update` | 成功 | 仓库不存在 / 重复登记 | 用法错误（含缺 `--yes`）、网络/下载/校验失败、catalog 或 manifest 非法 |
| `check` 且启用 `iperf2` | 所有启用检查项 PASS / 全 SKIP 且无 FAIL/ERROR | 任一检查项 FAIL（含任一 iperf2 配对低于阈值） | 配置错误（缺显式控制节点、缺 NIC 地址/回环、节点 <2、端口占用）、服务端/客户端失败、超时、被中断 |
| `plugins remove` | 成功 | 仓库不存在 | 用法/执行异常 |
| `scenarios show` / `pull` | 成功 | 场景不存在 / 版本不满足 | 执行异常 |
| `clean` | 全部清理成功或无可清理项（`--dry-run` 无保留/错误时亦为 0） | 有产物被保留（修改/不安全路径/活跃等）或删除失败 | 用法或执行错误（缺 `--yes`、`--remote` 缺 `--config`、SSH/配置错误） |

## 12. 完整示例

```bash
# 1) 环境准备：拉取场景定义（或 git clone 场景仓库）
snc scenarios pull example
snc scenarios show example

# 2) 查看/安装插件（外部插件来自插件仓库；首次使用先拉取官方仓库）
snc plugins list --deps
snc plugins update --yes
snc plugins list --json

# 3) 检查节点依赖（只读）→ 需要时安装
snc deps check   --scenario example --config nodes.yaml
snc deps install --scenario example --config nodes.yaml --yes

# 4) 执行检查
snc check --scenario example --config nodes.yaml --criteria custom.yaml \
  --profile fast --web --yes --output ./reports/

# 5) 清理本工具生成的产物（先预览，再确认）
snc clean --dry-run
snc clean --yes
snc clean --tools --remote --config nodes.yaml --yes

# 6) 版本
snc version
snc version --check
```

## 13. 本次变更点（相对需求分析 v0.1）

> **v1.3（2026-12-25）**：外部工具清单 `manifest.json` 迁入插件仓库（随 `plugins add/update` 拉取/缓存，缺失允许、非法失败；`plugins remove`/默认 `clean` 清理）；`deps` 按插件来源仓库解析工具规格（冲突报错）并支持 `paths`/`versionArgs`/`versionPattern` 与 `unknown` 状态、JSON `path` 字段；主仓库删除内嵌 `tools/manifest.json` 与工具发布工作流（D-59~D-65，详见 §17）。
> **v1.2（2026-12-25）**：plugins 改为外部插件仓库（独立仓库 `server-node-checker-plugins`，插件预编译二进制在 `plugins-v*` Release 发布）；新增 `plugins add/update/remove`、`plugins list` 来源字段与 `--plugins` 清理类别（D-47~D-58，详见 §16）；新增 `XDG_CONFIG_HOME`、`XDG_DATA_HOME` 环境变量。
> **v1.1（2026-12-25）**：新增 `snc clean` 清理命令（D-38~D-46，详见 §15），不改变既有命令；`XDG_STATE_HOME` 环境变量见 §10。
> **v0.3（2026-12-25）**：并入用户确认——sudo 交互密码（D-26，见 §3.5）、内存 90% = 整机 MemTotal 90%、Web 默认 `127.0.0.1:8787` + `admin` + 随机密码仅打印一次、依赖缺失默认报错 + `--install-deps --yes`、24h 档只做缩短时长验证、文档中文；架构方案确认通过（D-31）。


1. **场景独立仓库**：场景（含默认 criteria）改由独立 GitHub 仓库维护（建议 `server-node-scenarios`），`snc` 不再内嵌场景；`--scenario` 按 §8 的目录顺序解析；新增 `scenarios pull` / `show` / `list --remote` 提案。
2. **`deps check|install` 增加 `--scenario <name>`**：由场景配置的启用检查项读取 `plugin` 字段得到插件名列表 → 插件元数据提供依赖清单 → 在目标节点探测 / 安装（§4.1）。
3. **节点清单只通过 `--config <nodes.yaml>` 提供**（节点清单 + SSH 默认配置）；**已去掉 `-N/--nodes`**。
4. 参数总表与分组见 §3~§7；默认值、退出码、环境变量、示例已补齐。
5. **v1.0 定稿**：`--duration` 是唯一定长参数（不提供按项时长覆盖）；`scenarios pull/show/list --remote` 内置；`deps` 不带 `--profile`；`deps install` 必须 `--yes`；`check --install-deps` 保留。

## 14. 确认结果（2026-12-25，CLI 契约 v1.0）

| # | 问题 | 结论 |
| --- | --- | --- |
| 1 | 场景仓库名与可见性 | **`server-node-scenarios`，公开仓库**（GitHub `taylor840326`） |
| 2 | 是否内置场景拉取能力 | **内置** `scenarios list --remote`、`scenarios pull`、`scenarios show`（`git clone` + `--scenario-dir` 仍可用） |
| 3 | `--config` 与 `-N` 同时出现 | **去掉 `-N/--nodes`**；节点清单只通过 `--config nodes.yaml` 提供 |
| 4 | 未给节点来源时 | **默认只查控制节点（本地单节点）** |
| 5 | 时长覆盖方式 | **统一只用 `--duration`**；不提供 `--cpu-duration`/`--memory-duration`，不支持按项覆盖时长 |
| 6 | ♦ 建议项取舍 | 未逐项否决，按保留处理：`--skip-check`、`--only-check`、`--fail-fast`、`--node-concurrency`、`--no-tui`、`--no-report`、`--deps-source`、`--check-param`（非时长参数）、`completion` |
| 7 | `deps` 是否需要 `--profile` | **不带**（依赖集合与档位无关） |
| 8 | `deps install` 是否需要 `--yes` | **需要**（用户确认） |
| 9 | 是否保留 `check --install-deps` | **保留**（用户确认） |

按提案保留（用户未单独表态，可在实现前随时改）：Go module `github.com/taylor840326/server-node-checker`、Apache-2.0；工具 Release 资产与源码同仓库；CPU/内存命令与判定细节（P-02、P-03，内存 90% 口径已确认）。

---

## 15. `snc clean`（v1.1 增量，2026-12-25 确认）

```
snc clean [--dry-run] [--yes] [--json] [--force]
          [--reports] [--logs] [--scenarios] [--plugins] [--temp] [--tools]
          [--remote] [--config nodes.yaml] [--scenario-dir <dir>]
          [--ssh-user <u>] [--ssh-port <p>] [--ssh-key <path>]
          [--ssh-timeout <dur>] [--ssh-host-key-policy accept-new|strict]
```

清理 `snc` 自身生成的产物。基于本地生成物台账 `$XDG_STATE_HOME/snc/artifacts.json`（默认 `~/.local/state/snc/artifacts.json`），只删除登记且校验通过的条目；`snc clean` 本身不生成新文件。

### 15.1 类别与开关

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `--reports` | 默认类别 | 清理 `snc check` 生成的 Markdown/JSON 报告 |
| `--logs` | 默认类别 | 清理 `--log-file` 写入的日志 |
| `--scenarios` | 默认类别 | 清理 `snc scenarios pull` 拉取的场景（只删未改动文件） |
| `--plugins` | 默认类别 | 清理 `snc plugins add/update` 下载的插件二进制、catalog 与 manifest（只删未改动且 sha256 一致的文件；v1.2 起默认清理包含） |
| `--temp` | 默认类别 | 清理本地临时残留（旧 `.snc-report-*`、`snc-deps-*`、默认临时目录下 `/tmp/snc-*` 严格命名残留等） |
| `--tools` | 关 | 清理 `snc` 通过 GitHub 资产新安装的工具二进制（仅原本不存在且 sha256 未变者） |
| `--remote` | 关 | 连同远端节点清理：台账登记的 `/tmp/snc-<version>-<runId>` 残留目录、远端 `tool` 条目；**需要 `--config <nodes.yaml>`** |
| `--config <file>` | — | 节点清单；仅在 `--remote` 时可用 |
| `--scenario-dir <dir>` | `~/.config/snc/scenarios` | 旧产物扫描的默认场景目录 |

未给任何类别参数（`--reports/--logs/--scenarios/--plugins/--temp/--tools`）时，默认清理本地的报告、日志、场景、**插件**与临时残留（`--tools` 必须显式）；`--remote` 只决定是否连远端，不改变本地类别选择。插件仓库登记由 `snc plugins remove` 管理，`snc clean` 不删除注册表。

### 15.2 确认与安全规则

| 参数 | 说明 |
| --- | --- |
| `--dry-run` | 只预览将删除/保留/失败的条目，不删除；退出码按预览结果（有保留/错误为 1） |
| `--yes` | 真正执行删除（必须）；缺 `--yes` 且非 `--dry-run`：打印计划并以退出码 `2` 拒绝，不做交互式确认 |
| `--force` | 删除台账中已登记但创建后被修改过的文件（`existedBefore` 的文件仍永不删除） |
| `--json` | 输出 `{schemaVersion:"1", dryRun, removed:[{type,path,node,reason}], kept:[...], errors:[{type,path,node,message}], summary:{removed,kept,errors}}` |

- 删除前逐条校验（不通过则保留并报告，不删除）：路径安全（拒绝 `/`、家目录本身、`~/.ssh`、`~/.gnupg`、`/etc` `/usr` `/var` `/opt` `/boot` 等系统目录；不删符号链接；`os.TempDir()` 与家目录下的普通子路径允许）、内容 sha256 与台账一致、生成前已存在的文件（`existedBefore`）永不删除；
- 场景只删未改动文件，并在目录变空时回收（最多回收到 `~/.config/snc`）；
- 工具仅删台账记录为 `snc` 新装（`existedBefore=false`）且 sha256 未变化的二进制；本地先尝试普通 `rm`，失败才用 sudo；远端非 root 节点按需使用 sudo/交互密码（TTY）；apt/dnf 安装的系统包永不卸载；
- 远端临时目录只接受台账登记且严格匹配 `/tmp/snc-<version>-<runId>` 的路径，并检查是否仍被进程占用；
- `~/.ssh/known_hosts` 永不修改；
- 旧产物（无台账）：接受台账 + 内容校验安全扫描（当前目录 `snc-*.md` 且带 `<!-- snc-report schema=1 run=... -->` 标记的报告，或 `snc-*.json` 且 JSON 内 `tool.name=="server-node-checker"` 的报告；默认场景目录中 `catalog.yaml` 可解析且 name/version 匹配的场景；默认临时目录严格命名残留）；
- 台账清空后删除台账文件及其空目录。

### 15.3 退出码

| `0` | `1` | `2` |
| --- | --- | --- |
| 全部清理成功或无可清理项（`--dry-run` 无保留/错误） | 存在保留（修改/不安全路径/活跃等）或删除失败 | 用法或执行错误（缺 `--yes`、`--remote` 缺 `--config`、SSH/配置错误等） |

### 15.4 示例

```bash
snc clean --dry-run                 # 预览本地默认类别
snc clean --yes                     # 清理本地默认类别
snc clean --yes --reports --logs    # 只清理报告与日志
snc clean --yes --tools             # 清理 snc 新装的工具二进制
snc clean --yes --remote --config nodes.yaml   # 连同远端临时目录/工具
snc clean --yes --force --json      # 允许清理已修改的登记文件，JSON 输出
```

---

## 16. 外部插件仓库（v1.2 增量，2026-12-25 确认）

插件实现拆分为独立仓库 `github.com/taylor840326/server-node-checker-plugins`：

- 仓库内容：`plugins/<name>/`（connectivity、stress-ng-cpu、stress-ng-mem、example，以及 v0.5.0 起的 iperf2 源码）、`cmd/snc-plugin-<name>/`（`pluginmain.Main` 入口）、`catalog.yaml`、`manifest.json`（v1.3 起）、`scripts/build-stress-ng.sh`、`.github/workflows/`（CI、`plugins-v<version>` Release 与手动工具发布 `tools-release.yml`）。
- Release tag `plugins-v<version>`，资产包含全部插件的 `linux/amd64`、`linux/arm64` 静态二进制、`catalog.yaml`（或 manifest）与校验文件（sha256、`protocolVersion`、`minSncVersion`）。
- catalog 要求：`apiVersion: snc/v1`、`kind: PluginCatalog`、`protocolVersion: 1`；每插件必须提供 `linux/amd64` 与 `linux/arm64` 资产且 sha256 为 64 位小写十六进制；支持 `minSncVersion`、`releaseTag`、默认 criteria 与依赖声明。

本地路径与默认行为：

- 默认注册表（文件不存在时）仅包含官方仓库：`name: official`、`repo: taylor840326/server-node-checker-plugins`、`branch: main`。
- 注册表 `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`；缓存/二进制 `$XDG_DATA_HOME/snc/plugins/<repo>/catalog.yaml`、`<repo>/manifest.json` 与 `<repo>/<plugin>/<version>/<platform>/<file>`；不再支持 `SNC_PLUGIN_PATH`。
- 首次使用外部插件前需 `snc plugins update --yes`（或 `snc plugins add <repo> --yes`）；场景与 `deps` 引用的插件名必须在已下载 catalog 中，否则退出 `2` 并提示 `snc plugins update --yes` / `snc plugins list`。
- 插件二进制在预检阶段按目标节点平台分发并校验 sha256（worker 分发到 `/tmp/snc-<version>-<runId>/plugins/<name>`，控制节点使用本地缓存路径），插件进程在目标节点本地执行；无对应平台资产 → 退出 `2`。自 v0.5.0 起二进制还接受 `server`/`client` 子命令，用于 runner 调度的成对检查（catalog 中声明 `pairwise: true`）。
- 同一本地用户的仓库/缓存共享（不按 SSH 目标用户区分），不同用户由各自 HOME/XDG 隔离。

安全与确认：

- `plugins add` / `plugins update` 实际下载必须 `--yes`；`--dry-run` 预览；缺 `--yes` 打印计划并以退出码 `2` 拒绝（不做交互式确认）。
- `plugins remove` 只删登记与 catalog/manifest 缓存，**不删除**已下载插件二进制/依赖；由 `snc clean` 统一清理（v1.2 起默认本地清理包含插件）。
- 仓库不可达、catalog 非法、sha256 不匹配或下载失败：保留旧缓存退出 `2`，本次写入原子回滚；多仓库同名插件冲突报错退出 `2`。
- 插件下载的 catalog、manifest 与二进制登记到生成物台账（`type=plugin`），清理时按 sha256 校验，修改过的文件默认保留、`--force` 才能删除。

退出码：`0` 成功；`1` 仓库不存在/重复登记；`2` 用法错误（含缺 `--yes`）、下载/校验失败、catalog 非法或协议/版本不兼容。

示例：

```bash
# 首次拉取官方仓库插件并列出
snc plugins update --yes
snc plugins list --deps
snc plugins list --json

# 添加定制/私有仓库（私有仓库可设 GITHUB_TOKEN）
snc plugins add taylor840326/server-node-checker-plugins --name official --yes
snc plugins add my-org/my-plugins --name myplugins --dry-run
snc plugins add my-org/my-plugins --name myplugins --yes --json

# 更新指定/全部仓库
snc plugins update myplugins --yes
snc plugins update --yes

# 删除仓库登记（已下载的插件二进制保留，交给 clean 清理）
snc plugins remove myplugins
snc clean --dry-run           # 默认包含插件
snc clean --yes --plugins
```

---

## 17. 外部工具清单（v1.3 增量，2026-12-25 确认）

> 用户要求（m04713）：`tools-stress-ng-0.18.07` Release 与 `manifest.json` 迁到 `server-node-checker-plugins` 仓库；插件仓库引入时 manifest 随之一并引入，主仓库 `snc deps` 适配。方案确认见需求分析 §10.5（D-59~D-65）。

### 17.1 来源与缓存

- 插件仓库根目录 `manifest.json`（不再位于主仓库 `tools/manifest.json`，也不再内嵌进 `snc` 二进制）。
- `snc plugins add <repo> --yes` / `snc plugins update [name...] --yes` 随 `catalog.yaml` 一并拉取并严格校验 manifest：
  - 仓库没有 `manifest.json` → 允许，视为空工具清单（插件仅依赖 apt/dnf 的场景仍可用）；
  - 有 `manifest.json` 但格式非法 → `add`/`update` 失败并回滚本次写入，退出 `2`；
  - 缓存到 `$XDG_DATA_HOME/snc/plugins/<repo>/manifest.json`，登记生成物台账（`type=plugin`）；`--dry-run` 不写入。
- `snc plugins remove <name>` 同时删除登记的 `catalog.yaml` 与 `manifest.json` 缓存（已下载插件二进制保留）；默认 `snc clean` / `snc clean --plugins` 清理 manifest。

### 17.2 manifest 结构与校验

```json
{
  "schemaVersion": "1",
  "tools": {
    "stress-ng": {
      "minVersion": "0.18.0",
      "repo": "taylor840326/server-node-checker-plugins",
      "releaseTag": "tools-stress-ng-0.18.07",
      "assets": {
        "linux/amd64": "stress-ng-linux-amd64",
        "linux/arm64": "stress-ng-linux-arm64"
      },
      "sha256": {
        "linux/amd64": "29c72424430cb57877cfdc5ee46aaca65d42621b967be50c72e764b58b95c5ac",
        "linux/arm64": "3d9ce93ba725bf43601d3bf2c40daf289b13968bf532bfad9e111140007f5ba2"
      },
      "apt": "stress-ng",
      "dnf": "stress-ng",
      "paths": ["/usr/local/bin/stress-ng", "/usr/bin/stress-ng"],
      "versionArgs": ["--version"],
      "versionPattern": "(?i)stress-ng[, ]+version\\s+(\\S+)"
    }
  }
}
```

- 工具项字段：`minVersion`、`repo`、`releaseTag`、`assets`、`sha256`、`apt`、`dnf`、`epel`、可选 `paths`（绝对路径候选，按顺序探测后回退 PATH 按工具名查找）、`versionArgs`（默认 `--version`）、`versionPattern`（Go 正则，优先取捕获组 1）。
- 校验：`schemaVersion == "1"`；资产名不含 `/`、`\`；sha256 为 64 位小写十六进制；每个资产平台收集自 `linux/amd64`、`linux/arm64`；`paths` 必须为绝对路径。
- 工具资产仅支持 GitHub Release 下载：`https://github.com/<repo>/releases/download/<releaseTag>/<assets[platform]>`（`repo`/`releaseTag`/`assets`/`sha256` 齐全时）；本地插件仓库 fixture 只缓存 manifest，不提供 `file://` 工具下载；私有仓库沿用 `GITHUB_TOKEN` / `tokenEnv`。

### 17.3 依赖解析与探测

- 工具规格按**声明该依赖的插件所属仓库**的 manifest 解析；多个来源插件仓库对同一工具给出不同定义 → `deps check|install` / `check --install-deps` 退出 `2` 并指明仓库；定义一致则合并；缺少条目仍回退 PATH 探测与 apt/dnf。
- 探测顺序：`paths` 中绝对路径候选（依次执行 `versionArgs`）→ 工具名（由执行环境 PATH 查找）；`versionPattern` 指定时用其提取版本，否则匹配通用 `version <x.y>` 与首个点分版本号。
- 可执行文件存在但版本无法解析且声明了 `minVersion` → 状态 `unknown`：`deps check` 计入 errors 退出 `2`；`deps install` 拒绝继续安装/覆盖并报错。
- `deps check --json` 每个工具新增可选 `path`（命中可执行文件路径），其余 schemaVersion 保持 `"1"`。

### 17.4 发布与兼容

- 主仓库删除 `tools/`（`manifest.json`、`embed.go`）、`.github/workflows/tools-release.yml` 与 `scripts/build-stress-ng.sh`；工具构建/发布工作流迁到插件仓库（手动 `workflow_dispatch`），在插件仓库发布 `tools-stress-ng-0.18.07` Release（资产 `stress-ng-linux-amd64`、`stress-ng-linux-arm64`、`SHA256SUMS`，sha256 与旧主仓库 Release 相同），并回填插件仓库 `manifest.json`。
- 主仓库旧 `tools-stress-ng-0.18.07` Release 保留只读，用于兼容 v0.3.0 二进制（v0.3.0 内嵌旧 manifest）；v0.4.0 起 `snc` 只使用插件仓库 manifest。
- 插件仓库 catalog 与插件二进制版本不变（`minSncVersion` 仍为 `v0.3.0`）；主仓库版本 `v0.4.0`。自 v0.5.0 起 manifest 还声明 iperf2 插件所需的 `iperf`（`>= 2.1.0`）与 `ethtool`（`>= 1.0`）（apt/dnf，`--version` 探测）。

### 17.5 示例

```bash
# 拉取/刷新插件仓库（同时缓存 catalog 与 manifest）
snc plugins update --yes
ls ~/.local/share/snc/plugins/official/manifest.json

# 依赖检查：工具规格来自 official 仓库 manifest
snc deps check --scenario example --json

# 删除仓库登记（manifest+catalog 缓存删除，二进制保留）
snc plugins remove official
snc clean --yes --plugins
```


---

## 18. 以太网 iperf2 全互连检查（v1.4 增量，2026-12-26 确认）

> 已确认需求 D-67~D-70（需求分析 v0.9 §10.7）；Web/TUI Demo 已评审通过：`design/demo/iperf2/`。

### 18.1 检查项、选项与场景

场景通过检查名与插件名 `iperf2` 引用该插件。Catalog 条目声明 `pairwise: true`。**v0.7.0 破坏性变更**：网卡地址只在 `options.nics` 中按 `{<node>: {<nic>: <IP 或 IP/CIDR>}}` 配置；`nodes.yaml` 的 `nics`、`options.nic`、列表/字符串形式的 `options.nics` 均被拒绝。

```yaml
- name: iperf2
  plugin: iperf2
  enabled: false                 # 用 --check-param iperf2.enabled=true 启用
  profiles:
    fast:    { duration: 1m }
    durable: { duration: 5m }
  options:
    nics:                        # 必填：节点 -> NIC -> 地址（IP 或 IP/CIDR）
      node-a: { eth0: 10.0.0.11, eth1: 10.1.0.11 }
      node-b: { eth0: 10.0.0.12, eth1: 10.1.0.12 }
    pairMode: same-device        # 默认；cross-device 表示跨设备跨网段配对
    baselineMbps: 25000          # 可选基线覆盖（单个数值或按 NIC 映射）；默认：发起端 ethtool Speed
    port: 5001                   # 默认 TCP 端口
    streams: 32                  # 默认 -P
    thresholdPercent: 90         # 默认通过阈值（恰好 90 通过）
    mode: full-mesh-serial       # 唯一支持的模式
```

| 选项 | 默认 | 说明 |
| --- | --- | --- |
| `nics` | —（必填） | 映射 `{<节点>: {<NIC>: <地址>}}`；节点名必须与 `nodes.yaml` 一致（含显式控制节点），每个节点至少配置一个 NIC；地址接受 IP 或 IP/CIDR（纯 IP 默认 IPv4 `/24`、IPv6 `/64`）；NIC 名支持 bond、VLAN 与 veth 形式。`same-device` 取已配置 NIC 名的并集并要求每个节点都有每个 NIC 的地址；`cross-device` 使用各节点已配置的 NIC。空名称/空地址、非字符串值、未知/缺失节点、非法 IP/CIDR 与回环地址均报错 |
| `nic` | — | **v0.7.0 起废弃并被拒绝**（错误提示改用 `options.nics.<node>.<nic>`） |
| `pairMode` | `same-device` | `same-device`：两节点必须配置相同 NIC 名且同网段；`cross-device`：只测客户端 NIC 名与服务端 NIC 名不同**且**网段不同的配对（CIDR 判定；不带前缀的 IP 按 IPv4 `/24`、IPv6 `/64` 处理） |
| `baselineMbps` | 发起端 `ethtool` Speed | 可选正数 Mbps 基线覆盖：单个数值用于所有配对，或映射 `{<nic>: <mbps>}`；显式 `PairTest.BaselineMbps` 优先级最高 |
| `port` | `5001` | iperf TCP 端口（1–65535）；端口占用/服务端启动失败为 ERROR |
| `streams` | `32` | iperf `-P` 并行流数（>= 1） |
| `thresholdPercent` | `90` | 通过所需的最低 SUM/基线利用率（0 < x <= 100；恰好等于阈值通过） |
| `mode` | `full-mesh-serial` | 仅支持 `full-mesh-serial` |

每方向时长沿用现有检查时长（场景 profile 时长或 `--duration`）；options 中的 `duration` 会被拒绝。仅 TCP；不提供 UDP 选项。

### 18.2 参与者、顺序与执行

- 所有节点（含控制节点）均参与。节点顺序即 `nodes.yaml` 中的顺序。测试**全局串行**，一次一个方向。`same-device` 模式（默认）下按每个被测 NIC 对所有 `i < j` 配对，每对先测正向（`i` 客户端 → `j` 服务端）再测反向（`-R`）；`cross-device` 模式下候选为客户节点 `i`、服务节点 `j` 以及客户端 NIC ≠ 服务端 NIC 且网段不同的 NIC 组合，只为这些组合生成正反方向测试。每个测试记录客户端 NIC 与服务端 NIC（`clientNIC`/`serverNIC`）。
- runner 集中编排（方案 B）：在**所有节点并行**启动 `iperf -i1 -s` 服务端（插件 `server` 操作在监听后报告 `ready`）；通过插件 `client` 操作运行每个客户端（`iperf -c <serverAddress> -B <clientAddress> -i 1 -t <duration> -P <streams> -p <port> -f m`，反向加 `-R`）；收集 SUM 带宽；结束时停止全部服务端（出错/中断时同样停止）。服务端在整个检查期间保持存活。
- 打流前的校验错误（退出 2 / 检查项 ERROR）：节点少于 2 个；缺少显式 `role: control` 节点或其地址为回环（自动加入的 `127.0.0.1`）；`nodes.yaml` 含 `nics`（提示迁移）；缺少 `options.nics`；存在 `options.nic`；`options.nics` 为列表/字符串；`options.nics` 含未知或缺失节点；节点/NIC 值不是映射；节点映射为空、NIC 名为空或地址为空；地址不是字符串；地址为回环或非法 IP/CIDR；`same-device` 下某已配置 NIC 在任一节点缺失或网段不一致；`cross-device` 下不存在不同 NIC/不同网段配对；端口/流数/阈值/模式/`pairMode`/`baselineMbps` 非法；端口占用/服务端启动失败。
- 进度：NIC → 节点对 → 方向（`done/total`），显示当前命令与发起端基线；检查超时 = `有向测试数 × 每方向时长 + 启动/清理缓冲（每 NIC 约 3 分钟）`。

### 18.3 基线、结论、指标与报告

- 基线：显式 `baselineMbps`（映射/标量）或发起节点的 `ethtool <nic>` `Speed:` 行（Mb/s；`Gb/s` 自动换算）。VLAN/veth 风格名称（`eth0.3100`、`eth0@if7`）在字面名称失败时回退探测规范化/父接口（`eth0`）。利用率 = iperf SUM Mbps / 基线 Mbps × 100。
- 每方向结论：利用率 >= thresholdPercent（恰好相等通过）为 PASS；低于则 FAIL（继续跑完其余测试；低带宽配对会报告供复测）；`ethtool` Speed 缺失/非法/`Unknown!` 时为 SKIP（不打流，备注 `retest required`）；命令/超时/服务端失败或结果非法为 ERROR。
- 检查项结论：存在 ERROR 则 ERROR；否则存在 FAIL 则 FAIL；否则存在 SKIP 则 SKIP；否则 PASS。全 SKIP 的检查项本身不会使进程以非零退出（无 FAIL/ERROR）。
- 指标：`pairs_total`、`pairs_passed`、`pairs_failed`、`pairs_skipped`、`pairs_error`；findings：`iperf2_pair`，expected 为 `>= <threshold>% of negotiated link speed`。
- 状态/报告字段：`checks[].thresholdPercent`、`checks[].nics`（计划测试的 NIC 名）与 `checks[].pairs[]`（`index`、`nic`、`clientNIC`、`serverNIC`、`from`、`to`、`reverse`、`client`、`server`、`state`、`sumMbps`、`baselineMbps`、`utilizationPercent`、`verdict`、`note`、`command`）。`nodes[].nics` 仅为向后兼容保留在 schema 中，v0.7.0 起始终为空。行排序为 ERROR → FAIL → WARN → SKIP → PASS（失败/低带宽优先）；节点结论反映参与健康度（已完成参与的节点即使某个配对失败仍为 PASS）。
- Web/TUI/Markdown：检查表显示 `Network Throughput` / `iperf2`；详情卡片显示阈值、NIC、配对、完成情况与结果表；TUI 显示 `IPERF2 RESULTS` 以及当前命令/基线。节点卡片不再显示 NIC 行（Web/TUI 隐藏该行，Markdown 节点 NIC 字段为 `-`）；每对 NIC 明细仍保留在结果表中。

### 18.4 依赖与版本

- 工具：`iperf >= 2.1.0`（`-R`/`--reverse` 需要）与 `ethtool`；声明于`插件仓库 manifest.json`（apt/dnf 包名、`--version` 探测模式）；`snc deps check|install` 从所属插件仓库解析它们。
- 插件：`server-node-checker-plugins` 中的 `iperf2` 2.0.0，发布在 `plugins-v0.1.10`（双架构二进制、固定 catalog sha256）。场景：`example` 1.0.4（要求 snc `v0.7.0`），发布在 `server-node-scenarios` `v1.3.0`；插件 `stress-ng-cpu` 2.0.0 与 `stress-ng-mem` 2.0.0 随 `plugins-v0.1.11` 发布（检查项 ID 仍为 `cpu` / `memory`）。主二进制：`v0.7.0`。

### 18.5 示例

```yaml
# nodes.yaml（iperf2 必须显式配置可达控制节点；不要在此写 nics）
apiVersion: snc/v1
kind: NodeConfig
nodes:
  - name: snc-01
    address: 10.24.8.11
    role: control
  - name: snc-02
    address: 10.24.8.12
  - name: snc-03
    address: 10.24.8.13
```

NIC 地址写在场景参数（或 `--check-param` 的 JSON 值）中：

```yaml
options:
  nics:
    snc-01: { eth0: 10.24.8.11, eth1: 10.25.8.11 }
    snc-02: { eth0: 10.24.8.12, eth1: 10.25.8.12 }
    snc-03: { eth0: 10.24.8.13, eth1: 10.25.8.13 }
```

```bash
# 为已启用检查项安装 iperf/ethtool + stress-ng 依赖
snc deps check --scenario example --config nodes.yaml
snc deps install --scenario example --config nodes.yaml --yes

# 以双 NIC、每方向 1m 运行 iperf2，并用 JSON 从命令行覆盖地址
snc check --scenario example --config nodes.yaml --only-check iperf2 \
  --check-param iperf2.enabled=true \
  --check-param 'iperf2.nics={"snc-01":{"eth0":"10.24.8.11","eth1":"10.25.8.11"},"snc-02":{"eth0":"10.24.8.12","eth1":"10.25.8.12"},"snc-03":{"eth0":"10.24.8.13","eth1":"10.25.8.13"}}' \
  --duration 1m --yes

# 跨设备跨网段模式（各节点的 options.nics 列出其 NIC 名/地址）
snc check --scenario example --config nodes.yaml --only-check iperf2 \
  --check-param iperf2.enabled=true --check-param iperf2.pairMode=cross-device \
  --duration 1m --yes
```


## 19. 插件上报判定结果（v0.5.1 增量，仅协议扩展）

- 不新增命令或 CLI 参数。插件 `collect` 结果的 `Data` 增加可选 `findings` 数组（`pkg/plugin.Data.Findings`，JSON `findings,omitempty`）。
- 插件结果中的 `findings` 非空时，宿主直接将其作为检查项 findings，不再按 `criteria.Rules` 求值；检查结论取最差 finding（`ERROR > FAIL > WARN > PASS`，SKIP rank 0，因此全 SKIP => SKIP，PASS+SKIP => PASS）。
- 走该路径的插件必须为每个子项输出 finding（含 PASS/SKIP）；`metric`、`actual`、`expected`、`message`、`ruleFrom` 字段进入报告。
- 成对结果（`Data.Pairs`）优先级保持不变：`pairs` 非空时仍由 `plugin.FindingsFromPairs` 转换（iperf2）。
- 插件仓库 `plugins-v0.1.4` 是首批使用 `Data.Findings` 的插件：`amd-cpu`、`amd-memory`、`amd-numa`、`amd-iommu`（场景 `amd-epyc` 1.0.0，要求 snc `v0.5.1`），以及独立插件 `sysdisk`、`datadisk`、`host-baseline`、`dmi`、`nic-link`、`ipmi`。


## 20. Markdown 报告、报告格式参数与终端失败行（v1.6）

- `snc check` 默认输出 Markdown（`--report-format markdown`，默认文件名 `snc-<scenario>-<YYYYMMDD-HHMMSS>.md`）。`--report-format json` 保留原 JSON 报告（默认 `.json`）；其他值退出 `2`。`--output <file|dir|->` 对两种格式均有效；`--no-report` 对两种格式均不写文件。
- Markdown 报告以 `<!-- snc-report schema=1 run=<runId> -->` 开头，随后是 `# snc Inspection Report`，包含 Overview、Summary、Nodes、Checks（方法/时长/指标/findings/evidence，以及存在时的配对表）和运行日志。JSON schema 除配对行可新增 `clientNIC`/`serverNIC` 外保持不变。
- 任一检查项以 FAIL 或 ERROR 结束时（含预检 connectivity 错误），runner 在该检查完成后立即向 stderr 写入 `[<VERDICT>] <检查名> (<check-id>): <原因>`（多节点包含节点名），并附带其他失败 finding 提示。该行为独立于 `--quiet`；常规终端摘要仍会在结束时输出（TUI 退出后补打一次）。`--output -` 时 stdout 保持纯净的 Markdown/JSON，失败行写到 stderr。
- `snc clean --reports` 与旧报告扫描接受带上述 marker 的 Markdown 报告，也继续接受 `tool.name=="server-node-checker"` 的 JSON 报告。
- v0.7.0：网卡地址不再从 `nodes.yaml` 读取；`options.nics.<node>.<nic>` 值接受 `IP` 或 `IP/CIDR`，CIDR 用于同网段判断与 `cross-device` 配对选择。`iperf2` 的 `pairMode` 接受 `same-device`（默认）与 `cross-device`；`baselineMbps` 接受正数或按 NIC 映射。配对状态/报告行携带 `clientNIC`/`serverNIC`（`nic` 表示当前方向源 NIC）；旧报告中的节点 `nics` 字段仍可读取并渲染为 `-`。


## 21. 跨节点一致性规则（v0.6.2，仅协议扩展）

- 不新增命令或 CLI 参数，也不改动 TUI/Web。插件 `collect` 结果的 `Data` 增加可选 `consistency` 数组（`pkg/plugin.Data.Consistency`），每项为 `{metric, label?}`：`metric` 为需要在节点间保持一致的数值指标名，`label` 为消息中使用的可选人类可读名称（缺省使用指标名）。
- 该规则仅适用于自行上报 findings（`Data.Findings`）的单节点插件；成对检查与既有插件不受影响。规则按 metric 去重（以首次出现为准）。
- 同一检查全部节点采集完成后，runner 对每个声明指标，收集各节点有限数值并比较，检查项额外增加一条名为 `<metric>_consistency` 的 finding：
  - 所有值相同 => PASS（`<label> consistent across N nodes`）。
  - 存在唯一覆盖值（多数值）=> 检查级一致性 finding 为 PASS，仅少数派节点额外收到一条 WARN finding（`[<节点>] <label> mismatch: this node reports <值>, majority reports <多数值> (<汇总>)`）；这些节点的节点判定变为 WARN（已为 FAIL/ERROR 时不降级），因此只警告不一致的节点。
  - 票数相同或所有值互不相同 => 每个上报节点都收到 WARN finding（`no majority`）。
  - 上报节点少于 2 个（单节点运行，或节点缺少该指标/采集失败）=> 产生一条 SKIP 一致性 finding（`requires at least 2 nodes` 等）。
- 一致性 finding 追加到该检查的 findings 并参与检查最终判定（Worst）；不产生新检查项，也不会把 FAIL/ERROR 静默改为通过。
- 插件仓库 `plugins-v0.1.9` 首个使用者为 `datadisk` 1.1.0：`devices` 条目除字面名称外，支持锚定正则与 shell 通配符模式（如 `/dev/sd[a-z]`、`/dev/nvme[0-23]n1`、`/dev/nvme*n1`），并声明 `data_disks` 一致性规则，使数据盘数量偏离多数的节点收到 WARN。
