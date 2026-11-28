# docs 📁 文档索引

| 文档 | 内容 | 状态 |
|---|---|---|
| [faq.md](faq.md) | FAQ：测试覆盖 / 单写者与多节点 / 为什么做结算层（区分已实现与未实现） | **已生成** |
| [architecture.md](architecture.md) | 微内核 + 插件架构说明与状态边界 | 骨架阶段 |
| [e2e_test_log.txt](e2e_test_log.txt) | 端到端验证记录（含第 0~7 环节终端原文，累计 14 条事件） | **已通过 (2026-11-05)** |
| [../cmd/kernelctl/main.go](../cmd/kernelctl/main.go) | 内核端到端入口（第 0~7 环节，含 `-verify-only`） | **已跑通 (本地验证)** |
| [../kernel/README.md](../kernel/README.md) | 内核包与契约对应关系 | 骨架阶段 |
| [../kernel/plugin_contract/contract.go](../kernel/plugin_contract/contract.go) | 契约定义（代码即事实） | **已通过编译** |
| [../plugins/README.md](../plugins/README.md) | 商业插件已移出的说明 | **已生效** |
| [rfc/rfc-002-consumption-token-kind.md](rfc/rfc-002-consumption-token-kind.md) | RFC-002：Consumption 需要表达 token 类型（附 2026-11-27 真实账单复算数据） | 草案 |

## 文档编写规范

1. **已实现 / 本地验证 / 规划中**必须分开写，不把路线图说成已完成能力。
2. 数字与结论须标注来源性质（政策文件 / 行业报告 / 媒体报道 / 推算）；给不出出处标「未确认」。
3. 专利表述必须严谨，当前四件申请状态为「已公开，实审中」。

## 待补文档

- 计量口径与对账说明
- 策略语言与裁决链说明 (v2)
- 审计事件模型与取证说明
- 跨语言插件机制选型结论
- 结算凭证字段规范