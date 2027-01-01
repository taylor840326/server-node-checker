[English](architecture.md) | 简体中文

# server-node-checker (snc) 架构设计

| 项目 | 内容 |
|---|---|
| 文档版本 | v1.0（G0–G5 完成 + v0.2.0 `snc clean` 增量 + v0.3.0 外部插件仓库增量 + v0.4.0 外部工具清单迁入插件仓库增量 + v0.5.0 以太网 iperf2 全互连检查增量 + v0.5.1 插件上报判定结果增量 + v0.6.2 跨节点一致性规则增量 + v1.6 工作区 Markdown 报告 / iperf2 网卡与配对 / 终端失败行增量 + v0.1.2 内存默认 80% 调整 + v0.7.0 iperf2 `options.nics` 参数迁移增量） |
| 日期 | 2026-12-26 |
| 状态 | **G0 需求、G1 架构、G2 CLI 契约已确认并冻结**（增量 v1.1：`snc clean`；v1.2：外部插件仓库；v1.3：工具清单迁入插件仓库；v1.4：以太网 iperf2 全互连检查；v1.5：插件上报判定结果增量；v1.6 工作区：Markdown 默认报告 + `--report-format`、iperf2 网卡/pairMode/baselineMbps、终端失败行）；G3 实现完成，G4 验证记录见 `docs/qa/test-report.md`，G5 发布流程见 `.github/workflows/`（仓库 `taylor840326/server-node-checker` 与独立插件仓库 `taylor840326/server-node-checker-plugins`） |
| 输入 | `docs/product/requirements-analysis.zh-CN.md` v0.9 |
| CLI 契约参考 | `docs/architecture/cli-reference.zh-CN.md`（**v1.4 冻结 + v1.5/v1.6 扩展**：v1.0 + `snc clean` + 外部插件仓库 + 工具清单 + 以太网 iperf2 检查 + 插件上报 findings + v1.6 Markdown 报告 / iperf2 网卡与配对 / 终端失败行） |
| 视觉基线 | `design/demo/index.html`（评审通过；运行时控制台 `pkg/web/index.html` 沿用同一视觉） |

---

## 1. 设计目标与原则

1. **单一静态二进制**：`snc` 由 Go 编译，`CGO_ENABLED=0`，内嵌 Web 资源；除插件显式声明的外部工具外无运行时依赖；检查插件本身是独立仓库发布、由 `snc` 管理的静态二进制（v0.3.0 起）。
2. **框架薄而稳，插件自包含**：框架只负责编排、状态、评判引擎、展示与报告；硬件相关逻辑、命令、指标解析都封装在插件里；插件源码与发布（`server-node-checker-plugins`）独立于主仓库，经协议 v1 在目标节点本地运行。
3. **证据驱动**：每个判定都可以追溯到「命令 + 原始输出/指标 + 阈值 + 规则来源」。
4. **可预期失败**：前置条件不满足、依赖缺失、节点失联必须在启动压测前或检查内明确失败，绝不静默通过。
5. **最小侵入与安全**：非破坏性优先（v1 不写盘）；压测必须 `--yes`；默认只监听 `127.0.0.1`；不落盘敏感信息。
6. **面向演进**：首版只实现 CPU/内存检查，但场景、评判、状态、API、多节点模型都为磁盘/网络/RDMA 预留。
7. **纯 Go 优先**：核心逻辑不依赖系统 shell 特性（远程命令通过 SSH exec 传递），便于跨发行版。

---

## 2. 系统上下文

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

- 控制节点既是编排者也是被检节点：本地执行直接 `os/exec`，远端节点经 SSH 执行。
- `snc` 二进制由控制节点分发给远端节点（同一版本），保证行为一致。

---

## 3. 代码结构（`pkg/`，D-01）

```
server-node-checker/
├── cmd/
│   └── snc/main.go            # 入口：仅调用 pkg/app
├── pkg/
│   ├── app/                   # 装配与生命周期（依赖注入、启动顺序、信号处理）
│   ├── cli/                   # cobra 命令与参数解析、帮助文本、参数校验
│   ├── plugin/                # 插件 SDK/契约、注册表、provider、stdio 协议 v1、插件入口 helper
│   │   ├── protocol.go        #   协议 v1：Request/Event/NDJSON、SNC_REQUEST_B64 编解码
│   │   ├── provider.go        #   Provider / BinaryProvider 接口（外部插件解析）
│   │   ├── pluginmain/        #   插件二进制入口（describe / collect）
│   │   └── plugintest/        #   插件协议一致性测试辅助
│   ├── pluginrepo/            # 插件仓库管理：注册表、catalog 拉取校验、下载/更新/移除、外部插件宿主（ADR-014）
│   ├── criteria/              # 指标规则引擎、规则合并与来源标注
│   ├── scenario/              # 场景加载/校验、搜索路径解析、场景仓库拉取（不再内嵌场景）
│   ├── runner/                # 运行编排、预检、节点插件分发、调度、检查执行、取消与清理
│   ├── state/                 # Run/Check/Node 状态模型、快照、事件总线
│   ├── node/                  # 执行器抽象：local / ssh / 二进制分发 / sudo
│   ├── deps/                  # 工具清单解析（来自插件仓库）、探测、GitHub 资产下载、apt/dnf 安装、代理
│   ├── artifacts/             # 生成物台账：记录/校验/移除 snc 生成的本地与远端产物（ADR-013）
│   ├── report/                # Markdown/JSON 报告（v1.6 起默认 Markdown）、终端摘要、退出码映射、失败行
│   ├── tui/                   # bubbletea 界面
│   ├── api/                   # HTTP server、Basic Auth、SSE、/api/v1/*
│   ├── web/                   # go:embed 的静态单页（构建产物）
│   └── version/               # 版本、提交号、构建时间（ldflags 注入）
├── tests/fixtures/scenarios/  # 单测/e2e 用场景与评判样例（与独立场景仓库同结构）
│   └── example/{scenario.yaml, criteria-default.yaml}
├── tests/e2e/                 # 容器/多节点 e2e（含 build-plugin-repo.sh 本地插件仓库 fixture）
├── design/demo/               # 前端视觉 Demo（评审基线）
├── docs/
│   ├── product/               # 需求分析、澄清
│   ├── architecture/          # 架构、ADR、契约（G2 冻结）
│   └── qa/                    # 测试策略与 QA 结论
├── deploy/                    # 构建脚本、Docker/OrbStack 测试环境、release 脚本
├── tests/e2e/                 # OrbStack 集成测试脚本
└── .github/workflows/         # CI / Release
```

> `internal/` 不再使用；所有内部实现位于 `pkg/`。
> **插件实现（connectivity/stress-ng-cpu/stress-ng-mem/example，v0.5.0 起新增 iperf2）自 v0.3.0 起维护在独立 GitHub 仓库 `server-node-checker-plugins`**（ADR-014）：`plugins/<name>/` 源码 + `cmd/snc-plugin-<name>/` 入口（`pluginmain.Main`）+ `catalog.yaml` + `manifest.json` + `scripts/build-stress-ng.sh` + `.github/workflows/`（CI + `plugins-v*` Release + 手动工具发布 `tools-release.yml`）；本仓库保留插件 SDK/协议/宿主（`pkg/plugin`、`pkg/pluginrepo`）与主流程。主仓库不再编译任何内置检查插件，也不再内嵌工具清单。v0.5.0 的 `iperf2` 插件在 catalog 中声明 `pairwise: true`，其二进制支持 `server`/`client` 子命令。v0.5.1 增加 `Data.Findings` 协议扩展：外部插件可返回自身生成的 findings/判定（含 SKIP），宿主在非空时直接使用而不再按 criteria 规则求值；插件仓库 `plugins-v0.1.4` 新增 `amd-cpu`/`amd-memory`/`amd-numa`/`amd-iommu`、`sysdisk`、`datadisk`、`host-baseline`、`dmi`、`nic-link`、`ipmi`。v0.6.2 增加 `Data.Consistency` 协议扩展：每个节点采集完成后 runner 跨节点比较声明指标，追加 PASS/SKIP 的 `*_consistency` finding，并仅将偏离多数的少数节点（平票时全部节点）提升为 WARN。
> **场景（scenario + 默认 criteria）维护在独立 GitHub 仓库 `server-node-scenarios`**（D-22 / P-17），不放入本仓库、不内嵌进二进制；本仓库仅在 `tests/fixtures/scenarios/` 放测试用样例。

---

## 4. 核心领域模型与插件协议

### 4.1 插件协议（`pkg/plugin`，G2 冻结为 v1）

```go
package plugin

type Profile string // "fast" | "durable"

type Requirement struct {
    Tool       string   // 如 "stress-ng"
    MinVersion string   // 如 "0.15.0"
    Platforms  []string // "linux/amd64","linux/arm64"
}

type Progress struct {
    Percent  float64             // 0..100
    Message  string              // 如 "cpu stress running"
    Metrics  map[string]float64  // 即时指标（cpu_busy_percent 等）
    Evidence []Evidence          // 可选中间证据
}

type Env struct {
    Node     NodeRef        // 节点名、地址、角色
    Exec     Executor       // 远程/本地执行器（见 §6）
    Profile  Profile
    Duration time.Duration  // 本检查生效时长
    Options  map[string]any // 场景/CLI 传入的插件选项
    Report   func(Progress) // 进度回调（线程安全，写入 state）
    Logf     func(format string, args ...any)
}

type Data struct {            // Collect 输出
    Metrics  map[string]float64 // 如 cpu_busy_percent, compute_errors, cpu_cores
    Labels   map[string]string  // 如 cpu_model, stress_ng_version
    Evidence string             // 命令输出 / 证据文本
    Pairs    []PairResult       // 成对检查（v0.5.0 起为 iperf2）
    Findings []Finding          // 插件上报的 findings（v0.5.1）：非空时宿主直接使用
    Consistency []ConsistencyRule // 跨节点一致性规则（v0.6.2）：需要在节点间保持一致的指标
}

type ConsistencyRule struct { // v0.6.2 协议扩展
    Metric string // 需要在节点间比较收集值的指标键
    Label  string // 可选的人类可读名称，用于 finding 消息
}

type Finding struct {         // Analyze 输出（单条规则命中）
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

- `Descriptor` 包含：`Name`、`Category`（dmi/cpu/memory/sysdisk/datadisk/ethernet/rdma/network…）、`Version`、`Description`、`Requirements`、`Defaults map[Profile]ProfileSpec`（默认时长、默认选项、默认规则）、`Order`（检查顺序），以及自 v0.5.0 起的 `Pairwise bool`（声明该插件作为 runner 调度的成对检查来编排）。
- 注册：v0.1/v0.2 由 `cmd/snc/main.go` 空导入 `plugins/*` 经 `plugin.Register` 注册；v0.3.0 起插件实现迁至独立仓库，主仓库不注册任何内置插件，改由 `plugin.Provider` 从 `pkg/pluginrepo.Manager` 解析已下载的外部插件（场景引用的插件名必须在已登记插件仓库的 catalog 中）。
- 通用实现：`plugin.Base` 提供基于 `criteria.Rules` 的默认 `Analyze`/`Judge`，插件可只实现 `Collect`；需要特殊逻辑的插件可覆写 `Analyze`/`Judge`。自 v0.5.1 起，若 `Data.Findings` 非空，`Base.Analyze` 原样返回该列表（忽略 criteria；插件须为每个子项输出 finding，包括 PASS/SKIP），`Base.Judge` 取最差结论（全 SKIP => SKIP，PASS+SKIP 混合 => PASS）。
- 外部插件：`plugin.Provider`（`Get`/`List`）与 `plugin.BinaryProvider`（`Binary(platform) (Binary, bool)`）由 `pluginrepo.Manager` 实现；`cmd/snc-plugin-<name>` 通过 `pluginmain.Main(New)` 暴露 `describe`/`collect` 子命令，经 stdio NDJSON 协议 v1 与 `snc` 通信（§4.3）；自 v0.5.0 起插件二进制还接受 `server`/`client` 子命令，用于 runner 调度的成对检查（§6.4）。
- 判定汇总规则：`Judge` 返回检查项结论；严重级别优先级 `ERROR > FAIL > WARN > PASS`；当全部 findings 为 SKIP 时（如非 AMD 节点、可选工具缺失、无设备）为 SKIP，存在显式 PASS finding 时 PASS 胜过 SKIP。
- 一致性测试：`pkg/plugin/plugintest` 提供 `Conformance(t, plugin)`，验证 Descriptor 完整、Collect 可在超时内返回、Analyze/Judge 对空数据/缺指标行为正确、不 panic。

### 4.2 插件生命周期

```
Collect(ctx, env) ──► Data{Metrics, Labels, Evidence, Pairs?, Findings?}
        │  (长耗时；周期性 env.Report(Progress))
        ▼
Analyze(ctx, data, criteria) ──► []Finding（插件 Findings 直接返回，或每条规则一条）
        │
        ▼
Judge(ctx, findings, criteria) ──► Verdict
        │
        ▼
runner 汇总为 CheckResult（节点级 + 检查项级），写入 state
```

- 同一检查项在**所有节点并发**执行各自的 `Collect/Analyze/Judge`；检查项之间**串行**。
- 单节点失败不阻塞其他节点完成：等待全部节点返回或超时后汇总；任何节点 ERROR/FAIL 都会反映到检查项结论。
- ctx 取消：runner 取消检查 ctx → 插件停止子进程 → executor 发送 TERM/KILL 并清理；插件需保证 `Collect` 尊重 ctx。

### 4.3 插件仓库与外部插件分发（v0.3.0 增量，ADR-014）

**仓库与发布**

- 独立仓库 `server-node-checker-plugins` 维护插件源码、`catalog.yaml`、外部工具清单 `manifest.json` 与发布工作流；`connectivity`/`cpu`/`memory` 从主仓库迁入，逻辑保持不变。
- 插件以 `snc-plugin-<name>` 静态二进制发布（`CGO_ENABLED=0`，支持 `linux/amd64`、`linux/arm64`，模块依赖主仓库 SDK `github.com/taylor840326/server-node-checker`）。
- Release 规范：tag `plugins-v<version>`；资产包含全部插件的双架构静态二进制、`catalog.yaml`（或 manifest）与校验文件（`SHA256SUMS`/checksums，含 sha256、`protocolVersion`、`minSncVersion`）；官方仓库同样发布 connectivity/stress-ng-cpu/stress-ng-mem/example 全部插件二进制。主仓库 `.github/workflows/release.yml` 发布 `v*` tag 的 `snc`；插件仓库的发布工作流在 Release 后回填 `catalog.yaml` 的 `releaseTag`/资产 sha256 并提交到其 `main`。
- catalog（`apiVersion: snc/v1`、`kind: PluginCatalog`、`protocolVersion: 1`、`minSncVersion`、`releaseTag`、`plugins[]`）：每个插件含 `name/category/version/description/checks/order/defaults/requirements/platforms/assets/defaultCriteria`；`assets` 以平台为键（必须覆盖 linux/amd64、linux/arm64），每项为 `{file, url?, sha256}`（文件名为纯文件名，sha256 为 64 位小写十六进制）；解析使用严格 YAML（未知字段报错），协议版本与 `minSncVersion` 不兼容时显式报错拒绝。
- 工具清单 `manifest.json`（v0.4.0，ADR-015）：仓库根目录，schema 与旧主仓库版本一致（`schemaVersion: "1"`, `tools.<name>.{minVersion,repo,releaseTag,assets,sha256,apt,dnf,epel}`），v0.4.0 新增可选探测字段 `paths`（绝对路径候选，按序探测后回退 PATH）、`versionArgs`（默认 `--version`）、`versionPattern`（正则，优先取捕获组 1）。`plugins add/update --yes` 随 catalog 一并拉取（缺失允许，视为空；存在但非法则失败且不写部分文件），缓存到 `$XDG_DATA_HOME/snc/plugins/<repo>/manifest.json` 并登记 `type=plugin` 台账；`plugins remove` 删除缓存 catalog+manifest（插件二进制保留）。

**本地状态与命令**

- 注册表：`$XDG_CONFIG_HOME/snc/plugins/repos.yaml`（默认 `~/.config/snc/plugins/repos.yaml`；kind `PluginRepos`）；文件不存在时默认只有官方仓库 `official` → `github.com/taylor840326/server-node-checker-plugins`（branch `main`）；一旦存在则按文件内容生效（删除官方仓库会持久化）。
- 缓存/二进制：`$XDG_DATA_HOME/snc/plugins/<repo>/catalog.yaml` 与 `<repo>/<plugin>/<version>/<platform>/<file>`；不再支持 `SNC_PLUGIN_PATH`。同一本地用户共享仓库/缓存（不按 SSH 目标用户区分），不同用户由各自 HOME/XDG 隔离。
- `snc plugins add <owner/repo|URL|local-dir> [--name] [--branch] [--dry-run] [--yes] [--json]`：解析地址（GitHub 仓库或本地目录/file://）、拉取 catalog 并校验、下载缺失/变更的插件二进制（sha256 校验）、原子写入并登记台账（`type=plugin`）。实际下载必须 `--yes`；`--dry-run` 只拉取/校验 catalog 并输出计划不写文件；缺 `--yes` 打印计划并以退出码 2 拒绝。
- `snc plugins update [name...] [--dry-run] [--yes] [--json]`：刷新指定或全部仓库的 catalog/manifest/二进制，保留旧缓存直到本次写入全部校验通过；失败原子回滚本次变更并退出 2。
- `snc plugins remove <name>`：只删除注册表登记与 `catalog.yaml`/`manifest.json` 缓存，**不删除**已下载插件二进制/依赖，由 `snc clean`（默认含插件）或 `snc clean --plugins` 清理。
- `snc plugins list [--deps] [--json]`：输出插件名、版本、来源仓库名（`source`）、仓库地址（`repo`/`repoUrl`）、描述、checks 与依赖。
- 多仓库若提供同名插件 → 报错退出 2；场景引用的插件未安装/无对应平台 → 退出 2 并提示 `snc plugins update --yes` / `snc plugins list`。

**运行时协议 v1 与节点本地执行**

- 请求：`snc` 把 `plugin.Request{ProtocolVersion:1, Node, Profile, Duration, Options, RunID, IsControl}` JSON 编码为 base64，经环境变量 `SNC_REQUEST_B64` 传给插件进程；插件进程以 `describe`（打印描述）或 `collect`（执行采集）子命令运行。
- 事件：插件 stdout 逐行输出 NDJSON `plugin.Event`（`metric`/`label`/`evidence`/`log`/`result`/`error`）；`snc` 严格解析协议版本（不匹配报错退出 2），插件崩溃或输出非法 → 该检查项 ERROR（退出 2）。
- 节点本地：预检阶段 runner 按每个节点的目标平台选择对应的插件二进制（`Binary(platform)`），校验本地缓存 sha256；worker 节点经 `node.Executor.Copy` 分发到 `/tmp/snc-<version>-<runId>/plugins/<name>` 并再次校验 sha256；控制节点直接用本地缓存路径。插件进程在目标节点本地执行（插件内使用 `node.NewLocal` 执行压测命令/读取本地文件），不通过控制节点 RPC 代理远端执行；节点没有对应平台资产或二进制不可用 → 预检失败退出 2。
- 远端插件文件随 `/tmp/snc-<version>-<runId>` 目录在运行结束/中断时清理；本地产物（catalog/二进制）登记为 `artifacts.KindPlugin`，默认 `snc clean` 清理未修改且哈希一致的文件（修改过的保留，`--force` 才删）。

### 4.4 成对检查协议（v0.5.0，iperf2）

- 增量式协议扩展；现有 `describe`/`collect` 行为不变。`Request` 新增 `operation`（默认 `collect`，另有 `server`、`client`）与 `pair *PairTest`；事件新增 `ready`（服务端进程已绑定端口并开始监听）。
- SDK 类型（`pkg/plugin/pair.go`）：`PairNode{Name, Address, Role, Nics}`、`PairTest{Index, Total, NIC, ClientNIC, ServerNIC, Client, Server, ClientAddress, ServerAddress, Reverse, Port, Streams, DurationSec, BaselineMbps, BaselineNote, Command}`（含 `Source()`/`Target()`/`Direction()` 辅助方法）、`PairResult{NIC, ClientNIC, ServerNIC, From, To, Reverse, Client, Server, SumMbps, BaselineMbps, UtilizationPercent, ThresholdPercent, Verdict, Note}`、`PairPlan{PairMode, NICs, Tests, ThresholdPercent, Port, Streams, DurationSec}`、`PairServerHandle{WaitReady(ctx) error; Stop() error}`。
- 插件侧接口：`PairwiseExecutor{PlanPairwise(nodes, options, duration) (PairPlan, error); StartPairServer(ctx, env) (PairServerHandle, error); RunPairClient(ctx, env, test) (Data, error)}`；`PairServerPlugin{Base; Serve(ctx, env) error}` 与 `PairClientPlugin{Base; Client(ctx, env, test) (PairResult, error)}`；`pluginmain` 基于这些接口实现 `server`/`client` 子命令。
- `plugin.BuildFullMeshPlan(nodes, options, duration)` 校验并构建计划：v0.7.0 移除 `PairNode.Nics`，要求 `options.nics` 为 `{<node>: {<nic>: <IP 或 IP/CIDR>}}`；默认 `pairMode=same-device`、`port=5001`、`streams=32`、`thresholdPercent=90`、`mode=full-mesh-serial`。`options.nic` 作为废弃参数被拒绝；列表/字符串形式的 `options.nics`、未知/缺失节点、非映射的节点/NIC 值、空 NIC 名或空地址、非法 IP/CIDR 与回环地址均被拒绝。NIC 名支持 bond/VLAN/veth 形式；CIDR 默认 `/24`（IPv4）、`/64`（IPv6）。`same-device` 取已配置 NIC 名的并集并要求每个节点都有每个 NIC 的地址（缺失 NIC 或网段不一致报错）；`cross-device` 使用各节点已配置的 NIC，只生成客户端 NIC 名与服务端 NIC 名不同**且**网段不同的配对。非法端口/流数/阈值/pairMode/baselineMbps、少于 2 个节点以及 cross-device 无不同 NIC/不同网段配对均被拒绝。`same-device` 按 `nodes.yaml` 顺序为每个共享 NIC 生成 `i < j` 正向再反向测试；每个测试记录 `ClientNIC`/`ServerNIC`（`NIC` 为当前方向源 NIC）。命令为 `iperf -c <serverAddr> -B <clientAddr> -i 1 -t <sec> -P <streams> -p <port> -f m`，反向再加 `-R`。`DurationSec` 为检查时长向上取整到至少 1 秒。`baselineMbps`（标量或按 NIC 映射）覆盖发起端 ethtool 基线；显式 `PairTest.BaselineMbps` 优先级最高。`nodes.yaml` 中的 `nics` 由节点配置解析拒绝并提示迁移。
- `plugin.FindingsFromPairs` 将非 PASS 的成对结果转换为 findings（`metric: iperf2_pair`，expected 为 `>= <threshold>% of negotiated link speed`，保留 verdict/note）；指标 `pairs_total/passed/failed/skipped/error` 由 runner 上报。
- `plugin.ParseEthtoolSpeed` 解析 `Speed:` 行（`Mb/s`、`Gb/s`）；`ProbeEthtoolSpeed` 将 `name@ifN` 规范化为 `name`，并在字面名称失败时去掉 VLAN 后缀（`.3100`）回退探测父接口。缺失/`Unknown!`/非法值返回说明，并令 runner 以「待复测」备注 SKIP 该测试，而不是启动 iperf（除非配置了基线覆盖）。
- 外部插件宿主（`pkg/pluginrepo/pair.go`）：`ExternalPlugin.PlanPairwise` 要求 `Descriptor.Pairwise`，否则返回 `plugin.ErrNotPairwise`（runner 回退为常规逐节点采集）。以 `server`（请求 `operation=server`）启动插件二进制，等待 `ready` 事件，通过结束进程停止；每个客户端测试以 `client` 与编码后的 `PairTest` 启动二进制，解析 NDJSON 的 metrics/pairs/evidence 并返回 `Data`。

---

## 5. 状态模型、状态机与事件

### 5.1 状态机

```
Run:    pending ─► running ─► completed(verdict) | aborted
Check:  pending ─► running ─► passed | failed | warn | error | skipped
Node×Check: pending ─► running ─► passed | failed | warn | error | skipped
```

- `Run.status`：`running`（结束前）→ `passed` / `failed`（存在 FAIL）→ 异常时 `aborted`（退出码 2）。
- `Check.status`：节点级结论聚合；节点级 `error`（失联/无法执行）会使检查项为 `error`，运行总体视为不通过/异常由 runner 判定。
- `state.Run` 持有不可变快照生成器：每次更新 `seq++`，发布事件；订阅者（TUI、API SSE、report）读取快照。

### 5.2 状态快照（`GET /api/v1/status`，schemaVersion "1"）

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

- v0.5.0 新增（schema `status.schema.json`）：`nodes[].nics`（v0.7.0 起保留但始终为空，地址迁移到 `options.nics.<node>.<nic>`）；`checks[].thresholdPercent`、`checks[].nics`（计划测试的 NIC 名）、`checks[].pairs[]`（`PairInfo`：index、nic、clientNIC、serverNIC、from、to、reverse、client、server、state、sumMbps、baselineMbps、utilizationPercent、verdict、note、command）；成对检查按 NIC → 节点对 → 方向上报进度并列出全部配对行（排序 ERROR → FAIL → WARN → SKIP → PASS，失败/低带宽优先），节点结论反映参与健康度。
- 完整 schema（字段类型、必填项、枚举）在 G2 以 `docs/architecture/schemas/status.schema.json` 冻结。
- 状态更新频率：进度每 ≤1s 更新；采样指标每 2s（可配）；事件带 `seq` 单调递增。

### 5.3 事件（`GET /api/v1/events`，SSE）

```
event: state
id: 17
data: {"seq":17,"type":"check.progress","check":"cpu","node":"snc-02","progress":0.63,...}
```

- 事件类型：`run.started`、`check.started`、`check.progress`、`check.finished`、`run.finished`、`log`。
- 每 15s 发送 `: heartbeat` 注释行；客户端断线重连可用 `Last-Event-ID` 从 seq 续传（服务端保留最近 N 条事件环形缓冲）。前端同时提供轮询 `/api/v1/status` 作为降级。
- Basic Auth 凭据在浏览器端由登录后 `sessionStorage` 保存并置于 `Authorization` 头（fetch）；SSE 通过 fetch 流式读取（EventSource 不支持自定义头）。

### 5.4 持久化

- 运行目录（临时，可选 `--work-dir`）保存 `run.json` 快照（周期性原子写）与 `events.jsonl`，供报告生成与排障；进程退出后保留运行日志/报告，临时运行目录默认清理（`--keep-work-dir` 保留）。
- 远端节点上的 `snc` 副本与临时文件在结束时清理。

---

## 6. 多节点执行模型（`pkg/node`、`pkg/runner`）

### 6.1 节点解析

- 节点清单**只通过 `--config nodes.yaml` 提供**（D-32：`-N` 已去掉）；条目为 IP 或主机名，可选 `user@host` 形式（P-15），`name` 缺省取地址。
- 未给 `--config` 时：仅控制节点（本地单节点，D-32）。
- 控制节点自动加入清单（`role: control`）：清单中标记 `role: control` 的条目本地执行（LocalExecutor），未标记时自动把本机以 `hostname` 加入并去重。
- v0.5.0 新增按 NIC 地址：每个节点条目可定义 `nics: {eth0: 10.0.0.11, eth1: 10.1.0.11}`；NIC 名必须非空，值必须为合法 IP 或 IP/CIDR（CIDR 用于同网段/cross-device 配对判断；无前缀默认 IPv4 `/24`、IPv6 `/64`）。NIC 名支持 bond/VLAN/veth 形式（`bond0`、`eth0.3100`、`eth0@if7`）。启用 `iperf2` 时，控制节点必须显式配置可达地址（自动加入的 `127.0.0.1` 控制节点会被成对计划拒绝）。
- 校验：空清单、重复节点、非法地址、非法 NIC 名/地址 → 参数错误（退出码 2）。

### 6.2 Executor 抽象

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

- `LocalExecutor`：`os/exec` 直接运行（控制节点自身）。
- `SSHExecutor`：基于 `golang.org/x/crypto/ssh`；每个节点一条持久连接（复用），命令走新 session；支持 `SSH_AUTH_SOCK` agent 与 `--ssh-key`（默认尝试 `~/.ssh/id_ed25519`、`id_rsa`、`id_ecdsa`）；主机密钥校验默认 `accept-new`（首次记录到 `~/.ssh/known_hosts`，不一致即失败），可设 `strict`；`--ssh-user`（默认 root 或 `$USER`）、`--ssh-port`（默认 22）。**v1 不解析 `~/.ssh/config` 的 Host 别名**（作为已知限制记录；需要时用 `user@host` 与显式参数）。
- **sudo**（D-26）：非 root 用户执行时，`Executor` 在需要特权的命令前自动加 `sudo -n`；`RunOptions{Sudo: bool}` 明确标记。所有命令以 argv 形式传递，避免拼接 shell。
- **sudo 交互密码**（D-26）：预检先试 `sudo -n true`；失败且 stdin 为终端时，通过 TUI/终端提示输入密码（关闭回显、仅存进程内存；可选「对全部节点使用同一密码」）。凭据用 `sudo -S -p '' -v` 校验（密码经 SSH session stdin 传入，一次一行），缓存后（sudo 时间戳）后续特权命令仍用 `sudo -n` 执行；密码不进入 argv、环境变量、日志、报告或历史文件。非交互环境（无 TTY/CI）不提示，直接 FAIL 并提示配置 NOPASSWD。
- **分发**：预检通过后用 `Copy` 将当前可执行文件（或 `--binary` 指定）写入远端 `/tmp/snc-<version>-<runId>/snc`（目录 0700，文件 0755），并校验 sha256；`snc` 内 `--target` 指定节点时直接“发命令”即可（远程不重新编排）。
- **清理**：每个远端进程启动时使用独立进程组（`setsid` 或 `SysProcAttr` 等价实现）；取消时 `kill -TERM -<pgid>`，宽限 5s 后 `kill -KILL`；运行结束删除临时目录。`snc` 自身收到 SIGINT/SIGTERM 也执行同一清理流程。
- 断开处理：SSH 连接中断视为该节点检查 ERROR（不重连重试长时压测；仅对预检/短命令做有限重试）。

### 6.3 运行流程（顺序）

```
1. 解析参数 → 加载场景（内置/文件）→ 合并评判（插件默认 < 场景 < 用户）
2. 校验 --yes（压测类检查必需）；构建 RunPlan（节点、检查项、时长、命令、依赖）
3. 初始化 state、TUI（若 TTY）、API/Web（若 --web，启动前先鉴权配置）
4. Preflight 检查项（Node Connectivity） :
      a. 逐节点 SSH 密钥认证（失败 → 该项 FAIL，终止，退出码 2）
      b. root? 否则 sudo -n true；失败且 stdin 为 TTY → 提示输入 sudo 密码（掩码、仅内存、可复用到全部节点），
         经 `sudo -S -p '' -v`（密码走 SSH stdin）验证并缓存；非交互 → FAIL 并提示 NOPASSWD；
         验证失败 → FAIL，终止
      c. 分发 snc 并校验；控制节点本地校验
      d. 外部插件分发：按节点平台分发 `snc-plugin-*` 并校验 sha256（控制节点用本地缓存路径）；缺失/平台不支持 → 失败退出 2
      e. 依赖检测：缺失且未允许安装 → 失败并提示 `snc deps check/install`
5. 对每个启用的检查项（按场景顺序，串行）:
      a. state: check running（各节点 running）
      b. 若插件实现 PairwiseExecutor（iperf2）：构建 PairPlan；在所有节点并行启动成对服务端；等待 ready；探测发起端 ethtool 速率；按序串行运行有向客户端测试（nodes.yaml 顺序、正向+反向、按 NIC）；上报每对进度/指标；停止全部服务端；汇总成对 findings → 检查项结论
      c. 否则（CPU/内存/connectivity）：所有节点并发 plugin.Collect → Analyze → Judge（进度/指标/证据实时写入 state）
      d. 汇总节点结果 → 检查项状态；state: check finished
6. 汇总：全部 PASS/WARN → 退出码 0；存在 FAIL → 1；存在 ERROR/中断 → 2
7. 默认生成 Markdown 报告（`--report-format json` 时生成 JSON）、终端摘要；FAIL/ERROR 检查项同时立即向 stderr 输出失败行（TUI 退出后补打）；Web 保持（直到 Ctrl-C，提案 P-05）；退出
```

- 取消：SIGINT/SIGTERM → cancel ctx → 清理远端进程 → 写部分报告（含 cancelled 状态）→ 退出码 2。
- 压测期间 `--web` 与 TUI 并发安全读取快照。
- 退出码映射在 `pkg/report` 单点实现，TUI/Web 的「结论」与进程退出码来自同一 RunResult。

### 6.4 成对网络调度模型（v0.5.0 iperf2；RDMA 预留）

- **runner 中心化编排（方案 B，D-67）**：runner 掌握成对调度。iperf2 检查开始时，通过插件 `server` 操作在**所有节点并行**启动 `iperf -i1 -s` 服务端，等待各服务端 `ready` 事件（有界），探测发起端的 `ethtool <nic>` 协商速率（或使用配置的基线覆盖），然后**串行**运行计划中的有向测试（全局同一时刻仅一个客户端）。`same-device` 模式（默认）按 NIC、`i < j`、正向再反向；`cross-device` 模式（`pairMode: cross-device`）只生成不同 NIC + 不同网段的配对，每对正向再反向。所有服务端在整项检查期间保持存活，结束时停止（出错/中断时同样停止）。不使用协调端口；每个节点的 iperf 端口必须空闲，否则服务端启动失败并报错。
- **参与者与控制节点**：所有节点（含控制节点）均参与。由于自动加入的控制节点使用 `127.0.0.1`，启用 iperf2 时必须显式配置一个具有可达地址的 `role: control` 节点；每个被测节点都需要 `nics.<nic>` 地址（IP 或 IP/CIDR）。`same-device` 要求两节点 NIC 名与网段一致；`cross-device` 只配对不同 NIC 名且不同网段。节点少于 2 个或无有效配对属于配置错误（退出 2）。
- **超时与进度**：检查超时延长为 `sum(directed tests) × 每方向时长 + 启动/清理缓冲（每 NIC 约 3 分钟）`；进度按 NIC → 节点对 → 方向（done/total）上报，并显示已用/剩余时间与当前命令/基线。`--duration`/profile 时长即每方向时长；不设单独的时长参数。
- **NIC/基线/结论**：发起端协商速率（或显式 `baselineMbps`）为基线（Mb/s；Gb/s 自动换算）；利用率 = iperf SUM 带宽 / 基线 × 100；恰好等于 `thresholdPercent`（默认 90）通过；低于则 FAIL（其余测试仍全部执行）；`ethtool` Speed 非法/缺失且无基线覆盖 → SKIP 并附待复测备注；命令/超时/服务端错误 → ERROR。结果排序 ERROR → FAIL → WARN → SKIP → PASS（失败/低带宽优先）；节点结论反映参与健康度，已完成参与的节点即使某个配对失败仍为 PASS。
- **状态/报告/UI**：`checks[].pairs[]`（含 `clientNIC`/`serverNIC`）、`thresholdPercent` 与 `nics` 将矩阵带到报告、Web 控制台与 TUI（`IPERF2 RESULTS` 表）。v0.7.0 仅在 schema/报告中保留 `nodes[].nics` 以兼容旧数据，但始终为空；Web/TUI 隐藏节点 NIC 行，Markdown 显示 `-`。`snc check --check-param` 支持 JSON 对象/数组值（例如嵌套的 `options.nics` 映射）。RDMA 仍在未来版本中以同一成对框架预留。

---

## 7. 场景与评判

### 7.1 场景 YAML（独立场景仓库 `server-node-scenarios` 中的 `scenarios/example/scenario.yaml` 示例）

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
      plugin: connectivity          # 框架内置（SSH/sudo/分发）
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
    # iperf2（v0.5.0）：默认禁用；用 --check-param iperf2.enabled=true 启用
    - name: iperf2
      plugin: iperf2
      enabled: false
      profiles:
        fast:    { duration: 1m }
        durable: { duration: 5m }
      options:
        nics:                     # 节点 -> NIC -> 地址（IP 或 IP/CIDR），必填
          node-a: { eth0: 10.0.0.11, eth1: 10.1.0.11 }
          node-b: { eth0: 10.0.0.12, eth1: 10.1.0.12 }
        pairMode: same-device      # 或 cross-device
        port: 5001
        streams: 32
        thresholdPercent: 90
        mode: full-mesh-serial
    # rdma reserved: options.devices: {node-a: [mlx5_0], ...}
```

- 场景仓库结构：`catalog.yaml`（场景索引：name / version / description / minSncVersion / path）+ `scenarios/<name>/scenario.yaml` + `criteria-default.yaml` + `README.md` + `README.zh-CN.md`（详见 `cli-reference.zh-CN.md` §8）。默认仓库 `github.com/taylor840326/server-node-scenarios`，`SNC_SCENARIO_REPO` 可覆盖。
- 场景加载（无内置场景）：含 `/` 或 `.yaml` 视为文件路径；否则按顺序解析 `--scenario-dir` → `$SNC_SCENARIO_DIR` → `./scenarios` → `~/.config/snc/scenarios`（`snc scenarios pull` 默认目标）。加载后做 schema 校验（未知字段报错）与 `minSncVersion` 校验。
- **场景 → 插件 → 依赖**：场景 `checks[].plugin` 只引用插件名；插件（v0.3.0 起为已登记插件仓库 catalog 中的外部二进制，见 §4.3）通过 `Descriptor` 声明依赖；`snc deps check|install --scenario <name>` 即按此链推导依赖清单，`deps` 不区分 profile。
- `enabled: false` 的检查项在状态快照中**不出现**，避免误导进度与统计；计划项在文档/场景参考中说明。

### 7.2 评判 YAML（场景仓库中的 `scenarios/example/criteria-default.yaml` 示例）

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
      missing: error            # 必需指标缺失时判定 ERROR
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

### 7.3 规则引擎（`pkg/criteria`）

- 结构：`Criteria.Checks[checkID].Rules []Rule{Metric, Op, Value, Values, Severity, Message, Unit}`；操作符 `== != > >= < <= in not_in between`。
- 合并：起点是插件内置默认规则 → 场景 `criteria` 段覆盖（按 metric 键）→ 用户 `--criteria` 覆盖；每条结果 `RuleFrom` 记录来源；同一 metric 多规则按 severity 聚合。
- 判定：每条规则产生 Finding；聚合 `ERROR > FAIL > WARN > PASS`；未配置规则的指标仅记录不参与判定（除非插件自定义 Judge）。
- 缺失指标：`missing: error`（默认）；可设 `warn` / `ignore`。
- 规则引擎输出纯数据（`[]Finding`），报告与 UI 直接复用。

### 7.4 首版检查项定义（提案，需 hardware-engineer 在 OrbStack 实测验证后冻结）

| 检查项 | Collect | Analyze/Judge（默认规则） |
|---|---|---|
| connectivity | SSH 密钥认证 + sudo（免密 `sudo -n` 或交互密码 `sudo -S -v`）+ 分发校验（每节点） | 任一节点失败 → FAIL（运行终止） |
| cpu | 每节点：`stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout <dur>`；采样 `/proc/stat`；解析退出码/输出中的失败计数 | `exit_code == 0`；`compute_errors == 0`；`cpu_busy_percent >= 95`（WARN）；`duration_sec == expected` |
| memory | 每节点：`stress-ng --vm <workers> --vm-bytes <targetBytes> --vm-keep --vm-method all --metrics-brief --timeout <dur>`；`targetBytes = targetPercent% × MemTotal`，作为**所有 worker 的合计**传入（stress-ng 0.18.x 内部执行 `vm_bytes /= num_instances` 均分到各 worker）；默认 `targetPercent=80`（v0.1.2 由 90 下调，避免 OOM）；采样 `/proc/meminfo` 与 stress-ng 进程 RSS | `exit_code == 0`；`compute_errors == 0`；`peak_mem_percent >= 80`（默认 FAIL 阈值）；`oom_events == 0` |
| iperf2（v0.5.0；v1.6 扩展） | 所有节点运行 `iperf -i1 -s` 服务端（插件 `server` 操作）；串行运行客户端 `iperf -c <serverAddr> -B <clientAddr> -i 1 -t <dur> -P <streams> -p <port> -f m`，反向加 `-R`；`pairMode: same-device`（默认，同 NIC 同网段）或 `cross-device`（不同 NIC 且不同网段）；发起端以 `ethtool <nic>`（VLAN/veth 测父接口）或 `baselineMbps` 作基线；解析 iperf SUM 带宽 | SUM/基线 ≥ `thresholdPercent`（默认 90；恰好 90 通过）为 PASS；低于则 FAIL（其余测试继续）；`ethtool` Speed 非法/缺失且无基线覆盖时 SKIP（待复测备注）；命令/服务端/超时失败或配对非法/无配对为 ERROR；指标 pairs_total/passed/failed/skipped/error |

> 说明：`stress-ng` 的百分比语义、错误计数输出格式与退出码在不同版本间有差异，G3 先做版本探测与命令校准（预计 0.17/0.18 系列），并将校准结果写入插件默认 criteria 与文档。

---

## 8. 状态 API 与 Web（`pkg/api`、`pkg/web`）

### 8.1 HTTP 服务

- 启用：`--web`；默认监听 `127.0.0.1:8787`（`--web-addr` 可改）。`--web-addr 0.0.0.0:8787` 由用户显式承担暴露风险。
- 鉴权：HTTP Basic Auth；用户名 `--web-user`（默认 `admin`），密码 `--web-password` 或 `SNC_WEB_PASSWORD`，否则启动时生成随机密码（16 字符）并打印一次（不写入报告/日志文件）；比较使用 `subtle.ConstantTimeCompare`。`/api/v1/healthz` 免鉴权。
- 路由：
  - `GET /`、`GET /assets/*` — 内嵌静态单页
  - `GET /api/v1/status` — 快照
  - `GET /api/v1/events` — SSE 事件流
  - `GET /api/v1/healthz` — 存活
  - `GET /api/v1/report` — 结束后可下载 JSON 报告（可选，G2 定）
- 响应头：`Cache-Control: no-store`、`X-Content-Type-Options: nosniff`、`Content-Security-Policy: default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'`。
- 服务器优雅关闭：随 run 结束保持（直到 Ctrl-C）或 `--web-exit-on-finish`（G2 决定，默认按 P-05 保持）。

### 8.2 单页 Web（视觉基线：`design/demo/index.html`）

- 纯静态资源（HTML/CSS/JS，原生 ES 模块，无框架 CDN），由 `go:embed` 嵌入 `snc`；前端直接消费 `/api/v1/status` + `/api/v1/events`，**与 Demo 使用同一套数据结构与视觉语言**。
- 页面结构：
  - 顶栏：品牌、run 元信息（scenario、profile）、连接状态、导出 JSON；
  - 概览：总进度环、检查项完成数、节点在线数、计算错误数、已用/剩余时间；
  - 场景覆盖条：当前场景检查项（v1 启用 CPU/内存；计划项标记 Planned）；
  - 左侧节点卡片：节点名/地址/角色/CPU/内存/当前状态与进度；
  - 主区：检查项列表（方法、profile、节点、状态、耗时）+ 当前检查项详情（命令、进度条、指标块、每节点进度）；
  - 右栏：活动日志、运行信息；
  - 结束态：结论横幅（ALL CHECKS PASSED / FAILED / ERROR）、健康分、导出报告入口；
  - 登录：浏览器原生 Basic Auth 弹窗或页面内登录框（G2 定）。
- 可访问性：颜色不是唯一状态标识（图标 + 文案）；`prefers-reduced-motion` 降级；响应式（≥1280 三栏、<1100 两栏、<760 单栏）。
- Demo 中的数值为演示用模拟数据；交互（暂停、快进、模式切换、导出）仅用于评审视觉与信息架构，不代表最终功能范围。

### 8.3 TUI（`pkg/tui`）

- `bubbletea` + `lipgloss`；英文界面；多色状态（PASS 绿 / FAIL 红 / WARN 黄 / RUNNING 蓝青 / PENDING 灰）。
- 视图：Header（run/scenario/profile/时长）→ 总进度条 → 当前检查项（命令、进度、计时）→ 节点状态表 → 检查项结果表 → 底部事件/错误行。
- 按键：`q`/Ctrl-C 取消（需确认）、`l` 切换日志、`?` 帮助。非 TTY 环境：逐行纯文本输出（带状态前缀），保持可管道化。
- 与 Web/API 共用 `state` 事件订阅；TUI 不阻塞 runner。

---

## 9. 依赖管理与工具分发（`pkg/deps`）

### 9.1 依赖清单

- 插件通过 `Descriptor.Requirements` 声明工具（名称/最低版本/平台）；具体安装规格由插件所属仓库的 `manifest.json` 提供（v0.4.0 起，ADR-015）：工具名、版本、`repo`、`releaseTag`、`linux/amd64`/`linux/arm64` 的 GitHub Release 资产名、sha256、apt/dnf 包名、EPEL 要求，以及可选 `paths`/`versionArgs`/`versionPattern`。主仓库不再内嵌 `tools/manifest.json`。
- **依赖集合来源（D-23）**：`--scenario <name>` → 场景 YAML → `checks[]` 中 `enabled: true` 的项 → `plugin` 字段得到插件名列表 → 已登记插件仓库 catalog（默认官方仓库 `official`）→ 合并各插件声明的依赖（同名工具取最高最低版本）→ 在目标节点探测。未知插件或未知场景 → 退出 2 并提示 `snc plugins update --yes` 与 `snc plugins list`。v0.5.0 的 `iperf2` 插件贡献 `iperf >= 2.1.0` 与 `ethtool`；示例场景默认禁用 iperf2，因此仅启用时才纳入 `deps`。依赖与 `--profile` 无关，`deps` 不提供 `--profile`；`connectivity` 预检插件无外部依赖。
- **工具规格解析（D-60）**：`deps check|install` 与 `check --install-deps` 对每个工具依赖，从声明它的插件所属仓库的缓存 manifest 取规格（`deps.ToolResolver` 由 `pluginrepo.Manager` 实现）；若两个来源插件仓库对同一工具给出不同定义则退出 2 并指明仓库（一致则合并）；无 manifest 条目时仍可按 PATH 探测并回退 apt/dnf。
- 探测（D-62）：按 `paths` 顺序探测绝对路径（`versionArgs`，默认 `--version`；`versionPattern` 正则取版本，优先捕获组 1），未命中再按工具名查 PATH；可执行文件存在但版本无法解析且声明 `minVersion` 时状态 `unknown`，`deps install` 拒绝安装并报错（不覆盖已有可执行文件），`deps check` 计入 errors 退出 2；缓存每节点探测结果；`--json` 输出结构化结果（含 `path`）。
- 命令（节点范围同 `snc check`：`--config nodes.yaml` / 控制节点自动加入并去重；未给 `--config` 时仅控制节点；`deps` 不带 `--profile`，`install` 必须 `--yes`——D-32、D-35）：
  - `snc deps check --scenario example --config nodes.yaml`（只读；退出码 0/1/2）
  - `snc deps install --scenario example --config nodes.yaml --yes`（默认 `/usr/local/bin`，`--install-dir` 可改；`--dry-run` / `--force` / `--deps-source auto|github|apt|dnf`）

### 9.2 安装策略

```
1. 若所属插件仓库的 manifest.json 对该工具钉扎了适合 linux/<arch> 的 GitHub Release 资产（repo/releaseTag/assets/sha256 齐全）：
    下载 → 校验 sha256 → 解压（如压缩）→ 原子安装到 <install-dir>/<tool> → 版本校验
2. 否则（或 --source apt|dnf 强制）：按发行版回退
   Ubuntu: sudo env DEBIAN_FRONTEND=noninteractive HTTP_PROXY=... HTTPS_PROXY=... apt-get update? (默认不 update，可按需) && apt-get install -y <pkg>
   RHEL/CentOS/Rocky: 必要时 sudo ... dnf install -y epel-release；sudo ... dnf install -y <pkg>
3. 失败：清晰错误（网络/代理/包不存在/权限），不静默。
```

- 代理：Go 下载使用 `http.ProxyFromEnvironment`（读取 `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`，大小写兼容）；调用 apt/dnf 时显式把 `HTTP_PROXY`/`HTTPS_PROXY`/`http_proxy`/`https_proxy`/`NO_PROXY` 通过 `sudo env KEY=VALUE ...` 传入（避免 sudo 清环境）。
- 安全：sha256 必校验；下载走 HTTPS；临时文件 0600/0700；原子替换；打印将执行的命令；`--dry-run` 仅打印；`--force` 重装。
- 版本策略：manifest 固定版本；`snc deps install` 默认不升级已满足最低版本的节点安装；版本状态 `unknown` 时拒绝安装。
- 安全/来源：工具资产只支持 GitHub Release 下载（`https://github.com/<repo>/releases/download/<releaseTag>/<asset>`）；私有仓库沿用 `GITHUB_TOKEN`/`tokenEnv`；本地插件仓库 fixture 缓存 manifest 但不支持 `file://` 工具下载（D-63）。
- 默认路径：`/usr/local/bin`（D-12 用户要求）。

### 9.3 工具构建与 GitHub 托管

- 仓库 `server-node-checker`（GitHub 账号 `taylor840326`）：
  - `ci.yml`：`golangci-lint`、`go test ./... -race`、`go build`（linux/amd64、linux/arm64，`CGO_ENABLED=0`）、schema 校验、前端资源构建检查。
  - `release.yml`：tag `v*` 触发，构建 `snc-linux-amd64`、`snc-linux-arm64`，生成 `SHA256SUMS`，创建带双语发布说明的 GitHub Release。
  - 插件仓库 `server-node-checker-plugins` 托管手动触发的工具工作流（GitHub 托管 runner：`ubuntu-latest`、`ubuntu-24.04-arm`）：`tools-release.yml` 构建静态 `stress-ng`（`scripts/build-stress-ng.sh`）并发布 `tools-stress-ng-<ver>`（资产 `stress-ng-linux-{amd64,arm64}` + `SHA256SUMS`）；`tools-release-iperf2-ethtool.yml` 构建静态 iperf2 与 ethtool（`scripts/build-iperf2.sh`、`scripts/build-ethtool.sh`），分别发布 `tools-iperf2-<ver>`（资产 `iperf2-linux-{amd64,arm64}`）与 `tools-ethtool-<ver>`（资产 `ethtool-linux-{amd64,arm64}`）并附带 `SHA256SUMS`，校验静态链接、版本与回环可用性，并回填该仓库根目录 `manifest.json` 的 `releaseTag`/assets/sha256。`snc` 对 iperf/ethtool 优先使用这些静态资产，不可用时回退 apt/dnf；主仓库旧 `tools-stress-ng-0.18.07` Release 保留只读用于兼容 v0.3.0 二进制（D-61）。
- arm64 runner：GitHub 托管 `ubuntu-24.04-arm` 可用性在 G2 前验证；若不可用，用 `ubuntu-latest` 交叉编译（必要时 QEMU 验证）。
- stress-ng 静态构建风险：需在容器内静态链接（musl 或 glibc-static），逐项裁剪可选库；若受限，则工具发布仅提供 x86_64 静态包，arm64 走 apt/dnf（Ubuntu arm64 官方源有 stress-ng）。该风险登记见 §13。

---

## 10. 安全设计

| 面向 | 措施 |
|---|---|
| SSH | 仅公钥认证；主机密钥校验（`accept-new`/`strict`）；不复用用户明文密码；不修改用户 SSH 配置 |
| 权限 | 预检显式验证 `sudo -n`（或交互输入密码后 `sudo -S -p '' -v` 验证并缓存）；最小特权（仅压测/安装命令用 sudo）；不以 root 身份运行 `snc` 本身也可（root 直接执行） |
| sudo 密码（D-26） | 仅存进程内存；经 SSH stdin 传给 `sudo -S -p ''`；关闭回显；不写入 argv / 环境变量 / 日志 / 报告 / 历史；非交互环境不回退；不使用命令行参数传密码 |
| 命令执行 | argv 数组传参，不拼接 shell 字符串；远端临时目录 0700；二进制 sha256 校验 |
| 外部工具清单（v0.4.0） | 清单随插件仓库拉取并校验（`manifest.json`）；资产只允许 GitHub Release 下载，校验 repo/releaseTag/资产名/64 位小写 sha256；无内嵌清单回退；本地仓库不支持 file:// 工具下载；私有仓库 token 只用于下载且不落盘 |
| Web/API | 默认 127.0.0.1；Basic Auth 常量时间比较；安全响应头；无外链资源；密码不写日志/报告 |
| 数据 | 报告不含密码/密钥；日志脱敏；崩溃不泄漏环境变量 |
| 误操作 | 压测需 `--yes`；v1 不写盘；默认保守参数；Ctrl-C 清理远端进程 |
| 清理（FR-16） | 仅删除台账登记且校验通过的本工具产物（含插件二进制/catalog）；路径黑名单/家目录敏感目录防护、不删符号链接；修改过的文件保留（`--force` 才删）、生成前已存在文件永不自动删；系统包与 `known_hosts` 永不清理；删除需 `--yes`（缺省打印计划退出 2） |
| 供应链 | 工具资产 sha256 固定；GitHub Release 资产来源唯一；CI 权限最小化（`permissions` 显式）；插件下载与节点分发双重 sha256 校验，catalog 严格校验协议/最低版本/平台/哈希；私有仓库 token 仅下载时使用、不传给插件 |
| 插件（v0.3.0） | 插件二进制为独立仓库 Release 资产，`plugins add/update` 必须 `--yes`；`plugins remove` 只删登记与 catalog，不删已下载二进制；插件在目标节点以本地静态二进制运行，经 `SNC_REQUEST_B64` 传请求、stdout NDJSON 回传事件；不向插件暴露 SSH 密钥/sudo 密码/令牌；插件输出严格校验（非法输出/崩溃 → ERROR 退出 2） |

- v0.5.0 成对执行：iperf/ethtool 命令以 argv 传递（不拼接 shell）；`ethtool` 需要时经 sudo 运行且只读取速率；iperf 服务端仅在检查期间绑定配置端口，结束/出错/中断时停止；显式控制节点/NIC 地址校验可防止误走回环流量；不引入协调端口或新守护进程。

### 10.1 生成物台账与 `snc clean`（v0.2.0 增量，ADR-013）

- **台账**：`pkg/artifacts` 维护 `$XDG_STATE_HOME/snc/artifacts.json`（默认 `~/.local/state/snc/artifacts.json`），schema `{schemaVersion:"1", entries:[...]}`；条目字段 `type(report|log|scenario|remote-dir|tool) / path / root / node / address / user / port / local / runId / createdAt / sha256 / size / existedBefore`。每次写入/追加/拉取/安装后 upsert（同 `type+path+node` 键，保留首次 `createdAt`）；本地文件记录写完后的 sha256，远端条目记录二进制 sha256 或空；文件锁防并发写。
- **登记点**：
  - `pkg/app`：`check` 的 Markdown/JSON 报告（`--output` 解析后的真实路径；v1.6 起默认 Markdown）与 `--log-file` 日志（写前记录是否已存在 → `existedBefore`）；
  - `snc scenarios pull`：`catalog.yaml` 与各场景文件（`root` 为场景目录）；
  - `pkg/deps/install.go`：GitHub 资产路径新安装 → `InstallAction{Path, ExistedBefore}`；`app.DepsInstall` 与 `runner` 预检安装成功后登记 `tool`（仅 `existedBefore=false` 登记；apt/dnf 不登记，永不卸载）；
  - `pkg/runner`：worker 分发目录 `/tmp/snc-<version>-<runId>`（成功后登记 `remote-dir`，正常结束/中断清理成功即移除条目；失败保留供下次 `clean --remote`）。
- **`snc clean`（`pkg/app/clean.go`）**：
  - 默认类别 = reports+logs+scenarios+plugins+temp（D-54）；`--plugins` 可单独指定或随默认清理；`--tools` 显式；`--remote` 需要 `--config` 且仅在 `--remote` 时接受 `--config`；`--reports/--logs/--scenarios/--plugins/--temp` 可单选。
  - 删除前校验：路径安全（拒绝 `/`、家目录本身与 `~/.ssh`/`~/.gnupg`、系统目录 `/etc` `/usr` `/var` `/opt` `/boot` 等；`os.TempDir()` 与家目录下普通子路径允许；不删符号链接）、文件 sha256（不一致 → `kept modified`，`--force` 才删）、`existedBefore` 永不删；场景目录变空才回收（最多到 `~/.config/snc`）；工具 sha256 一致才删（本地先普通 `rm`，失败再 sudo；远端同）；远端目录严格匹配 `/tmp/snc-<version>-<runId>` 且经进程使用检查，活跃/不可判定跳过。
  - 旧产物扫描（无台账）：当前目录 `snc-*.md` 且带 `<!-- snc-report schema=1 run=... -->` 标记，或 `snc-*.json` 且 `tool.name=="server-node-checker"`；默认场景目录 `catalog.yaml` 可解析且 `name`/`version` 匹配；默认临时目录严格命名旧目录/临时文件（需过 mtime/in-use 检查）。
  - 输出：文本 + `--json {schemaVersion:"1",dryRun,removed,kept,errors,summary:{removed,kept,errors}}`；退出码 0 全部成功/无可清、1 有保留/失败、2 用法或执行错误；缺 `--yes` 打印计划后退出 2；台账清空后删除台账文件及空目录。

---

## 11. 错误处理、日志与退出码

- 错误分层：
  - **Usage/Config**：参数、场景/criteria 解析失败 → 退出码 2，立即退出并打印用法提示；
  - **Preflight**：SSH 认证、sudo、分发、依赖缺失 → 检查项 FAIL/ERROR，终止，退出码 2；
  - **Check**：插件返回 FAIL（不通过）→ 退出码 1；返回 error（执行异常/失联/超时）→ 退出码 2；
  - **Interrupt**：SIGINT/SIGTERM → 清理后写部分报告，退出码 2（或 130，G2 定）；
- 日志：结构化（zerolog/slog 可选，倾向 `log/slog` 标准库减少依赖）；`--log-file` 可选；终端日志与 TUI 分离（TUI 打开时日志写文件/事件流，不破坏界面）。
- 错误信息要求：指出节点、命令、原因、建议动作（例如缺少 stress-ng 时给出 `snc deps install ...` 与 `--install-deps --yes` 提示）。
- 所有返回错误都带上下文（`fmt.Errorf("node %s: %w", ...)`）；不 panic（插件 panic 在 runner 中 recover 并转为 ERROR）。
- 清理命令 `snc clean`：0 全部删除成功或无可清理项；1 存在保留（修改/不安全路径/活跃等）或删除失败；2 用法错误（缺 `--yes`、`--remote` 缺 `--config`）或 SSH/配置错误。
- 插件仓库命令：`plugins add/update/remove/list` 0 成功；`plugins add/update/remove` 1 仓库不存在/重复登记/未知插件；2 用法错误（含 `add`/`update` 缺 `--yes`）、网络/下载/sha256 校验失败、catalog 非法或协议/版本不兼容。`check`/`deps` 引用未知插件或插件缺平台资产 → 2。

---

## 12. 测试策略

| 层级 | 方式 | 覆盖 |
|---|---|---|
| 单元测试 | `go test ./...`；纯 Go，无外部工具 | criteria 规则引擎（操作符/合并/缺失）、scenario/criteria 解析与校验、state 快照与事件、plugin Conformance、report schema 与退出码、deps 版本解析、node argv 构造/sudo 前缀 |
| 结果解析测试 | 固定样本 stdout/stderr（stress-ng 不同版本输出） | 错误计数解析、metrics 解析 |
| HTTP 测试 | `httptest` | Basic Auth 401/200、状态快照、SSE 事件、安全头 |
| 前端测试 | 构建期 schema 校验（demo 与 status schema 对齐）；手工浏览器验证 | 登录、实时刷新、结束态、响应式 |
| 集成（OrbStack） | `tests/e2e/` 脚本：创建 2–3 台 Linux 机器（Ubuntu 22.04/24.04/26.04、Rocky/CentOS 视情况），配置免密 SSH + sudo（含一台普通用户 sudo 需密码的节点），运行缩短时长（分钟级）的真实 `snc check` | SSH 预检（成功/失败/交互密码）、二进制分发、多节点 CPU/内存检查、取消清理、Web/API、依赖安装（apt）、退出码 |
| CI | GitHub Actions | lint、单测（含 race）、交叉编译 amd64/arm64、schema 校验、e2e 单节点（ubuntu-latest） |
| 发布验证 | 下载 Release 资产、sha256 校验、`file` 检查静态链接 | 双架构 |
| 清理验证 | 单元测试 + OrbStack e2e | 台账读写/损坏/锁、路径防护、修改文件保留与 `--force`、`existedBefore` 永不删、旧产物扫描、JSON/退出码；本地报告/日志/场景/插件/工具清理与双节点远端目录清理 |
| 插件仓库验证 | 单元测试 + 独立插件仓库 CI + OrbStack e2e（本地插件仓库 fixture） | 注册表默认/增删、catalog 校验（协议/平台/sha256）、`plugins add/update/remove/list`、`--yes` 确认、多仓库冲突、节点本地分发与 sha256 校验、外部 connectivity/cpu/memory 在单/多节点执行、`clean` 默认清理插件 |
| iperf2 / v1.6 验证（工作区） | 单元测试（`pkg/plugin/ethtool_test.go`、`pkg/plugin/pair_test.go`、`pkg/runner/pair_cross_test.go`、`pkg/report/report_test.go`、`pkg/app/clean_test.go`、`pkg/cli/cli_test.go`）+ 插件测试（`server-node-checker-plugins/plugins/iperf2/iperf2_test.go`） | Markdown 默认报告/JSON 格式参数/clean marker、stderr 失败行/TUI 补打/quiet、NIC 名称格式与 CIDR 解析、cross-device 配对矩阵与校验、baselineMbps 覆盖、ethtool 父接口回退 |

- 测试替身：`node.Executor` 的 fake（可注入延时、输出、失败、ctx 取消）用于框架/插件单测；stress-ng 通过真实工具在 e2e 验证。
- 覆盖率目标：核心包 ≥ 70%（提案 P-12）。
- 24h 档：通过超时缩短的同一代码路径验证；真实 24h 在交付说明中标注「未验证/待真机」。

---

## 13. 风险登记

| 编号 | 风险 | 影响 | 缓解 |
|---|---|---|---|
| R-01 | stress-ng 的静态构建（musl/glibc）依赖裁剪复杂，arm64 静态包可能失败 | 依赖安装链受限 | 优先验证；失败则工具仓仅发布可用架构，其余走 apt/dnf（Ubuntu/RHEL 官方源均有） |
| R-02 | stress-ng 内存 80% 语义与多 worker 叠加导致 OOM | 节点异常/误判 | G3 在 OrbStack 实测校准命令与 worker 数；v0.1.2 将默认目标/阈值由 90% 下调至 80% 保留内核余量；OOM 事件监控作为判定证据 |
| R-03 | 「计算错误」的判定依赖 stress-ng 输出格式，不同版本不一致 | 误判 | 版本探测 + 样本解析测试 + 插件声明最低版本；证据原始输出存档 |
| R-04 | 普通用户 `sudo` 需要密码（非 NOPASSWD） | 交互式运行可继续；非交互环境预检失败 | 交互密码输入（掩码、仅内存、可复用全部节点、经 stdin `sudo -S` 传递）；非交互环境给出配置 NOPASSWD 提示；e2e 覆盖交互成功与失败路径（D-26） |
| R-05 | 24h 长时运行中的 SSH 抖动 | 节点 ERROR | 重连只用于状态查询；压测连接断则标 ERROR（不误判 PASS）；结论与证据可追溯 |
| R-06 | 新发行版（Ubuntu 26.04、RHEL 10）上的包名/EPEL 可用性变化 | 安装失败 | 依赖安装做运行时探测与提示；e2e 矩阵覆盖；文档列出已知源 |
| R-07 | 本机 OrbStack 为 arm64，amd64 集成验证需 QEMU 或 CI | 验证不完整 | 逻辑单测与交叉编译全覆盖；amd64 e2e 交给 GitHub Actions |
| R-08 | GitHub 托管 arm64 runner 可用性/配额 | 构建失败 | G2 前验证；备选交叉编译 |
| R-09 | 纯 Go SSH 不解析 `~/.ssh/config`，与用户习惯不一致 | 易用性 | 提供 `--ssh-user/--ssh-key/--ssh-port` 与 `user@host`；文档说明；后续版本可解析 config |
| R-10 | Web Basic Auth 在明文 HTTP 下仅适合本机/可信网络 | 安全 | 默认仅 127.0.0.1；文档警告远程暴露需自行加 TLS 反代 |
| R-11 | 24h 实时进度/SSE 长连接与浏览器内存 | 前端稳定性 | 事件环形缓冲、快照轮询降级、前端只保留最近 N 条日志 |
| R-12 | 多节点 sudo 密码不同 / 密码输入在非交互会话中不可用 | 预检失败 | 提示逐节点输入或配置 NOPASSWD；非交互环境明确报错 |
| R-13 | `snc clean` 误删用户文件/系统文件 | 数据丢失 | 台账 + sha256 校验、`existedBefore` 永不删、修改保留（`--force` 才删）、路径黑名单/家目录敏感目录拒绝、不删符号链接、apt/dnf 与 `known_hosts` 永不触碰、`--yes` 确认 + dry-run；e2e/单测覆盖 |
| R-14 | 外部插件供应链/兼容性风险（被篡改的插件二进制、协议版本漂移、平台缺资产、仓库不可达） | 检查结果不可信或运行失败 | 下载与节点分发均校验 sha256；catalog 严格校验 `protocolVersion`/`minSncVersion`/平台/哈希；多仓库同名冲突报错；`add/update` 原子写入并保留旧缓存；需要 `--yes`；插件发布为独立仓库 CI + 校验和 |

---

## 14. 里程碑与阶段产出

| 阶段 | 产出 | 状态 |
|---|---|---|
| G0 需求确认 | 需求分析（本仓库 `docs/product/requirements-analysis.zh-CN.md` v0.4）+ 前端 Demo + 用户确认 | **已完成**（§10 确认记录） |
| G1 架构评审 | 本文档 + ADR + 风险登记 + 用户确认 | **已完成**（§15 确认记录） |
| G2 契约冻结 | CLI 契约（`docs/architecture/cli-reference.zh-CN.md` v1.0 冻结）、插件协议 v1、场景/评判 schema、状态/API schema（`docs/architecture/schemas/status.schema.json`）、错误码/退出码 | **已完成** |
| G3 实现 | `pkg/` 框架、连接性/CPU/内存插件、TUI、API/Web、deps、报告、单测、缩短版 e2e | **已完成**（`cmd/snc` 单二进制，Linux amd64/arm64） |
| G4 QA 签发 | 测试报告、覆盖率、单节点/双节点 e2e 记录、未验证项清单 | **已完成**（`docs/qa/test-report.md`） |
| G5 发布 | GitHub 仓库创建与推送、CI/Release、工具静态资产与校验和、场景仓库、README/使用文档 | **已完成**（CI/Release 见 Actions；`server-node-scenarios` 提交 `87c9611`） |
| 增量 v0.2.0（`snc clean`） | 需求/架构/CLI 增量确认（D-38~D-46）、`pkg/artifacts` 台账、`snc clean` 实现与单测、本地+双节点 e2e、CI/Release | **已完成**（G2 增量契约 = cli-reference v1.1） |
| 增量 v0.3.0（外部插件仓库） | 需求/架构/CLI 增量确认（D-47~D-58）、主仓库插件拆分与 SDK 协议 v1、`pkg/pluginrepo`、`snc plugins add/update/remove/list`、独立仓库 `server-node-checker-plugins` + `plugins-v*` Release、clean 默认含插件、单测与本地+双节点 e2e、CI/Release | **已完成**（G2 增量契约 = cli-reference v1.2） |
| 增量 v0.4.0（工具清单迁入插件仓库） | 需求/架构/CLI 增量确认（D-59~D-65）、`plugins add/update` 拉取/校验/缓存 manifest、`pkg/deps` 改为按插件来源仓库解析工具并扩展 `paths`/`versionArgs`/`versionPattern`/`unknown`、删除主仓库 `tools/` 与工具发布工作流、插件仓库新增 `manifest.json` + `tools-release.yml` + `tools-stress-ng-0.18.07` Release、单测与 e2e、CI/Release | **已完成**（G2 增量契约 = cli-reference v1.3） |
| 增量 v0.5.0（以太网 iperf2 全互连检查） | 需求/架构/CLI 增量确认（D-67~D-70）、插件协议/SDK 成对扩展、runner 中心化编排（服务端、串行配对、进度、超时）、`pkg/plugin/ethtool.go`/`pair.go`、节点 `nics` 配置、Web/TUI 配对结果视图、插件仓库 `iperf2` 插件 + `plugins-v0.1.3` Release、场景仓库示例 1.0.2（`iperf2` 默认禁用）+ v1.0.1 Release、单测与 e2e、CI/Release | **已完成**（G2 增量契约 = cli-reference v1.4） |

> 关键决策记录（ADR 摘要，G2 前补全编号与正文）：
> - ADR-001：`pkg/` 替代 `internal/`（用户要求 D-01）。
> - ADR-002：插件编译期注册进单二进制 + 公开协议（D-07）。
> - ADR-003：纯 Go SSH（`x/crypto/ssh`）而非调用系统 ssh，换取静态单二进制与可控清理；代价是不解析 `~/.ssh/config`。
> - ADR-004：控制节点通过 SSH 编排，自身走 LocalExecutor（D-08/D-09）。
> - ADR-005：运行状态以不可变快照 + 单调事件流对外（TUI/API/Web 共用）。
> - ADR-006：评判采用「声明式规则引擎 + 插件可选自定义 Judge」，规则来源可追溯。
> - ADR-007：依赖安装优先级「GitHub 预编译静态资产 → apt → dnf(EPEL)」。
> - ADR-008：TUI 用 bubbletea/lipgloss；Web 用原生静态资源 + go:embed，无前端构建链也可维护。
> - ADR-009：场景（含默认 criteria）维护在独立 GitHub 仓库 `server-node-scenarios`，`snc` 不内嵌场景，按搜索路径 / `scenarios pull` 获取（D-22）。
> - ADR-010：`deps check|install` 以 `--scenario` 为入口，由场景的启用检查项 → 插件名 → 插件声明的依赖推导工具清单（D-23）。
> - ADR-011：普通用户支持 sudo 交互密码（D-26）：密码仅存内存，经 SSH stdin 交给 `sudo -S -p '' -v` 验证并缓存，后续用 `sudo -n`；非交互环境不提示、直接 FAIL（原「不支持交互密码」提案作废）。
> - ADR-012：节点清单只通过 `--config nodes.yaml` 提供（去掉 `-N`，D-32）；时长统一只用 `--duration`（D-34）；场景仓库公开并内置 pull/show（D-33）。
> - ADR-013：新增本地生成物台账（`pkg/artifacts`）与 `snc clean`；只删可追溯且校验通过的本工具产物（sha256 + 路径安全 + `existedBefore`），系统包/`known_hosts` 永不清理；满足「清理本工具生成的任何文件且不破坏系统环境」（D-38~D-46）。
> - ADR-015：外部工具清单（`manifest.json`）随插件仓库分发与缓存，工具解析按声明插件所属仓库（冲突报错），主仓库删除内嵌清单与工具发布工作流，仅保留旧 Release 兼容 v0.3.0；探测支持 `paths`/`versionArgs`/`versionPattern` 与 `unknown` 状态（D-59~D-65）。
> - ADR-016：成对网络检查由 runner 集中调度（方案 B），而非插件侧协调器：runner 在所有节点并行启动服务端，按 `nodes.yaml` 顺序串行运行有向客户端测试（每个 NIC 先正向再反向），最后停止服务端；插件二进制暴露 `server`/`client` 操作并通过 `ready` 事件报告就绪；不引入协调端口。这样调度/进度/超时/状态集中在一处，同一框架也可承载未来的成对检查。
> - ADR-017：v0.5.0 以太网检查命名为 `iperf2`；默认 `nic=eth0`（或 `nics`）、端口 5001、`-P 32`、仅 TCP、`thresholdPercent=90`，以发起端 ethtool 协商速率为基线；速率非法/缺失 SKIP 并附待复测备注，低于阈值 FAIL 且全部测试继续，结果失败/低带宽优先排序；控制节点必须显式配置可达地址，且每个节点必须提供 `nics` 地址；工具依赖为 `iperf >= 2.1.0` 与 `ethtool`。
> - ADR-014：`plugins` 实现拆分为独立仓库 `server-node-checker-plugins`，插件以预编译静态二进制 + 协议 v1（stdio NDJSON，`SNC_REQUEST_B64`）发布到其 `plugins-v*` Release；`snc plugins add/update/remove/list` 管理插件仓库（默认官方仓库 `official`，注册表 `~/.config/snc/plugins/repos.yaml`，缓存 `~/.local/share/snc/plugins/`），插件在目标节点本地分发执行并双重校验 sha256；`remove` 不级联删除二进制（由 `snc clean` 默认清理），下载/更新需 `--yes`（D-47~D-58）。
> - ADR-018（v1.6 工作区）：`snc check` 报告默认 Markdown，并通过 `--report-format markdown|json` 保留 JSON；两种格式字段完整；Markdown 文件带 HTML marker 供 `snc clean` 旧产物扫描；每个 FAIL/ERROR 检查项立即向 stderr 输出失败行并在 TUI 退出后补打（不受 `--quiet` 影响）；iperf2 接受 bond/VLAN/veth 网卡名与带 CIDR 的节点 NIC 地址，支持可选 `baselineMbps` 和 `pairMode: same-device|cross-device`（默认 same-device：同 NIC 同网段；cross-device：不同 NIC 且不同网段），每个配对记录 `clientNIC`/`serverNIC`。

---

## 15. 待评审确认项（架构层面）

**用户 2026-12-25 回复「没有问题」**，以下 1~7 项按本文档方案通过（G1 通过）：

1. 插件协议接口形态（`Descriptor/Collect/Analyze/Judge`、`Progress`、`Env`）按本文档执行；v1 不提供插件自定义 CLI 参数。
2. 接受「纯 Go SSH，不解析 `~/.ssh/config`」（R-09）。
3. 状态快照/事件 schema 与 `/api/v1/*` 路由（`/status`、`/events`、`/healthz`）按本文档执行；不新增 `GET /api/v1/report`。
4. 场景/评判 YAML 结构与规则优先级按本文档执行（场景改由独立仓库维护，D-22）。
5. 依赖缺失默认报错 + `--install-deps --yes`、「GitHub 资产 → apt → dnf」顺序认可。
6. 仓库 `server-node-checker` 同时承载源码与工具 Release 资产按提案执行。
7. Demo 的视觉与信息架构无需在 G2 前调整。

**并入的变更**：普通用户 sudo 交互密码（D-26，见 §5、§10、R-04、R-12、ADR-011）。

**第二轮 CLI 确认（全部通过，详见需求分析 §10.2）**：

8. 场景仓库 `server-node-scenarios` 为**公开**仓库；**内置** `scenarios list --remote` / `pull` / `show`（D-33）。
9. 节点清单**只保留 `--config nodes.yaml`**，**去掉 `-N`**；未给节点来源时默认只查控制节点（D-32）。
10. 时长**统一只用 `--duration`**（无按项时长覆盖）；`deps` 不带 `--profile`；`deps install` 需要 `--yes`；`check --install-deps` 保留（D-34、D-35）。
11. ♦ 建议项未逐项否决 → 按保留处理（D-36）。
12. 用户未单独表态、按提案执行：Go module `github.com/taylor840326/server-node-checker`、Apache-2.0；工具 Release 资产与源码同仓库；P-02/P-03 命令与判定细节（D-37）。

**第三轮增量确认（`snc clean`，2026-12-25，详见需求分析 §10.3）**：

13. 仅提供 `snc clean`；默认本地范围，`--remote` 需 `--config` + SSH，`--tools` 显式；apt/dnf 包与 `known_hosts` 永不清理（D-38、D-39）。
14. 接受台账 + 内容校验安全扫描处理旧产物；修改过的文件默认保留、`--force` 可删已登记条目；工具仅删 snc 新装且未变二进制；拉取场景只删未改动文件（D-40~D-43）。
15. 删除需 `--yes`，缺 `--yes` 打印计划退出 2；台账位于 `$XDG_STATE_HOME/snc/artifacts.json`，空则删；退出码 0/1/2（D-44~D-46）。

> CLI 契约冻结版本：`cli-reference.zh-CN.md` **v1.4**（v1.0 + `snc clean` 增量 + 外部插件仓库增量 + 工具清单迁入插件仓库增量 + 以太网 iperf2 检查增量）。

**第四轮增量确认（外部插件仓库，2026-12-25，详见需求分析 §10.4）**：

16. 插件源码拆到独立仓库 `server-node-checker-plugins`，插件协议 v1（预编译静态二进制），connectivity/cpu/memory 逻辑不变；默认官方仓库 `official` 预置，支持添加私有/定制仓库（D-47~D-50）。
17. 插件二进制分发到每个目标节点本地运行（按节点平台分发 + sha256 校验）；`plugins add/update` 下载需 `--yes`，`--dry-run` 预览；`plugins remove` 只删仓库登记与 catalog 缓存，不删已下载二进制（D-48、D-49、D-52）。
18. 本地路径：注册表 `$XDG_CONFIG_HOME/snc/plugins/repos.yaml`，缓存 `$XDG_DATA_HOME/snc/plugins/<repo>/...`，不再支持 `SNC_PLUGIN_PATH`；默认 `snc clean` 包含插件（D-53、D-54）。
19. 插件仓库 Release 规范（tag `plugins-v<version>`，双架构二进制 + manifest/catalog + checksums）、错误处理与退出码、同一本地用户共享仓库/缓存（D-51、D-55~D-58）。

**第五轮增量确认（外部工具清单迁入插件仓库，2026-12-25，详见需求分析 §10.5）**：

20. `manifest.json` 放插件仓库根目录并随 `plugins add/update` 拉取/缓存（缺失允许、非法失败）；工具按声明插件所属仓库解析、冲突报错；主仓库删除 `tools/` 与工具发布工作流、旧 Release 保留兼容 v0.3.0；探测新增 `paths`/`versionArgs`/`versionPattern` 与 `unknown` 状态；`plugins remove`/默认 `clean` 清理 manifest 缓存（D-59~D-65）。

**第七轮增量确认（v0.5.0 以太网 iperf2 全互连检查，2026-12-26，详见需求分析 §10.7）**：

21. 检查在所有节点对之间运行（含控制节点）；按 nodes.yaml 顺序全局串行执行；所有节点启动服务端并在整个检查期间保持存活；方案 B（runner 集中调度，无协调端口）；正向 + `-R`；仅 TCP；端口 5001、`-P 32`；每方向时长 = 现有检查时长；v0.7.0：必须配置 `options.nics`（节点→NIC→地址映射），旧 `options.nic` 与列表形式 `nics` 被拒绝，`nodes.yaml` 的 `nics` 被拒绝，Web/TUI 隐藏节点 NIC 行，Markdown 显示 `-`；以发起端 ethtool 协商速率为基线；恰好 90% 通过，低于 90% 继续执行再 FAIL/报告低带宽配对，速率非法 SKIP 并附待复测备注；显式可达控制节点与 NIC 地址；超时自动延长与按 NIC/配对/方向进度；全部配对明细失败优先列出；`iperf >= 2.1.0` + `ethtool` 经插件 manifest 安装（优先静态 GitHub 资产，回退 apt/dnf）；示例 `iperf2` 默认禁用（D-67~D-70）。

**第八轮增量确认（v1.6 工作区，2026-12-31）**：

22. (a) `--report-format` 仅接受 `markdown`（默认）或 `json`；Markdown 包含完整报告内容。(b) iperf2 网卡名接受 bond/VLAN/veth 形式；ethtool 基线自动回退探测父接口，并支持可选 `baselineMbps` 覆盖（标量或按 NIC 映射）。(c) `pairMode` 默认 `same-device`（同 NIC + 同网段）；`cross-device` 只测不同 NIC 名**且**不同网段的配对，使用显式 IP/CIDR（默认 IPv4 `/24`、IPv6 `/64`）。(d) FAIL 与 ERROR 检查项立即向 stderr 写失败行（TUI 退出后补打）；`--quiet` 保留失败行；报告 stdout（`--output -`）保持纯净。
