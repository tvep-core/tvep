package settlement_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/settlement"
)

func validPeriod() settlement.Period {
	now := time.Now().UTC()
	return settlement.Period{From: now.Add(-24 * time.Hour), To: now}
}

func lines() []settlement.Line {
	return []settlement.Line{
		{Payee: "dev-platform", Tokens: 300, Weight: "platform"},
		{Payee: "agent-1", Tokens: 700, Weight: "executor"},
	}
}

// TestNewTokenConservation 是结算的核心不变量：
// 分配行之和必须等于总额；多一元少一元都是错的账。
func TestNewTokenConservation(t *testing.T) {
	ins, err := settlement.New("ent-1", validPeriod(), lines(), "unit-test")
	if err != nil {
		t.Fatalf("生成凭证失败：%v", err)
	}

	if ins.TotalTokens != 1000 {
		t.Fatalf("总额应为 1000，实际 %d", ins.TotalTokens)
	}
	var sum int64
	for _, ln := range ins.Lines {
		sum += ln.Tokens
	}
	if sum != ins.TotalTokens {
		t.Fatalf("Token 不守恒：分配行合计 %d，总额 %d", sum, ins.TotalTokens)
	}
	if ins.ID == "" {
		t.Fatal("凭证号不应为空")
	}
	if ins.CreatedAt.IsZero() {
		t.Fatal("创建时间不应为零值")
	}
	if err := ins.Validate(); err != nil {
		t.Fatalf("自产凭证应自洽，实际：%v", err)
	}
}

// TestNewRejectsZeroOrNegativeLine 验证"分配行为 0 / 负数"被拒。
// 0 元行会被下游当成"该主体无收益"，掩盖分账漏算；负数行则是资金外流的入口。
func TestNewRejectsZeroOrNegativeLine(t *testing.T) {
	cases := []struct {
		name  string
		lines []settlement.Line
	}{
		{"分配行为 0", []settlement.Line{{Payee: "agent-1", Tokens: 0, Weight: "w"}}},
		{"分配行为负", []settlement.Line{{Payee: "agent-1", Tokens: -100, Weight: "w"}}},
		{"混合中夹 0", []settlement.Line{
			{Payee: "agent-1", Tokens: 100, Weight: "w"},
			{Payee: "agent-2", Tokens: 0, Weight: "w"},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := settlement.New("ent-1", validPeriod(), tc.lines, "reason"); !errors.Is(err, settlement.ErrInvalidInstruction) {
				t.Fatalf("应返回 ErrInvalidInstruction，实际：%v", err)
			}
		})
	}
}

// TestNewRejectsEmptyLines 验证空分配表：一张没有任何分配行的凭证没有意义。
func TestNewRejectsEmptyLines(t *testing.T) {
	if _, err := settlement.New("ent-1", validPeriod(), nil, "reason"); !errors.Is(err, settlement.ErrEmptyLines) {
		t.Fatalf("应返回 ErrEmptyLines，实际：%v", err)
	}
	if _, err := settlement.New("ent-1", validPeriod(), []settlement.Line{}, "reason"); !errors.Is(err, settlement.ErrEmptyLines) {
		t.Fatalf("空切片应返回 ErrEmptyLines，实际：%v", err)
	}
}

// TestNewRejectsInvalidPeriod 验证"期间非法"：零值、倒置、缺一端，全部拒收。
// 周期错一天，账期就跨月，对账时无法解释。
func TestNewRejectsInvalidPeriod(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name   string
		period settlement.Period
	}{
		{"起止均为零", settlement.Period{}},
		{"缺起始", settlement.Period{To: now}},
		{"缺结束", settlement.Period{From: now}},
		{"起止倒置", settlement.Period{From: now, To: now.Add(-time.Hour)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := settlement.New("ent-1", tc.period, lines(), "reason"); !errors.Is(err, settlement.ErrInvalidInstruction) {
				t.Fatalf("应返回 ErrInvalidInstruction，实际：%v", err)
			}
		})
	}
}

// TestPeriodAllowsEqualEndpoints 起止相等是合法的（单点结算），别把边界搞成 bug。
func TestPeriodAllowsEqualEndpoints(t *testing.T) {
	now := time.Now().UTC()
	p := settlement.Period{From: now, To: now}
	if !p.Valid() {
		t.Fatal("起止相等应视为合法周期")
	}
	if _, err := settlement.New("ent-1", p, lines(), "reason"); err != nil {
		t.Fatalf("单点周期生成凭证失败：%v", err)
	}
}

// TestNewRejectsBadPayeeAndIssuer 验证参与方与签发方必填。
func TestNewRejectsBadPayeeAndIssuer(t *testing.T) {
	if _, err := settlement.New("ent-1", validPeriod(), []settlement.Line{{Tokens: 100}}, "reason"); !errors.Is(err, settlement.ErrInvalidInstruction) {
		t.Fatalf("空收款方应被拒，实际：%v", err)
	}
	if _, err := settlement.New("", validPeriod(), lines(), "reason"); !errors.Is(err, settlement.ErrInvalidInstruction) {
		t.Fatalf("空签发方应被拒，实际：%v", err)
	}
}

// TestValidateDetectsTamperedTotal 是守恒防线的第二道：
// 即便凭证是从外部读回来的（反序列化、手工构造），Validate 也必须发现总额被改过。
func TestValidateDetectsTamperedTotal(t *testing.T) {
	ins, err := settlement.New("ent-1", validPeriod(), lines(), "reason")
	if err != nil {
		t.Fatalf("生成凭证失败：%v", err)
	}

	ins.TotalTokens += 1 // 模拟有人在落盘或传输途中改了总额
	if err := ins.Validate(); !errors.Is(err, settlement.ErrTokenNotBalanced) {
		t.Fatalf("篡改总额应返回 ErrTokenNotBalanced，实际：%v", err)
	}

	ins.TotalTokens -= 1 // 还原
	if err := ins.Validate(); err != nil {
		t.Fatalf("还原后应重新自洽，实际：%v", err)
	}
}

// TestNewCopiesInputLines 验证 New 对入参做了防御性拷贝：
// 调用方事后修改自己的切片，不能污染已签发的凭证。
func TestNewCopiesInputLines(t *testing.T) {
	src := lines()
	ins, err := settlement.New("ent-1", validPeriod(), src, "reason")
	if err != nil {
		t.Fatalf("生成凭证失败：%v", err)
	}

	src[0].Tokens = 999999

	if ins.Lines[0].Tokens != 300 {
		t.Fatalf("凭证被入参污染：期望 300，实际 %d", ins.Lines[0].Tokens)
	}
	if err := ins.Validate(); err != nil {
		t.Fatalf("凭证应保持自洽，实际：%v", err)
	}
}

// TestInstructionHasNoMoneyFields 是一份"结构防线"测试：
// 凭证里只允许出现词元分配，不允许出现金额、账户、划拨动作。
// 用反射枚举字段，防止后续新增 Amount / Account 字段破坏"凭证不含金额"的约束。
func TestInstructionHasNoMoneyFields(t *testing.T) {
	forbidden := map[string]bool{
		"Amount": true, "AmountCents": true, "Currency": true,
		"Account": true, "AccountNo": true, "BankAccount": true,
		"Transfer": true, "Payment": true, "Balance": true,
	}
	typ := reflect.TypeOf(settlement.Instruction{})
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		if forbidden[name] {
			t.Fatalf("凭证结构出现了资金相关字段 %q —— 内核不得持有资金或发起划拨（决策 5）", name)
		}
	}

	lineTyp := reflect.TypeOf(settlement.Line{})
	for i := 0; i < lineTyp.NumField(); i++ {
		name := lineTyp.Field(i).Name
		if forbidden[name] {
			t.Fatalf("分配行出现了资金相关字段 %q（决策 5）", name)
		}
	}
}
