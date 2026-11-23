# 为什么没有云端 CI（以及本地门禁的边界）

> 结论先说：**本仓库当前没有云端 CI**，质量由**本地 `pre-push` 门禁**保证。
> 这份文档说明原因、门禁实际拦什么、以及恢复云端 CI 的条件。

---

## 1. 现状

| 项 | 状态 |
|---|---|
| 云端 CI（GitHub Actions / Gitee Go） | **未接入** |
| 本地门禁 | `.githooks/pre-push`，推送前自动运行 |
| 门禁内容 | 全量测试 + `scripts/check_plugin_guide.ps1` 五道闸门 |
| 是否强制 | 否——`git push --no-verify` 可绕过；新克隆需手动 `git config core.hooksPath .githooks` |

仓库根的构建徽章是**静态**的（`build-local pass · CI not wired`），不是 CI 实时状态。

## 2. 为什么暂时不接云端 CI

| 原因 | 说明 |
|---|---|
| GitHub 不可达 | 开发环境访问 GitHub 不稳定，Actions 无法作为日常门禁 |
| Gitee Go 未验证 | 其流水线 schema（`.workflow/` 格式）尚未实际跑通，接入等于引入未验证配置 |
| 无托管 runner 预算 | 私有 runner 需额外机器与维护成本 |
| 门禁已能覆盖 | 现有五项检查（build+vet、指南相关测试、pluginhost 闭环、文档一致性、Markdown 死链）在本地即可执行，且与提交同步 |

**代价要写清**：没有云端 CI 意味着——

- 无法保证"别人推的代码也跑过测试"（只能保证维护者本机跑过）；
- 无法做跨平台矩阵（Linux / macOS 构建未验证）；
- 无法做定时任务（依赖升级、漏洞扫描）。

## 3. 本地门禁实际拦什么

`powershell -ExecutionPolicy Bypass -File .\scripts\check_plugin_guide.ps1`：

| 闸门 | 内容 | 失败示例 |
|---|---|---|
| 1 | `go build ./...` + `go vet ./...` | 编译错误、vet 告警 |
| 2 | 指南相关包的测试 | `plugin_contract` / `audit-bbolt` 测试失败 |
| 3 | `pluginhost` 闭环（`events=3` / `chain=ok`） | 插件装载或审计链断了 |
| 4 | 文档与源码字面量一致 | 改了 `plugins/hello-world/plugin.go` 却没同步 `docs/plugin-guide.md` |
| 5 | Markdown 死链（`cmd/linkcheck`） | 链接指向不存在、或指向未跟踪（`gitignore`）的文件 |

**已知限制**：

1. 可被 `--no-verify` 绕过——门禁是"提醒 + 默认拦截"，不是强制策略；
2. 只覆盖 Windows + PowerShell 5.1 环境；Linux 上脚本未测试；
3. 闸门 2 只测固定几个包，其余包靠全量 `go test ./...`（也在 pre-push 里）。

## 4. 恢复云端 CI 的条件

满足任一条即可动手：

- Gitee Go 的流水线配置在测试仓跑通一次（含 Go 1.25 环境）；
- 获得可访问的 Linux runner（自建或公有云免费额度）；
- 出现第二位常规贡献者（此时"别人推的代码"才成为真实风险）。

**恢复后要做的事**（提前记下，避免临时拍脑袋）：

1. 流水线只跑「全量测试 + 五道闸门」，与本地一致——**不要在云端加本地没有的检查**，否则会出现"本地绿、云端红"的困惑；
2. 徽章改为 CI 实时状态；
3. 保留本地门禁（快反馈），云端作为最终把关。

## 5. 相关文件

| 文件 | 作用 |
|---|---|
| `.githooks/pre-push` | 本地门禁入口 |
| `scripts/check_plugin_guide.ps1` | 五道闸门的具体实现 |
| `cmd/linkcheck` | 闸门 5：Markdown 死链（含 git 跟踪校验） |
| `.github/workflows/ci.yml` | 已停用的占位配置（不生效） |
