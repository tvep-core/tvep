// Package settlement 是内核的结算模块。
//
// 本包只产出「结算凭证 / 结算指令」，绝不持有资金、绝不执行划拨，也不存在
// 账户、余额、转账之类的类型或调用。真实资金划拨由持牌金融机构或银行完成（决策 5）。
//
// 分配算法本身不在这里：复杂分账属于闭源商业插件（决策 3），内核负责
// 校验、签发与留痕。v1 只保证 Token 守恒与必填字段完整，不解释 Weight 的语义。
package settlement

import (
	"errors"
	"fmt"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

var (
	// ErrInvalidInstruction 表示指令缺必填字段或区间非法。
	ErrInvalidInstruction = errors.New("settlement: invalid instruction")
	// ErrEmptyLines 表示没有任何分配行。
	ErrEmptyLines = errors.New("settlement: no lines")
	// ErrTokenNotBalanced 表示分配行合计与总额不一致。
	ErrTokenNotBalanced = errors.New("settlement: token total mismatch")
)

// Period 是结算周期，左闭右闭。
type Period struct {
	From time.Time
	To   time.Time
}

// Valid 报告周期是否成立。
func (p Period) Valid() bool {
	return !p.From.IsZero() && !p.To.IsZero() && !p.To.Before(p.From)
}

// Line 是一条分配。Weight 是分配插件给出的权重口径，内核只记录不解释。
type Line struct {
	Payee  contract.ActorID
	Tokens int64
	Weight string
}

// Instruction 是一张结算凭证。
//
// 结构上刻意不包含收款账号、付款动作与金额执行字段：内核只签发凭证，
// 资金划拨由持牌机构凭此凭证执行。Signature 的签发与验签方案待定。
type Instruction struct {
	ID          string
	Issuer      string
	Period      Period
	Lines       []Line
	TotalTokens int64
	CreatedAt   time.Time
	Reason      string
	Signature   string
}

// New 创建并校验一张结算凭证。
func New(issuer string, period Period, lines []Line, reason string) (Instruction, error) {
	if issuer == "" {
		return Instruction{}, fmt.Errorf("%w: issuer empty", ErrInvalidInstruction)
	}
	if !period.Valid() {
		return Instruction{}, fmt.Errorf("%w: period not valid", ErrInvalidInstruction)
	}
	if len(lines) == 0 {
		return Instruction{}, ErrEmptyLines
	}

	copied := make([]Line, len(lines))
	copy(copied, lines)

	ins := Instruction{
		ID:        newID(),
		Issuer:    issuer,
		Period:    period,
		Lines:     copied,
		CreatedAt: time.Now().UTC(),
		Reason:    reason,
	}
	for _, ln := range copied {
		ins.TotalTokens += ln.Tokens
	}
	if err := ins.Validate(); err != nil {
		return Instruction{}, err
	}
	return ins, nil
}

// Validate 校验凭证自身一致性：分配行合法且 Token 合计守恒。
func (i Instruction) Validate() error {
	if i.Issuer == "" {
		return fmt.Errorf("%w: issuer empty", ErrInvalidInstruction)
	}
	if !i.Period.Valid() {
		return fmt.Errorf("%w: period not valid", ErrInvalidInstruction)
	}
	if len(i.Lines) == 0 {
		return ErrEmptyLines
	}
	var sum int64
	for idx, ln := range i.Lines {
		if ln.Payee == "" {
			return fmt.Errorf("%w: line %d payee empty", ErrInvalidInstruction, idx)
		}
		if ln.Tokens <= 0 {
			return fmt.Errorf("%w: line %d tokens %d must be positive", ErrInvalidInstruction, idx, ln.Tokens)
		}
		sum += ln.Tokens
	}
	if sum != i.TotalTokens {
		return fmt.Errorf("%w: sum %d total %d", ErrTokenNotBalanced, sum, i.TotalTokens)
	}
	return nil
}

// newID 生成凭证号。分布式部署下需替换为含节点前缀的方案 —— 待定。
func newID() string {
	return fmt.Sprintf("sti-%d", time.Now().UTC().UnixNano())
}
