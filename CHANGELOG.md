# 变更记录（CHANGELOG）

格式参照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)；版本号遵循语义化版本。
**本项目处于 alpha 阶段**：允许破坏性变更，但每一次都会在此记录。

---

## [Unreleased]

> 主题：**把"多智能体协同"从 demo 变成可测能力，内核零改动。**

### Added

- **`cmd/kernelctl -scenario multiagent`** —— 多智能体协同场景（外部消费者视角）：
  单层委托拦截（一级放行 / 二级拒绝，理由码 `delegation_depth_exceeded`）、
  事件回流（`multiagent.evt.backflow`，含 from/to/tokens/verdict）、
  Token 计量（3 条消耗事实、幂等去重、按主体聚合 2300）、默认拒绝（未 `Permit` 即拦）。
  **未修改 `kernel/` 任何一行**；委托深度规则落在场景层 `cmd/kernelctl/multi_agent.go`。
- **`cmd/kernelctl/multi_agent_test.go`** —— 3 个测试把场景固化为可执行断言：
  默认拒绝 / 单层放行 / 二级拦截（`TestMultiAgentScenarioOutcomes`）、
  计量合计 2300（`TestMultiAgentMeteringAggregation`）、
  每次运行固定新增 6 条事件且可重复（`TestMultiAgentEventDeltaIsStable`）。
  → 测试覆盖 **8/11 → 11/11 包（全满贯）**，测试函数 **99 → 123**。
- **`docs/e2e_test_log.txt` §14** —— 多智能体协同场景终端原文
  + 逐项核对表 + 架构边界说明（含"内核无委托概念"的明确声明）。
- **`cmd/linkcheck`** —— Markdown 死链检查工具（`go run ./cmd/linkcheck`）：扫描全部 `*.md`，
  校验 `[文本](相对路径)` 指向的文件是否存在；跳过外链、纯锚点与代码围栏；
  退出码 0/1/2 可直接用于门禁。5 个测试覆盖死链检出、围栏与外链跳过、目录目标。
  替代此前因 PowerShell 字符串插值报错而停用的脚本版实现；`check_plugin_guide.ps1` 的 gate 5 现直接调用本工具。
  → 测试覆盖 **11/11 → 12/12 包（全满贯）**，测试函数 **123 → 128**。
- **`cmd/tvep-conformance` + `internal/checks`** —— 第三方插件认证检查 CLI（v0.1.0），当前实现 4 项：
  - `C00` 插件库化入口：包名 ≠ `main` 且导出 `New()`（`go list` + `go doc`）；
  - `C01` 实现 `contract.Plugin`：`go build <插件包>` + 编译期断言扫描；
  - `C04` `Close` 幂等：在插件包内生成临时测试（假内核计数），跑完即删；
  - `C06` 不依赖内核实现包：只对 `--plugin` 指定包跑 `go list -deps`，命中 `kernel/*` 实现包与 `plugins/*` 即 fail。
  强制约束：`--plugin` 必填且必须恰好一个包（拒绝 `./...`）；子进程 `GOPROXY=off`/`-mod=readonly`/`GOTOOLCHAIN=local`；
  报告 JSON 含 `plugin` 字段（原始入参）；退出码 0/1/2/3（pass / fail / 工具错误 / 待人工签署）。
  → 测试覆盖 **12/12 → 13/13 包（全满贯）**，测试函数 **128 → 138**。

### Changed

- 
  能力表述为「行文如何追溯、越权如何拦截、资源如何分账」；
  不再使用「AI 经济价值分配基础设施 / 词元结算层」（该表述弱化安全管控定位）。
- 
  并记录可被 `--no-verify` 绕过的限制。

### Fixed

- `cmd/kernelctl` 场景执行完**未关闭审计库**：bbolt 持文件锁，Windows 上会导致临时目录清理失败
  （测试必现）。已加 `defer store.Close()`。

### Known gaps

- 内核**没有"委托"概念**，`OwnerOf` 只回溯归属根；`policy.Request` 无法表达"第几层委托"。
  → 单层限制只能由场景层判定并把裁决写进审计；真正的"委托沙箱"属契约 v2。
- 插件**运行时**权限强制仍缺（清单是声明 + 构造期校验，非沙箱）。

---

## [v0.2.0-alpha] - 2026-11-13

> 主题：**从"骨架能跑"到"能被第三方接入"**。
> 内核契约未破坏；新增的是入口、安全与文档三件事。

### Added（新增能力）

**HTTP 入口 `cmd/apiserver`**（标准库 `net/http`，零新增依赖，默认 `:8080`）

- `GET /api/v1/health` —— 状态 + 版本 + 审计事件数；`?deep=1` 追加**重算整条哈希链**
  与**吊销列表比对**（`revocation_integrity`），异常时 `status=degraded`。
- `GET /api/v1/audit/records` —— 审计事件 JSON，需 `api.v1.audit.records` 权限。
- `GET /api/v1/audit/export.csv` —— 审计导出 CSV，需独立权限 `api.v1.audit.export`。
  UTF-8 BOM + CRLF（Excel 直接可读）、UTC 与本地双时间列、**防 CSV 注入**、
  导出前校验哈希链（响应头 `X-TVEP-Integrity`）、**导出即留痕**。
- `POST /api/v1/admin/revoke-key` —— 吊销凭证，需独立高权限 `api.v1.admin.revoke`；
  仅 POST、body 限 8KB、不回显明文 Key、幂等。

**鉴权与防护**

- 认证走内核 `kernel/identity.Verify`，不在 HTTP 层自造 token 表。
- 授权为**过渡期路由 ACL**（契约 v1 的白名单里没有 `audit.read`，无法用 policy 授权）；
  拒绝时写 `http.authz.deny` 摘要事件。
- **严格滑动窗口限流**：每调用方 60 次/60 秒，超限 `429` + `Retry-After`；429 只计数+告警、不写审计。
- **IP 级 401 洪泛防护**：同 IP 60 秒失败 10 次即封禁 60 秒；封禁期内**在解析 Key 之前**直接 429；
  跨阈值时由**单 worker + 有界队列**异步写一条封禁摘要。
- **安全事件汇总**：每 5 分钟把窗口增量 + 进程累计写成一条 `http.security.summary`。

**凭证生命周期 v1**

- 支持 `status`（`active`/`revoked`）与 `expire_at`（RFC3339）。
- 吊销记录存**审计库 `revoked_keys` 桶**（不再用独立 JSON 文件），**重启不复活**。
- **吊销记录锚定哈希链**：同事务写 `http.key.revoke` 事件 + `Revocation.EventHash`；
  `VerifyRevocations` 可验出「无锚点 / 锚点悬空 / 内容被改」三类篡改。

**工具**

- `cmd/pluginhost` —— 最小宿主参考实现（装配内核 → 装载插件 → 业务 → 卸载 → 校验链）。
- `cmd/tamper` —— **故意破坏数据**的演示工具，用于证明篡改检测有效（仅安全测试/客户演示）。
- `scripts/check_plugin_guide.ps1` —— 四道闸门（build / vet / 闭环 / **文档腐坏检测**）。
- `scripts/collect_evidence.ps1` —— 生成合规证据包（JSON + manifest + SHA256 + git HEAD）。
- `.githooks/pre-push` —— 本地准入：推送前跑全量测试 + 四道闸门，失败即拦截。

**文档**

- `docs/plugin-guide.md` —— 插件接入指南 01–08（含"为什么缺少"的商业逻辑与 5 条常见错误）。
- `docs/ci.md` —— 为什么放弃云端 CI、本地准入检查的限制与恢复条件。
- `plugins/hello-world` —— 最小可用插件示例（附 8 个测试）。

### Changed（变更）

- `cmd/apiserver` 启动默认读 `data/audit.db`；新增 `-keys`、`-rate-per-min`、
  `-auth-fail-per-min`、`-auth-block-seconds`、`-trust-proxy`、`-summary-every`。
- `kernelctl -verify-only` 支持 `-json`：输出结构化报告（`audit` / `revocations` /
  `security_events_by_action` / `verdict`），并新增 `revocations=ok|broken` 机器行。
- 未知 `kind` 不再让整份 Key 配置加载失败：`admin/administrator/superuser` 收敛为 `enterprise`，
  其它未知值降级 `developer` 并 WARN（**未授权标签不该让服务整体失去鉴权能力**）。

### Fixed（修复）

- 吊销持久化顺序反了（先改内存后落盘 → 落盘失败会"假吊销"）：改为**先落盘、成功后才改内存**。
- 令牌桶限流在慢速压测下"看起来没生效"（burst + 每秒补充 ≈ 全放行）：改为**严格滑动窗口**。
- 文档与源码漂移（`Detail` 漏 `"type"` 字段，测试却全绿）：新增**文档腐坏检测**闸门。

### Security（安全相关）

- CSV 注入防护（`= + - @` 前缀单引号），避免报表在 Excel 中被当公式执行。
- 审计 `Detail` 只写摘要；IP 脱敏（`203.0.113.x` + SHA-256 前 8 字节）；Key 只存摘要、审计中仅出现脱敏 `key_id`。
- 401/429 **不写审计链**（只计数）——审计写入量必须与攻击强度脱钩。

### Known gaps（已知缺口，勿当成能力）

- **无防重放**：Bearer token 被截获后在吊销/过期前可无限重放（需 nonce+签名或 mTLS）。
- **吊销记录未上链网络**：本地哈希链锚定，非分案 3 权 9 所述的"区块链吊销列表"。
- **插件权限运行时未强制**：`Kernel` 裸交给插件，清单目前是声明 + 构造期校验。
- **单实例**：bbolt 单写者；限流与吊销状态均为进程内，多副本各自一套。
- **深检 O(n)**：`?deep=1` 扫全量事件，不适合高频探针。
- 

---

## [v0.1.0-alpha] - 2026-11-09

> 主题：**内核骨架跑通**。历史锚点，勿改动此节。

### Added

- 微内核六模块：`identity` / `metering` / `settlement` / `policy` / `audit` / `plugin_contract`。
- 契约 v1：只冻结三个端口（`identity.read` / `metering.read` / `audit.write`），无 `transfer`。
- 审计持久化：bbolt 单文件 + SHA-256 哈希链，重启后链自洽。
- `cmd/kernelctl`：端到端演示（`-mode=scenarios|core`、`-verify-only`）。
- `scripts/backup_audit.ps1`：独占快照 + 校验副本 + SHA256 manifest + 轮转。

### Verified

- 14 条审计事件跨重启校验通过；`go vet` 静默；`go test` 全绿（当时 6/9 包）。
