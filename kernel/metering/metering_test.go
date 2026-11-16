package metering_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	metering "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/metering"
	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

// 术语对照：产品文档里说的「计量指令」在代码中是 contract.Consumption，
// 去重靠 IdempotencyKey（幂等键）。一个请求重试 N 次，只能记 1 次账 —— 这是本文件的主题。

func makeConsumption(key string, tokens int64) contract.Consumption {
	return contract.Consumption{
		ActorID:        "actor-1",
		Tokens:         tokens,
		Resource:       "model-demo",
		IdempotencyKey: key,
	}
}

// TestDuplicateKeyBilledOnce 是最核心的用例：
// 同一幂等键重复提交，第二次必须被拒，且聚合用量不能翻倍。
func TestDuplicateKeyBilledOnce(t *testing.T) {
	ledger := metering.NewLedger()
	ctx := context.Background()

	if err := ledger.Record(makeConsumption("req-001", 1200)); err != nil {
		t.Fatalf("首次写入失败：%v", err)
	}

	// 模拟客户端重试（网络超时、未收到 ACK 等场景）
	if err := ledger.Record(makeConsumption("req-001", 1200)); !errors.Is(err, metering.ErrDuplicateKey) {
		t.Fatalf("重复提交应返回 ErrDuplicateKey，实际：%v", err)
	}

	usage, err := ledger.Usage(ctx, contract.UsageQuery{ActorID: "actor-1"})
	if err != nil {
		t.Fatalf("聚合查询失败：%v", err)
	}
	if usage.Tokens != 1200 {
		t.Fatalf("发生双倍扣费：期望 1200，实际 %d", usage.Tokens)
	}
	if usage.Entries != 1 {
		t.Fatalf("事件条数应为 1，实际 %d", usage.Entries)
	}
}

// TestConcurrentDuplicateOnlyBilledOnce 验证去重在并发下依然成立。
// 这是真实场景：多个 worker 同时重试同一请求。
func TestConcurrentDuplicateOnlyBilledOnce(t *testing.T) {
	ledger := metering.NewLedger()
	const attempts = 50
	const tokensPerCall = 100

	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted, duplicated := 0, 0
	var unexpected []error

	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := ledger.Record(makeConsumption("concurrent-key", tokensPerCall))

			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				accepted++
			case errors.Is(err, metering.ErrDuplicateKey):
				duplicated++
			default:
				unexpected = append(unexpected, err)
			}
		}()
	}
	wg.Wait()

	if len(unexpected) > 0 {
		t.Fatalf("出现意外错误：%v", unexpected)
	}
	if accepted != 1 {
		t.Fatalf("并发重试只能成功 1 次，实际 %d 次", accepted)
	}
	if duplicated != attempts-1 {
		t.Fatalf("其余 %d 次应全部判重，实际判重 %d 次", attempts-1, duplicated)
	}

	usage, err := ledger.Usage(context.Background(), contract.UsageQuery{ActorID: "actor-1"})
	if err != nil {
		t.Fatalf("聚合查询失败：%v", err)
	}
	if usage.Tokens != tokensPerCall {
		t.Fatalf("并发下发生双倍扣费：期望 %d，实际 %d", tokensPerCall, usage.Tokens)
	}
}

// TestDistinctKeysAccumulate 确认去重不会把正常的多笔调用误判为重复。
func TestDistinctKeysAccumulate(t *testing.T) {
	ledger := metering.NewLedger()
	for _, key := range []string{"req-a", "req-b", "req-c"} {
		if err := ledger.Record(makeConsumption(key, 100)); err != nil {
			t.Fatalf("写入 %s 失败：%v", key, err)
		}
	}

	usage, err := ledger.Usage(context.Background(), contract.UsageQuery{ActorID: "actor-1"})
	if err != nil {
		t.Fatalf("聚合查询失败：%v", err)
	}
	if usage.Tokens != 300 || usage.Entries != 3 {
		t.Fatalf("期望 3 条共 300 词元，实际 %d 条共 %d", usage.Entries, usage.Tokens)
	}
}

// TestRecordValidation 确认非法指令一律拒收 —— 尤其是非正的词元数，
// 否则「扣负数」就能变成充值入口。
func TestRecordValidation(t *testing.T) {
	cases := []struct {
		name string
		c    contract.Consumption
	}{
		{"缺幂等键", contract.Consumption{ActorID: "actor-1", Tokens: 10, Resource: "m"}},
		{"缺主体", contract.Consumption{Tokens: 10, Resource: "m", IdempotencyKey: "k"}},
		{"缺资源标识", contract.Consumption{ActorID: "actor-1", Tokens: 10, IdempotencyKey: "k"}},
		{"词元为 0", contract.Consumption{ActorID: "actor-1", Tokens: 0, Resource: "m", IdempotencyKey: "k"}},
		{"词元为负", contract.Consumption{ActorID: "actor-1", Tokens: -100, Resource: "m", IdempotencyKey: "k"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ledger := metering.NewLedger()
			if err := ledger.Record(tc.c); !errors.Is(err, metering.ErrInvalidConsumption) {
				t.Fatalf("应返回 ErrInvalidConsumption，实际：%v", err)
			}
			usage, err := ledger.Usage(context.Background(), contract.UsageQuery{ActorID: "actor-1"})
			if err != nil {
				t.Fatalf("聚合查询失败：%v", err)
			}
			if usage.Entries != 0 {
				t.Fatalf("被拒的指令不应落账，实际 %d 条", usage.Entries)
			}
		})
	}
}

// TestUsageWindowFilter 验证时间窗过滤：结算按周期取值，窗口错一天就是错的账。
func TestUsageWindowFilter(t *testing.T) {
	ledger := metering.NewLedger()
	now := time.Now().UTC()

	mk := func(key string, at time.Time, tokens int64) contract.Consumption {
		c := makeConsumption(key, tokens)
		c.At = at
		return c
	}

	if err := ledger.Record(mk("early", now.Add(-2*time.Hour), 100)); err != nil {
		t.Fatalf("写入失败：%v", err)
	}
	if err := ledger.Record(mk("mid", now.Add(-30*time.Minute), 200)); err != nil {
		t.Fatalf("写入失败：%v", err)
	}
	if err := ledger.Record(mk("late", now, 300)); err != nil {
		t.Fatalf("写入失败：%v", err)
	}

	usage, err := ledger.Usage(context.Background(), contract.UsageQuery{
		ActorID: "actor-1",
		From:    now.Add(-time.Hour), // 只应命中 mid 与 late
	})
	if err != nil {
		t.Fatalf("聚合查询失败：%v", err)
	}
	if usage.Tokens != 500 || usage.Entries != 2 {
		t.Fatalf("时间窗过滤错误：期望 2 条共 500，实际 %d 条共 %d", usage.Entries, usage.Tokens)
	}

	details, err := ledger.Consumptions(context.Background(), contract.ConsumptionQuery{
		ActorID: "actor-1",
		From:    now.Add(-time.Hour),
	})
	if err != nil {
		t.Fatalf("明细查询失败：%v", err)
	}
	if len(details) != 2 {
		t.Fatalf("明细应为 2 条，实际 %d 条", len(details))
	}
}

// TestUsageRejectsInvertedWindow 验证时间窗倒置被拒，而不是静默返回空结果。
func TestUsageRejectsInvertedWindow(t *testing.T) {
	ledger := metering.NewLedger()
	now := time.Now().UTC()

	_, err := ledger.Usage(context.Background(), contract.UsageQuery{
		ActorID: "actor-1",
		From:    now,
		To:      now.Add(-time.Hour),
	})
	if !errors.Is(err, contract.ErrInvalidQuery) {
		t.Fatalf("倒置时间窗应返回 ErrInvalidQuery，实际：%v", err)
	}

	if _, err := ledger.Usage(context.Background(), contract.UsageQuery{}); !errors.Is(err, contract.ErrInvalidQuery) {
		t.Fatalf("缺主体应返回 ErrInvalidQuery，实际：%v", err)
	}
}

// TestConsumptionsLimit 验证 limit 语义：<=0 取默认、超上限截断、负值报错。
func TestConsumptionsLimit(t *testing.T) {
	ledger := metering.NewLedger()
	for _, key := range []string{"k1", "k2", "k3"} {
		if err := ledger.Record(makeConsumption(key, 10)); err != nil {
			t.Fatalf("写入失败：%v", err)
		}
	}

	detail, err := ledger.Consumptions(context.Background(), contract.ConsumptionQuery{ActorID: "actor-1", Limit: 2})
	if err != nil {
		t.Fatalf("查询失败：%v", err)
	}
	if len(detail) != 2 {
		t.Fatalf("Limit=2 应返回 2 条，实际 %d 条", len(detail))
	}

	all, err := ledger.Consumptions(context.Background(), contract.ConsumptionQuery{ActorID: "actor-1"})
	if err != nil {
		t.Fatalf("查询失败：%v", err)
	}
	if len(all) != 3 {
		t.Fatalf("Limit=0 应返回默认上限内的全部 3 条，实际 %d 条", len(all))
	}

	if _, err := ledger.Consumptions(context.Background(), contract.ConsumptionQuery{ActorID: "actor-1", Limit: -1}); !errors.Is(err, contract.ErrInvalidQuery) {
		t.Fatalf("负 limit 应返回 ErrInvalidQuery，实际：%v", err)
	}
}
