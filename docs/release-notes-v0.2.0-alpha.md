# TVEP 2.0 微内核 · v0.2.0-alpha

> **终结 Agent 黑盒。** 让智能体跑在**可追溯、可拦截、可分账**的基础设施上。
> 系统全称：《智能体互联网资源可信计量、确权、结算与安全管控系统》（`TVEP` 为技术代号）
> 发布类型：**技术预览（alpha）**。不是产品，不是 SDK，不是可交付系统。
> 发布日期：2026-11-13　｜　Apache-2.0　｜　Go ≥ 1.25.0

> **定位一句话**：现有智能体框架只解决「怎么把事做成」；
> 本方案解决「**行为如何追溯、越权如何拦截、资源如何分账**」。
> 落地为三件事：**可信计量**（谁用了多少、可核验）、**确权**（决策归属可追溯）、
> **安全管控**（运行态越权拦截 + 防篡改审计）。

> ⚠️ **边界限定（必须读）**：安全管控当前落在 **HTTP 调用面**——路由分权、严格滑窗限流、
> IP 封禁、防篡改审计与吊销锚定；**插件运行时权限强制（权限装饰器）在 v2 路线图**。
> v1 的插件清单是"声明 + 构造期校验"，**不等于运行时沙箱**（详见 `docs/plugin-guide.md` 04 节 4.4）。

## 三句边界（请先读这三条，再读功能）

1. **本项目提供"技术方案 + 内部验证过的骨架"，不是可交付产品 / SDK / Demo。**
   没有安装包、没有托管服务、没有 SLA；接口与目录结构都可能在下一个 alpha 里变化。
2. **四件发明专利申请均已公开并进入实质审查，均未授权。**
   公开号可核验：CN122966377A（母案）、CN122578299A（分案 1）、CN122573600A（分案 2）、
   CN123049671A（分案 3）。不得把"进入实审"表述为"通过新颖性审查"或"已获专利保护"。
3. **没有云端 CI。** 准入依赖本地 `pre-push` 钩子（可被 `git push --no-verify` 绕过，
   新克隆需执行一次 `git config core.hooksPath .githooks`）。详见 [docs/ci.md](ci.md)。

## 这个版本新在哪

一句话：**从"骨架能跑"到"能被第三方接入"。** 内核契约（三端口）未破坏。

| 方向 | 内容 |
|---|---|
| HTTP 入口 | `health`（含 `?deep=1` 全链校验 + 吊销比对）、`audit/records`、`audit/export.csv`、`admin/revoke-key` |
| 鉴权与防护 | 内核 identity 认证 + 路由级授权 + 严格滑窗限流（60/min）+ IP 级 401 洪泛封禁 + 5 分钟安全汇总 |
| 凭证生命周期 | `status` / `expire_at` / 吊销即时生效 / 重启不复活 / **吊销记录锚定哈希链（可验篡改）** |
| 工具 | `cmd/pluginhost`（最小宿主）、`cmd/tamper`（篡改演示）、证据采集脚本、四道闸门校验脚本、pre-push 钩子 |
| 文档 | `docs/plugin-guide.md`（01–08）、`docs/ci.md`、本文件、`CHANGELOG.md` |
| 测试 | **99 个测试函数 / 8 个包（共 11 个）** |

## 三条命令跑起来

```powershell
cd "D:\微内核插件架构开源目录"

# 1) 端到端演示（写审计 + 重启校验哈希链）
go run ./cmd/kernelctl

# 2) HTTP 入口（另开一个窗口）
go run ./cmd/apiserver -keys .\data\api-keys.json

# 3) 只读校验（可在服务运行时执行，不影响它）
go run ./cmd/kernelctl -verify-only -json -data data/audit.db
```

插件接入：见 [docs/plugin-guide.md](plugin-guide.md) 第 01 节（只需写一个 `plugin.go`，
然后 `go run ./cmd/pluginhost`）。

## 这个版本**不能**做什么（比能做什么更重要）

| 不能 | 原因 |
|---|---|
| 防重放 | Bearer token 被截获后，在吊销/过期前可无限重放；需 nonce+签名或 mTLS |
| 多副本部署 | bbolt 单写者；限流与吊销状态均为进程内，多副本各自一套 |
| 高频深检 | `?deep=1` 是 O(n) 全链重算，适合交接班/导出前/异常时跑一次 |
| 跨语言插件 | v1 只支持 Go 同进程插件；RPC/WASM/子进程选型在 v2 |
| 插件权限运行时强制 | `Kernel` 裸交给插件；清单目前是声明 + 构造期校验（见指南 04 节 4.4） |
| 链上吊销列表 | 我们是本地哈希链锚定，不是分案 3 权 9 所述的"区块链吊销列表" |
| 直接动钱 | 内核只签发结算凭证，不持有资金、不执行划拨（合规红线） |

## 可核验的东西

- **审计链**：`kernelctl -verify-only -json` 返回 `chain_ok: true` / `verdict: "pass"`；
  被改动过的历史事件会让链断裂。
- **吊销完整性**：`GET /api/v1/health?deep=1` 的 `revocation_integrity`；
  篡改一条吊销记录会让状态变 `degraded`、`mismatched` 计数上升（演示工具：`cmd/tamper`）。
- **证据包**：`scripts/collect_evidence.ps1` 生成 JSON + manifest（含每个文件的 SHA256 与 git HEAD），
  对方可在自己机器上 checkout 同一 commit 复跑。
- **本地准入**：`.githooks/pre-push` 在推送前跑全量测试 + 四道闸门。

> ⚠️ 以上都是**自证材料**，不是第三方公证。`ChainHash` 是公开算法，
> 有文件写权限的人可以重算整条链——它防的是局部篡改，不是伪造历史。

## 给评估者的建议

1. 先跑 `go test -count=1 ./...`（99 个测试，约几十秒）——比读任何文档都快。
2. 再跑 `go run ./cmd/kernelctl`，看 14+ 条审计事件如何生成与校验。
3. 只关心"**资源如何分账**"的话，直接读 [docs/claim_map.md](claim_map.md) 与
   [docs/decisions.md](decisions.md) 决策 3/5——**哪部分开源、哪部分闭源、为什么不碰钱**都在里面。
4. 只关心"**越权如何拦截**"的话，看 `cmd/apiserver` 的鉴权/路由/限流段落，配合
   `GET /api/v1/health?deep=1` 的 `revocation_integrity` 一起读。
5. 只关心"**插件怎么写**"的话，读 [docs/plugin-guide.md](plugin-guide.md) 01 → 06。

## 已知未验证项（诚实清单）

- `pre-push` 钩子的**拦截路径**未做反向测试（正常放行路径已验证 4 道闸门全绿）。
- 分案 1、分案 2 是否已进入实质审查，未经官方文件核实（口径为"仅公开"）。
- `docs/plugin-guide.md` 仅 01 节通过"创始人模拟外部视角"盲测，02–08 属"写完了但未盲测"。
- 产业数据与市场规模尚未录入（AGENTS 第 4 节为空）。
