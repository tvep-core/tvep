# 审计证据包（Evidence Pack）

> 用途：把一次「深检」的结果固化成文件，供投资人/客户/尽调方查看。
> 生成方式：`powershell -ExecutionPolicy Bypass -File .\scripts\collect_evidence.ps1`
> （Windows 自带 PowerShell 5.1，命令名是 `powershell`；`pwsh` 是另装的 PowerShell 7，不必装。）
> 产物命名：`verify-<时间戳>.json/.txt`、`health-<时间戳>.json`、`manifest-<时间戳>.txt`

## 一次采集产出四个文件

| 文件 | 内容 | 给谁看 |
|---|---|---|
| `verify-<stamp>.json` | 结构化校验报告：事件总数、哈希链是否通过、吊销列表与链的比对结果、按动作统计的安全事件 | 会写代码的人 / 自动化 |
| `verify-<stamp>.txt` | 同一份结果的中文可读版（含 `events=` / `chain=` 机器行） | 现场演示 |
| `health-<stamp>.json` | `GET /api/v1/health?deep=1` 原始响应（含 `chain_verified` 与 `revocation_integrity`） | 想核对"服务自己怎么说的"的人 |
| `manifest-<stamp>.txt` | 上述文件的 **SHA256** + 生成时间 + Go 版本 + git HEAD | **所有人** |

## 这份证据能证明什么

1. **审计链是自洽的**：`audit.chain_ok = true` 表示从第 1 条到最新一条的哈希链重算通过。
   任何一条历史事件被改动，链都会断。
2. **吊销列表与链一致**：`revocations.ok = true` 表示每条吊销记录都能找到断言它的事件，
   且内容未被改动（`unanchored` / `missing_anchor` / `mismatched` 均为 0）。
3. **时间范围真实**：`first_event_at` 与 `last_event_at` 给出数据跨度。
4. **安全事件可统计**：`security_events_by_action` 是**从链上事件聚合出来的**，
   不是内存计数器——重启不归零。
5. **文件未被事后调换**：`manifest` 里的 SHA256 可以在任何机器上重算比对。

## 这份证据不能证明什么（必须主动说明）

| 不能证明 | 原因 |
|---|---|
| **不是第三方公证** | 文件是我们自己跑自己的程序生成的。对方如果要独立验证，应当在自己机器上 checkout 同一 commit 复跑 |
| **不是抗伪造** | `ChainHash` 是公开算法。有文件写权限的人可以重算整条链；能挡住的是"局部篡改"，不是"重写历史"。抗伪造需要签名或外部锚定，目前没有 |
| **只代表单机单时刻** | 单节点 bbolt；采集时刻之后发生的事件不在本证据内 |
| **依赖采集时服务可用** | `health-*.json` 需要 apiserver 在跑；未跑时该文件缺失，`manifest` 会标 `skipped` |

## 建议的证据组合（尽调时一起给）

1. `verify-*.json` + `manifest-*.txt` —— 证明"链是通的、文件没被换"；
2. `health-*.json` —— 证明"服务自己也在同一个结论上"（两处交叉印证，比单一来源可信）；
3. **git commit 号**（manifest 里的 `git_head`）—— 让对方能 checkout 同一份代码复跑；
4. 冷备副本（`scripts/backup_audit.ps1` 产出）—— 证明"即使主库损坏，历史也还在"。

## 复跑方式（对方在自己机器上）

```bash
git checkout <manifest 里的 git_head>
go run ./cmd/kernelctl -verify-only -json -data <他们自己那份 audit.db>
```

**结论可复现，才是证据；不可复现的，只能叫"截图"。**

## 注意

- 采集文件里含**本机绝对路径**（`data_path`）。对外发送前若需脱敏，手工把该字段替换掉，
  但**不要改动 `manifest` 之外的任何数值**——改了就不再是同一份证据。
- 本目录默认**不纳入 git**（见 `.gitignore`）；证据随每次采集生成，不进版本库，避免被误认为"代码的一部分"。
