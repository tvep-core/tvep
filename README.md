> **状态**：v0.2.0-alpha——使用边界与安全要求见文末「安全与生产使用边界」。
>
> 版本口径：「第二代架构」指 Go 微内核重写（第一代为 Python 原型）；「v0.2.0-alpha」是软件版本；「Apache-2.0」是许可证版本。

> **English**: TVEP is an open-source microkernel protocol for Agent security, trustworthy metering, and settlement.

# TVEP 2.0 微内核（Open Core）

> **TVEP 是什么**：智能体互联网资源可信计量、确权、结算与安全管控系统——四个能力域，一个微内核。
>
> **架构怎么装**：内核负责身份、计量、裁决、审计和凭证签发；分账、风控、企业管控以插件外挂，**内核零改动**。
>
> **开源边界在哪**：当前 alpha 版本开源底座与审计闭环，分账核心算法由商业闭源插件承担，资金划拨由持牌机构完成。

[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.25%2B-00ADD8.svg)](go.mod)
[![Gitee](https://img.shields.io/badge/Gitee-shenzhen--renaijiao--network__0%2Ftvep-C71D23.svg)](https://gitee.com/shenzhen-renaijiao-network_0/tvep)
[![build](https://img.shields.io/badge/build-local%20pass%20%C2%B7%20CI%20not%20wired-yellow.svg)](#开发与验证)

> 深圳仁爱娇网络科技有限公司　｜　TVEP 信价协议　｜　Apache-2.0
>
> 系统全称：**智能体互联网资源可信计量、确权、结算与安全管控系统**（`TVEP` 为其技术代号）
>
> 仓库：<https://gitee.com/shenzhen-renaijiao-network_0/tvep>

> **主仓库（canonical）**：[Gitee](https://gitee.com/shenzhen-renaijiao-network_0/tvep) —— 所有改动在此提交。
> **只读镜像**：鲸智社区 · GitHub
> 镜像不接受直接修改；Issue 与 PR 请回主仓库提出。

> 注：[build] 为静态徽章，代码质量由本地 pre-push 门禁（全量测试 + 文档一致性校验）保证。
> 真实运行证据见 [docs/e2e_test_log.txt](docs/e2e_test_log.txt)。

现有智能体框架只解决「怎么把事做成」；本方案解决「**行为如何追溯、越权如何拦截、资源如何分账**」。
内核负责把这件事做成**可核验的事实链**：身份 → 裁决 → 计量 → 结算凭证 → 审计留痕；
业务与行业逻辑全部以插件外挂。

**当前能力（alpha 阶段）**：

- **微内核安全执行与可信结算定位**：Go 微内核 + 三端口契约（身份读 / 计量读 / 审计写），
  业务能力以插件外挂；内核只签发结算凭证，**不持有资金、不执行划拨**。
- **测试**：13 个包**全部有单元测试**，合计 **138 个测试函数**（未统计行覆盖率，故不宣称百分比）。
- **验证过的场景**：五场景端到端演示（`-mode=scenarios`，**模拟数据，不涉及真实资金/客户**）；
  多智能体协同场景（**单进程模拟**：单层委托拦截、事件回流、Token 计量，内核零改动）。
- **质量闸门**：本地 `pre-push` 钩子——推送前跑全量测试 + 构建/静态检查、指南相关包测试、
  审计闭环、代码与文档一致性；任一失败即中止推送（可被 `--no-verify` 绕过，见 [docs/ci.md](docs/ci.md)）。
- **商业模式**：开源核心协议（Apache-2.0），**商业版插件将在后续版本提供**。

## 5 分钟跑起来
不想装 Go？Windows 用户可从 [Releases](https://gitee.com/shenzhen-renaijiao-network_0/tvep/releases) 下载 `kernelctl-windows-amd64.exe` 直接运行，Linux 同理；校验值见发行版的 `SHA256SUMS.txt`。
前提：Go 1.25+。不需要模型权重、不需要 API Key、不需要云服务。

```bash
# 1. 拉取内核模块
go get gitee.com/shenzhen-renaijiao-network_0/tvep@v0.2.0-alpha

# 2. 跑一个完整示例：预算熔断 + 审计链
git clone --depth 1 https://gitee.com/shenzhen-renaijiao-network_0/tvep-finops-guard-demo.git
cd tvep-finops-guard-demo
go run ./cmd/demo

# 3. 装 CLI（可选）
go install gitee.com/shenzhen-renaijiao-network_0/tvep/cmd/kernelctl@v0.2.0-alpha
```

第 2 步会看到：3 次放行、1 次拒绝、`mock calls=3`、`审计链校验：通过（3 条事件）`。

以上三条命令已于 2026-12-14 在全新目录验证通过。

---

## 社区治理规范

> 这五份文件定义「**如何参与、如何负责、出问题怎么办**」，其效力高于任何技术文档。
> 参与本项目前，请至少读完前两份。

| 文件 | 一句话说明 |
|---|---|
| **[CONTRIBUTING.md](CONTRIBUTING.md)** | 怎么提 Issue / PR；**Contributor → Reviewer → Maintainer** 晋升阶梯与各级权限；**提交前必须跑本地门禁**；激励仅限署名/权限/致谢，**不含任何代币或积分** |
| **[SECURITY.md](SECURITY.md)** | **漏洞不要开公开 Issue** → 邮件 `renaijiao_2026@qq.com`；响应节奏（best-effort）；**安全致谢名录 Hall of Fame**；已知限制清单（哪些不算漏洞） |
| **[CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)** | 专业、无歧视、**就事论事**；四级执行阶梯（纠正 → 警告 → 禁言 → 封禁） |
| **[CLA.md](CLA.md)** | 贡献者许可协议：**授予许可而非转让著作权**；含专利许可与报复条款；首个 PR 需评论一行声明 |
| **[.gitee/ISSUE_TEMPLATE.md](.gitee/ISSUE_TEMPLATE.md)** | Bug 模板：强制填写 **Go 版本 / 复现命令 / 运行环境 / 审计状态** |

---

## 当前状态

| 事项 | 状态 | 证据 |
|---|---|---|
| Go 微内核骨架（6 包 + SDK + CLI） | **已跑通端到端（项目内验证）** | 2026-11-05 运行，累计 14 条审计事件（两次运行）、哈希链自洽，见 [docs/e2e_test_log.txt](docs/e2e_test_log.txt) |
| 契约测试（plugin_contract） | **已通过** | `go test ./...` 报告 ok |
| **单元测试覆盖** | **13/13 包全满贯（138 个测试函数）** | `go test -count=1 ./...` 全绿；分布：apiserver 49 / kernel·audit 12 / internal·checks 10 / sdk 9 / hello-world 8 / linkcheck 5 / kernelctl 3 + 其余内核包 42 |
| 审计持久化（bbolt 单文件） | **已实现（项目内验证）** | `plugins/audit-bbolt`；`kernelctl` 关闭后重开校验同一条哈希链 |
| `go vet` | **已通过（2026-11-05）** | 输出为空 = 无诊断告警（vet 失败会打印并非 0 退出） |
| 六层架构 MVP（110 项测试） | 1.0 早期原型（Python 侧） | 测试通过（1.0 早期原型） |
| 生产级 SDK / 可交付产品 | **暂无** | — |
| 终端 E2E 测试 Demo（开发者视角） | **已实现（需本地 Go 环境）** | 参考 [docs/e2e_test_log.txt](docs/e2e_test_log.txt)（包含 5 大业务场景与多智能体拦截） |
| 专利 | 四件均已公开并**全部进入实质审查** | 四件公开号可核验 |

---

## 架构

```
                 ┌──────────────────────────────┐
   插件（闭源）   │ split-*  分账 / risk-* 风控   │
   sdk.Template ─┼──────────────┬───────────────┤
                 │  三端口契约   │  仅这三条通道   │
                 └──────────────┴───────────────┘
                        │ IdentityPort  （只读：Resolve / OwnerOf / Verify）
                        │ MeteringPort  （只读：Usage / Consumptions，无写入）
                        │ AuditPort     （只写：Append，无查询）
                 ┌──────┴───────────────────────┐
   微内核         │ identity → policy → metering  │
                 │        → settlement → audit  │
                 └──────────────────────────────┘
```

- **内核稳定、业务可插拔**：内核里不写业务 if-else。
- **默认拒绝**：未显式授予的能力一律不可用。
- **失败即拒绝**：插件出错不得导致内核静默放行。
- **审计落盘**：审计日志写入基于 bbolt 的本地持久化插件（`plugins/audit-bbolt`），
  事件与哈希链头同事务提交，**解决断电丢失问题**。

## 存储与演进（bbolt 单写者）

审计持久化不是可选项，是架构底线。当前实现：

- **存储**：`go.etcd.io/bbolt` —— 纯 Go、无 CGO、单文件（默认 `data/audit.db`，已入 `.gitignore`）；
- **原子性**：事件本体与 `meta.last_hash` 在**同一个事务**里提交，进程崩溃后要么整条在、要么整条不在；
- **完整性**：`kernel/audit.ChainHash` 是唯一哈希算法，内存实现与持久化实现共用；
  重启后 `Verify()` 重算全链，可自证未被篡改；
- **边界**：插件只能 `Append`；`Entries()` / `Verify()` 留在装配层，插件拿不到——否则「可审计」等于「可擦除」。

### 单写者模式的限制

bbolt 是单写者模型，这是**已知且被接受**的限制，不是待修 bug：

1. **现状**：单进程持有 `data/audit.db`；多进程共享同一文件会锁冲突，
   `Open` 带 1s 超时——冲突时报错，而不是挂死。
2. **多写者需要改造**：把写入收敛到唯一审计进程，业务侧改为进程内调用或 IPC 提交，
   只暴露「审计写入服务」、不允许客户端直连数据库文件。
3. **归档与多节点**：需要审计服务 + 对象存储归档（bbolt 只承载热数据）、
   保留期与冷热分层，以及多节点复制与法定留存义务的落地。

当前只支持单进程单文件。

## 运维指南

### 备份

> 当前单机 MVP 采用 `data/audit.db` 文件级冷备策略。

**备份方式：手工执行脚本** —— 见 [`scripts/backup_audit.ps1`](scripts/backup_audit.ps1)。
异地副本、离线介质与恢复演练记录见文末「范围与已知限制」。

**冷备的硬约束：不要在写入进行时直接复制数据库文件。** bbolt 是页式存储，运行中复制可能拿到
不一致快照——坏备份比没备份更危险，因为它会让人以为有退路。脚本把这条规则写死了：

```powershell
# 一行完成：独占快照 → 校验副本 → 记 SHA256 → 轮转旧备份
powershell -ExecutionPolicy Bypass -File .\scripts\backup_audit.ps1
```

> **为什么是 `powershell` 而不是 `pwsh`**：Windows 自带的是 **PowerShell 5.1**（命令名 `powershell`），
> `pwsh` 是额外安装的 PowerShell 7。本仓库脚本两者都能跑，但**默认按 5.1 给命令**——
> 不假设你装过 PowerShell 7。
> `-ExecutionPolicy Bypass` 是必需的：Windows 默认策略（Restricted）会拒绝执行本地 `.ps1`。

脚本行为（读源码即知，不必信任文档）：

1. 以 `FileShare.None` 取独占读句柄，超时（默认 5s）拿不到就**失败退出**，不会「先拷了再说」；
2. 复制完调用 `kernelctl -verify-only` 打开副本、重算哈希链；**校验不过就删掉副本并返回 1**；
3. 事件数 / 字节数 / SHA256 追加到 `backup/manifest.tsv`，供事后举证；
4. 默认保留最近 14 份，其余按修改时间轮转删除。

可选参数：`-Keep 30`、`-DataPath`、`-BackupDir`、`-KernelCtl`（指定已编译的 exe，省掉每次 `go run` 的编译）。
`backup/` 已在 `.gitignore` 中排除。

**恢复与验证：**

```powershell
Copy-Item .\backup\audit-<时间戳>.db .\data\audit.db -Force
go run ./cmd/kernelctl -verify-only -data .\data\audit.db
```

恢复成功的判定标准只有一条：**事件数等于 `manifest.tsv` 里记录的值，且输出「哈希链：通过」。**
只看文件大小不算验证——大小对得上、链断了的情况很常见。

### 保留期与归档

保留期、归档与自动清理见文末「范围与已知限制」。

## 目录

```
cmd/kernelctl/          端到端入口（第 0～7 环节，可运行；含 -verify-only 只读校验模式）
cmd/apiserver/          HTTP 入口（当前只读：健康检查 / 审计事件数 / 版本）
kernel/
  identity/             身份与决策归属
  metering/             词元计量（写入权仅在内核侧）
  settlement/           结算凭证签发（不持有资金、不执行划拨）
  policy/               最小裁决器（默认拒绝）
  audit/                只追加、哈希链可校验
  plugin_contract/      内核与插件唯一契约（v1 冻结三端口）
sdk/                    插件作者唯一依赖面
docs/                   架构、决策、专利映射、口径卡、验证记录
```

## 快速开始

```powershell
go test ./...                  # 全量测试（138 个函数 / 13 个包）
go run ./cmd/kernelctl         # 端到端演示
go run ./cmd/kernelctl -actor agent-card-007 -tokens 5000
```

**环境要求**：Go ≥ **1.25.0**（bbolt v1.5.0 的要求，`go mod tidy` 已把 go 指令从 1.22 上调）。

- **容器化**：仓库根目录提供 `Dockerfile`。**待有 Docker 环境的贡献者测试**；
  测试前已知两点：镜像内不含 `data/`，需挂载宿主目录；`-keys` 需指向挂载后的路径。
  验证方法见 [CONTRIBUTING.md](CONTRIBUTING.md)，验证通过后在此补充命令。
- **完整接入教程**：见 [docs/developer-guide.md](docs/developer-guide.md)（Python / TS / Java 开发者可从第三章开始读）。
- **原生 HTTP 验证**（已实测，无需第三方库）：

  ```powershell
  go run ./cmd/apiserver -keys .\data\api-keys.json    # 另开窗口
  Invoke-RestMethod http://127.0.0.1:8080/api/v1/health | Format-List
  ```

  实测输出见 [docs/e2e_test_log.txt](docs/e2e_test_log.txt) 第十五节。
- **Python 快速接入**：示例见 [examples/client_demo.py](examples/client_demo.py)（需 `requests`）。
  2026-11-19 已验证：`python examples\client_demo.py` 返回 `200` 与 `status: ok`，
  记录见 [docs/e2e_test_log.txt](docs/e2e_test_log.txt) 第十六节。

## 开发与验证

提交前建议跑这一条（它同时校验代码与文档是否仍然一致）：

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\check_plugin_guide.ps1
```

它做四件事：`go build` + `go vet` → 指南相关包的测试 → 用**全新临时库**跑 `pluginhost`
并断言 `events=3` / `chain=ok` → **文档腐坏检测**（源码里的关键代码行必须同时出现在
[`docs/plugin-guide.md`](docs/plugin-guide.md) 里，否则失败）。

> 为什么需要闸门 4：测试只覆盖代码。源码改了、文档没改时，**所有测试仍然全绿**，
> 而照着文档抄的新人会撞墙。`-SkipRun` 可跳过运行态检查（仅静态）。

其他常用动作：

```powershell
go test -count=1 ./...                       # 全仓测试（-count=1 禁用缓存）
go run ./cmd/kernelctl -verify-only -json -data data/audit.db   # 只读校验 + 结构化报告
powershell -ExecutionPolicy Bypass -File .\scripts\backup_audit.ps1   # 审计库冷备（含校验与轮转）
```

## 运行 HTTP 接口（apiserver）

只读接口，标准库 `net/http`，**零新增依赖**。

```powershell
go run ./cmd/apiserver                                  # 监听 :8080，读 data/audit.db
go run ./cmd/apiserver -addr 127.0.0.1:9090 -data data/audit.db
go build -ldflags "-X main.version=v0.1.1-alpha" -o bin/apiserver ./cmd/apiserver
```

| 接口 | 说明 |
|---|---|
| `GET /` | 服务自述（JSON，列出可用接口） |
| `GET /api/v1/health` | 状态 + 版本 + 审计事件数 |
| `GET /api/v1/health?deep=1` | 在上述基础上**重算整条哈希链**（O(n)），并**比对吊销列表与链**（`revocation_integrity`） |
| `GET /api/v1/audit/records` | 审计事件（JSON，需 `api.v1.audit.records` 权限） |
| `GET /api/v1/audit/export.csv` | **审计事件导出 CSV**（需 `api.v1.audit.export` 权限） |

浏览器直接打开 <http://127.0.0.1:8080/api/v1/health>：

```json
{"status":"ok","version":"v0.2.0-alpha","uptime_seconds":138,
 "time":"2026-11-13T05:11:36Z","audit":{"path":"data/audit.db","events":58}}
```

命令行验证：

```powershell
Invoke-RestMethod http://127.0.0.1:8080/api/v1/health | ConvertTo-Json -Depth 4
Invoke-RestMethod "http://127.0.0.1:8080/api/v1/health?deep=1" | ConvertTo-Json -Depth 4
```

**状态语义：** `200 + status=ok` 表示审计库可读；**`503 + status=unavailable`** 表示库不可读
（路径错、被独占锁、文件损坏）——监控必须把 503 当"依赖故障"处理，不能当"服务挂了"。

**鉴权（2026-11-11 已实测）：**

接口要求 `Authorization: Bearer <api_key>`。Key 与可访问路由在 `data/api-keys.json` 中配置：

```json
{"keys":[
  {"key":"tk_reader_…","actor":"svc-reader","kind":"developer","routes":["api.v1.audit.records"]},
  {"key":"tk_blind_…","actor":"svc-blind","kind":"agent","routes":[]}
]}
```

| 请求 | 实测结果 |
|---|---|
| `Bearer tk_reader_…`（routes 含该路由） | **200**，返回审计记录 |
| `Bearer tk_blind_…`（routes 为空） | **403** `{"error":"route not granted for this api key","status":"forbidden"}` |
| 无 Key / Key 错误 | **401**（单测覆盖） |
| 同一 Key 60 秒内第 61 次 | **429** + `Retry-After`（压测已验证） |

- **认证（AuthN）**调用内核 `kernel/identity.Verify`，**不在 HTTP 层自造 token 表**。
- **授权（AuthZ）**目前是**过渡期路由 ACL**：契约 v1 的权限白名单里没有 `audit.read`，
  直接调 `kernel/policy` 会永远 403。等 v2 冻结该权限后，替换点收敛在 `service.allowed()` 一处。
- **限流**：严格滑动窗口，每调用方 **60 次 / 60 秒**（`-rate-per-min` 可调），超限 `429`。
  任意 60 秒内第 61 次必拒，与请求快慢无关——不用令牌桶，因为"瞬时 60 + 每秒补 1"在慢速压测下
  会表现为"全部通过"（该行为由 `cmd/apiserver` 的限流测试固定）。
- 审计策略：**401 只计数**（防刷库）、**403 写一条摘要事件**（调用方 + 路由 + 理由，不含请求体）、
  **429 只计数 + 每秒最多一条告警**（限流不能成为新的日志放大面）。
- **IP 级 401 洪泛防护**：同一来源 IP 每 60 秒失败 **10 次**即封禁 **60 秒**（`-auth-fail-per-min` /
  `-auth-block-seconds` 可调）。封禁期内**在解析 Key 之前**直接 `429`，连哈希都不做；
  跨阈值时由**单 worker + 有界队列**异步写一条封禁摘要事件（队列满则丢弃并计数，
  绝不让审计写入变成新的 DoS 面）。部署在反向代理之后须加 `-trust-proxy`，
  否则所有请求的来源 IP 都是代理地址，一个攻击者能把全站一起封掉。
- `go test ./cmd/apiserver` 共 **30 个用例**：401 / 403 / 429 / 200、Key 配置校验、
  摘要审计写入、滑窗边界（第 60/61 次、窗口滑动、按 actor 隔离、内存有界），
  以及 IP 封禁的阈值 / 到期 / 按 IP 隔离 / 队列满丢弃 / **异步落库**（轮询校验，不靠 sleep 猜）
  与 IP 脱敏摘要。

**支持数据导出（CSV，2026-11-12 已实测）：**

`GET /api/v1/audit/export.csv?limit=1000&action=http.authn.block`（需 `api.v1.audit.export` 权限）

- 列：序号 / 事件时间(UTC) / 事件时间(本地) / 阶段 / 动作 / 调用方 / 主体 / 结果 / 理由码 / 哈希(前16位)
- **UTF-8 BOM + CRLF**：Excel 直接打开不乱码（已实测）
- **双时间列**：UTC 用于对齐日志，本地时间用于人读
- **防 CSV 注入**：以 `= + - @` 开头的字段前置单引号，避免报表被 Excel 当公式执行
- **导出前校验哈希链**，结果见响应头 `X-TVEP-Integrity: ok|broken`
- **导出即留痕**：写一条 `http.audit.export` 审计事件（谁、几行、链是否完好）
- **导出是独立权限**：能看记录（records）不等于能导出（export）
- 上限：默认 1000 行、最多 5000 行；流式写出，不整包进内存

```powershell
Invoke-WebRequest "http://127.0.0.1:8080/api/v1/audit/export.csv?limit=50" `
  -Headers @{Authorization='Bearer <export 权限的 api_key>'} -OutFile .\report.csv -PassThru |
  Select-Object StatusCode, @{n='Integrity';e={$_.Headers['X-TVEP-Integrity']}},
                @{n='Rows';e={$_.Headers['X-TVEP-Export-Rows']}}
```

**凭证生命周期（2026-11-12 已实测）：**

Key 支持 `status`（`active` / `revoked`）与 `expire_at`（RFC3339）。吊销记录持久化在**审计库的
`revoked_keys` 桶**里（与审计事件同一个 bbolt 文件），**重启后仍然失效**；不再使用独立 JSON 文件。

| 场景 | 行为 |
|---|---|
| `status: "revoked"` 或已被管理接口吊销 | `401` `{"error":"api key revoked"}` |
| `expire_at` 已过 | `401` `{"error":"api key expired"}` |
| Key 不存在 | `401` `{"error":"invalid api key"}` |
| 吊销后重启服务 | **仍然 401**（吊销名单已落盘） |
| 重复吊销同一把 Key | `200`，不改变首次 `revoked_at`（幂等） |

```json
{"key":"tk_x…","actor":"svc-x","routes":["api.v1.audit.records"],
 "status":"active","expire_at":"2026-12-31T00:00:00Z"}
```

**`kind` 字段的可用值与降级规则**（2026-11-12 修正）：

| `kind` 取值 | 处理 |
|---|---|
| `agent` / `developer` / `enterprise` / `model_provider` | 直接采用（契约 `ActorKind` 的四种取值） |
| `admin` / `administrator` / `superuser` | 收敛为 `enterprise`（契约没有 admin 类型） |
| 其它未知值 | 降级为 `developer` 并打 `WARN`，**配置照常加载** |

> 旧实现遇到未知 `kind` 会让**整份配置**加载失败，导致所有 Key 全部 `401 invalid api key`
> （启动日志只有一行 `WARN`，极易被忽略）。现在 `kind` 只是分类标签——
> **授权只看 `routes`**，一个标签拼错不应让服务失去鉴权能力。

管理接口（独立高权限，只接受 POST）：

```http
POST /api/v1/admin/revoke-key
Authorization: Bearer <拥有 api.v1.admin.revoke 权限的 Key>

{"key":"tk_要吊销的Key","reason":"leaked"}
```

吊销动作本身写一条 `http.key.revoke` 审计事件（谁吊销了谁）；被吊销 Key 的后续请求
写 `http.authn.reject`，**同一把 Key 每分钟最多一条**（避免被脚本狂刷写爆审计库）。

**安全测试验证（篡改演示，`cmd/tamper`）：**

`cmd/tamper` 是一个**故意破坏数据**的演示工具，仅用于安全测试与客户演示：
它绕过 HTTP 接口直接改 bbolt 桶里的吊销记录，用来证明深检能发现篡改。**不要对生产库运行。**

```powershell
go run ./cmd/tamper -list                    # 只看吊销记录
go run ./cmd/tamper -confirm                 # 篡改第一条（会先备份）
go run ./cmd/tamper -restore                 # 还原
```

演示后 `GET /api/v1/health?deep=1` 应从 `revocation_integrity.ok=true` 变为
`ok=false` 且 `status=degraded`（`mismatched` 计数 +1）。

**2026-11-12 已实测闭环**：篡改前 `ok` → `-confirm` 篡改 → `degraded` + `mismatched:1`
→ `-restore` 还原 → 恢复 `ok`。**全程未重启服务**，证明是"运行中被改也能立刻发现"。

**三个已知限制：**

1. **没有防重放。** Bearer token 一旦被截获，在吊销/过期之前可被无限次重放。
   防重放需要 nonce + 签名或 mTLS，目前都没做。
2. **吊销记录锚定于哈希链，但桶本身不是链上数据。** 每条吊销记录带有 `event_hash`，
   指向断言它的 `http.key.revoke` 事件；`GET /api/v1/health?deep=1` 会逐条比对，
   能把「锚点被改 / 内容被改 / 手工插入的记录」识别成 `degraded`。
   但它防的是**局部篡改**：`ChainHash` 是公开算法，有文件写权限的人可以重算整条链；
   真正抗伪造需要签名或外部锚定，目前没有。
3. **多副本吊销不同步。** 每个副本只在启动时读取一次吊销列表，运行期不感知其他副本的新增吊销。
4. **内核 `identity.Registry` 没有吊销能力。** 吊销发生在 HTTP 层 `keyStore`；
   给内核加 `Revoke` 属于契约变更，尚未实施。

**生产环境部署边界：**

1. **无 Key 轮换、无过期吊销；限流是单实例内存实现。** 鉴权与限流都已上线，但：
   Key 是静态配置文件（不能吊销、不能轮换）；限流计数器在各副本独立，
   多副本部署时实际总速率 = 副本数 × 60。服务化之前需换集中式限流。
2. **无 HTTPS。** 生产环境应放在反向代理之后，不要让 Go 直接暴露。
3. **单实例。** 审计库是 bbolt 单写者+文件锁，多副本并行会互相干扰——这是"审计服务化"要解决的问题。
首次拉取建议联网执行一次 `go mod tidy`；本仓库已随附 `go.sum`。

成功标志（第 6 环节写入 + 第 7 环节重启校验）：

```
=== 6. 审计：写入 bbolt + 哈希链校验 ===
审计事件（累计）：7 条
  #01 identity   identity.resolve   ok    hash=...
  ...
本次新增 7 条，累计 7 条
审计库已关闭（模拟进程退出）

=== 7. 重启校验：重新打开同一个文件 ===
审计事件（累计）：7 条
  ...
重启后事件数 7（关闭前 7），哈希链一致

[OK] 全链路通过：审计已落盘，重启后哈希链一致，结算凭证 Token 守恒
```

三处容易误判：**hash 值每次运行都不同**（时间戳参与哈希），链的正确性靠「前后衔接 + 重算一致」证明，不是靠固定值；
**`deny` 不是失败**，它是内核默认拒绝姿态的证明；**第二次运行累计 14 条是正常的**（每次运行追加 7 条），
新事件序号从 #08 接续——这恰恰说明链头和序号都被正确持久化，而不是从 #01 重来。

## 契约 v1

契约 v1 的方法签名与权限语义在同一主版本内保持稳定；新增能力以可选接口提供，不修改既有接口。

| 端口 | 方向 | 方法 | 为什么这样切 |
|---|---|---|---|
| `IdentityPort` | 只读 | `Resolve` / `OwnerOf` / `Verify` | 只回答「你是谁、归属谁」 |
| `MeteringPort` | 只读 | `Usage` / `Consumptions` | 插件不能自造用量事实，写入权只在内核 |
| `AuditPort` | 只写 | `Append` | 插件能写不能读，防篡改与侧信道 |

权限白名单只有三项：`identity.read`、`metering.read`、`audit.write`。
契约中不存在 `transfer` 类权限或类型，声明该类权限会被拒绝。
策略注册与结算扩展点当前不提供，也不预留空接口。

## 范围与已知限制

本版本为 v0.2.0-alpha 技术预览，以下能力**不在当前范围**。每条给出替代方案或前提条件，
避免集成方按"应该支持"的预期使用。

| 能力 | 现状 | 替代 / 前提 |
|---|---|---|
| 自动化备份 | 仅有脚本 `scripts/backup_audit.ps1`，未接入计划任务；无异地副本、离线介质与恢复演练 | 手工执行；保留期与归档未实现 |
| 内核级凭证吊销 | 吊销在 HTTP 层 `keyStore`，内核 `identity` 无 `Revoke` | 通过 `POST /api/v1/admin/revoke-key` 操作 |
| 跨进程插件加载 | 插件仅在进程内装载，RPC / WASM 未选型 | 同进程编译期挂载 |
| gRPC 入口 | 未提供 | 使用 HTTP 只读接口 |
| 结算凭证验签 | 仅签发，未提供验签与资金通道对账 | 由商业插件承担 |
| 外部身份源 / 密钥托管 | 未对接 | 使用内置 `keyStore` 静态配置 |

## 商业化边界

大厂可免费用底层管道；**分账、复杂风控、企业级管控**是闭源商业插件，不在本仓库。
第三方插件与官方插件走同一契约，不设后门、不享受额外特权。

## 知识产权声明

本项目相关技术已提交四件发明专利申请，均已公开并进入实质审查，尚未获得授权。公开号如下，可供即时核验：

| 案卷 | 专利全称 | 申请号 | 公开号 |
|---|---|---|---|
| 母案 | 数字内容自动分账方法、系统、设备及可读存储介质 | 202610438125.5 | CN122966377A |
| 分案 1 | 智能体的安全执行方法、计算机设备及可读存储介质 | 202610938495.5 | CN122578299A |
| 分案 2 | 数据资产的收益分账方法、设备及可读存储介质 | 202610938496.X | CN122573600A |
| 分案 3 | 基于硬件信任根的智能体可信锚定与决策归属追溯方法以及系统 | 202611190983.9 | CN123049671A |

## 合规红线

- **词元（Token）**仅为 AI 服务计费计量单位，不得证券化、代币化、公开交易变现。
- 推荐返佣严格限于一级直推，依据绑定实际词元消耗，不得按新增注册人数计酬。
- 健康、肖像、动作数据须脱敏并符合《个人信息保护法》；跨境流转单独评估。
- 内核只签发结算凭证，**不持有资金、不执行划拨**；划拨由持牌机构完成。
- 区块链仅可用于调用记录存证锚定，**不发行任何可交易资产**。

## 文档

### 治理（最高优先级）

| 文档 | 内容 |
|---|---|
| [CONTRIBUTING.md](CONTRIBUTING.md) | 贡献流程、晋升阶梯、本地门禁、评审标准 |
| [SECURITY.md](SECURITY.md) | 漏洞报告渠道、响应节奏、Hall of Fame、已知限制 |
| [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) | 行为准则与执行阶梯 |
| [CLA.md](CLA.md) | 贡献者许可协议（许可授予） |
| [.gitee/ISSUE_TEMPLATE.md](.gitee/ISSUE_TEMPLATE.md) | Bug 提报模板 |

### 技术与运营

| 文档 | 内容 |
|---|---|
| [docs/developer-guide.md](docs/developer-guide.md) | 开发者指南：非 Go 开发者如何接入（HTTP）、Go 如何写插件、Open Core 边界（六章） |
| [docs/architecture.md](docs/architecture.md) | 架构说明与状态边界 |
| [docs/architecture-security.md](docs/architecture-security.md) | 安全架构与可信执行设计（信任边界、哈希链、默认拒绝、威胁模型） |
| 关键决策 | 语言 Go / 契约三端口 / Open Core / Apache-2.0 / 不碰钱 |
| [docs/plugin-guide.md](docs/plugin-guide.md) | 插件接入指南 01–07（第三方开发者必读） |
| [docs/ci.md](docs/ci.md) | 为什么没有云端 CI、本地门禁的限制与恢复条件 |
| [cmd/tvep-conformance](cmd/tvep-conformance/README.md) | 插件认证自测工具（20 项检查，当前已实现 4 项） |
| [docs/e2e_test_log.txt](docs/e2e_test_log.txt) | 端到端验证记录（真实输出，历史证据勿改） |
| [CHANGELOG.md](CHANGELOG.md) | 版本变更记录 |
| [docs/release-notes-v0.2.0-alpha.md](docs/release-notes-v0.2.0-alpha.md) | 本版发行说明（边界与已知缺口） |

## 路线图

> 版本号约定：`0.x` 为 alpha 迭代期（允许破坏性变更）；`v1.0` 对应契约冻结与生产可用。

| 版本 | 目标 | 状态 |
|---|---|---|
| v0.2.0-alpha（当前） | HTTP 入口、鉴权/限流/IP 封禁、CSV 导出、凭证生命周期、插件指南、本地准入门禁 | 已发布 |
| v0.2.x | Dockerfile 验证；`cmd/kernelctl` 插件热插拔最小实现 | 进行中 |

## 安全与生产使用边界

> ⚠️ 本项目为 v0.2.0-alpha 早期基础架构版本，**仅供技术验证与架构参考**。
>
> - **未包含完整的企业级安全加固**：无 TLS、无防重放、无多副本一致性、无集中式限流；
>   请勿直接用于未经加固的公网生产环境（应置于反向代理之后并启用 TLS）。
> - **审计库为单文件单写者**：多副本并行会互相干扰；保留期、归档与异地副本均未实现。
> - **凭证无法防重放**：Bearer Token 被截获后，在吊销/过期前可被无限重放。
> - **插件无运行时沙箱**：清单权限为声明 + 构造期校验，不等于运行时强制隔离。
>
> 企业级高可用与合规能力由闭源商业插件提供。
> 完整威胁模型与残留风险见 [docs/architecture-security.md](docs/architecture-security.md) §8、§9。

## 贡献

提交贡献前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。外部贡献者须在 PR 中声明同意第三节，否则不予合并。

## 许可证

Apache-2.0，全文见 [LICENSE](LICENSE)。

第三方依赖的许可证见 [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md)。
