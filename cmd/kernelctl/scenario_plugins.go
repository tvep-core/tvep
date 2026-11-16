package main

// 模拟业务插件。全部是[演示用]实现，不进入 kernel/ 与 plugins/ 的正式代码路径。
//
// 放置位置：不进入 plugins/。契约 v1 只冻结三个端口（见决策 2），未定义"业务插件被内核调用"
// 这一扩展点；若要移入 plugins/，需先定义 v2 扩展点。置于演示目录可避免误解契约能力范围。

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// ---------- 授权插件 ----------

type authPlugin struct {
	// ownerDID -> 允许的 requesterDID 集合
	whitelist map[string]map[string]bool
}

func newAuthPlugin() *authPlugin {
	return &authPlugin{whitelist: map[string]map[string]bool{
		"did:tvep:ajiao": {"did:tvep:mcn-yi": true},
	}}
}

func (p *authPlugin) Authorize(ownerDID, requesterDID string) error {
	allowed := p.whitelist[ownerDID]
	if !allowed[requesterDID] {
		return &AuthorizationDeniedError{
			OwnerDID:     ownerDID,
			RequesterDID: requesterDID,
			Reason:       "请求方不在授权白名单内",
		}
	}
	return nil
}

func (p *authPlugin) Grant(ownerDID, requesterDID string) {
	if p.whitelist[ownerDID] == nil {
		p.whitelist[ownerDID] = map[string]bool{}
	}
	p.whitelist[ownerDID][requesterDID] = true
}

// ---------- 内容识别插件 ----------

type contentRecogPlugin struct{}

// ExtractFeatures 返回（模拟的）面部与声纹特征摘要，不保留原始生物特征数据。
// 合规：健康/肖像/动作数据须脱敏，此实现只输出摘要，不落盘原图（《个人信息保护法》）。
func (p *contentRecogPlugin) ExtractFeatures(mediaHash string) (face, voice string) {
	return "face:" + short(mediaHash, "f"), "voice:" + short(mediaHash, "v")
}

func short(s, tag string) string {
	if len(s) < 12 {
		return tag + "-" + s
	}
	return tag + "-" + s[:12]
}

// ---------- 分账插件 ----------

type splitPart struct {
	DID   string
	Ratio int64 // 比例分子，例如 5 / 4 / 1
}

type splitShare struct {
	DID    string
	Tokens int64
	Ratio  string
}

type revenueSplitPlugin struct{}

// Split 按比例分配 total，并强制校验比例之和与最小份额（与 settlement 的守恒要求同源）。
func (p *revenueSplitPlugin) Split(total int64, parts []splitPart) ([]splitShare, error) {
	if total <= 0 {
		return nil, fmt.Errorf("分账总额必须为正，实际 %d", total)
	}
	if len(parts) == 0 {
		return nil, errors.New("分账参与方为空")
	}

	var denom int64
	for _, part := range parts {
		if part.DID == "" {
			return nil, errors.New("分账参与方 DID 为空")
		}
		if part.Ratio <= 0 {
			return nil, fmt.Errorf("参与方 %s 比例非法：%d", part.DID, part.Ratio)
		}
		denom += part.Ratio
	}

	out := make([]splitShare, 0, len(parts))
	var assigned int64
	for i, part := range parts {
		var amount int64
		if i == len(parts)-1 {
			amount = total - assigned // 余数归最后一方，避免舍入丢币
		} else {
			amount = total * part.Ratio / denom
			assigned += amount
		}
		out = append(out, splitShare{
			DID:    part.DID,
			Tokens: amount,
			Ratio:  fmt.Sprintf("%d/%d", part.Ratio, denom),
		})
	}
	return out, nil
}

// ---------- 数据计量插件 ----------

type dataMeteringPlugin struct{ pricePerCall int64 }

func (p *dataMeteringPlugin) Charge(calls int) (int64, error) {
	if calls < 0 {
		return 0, fmt.Errorf("调用次数非法：%d", calls)
	}
	return int64(calls) * p.pricePerCall, nil
}

// ---------- 物理控制插件（机器人） ----------

type robotControlPlugin struct{ reg *deviceRegistry }

// Execute 先校验目标设备 PUF 是否合法，再"下发指令"。
// 真实实现需经设备厂商的认证通道；此处仅验证设备是否在本仓库的注册表内。
func (p *robotControlPlugin) Execute(deviceID, command string) (map[string]string, error) {
	if !p.reg.Known(deviceID) {
		return nil, fmt.Errorf("目标设备 PUF 未注册，拒绝下发指令：%s", deviceID)
	}
	if strings.TrimSpace(command) == "" {
		return nil, errors.New("指令为空")
	}
	return map[string]string{
		"device":      deviceID,
		"command":     command,
		"status":      "operation_completed",
		"consumables": "milk-tea-pack:1;cup:1;water:300ml",
	}, nil
}

// ---------- 风险插件 ----------

type riskResult struct {
	Allowed bool
	Reason  string
}

type riskPlugin struct{}

// Evaluate 是运行态风控的最小模拟：真实风控属闭源商业插件（决策 3），内核只保留裁决点。
func (p *riskPlugin) Evaluate(orderID string, physicalPhase string) riskResult {
	if physicalPhase == "" {
		return riskResult{Allowed: false, Reason: "缺少物理域阶段标识"}
	}
	return riskResult{Allowed: true, Reason: "ok:" + orderID + ":" + physicalPhase}
}

// ---------- 税务插件 ----------

type taxPlugin struct{ ratePercent int64 }

func (p *taxPlugin) Tax(gross int64) (tax, net int64, err error) {
	if gross < 0 {
		return 0, 0, fmt.Errorf("订单金额非法：%d", gross)
	}
	tax = gross * p.ratePercent / 100
	return tax, gross - tax, nil
}

// ---------- 银行网关插件（只受理指令，不划拨） ----------

type transferInstruction struct {
	OrderID   string
	From      string
	To        string
	Amount    int64
	Purpose   string
	Reference string
}

type bankGatewayPlugin struct{}

// SubmitTransfer 只把指令归档并返回受理回执。
// 决策 5：内核不持有资金、不执行划拨；真实划拨由持牌金融机构/银行完成。
func (p *bankGatewayPlugin) SubmitTransfer(in transferInstruction) (map[string]string, error) {
	if in.Amount <= 0 {
		return nil, fmt.Errorf("划拨金额非法：%d", in.Amount)
	}
	if in.To == "" {
		return nil, errors.New("收款方为空")
	}
	return map[string]string{
		"receipt":   "RCPT-" + short(in.Reference, "r"),
		"status":    "instruction_accepted",
		"executor":  "持牌金融机构（本项目不执行划拨）",
		"executed":  "false",
		"reference": in.Reference,
	}, nil
}

// ---------- 侵权监测插件 ----------

type infringeMonitorPlugin struct{ originals map[string]string }

// Scan 用哈希比对判断是否与已登记原创作品一致。
// 真实实现需感知哈希（pHash）与人工复核；此处只做逐字节摘要比对，避免过度承诺准确率。
func (p *infringeMonitorPlugin) Scan(suspectHash string) (bool, string) {
	for hash, workID := range p.originals {
		if hash == suspectHash {
			return true, workID
		}
	}
	return false, ""
}

// ---------- 惩罚分账插件 ----------

type penaltySplitPlugin struct{}

// Claim 生成索赔指令，返回索赔单号。不执行扣款。
func (p *penaltySplitPlugin) Claim(violatorDID string, amount int64) (string, error) {
	if amount <= 0 {
		return "", fmt.Errorf("索赔金额非法：%d", amount)
	}
	if violatorDID == "" {
		return "", errors.New("侵权方 DID 为空")
	}
	return "CLAIM-" + short(violatorDID+fmt.Sprintf("%d", amount), "c"), nil
}

// ---------- 安全质询插件 ----------

type securityInterceptorPlugin struct{}

// Challenge 生成一次性随机质询（用 crypto/rand，不是数学随机）。
// 注意：这只防"猜"，不构成硬件级可信——内核没有度量设备运行环境。
func (p *securityInterceptorPlugin) Challenge(deviceID string) (question, nonce string, err error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("生成随机质询失败：%w", err)
	}
	nonce = hex.EncodeToString(buf)
	question = "请用设备私钥签署 nonce：" + nonce
	return question, nonce, nil
}

// Verify 校验应答。模拟实现：应答必须等于 nonce（真实实现是验签）。
func (p *securityInterceptorPlugin) Verify(answer, nonce string) error {
	if answer == "" || answer != nonce {
		return errors.New("质询应答失败")
	}
	return nil
}
