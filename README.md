# storage-inspection-tool

评审材料包：**Server Node Checker（snc）** —— 需求分析、系统架构、CLI 参数说明与前端页面 Demo。
当前阶段：**需求（G0）、架构（G1）与 CLI 契约（G2，`cli-reference.md` v1.0）均已获用户确认（2026-12-25，见需求分析 §10）**；即将开始实现，尚未在 GitHub 建仓。

## 评审材料

| 工件 | 说明 |
| --- | --- |
| [docs/product/requirements-analysis.md](docs/product/requirements-analysis.md) | 需求分析（G0 已确认 v0.4）：背景与目标、用户故事、已确认决策 D-01~D-37、功能需求 FR-01~FR-15、非功能需求 NFR、默认建议 P-01~P-18、验收定义（DoD）、评审确认结果、需求追踪矩阵 |
| [docs/architecture/architecture.md](docs/architecture/architecture.md) | 架构设计（G1 通过 v0.4）：`pkg/` 目录结构、插件协议（`Plugin` 接口）、状态模型与 JSON 快照、事件流、多节点 SSH 编排、场景与判定规则、依赖分发、安全、风险清单、里程碑、ADR、架构确认结果 |
| [docs/architecture/cli-reference.md](docs/architecture/cli-reference.md) | **CLI 参数说明（v1.0 已冻结）**：`snc check`、`snc deps check\|install`（按 `--scenario` 从场景的插件列表推导依赖）、`snc plugins list`、`snc scenarios list \| pull \| show`、`snc version` 的全部参数 / 默认值 / 退出码 / 环境变量 / 示例；独立公开场景仓库 `server-node-scenarios` 的结构与场景解析顺序 |
| [design/demo/index.html](design/demo/index.html) | **Web 控制台前端 Demo（单文件，可直接用浏览器打开）**：模拟一次 Ceph 场景巡检的完整运行过程（Fast 1h / Durable 24h 两种 Profile） |

Demo 预览图（1440×1080 实际渲染截图）：

- [fast-cpu.png](design/demo/previews/fast-cpu.png) — CPU 压测进行中
- [fast-memory.png](design/demo/previews/fast-memory.png) — 内存压测进行中
- [fast-done.png](design/demo/previews/fast-done.png) — 全部通过
- [durable-done.png](design/demo/previews/durable-done.png) — Durable 24h 全部通过

## 查看前端 Demo

直接双击 `design/demo/index.html`，或用浏览器打开（无需服务器、无外部依赖）：

```bash
open design/demo/index.html
```

Demo 说明：

- 全程为**模拟数据**（加速动画，约 50 秒跑完 Fast 流程），用于确认页面布局与信息层次，不是真实巡检结果。
- 可交互：**Fast / Durable** 切换（实时改写时长：1h / 24h）、**Pause / Resume**、**Finish now**（跳到完成态）、**Restart**、**API JSON** 弹窗（展示 `GET /api/v1/status` 快照）、**Export JSON**（下载模拟报告 `snc-report-ceph-<mode>-demo.json`）。
- 也支持 URL 参数直达：`?mode=durable`（切到 Durable），`?mode=durable&state=done`（直接显示完成态）。
- 页面结构对应真实 Web 端的 `pkg/web` 单页应用 + `pkg/api` 的 `/api/v1/status`；后续由 Go 二进制内嵌，并通过 Basic Auth 保护（`--web` 显式开启）。

## 已确认的关键约束（摘要）

- 首期范围：**框架 + CPU 压力检查 + 内存压力检查**；每个检查支持 **Fast（默认 1h，可改）** 与 **Durable（默认 24h，可改）** 两种时长。
- 首个场景为 **Ceph**（放在**独立的公开场景 GitHub 仓库 `server-node-scenarios`** 中维护，`snc` 不内嵌场景，内置 `scenarios pull/show/list --remote`），预留系统盘、数据盘、网络（iperf2/3、RDMA）等检查项。
- `snc deps check|install` **必须带 `--scenario <名称>`**：读取场景启用检查项的 `plugin` 字段得到插件列表，再按插件声明的依赖在节点上探测 / 安装。
- 控制节点通过 **SSH** 编排全部节点，节点清单通过 `--config nodes.yaml` 提供（未给时只查控制节点自身）；控制节点自身参与检查。
- 节点连通性与 SSH 免密是**检查项**，不满足则中止并提示；普通用户通过 `sudo` 提权（支持免密 sudo 与 **sudo 交互密码**，密码仅存内存、不回显、不落盘），root 直接执行。
- 压测/写盘类操作必须带 `--yes`；内置保守默认阈值，可修改。
- 插件**编译进单一二进制**，同时保留第三方插件协议。
- 分发：新建独立 GitHub 仓库 `server-node-checker`，GitHub Hosted Runner 构建 Linux amd64/arm64 静态二进制与压力工具，GitHub Release 分发；目标系统 Ubuntu 22.04/24.04/26.04、RHEL 8/9/10 及 CentOS/Rocky。
- 产物：JSON 报告（默认当前目录，`--output` 可指定）+ 终端摘要；退出码 0 全部通过 / 1 存在失败 / 2 执行错误。

## 下一步

1. 请评审上述四份材料（需求与架构已确认，待确认的是 `cli-reference.md` §14 的 9 个 CLI 问题，以及 `requirements-analysis.md` §10 中仍未单独表态的 Go module/license、工具资产同仓、stress-ng 命令细节）。
2. 确认后按软件工程团队流程进入 G2（设计定稿）→ G3（实现）→ G4（验证）→ G5（发布），并按确认结果创建 GitHub 仓库与 CI/Release 流水线。
