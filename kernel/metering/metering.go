// Package metering 是内核的计量模块：记录词元消耗事实。
//
// 边界：只产出口径可核验的用量事实，不做定价、不做分配。
// 写入方法 Record 只对内核开放；外挂插件只能拿到只读的 contract.MeteringPort。
//
// 合规硬约束：词元（Token）仅为 AI 服务计费计量单位，本模块不得引入
// 任何可转让、可拆分、可交易的权益表示。
//
// 状态：MVP 内存实现，仅供内部验证。持久化、对账周期与异常用量标记待定。
package metering

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

const (
	defaultLimit = 100
	maxLimit     = 1000
)

var (
	// ErrInvalidConsumption 表示消耗事实缺必填字段或数值非法。
	ErrInvalidConsumption = errors.New("metering: invalid consumption")
	// ErrDuplicateKey 表示幂等键重复，本次写入被丢弃（防重复计费）。
	ErrDuplicateKey = errors.New("metering: duplicate idempotency key")
)

// Ledger 实现 contract.MeteringPort（只读部分）并持有内核侧写入口。
type Ledger struct {
	mu      sync.RWMutex
	now     func() time.Time
	seq     int64
	entries []contract.Consumption
	seen    map[string]struct{}
}

// NewLedger 创建空账本。
func NewLedger() *Ledger {
	return &Ledger{
		now:  time.Now,
		seen: make(map[string]struct{}),
	}
}

// Record 写入一条消耗事实。内核内部调用，不经契约暴露。
func (l *Ledger) Record(c contract.Consumption) error {
	if c.ActorID == "" || c.Resource == "" || c.IdempotencyKey == "" {
		return fmt.Errorf("%w: actor/resource/idempotency_key required", ErrInvalidConsumption)
	}
	if c.Tokens <= 0 {
		return fmt.Errorf("%w: tokens must be positive, got %d", ErrInvalidConsumption, c.Tokens)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if _, dup := l.seen[c.IdempotencyKey]; dup {
		return ErrDuplicateKey
	}
	l.seq++
	if c.At.IsZero() {
		c.At = l.now()
	}
	if c.EventID == "" {
		c.EventID = fmt.Sprintf("cons-%08d", l.seq)
	}
	l.seen[c.IdempotencyKey] = struct{}{}
	l.entries = append(l.entries, c)
	return nil
}

// Usage 见 contract.MeteringPort。时间窗两端均可为零值，表示不设边界。
func (l *Ledger) Usage(ctx context.Context, q contract.UsageQuery) (contract.UsageRecord, error) {
	if err := validateWindow(q.ActorID, q.From, q.To); err != nil {
		return contract.UsageRecord{}, err
	}
	if err := ctx.Err(); err != nil {
		return contract.UsageRecord{}, err
	}

	l.mu.RLock()
	defer l.mu.RUnlock()

	rec := contract.UsageRecord{ActorID: q.ActorID, From: q.From, To: q.To}
	for _, c := range l.entries {
		if c.ActorID != q.ActorID || !inWindow(c.At, q.From, q.To) {
			continue
		}
		rec.Tokens += c.Tokens
		rec.Entries++
	}
	return rec, nil
}

// Consumptions 见 contract.MeteringPort。
func (l *Ledger) Consumptions(ctx context.Context, q contract.ConsumptionQuery) ([]contract.Consumption, error) {
	if err := validateWindow(q.ActorID, q.From, q.To); err != nil {
		return nil, err
	}
	if q.Limit < 0 {
		return nil, fmt.Errorf("%w: negative limit", contract.ErrInvalidQuery)
	}
	limit := q.Limit
	if limit == 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]contract.Consumption, 0, limit)
	for _, c := range l.entries {
		if len(out) == limit {
			break
		}
		if c.ActorID != q.ActorID || !inWindow(c.At, q.From, q.To) {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

func validateWindow(id contract.ActorID, from, to time.Time) error {
	if id == "" {
		return fmt.Errorf("%w: actor id required", contract.ErrInvalidQuery)
	}
	if !from.IsZero() && !to.IsZero() && to.Before(from) {
		return fmt.Errorf("%w: window end before start", contract.ErrInvalidQuery)
	}
	return nil
}

func inWindow(at, from, to time.Time) bool {
	if !from.IsZero() && at.Before(from) {
		return false
	}
	if !to.IsZero() && at.After(to) {
		return false
	}
	return true
}

var _ contract.MeteringPort = (*Ledger)(nil)
