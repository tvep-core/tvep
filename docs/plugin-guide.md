# 插件接入指南（Plugin Guide）

> **读者**：第三方开发者。
> **契约版本**：`tvep/v0alpha1`（v1 只冻结三个端口：身份读 / 计量读 / 审计写）。
> **插件形态**：v1 **只支持 Go 同进程插件**，不做跨语言（RPC / WASM / 子进程选型在 v2）。
>
> 本指南中的每个结论都能在仓库里找到对应代码：
> 契约见 [`kernel/plugin_contract/contract.go`](../kernel/plugin_contract/contract.go)，
> 最小示例见 [`plugins/hello-world/plugin.go`](../plugins/hello-world/plugin.go)，
> 参考宿主见 [`cmd/pluginhost/main.go`](../cmd/pluginhost/main.go)。

> **命令约定（重要）**：本指南所有命令按 **Windows PowerShell 5.1** 写。
> `cd /d`、`&&`、`%VAR%` 是 cmd.exe / bash 的写法，在 PowerShell 里会报错——
> 切目录用 `cd "D:\路径"`，连续执行用 `;`。macOS/Linux 读者请自行替换路径分隔符。

> ⚠️ **平台说明**：**当前脚本（如 `pre-push`、`backup_audit.ps1`、`check_plugin_guide.ps1`）
> 主要为 Windows PowerShell 编写。Linux / macOS 用户需自行转译，或等待后续版本适配。**
> 唯一的例外是 `scripts/check_doc_sync.sh`（bash，用于文档一致性检查），它在 Linux 上可直接跑。
> **Go 代码本身跨平台**（含 `pluginhost` / `kernelctl` / `apiserver`）；受限于脚本的只是**辅助工具链**，不是内核能力。

## 维护规则（改动本文件前必读）

**这份文档的可信度，靠"真新人盲测"保证，不靠作者的自信。**
2026-11-13 之前，01 节连续让三位新人卡在 `go mod tidy` 404、`go run main.go` 报错、
包名混用上——原因不是代码错，而是**文档让人多做了一步**。以下规则就是为此立的。

### 规则 1：01 节改动必须盲测（硬性）

> **任何对 01 节的修改，必须由一个没读过源码的人，在一个空目录里只按文档操作、独立跑通一次，才能提交。**
> 作者自己跑通不算，因为作者知道"该跳过哪一步"。

盲测时记录三样：**卡在第几步、报错原文、他当时的猜测**。
第三条最值钱——它暴露的是文档的**表述问题**，不是代码问题。

### 规则 2：代码块必须与源码同步（同一次提交）

改了 [`plugins/hello-world/plugin.go`](../plugins/hello-world/plugin.go)
或 [`cmd/pluginhost/main.go`](../cmd/pluginhost/main.go)，
**必须在同一个提交里**改掉文档中的对应代码块。

- 审查时用 diff：拿文档代码块与源文件逐行比对（去掉注释后应等价）；
- 已知历史事故：文档曾漏掉 `Detail` 里的 `"type"` 字段，
  而**测试只断言 `version`，所以两边都绿**——测试发现不了文档腐坏。

### 规则 3：01 节不新增"岔路"

01 只保留一条最短路径：**写 `plugin.go` → 跑 `cmd/pluginhost`**。

"再写一个 main.go""再动一下 `go.mod`""换一种挂载方式"——一律进 **08 节（进阶）**。
每一次"多给一个选择"，都会有人选错那个更难的。

### 规则 4：真实报错必须进表，并注明日期

任何人踩到的**真实报错**，追加到 01 节 1.5 或 08 节 8.3 的对照表，并写明日期。

- 只收**真实发生过的**，不收"可能会发生"的想象；
- 表格三列必须是：报错原文 / 真实原因 / 正确做法；
- 同一条报错反复出现，说明它值得**前置**到更靠前的位置，或直接改代码让它不可能发生。

### 规则 5：区分"已验证"与"待验证"

- 实测过的命令/日志，写明日期（例：`2026-11-13 实测通过`）；
- 未实测的，标 🚧 并说明缺什么证据；
- **不许**把 v2 规划写成现状（见 07 节 7.6：现状列是事实，方向列是意图）。

### 规则 6：结论与证据分开

允许写"已确认可行"，但不许把**结论**当成**原文证据**。
需要原文时标注"终端原文待补"，不要用推理填补空白。

### 盲测记录

| 日期 | 测试者 | 结果 | 卡点 | 处理 |
|---|---|---|---|---|
| 2026-11-13 | 创始人（模拟外部视角） | ❌ 翻车 | `go mod tidy` 404 / 提示 Gitee 用户名 | 01 改为"零模块操作"默认路径；独立 module 移入 08 |
| 2026-11-13 | 创始人（模拟外部视角） | ❌ 翻车 | `go run main.go`：`assignment mismatch` / 包名混用 | 新增 1.5 报错对照表；把"自己写宿主"移出 01 |
| 2026-11-13 | **创始人（模拟外部视角）**：全新目录 `D:\newbie-test-2`，完全隔绝本地项目上下文，只照抄文档 | ✅ **通过** | 无（新建 `my-plugin` → 编译通过 → `name=my-plugin`、新增 3 条、`chain=ok`） | 无需处理；01 节直接可用 |

> **以下盲测流程已由创始人以全新目录模拟跑通，后续将引入真实外部开发者。**

**为什么这里写"模拟外部视角"而不是"外部测试"**：开源项目最大的忌讳是造假。
写"外部测试"听起来更硬，但一旦被查出是自测，信誉瞬间破产。
写成"创始人模拟外部视角、隔绝上下文、照抄文档"，反而是可核查的工程自信（dogfooding）——
每个人都能按同样的方式复跑，结果一致。

> **表里没有"通过"记录之前，不要对外说"这份指南验证过"。**
> 现在有了一条：**01 节通过（模拟外部视角）**。其余章节仍属"写完了但未盲测"。

## 目录（01–08）

| 节 | 标题 | 状态 |
|---|---|---|
| 01 | 五分钟跑通：最小可用插件 | ✅ **只有一条最短路径**（写 plugin.go → 跑 pluginhost） |
| 02 | 契约三端口：你能调什么、不能调什么 | ✅ 含"为什么缺少"的商业逻辑 |
| 03 | 审计是硬要求：每次副作用都要留痕 | ✅ |
| 04 | 权限声明：清单与默认拒绝 | ✅ 含 v1 未做运行时强制的诚实说明 |
| 05 | 本地验证：vet / 契约测试 / 自检命令 | ✅ 六项体检清单 |
| 06 | 常见错误：直连存储、绕过审计、越权读数据 | ✅ 5 条，含真实案例 |
| 07 | 版本与兼容：v1 冻结意味着什么 | ✅ 含 v2 展望 |
| 08 | 进阶（可选）：自己的宿主与独立 module | ✅ **先跑通 01 再看** |

> **阅读路径**：01 → 02 → 03 → 04 → 06 → 05 → 07 →（需要时）08。
> 06 提到 03 前面，是因为**先知道"哪里会错"，再读"怎么才对"更有效**。

---

## 01 · 五分钟跑通：最小可用插件

目标：写一个插件，让它被内核装载、执行一次动作、留下三条可校验的审计事件，然后卸载。

### 1.1 先看清"挂载"到底是什么

**v1 没有插件加载器。** 没有 `plugins.json`、没有目录扫描、没有动态发现。
插件是**同进程 Go 代码**，挂载点就是宿主程序里的一行：

```go
plugin.Init(ctx, kernel)
```

这意味着两件事，必须在动手前接受：

1. 你要把插件**编译进**宿主的二进制（`import` 进来），不是丢个文件让内核自己发现；
2. "改配置换插件"在 v1 **做不到**——配置驱动加载是 v2 的内容（见第 07 节）。

参考宿主 `cmd/pluginhost` 就是"把这一行补全"的完整例子。你自己写服务时，宿主就是你的服务。

### 1.2 新建插件目录

> 🚨 **先读这一条，能省你半小时**：
> **第一步不要碰 `go.mod`。** 直接在**本仓库内**建插件目录，`import` 天然可用，
> 不需要 `go get`、不需要 `replace`、不需要联网拉模块。
> 只有当你确定要"独立发布到自己的仓库"时，才走 1.6 的进阶路径。

| 路径 | 适用 | 需要动 go.mod 吗 |
|---|---|---|
| **方案 A：本仓库内**（默认，保证跑通） | 照着指南走一遍、给本仓库投稿插件 | **不需要** |
| 方案 B：独立 module（1.6 节） | 长期独立维护、发布到自己的仓库 | 需要（用 `go work`） |

**方案 A：在仓库内建插件包**

```powershell
cd D:\微内核插件架构开源目录        # 必须在这个目录下

# 建目录（名字随意，连字符可用）
New-Item -ItemType Directory -Force -Path .\plugins\my-plugin | Out-Null
```

结构就一个文件：

```
plugins/my-plugin/
└── plugin.go
```

把 1.3 的代码粘进 `plugin.go`，**只需改三处**（其余原样）：

| 改哪里 | 从 | 改成 |
|---|---|---|
| 第一行 `package helloworld` | `helloworld` | `myplugin`（对应目录 `my-plugin`，去掉连字符） |
| `New()` 里的插件名 | `"hello-world"` | `"my-plugin"` |
| `New()` 里的版本 | `"0.1.0"` | 随意，如 `"0.1.0"` |

然后就能编译，**不需要 `go mod tidy`**（依赖已在仓库 `go.mod` 里）：

```powershell
go build ./plugins/my-plugin
```

没输出 = 通过。

> 为什么方案 A 不需要 `go mod tidy`：`plugin_contract` 与 `sdk` 都是**同一个 module 内的包**，
> 不存在"去网上找模块"这一步。真正需要联网的只有 `go.etcd.io/bbolt`，而它已经在仓库的
> `go.mod` / `go.sum` 里锁好了。

**包名规则（新人第二个卡点）**

目录名可以用连字符 `my-plugin`，**但包名不行**——Go 标识符里不允许出现 `-`：

```go
package myplugin      // ✅ 与目录 my-plugin 对应
// package my-plugin  // ❌ 语法错误
```

**环境要求**

```powershell
go version        # 需要 go1.25.0 或更高（bbolt v1.5.0 的要求）
```

低于 1.25 会在 `go build` / `go mod tidy` 报 `requires go >= 1.25.0`——**不是你代码的问题**。

**只允许依赖这两个包**：

```go
import (
    // 注意：包的声明是 `package contract`，与目录名 plugin_contract 不一致。
    // 因此必须起别名，否则代码里要写 contract.X 而不是 plugin_contract.X。
    plugin_contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
    "gitee.com/shenzhen-renaijiao-network_0/tvep/sdk"
)
```

> **踩坑提示（真实发生过）**：不加别名的写法
> `import "…/kernel/plugin_contract"` 编译会报 `undefined: plugin_contract`，
> 因为 Go 用的是**包声明名**（`contract`），不是目录名。补齐别名后即可。

> ⚠️ **禁止**导入 `kernel/audit`、`kernel/metering`、`plugins/audit-bbolt` 等实现包。
> 绕过端口直连存储会写不进哈希链，事后无法举证（第 06 节详述）。

### 1.3 最小可运行代码

下面是 [`plugins/hello-world/plugin.go`](../plugins/hello-world/plugin.go) 的**逐行等价版本**
（只去掉注释；逻辑、字段、字面量与源文件一致，可直接复制）：

```go
package helloworld

import (
    "context"
    "fmt"
    "time"

    plugin_contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
    "gitee.com/shenzhen-renaijiao-network_0/tvep/sdk"
)

type Plugin struct {
    manifest plugin_contract.Manifest
    kernel   plugin_contract.Kernel
}

// New 构造插件，并在构造期校验清单（版本 / 类型 / 权限）。
func New() (*Plugin, error) {
    m, err := sdk.NewManifest(
        "hello-world",                  // 插件名：会出现在审计事件的 subject
        "0.1.0",                        // 插件版本
        plugin_contract.PluginTypeObserver,
        sdk.PermAuditWrite,             // v1 只有三项权限，写审计最常用
    )
    if err != nil {
        return nil, err
    }
    return &Plugin{manifest: m}, nil
}

func (p *Plugin) Manifest() plugin_contract.Manifest { return p.manifest }

// Init：检查端口齐备 → 保存内核引用 → 写一条初始化审计。
func (p *Plugin) Init(ctx context.Context, k plugin_contract.Kernel) error {
    if k == nil || k.Identity() == nil || k.Metering() == nil || k.Audit() == nil {
        return fmt.Errorf("hello-world: kernel ports incomplete")
    }
    p.kernel = k

    return k.Audit().Append(ctx, plugin_contract.AuditEvent{
        Stage:   plugin_contract.StagePlugin,
        Action:  "hello.init",
        Subject: p.manifest.Name,
        Outcome: "ok",
        Detail: map[string]string{
            "version": p.manifest.Version,
            "type":    string(p.manifest.Type),
            "at":      time.Now().UTC().Format(time.RFC3339),
        },
    })
}

// Greet：唯一的业务动作。有副作用 → 必须写审计。
func (p *Plugin) Greet(ctx context.Context, who string) error {
    if p.kernel == nil {
        return fmt.Errorf("hello-world: not initialized")
    }
    return p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{
        Stage:   plugin_contract.StagePlugin,
        Action:  "hello.greet",
        Subject: who,
        Outcome: "ok",
        Detail:  map[string]string{"greeting": "hello, " + who},
    })
}

// Close：必须幂等（重复调用不报错、不重复写审计）。
func (p *Plugin) Close(ctx context.Context) error {
    if p.kernel == nil {
        return nil
    }
    err := p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{
        Stage:   plugin_contract.StagePlugin,
        Action:  "hello.close",
        Subject: p.manifest.Name,
        Outcome: "ok",
    })
    p.kernel = nil
    return err
}

var _ plugin_contract.Plugin = (*Plugin)(nil)   // 编译期断言：少一个方法就编不过
```

三个要点，逐条对应契约：

| 要点 | 为什么 |
|---|---|
| `var _ plugin_contract.Plugin = (*Plugin)(nil)` | 编译期就能发现"少实现一个方法"，不用等运行时 |
| 清单在 `New()` 里校验 | 权限串写错（如 `audit.write.v2`）会在启动时暴露，而不是运行时被策略层拒绝 |
| `Close` 里 `p.kernel = nil` | 保证幂等：第二次调用直接返回 nil，不重复写审计 |

### 1.4 挂载到内核

**方式 A：用参考宿主（最快看到效果）**

```powershell
cd D:\微内核插件架构开源目录        # 必须在仓库根目录执行，否则 data/audit.db 会建到别处
go run ./cmd/pluginhost
go run ./cmd/pluginhost -data data/demo.db   # 演示建议用独立库，别污染证据库
```

`cmd/pluginhost` 已经写好全部装配：打开审计库 → 构造 `identity` / `metering` 端口 → 构造内核 →
`plugin.Init` → `Greet` → `Close`（两次，验证幂等）→ 校验哈希链。

**想让它加载你自己建的 `my-plugin`？改两行就行**（`cmd/pluginhost/main.go`）：

```go
// 改前
helloworld "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/hello-world"
...
plugin, err := helloworld.New()

// 改后（两处，缺一不可）
myplugin "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/my-plugin"
...
plugin, err := myplugin.New()
```

> 若你的插件方法名不叫 `Greet`，同步改 `pluginhost` 里那次业务调用即可。
> **这就是 v1 的"挂载"全部内容：一个 import + 一次 `Init`。**

**方式 B：改配置挂载——v1 不支持**

没有 `plugins.json`。若你在文档或朋友那里看到"改配置就能加载插件"，那说的是 v2 或别的框架。
本仓库的现状是：**插件与宿主一起编译，靠 `import` 决定装谁**。
配置驱动加载已列入决策待办（需要先定跨语言机制与插件隔离方案）。

> **想写自己的宿主？** 那是进阶话题（需要自己装配内核、处理生命周期），
> 已移到 **第 08 节**。**先把 01 跑通再说**——这一节只保留一条最短路径。

### 1.5 常见翻车：`main.go` 相关（2026-11-13 真实报错）

新人在"最后一步 `go run main.go`"时最容易出问题，因为**把不该拼的东西拼在了一起**：

| 报错原文 | 真实原因 | 正确做法 |
|---|---|---|
| `assignment mismatch: 2 variables but 1 value` | `sdk.NewManifest` 返回 **`(Manifest, error)`** 两个值，写成了 `m := sdk.NewManifest(...)` | `m, err := sdk.NewManifest(...)` 并检查 `err` |
| `undefined: plugin_contract` | import 漏了包别名 | `plugin_contract "…/kernel/plugin_contract"` |
| `undefined: contract` | 用了 `sdk.X` 别名却写了 `contract.X` | 二选一，**同一文件别混用**：要么全 `plugin_contract.`，要么全用 `sdk.` 的别名 |
| `package helloworld is not a main package` | 把 1.3 的**插件文件**存成了 `main.go` | 插件文件就叫 `plugin.go`，包名是 `myplugin`/`helloworld`；`main.go` 只能有一个且必须 `package main` |
| `function main is undeclared in the main package` | 把某段"片段"当成了完整文件 | 用 `cmd/pluginhost` 跑；片段只出现在 08 节，且必须在 `func` 内使用 |
| `undefined: ctx` / `undefined: k` | 同上：片段里的外部变量不存在 | 同上 |

**一句话**：`plugin.go`（插件）和 `main.go`（宿主）是两个不同角色，不要混。
本仓库的宿主已经给好了（`cmd/pluginhost`），**你只需要写插件**。

### 1.6 期待看到的终端日志

```powershell
go run ./cmd/pluginhost
```

```
契约版本：tvep/v0alpha1
审计库：data/audit.db（启动时已有事件 7 条）
插件清单：name=hello-world version=0.1.0 type=observer permissions=[audit.write]
插件 hello-world v0.1.0 已装载
业务调用完成：hello.greet subject=world
插件已卸载（Close 调用两次，第二次无副作用）
审计事件：7 → 10（新增 3 条）
哈希链：通过
events=10
chain=ok
```

> **2026-11-13 实测通过**：`新增 3 条` 与预期完全一致，`chain=ok`。
> 前缀里的"已有事件数"是相对值，随你的库变化，**只有 `新增 3 条` 是固定断言**。

**逐行核对表**（数字随你库里已有事件数变化，`新增 3 条`是固定的）：

| 行 | 说明 |
|---|---|
| `契约版本：tvep/v0alpha1` | 插件声明的 APIVersion 与内核一致，否则 `Manifest.Validate()` 会拒绝 |
| `插件清单：…permissions=[audit.write]` | 权限必须在已冻结的三项之内 |
| `新增 3 条` | `hello.init` + `hello.greet` + `hello.close`；第二次 `Close` 不增加 |
| `哈希链：通过` / `chain=ok` | 三条事件已进链且自洽——这是"插件动作可举证"的最小证明 |

### 1.7 三分钟自检清单

```powershell
# ① 编译期契约断言（少实现方法会直接编不过）
go build ./plugins/hello-world ./cmd/pluginhost

# ② 跑一遍，看新增事件数是否为 3
go run ./cmd/pluginhost

# ③ 用只读校验确认链没断（不影响正在运行的服务）
go run ./cmd/kernelctl -verify-only -json -data data/audit.db

# ④ 确认三条事件确实落库、且能导出成 CSV
curl.exe -s -o NUL -w "%{http_code}`n" -H "Authorization: Bearer <exporter-key>" `
  "http://127.0.0.1:8080/api/v1/audit/export.csv?action=hello.greet"
```

第 ③ 步的 JSON 里应看到 `"audit":{"chain_ok":true,...}`，第 ④ 步应为 `200`。

> **运维提醒：演示插件不要写进"证据库"。**
> `pluginhost` 支持 `-data`，建议给示例单独用一个库：
>
> ```powershell
> go run ./cmd/pluginhost -data data/demo.db
> ```
>
> 理由：`hello.greet` 这类演练事件会混进主审计链。链本身不会因此失效，
> 但把 `docs/evidence/` 里那份报告与"一堆 hello 事件"放在一起，观感与解释成本都很差。
> **证据库只写业务事件，演示库随便折腾。**

### 1.8 下一步

- 想让插件**读**身份或计量 → 第 02 节（三端口）；
- 想搞清楚"为什么每次动作都要写审计" → 第 03 节；
- 想知道权限写错会怎样 → 第 04 节；
- 想知道哪些写法会被内核判定为"危险插件" → 第 06 节（**建议先读这一节**）。

---

## 02 · 契约三端口

> 这一节表面在讲接口签名，实际在讲**立场**：内核只让插件"看见与记账"，不让它"改账本、动钱、造身份"。
> 那些看起来"缺失"的方法，才是这个协议真正值钱的地方。

### 2.1 `Kernel` 为什么只有一个结构体、三个访问器

```go
type Kernel interface {
    Identity() IdentityPort
    Metering() MeteringPort
    Audit() AuditPort
}
```

**就这三个，没有第四个。** 没有 `Config()`、没有 `Storage()`、没有 `Raw()`、没有 `Escape()`。

原因是工程性的：**接口每多一个方法，就多一条可以绕过约束的路**。
一个 `Raw() *bolt.DB` 就能让前面所有设计失效——插件可以直连存储、伪造事件、跳过权限。
所以 `Kernel` 刻意窄到"只够做正经事"。

### 2.2 三端口总览

| 端口 | 方法 | 语义 | 缺了什么（关键） |
|---|---|---|---|
| `IdentityPort` | `Resolve` / `OwnerOf` / `Verify` | **看**身份与责任归属 | 没有 `Register` / `Revoke` |
| `MeteringPort` | `Usage` / `Consumptions` | **算**用量 | 没有 `Record` / `Write` |
| `AuditPort` | `Append` | **记**流水 | 没有 `Query` / `Update` / `Delete` |

三个动词可以概括：**看、算、记**。没有"改"、没有"转"、没有"删"。

下面逐个说清"为什么少"，并且说明**这些限制如何保护插件作者自己的数据价值**。

---

### 2.3 端口一：`IdentityPort` —— 能看身份，不能造身份

```go
type IdentityPort interface {
    Resolve(ctx context.Context, id ActorID) (Actor, error)      // 查主体
    OwnerOf(ctx context.Context, id ActorID) (Actor, error)      // 查决策归属链的根
    Verify(ctx context.Context, credential []byte) (Actor, error) // 校验凭证
}
```

**为什么没有 `Register` / `Revoke`**

| 如果开放了会怎样 | 后果 |
|---|---|
| 插件可 `Register` | **身份通胀**：插件能凭空造出主体，然后给自己记账、给自己分钱 |
| 插件可 `Revoke` | **互相伤害**：一个插件能吊销别人的凭证，把竞争对手踢下线 |

身份是**治理资产**，不是运行时资源。谁能成为主体、谁被吊销，必须由平台方（内核 + 管理接口）决定，
不能交给任意插件。

> ⚠️ **诚实说明**：v1 的 `identity.Registry` **没有 `Revoke` 能力**。
> 吊销实际发生在 HTTP 层的 `keyStore`（`revoked_keys` 桶 + 哈希链锚定）。
> 给内核加 `Revoke` 属于契约变更，已列入待办。见 04 节 4.4 的同类说明。

**`OwnerOf` 的商业意义**：它回答"这个智能体的行为最终由谁负责"。
结算与追责都依赖它——出事时不能只找到"某个 agent"，要能找到背后的企业/开发者。

---

### 2.4 端口二：`MeteringPort` —— 能算用量，**不能写用量**

```go
type MeteringPort interface {
    Usage(ctx context.Context, q UsageQuery) (UsageRecord, error)
    Consumptions(ctx context.Context, q ConsumptionQuery) ([]Consumption, error)
}
```

**注意：接口里连一个写方法都没有。** 这不是"还没来得及加"，是**永远不会有**。

#### 为什么这是红线

计量数据是**钱的计算依据**。分账要算"谁该得多少"，第一步就是"谁用了多少"。
如果插件能写计量：

```
插件 A 写下：actor=我 用了 100 万词元（实际 0）
→ 分账时插件 A 分走 100 万词元的收益
→ 分账系统本身没有说谎，它只是忠实执行了被污染的输入
```

**污染源一旦进入计量，整条分账链的每一个环节都是"正确的错误"。**
因此计量写入权仅存在于内核侧（`kernel/metering`），对外只暴露读。

一个类比：**会计可以查账，但不能自己填发票。**

#### 这如何保护插件作者

看起来"限制插件"，实际是**保护所有插件的数据定价权**：

| 没有这条限制 | 有这条限制 |
|---|---|
| 谁都能给自己刷用量 → 词元价值崩塌 → 大家的收益都被稀释 | 用量只能由内核按真实调用记录生成 |
| 客户不敢接入（"我怎么知道你没多算我钱"） | 客户能接受计量结果，因为写入权不在被计费方手里 |
| 分账结果无法自证 | 分账依据可追溯到内核计量事实 + 审计链 |

**计量的可信度决定所有插件数据的定价能力。** 写入权不在被计费方手中。

> 你**可以**读到 `Consumptions` 明细（含 `IdempotencyKey`，用于去重），
> 但读到的永远是内核记下的，不是别人可以改的。

---

### 2.5 端口三：`AuditPort` —— 能写审计，**不能读审计**

```go
type AuditPort interface {
    Append(ctx context.Context, e AuditEvent) error
}
```

**只有一个方法。** 没有 `Query`、没有 `Update`、没有 `Delete`、也没有 `Verify`。

#### 为什么不能读（两类风险）

**风险一：侧信道 —— 插件能推断"别人的生意"**

审计事件里有 `ActorID`、`Subject`、`Detail`（用量、金额、资源标识）。
如果插件能任意查询审计库，它就能：

- 统计竞争对手每天被调用多少次 → **推断其收入规模**；
- 看到客户的业务标识 → **知道谁在用谁的插件**；
- 按 `Action` 聚合出平台整体流量 → **推断平台经营状况**。

这些信息对插件作者本人没有一分钱好处，但**对竞争者极有价值**。
开放读，等于把平台的商业情报分发给所有插件。

**风险二：自证清白 —— 能读就能"选择性记录"**

审计的价值来自"无法被记录方操纵"。如果插件能读，它就能：

```
先查：我这条动作会不会触发告警？
若会 → 换个写法，绕过检测后再写一条看起来正常的
```

**只写不读**，让插件无法根据审计内容调整自己的留痕行为。
这和"证人不能自己写笔录"是同一个道理。

#### 为什么不能改/删

这条不用多解释：**能擦掉自己痕迹的审计，不是审计。**

实现层还有一层保障：每条事件与**前一条的哈希**一起写进 bbolt（`audit.ChainHash`），
`-verify-only` 一跑，被改过的历史立刻暴露。就算有人绕过 `AuditPort` 直连文件改数据（06 错误 2），
链也会断——**这是最后一道防线，不是唯一一道。**

#### 这如何保护插件作者

审计是**互信的凭证**：

| 场景 | 没有"只写不读" | 有"只写不读" |
|---|---|---|
| 客户质疑"你到底做了什么" | 你说"我记了日志"（但日志你能改） | 你说"在内核链上，你可以自己跑 `-verify-only` 核" |
| 插件之间互相甩锅 | 谁的记录都可疑 | 谁的记录都由内核锚定 |
| 出了问题要举证 | 各自出各自的日志 | 一条链，一个结论 |

**能被第三方独立校验的记录，才是资产；能被自己修改的记录，只是说法。**

> 需要读审计的场景（合规报表、运营看板）走 **HTTP 面**：
> `api.v1.audit.records` / `api.v1.audit.export`，需要独立的 API Key 与路由权限（见 04 节）。
> 这与"插件能不能读"是两件事。

---

### 2.6 契约里为什么没有 `transfer`（合规红线）

整个契约里**不存在任何"转账 / 划拨 / 动账"方法**。不是遗漏，是法律边界：

| 我们做的 | 我们不做的 |
|---|---|
| 生成**结算凭证**（谁该得多少、依据是什么、哈希可验） | 持有资金 |
| 把凭证结构交给资金通道方 | 执行划拨 |
| 记录分账依据与归属 | 沉淀资金池 |

**为什么不能在内核里"顺便转一下"：**

1. **支付业务许可**：代客划拨资金涉及支付业务准入，需要持牌。内核不是支付机构。
2. **资金池风险**：一旦资金在内核里停留，"沉淀资金"就产生了——那是另一套监管要求。
3. **责任边界**：出问题时，"凭证算错了"是技术问题，"钱转错了"是资金事故，处置路径完全不同。

所以 `kernel/settlement` 只做一件事：**签发凭证**。凭证是"算账结果"，不是"钱"。
划拨由持牌机构执行，内核只把凭证交给它。

**这条与插件作者的关系**：你写分账插件时，算出来的结果只能是**凭证**。
想"直接把钱打给某人"——协议不支持，也不该支持。

---

### 2.7 一句话总结这节的哲学

> **端口只让你"看见与记账"：**
> **看得见身份**（能判责）、**算得出用量**（能算钱）、**记得下流水**（能举证）。
> **但你不能改账本、不能造身份、不能动钱。**

这三条不是限制功能，是**让"数据可定价、凭证可举证"成立的前提**。
少一条，整条链的可信度就塌了。

---

### 2.8 常见误用（与 03 / 06 呼应）

| 误用 | 为什么错 | 正确做法 |
|---|---|---|
| 想让插件"顺便记一下用量" | `MeteringPort` 没有写方法；绕过它自建计量 → 分账依据不可信 | 用量由内核按真实调用生成；插件只读 |
| 想读审计做"实时告警" | 插件不能读审计（侧信道 + 自证清白） | 走 HTTP 面 `audit.records`，配独立 Key |
| 想在内核里"直接完成打款" | 触碰支付业务许可与资金池红线 | 内核只签发凭证，划拨交持牌机构 |
| 想用 `Kernel` 之外的入口（反射 / 全局变量）拿内核对象 | 绕过接口 = 绕过所有约束 | 只用 `Init(ctx, k)` 拿到的那一个 `Kernel` |

### 2.9 自检

```powershell
# 确认你的插件只用了三个端口、且没有绕道
Select-String -Path .\plugins\your-plugin\*.go -Pattern 'k\.Identity\(\)|k\.Metering\(\)|k\.Audit\(\)'
Select-String -Path .\plugins\your-plugin\*.go -Pattern 'bolt\.|audit-bbolt|os\.OpenFile|unsafe|reflect'
```

第二条**必须为空**。有输出就是越界，详见 06。

## 03 · 审计是硬要求

> 06 反复说"别绕过审计"。这节讲**正确路径长什么样**：什么时候写、字段怎么填、写多少条、什么不能写。

### 3.1 为什么这是硬要求，而不是"最佳实践"

审计要能回答三个问题，缺一个都不算证据：

| 问题 | 靠什么字段回答 |
|---|---|
| **谁**做的？ | `ActorID`（行为主体）+ `Subject`（被作用对象） |
| **什么时候**？ | `At`（内核填，插件不传） |
| **做了什么、结果如何**？ | `Action` + `Outcome` + `ReasonCode` + `Detail` |

而且这三个答案必须**不可改**：内核把每条事件连同前一条的哈希一起写进 bbolt（`audit.ChainHash`），
`-verify-only` 一跑，改过的记录立刻暴露。**文本日志做不到这一点**（见 06 错误 3）。

### 3.2 `AuditPort` 为什么只有一个方法

```go
type AuditPort interface {
    Append(ctx context.Context, e AuditEvent) error
}
```

**没有查询、没有修改、没有删除**——这是刻意的：

- 不能查询 → 插件无法通过审计库做侧信道探测（"别人用了多少"这类信息只能走 `MeteringPort`）；
- 不能修改 → 插件无法擦除自己的痕迹；
- 只有一个入口 → 想留痕就必须经过内核，实现无法被绕过（除非直连存储，那是 06 错误 2）。

### 3.3 字段怎么填

```go
e := plugin_contract.AuditEvent{
    // At / ID 由内核补全，插件不要传（传了会被覆盖或忽略）
    Stage:      plugin_contract.StagePlugin,   // 见下方"Stage 怎么选"
    Action:     "hello.greet",                 // 稳定、可聚合，见下方命名约定
    ActorID:    actorID,                       // 谁做的；拿不到时留空，别填假值
    Subject:    who,                           // 被作用的对象
    Outcome:    "ok",                          // 只能四选一
    ReasonCode: "",                            // 机器可读的稳定码，见下
    Detail:     map[string]string{"greeting": "hello, " + who},
}
```

**`Stage` 怎么选**

| 取值 | 什么时候用 |
|---|---|
| `StagePlugin` | **默认**。绝大多数插件用它 |
| `StageSettlement` | 你实现的正是"分配结算"环节（如分账插件），语义上属于该阶段 |
| `StagePolicy` / `StageMetering` / `StageIdentity` | 只有当你替代的是内核对应环节的实现时才用，并在 `Manifest.Description` 里写清 |

不要为了"显得高级"而乱选 stage——按阶段聚合的报表会因此失真。

**`Action` 命名约定**

```
<domain>.<verb>            例：hello.greet、split.calculate、risk.evaluate
<domain>.<object>.<verb>   复杂时用三段：split.pool.release
```

三条硬要求：**全小写、用点分隔、发布后不改名**。
它是统计口径（`security_events_by_action` 按它聚合），改名等于历史数据断档。

**`Outcome` 只能是四个值之一**（契约已固定）：

| 值 | 含义 | 典型场景 |
|---|---|---|
| `ok` | 成功完成 | 正常业务动作 |
| `error` | 执行失败 | 下游报错、校验不通过 |
| `allow` | 放行判定 | 策略类插件的裁决结果 |
| `deny` | 拒绝判定 | 同上，拒绝分支 |

**`ReasonCode`**：给机器看的稳定码，如 `timeout`、`quota_exceeded`、`invalid_input`。
**不要把自由文本塞进来**——那会让统计与告警规则无法写。人类可读的话放 `Detail`。

**`Detail`**：只放**摘要**。键名同样要稳定（下游可能按 key 取值）。

### 3.4 `Detail` 里绝对不能放什么

| 禁止 | 原因 | 正确做法 |
|---|---|---|
| 明文 API Key / 口令 / 私钥 | 审计库会被导出、备份、发给第三方 | 用掩码：`tk_r***`（参考 `maskKey()`） |
| 完整 IP | IP 属个人信息，最小必要原则 | 脱敏 + 摘要：`203.0.113.x` + `sha256` 前 8 字节（参考 `anonymizeIP()`） |
| 身份证 / 手机号 / 病历 | 《个人信息保护法》 | 存内部 ID，不存原值 |
| 完整请求体 / 响应体 | 体积大，且极易夹带敏感信息 | 只存长度、哈希、关键字段 |
| 大段自由文本 | 撑大链、拖慢深检 | 摘要 + 引用 ID |

判据一句话：**假设这条审计明天会被导出并发给客户，你还敢写进去吗？**

### 3.5 写多少条：密度原则

| 场景 | 建议条数 |
|---|---|
| 一次业务动作（成功或失败） | **1 条** |
| 有明确起止的长流程 | 2 条（start / finish，带同一个 `Detail["flow_id"]`） |
| 内部函数调用 | **0 条** ——别给每个 if 分支写审计 |
| 高频循环（如逐条处理 1000 个对象） | 汇总 1 条（`Detail["count"]`），或按批写 |

原因：`Append` 是 bbolt 写事务，**单写者 + 独占锁**。写太密会拖慢整个服务，
还可能与 `kernelctl`、冷备脚本抢锁。**审计不是调试日志，不需要覆盖每一行代码。**

### 3.6 失败也必须写

```go
if err := doSomething(ctx); err != nil {
    // ❌ 错误：失败就 return，链上只留下成功记录
    return err
}
```

```go
if err := doSomething(ctx); err != nil {
    // ✅ 正确：失败是一次事实，也是一次要留痕的事实
    _ = p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{
        Stage:      plugin_contract.StagePlugin,
        Action:     "hello.greet",
        Subject:    who,
        Outcome:    "error",
        ReasonCode: "downstream_failed",
        Detail:     map[string]string{"error": truncate(err.Error(), 200)},
    })
    return err
}
```

**为什么**：事后复盘时，"这件事没做成"和"这件事没发生"是两回事。
只记成功，等于把失败从历史上抹掉——而这恰恰是审计最该记住的部分。

### 3.7 重复动作：幂等键

同一动作可能被重试（网络超时、客户端重发）。如果每次都写一条，事件数会虚高。

```go
Detail: map[string]string{
    "idempotency_key": requestID,   // 调用方带来的唯一 ID
}
```

**不要**试图在插件里做去重缓存（内存态、重启即失效）。
正确做法是带上幂等键，由**消费方**（报表、结算）按 key 去重。

### 3.8 自检：证明"我的插件动作都在链上"

```powershell
# ① 全链校验：链必须自洽
go run ./cmd/kernelctl -verify-only -json -data data/demo.db

# ② 按动作过滤导出，看你的插件是否真写进去了
curl.exe -s -o NUL -w "%{http_code}`n" -H "Authorization: Bearer <exporter-key>" `
  "http://127.0.0.1:8080/api/v1/audit/export.csv?action=hello.greet"

# ③ 看统计：你的 Action 应该出现在 security_events_by_action 里
go run ./cmd/kernelctl -verify-only -json -data data/demo.db | Select-String "hello\."
```

第 ③ 步能看到 `"hello.greet": N`，说明事件已进链且可被聚合——
**这就是"可举证"与"有日志"的区别。**

### 3.9 三条最容易写错的地方（与 06 呼应）

| 写法 | 问题 | 对应 06 条目 |
|---|---|---|
| 只在成功分支 `Append` | 失败不留痕，历史被美化 | 3.6 |
| `Detail` 里塞 `map` 全量请求 | 泄密 + 链膨胀 | 3.4 |
| 每个内部函数一条审计 | 写放大，拖慢服务 | 3.5 |

## 04 · 权限声明（Manifest / Routes）

> 这一节有一个**必须先认清的前提**：项目里存在**两条互相独立的授权面**。
> 把它们混为一谈，会写出"看起来严密、实际没接线"的文档。

### 4.1 两条授权面：别混着讲

| | 面 A：插件权限面 | 面 B：HTTP 路由面 |
|---|---|---|
| 声明位置 | `Manifest.Permissions`（插件清单） | `data/api-keys.json` 的 `routes` 字段 |
| 授权对象 | **同进程插件**（Go 代码） | **HTTP 调用方**（持 API Key 的客户端） |
| 权限串 | `identity.read` / `metering.read` / `audit.write`（v1 冻结三项） | `api.v1.audit.records` / `api.v1.audit.export` / `api.v1.admin.revoke` |
| 判定点 | `contract.Manifest.Validate()`（构造期） | `cmd/apiserver` 的 `service.allowed()`（每请求） |
| 强制程度 | **v1 只做声明 + 清单校验；运行时未按清单拦截端口调用**（见 4.4） | **已实测强制**：403 + `http.authz.deny` 审计 |
| 状态 | 部分实现（见 4.4 的诚实说明） | 完整（2026-11-11 实测） |

**插件不会"调用路由"。** 同进程插件用的是 `Kernel` 上的三个端口（面 A）；
只有走 HTTP 的客户端才有"路由"概念（面 B）。下面分开讲。

### 4.2 最小权限原则：为什么默认没有权限

`Manifest.Permissions` **默认是空数组**——不声明，就什么都不能做。这不是偷懒，是三条理由：

1. **权限是"能力"的代理**，能力一旦给出就收不回。内核把 `Kernel` 交给插件后，
   插件在生命周期内一直持有它；清单是**唯一**在交付之前可以拒绝的时机。
2. **声明即审计口径**：清单会进 `hello.init` 这类事件的 `Detail`，
   事后能回答"这个插件当初申请了什么"。没有声明的能力，事后无从追责。
3. **失败要早**：权限串写错（`audit.write.v2`、`settlment.write`）在 `NewManifest()` 就报错，
   而不是等到运行时某个分支才暴露。

```go
// 构造期校验：任一权限不在冻结集合内 → 直接返回错误，插件根本装载不上
m, err := sdk.NewManifest("hello-world", "0.1.0",
    plugin_contract.PluginTypeObserver, sdk.PermAuditWrite)
if err != nil {
    return nil, err
}
```

**反例（本仓库的实测输出）**：`kernelctl` 里故意构造一个非法清单，验证校验真的生效：

```
声明未冻结权限（settlement.write）：清单校验拒绝（正确）
```

### 4.3 三项权限的行为边界

v1 只有三项，全部冻结。**没有"写计量"、没有"转账"、没有"读审计"**——每一项的缺失都是设计决定。

| 权限 | 允许做什么 | **不**允许做什么 | 典型插件 |
|---|---|---|---|
| `identity.read` | `Resolve(id)` 查主体；`OwnerOf(id)` 查决策归属链；`Verify(credential)` 校验凭证 | 注册主体、修改归属、吊销凭证（都在内核内部） | 需要判断"这次操作该记在谁头上"的结算/分账插件 |
| `metering.read` | `Usage(q)` 按时间窗取聚合用量；`Consumptions(q)` 取消耗明细 | **写入**任何计量数据（`MeteringPort` 里根本没有写方法） | 需要按用量算钱的分账插件、报表插件 |
| `audit.write` | `Append(e)` 追加一条审计事件 | 查询、修改、删除审计（`AuditPort` 只有 `Append`） | 几乎所有有副作用的插件 |

**三个"没有"值得单独记：**

- **没有 `metering.write`**：计量写入权只在内核内部。插件能读用量，但不能凭空造用量——
  否则"分账依据"可以被插件自己伪造。
- **没有 `audit.read`**：插件不能读审计库。除了防篡改，也防侧信道
  （否则插件能推断"别人用了多少"）。（注：HTTP 面的 `audit.read` 已列入契约 v2 规划，见 `docs/decisions.md` 决策 10。）
- **没有 `transfer` / `settlement.write`**：内核只签发结算凭证，不搬钱。
  资金划拨交持牌机构。**这条是合规红线，不是技术取舍。**

### 4.4 越权会发生什么（分两种越权）

#### 情况 1：清单本身不合法 → 装载阶段就失败

```go
sdk.NewManifest("bad-plugin", "0.0.1",
    plugin_contract.PluginTypeRisk, "settlement.write")   // 未冻结的权限
```

**结果**：`NewManifest` 返回错误（`ErrPermissionDenied`），插件**装载不上**。
宿主拿不到可用的 `Plugin` 实例，业务一行都跑不了。这是最理想的失败——**错误发生在交付之前**。

#### 情况 2：已合法声明，但运行时会不会被拦？（**v1 的诚实答案**）

**不会。** 这是本仓库当前的真实状态，必须写明：

> v1 里 `Kernel` 把三个端口**直接**交给插件，中间**没有**按 `Manifest.Permissions` 做运行时拦截。
> `kernel/policy` 的 `Authorize()` 目前只被 HTTP 层（面 B）间接使用；
> 插件每调用一次 `k.Audit().Append(...)`，内核并不会去查"这个插件声明了 `audit.write` 吗"。

这意味着两件事：

| 事实 | 后果 |
|---|---|
| 声明缺失**不会**在运行时被自动拒绝 | 一个没声明 `audit.write` 的插件，代码里仍能成功 `Append` |
| 清单的价值目前是**契约声明 + 校验 + 审计留痕**，不是运行时沙箱 | 不能对外宣称"插件权限已被运行时强制" |

**为什么没做**：运行时拦截需要在内核与插件之间插一层权限装饰器（permission-decorated Kernel），
并对每次端口调用走 `policy.Authorize` + 写一条 `outcome=deny` 的审计。
这属于契约语义扩展（与决策 10 的 `audit.read` 同批），需要先拍板。已列入待办。

**过渡期的替代手段**（今天就该用）：

1. **代码审查硬规则**：`plugins/` 下出现 `bolt.` / `plugins/audit-bbolt` / `os.OpenFile` 即拒；
2. **清单与代码交叉核对**：`Init` 里只按声明取端口（示例见 `plugins/hello-world`）；
3. **审计侧反查**：用 `-verify-only -json` 看 `events_by_stage`，
   若某插件产生了它没声明对应权限的事件（例如没声明 `audit.write` 却出现 `plugin.*` 事件），即视为违规。

#### 情况 3：HTTP 调用方越权 → **403 + 安全审计**（这一条已实测）

这才是"返回 403 并记录安全审计"的真实所在——它防的是**调用方**，不是插件：

```powershell
# 用只有 records 权限的 Key 去调导出接口
curl.exe -s -X POST -H "Authorization: Bearer tk_reader_..." ...
```

```json
{"error":"route not granted for this api key","status":"forbidden"}
```

**同时**写一条审计事件（`cmd/apiserver` 的 `writeDenyAudit`）：

| 字段 | 值 |
|---|---|
| `Stage` | `policy` |
| `Action` | `http.authz.deny` |
| `Outcome` | `deny` |
| `ReasonCode` | `route_not_granted` |
| `Detail` | `key_id`（脱敏）、`actor_kind` |

**这条审计是同步写的**（不是异步），因为越权往往是配置错误或内部越界，
必须保证"拒绝"和"留痕"同时成立——否则会出现"拒了但查不到谁被拒"。

**注意审计策略的差别**（来自 06 的同一原则）：

| 拒绝类型 | 是否写审计 | 原因 |
|---|---|---|
| 认证失败（401） | **不写**，只计数 | 攻击者可产生无限次，写库即自毁 |
| 越权（403） | **写 1 条摘要** | 频次可控，且必须能追查 |
| 限流（429） | **不写**，只计数+告警 | 同上，防日志放大 |

### 4.5 自检清单

```powershell
# ① 清单合法：权限串只在冻结集合内
go build ./plugins/your-plugin

# ② 清单与代码一致：代码里只用了声明过的端口能力
Select-String -Path .\plugins\your-plugin\*.go -Pattern 'k\.Identity\(\)|k\.Metering\(\)|k\.Audit\(\)'

# ③ 审计侧反查：你的插件产生的事件是否符合声明
go run ./cmd/kernelctl -verify-only -json -data data/demo.db | Select-String "your-plugin"
```

第 ② 步要求：出现在代码里的端口调用，必须能在 `Manifest.Permissions` 找到对应项。
**多了就是超范围，少了就是白声明。**

### 4.6 三条最容易出错的写法

| 写法 | 问题 | 正确做法 |
|---|---|---|
| 一次性申请三项权限"反正都可能有" | 违反最小权限，事后无法解释 | 按实际调用申请；用不到就不写 |
| 声明了 `audit.write` 却直连 bbolt 写 | 权限形同虚设，且不进链（06 错误 2） | 一律走 `k.Audit().Append` |
| 以为"没声明就不能用"是运行时保证 | **v1 不成立**（见 4.4 情况 2） | 靠 review 与审计反查兜底，等 v2 权限装饰器 |

## 05 · 本地验证（提交前体检）

> 这一节是一张**清单**，不是教程。每条命令都对应一个"能测出来的错误"，跑完全绿再提交。

### 5.1 体检清单（六项）

| # | 检查 | 命令 | 不通过的典型原因 |
|---|---|---|---|
| 1 | 能不能编译 | `go build ./...` | 漏包别名（06 错误 1） |
| 2 | 静态检查 | `go vet ./...` | 用了未使用的变量、错误格式串 |
| 3 | 契约测试 | `go test -count=1 ./kernel/plugin_contract` | 权限串/清单字段写错 |
| 4 | 你自己的测试 | `go test -count=1 ./plugins/your-plugin` | 插件逻辑错误 |
| 5 | 审计链自洽 | `go run ./cmd/kernelctl -verify-only -json -data <db>` | 链被改过 / 文件损坏 / 版本不符 |
| 6 | 没绕道 | `Select-String ... bolt.|audit-bbolt|os.OpenFile` | 直连存储（06 错误 2） |

**1–4 是必跑项，5–6 建议每次提交都跑**（尤其 6，它防的是最严重的一类错误）。

### 5.2 编译与静态检查

```powershell
go build ./...
go vet ./...
```

两者**成功时都是完全静默**（直接回到提示符）。看到任何输出即为问题。

```powershell
# 只看你的插件与参考宿主
go build ./plugins/your-plugin ./cmd/pluginhost
go vet ./plugins/your-plugin
```

> 提醒：`go build ./...` 会把 `cmd/`、`kernel/` 全部编一遍，几秒钟。
> 只改插件时用上面那两行更快。

### 5.3 契约测试：怎么跑、跑哪些

**契约包本身**（验证类型与清单校验逻辑没被改坏）：

```powershell
go test -count=1 ./kernel/plugin_contract
go test -count=1 ./kernel/plugin_contract -v            # 看每个用例名
```

**只跑与权限/清单相关的用例**（改动词过滤，不要跑全量浪费时间）：

```powershell
go test -count=1 ./kernel/plugin_contract -v -run 'Manifest|Permission'
```

**你自己的插件包**：

```powershell
go test -count=1 ./plugins/your-plugin -v
```

> ⚠️ 如果你的插件包还没有测试文件，`go test` 会显示 `[no test files]` ——
> **那不算通过，那是没测。** 至少写一个用例：构造插件 → `Init` → 断言清单合法 → `Close` 幂等。

`-count=1` 的作用：**禁用测试结果缓存**。Go 默认会缓存通过的测试结果，
改完代码再跑可能直接复用旧结果——这对"我要确认现在是对的"这个目的是有害的。

### 5.4 审计链自洽：`-verify-only -json`

这是整套验证里**最独特的一条**：它证明"你的插件留下的记录没有被改过、且能自洽校验"。

```powershell
# 人类可读
go run ./cmd/kernelctl -verify-only -data data/demo.db

# 结构化（推荐：可存档、可 diff、可给客户看）
go run ./cmd/kernelctl -verify-only -json -data data/demo.db
```

成功时 stdout **只有 JSON**：

```json
{
  "tool": "kernelctl",
  "generated_at": "2026-11-13T03:20:00Z",
  "data_path": "D:\\...\\data\\demo.db",
  "audit": {
    "events": 10,
    "chain_ok": true,
    "first_event_at": "2026-11-13T03:18:41Z",
    "last_event_at": "2026-11-13T03:19:02Z"
  },
  "revocations": { "total": 0, "anchored": 0, "unanchored": 0,
                   "missing_anchor": 0, "mismatched": 0, "ok": true },
  "security_events_by_action": { "hello.greet": 1, "hello.init": 1, "hello.close": 1 },
  "events_by_stage": { "plugin": 3 },
  "verdict": "pass"
}
```

**四个必看字段：**

| 字段 | 期望 | 不满足说明什么 |
|---|---|---|
| `audit.chain_ok` | `true` | 链断了：有人改过事件，或文件损坏 |
| `revocations.ok` | `true` | 吊销列表与链对不上（仅在你用过吊销功能时相关） |
| `security_events_by_action` | 含你的插件 Action | 你的审计没写进去，或 Action 名写错 |
| `verdict` | `"pass"` | 任一校验失败；看 `fail_reason` |

**两个使用要点：**

1. **只读打开**：它不会与正在运行的服务抢写锁，**可以随时跑**，不需要停服务；
2. **退出码可用**：`verdict=fail` 时退出码为 1，可直接用于 CI：

```powershell
go run ./cmd/kernelctl -verify-only -json -data data/demo.db | Out-Null
if ($LASTEXITCODE -ne 0) { throw "audit verification failed" }
```

> PowerShell 5.1 的 `>` 默认写 UTF-16LE。要存文件请用：
> `... | Out-File -FilePath report.json -Encoding utf8`

**如果报"可能被其他进程占用"**：说明有写入方（服务/`kernelctl`/`tamper`）正持有写锁。
重试即可，不要为了跑校验去停服务——`-verify-only` 本来就是只读的，
它失败只说明**那一刻**有人在写。

### 5.5 没绕道：静态扫描

```powershell
# 必须为空（以下任一出现即为违规）
Select-String -Path .\plugins\your-plugin\*.go `
  -Pattern 'bolt\.|audit-bbolt|os\.OpenFile|unsafe|reflect'

# 权限与代码交叉核对：出现了哪个端口，就要有对应声明
Select-String -Path .\plugins\your-plugin\*.go `
  -Pattern 'k\.Identity\(\)|k\.Metering\(\)|k\.Audit\(\)'
```

**判读方法**：

| 扫描结果 | 含义 |
|---|---|
| 第一条有输出 | 直连存储/反射绕过 → 违反 06 错误 2，**不要提交** |
| 第二条有 `k.Audit()`，但清单里没有 `audit.write` | 白声明或少声明 → 修正清单 |
| 第二条有端口调用，清单 permissions 为空 | 权限与实现不符 |

### 5.6 一条可执行的完整流水（复制即用）

```powershell
cd D:\微内核插件架构开源目录

# 1) 编译 + 静态检查（静默即通过）
go build ./...
go vet ./...

# 2) 测试（-count=1 禁用缓存）
go test -count=1 ./kernel/plugin_contract ./plugins/your-plugin

# 3) 跑一次插件，确认审计增量
go run ./cmd/pluginhost -data data/demo.db

# 4) 校验链，并确认你的 Action 出现在统计里
go run ./cmd/kernelctl -verify-only -json -data data/demo.db |
  Select-String 'hello\.|chain_ok|verdict'

# 5) 违规扫描（应为空）
Select-String -Path .\plugins\your-plugin\*.go -Pattern 'bolt\.|audit-bbolt|os\.OpenFile'
```

**第 3 步的固定断言**：`新增 3 条`（`hello.init` + `hello.greet` + `hello.close`）。
**第 4 步的固定断言**：`"chain_ok": true`、`"verdict": "pass"`，且能看到 `hello.greet` 计数。

### 5.7 失败时怎么读错误

| 现象 | 大概率原因 | 去哪看 |
|---|---|---|
| `undefined: plugin_contract` | 漏包别名 | 06 错误 1 |
| `[no test files]` | 你没写测试，不是"通过" | 5.3 |
| 测试通过但改完代码行为没变 | 忘了 `-count=1`，吃了缓存 | 5.3 |
| `verify-only` 报 opens 失败 | 有写入方持锁 | 5.4 末尾 |
| `chain_ok: false` | 事件被手改 / 文件损坏 | 先 `backup_audit.ps1` 备份，再查 |
| `security_events_by_action` 里没有你的 Action | 审计没写、或 Action 名与代码不一致 | 03 节 3.3（Action 命名约定） |

## 06 · 常见错误

> 这一节比 02（端口定义）更重要。**没人会因为读了定义就不犯错，但每个人都会踩下面的坑。**
> 五条都来自真实经历：第一条是 2026-11-13 写本指南时踩的，其余四条来自内核实现过程中的设计复盘。

| # | 错误 | 会不会被深检验出 |
|---|---|---|
| 1 | 包名与目录名不一致（漏别名） | 编译不过，跑不起来 |
| 2 | 直连 bbolt / 绕过 `AuditPort` | **查不出篡改，也查不到证据** |
| 3 | 自建日志文件当审计用 | 深检完全发现不了；出事时拿不出可核验证据 |
| 4 | `Close` 非幂等 | 能查出"事件数异常"，但多半没人看 |
| 5 | `Init` 里做长耗时初始化 | 查不出；表现为宿主动不动超时 |

---

### 错误 1：包名与目录名不一致，漏写别名

**❌ 错误示例**

```go
import (
    "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

func (p *Plugin) Manifest() plugin_contract.Manifest { ... }
```

**💥 后果**

```
./plugin.go:12:31: undefined: plugin_contract
```

编译直接失败。原因：该目录下的包**声明是 `package contract`**
（见 `kernel/plugin_contract/contract.go:14`），与目录名 `plugin_contract` 不同。
Go 用的是包声明名，不是目录名——所以不写别名时，只能用 `contract.X` 引用。

**✅ 正确做法**

```go
import (
    plugin_contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)
```

**不要做的事**：把 `contract.go` 的 `package contract` 改成 `package plugin_contract`。
那会波及全仓所有 import，属于无收益的破坏性改动。**给别名，是零成本解法。**

> 建议同时保留 `sdk` 里的类型别名（`sdk.Manifest`、`sdk.Kernel`），
> 两者并存没问题，但**同一个文件里别混用**，否则 review 时看不出是同一个类型。

---

### 错误 2：直连 bbolt（绕过 `AuditPort`）

**❌ 错误示例**

```go
// 插件自己打开审计库，直接写 bbolt
db, _ := bolt.Open("data/audit.db", 0o600, nil)
db.Update(func(tx *bolt.Tx) error {
    b, _ := tx.CreateBucketIfNotExists([]byte("my_events"))
    return b.Put([]byte(id), payload)
})
```

比这更隐蔽的一种：导入仓库里的实现包，图省事调用内部方法：

```go
import auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"

store, _ := auditstore.Open("data/audit.db")   // ← 看起来"用了官方包"，其实绕过了端口
store.Append(ctx, ev)                           // ← 事件进了链，但权限/归属都没经过内核
```

**💥 后果**

1. **事件不在审计链上**：`my_events` 桶不参与 `entries` 的哈希链，深检看不见，导出也导不出来；
2. **出事时无法举证**：客户问"谁在什么时候做了什么"，你答不出可核验的答案；
3. **写锁冲突**：bbolt 写模式是独占锁，插件长期持有会让内核、`kernelctl`、冷备脚本全部拿不到文件；
4. **审计链断裂风险**：绕过 `AuditPort` 后，内核无从得知这次操作，审计链只记录了"部分真相"——
   **一条漏记的链，比没有链更危险，因为它看起来完整。**

**✅ 正确做法**

```go
// 只通过内核给的三端口做副作用，并把动作写进审计
return p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{
    Stage:   plugin_contract.StagePlugin,
    Action:  "myplugin.do_something",
    Subject: subjectID,
    Outcome: "ok",
    Detail:  map[string]string{"key": "value"},   // 只放摘要
})
```

**自检方法**：全局搜索插件目录，不应出现 `bolt.`、`bbolt`、`plugins/audit-bbolt`、
`os.OpenFile` 等字眼。出现即视为违规。

---

### 错误 3：自建日志文件，把"有日志"当成"可举证"

**❌ 错误示例**

```go
f, _ := os.OpenFile("myplugin.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
defer f.Close()
fmt.Fprintf(f, "%s did %s\n", who, what)     // 一行行文本，没有任何校验手段
```

**💥 后果**

1. **不可校验**：文本日志没有哈希链、没有前后引用，改一行没人知道；
2. **无法与内核对齐**：内核审计里有 10 条，你的日志里有 9 条，谁对？
   审计时要能回答"这次操作在链上是哪一条"，文本日志给不出这个关联；
3. **深检完全发现不了**：`-verify-only` 只看 `entries` 桶，你的日志不在其中；
4. **合规材料拿不出去**：尽调方要的是"可复跑、可核对"的证据，不是一段日志文件。

**✅ 正确做法**

- **审计**走 `kernel.Audit().Append`（进哈希链，可校验）；
- 确实需要本地 debug 日志时，**明确标注为运维调试**，并在 README 里说明"不作为审计依据"；
- 关键字段（谁、什么、结果、理由码）必须进审计事件的 `Detail`，而不是只写进文本日志。

**判断标准一句话**：**这份日志能不能和 `-verify-only -json` 的输出对上？对不上，就不是审计。**

---

### 错误 4：`Close` 非幂等

**❌ 错误示例**

```go
func (p *Plugin) Close(ctx context.Context) error {
    return p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{   // ← 每次都写
        Stage: plugin_contract.StagePlugin, Action: "hello.close",
        Subject: p.manifest.Name, Outcome: "ok",
    })
}
```

**💥 后果**

1. **事件数对不上**：卸载两次就多一条，`01 节`里"新增 3 条"的断言会变成 4 条、5 条；
2. **统计虚高**：按动作聚合的 `security_events_by_action` 里 `plugin.close` 计数失真；
3. **幂等契约被破坏**：契约明确要求 `Close` 幂等，宿主在异常路径上会重复调用它
   （比如 `defer` 与错误分支各调一次）——此时"多写一条审计"就是脏数据；
4. **掩盖真实问题**：事件数异常时，很难判断是"重复卸载"还是"有别的写入路径"。

**✅ 正确做法**

```go
func (p *Plugin) Close(ctx context.Context) error {
    if p.kernel == nil {
        return nil            // 已关闭：直接返回，不写审计
    }
    err := p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{
        Stage: plugin_contract.StagePlugin, Action: "hello.close",
        Subject: p.manifest.Name, Outcome: "ok",
    })
    p.kernel = nil            // 关键：清空引用，保证第二次调用走上面的分支
    return err
}
```

`cmd/pluginhost` 里**故意连续调用两次 `Close`**，就是为了把这条钉死在示例里：

```
插件已卸载（Close 调用两次，第二次无副作用）
审计事件：7 → 10（新增 3 条）      ← 若是 4 条，就是这里错了
```

---

### 错误 5：在 `Init` 里做长耗时初始化

**❌ 错误示例**

```go
func (p *Plugin) Init(ctx context.Context, k plugin_contract.Kernel) error {
    p.kernel = k
    // 拉取远程配置、预热模型、回放历史数据……几分钟起步
    if err := p.warmUpRemoteConfig(); err != nil {
        return err
    }
    return k.Audit().Append(ctx, ...)   // 审计写在最后
}
```

**💥 后果**

1. **阻塞宿主启动**：`Init` 是同步调用，宿主在它返回前无法对外提供服务；
2. **失败时状态半残**：审计写在最后——如果前面失败了，宿主已经注册了一半资源却没有任何留痕；
3. **超时语义混乱**：调用方带了 `ctx` 超时，你的长任务被中断后可能留下部分初始化状态；
4. **重启放大风险**：每次重启都要等它，`systemd`/计划任务会判定服务启动失败。

**✅ 正确做法**

```go
func (p *Plugin) Init(ctx context.Context, k plugin_contract.Kernel) error {
    if k == nil || k.Audit() == nil {
        return fmt.Errorf("kernel ports incomplete")   // 快速失败
    }
    p.kernel = k
    // 只做轻量校验 + 一条审计；重活放首次调用或后台任务
    if err := k.Audit().Append(ctx, plugin_contract.AuditEvent{
        Stage: plugin_contract.StagePlugin, Action: "hello.init",
        Subject: p.manifest.Name, Outcome: "ok",
    }); err != nil {
        return err
    }
    go p.warmUpAsync(context.Background())   // 后台预热，失败写一条 outcome=error 的审计
    return nil
}
```

**原则**：`Init` 只回答一个问题——"我能不能用"。
"我准备好了没有"是运行期状态，用审计事件表达（`outcome=ok/error`），不要让宿主启动等你。

---

### 附：五条错误的一句话总结

| 错误 | 一句话 |
|---|---|
| 1 包名别名 | 目录叫 `plugin_contract`，包声明叫 `contract`——不起别名就编不过 |
| 2 直连存储 | 你的数据进了库，但没进链；**链上少一条，比没有链更危险** |
| 3 自建日志 | 有日志 ≠ 可举证；对不上深检输出的，都不是审计 |
| 4 `Close` 非幂等 | 宿主会重复调用它，每调一次就是一条脏数据 |
| 5 `Init` 长耗时 | 不要让宿主启动等你的重活 |

## 07 · 版本与兼容

> 容器的承诺很简单：**冻结的东西不会偷偷变；会变的东西，提前说清。**

### 7.1 当前版本号与含义

```go
const APIVersion = "tvep/v0alpha1"
```

| 版本段 | 含义 |
|---|---|
| `tvep` | 协议族名（TVEP 信价协议） |
| `v0` | 主版本 0 —— **alpha 阶段，允许破坏性变更，但每次都会写明迁移方式** |
| `alpha1` | 第一个预览版；接口基本定型，实现仍在补 |

**alpha 不等于随便改。** 我们的做法是：**端口方法只增不减**，语义变更必须走主版本。

### 7.2 `v0alpha1` 冻结了什么（改了就违约）

| 冻结项 | 具体内容 |
|---|---|
| **三个端口的方法集** | `IdentityPort{Resolve, OwnerOf, Verify}`、`MeteringPort{Usage, Consumptions}`、`AuditPort{Append}` |
| **权限串** | 只有 `identity.read` / `metering.read` / `audit.write` |
| **`Kernel` 访问器** | 只有 `Identity()` / `Metering()` / `Audit()` 三个 |
| **`Plugin` 生命周期** | `Manifest() / Init(ctx, Kernel) / Close(ctx)`，`Close` 必须幂等 |
| **`Manifest` 必填字段** | `APIVersion / Kind / Name / Version / Type` |
| **`AuditEvent` 语义** | `Stage` 五个取值、`Outcome` 四个取值（`ok/error/allow/deny`） |
| **"没有的东西"** | 没有 `transfer`、没有 `metering.write`、没有 `audit.read`、没有 `Kernel.Raw()` |
| **`ChainHash` 算法** | 见 7.4 —— 它一变，历史链全部失效 |

**"没有的东西"也冻结**：不是"以后再说"，而是**不打算加**。
有人提"能不能给 `AuditPort` 加个查询"，答案是"走 HTTP 面，别加端口"。

### 7.3 什么会变（以及怎么变）

| 变更类型 | 是否破坏性 | 处理方式 |
|---|---|---|
| 新增端口方法 | **是** | 主版本递增，所有插件需重新编译 |
| 新增权限串（如 `audit.read`） | **是** | 主版本递增；已写入决策 10 的 v2 规划 |
| 改 `AuditEvent` 字段语义 | **是** | 主版本递增 + 迁移说明 |
| 改 `Manifest.Validate()` 规则 | **是** | 主版本递增；现有插件可能装载失败 |
| 改 `ChainHash` | **是（且最严重）** | 历史审计链全部失效，需迁移工具或双算法并存 |
| 插件形态从同进程改为 RPC/WASM | **是** | v2 议题；届时 `Plugin` 接口不变，传输层替换 |
| 加配置驱动加载 | 否（新增能力） | 见 7.5 |

### 7.4 最危险的一条：`ChainHash`

审计事件的哈希 = `SHA256(prev ‖ 时间 ‖ 各字段)`。
**一旦算法变化，历史事件的重算结果不再匹配，`-verify-only` 会判定"链断了"。**

这不是理论风险：如果哪天为了"多存一个字段"而改哈希输入，
所有已归档的审计库会在一夜之间变成"不可校验"的数据——**这在合规场景里等同于销毁证据**。

所以规矩是：**`ChainHash` 的任何改动都必须当作数据迁移项目来做**，
而不是"顺手改一下算法"。升级前先跑：

```powershell
go run ./cmd/kernelctl -verify-only -json -data data/audit.db   # 老库
```

确认 `chain_ok: true` 再动。

### 7.5 插件如何声明兼容性（当前实现的诚实说明）

`Manifest.Validate()` 目前对 `APIVersion` 是**精确匹配**：

```go
if m.APIVersion != APIVersion {
    return fmt.Errorf("%w: got %q want %q", ErrVersionMismatch, m.APIVersion, APIVersion)
}
```

**这意味着：契约版本一变，旧插件立刻装载失败。** 好处是"绝不静默不兼容"，
代价是升级窗口很硬。

**给你的建议：**

1. 插件清单里**写死当前版本**（用 `sdk.NewManifest` 自动带，别手写字符串）；
2. 升级内核后，先在测试环境重编所有插件，再上生产；
3. 需要长期支持时，把依赖的契约版本记在插件 README 里（"此插件需要 `tvep/v0alpha1`"）。

`v2` 计划引入**版本区间协商**（`>=v0alpha1 <v1` 这类声明），届时旧插件不必立刻重编。
在那之前，**精确匹配就是承诺：宁可装载失败，也不假装兼容。**

### 7.6 v2 展望（明确标注"未实现"）

以下都是**规划**，不是能力。写在这里是为了让你知道"哪些限制是暂时的"。

| 议题 | 现状 | v2 方向 | 相关决策 |
|---|---|---|---|
| 跨语言插件（Python/Java/TS） | **不支持**，只能 Go 同进程 | RPC / WASM / 子进程三选一（未选型） | 待定 |
| 配置驱动加载（`plugins.json`） | **不存在**，插件与宿主一起编译 | 引入清单发现 + 加载器；依赖跨语言机制先定 | 待定 |
| 插件权限运行时强制 | **未接线**：`Kernel` 裸交给插件（见 04 节 4.4） | 权限装饰器：每次端口调用走 `policy.Authorize` + 写 deny 审计 | 与决策 10 同批 |
| 插件可读审计 | **不允许** | 是否开放 `audit.read` 给插件仍未定；HTTP 面已有该能力 | 决策 10 |
| 内核 `identity.Revoke` | **未实现**，吊销在 HTTP 层 `keyStore` | 下沉到内核，使吊销语义对插件可见 | 待定 |
| 吊销记录进哈希链 | ✅ **已实现**（`Revocation.EventHash` + `VerifyRevocations`） | 进一步：把吊销摘要直接并入事件体 | 决策 12 |

表中"现状"为已实现事实，"v2 方向"为规划，两者不可混用于对外承诺。

### 7.7 升级检查清单

```powershell
# 1) 老库先验：升级前链是好的
go run ./cmd/kernelctl -verify-only -json -data data/audit.db

# 2) 重编全部插件（契约精确匹配，不重编可能装载失败）
go build ./...

# 3) 跑一遍插件 + 校验新库
go run ./cmd/pluginhost -data data/demo.db
go run ./cmd/kernelctl -verify-only -json -data data/demo.db

# 4) 对比事件数是否符合预期（新增 3 条 = init + greet + close）
```

---

## 08 · 进阶（可选）：自己的宿主与独立 module

> **先跑通 01 再来看。** 这一节的东西都能跑，但都属于"多做一步"，
> 新手在 01 阶段完全不需要——那正是过去三次翻车的来源。

### 8.1 两种情况才需要看这节

| 你的需求 | 看哪 |
|---|---|
| 想在**自己的服务**里加载插件（而不是用 `cmd/pluginhost` 演示） | 8.2 |
| 想把插件放在**自己的仓库**、独立版本发布 | 8.3 |

如果只是想"跑一个插件看看"，**回到 01 节，用 `go run ./cmd/pluginhost`**。

### 8.2 写自己的宿主

v1 的宿主职责只有四件事：装配内核 → 构造插件 → `Init` → 业务 + `Close`。

**别从零手写**——直接抄 [`cmd/pluginhost/main.go`](../cmd/pluginhost/main.go)（约 130 行），
把 `helloworld` 换成你的包名即可。完整内容如下（与仓库文件一致，可直接复制到 `cmd/myhost/main.go`）：

```go
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/identity"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/metering"
	plugin_contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
	helloworld "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/hello-world"
)

// hostKernel 只实现 contract.Kernel 的三个访问器，不额外暴露任何方法。
type hostKernel struct {
	id  *identity.Registry
	led *metering.Ledger
	aud *auditstore.Store
}

func (h *hostKernel) Identity() plugin_contract.IdentityPort { return h.id }
func (h *hostKernel) Metering() plugin_contract.MeteringPort { return h.led }
func (h *hostKernel) Audit() plugin_contract.AuditPort       { return h.aud }

var _ plugin_contract.Kernel = (*hostKernel)(nil)

func main() {
	dataPath := flag.String("data", "data/audit.db", "审计库路径")
	flag.Parse()
	if err := run(context.Background(), *dataPath); err != nil {
		fmt.Fprintf(os.Stderr, "[FAIL] %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dataPath string) error {
	store, err := auditstore.Open(dataPath)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	before := store.Height()
	k := &hostKernel{id: identity.NewRegistry(), led: metering.NewLedger(), aud: store}

	plugin, err := helloworld.New() // ← 换成 myplugin.New()
	if err != nil {
		return err
	}
	m := plugin.Manifest()
	fmt.Printf("清单：name=%s version=%s permissions=%v\n", m.Name, m.Version, m.Permissions)

	if err := plugin.Init(ctx, k); err != nil {
		return err
	}
	if err := plugin.Greet(ctx, "world"); err != nil { // ← 换成你的业务方法
		return err
	}
	if err := plugin.Close(ctx); err != nil {
		return err
	}
	if err := plugin.Close(ctx); err != nil { // 幂等验证：第二次必须无副作用
		return err
	}

	if err := store.Verify(); err != nil {
		return err
	}
	after := store.Height()
	fmt.Printf("审计事件：%d → %d（新增 %d 条）\n", before, after, after-before)
	fmt.Printf("events=%d\nchain=ok\n", after)
	return nil
}
```

**接口签名速查**（写宿主时最容易记错的两条）：

| 函数 | 签名 | 常见错误 |
|---|---|---|
| `sdk.NewManifest` | `(name, version string, t PluginType, perms ...string) (Manifest, error)` | 漏掉 `err` → `assignment mismatch: 2 variables but 1 value` |
| `metering.NewLedger` | `() *Ledger` | 传参数 → `too many arguments` |

### 8.3 把插件做成独立 module

#### 先看一个失败案例（2026-11-13 真实踩坑）

早期文档教的是「`go mod edit -require` + `-replace` 指向本地目录」。新人照做后：

```
go mod tidy
→ 404 / 提示输入 Gitee 用户名
```

**原因**：`go mod tidy` 解析依赖时会尝试访问**远端**补全信息，而不是只认 `replace`。
对 `gitee.com/...` 路径，仓库访问受限或代理不同就会卡住。

#### 正确姿势：`go work`（Go 1.18+ 工作区）

工作区让"本地目录"直接成为模块来源，**不需要 replace、不需要联网拉 tvep**：

```powershell
cd D:\newbie-test
go mod init example.com/my-plugin

go work init
go work use . D:\微内核插件架构开源目录

go build ./...      # import 会解析到本地那份 tvep
```

`go.work` 是本地开发态，不要提交到插件仓库（或提交并注明"路径需按环境修改"）。

#### 如果确实要用 replace（例如 CI）

**先 replace，再 tidy**，并当场确认 `go.mod` 真的写进去了：

```powershell
go mod edit -require=gitee.com/shenzhen-renaijiao-network_0/tvep@v0.0.0
go mod edit -replace=gitee.com/shenzhen-renaijiao-network_0/tvep=D:\微内核插件架构开源目录

Get-Content .\go.mod      # ← 必须看到 replace 行，没有就是命令没生效
go mod tidy
```

**没有 replace 行就 tidy，等于让它去网上找模块**——这就是 404 的成因。

#### 报错对照表

| 症状 | 真实原因 | 处理 |
|---|---|---|
| `404` / 提示输入 Gitee 用户名 | tidy 试图从远端拉 `gitee.com/.../tvep` | 用 `go work`；或先确认 `go.mod` 有 `replace` 行再 tidy |
| `module found, but does not contain package` | 解析到了别的版本/目录 | `go work use` 本地路径；检查 replace 路径 |
| `requires go >= 1.25.0` | Go 版本低于 1.25 | 升级 Go（bbolt v1.5.0 要求） |
| `undefined: plugin_contract` | import 漏包别名 | 见 1.2 踩坑提示 |
| `go.work` 路径报错 | 路径含中文/空格时个别工具链处理不佳 | 路径尽量纯 ASCII |

### 8.4 一句话原则

**01 节只走一条路：写 `plugin.go` → 跑 `cmd/pluginhost`。**
任何"再写一个 main.go / 再动 go.mod"的动作，都属于进阶，都属于"先跑通再说"。
