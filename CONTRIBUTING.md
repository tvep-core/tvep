# 贡献指南（CONTRIBUTING）

> 深圳仁爱娇网络科技有限公司　｜　TVEP 信价协议
> 系统全称：**智能体互联网资源可信计量、确权、结算与安全管控系统**
> 许可证：[Apache-2.0](LICENSE)　｜　行为准则：[CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)

感谢你愿意参与。本项目处于 **alpha（技术预览）** 阶段：**没有可交付产品、没有 SDK、没有云端 CI**，
一切以仓库里的代码与文档为准。请先读 [README.md](README.md) 与 [docs/plugin-guide.md](docs/plugin-guide.md)。

---

## 一、先选对入口

| 你想做什么 | 走哪里 |
|---|---|
| 报告**安全漏洞** | ❌ 不要开 Issue → 见 [SECURITY.md](SECURITY.md)，发邮件 `renaijiao_2026@qq.com` |
| 报 Bug / 提功能建议 | Issue（用 [Bug 模板](.gitee/ISSUE_TEMPLATE.md)） |
| 改代码 / 改文档 | Pull Request |
| 问"怎么用" | Issue，标注 `question`；**先搜已有 Issue** |

---

## 二、提 Issue

**必须给的信息**（缺任何一项，维护者有权直接关闭并请你补齐）：

1. **Go 版本**：`go version` 的完整输出（本项目要求 ≥ 1.25.0）；
2. **复现命令**：能直接复制执行的最小命令序列；
3. **运行环境**：Windows 版本或 Linux 发行版、CPU 架构、是否容器；
4. **期望结果 vs 实际结果**：贴原文输出，**不要只写结论**（例如"不行""报错"）；
5. 涉及审计库时：`go run ./cmd/kernelctl -verify-only -json -data <路径>` 的输出
   （**先脱敏**：删除 Key、IP、真实业务主体名）。

**禁止**在 Issue 里贴：明文 API Key、身份证/手机号/病历等个人信息、生产库文件。

Issue 生命周期：`open → triaged（打标签）→ accepted / wontfix → closed`。
7 天内没有响应可以 @ 维护者再提醒一次。

---

## 三、提 Pull Request

### 3.1 分支与提交

- 从 `master` 切分支：`feat/xxx`、`fix/xxx`、`docs/xxx`；
- 一个 PR 只做一件事。**"顺手重构"请另开 PR**；
- 提交信息建议：`feat: ...` / `fix: ...` / `docs: ...` / `test: ...`；
- 提交信息请保持客观**不要包含**真实的客户隐私数据或商业机密。

### 3.2 本地准入门禁（硬性要求）

**PR 提交前，必须在本机跑通两道门禁。没跑过的 PR 一律不评审。**

```powershell
# ① 安装 pre-push 钩子（每个克隆执行一次）
git config core.hooksPath .githooks

# ② 手动跑一遍完整门禁（等价于 push 时自动执行的内容）
go test -count=1 ./...
powershell -ExecutionPolicy Bypass -File .\scripts\check_plugin_guide.ps1
```

> **命令形式说明**：Windows 自带的是 PowerShell **5.1**（命令名 `powershell`）；
> `pwsh` 是另装的 PowerShell 7，本项目不假设你装过。
> `-ExecutionPolicy Bypass` 不可省（默认策略会拒绝执行本地 `.ps1`）。

`check_plugin_guide.ps1` 的五道闸门：

| 闸门 | 内容 | 你该做什么 |
|---|---|---|
| 1 | `go build ./...` + `go vet ./...` | 修到静默 |
| 2 | 指南相关包的测试 | 修到全绿 |
| 3 | `pluginhost` 闭环（`events=3` / `chain=ok`） | 别改坏 `Close` 幂等 |
| 4 | **文档与代码一致性** | **改了源码就同步改 `docs/plugin-guide.md`** |
| 5 | **Markdown 死链检测**（`cmd/linkcheck`） | 重命名/删除文件后，同步修掉指向它的链接 |

> 闸门 4 是硬性的：它检查源码里的 6 个关键代码行是否也出现在指南里。
>

### 3.3 代码要求

- **只用标准库，除非有充分理由**。新增依赖必须写清：为什么不用标准库、替代方案、谁维护；
- 不引入 CGO；
- 保留既有注释风格与中文注释（本项目文档以中文为主）；
- 审计相关改动必须保持：**任何有副作用的动作都要写审计**（见指南 03 节）；
- **请勿**把 `Kernel` 的端口替换成直连存储（见指南 06 节错误 2）。

### 3.4 文档要求

- 指南里的代码块与源码必须逐行一致（去注释后等价）；
- 命令一律按 **PowerShell 5.1** 写，不要出现 `pwsh`、`cd /d`、`&&`；
- 

### 3.5 CLA（必须）

首次贡献前需签署 [CLA.md](CLA.md)。流程：在 PR 下评论一行

```
I have read the CLA Document and I hereby sign the CLA
```

未签署 CLA 的 PR 不会被合并（**这不是形式主义**：项目需要保留商业分发与维权所需的合法授权）。

---

## 四、晋升阶梯（Contributor → Reviewer → Maintainer）

> 设计原则：**晋升看"可核查的记录"，不看关系与热情。**
> 所有等级都是**荣誉与权限**，**不涉及任何报酬、代币、积分或可交易物**（见下方"关于激励"）。

### 4.1 各级权限

| 等级 | 如何获得 | 权限 | 不具备 |
|---|---|---|---|
| **Contributor** | 1 个 PR 被合并（代码或文档均可） | 提 Issue/PR；名字进入贡献者列表 | 打标签、评审、合并 |
| **Reviewer** | 累计 **3 个**被合并的 PR，且其中至少 1 个涉及代码；由 Maintainer 提名 | 评审 PR、给 `approved` 标签、请求修改、建议关闭 Issue | 合并到自己评审的 PR、改仓库设置 |
| **Maintainer** | 累计 **10 个**被合并的 PR + 至少 **2 次**高质量评审记录；需现役 Maintainer 一致同意 | 合并 PR、管理标签与里程碑。

### 4.2 降级与退出

- 连续 **6 个月**无贡献且无沟通 → 转为 `Emeritus`（荣誉保留，权限收回）；
- 违反行为准则、或提交含虚假对外表述的内容 → 立即暂停权限，走 [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) 流程。

### 4.3 关于激励（重要边界）

我们的激励是**信誉型**的，具体只有三样：

1. **署名**：`CONTRIBUTING.md` 贡献者列表 + Release Notes 致谢；
2. **权限**：评审权、合并权（即上面的阶梯）；
3. **安全致谢**：[SECURITY.md](SECURITY.md) 的 Hall of Fame。

**明确不做**：不发代币、不发积分、不做任何可兑换/可交易的激励。
理由：词元（Token）在本项目中**仅是 AI 服务计费计量单位**，严禁证券化、代币化、公开交易变现。
任何"贡献换积分/换词元/换权益"的设计都触碰这条红线，一律不采纳。

---

## 五、评审标准（Reviewer 与 Maintainer 共用）

按顺序看，前三条不过就不用看后面的：

1. **正确性**：是否真的解决了问题？有无回归？
2. **可举证**：涉及审计/结算的改动，是否留下可校验的记录？
3. **边界**：是否触碰合规红线（资金、代币、个人信息）？
4. **一致性**：文档与代码是否同步？命令形式是否符合约定？
5. **简洁**：能否用更少的代码做到？是否引入了不必要依赖？

---

## 六、贡献者列表

> 按姓氏拼音/首字母排序；合并首个 PR 后由维护者添加。

- （待加入）

---

## 七、许可

你提交的贡献将以 [Apache-2.0](LICENSE) 许可发布；同时依 [CLA.md](CLA.md) 授予本项目版权与专利许可。
