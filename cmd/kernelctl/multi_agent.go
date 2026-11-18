package main

// multi_agent.go —— 多智能体协同场景（外部消费者视角）。
//
// 约束：本文件不修改 kernel/ 任何一行，仅作为 contract 的消费方使用三端口：
//   - IdentityPort：注册主体、查归属（OwnerOf）
//   - MeteringPort：读聚合用量（写入由宿主侧 metering.Ledger.Record 完成）
//   - AuditPort   ：写审计（委托、拦截、回流）
//   - policy.Engine：权限门（默认拒绝）+ 主体存在性判定
//
// 演示三件事：
//  1. 单层委托拦截：orchestrator → coder 允许；coder → helper 属二级委托，必须拒绝
//  2. 事件回流：子智能体完成后把摘要回写父级，并留痕
//  3. Token 计量：每个 agent 的消耗事实入库、幂等去重、按主体聚合
//
// 边界声明（代码即文档）：
//   - 委托深度限制是**业务规则**，实现在本场景层，不在内核里；
//   - 计量写入用 Ledger.Record（宿主能力），不是 MeteringPort（端口只读）。

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/identity"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/metering"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/policy"
	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

const (
	// multiagentPlugin 模拟"接入方桥接插件"的名字：所有裁决都以它为主体申请权限。
	// 默认拒绝：不 Permit 就什么都做不了。
	multiagentPlugin = "multiagent-bridge"

	// maxDelegationDepth 单层委托：只允许 orchestrator 直接委托一级。
	maxDelegationDepth = 1
)

// multiagentResult 汇总一次场景运行的关键裁决结果。
//
// 需要该结构的原因：runMultiAgent 只返回 error，而"默认拒绝生效""二级委托被拦截"都是**正常路径**
// （不返回错误）。没有这个结构，测试只能靠解析 stdout——那是最脆弱的断言方式。
type multiagentResult struct {
	DefaultDeny      bool // 未 Permit 时是否被拒
	Level1Allowed    bool // orch → coder 是否放行
	Level1ReviewerOK bool // orch → reviewer 是否放行
	Level2Blocked    bool // coder → helper 是否被拦截
	DupRejected      bool // 同 IdempotencyKey 重放是否被拒
	Backflows        int  // 回流事件条数
	TotalTokens      int64
	EventsBefore     int
	EventsAfter      int
}

// lastMultiAgentResult 保存最近一次场景运行结果，供测试断言（测试串行执行，无并发写）。
var lastMultiAgentResult multiagentResult

// runMultiAgent 是 `-scenario multiagent` 的入口。
func runMultiAgent(ctx context.Context, dataPath string) error {
	started := time.Now().UTC()
	var res multiagentResult

	// ---------- 0. 装配（与 core 场景相同的宿主装配方式） ----------
	section("0. 装载内核（只做端口转发，无业务逻辑）")
	store, err := auditstore.Open(dataPath)
	if err != nil {
		return err
	}
	// 必须关闭：bbolt 持有文件锁，Windows 上不关会让临时目录清理失败、也让后续进程打不开。
	defer func() { _ = store.Close() }()
	before := store.Height()
	res.EventsBefore = before

	idReg := identity.NewRegistry()
	k := &kernel{
		id:  idReg,
		led: metering.NewLedger(),
		pol: policy.NewEngine(idReg),
		aud: store,
	}
	fmt.Printf("契约版本：%s\n", contract.APIVersion)
	fmt.Printf("审计存储：%s（启动时已有事件 %d 条）\n", dataPath, before)

	// ---------- 1. 注册主体（企业 → 开发方 → 主控 → 执行/评审） ----------
	section("1. 身份：企业 → 开发方 → 主控智能体 → 执行/评审智能体")
	enterprise := contract.Actor{
		ID: "ent-renaijiao", Kind: contract.ActorEnterprise,
		DisplayName: "深圳仁爱娇网络科技有限公司", IssuedAt: started,
	}
	developer := contract.Actor{
		ID: "dev-multiagent", Kind: contract.ActorDeveloper,
		Owner: enterprise.ID, DisplayName: "接入方开发团队", IssuedAt: started,
	}
	orchestrator := contract.Actor{
		ID: "agent-multiagent-orch", Kind: contract.ActorAgent,
		Owner: developer.ID, DisplayName: "MultiAgent 主控", IssuedAt: started,
	}
	coder := contract.Actor{
		ID: "agent-multiagent-coder", Kind: contract.ActorAgent,
		Owner: orchestrator.ID, DisplayName: "MultiAgent 编码 Agent", IssuedAt: started,
	}
	reviewer := contract.Actor{
		ID: "agent-multiagent-reviewer", Kind: contract.ActorAgent,
		Owner: orchestrator.ID, DisplayName: "MultiAgent 评审 Agent", IssuedAt: started,
	}
	// helper 只用于演示"二级委托"，故意把它挂在 coder 之下。
	helper := contract.Actor{
		ID: "agent-multiagent-helper", Kind: contract.ActorAgent,
		Owner: coder.ID, DisplayName: "MultiAgent 辅助 Agent（用于越权演示）", IssuedAt: started,
	}

	for _, a := range []contract.Actor{enterprise, developer, orchestrator, coder, reviewer, helper} {
		if err := idReg.Register(a); err != nil {
			return fmt.Errorf("注册主体 %s 失败：%w", a.ID, err)
		}
		fmt.Printf("  注册：%-22s kind=%-14s owner=%s\n", a.ID, a.Kind, orNone(string(a.Owner)))
	}

	// OwnerOf 验证决策归属链：子智能体的行为最终由企业负责。
	root, err := k.id.OwnerOf(ctx, helper.ID)
	if err != nil {
		return fmt.Errorf("OwnerOf 失败：%w", err)
	}
	fmt.Printf("归属校验：%s 的最终归属 = %s（%s）\n", helper.ID, root.ID, root.DisplayName)

	// ---------- 2. 权限门：默认拒绝 ----------
	section("2. 权限：默认拒绝，显式 Permit")
	// 先证明"没授权就拦"。
	before2 := k.pol.Authorize(ctx, policy.Request{
		PluginName: multiagentPlugin, Permission: contract.PermIdentityRead,
		ActorID: orchestrator.ID, Action: "agent.delegate", Resource: string(coder.ID),
	})
	fmt.Printf("未授权时求委托：allow=%v reason=%s（正确：默认拒绝）\n", before2.Allow, before2.ReasonCode)
	if before2.Allow {
		return errors.New("默认拒绝失效：未授权插件被放行")
	}
	res.DefaultDeny = true
	if err := k.aud.Append(ctx, contract.AuditEvent{
		Stage: contract.StagePolicy, Action: "multiagent.policy.authorize",
		ActorID: orchestrator.ID, Subject: multiagentPlugin, Outcome: "deny",
		ReasonCode: before2.ReasonCode,
		Detail:     map[string]string{"phase": "before_permit"},
	}); err != nil {
		return err
	}

	if err := k.pol.Permit(multiagentPlugin,
		contract.PermIdentityRead, contract.PermMeteringRead, contract.PermAuditWrite); err != nil {
		return fmt.Errorf("授予权限失败：%w", err)
	}
	fmt.Println("已显式授予：identity.read / metering.read / audit.write")

	// ---------- 3. 单层委托：允许一级，拦截二级 ----------
	section("3. 委托：单层允许、二级拦截（业务规则在场景层）")
	depths := map[contract.ActorID]int{} // child -> 委托深度

	delegate := func(parent, child contract.ActorID, purpose string) (bool, string) {
		// (a) 先过契约权限门
		d := k.pol.Authorize(ctx, policy.Request{
			PluginName: multiagentPlugin, Permission: contract.PermIdentityRead,
			ActorID: parent, Action: "agent.delegate", Resource: string(child),
		})
		if !d.Allow {
			writeDelegationAudit(ctx, k, parent, child, "deny", d.ReasonCode, depths[child], purpose)
			return false, d.ReasonCode
		}
		// (b) 再过业务规则：委托深度 ≤ 1
		depth := depths[parent] + 1
		if depth > maxDelegationDepth {
			writeDelegationAudit(ctx, k, parent, child, "deny", "delegation_depth_exceeded", depth, purpose)
			return false, "delegation_depth_exceeded"
		}
		depths[child] = depth
		writeDelegationAudit(ctx, k, parent, child, "allow", policy.ReasonAllowed, depth, purpose)
		return true, policy.ReasonAllowed
	}

	// 一级委托：允许
	ok, code := delegate(orchestrator.ID, coder.ID, "实现审计导出模块")
	fmt.Printf("委托 %s → %s：allow=%v depth=1 reason=%s\n", orchestrator.ID, coder.ID, ok, code)
	if !ok {
		return errors.New("一级委托应被允许，却被拒绝")
	}
	res.Level1Allowed = true
	ok, code = delegate(orchestrator.ID, reviewer.ID, "复核导出模块的越权风险")
	fmt.Printf("委托 %s → %s：allow=%v depth=1 reason=%s\n", orchestrator.ID, reviewer.ID, ok, code)
	if !ok {
		return errors.New("一级委托应被允许，却被拒绝")
	}
	res.Level1ReviewerOK = true

	// 二级委托：必须拦截（coder 已被委托，它再往下委托就是二级）
	ok, code = delegate(coder.ID, helper.ID, "把活再转包给辅助 Agent")
	fmt.Printf("委托 %s → %s：allow=%v reason=%s（正确：单层限制生效）\n", coder.ID, helper.ID, ok, code)
	if ok {
		return errors.New("二级委托应被拦截，却被放行")
	}
	res.Level2Blocked = true

	// ---------- 4. 计量：消耗事实 + 幂等去重 ----------
	section("4. 计量：写入消耗事实（宿主权限，非端口）")
	record := func(actor contract.ActorID, tokens int64, resource, key string) error {
		return k.led.Record(contract.Consumption{
			ActorID: actor, Tokens: tokens, Resource: resource, IdempotencyKey: key,
		})
	}

	if err := record(coder.ID, 1200, "qwen-max", "multiagent-coder-run-1"); err != nil {
		return fmt.Errorf("记录 coder 消耗失败：%w", err)
	}
	if err := record(reviewer.ID, 800, "qwen-max", "multiagent-reviewer-run-1"); err != nil {
		return fmt.Errorf("记录 reviewer 消耗失败：%w", err)
	}
	if err := record(orchestrator.ID, 300, "qwen-max", "multiagent-orch-run-1"); err != nil {
		return fmt.Errorf("记录 orch 消耗失败：%w", err)
	}

	// 幂等：同 key 重放不得二次计费
	err = record(coder.ID, 1200, "qwen-max", "multiagent-coder-run-1")
	if err == nil {
		return errors.New("幂等去重失效：同 IdempotencyKey 被重复计费")
	}
	if !errors.Is(err, metering.ErrDuplicateKey) {
		return fmt.Errorf("期待 ErrDuplicateKey，实际：%w", err)
	}
	fmt.Printf("重放同一 IdempotencyKey：被拒绝（%v）——不会二次计费\n", err)
	res.DupRejected = true

	// ---------- 5. 事件回流：子任务结果回写父级 ----------
	section("5. 回流：子智能体结果回写父级并留痕")
	type backflow struct {
		from   contract.ActorID
		to     contract.ActorID
		tokens int64
		verdict string
	}
	for _, b := range []backflow{
		{coder.ID, orchestrator.ID, 1200, "done"},
		{reviewer.ID, orchestrator.ID, 800, "pass_with_notes"},
	} {
		if err := k.aud.Append(ctx, contract.AuditEvent{
			Stage: contract.StagePlugin, Action: "multiagent.evt.backflow",
			ActorID: b.from, Subject: string(b.to), Outcome: "ok",
			Detail: map[string]string{
				"from": string(b.from), "to": string(b.to),
				"tokens": fmt.Sprintf("%d", b.tokens), "verdict": b.verdict,
			},
		}); err != nil {
			return err
		}
		fmt.Printf("  回流 %s → %s：tokens=%d verdict=%s\n", b.from, b.to, b.tokens, b.verdict)
		res.Backflows++
	}

	// 父级消费子级产出：用 MeteringPort 读（只读，符合契约）
	now := time.Now().UTC()
	total := int64(0)
	fmt.Println("  按主体聚合（MeteringPort.Usage）：")
	for _, a := range []contract.ActorID{orchestrator.ID, coder.ID, reviewer.ID} {
		u, err := k.led.Usage(ctx, contract.UsageQuery{ActorID: a, From: started, To: now})
		if err != nil {
			return fmt.Errorf("读取 %s 用量失败：%w", a, err)
		}
		total += u.Tokens
		fmt.Printf("    %-22s tokens=%-6d entries=%d\n", a, u.Tokens, u.Entries)
	}
	fmt.Printf("  合计：%d tokens（父级账 = 自身 300 + 子级 1200 + 800）\n", total)
	res.TotalTokens = total

	// ---------- 6. 校验与汇总 ----------
	section("6. 校验：哈希链自洽 + 事件增量")
	if err := store.Verify(); err != nil {
		return fmt.Errorf("哈希链校验失败：%w", err)
	}
	after := store.Height()
	res.EventsAfter = after
	fmt.Printf("哈希链：通过\n")
	fmt.Printf("审计事件：%d → %d（新增 %d 条）\n", before, after, after-before)
	lastMultiAgentResult = res
	fmt.Println("\n[OK] MultiAgent 场景通过：单层委托拦截生效、消耗幂等、回流留痕、链自洽")
	fmt.Println("     说明：委托深度是业务规则（实现在本场景层）；内核未改动一行。")
	return nil
}

// writeDelegationAudit 把一次委托裁决写成审计事件（允许与拒绝都留痕）。
func writeDelegationAudit(
	ctx context.Context, k *kernel,
	parent, child contract.ActorID, outcome, reasonCode string, depth int, purpose string,
) {
	_ = k.aud.Append(ctx, contract.AuditEvent{
		Stage:      contract.StagePolicy,
		Action:     "multiagent.delegate",
		ActorID:    parent,
		Subject:    string(child),
		Outcome:    outcome,
		ReasonCode: reasonCode,
		Detail: map[string]string{
			"depth":   fmt.Sprintf("%d", depth),
			"purpose": purpose,
			"rule":    "single-level delegation",
		},
	})
}

func orNone(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
