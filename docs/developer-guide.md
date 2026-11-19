# 开发者指南（Developer Guide）

> 面向想接入 TVEP 微内核的应用开发者。
> 版本：`v0.2.0-alpha`　｜　协议：Apache-2.0　｜　系统全称：智能体互联网资源可信计量、确权、结算与安全管控系统

---

## 第一章 适用人群与前置条件

**你不需要会写 Go。** 本内核通过 HTTP 对外提供服务，Python / TypeScript / Java / C# 开发者都能接入。

| 你的目标 | 需要的技能 | 入口 |
|---|---|---|
| 读取审计记录、导出 CSV、查健康状态 | 会发 HTTP 请求 | `cmd/apiserver` 暴露的 REST 接口 |
| 让 Agent 的动作被内核记录并计费 | Go 基础（写一个插件文件） | 插件契约（见第四章） |
| 改内核行为（身份/计量/审计实现） | Go + 熟悉 `kernel/` | 不建议，属内核维护者职责 |

**必须先说清的能力边界**（v0.2.0-alpha）：

| 能力 | 当前状态 |
|---|---|
| HTTP 读审计（records / export.csv） | ✅ 已实现，需 API Key 与路由权限 |
| HTTP 写审计（第三方 Agent 上报事件） | ❌ **未提供**。写审计只能由 Go 插件在同进程内调用 `AuditPort` |
| 多语言客户端 SDK | ❌ **未提供**。目前只有服务端 Go 包 `sdk`（供插件作者使用），不是通用客户端 SDK |
| TLS / 防重放 / 多副本 | ❌ 未实现（见 [architecture-security.md](architecture-security.md) §8、§9） |

> 也就是说：**读用 HTTP，写用插件。** 下文按这个事实组织。

---

## 第二章 5 分钟跑通底座

### 方式 A：本机 Go（已实测）

```powershell
go run ./cmd/kernelctl                 # 端到端演示：写审计 + 校验哈希链
go run ./cmd/apiserver -keys .\data\api-keys.json    # 启动 HTTP 入口（:8080）
```

另开窗口验证：

```powershell
Invoke-RestMethod http://127.0.0.1:8080/api/v1/health | Format-List
```

看到 `status : ok` 即成功。实测输出见 [e2e_test_log.txt](e2e_test_log.txt) 第十五节。

#### 启动自检：先确认端口在监听

客户端报 `ConnectionRefused` / `WinError 10061`（"由于目标计算机积极拒绝"）时，
**99% 是 apiserver 没在运行**，不是客户端问题。先查端口：

```powershell
Get-NetTCPConnection -LocalPort 8080 -State Listen |
  Select-Object LocalAddress, LocalPort, OwningProcess
```

- **有记录** → 服务在监听，问题在客户端（URL / 端口 / 防火墙）；
- **无记录** → 启动窗口已退出（`go run` 进程随窗口关闭终止），重新执行上面的 `go run ./cmd/apiserver`。

> 注意：`go run` 启动的服务**与窗口绑定**。关闭窗口或用 Ctrl+C 即停止，
> 之后所有 HTTP 请求都会得到 `10061`。

### 方式 B：Docker（命令未验证）

```powershell
docker build -t tvep .
docker run -p 8080:8080 -v "${PWD}\data:/app/data" tvep
```

> ⚠️ 上述两条命令**尚未在任意环境中验证**（维护者本机未安装 Docker）。
> 已知前提：镜像内不含 `data/`（密钥与审计库在 `.gitignore` 中），故必须挂载宿主目录，
> 否则 apiserver 因找不到 `-keys` 文件而退出。
> **待有 Docker 环境的贡献者验证后，本节才视为可用**；验证方法见 [CONTRIBUTING.md](../CONTRIBUTING.md)。

### 准备一份 API Key

`data/api-keys.json` 不在仓库中（含密钥，已被 `.gitignore` 屏蔽）。最小结构示例：

```json
{
  "keys": [
    {
      "key": "tk_local_demo_please_change",
      "actor": "dev-demo",
      "kind": "developer",
      "routes": ["api.v1.audit.records", "api.v1.audit.export"]
    }
  ]
}
```

> 这是**示例值**，请自行替换为随机长串；该文件切勿提交。

---

## 第三章 从零接入你自己的 Agent（Python 示例）

> **本章范围**：只演示**读取**审计记录。Python 侧无法写入审计，原因见 3.2。

### 3.1 读审计记录（Python 示例）

```python
import requests

BASE = "http://127.0.0.1:8080"
KEY  = "tk_local_demo_please_change"          # 与 data/api-keys.json 一致

resp = requests.get(
    f"{BASE}/api/v1/audit/records",
    headers={"Authorization": f"Bearer {KEY}"},
    params={"limit": 5},
)
print(resp.status_code)
for ev in resp.json().get("records", []):
    print(ev.get("action"), ev.get("subject"), ev.get("outcome"))
```

要点：

- `/api/v1/audit/records` 需要路由权限 `api.v1.audit.records`；无权限返回 `403`（并写一条 `http.authz.deny` 审计）。
- `/api/v1/health` 与 `/api/v1/health?deep=1` **不需要鉴权**，适合做探活。
- 服务默认限流：每调用方 60 次 / 60 秒，超限 `429` + `Retry-After`。

### 3.2 写审计事件：当前版本仅支持 Go 插件

**v0.2.0-alpha 的内核只接受来自 Go 插件的审计写入。** 非 Go 语言（Python / TypeScript / Java 等）
无法通过 HTTP 写入审计事件——这一能力尚未提供。

原因：`AuditPort.Append` 只暴露给同进程插件。HTTP 面刻意不开放写入端点，
否则任何持有 Key 的客户端都能构造事件，哈希链虽自洽却失去可信度（可伪造行为记录）。

**因此，Python 侧当前只能读、不能写：**

| 能力 | Python / TS / Java | Go 插件 |
|---|---|---|
| 读审计（records / export.csv） | ✅ 可用 | ✅ 可用 |
| 写审计（append 事件） | ❌ **不支持** | ✅ 通过 `AuditPort.Append` |
| 读计量用量 | ❌ 无 HTTP 端点 | ✅ 通过 `MeteringPort` |

**若你需要写入审计，当前唯一路径是把动作封装成 Go 插件**，见第四章。

> 非 Go 语言的写入支持，已列入 v0.3.0 规划，敬请期待。
> 规划中的接口需独立权限串（拟名 `audit.append`），且**不允许客户端自行指定 `Stage` / `Outcome` / `ReasonCode`**
> ——服务端负责补全这些字段，否则等于开放伪造审计的入口。

---

## 第四章 开发你自己的插件（Go）

插件是**同进程 Go 代码**，v1 没有插件加载器：挂载点就是宿主里的一行 `plugin.Init(ctx, k)`。

### 4.1 目录与最小骨架

```
plugins/my-plugin/
└── plugin.go
```

```go
package myplugin

import (
	"context"
	"fmt"

	plugin_contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/sdk"
)

type Plugin struct {
	manifest plugin_contract.Manifest
	kernel   plugin_contract.Kernel
}

func New() (*Plugin, error) {
	m, err := sdk.NewManifest("my-plugin", "0.1.0",
		plugin_contract.PluginTypeObserver, sdk.PermAuditWrite)
	if err != nil {
		return nil, err
	}
	return &Plugin{manifest: m}, nil
}

func (p *Plugin) Manifest() plugin_contract.Manifest { return p.manifest }

func (p *Plugin) Init(ctx context.Context, k plugin_contract.Kernel) error {
	if k == nil || k.Identity() == nil || k.Metering() == nil || k.Audit() == nil {
		return fmt.Errorf("my-plugin: kernel ports incomplete")
	}
	p.kernel = k
	return k.Audit().Append(ctx, plugin_contract.AuditEvent{
		Stage:   plugin_contract.StagePlugin,
		Action:  "my.init",
		Subject: p.manifest.Name,
		Outcome: "ok",
	})
}

// 你的业务动作：分账比例计算、风控判定等
func (p *Plugin) Handle(ctx context.Context, subject string) error {
	return p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{
		Stage:   plugin_contract.StagePlugin,
		Action:  "my.handle",
		Subject: subject,
		Outcome: "ok",
	})
}

func (p *Plugin) Close(ctx context.Context) error {
	if p.kernel == nil {
		return nil
	}
	err := p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{
		Stage:   plugin_contract.StagePlugin,
		Action:  "my.close",
		Subject: p.manifest.Name,
		Outcome: "ok",
	})
	p.kernel = nil
	return err
}

var _ plugin_contract.Plugin = (*Plugin)(nil)
```

完整可跑示例见 [`plugins/hello-world`](../plugins/hello-world)，参考宿主见 [`cmd/pluginhost`](../cmd/pluginhost)。

### 4.2 契约边界（硬约束）

**只能用这三个端口**：

| 端口 | 能做什么 | 不能做什么 |
|---|---|---|
| `Identity()` | 查主体、查归属、校验凭证 | 注册主体、吊销凭证 |
| `Metering()` | **读**用量与消耗明细 | **写**计量（写入权只在内核侧） |
| `Audit()` | **追加**审计事件 | 读、改、删审计 |

**禁止**导入 `kernel/audit`、`kernel/metering`、`plugins/audit-bbolt` 等实现包，或自行打开数据库文件。
绕过端口直连存储，会导致审计链断裂、事后无法举证。

自检（应无输出）：

```powershell
Select-String -Path .\plugins\my-plugin\*.go -Pattern 'bolt\.|audit-bbolt|os\.OpenFile'
```

### 4.3 挂载

```go
plugin, err := myplugin.New()
if err != nil { return err }
if err := plugin.Init(ctx, k); err != nil { return err }
defer plugin.Close(ctx)
```

详细步骤（含"五分钟跑通"与常见报错）见 [plugin-guide.md](plugin-guide.md) 第 01 节。

---

## 第五章 Open Core 边界与商业合规

### 5.1 免费部分（本仓库，Apache-2.0）

- 微内核：身份 / 计量 / 策略裁决 / 审计（三端口契约）
- 内置插件：审计持久化（bbolt）
- 单机运行：HTTP 入口、CLI 演示、篡改演示工具
- 全部测试与文档

### 5.2 付费部分（闭源商业插件，规划中，尚未交付）

- 高阶风控与多维度质询、多维分账算法
- 多节点集群、集中式限流、异地副本
- 等保/合规审计套件（留存期、归档、取证流程）
- 物理域硬件签名（硬件信任根）

> **当前状态：商业插件处于规划阶段，未交付**，因此本文档不对其能力作任何承诺。

### 5.3 知识产权说明

本项目相关技术已提交四件发明专利申请，**四件均已公开并进入实质审查，均未授权**。
公开号可即时核验：`CN122966377A`（母案）、`CN122578299A`（分案 1）、`CN122573600A`（分案 2）、`CN123049671A`（分案 3）。

- 开源不等于放弃专利申请中的权利；
- 但**申请中的专利不构成已生效的排他权**：授权与否、保护范围以最终审查结论与授权公告为准；
- 「进入实质审查」是程序节点，不代表对新颖性 / 创造性作出结论。

---

## 第六章 遇到问题怎么办

1. **先自查**：`go test -count=1 ./...` 是否全绿；`Invoke-RestMethod .../api/v1/health` 是否返回 `status: ok`。
2. **提 Issue**：<https://gitee.com/shenzhen-renaijiao-network_0/tvep/issues>，模板会要求填写
   **Go 版本 / 复现命令 / 运行环境 / 审计校验输出**（见 [.gitee/ISSUE_TEMPLATE.md](../.gitee/ISSUE_TEMPLATE.md)）。
3. **安全漏洞**：不要开公开 Issue，发邮件至 `renaijiao_2026@qq.com`（见 [SECURITY.md](../SECURITY.md)）。
4. **贡献代码**：先读 [CONTRIBUTING.md](../CONTRIBUTING.md)，PR 前需本地跑通 `pre-push` 门禁。

### Bug 报告最小模板

```
问题：
复现命令：
期望结果：
实际结果（贴原文输出）：
环境：go version / OS / 架构 / 是否容器
代码版本：git rev-parse --short HEAD
```
