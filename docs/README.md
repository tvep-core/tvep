# docs —— 文档索引

| 文档 | 内容 | 状态 |
|---|---|---|
| [faq.md](faq.md) | 对外 FAQ：测试覆盖 / 单写者与多节点 / 凭什么做结算层（逐条拆「已实现 / 未实现 / 法律状态」） | **已生效** |
| [decisions.md](decisions.md) | 九项关键决策（语言 / 契约冻结 / Open Core / 许可证 / 资金通道 / wire 层 / 分案 1 不做内核子模块 / 审计持久化 / 策略文档暂留公开仓） | **已生效** |
| [architecture.md](architecture.md) | 微内核 + 插件架构说明与状态边界 | 骨架阶段 |
| [claim_map.md](claim_map.md) | 权利要求 ↔ 代码模块映射（**唯一映射事实源**；旧版 `patent-claim-map.md` 已于 2026-11-14 删除） | **已生效** |
| [messaging-card.md](messaging-card.md) | 对外口径卡：禁用语、三场景话术、追问应答 | **已生效** |
| [e2e_test_log.txt](e2e_test_log.txt) | 端到端验证记录（含第 0～7 环节终端原文，累计 14 条事件） | **已通过（2026-11-05 · 78fe662）** |
| [../cmd/kernelctl/main.go](../cmd/kernelctl/main.go) | 内核端到端入口（第 0～7 环节，含 -verify-only） | **已跑通（内部验证）** |
| [../AGENTS.md](../AGENTS.md) | 知识库（唯一事实源，专利与数据待补录） | 骨架占位 |
| [../kernel/README.md](../kernel/README.md) | 内核包与契约对应关系 | 草案 |
| [../kernel/plugin_contract/contract.go](../kernel/plugin_contract/contract.go) | 契约定义（代码即事实） | 已通过编译 |
| [../plugins/README.md](../plugins/README.md) | 商业插件已移出的说明 | 已生效 |

## 写作纪律

1. **已实现 / 内部验证 / 规划中**必须分开写，不把路线图说成已完成能力。
2. 数字与结论须标注来源性质（政策文件 / 行业报告 / 媒体报道 / 推算）；给不出出处标「待核实」。
3. 专利表述区分「受理 / 公开 / 实审 / 授权」，四件申请均未授权。

## 待补文档

- 计量口径与对账说明
- 策略语言与裁决链说明（v2）
- 审计事件模型与取证说明
- 跨语言插件机制选型结论
- 结算凭证字段规范（与资金通道方对齐后写）
- 对外表述红线清单（销售与投标用）
