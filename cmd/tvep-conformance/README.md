# tvep-conformance

TVEP 插件认证检查工具（v0.1.0，当前实现 4 项：C00 / C01 / C04 / C06）。

对第三方插件做**可复核**的机械检查：让插件作者自测，让审核方复核同一份证据。

---

## 安装

工具在主仓库内，无需单独安装：

```powershell
# 方式一：直接运行
go run ./cmd/tvep-conformance check --repo <插件仓库路径>

# 方式二：编译成二进制
go build -o .\bin\tvep-conformance.exe .\cmd\tvep-conformance
.\bin\tvep-conformance.exe check --repo <插件仓库路径>
```

要求：Go ≥ 1.25（与主仓库一致）；**不联网**（子进程强制 `GOPROXY=off`）。

## 用法

```
tvep-conformance check --repo <插件仓库路径> --plugin <插件包> [--json <out.json|->] [--only C00,C01,C04,C06]
```

| 参数 | 说明 |
|---|---|
| `--repo` | 被测插件仓库路径，默认当前目录；必须是含 `go.mod` 的目录 |
| `--plugin` | 被测**插件包**（`go list` 模式，如 `./reconcile`）。**必填且必须恰好一个包**：v0.1 不做自动探测，也**不接受 `./...` 这类多包模式** |
| `--json` | 把完整报告写成 JSON；传 `-` 输出到 stdout |
| `--only` | 只跑指定项（逗号分隔）。**只能选已实现项**，选未实现的会以 exit 2 拒绝 |

示例：

```powershell
go run ./cmd/tvep-conformance check --repo D:\tvep-plugin-reconcile-demo --plugin ./reconcile
go run ./cmd/tvep-conformance check --repo . --plugin ./reconcile --json .\report.json --only C04
```

## 退出码

| 码 | 含义 |
|---|---|
| `0` | 全部 `pass`（含 `skip`），`verdict = pass` |
| `1` | 存在 `fail`，`verdict = fail` |
| `2` | **工具错误**：路径不存在、无 `go.mod`、**`--plugin` 指向的包不存在**、`--only` 选了未实现项、缺少依赖等 |
| `3` | 无 `fail` 但存在 `manual`，`verdict = manual` |

> 没有"部分通过"这种状态。状态只有 `pass` / `fail` / `skip` / `manual` 四种。

## 已实现的检查

| ID | 名称 | 类型 | 判定 |
|---|---|---|---|
| C00 | 插件库化入口 | S | `--plugin` 的包名 ≠ `main`，且该包导出 `New()`（`go doc <importpath>.New` 输出含 `func New(`） |
| C01 | 实现 `contract.Plugin` | S | `go build <--plugin 指定的包>` 成功，且该包非测试 `.go` 中存在 `var _ <alias>.Plugin = ...` |
| C04 | `Close` 幂等 | D | 生成临时测试，连续两次 `Close`：第二次返回 nil，且审计事件数不增加 |
| C06 | 不依赖内核实现包 | S | 对 `--plugin` 指定的**单个包**跑 `go list -deps`，其中不出现 `kernel/identity`、`kernel/metering`、`kernel/audit`、`kernel/policy`、`kernel/settlement`、`plugins/*`（含子包） |

**C06 为什么只查插件包、不查 `./...`**：插件仓库迁移后同时含插件库（`reconcile/`）与宿主（`cmd/demo/`）。
宿主本来就要 import `kernel/identity`、`kernel/metering`、`kernel/audit` 来装配内核——查全仓会把**合法的宿主**判成违规。
规则约束的对象是**插件库**，不是宿主。

**C06 的放行清单**：`kernel/plugin_contract`、`sdk`（插件的唯一依赖面），以及所有非本模块路径（标准库、第三方）。

**C01 的断言正则**：`var\s+_\s+[\w.]*Plugin\s*=` —— 允许 `contract` / `plugin_contract` / 任意别名，语义不变（仍要求一条以 `Plugin` 为接口的类型断言）。

**C04 的工作原理**：在"声明了 `New()` 的包"目录内生成 `zz_tvep_conformance_c04_test.go`，内含假内核（三端口），跑 `go test -run TestTVEPConformanceC04 -v`，**退出前删除该文件**。判定只认标记行：

```
TVEPC04_BEFORE=<n>
TVEPC04_MID=<n>
TVEPC04_AFTER=<n>
```

要求 `BEFORE/MID/AFTER` 三者都存在且 `MID == AFTER`。**不靠 `PASS` 字样推断**——否则"测试通过但根本没跑到断言"会被误判为通过。

**C06 为什么允许 `plugin_contract` 与 `sdk`**：它们是给插件用的接口面；被禁止的是实现包（依赖它们会让插件绕过三端口直连内核内部）。

## 未实现的检查

规格表共 20 项（C00–C20）。当前只实现 3 项，其余**未登记**——`--only C02` 会明确报"未实现"并退出 2，**不会静默跳过、更不会伪造 pass**。

## 人工签署项（manual）

C09 / C12 / C15（副作用留痕、Detail 无敏感信息、无未脱敏数据）属人工判断。工具只负责生成签署表，最终结论由审核人签字。

签署表格式（`signing-sheet.md`，随 `--json` 一同产出时写入同目录）：

```markdown
| 项 | 检查内容 | 审核人 | 日期 | 结论 | 备注 |
|---|---|---|---|---|---|
| C09 | 每个副作用函数都有对应 Audit.Append | ____ | ____ | pass/fail | |
| C12 | Detail 中不含 key/token/password 等敏感信息 | ____ | ____ | pass/fail | |
| C15 | 不采集未脱敏敏感数据 | ____ | ____ | pass/fail | |
```

签署规则：

1. 审核人须**逐项**签署，不接受"整体通过"；
2. 结论只有 `pass` / `fail`；`fail` 时 `verdict` 立即变为 `fail`，即使机械项全绿；
3. 签署表与 `report.json` 一起归档，**两者缺一不可**。

> 说明：签署表生成属于 M 类实现，随下一批（C09/C12/C15）一并落地；当前工具遇到 M 类项会输出 `manual` 且不带签署表。

## 输出契约

固定字段顺序（与 `schema/report.schema.json` 一致）：

```json
{
  "tool": "tvep-conformance",
  "tool_version": "0.1.0",
  "contract_version": "tvep/v0alpha1",
  "repo": "gitee.com/shenzhen-renaijiao-network_0/tvep-plugin-reconcile-demo",
  "plugin": "./reconcile",
  "commit": "abc1234",
  "started_at": "2026-11-23T00:00:00Z",
  "items": [
    {"id":"C01","name":"实现 contract.Plugin","kind":"S","status":"pass","evidence":"...","duration_ms":812}
  ],
  "summary": {"pass":3,"fail":0,"skip":0,"manual":0},
  "verdict": "pass"
}
```

**稳定性要求**：同一 commit 连续两次运行，`items` 顺序与 `status` 必须一致（由 `Registry()` 的固定顺序保证；`duration_ms` 与 `started_at` 允许不同）。

## 安全与边界

- **不修改被测仓库的已跟踪文件**：唯一写入是临时测试文件，退出前删除；
- **不修改主仓库**：工具只读被测仓库；
- **不联网**：`GOPROXY=off`、`GOFLAGS=-mod=readonly`、`GOTOOLCHAIN=local`；
- **不吞 stderr**：命令失败的 stderr 一律进 `evidence`；
- 缺依赖时返回 exit 2 并说明原因，不做任何自动修复。

## 已知限制

| 限制 | 说明 |
|---|---|
| 需要被测仓库能离线解析依赖 | `GOPROXY=off` 下若 `go.sum` 缺条目，构建会失败并报 exit 2（迁移后先跑 `go mod tidy`） |
| `--plugin` 必填，且必须"恰好一个包" | 缺省直接 exit 2。**这是刻意的**：宿主里的构造函数（如 `newKernel` / `newHost`，甚至误写的 `New`）一旦被自动探测命中，就会把宿主当成插件检查 |
| `--plugin` 拒绝多包模式 | `./...` 会被前置校验拦下（exit 2）：`go list -deps` 对多包取并集，宿主的 `kernel/identity|metering|audit` 会被算进插件，C06 直接失效 |
| C04 需要 `New()` | 插件包必须导出 `New()`；否则 C04 fail 并提示 |
| 只覆盖 3 项 | 20 项规格的其余 17 项尚未实现 |
