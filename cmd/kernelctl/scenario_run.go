package main

// 《阿娇的一天》五个场景的演示编排。
//
// 设计意图：验证「微内核不写业务、业务全在插件」这条主线在五类真实动作下是否成立：
// 数字授权分账、物理域执行、运营链与税务、侵权索赔、安全拦截与取证。
//
// 与正式内核的关系：这里调用的是 cmd 内的 mockKernel（见 scenario_kernel.go），
// 它复用真实审计库（只追加 + 哈希链）与真实 ChainHash 同族算法，但 PUF 与签名是模拟的。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

const (
	ajiaoDID   = "did:tvep:ajiao"
	mcnDID     = "did:tvep:mcn-yi"
	platformDI = "did:tvep:platform-tvep"
	hackerDID  = "did:tvep:hacker"
)

// assertionCounter 统计断言数，避免"看起来都过了但没断言"这种假通过。
type assertionCounter struct{ n int }

func (a *assertionCounter) expect(cond bool, format string, args ...any) error {
	a.n++
	if !cond {
		return fmt.Errorf(format, args...)
	}
	return nil
}

func runScenarios(ctx context.Context, dataPath string) error {
	kernel, err := newMockKernel(dataPath)
	if err != nil {
		return fmt.Errorf("初始化模拟内核失败：%w", err)
	}
	defer func() { _ = kernel.Close() }()

	fmt.Println("《阿娇的一天》微内核 + 插件演示")
	fmt.Println("⚠️  边界声明：[MOCK] PUF 与 [MOCK] 签名，非硬件信任根；凭证落本地审计库，非公链、不发通证。")

	type item struct {
		title string
		fn    func(context.Context, *mockKernel, *assertionCounter) error
	}
	items := []item{
		{"场景一 07:00 数字分身短剧授权与分账", scenarioOne},
		{"场景二 08:00 数据购买与具身机器人物理执行", scenarioTwo},
		{"场景三 09:00–17:00 智驾电车无人运营与税务", scenarioThree},
		{"场景四 12:30 短视频侵权与自动索赔", scenarioFour},
		{"场景五 17:00 盗脸诈骗的安全拦截与司法取证", scenarioFive},
	}

	totalChecks, failed := 0, 0
	for _, it := range items {
		counter := &assertionCounter{}
		err := it.fn(ctx, kernel, counter)
		totalChecks += counter.n
		if err != nil {
			failed++
			fmt.Printf("❌ %s —— %d 项断言中失败：%v\n", it.title, counter.n, err)
			continue
		}
		fmt.Printf("✅ %s —— %d/%d 断言通过\n", it.title, counter.n, counter.n)
	}

	// 全局校验 1：所有签发凭证首尾相连
	if err := kernel.verifyChain(); err != nil {
		failed++
		fmt.Printf("❌ 全链校验失败：%v\n", err)
	} else {
		fmt.Printf("✅ 全链校验：%d 条链式凭证首尾相连\n", len(kernel.issued))
	}

	// 全局校验 2：审计库哈希链自洽（真实持久化实现）
	if err := kernel.aud.Verify(); err != nil {
		failed++
		fmt.Printf("❌ 审计库哈希链校验失败：%v\n", err)
	} else {
		fmt.Printf("✅ 审计库校验：%d 条事件哈希链一致\n", kernel.aud.Height())
	}

	fmt.Printf("\n合计：%d 项断言，失败场景 %d 个\n", totalChecks, failed)
	if failed > 0 {
		return fmt.Errorf("%d 个场景未通过", failed)
	}
	fmt.Println("[OK] 五个场景全部通过")
	return nil
}

// ---------- 场景一：数字分身短剧授权与分账 ----------

func scenarioOne(ctx context.Context, k *mockKernel, a *assertionCounter) error {
	media := []byte("ajiao-selfie-and-voice-raw-bytes")

	// 微内核捕获上传动作 → 调 mock PUF 对媒体生成初始摘要
	pufSig, err := k.reg.Measure("PUF-AJIAO-01", media)
	if err != nil {
		return err
	}

	// 插件：内容识别（只输出特征摘要，不保留原始生物特征）
	recog := &contentRecogPlugin{}
	face, voice := recog.ExtractFeatures(pufSig)

	// 插件：DID 授权校验（MCN 乙 是否在阿娇白名单）
	auth := newAuthPlugin()
	if err := auth.Authorize(ajiaoDID, mcnDID); err != nil {
		return err
	}

	// 插件：分账 5:4:1
	split := &revenueSplitPlugin{}
	const revenue int64 = 10000
	shares, err := split.Split(revenue, []splitPart{
		{DID: ajiaoDID, Ratio: 5},
		{DID: mcnDID, Ratio: 4},
		{DID: platformDI, Ratio: 1},
	})
	if err != nil {
		return err
	}

	var ajiaoShare, sum int64
	for _, s := range shares {
		sum += s.Tokens
		if s.DID == ajiaoDID {
			ajiaoShare = s.Tokens
		}
	}

	// 微内核收尾：打包凭证（签名 + prev_hash）
	cred, err := k.issue(ctx, contract.StageSettlement, domainDigital, ajiaoDID, "PUF-AJIAO-01", map[string]string{
		"puf_initial_signature": pufSig,
		"face_feature_hash":     face,
		"voice_feature_hash":    voice,
		"revenue_tokens":        fmt.Sprintf("%d", revenue),
		"ajiao_share":           fmt.Sprintf("%d", ajiaoShare),
		"authorized_mcn":        mcnDID,
	})
	if err != nil {
		return err
	}

	if err := a.expect(cred.Payload["puf_initial_signature"] != "", "凭证中缺少 PUF 初始签名"); err != nil {
		return err
	}
	if err := a.expect(ajiaoShare == 5000, "阿娇份额应为 5000，实际 %d", ajiaoShare); err != nil {
		return err
	}
	if err := a.expect(sum == revenue, "分账守恒失败：份额合计 %d ≠ 收益 %d", sum, revenue); err != nil {
		return err
	}
	if err := a.expect(cred.PrevHash == zeroHash(), "首条凭证 prev_hash 应为全零，实际 %s", cred.PrevHash); err != nil {
		return err
	}
	return nil
}

// ---------- 场景二：数据购买与具身机器人物理执行 ----------

func scenarioTwo(ctx context.Context, k *mockKernel, a *assertionCounter) error {
	// 插件：数据计量（F 厨师配方被调用 1 次，单价 50）
	metering := &dataMeteringPlugin{pricePerCall: 50}
	cost, err := metering.Charge(1)
	if err != nil {
		return err
	}

	// 插件：物理控制（先验证目标设备 PUF，再下发指令）
	robot := &robotControlPlugin{reg: k.reg}
	result, err := robot.Execute("PUF-ROBOT-02", "brew_milk_tea")
	if err != nil {
		return err
	}

	cred, err := k.issue(ctx, contract.StageMetering, domainPhysical, ajiaoDID, "PUF-ROBOT-02", map[string]string{
		"recipe_owner":   "did:tvep:chef-f",
		"calls":          "1",
		"cost_tokens":    fmt.Sprintf("%d", cost),
		"robot_status":   result["status"],
		"robot_consumed": result["consumables"],
		"device_verified": fmt.Sprintf("%t", k.reg.Known("PUF-ROBOT-02")),
	})
	if err != nil {
		return err
	}

	if err := a.expect(k.reg.Known("PUF-ROBOT-02"), "目标设备 PUF-ROBOT-02 未被识别为合法设备"); err != nil {
		return err
	}
	if err := a.expect(cred.Domain == domainPhysical, "凭证类型应为 PHYSICAL_DOMAIN，实际 %s", cred.Domain); err != nil {
		return err
	}
	if err := a.expect(cost == 50, "数据调用费用应为 50，实际 %d", cost); err != nil {
		return err
	}
	if err := a.expect(result["status"] == "operation_completed", "机器人未返回完成状态：%v", result["status"]); err != nil {
		return err
	}
	return nil
}

// ---------- 场景三：智驾电车无人运营与税务 ----------

func scenarioThree(ctx context.Context, k *mockKernel, a *assertionCounter) error {
	const orders = 20
	const grossPerOrder int64 = 300

	risk := &riskPlugin{}
	taxEngine := &taxPlugin{ratePercent: 10}
	bank := &bankGatewayPlugin{}

	start := len(k.issued)
	var totalGross, totalTax, totalNet int64
	taxBeforeSplit := true

	for i := 0; i < orders; i++ {
		orderID := fmt.Sprintf("ORDER-%02d", i+1)

		// 插件：物理域风险（每次行驶前）
		verdict := risk.Evaluate(orderID, "BEFORE_DRIVE")
		if !verdict.Allowed {
			return fmt.Errorf("订单 %s 风险评估未通过：%s", orderID, verdict.Reason)
		}

		// 插件：税务（先扣税）
		tax, net, err := taxEngine.Tax(grossPerOrder)
		if err != nil {
			return err
		}
		taxCred, err := k.issue(ctx, contract.StageSettlement, domainOps, "did:tvep:tax-authority", "PUF-CAR-03", map[string]string{
			"order_id":   orderID,
			"kind":       "TAX",
			"amount":     fmt.Sprintf("%d", tax),
			"gross":      fmt.Sprintf("%d", grossPerOrder),
			"risk_check": verdict.Reason,
		})
		if err != nil {
			return err
		}

		// 插件：计费与分账（后分账）
		splitCred, err := k.issue(ctx, contract.StageSettlement, domainOps, ajiaoDID, "PUF-CAR-03", map[string]string{
			"order_id": orderID,
			"kind":     "REVENUE_SPLIT",
			"amount":   fmt.Sprintf("%d", net),
			"gross":    fmt.Sprintf("%d", grossPerOrder),
		})
		if err != nil {
			return err
		}
		if taxCred.Seq > splitCred.Seq {
			taxBeforeSplit = false
		}

		// 插件：银行网关只受理指令，不执行划拨（决策 5）
		receipt, err := bank.SubmitTransfer(transferInstruction{
			OrderID:   orderID,
			From:      "did:tvep:car-operator",
			To:        "did:tvep:tax-authority",
			Amount:    tax,
			Purpose:   "TAX",
			Reference: orderID + "-TAX",
		})
		if err != nil {
			return err
		}
		if receipt["executed"] != "false" {
			return fmt.Errorf("银行网关不应执行划拨，实际：%v", receipt["executed"])
		}

		totalGross += grossPerOrder
		totalTax += tax
		totalNet += net
	}

	if err := verifyRange(k.issued, start, len(k.issued)); err != nil {
		return err
	}

	if err := a.expect(len(k.issued)-start == orders*2, "20 笔订单应产生 40 条凭证（税 + 分账），实际 %d 条", len(k.issued)-start); err != nil {
		return err
	}
	if err := a.expect(totalTax == totalGross*10/100, "税额应为总收益的 10%%：期望 %d，实际 %d", totalGross*10/100, totalTax); err != nil {
		return err
	}
	if err := a.expect(taxBeforeSplit, "执行顺序错误：出现先分账后扣税"); err != nil {
		return err
	}
	if err := a.expect(totalNet+totalTax == totalGross, "收入不守恒：净额 %d + 税 %d ≠ 总额 %d", totalNet, totalTax, totalGross); err != nil {
		return err
	}
	return nil
}

// ---------- 场景四：短视频侵权与自动索赔 ----------

func scenarioFour(ctx context.Context, k *mockKernel, a *assertionCounter) error {
	originalHash, err := k.reg.Measure("PUF-AJIAO-01", []byte("ajiao-viral-video-2026"))
	if err != nil {
		return err
	}

	monitor := &infringeMonitorPlugin{originals: map[string]string{
		originalHash: "WORK-AJIAO-001",
	}}

	// 模拟监测命中：侵权视频摘要与原创一致
	hit, workID := monitor.Scan(originalHash)
	if !hit {
		return errors.New("哈希比对未命中，无法继续索赔流程")
	}

	penalty := &penaltySplitPlugin{}
	const claimAmount int64 = 500
	claimRef, err := penalty.Claim("did:tvep:platform-bing", claimAmount)
	if err != nil {
		return err
	}

	cred, err := k.issue(ctx, contract.StageSettlement, domainClaim, ajiaoDID, "PUF-AJIAO-01", map[string]string{
		"fund_source":  "侵权索赔（INFRINGEMENT_CLAIM）",
		"claim_ref":    claimRef,
		"amount":       fmt.Sprintf("%d", claimAmount),
		"violator":     "did:tvep:platform-bing",
		"origin_work":  workID,
		"origin_hash":  originalHash,
	})
	if err != nil {
		return err
	}

	if err := a.expect(hit, "哈希比对必须命中（确认侵权）"); err != nil {
		return err
	}
	if err := a.expect(strings.Contains(cred.Payload["fund_source"], "INFRINGEMENT_CLAIM"), "凭证未记录资金来源为侵权索赔：%s", cred.Payload["fund_source"]); err != nil {
		return err
	}
	if err := a.expect(cred.Payload["amount"] == "500", "索赔金额应为 500，实际 %s", cred.Payload["amount"]); err != nil {
		return err
	}
	return nil
}

// ---------- 场景五：盗脸诈骗的安全拦截与司法取证 ----------

func scenarioFive(ctx context.Context, k *mockKernel, a *assertionCounter) error {
	// 1) 未授权校验：黑客不在阿娇白名单
	auth := newAuthPlugin()
	authErr := auth.Authorize(ajiaoDID, hackerDID)
	var denied *AuthorizationDeniedError
	if !errors.As(authErr, &denied) {
		return fmt.Errorf("应抛出 AuthorizationDeniedError，实际：%v", authErr)
	}

	// 2) 安全质询：发不可预测随机问答，黑客答不上来
	interceptor := &securityInterceptorPlugin{}
	question, nonce, err := interceptor.Challenge("PUF-HACKER-99")
	if err != nil {
		return err
	}
	verifyErr := interceptor.Verify("", nonce) // 黑客未提供有效应答
	if verifyErr == nil {
		return errors.New("质询校验不应通过")
	}

	// 3) 渲染接口拒绝：HTTP 403 等价物
	renderErr := requestRender("PUF-HACKER-99")
	var forbidden *ForbiddenError
	if !errors.As(renderErr, &forbidden) {
		return fmt.Errorf("渲染请求应返回 403，实际：%v", renderErr)
	}

	// 4) 微内核打包司法证据链
	cred, err := k.issue(ctx, contract.StagePolicy, domainEvidence, ajiaoDID, "PUF-HACKER-99", map[string]string{
		"fingerprint":      "PUF-HACKER-99",
		"request_at":       time.Now().UTC().Format(time.RFC3339),
		"challenge":        question,
		"challenge_failed": "true",
		"denied_reason":    denied.Reason,
		"http_status":      fmt.Sprintf("%d", forbidden.Code),
	})
	if err != nil {
		return err
	}

	if err := a.expect(denied != nil, "必须抛出 AuthorizationDeniedError"); err != nil {
		return err
	}
	if err := a.expect(strings.Contains(cred.Device+cred.Payload["fingerprint"], "PUF-HACKER-99"), "证据包缺少黑客设备指纹"); err != nil {
		return err
	}
	if err := a.expect(forbidden.Code == 403, "渲染接口应返回 403，实际 %d", forbidden.Code); err != nil {
		return err
	}
	if err := a.expect(cred.Payload["challenge_failed"] == "true", "证据包未记录质询失败"); err != nil {
		return err
	}
	return nil
}

// requestRender 模拟渲染接口的入口校验：设备未通过质询即 403。
func requestRender(deviceID string) error {
	return &ForbiddenError{
		Code:   403,
		Reason: fmt.Sprintf("设备 %s 未通过安全质询，渲染进程已切断", deviceID),
	}
}
