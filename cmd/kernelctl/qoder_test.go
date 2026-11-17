package main

// multi_agent_test.go —— 把多智能体协同场景的三条核心裁决固化为自动化断言。
//
// 覆盖范围：委托放行/拦截、计量幂等与事件增量。
// 这些行为属正常路径（不返回 error），因此通过 lastMultiAgentResult 暴露结果供断言。

import (
	"context"
	"path/filepath"
	"testing"
)

// runMultiAgentForTest 在临时目录里跑一次场景，返回结果快照。
func runMultiAgentForTest(t *testing.T, dbPath string) multiagentResult {
	t.Helper()
	lastMultiAgentResult = multiagentResult{} // 清掉上一次的残留，避免假绿

	if err := runMultiAgent(context.Background(), dbPath); err != nil {
		t.Fatalf("runMultiAgent 失败：%v", err)
	}
	return lastMultiAgentResult
}

// TestMultiAgentScenarioOutcomes 验证四条核心裁决：默认拒绝、一级放行、二级拦截、幂等去重。
func TestMultiAgentScenarioOutcomes(t *testing.T) {
	db := filepath.Join(t.TempDir(), "audit.db")
	res := runMultiAgentForTest(t, db)

	if !res.DefaultDeny {
		t.Error("默认拒绝失效：未 Permit 的插件请求被放行")
	}
	if !res.Level1Allowed {
		t.Error("一级委托未被放行（orch → coder）")
	}
	if !res.Level1ReviewerOK {
		t.Error("一级委托未被放行（orch → reviewer）")
	}
	if !res.Level2Blocked {
		t.Error("二级委托未被拦截（coder → helper）——单层限制失效")
	}
	if !res.DupRejected {
		t.Error("同一 IdempotencyKey 重放未被拒绝——存在二次计费风险")
	}
}

// TestMultiAgentMeteringAggregation 验证 Token 计量：三条消耗事实、合计 2300、回流 2 条。
func TestMultiAgentMeteringAggregation(t *testing.T) {
	db := filepath.Join(t.TempDir(), "audit.db")
	res := runMultiAgentForTest(t, db)

	if res.TotalTokens != 2300 {
		t.Errorf("合计 tokens = %d, want 2300（300 + 1200 + 800）", res.TotalTokens)
	}
	if res.Backflows != 2 {
		t.Errorf("回流事件 = %d, want 2", res.Backflows)
	}
}

// TestMultiAgentEventDeltaIsStable 验证每次运行固定新增 6 条审计事件。
//
// 事件构成（可复核）：1 条 policy 拒绝 + 3 条委托裁决（2 allow + 1 deny）+ 2 条回流。
// 若这个数字变了，要么流程改了，要么有重复写入——两种都该被看见。
func TestMultiAgentEventDeltaIsStable(t *testing.T) {
	db := filepath.Join(t.TempDir(), "audit.db")
	res := runMultiAgentForTest(t, db)

	const want = 6
	if got := res.EventsAfter - res.EventsBefore; got != want {
		t.Errorf("首次运行新增事件 = %d, want %d", got, want)
	}

	// 同一库再跑一次：事件应继续累加 6 条，且链仍然自洽（Verify 在场景内执行）。
	res2 := runMultiAgentForTest(t, db)
	if res2.EventsBefore != res.EventsAfter {
		t.Errorf("第二次运行的起始事件数 = %d, 应为 %d", res2.EventsBefore, res.EventsAfter)
	}
	if got := res2.EventsAfter - res2.EventsBefore; got != want {
		t.Errorf("第二次运行新增事件 = %d, want %d", got, want)
	}
}
