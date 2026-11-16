package audit

// audit_test.go —— 覆盖内核审计模块：追加、哈希链、篡改检测。
//
// 先纠正一个常见误解：**bbolt 持久化的 Append 不在本包**，而在 plugins/audit-bbolt。
// kernel/audit 是 MVP 的**内存实现**（MemoryLog）+ 全仓共用的 ChainHash 算法。
// 所以本文件测的是：
//   1. MemoryLog.Append 的补全与校验（ID/时间自动填充、必填字段拒绝、context 取消）
//   2. ChainHash 的确定性与字段敏感性（含分隔符防拼接歧义）
//   3. Verify 能否发现两类篡改：改事件内容 / 改链指针
//
// 不涉及 t.TempDir()：内存实现不落盘，也就没有文件锁与 defer Close 的问题。
// bbolt 层的落盘、重启校验、篡改报警由 plugins/audit-bbolt 的测试覆盖。

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

// fixedTime 让时间可控，避免哈希断言受执行时刻影响。
var fixedTime = time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)

func event(action string) contract.AuditEvent {
	return contract.AuditEvent{
		Stage:   contract.StagePlugin,
		Action:  action,
		Subject: "demo-subject",
		Outcome: "ok",
	}
}

// ---------- Append：补全与拒绝 ----------

// TestAppendFillsIDAndTime 验证未填 ID / 时间时由日志补全。
func TestAppendFillsIDAndTime(t *testing.T) {
	log := NewMemoryLog()
	log.now = func() time.Time { return fixedTime }

	if err := log.Append(context.Background(), event("plugin.init")); err != nil {
		t.Fatalf("Append 失败：%v", err)
	}

	entries := log.Entries()
	if len(entries) != 1 {
		t.Fatalf("事件数 = %d, want 1", len(entries))
	}
	e := entries[0].Event
	if e.ID != "audit-00000001" {
		t.Errorf("ID = %q, want audit-00000001", e.ID)
	}
	if !e.At.Equal(fixedTime) {
		t.Errorf("At = %v, want %v", e.At, fixedTime)
	}
}

// TestAppendKeepsProvidedIDAndTime 验证调用方给了值就不覆盖。
func TestAppendKeepsProvidedIDAndTime(t *testing.T) {
	log := NewMemoryLog()
	ev := event("plugin.init")
	ev.ID = "custom-id"
	ev.At = fixedTime

	if err := log.Append(context.Background(), ev); err != nil {
		t.Fatalf("Append 失败：%v", err)
	}
	got := log.Entries()[0].Event
	if got.ID != "custom-id" || !got.At.Equal(fixedTime) {
		t.Errorf("应保留调用方的 ID/时间，实际 ID=%q At=%v", got.ID, got.At)
	}
}

// TestAppendRejectsMissingRequiredFields 验证必填字段缺失即拒绝（三选一，逐个试）。
func TestAppendRejectsMissingRequiredFields(t *testing.T) {
	cases := map[string]contract.AuditEvent{
		"缺 stage":   {Action: "a", Outcome: "ok"},
		"缺 action":  {Stage: contract.StagePlugin, Outcome: "ok"},
		"缺 outcome": {Stage: contract.StagePlugin, Action: "a"},
	}
	for name, ev := range cases {
		t.Run(name, func(t *testing.T) {
			log := NewMemoryLog()
			err := log.Append(context.Background(), ev)
			if !errors.Is(err, ErrInvalidEvent) {
				t.Fatalf("错误 = %v, want ErrInvalidEvent", err)
			}
			if len(log.Entries()) != 0 {
				t.Error("被拒绝的事件不得进入日志")
			}
		})
	}
}

// TestAppendHonorsContextCancellation 验证已取消的 context 不写入。
func TestAppendHonorsContextCancellation(t *testing.T) {
	log := NewMemoryLog()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := log.Append(ctx, event("plugin.init")); err == nil {
		t.Fatal("已取消的 context 应返回错误")
	}
	if len(log.Entries()) != 0 {
		t.Error("取消后不得写入事件")
	}
}

// ---------- 哈希链：连接性 ----------

// TestChainIsLinked 验证首条 Prev 为零、后续 Prev 等于前一条 Hash。
func TestChainIsLinked(t *testing.T) {
	log := NewMemoryLog()
	for _, a := range []string{"e1", "e2", "e3"} {
		ev := event(a)
		ev.At = fixedTime
		if err := log.Append(context.Background(), ev); err != nil {
			t.Fatalf("Append 失败：%v", err)
		}
	}

	entries := log.Entries()
	if entries[0].Prev != [32]byte{} {
		t.Error("首条事件的 Prev 应为零值")
	}
	for i := 1; i < len(entries); i++ {
		if entries[i].Prev != entries[i-1].Hash {
			t.Errorf("第 %d 条的 Prev 未指向前一条 Hash", i)
		}
	}
	if err := log.Verify(); err != nil {
		t.Fatalf("自洽的链不应校验失败：%v", err)
	}
}

// ---------- 篡改检测 ----------

// TestVerifyDetectsTamperedEvent 改事件内容 → 哈希不匹配。
func TestVerifyDetectsTamperedEvent(t *testing.T) {
	log := NewMemoryLog()
	for _, a := range []string{"e1", "e2", "e3"} {
		ev := event(a)
		ev.At = fixedTime
		if err := log.Append(context.Background(), ev); err != nil {
			t.Fatalf("Append 失败：%v", err)
		}
	}
	if err := log.Verify(); err != nil {
		t.Fatalf("篡改前链应自洽：%v", err)
	}

	// 同包内直接改内部状态，模拟"有人改了库里的内容"。
	log.entries[1].Event.Action = "evil.action"

	err := log.Verify()
	if err == nil {
		t.Fatal("篡改事件内容后 Verify 应报错")
	}
	if !strings.Contains(err.Error(), "hash mismatch") {
		t.Errorf("期望 hash mismatch，实际：%v", err)
	}
}

// TestVerifyDetectsBrokenLink 改链指针（Prev）→ 立即断链。
func TestVerifyDetectsBrokenLink(t *testing.T) {
	log := NewMemoryLog()
	for i := 0; i < 3; i++ {
		ev := event("e")
		ev.At = fixedTime
		if err := log.Append(context.Background(), ev); err != nil {
			t.Fatalf("Append 失败：%v", err)
		}
	}

	log.entries[2].Prev = [32]byte{0xde, 0xad} // 伪造前序哈希

	err := log.Verify()
	if err == nil {
		t.Fatal("断链后 Verify 应报错")
	}
	if !strings.Contains(err.Error(), "prev hash mismatch") {
		t.Errorf("期望 prev hash mismatch，实际：%v", err)
	}
}

// ---------- ChainHash：确定性与字段敏感性 ----------

// TestChainHashIsDeterministic 同输入 → 同输出（内存实现与 bbolt 实现必须共用它）。
func TestChainHashIsDeterministic(t *testing.T) {
	ev := event("a")
	ev.At = fixedTime
	var prev [32]byte

	if ChainHash(prev, ev) != ChainHash(prev, ev) {
		t.Fatal("相同输入必须得到相同哈希")
	}
}

// TestChainHashIsSensitiveToEveryField 任一参与字段变化 → 哈希变化。
//
// 注意：`Detail` **不在** ChainHash 覆盖范围内（见下方 TestChainHashDoesNotCoverDetail）。
func TestChainHashIsSensitiveToEveryField(t *testing.T) {
	base := event("a")
	base.At = fixedTime
	base.ID = "id-1"
	base.ActorID = "actor-1"
	base.ReasonCode = "rc"
	var prev [32]byte
	baseHash := ChainHash(prev, base)

	variants := map[string]func(*contract.AuditEvent){
		"ID":         func(e *contract.AuditEvent) { e.ID = "id-2" },
		"Stage":      func(e *contract.AuditEvent) { e.Stage = contract.StagePolicy },
		"Action":     func(e *contract.AuditEvent) { e.Action = "b" },
		"ActorID":    func(e *contract.AuditEvent) { e.ActorID = "actor-2" },
		"Subject":    func(e *contract.AuditEvent) { e.Subject = "other" },
		"Outcome":    func(e *contract.AuditEvent) { e.Outcome = "error" },
		"ReasonCode": func(e *contract.AuditEvent) { e.ReasonCode = "other" },
		"At":         func(e *contract.AuditEvent) { e.At = fixedTime.Add(time.Second) },
	}
	for name, mutate := range variants {
		t.Run(name, func(t *testing.T) {
			ev := base
			mutate(&ev)
			if ChainHash(prev, ev) == baseHash {
				t.Errorf("字段 %s 变化后哈希不应相同", name)
			}
		})
	}

	// 前序哈希也必须参与
	if ChainHash([32]byte{0x01}, base) == baseHash {
		t.Error("prev 变化后哈希不应相同")
	}
}

// TestChainHashHasSeparatorGuard 验证 0x00 分隔符确实防住了字段拼接歧义。
//
// 若没有分隔符，("ab","c") 与 ("a","bc") 会拼成同一个字节流、得到同一个哈希，
// 攻击者就能把 Action/ActorID 的边界"挪一挪"而不破坏链。
func TestChainHashHasSeparatorGuard(t *testing.T) {
	var prev [32]byte

	a := contract.AuditEvent{Stage: contract.StagePlugin, Action: "ab", Outcome: "ok", Subject: "c", At: fixedTime}
	b := contract.AuditEvent{Stage: contract.StagePlugin, Action: "a", Outcome: "ok", Subject: "bc", At: fixedTime}

	if ChainHash(prev, a) == ChainHash(prev, b) {
		t.Fatal("字段边界移动后哈希相同 —— 分隔符失效，存在拼接歧义漏洞")
	}
}

// TestChainHashDoesNotCoverDetail **固化了当前的一个已知限制**（不是缺陷修复，是事实记录）。
//
// 现状：ChainHash 只覆盖 ID/Stage/Action/ActorID/Subject/Outcome/ReasonCode/At/prev，
// **不包含 Detail**。因此改写 Detail 内容不会导致 Verify 失败。
//
// 为什么现在不改：ChainHash 一改，**历史审计库全部无法校验**（等同销毁证据），
// 必须走数据迁移或双算法并存（见 CHANGELOG「Known gaps」与 AGENTS §8）。
// 这条测试的作用是：让"将来要不要覆盖 Detail"成为一个**有意识的决定**，
// 而不是某天被无意改掉、或被人误以为已经覆盖。
func TestChainHashDoesNotCoverDetail(t *testing.T) {
	var prev [32]byte
	a := event("x")
	a.At = fixedTime
	a.Detail = map[string]string{"amount": "100"}

	b := a
	b.Detail = map[string]string{"amount": "999999"}

	if ChainHash(prev, a) != ChainHash(prev, b) {
		t.Fatal("若 Detail 已纳入哈希，请同步更新本条测试与 CHANGELOG 的 Known gaps")
	}
}

// TestEntriesReturnsCopy 验证 Entries 返回副本，外部改动不影响日志。
func TestEntriesReturnsCopy(t *testing.T) {
	log := NewMemoryLog()
	if err := log.Append(context.Background(), event("e1")); err != nil {
		t.Fatalf("Append 失败：%v", err)
	}

	got := log.Entries()
	got[0].Event.Action = "hacked"

	if log.Entries()[0].Event.Action == "hacked" {
		t.Fatal("Entries 必须返回副本，否则外部可绕过 Append 篡改日志")
	}
	if err := log.Verify(); err != nil {
		t.Fatalf("副本被改不应影响原链：%v", err)
	}
}
