// Package audit 是内核的审计模块：只追加、可校验的审计日志。
//
// 设计取舍：contract.AuditPort 只暴露 Append，不暴露查询与修改 ——
// 插件能写、不能读，避免篡改与侧信道。查询与取证留在内核侧（Entries / Verify）。
//
// 状态：MVP 内存实现 + 前序哈希链，仅供内部验证。
// 存储后端、留存期、脱敏字段清单、跨境流转评估均待定（见 docs/architecture.md）。
package audit

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

// ErrInvalidEvent 表示审计事件缺必填字段。
var ErrInvalidEvent = errors.New("audit: invalid event: stage/action/outcome required")

// Entry 是日志中的一条记录，携带前序哈希与自身哈希。
type Entry struct {
	Event contract.AuditEvent
	Prev  [32]byte
	Hash  [32]byte
}

// MemoryLog 实现 contract.AuditPort。
type MemoryLog struct {
	mu      sync.Mutex
	now     func() time.Time
	seq     int
	entries []Entry
}

// NewMemoryLog 创建空日志。
func NewMemoryLog() *MemoryLog {
	return &MemoryLog{now: time.Now}
}

// Append 见 contract.AuditPort。未填 ID 与时间时由日志补全，保证同一条事件
// 在不同节点上拿到不同标识不属于契约承诺。
func (l *MemoryLog) Append(ctx context.Context, e contract.AuditEvent) error {
	if e.Stage == "" || e.Action == "" || e.Outcome == "" {
		return ErrInvalidEvent
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.seq++
	if e.ID == "" {
		e.ID = fmt.Sprintf("audit-%08d", l.seq)
	}
	if e.At.IsZero() {
		e.At = l.now()
	}

	var prev [32]byte
	if n := len(l.entries); n > 0 {
		prev = l.entries[n-1].Hash
	}
	l.entries = append(l.entries, Entry{Event: e, Prev: prev, Hash: ChainHash(prev, e)})
	return nil
}

// Verify 重新计算整条链，发现断链即返回错误。用于事后取证。
func (l *MemoryLog) Verify() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var prev [32]byte
	for i, entry := range l.entries {
		if entry.Prev != prev {
			return fmt.Errorf("audit: entry %d prev hash mismatch", i)
		}
		if got := ChainHash(prev, entry.Event); got != entry.Hash {
			return fmt.Errorf("audit: entry %d hash mismatch", i)
		}
		prev = entry.Hash
	}
	return nil
}

// Entries 返回日志副本，供内核侧取证与导出。插件拿不到此方法。
func (l *MemoryLog) Entries() []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()

	out := make([]Entry, len(l.entries))
	copy(out, l.entries)
	return out
}

// ChainHash 是审计哈希链的唯一算法：
// hash = SHA256(prevHash ‖ 事件时间 8 字节大端 ‖ 字段序列，字段以 0x00 分隔)。
//
// 内存实现（MemoryLog）与持久化实现（plugins/audit-bbolt）必须共用它。
// 一旦两处各写一份，链格式就会分叉，重启校验会误报篡改 —— 这是不可接受的。
func ChainHash(prev [32]byte, e contract.AuditEvent) [32]byte {
	h := sha256.New()
	h.Write(prev[:])

	// 定长前缀写时间，避免不同精度格式化造成哈希漂移。
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(e.At.UnixNano()))
	h.Write(ts[:])

	for _, field := range []string{e.ID, string(e.Stage), e.Action, string(e.ActorID), e.Subject, e.Outcome, e.ReasonCode} {
		h.Write([]byte(field))
		h.Write([]byte{0}) // 分隔符，防止字段拼接歧义
	}

	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

var _ contract.AuditPort = (*MemoryLog)(nil)
