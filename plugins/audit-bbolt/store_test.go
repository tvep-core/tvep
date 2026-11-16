package auditbbolt_test

import (
	"context"
	"path/filepath"
	"testing"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	auditbbolt "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

// TestAuditSurvivesReopen 是本轮的核心用例：
// 写入 7 条 → 关闭 → 重新打开同一文件 → 条数、内容、哈希链全部仍然成立。
func TestAuditSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.db")
	ctx := context.Background()

	s1, err := auditbbolt.Open(path)
	if err != nil {
		t.Fatalf("首次打开失败：%v", err)
	}
	for i := 0; i < 7; i++ {
		if err := s1.Append(ctx, contract.AuditEvent{
			Stage:   contract.StagePlugin,
			Action:  "test.append",
			Outcome: "ok",
			Detail:  map[string]string{"i": "x"},
		}); err != nil {
			t.Fatalf("第 %d 条写入失败：%v", i+1, err)
		}
	}
	if got := s1.Height(); got != 7 {
		t.Fatalf("写入后应为 7 条，实际 %d 条", got)
	}
	if err := s1.Verify(); err != nil {
		t.Fatalf("关闭前哈希链校验失败：%v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("关闭失败：%v", err)
	}

	// 模拟进程重启：重新打开同一个文件
	s2, err := auditbbolt.Open(path)
	if err != nil {
		t.Fatalf("重新打开失败：%v", err)
	}
	defer func() { _ = s2.Close() }()

	if got := s2.Height(); got != 7 {
		t.Fatalf("重启后应为 7 条，实际 %d 条（持久化失败）", got)
	}

	entries, err := s2.Entries()
	if err != nil {
		t.Fatalf("读取失败：%v", err)
	}
	if len(entries) != 7 {
		t.Fatalf("重启后应读到 7 条，实际 %d 条", len(entries))
	}
	if entries[0].Event.ID == "" {
		t.Fatal("事件 ID 未持久化")
	}

	if err := s2.Verify(); err != nil {
		t.Fatalf("重启后哈希链校验失败：%v", err)
	}

	// 重启后继续追加，链必须能接上
	if err := s2.Append(ctx, contract.AuditEvent{
		Stage:   contract.StagePlugin,
		Action:  "test.append.after.reopen",
		Outcome: "ok",
	}); err != nil {
		t.Fatalf("重启后追加失败：%v", err)
	}
	if got := s2.Height(); got != 8 {
		t.Fatalf("追加后应为 8 条，实际 %d 条", got)
	}
	if err := s2.Verify(); err != nil {
		t.Fatalf("追加后哈希链校验失败：%v", err)
	}
}

// TestRejectsInvalidEvent 确认持久化层不放宽契约：缺字段照样拒绝。
func TestRejectsInvalidEvent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.db")
	s, err := auditbbolt.Open(path)
	if err != nil {
		t.Fatalf("打开失败：%v", err)
	}
	defer func() { _ = s.Close() }()

	if err := s.Append(context.Background(), contract.AuditEvent{Stage: contract.StagePlugin}); err == nil {
		t.Fatal("缺 Action/Outcome 的事件竟然写入成功")
	}
	if got := s.Height(); got != 0 {
		t.Fatalf("被拒事件不应落盘，实际条数 %d", got)
	}
}
