// Command kernelctl 是 TVEP 2.0 微内核的最小可运行入口。
//
// 它不做业务，只做一件对外可验证的事：把内核串联成一条链路，
// 跑一遍「身份 → 裁决 → 计量 → 凭证 → 插件 → 审计持久化」，并在
// **关闭存储后重新打开**，证明审计记录真的落盘、哈希链在重启后仍然成立。
//
// 用法：
//
//	go run ./cmd/kernelctl
//	go run ./cmd/kernelctl -actor agent-card-007 -tokens 5000 -data data/audit.db
//
// 退出码：0 全链路通过；1 任一步骤失败。
// 注意：「未授权插件被拒绝」是**成功**用例 —— 默认拒绝是内核姿态。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/identity"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/metering"
	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/policy"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/settlement"
	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/sdk"
)

// pluginName 是本次演示的插件标识，仅用于权限授予与审计留痕。
const pluginName = "demo-observer"

// kernel 是 contract.Kernel 的具体装配：只做端口转发，不加业务逻辑。
type kernel struct {
	id  *identity.Registry
	led *metering.Ledger
	pol *policy.Engine
	aud *auditstore.Store
}

func (k *kernel) Identity() contract.IdentityPort { return k.id }
func (k *kernel) Metering() contract.MeteringPort { return k.led }
func (k *kernel) Audit() contract.AuditPort       { return k.aud }

var _ contract.Kernel = (*kernel)(nil)

func main() {
	agentID := flag.String("actor", "agent-001", "被计量智能体的标识")
	tokens := flag.Int64("tokens", 1200, "本次结算的模拟词元消耗（须 >= 2）")
	dataPath := flag.String("data", "data/audit.db", "审计库文件路径（bbolt 单文件）")
	verifyOnly := flag.Bool("verify-only", false, "只打开审计库并校验哈希链，不写入任何事件（备份校验用）")
	jsonOut := flag.Bool("json", false, "配合 -verify-only：输出结构化 JSON 报告（合规证据用；非 JSON 内容一律不打印）")
	mode := flag.String("mode", "scenarios", "运行模式：scenarios=《阿娇的一天》五场景（默认）｜core=内核链路演示")
	scenario := flag.String("scenario", "", "运行外部消费方场景：multiagent=多智能体协同（单层委托拦截 + 事件回流 + Token 计量）")
	flag.Parse()

	if *verifyOnly {
		if err := verifyAndReport(*dataPath, *jsonOut); err != nil {
			if !*jsonOut {
				fmt.Fprintf(os.Stderr, "\n[FAIL] %v\n", err)
			}
			os.Exit(1)
		}
		return
	}

	if *jsonOut {
		fmt.Fprintln(os.Stderr, "kernelctl: -json 只能与 -verify-only 一起使用")
		os.Exit(2)
	}

	// 外部消费方场景：只使用三端口 + policy，不改内核（见 multi_agent.go 顶部边界声明）。
	if *scenario != "" {
		switch *scenario {
		case "multiagent":
			if err := runMultiAgent(context.Background(), *dataPath); err != nil {
				fmt.Fprintf(os.Stderr, "\n[FAIL] %v\n", err)
				os.Exit(1)
			}
			return
		default:
			fmt.Fprintf(os.Stderr, "[FAIL] 未知 -scenario=%q，可选：multiagent\n", *scenario)
			os.Exit(2)
		}
	}

	switch *mode {
	case "scenarios":
		if err := runScenarios(context.Background(), *dataPath); err != nil {
			fmt.Fprintf(os.Stderr, "\n[FAIL] %v\n", err)
			os.Exit(1)
		}
		return
	case "core":
		if err := run(context.Background(), *agentID, *tokens, *dataPath); err != nil {
			fmt.Fprintf(os.Stderr, "\n[FAIL] %v\n", err)
			os.Exit(1)
		}
		fmt.Println("\n[OK] 全链路通过：审计已落盘，重启后哈希链一致，结算凭证 Token 守恒")
		return
	default:
		fmt.Fprintf(os.Stderr, "[FAIL] 未知 -mode=%q，可选：scenarios | core\n", *mode)
		os.Exit(2)
	}
}

// verifyReport 是 `-verify-only -json` 的输出结构（供合规举证与自动化消费）。
//
// 设计原则：**JSON 模式下 stdout 只有 JSON**，人类可读的中文说明一律不打，
// 这样才能 `> report.json` 直接存档、或被 jq / PowerShell 解析。
type verifyReport struct {
	Tool        string                      `json:"tool"`
	GeneratedAt string                      `json:"generated_at"`
	DataPath    string                      `json:"data_path"`
	Audit       verifyAuditBlock            `json:"audit"`
	Revocations auditstore.RevocationReport `json:"revocations"`
	// 按动作聚合的安全事件计数（认证失败/越权/限流/吊销/导出等），直接来自审计链本身。
	SecurityEvents map[string]int `json:"security_events_by_action"`
	EventsByStage  map[string]int `json:"events_by_stage"`
	Verdict        string         `json:"verdict"` // pass | fail
	FailReason     string         `json:"fail_reason,omitempty"`
}

type verifyAuditBlock struct {
	Events       int    `json:"events"`
	ChainOK      bool   `json:"chain_ok"`
	ChainError   string `json:"chain_error,omitempty"`
	FirstEventAt string `json:"first_event_at,omitempty"`
	LastEventAt  string `json:"last_event_at,omitempty"`
}

// verifyAndReport 是备份脚本与合规举证共用的只读模式：打开 → 校验 → 报告 → 关闭。
//
// 存在的理由：备份的价值不在「拷了一份文件」，而在「副本能被校验通过」；
// 合规举证的价值也不在「有日志」，而在「能证明日志没被改过」。
//
// 用**只读**打开：这样服务运行期间也能校验，不必先停服务。
func verifyAndReport(dataPath string, asJSON bool) error {
	absPath, err := filepath.Abs(dataPath)
	if err != nil {
		absPath = dataPath
	}

	now := time.Now().UTC().Format(time.RFC3339)

	store, err := auditstore.OpenReadOnly(dataPath)
	if err != nil {
		if asJSON {
			emitJSON(verifyReport{
				Tool:        "kernelctl",
				GeneratedAt: now,
				DataPath:    absPath,
				Verdict:     "fail",
				FailReason:  err.Error(),
			})
		}
		return err
	}
	defer func() { _ = store.Close() }()

	rep := verifyReport{
		Tool:           "kernelctl",
		GeneratedAt:    now,
		DataPath:       absPath,
		SecurityEvents: map[string]int{},
		EventsByStage:  map[string]int{},
	}
	rep.Audit.Events = store.Height()

	chainErr := store.Verify()
	rep.Audit.ChainOK = chainErr == nil
	if chainErr != nil {
		rep.Audit.ChainError = chainErr.Error()
		rep.Verdict = "fail"
		rep.FailReason = chainErr.Error()
	}

	// 聚合：按阶段与动作统计。这是"授权拦截统计"的真实来源——
	// 不是内存计数器（重启即归零），而是审计链上的历史事实。
	if entries, err := store.Entries(); err == nil && len(entries) > 0 {
		for i := range entries {
			e := entries[i].Event
			rep.EventsByStage[string(e.Stage)]++
			rep.SecurityEvents[e.Action]++
		}
		rep.Audit.FirstEventAt = entries[0].Event.At.UTC().Format(time.RFC3339)
		rep.Audit.LastEventAt = entries[len(entries)-1].Event.At.UTC().Format(time.RFC3339)
	}

	rev, err := store.VerifyRevocations()
	if err != nil {
		rev = auditstore.RevocationReport{OK: false, Problems: []string{err.Error()}}
	}
	rep.Revocations = rev
	if !rev.OK {
		rep.Verdict = "fail"
		if rep.FailReason == "" {
			rep.FailReason = "revocation list does not match the audit chain"
		}
	}

	if rep.Verdict == "" {
		rep.Verdict = "pass"
	}

	if asJSON {
		emitJSON(rep)
		if rep.Verdict != "pass" {
			return fmt.Errorf("%s", rep.FailReason)
		}
		return nil
	}

	// 人类可读模式（备份脚本依赖这里的 events= / chain= 两行，别改格式）。
	fmt.Printf("审计库：%s\n", absPath)
	fmt.Printf("事件数：%d\n", rep.Audit.Events)
	if rep.Audit.ChainOK {
		fmt.Println("哈希链：通过")
	} else {
		fmt.Printf("哈希链：失败（%s）\n", rep.Audit.ChainError)
	}
	fmt.Printf("吊销列表：共 %d 条（已锚定 %d / 无锚点 %d / 锚点缺失 %d / 内容不一致 %d）\n",
		rev.Total, rev.Anchored, rev.Unanchored, rev.MissingAnchor, rev.Mismatched)
	if len(rep.SecurityEvents) > 0 {
		keys := make([]string, 0, len(rep.SecurityEvents))
		for k := range rep.SecurityEvents {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Println("安全事件统计：")
		for _, k := range keys {
			if len(k) >= 5 && k[:5] == "http." {
				fmt.Printf("  %-24s %d\n", k, rep.SecurityEvents[k])
			}
		}
	}

	fmt.Printf("events=%d\n", rep.Audit.Events)
	if rep.Audit.ChainOK {
		fmt.Println("chain=ok")
	} else {
		fmt.Println("chain=broken")
	}
	if rev.OK {
		fmt.Println("revocations=ok")
	} else {
		fmt.Println("revocations=broken")
	}

	if rep.Verdict != "pass" {
		return fmt.Errorf("%s", rep.FailReason)
	}
	return nil
}

// emitJSON 把报告写到 stdout。缩进输出：合规材料通常要人也能读。
func emitJSON(rep verifyReport) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rep)
}

func run(ctx context.Context, agentID string, tokens int64, dataPath string) error {
	if tokens < 2 {
		return fmt.Errorf("tokens 须 >= 2（凭证要求每条分配行 > 0），当前 %d", tokens)
	}
	now := time.Now().UTC()

	// ---------- 0. 装配 ----------
	section("0. 装载内核 + 持久化审计存储")
	store, err := auditstore.Open(dataPath)
	if err != nil {
		return err
	}
	absPath, err := filepath.Abs(dataPath)
	if err != nil {
		absPath = dataPath
	}
	before := store.Height()

	idReg := identity.NewRegistry()
	k := &kernel{
		id:  idReg,
		led: metering.NewLedger(),
		pol: policy.NewEngine(idReg),
		aud: store,
	}
	fmt.Printf("契约版本：%s（已冻结端口 3 个：身份读 / 计量读 / 审计写）\n", contract.APIVersion)
	fmt.Printf("审计存储：%s（bbolt 单文件，纯 Go，无 CGO）\n", absPath)
	fmt.Printf("启动时已有审计事件：%d 条\n", before)
	fmt.Println("提示：本命令只验证骨架与契约，不构成任何对外能力承诺。")

	// ---------- 1. 身份与决策归属 ----------
	section("1. 身份与决策归属")
	enterprise := contract.Actor{
		ID:          "ent-renaijiao",
		Kind:        contract.ActorEnterprise,
		DisplayName: "深圳仁爱娇网络科技有限公司",
		IssuedAt:    now,
	}
	platform := contract.Actor{
		ID:          "dev-platform",
		Kind:        contract.ActorDeveloper,
		Owner:       enterprise.ID,
		DisplayName: "平台开发方",
		IssuedAt:    now,
	}
	agent := contract.Actor{
		ID:          contract.ActorID(agentID),
		Kind:        contract.ActorAgent,
		Owner:       platform.ID,
		DisplayName: "演示智能体",
		IssuedAt:    now,
	}
	for _, a := range []contract.Actor{enterprise, platform, agent} {
		if err := k.id.Register(a); err != nil {
			return err
		}
	}
	credential := []byte("demo-credential-" + agentID)
	if err := k.id.BindCredential(credential, agent.ID); err != nil {
		return err
	}

	verified, err := k.id.Verify(ctx, credential)
	if err != nil {
		return fmt.Errorf("凭证校验失败：%w", err)
	}
	root, err := k.id.OwnerOf(ctx, verified.ID)
	if err != nil {
		return fmt.Errorf("决策归属追溯失败：%w", err)
	}
	fmt.Printf("主体：%s（%s）\n", verified.ID, verified.Kind)
	fmt.Printf("决策归属链：%s → %s → %s\n", agent.ID, platform.ID, root.ID)

	if _, err := k.id.Verify(ctx, []byte("bogus")); !errors.Is(err, contract.ErrCredentialInvalid) {
		return fmt.Errorf("未登记凭证未被拒绝：%v", err)
	}
	fmt.Println("伪造凭证：已拒绝（ErrCredentialInvalid）")

	if err := k.aud.Append(ctx, contract.AuditEvent{
		Stage:   contract.StageIdentity,
		Action:  "identity.resolve",
		ActorID: agent.ID,
		Subject: string(root.ID),
		Outcome: "ok",
		Detail:  map[string]string{"owner_root": string(root.ID)},
	}); err != nil {
		return err
	}

	// ---------- 2. 裁决（默认拒绝） ----------
	section("2. 裁决：默认拒绝")
	if err := k.pol.Permit(pluginName,
		contract.PermIdentityRead, contract.PermMeteringRead, contract.PermAuditWrite); err != nil {
		return fmt.Errorf("授予插件权限失败：%w", err)
	}

	allowed := k.pol.Authorize(ctx, policy.Request{
		PluginName: pluginName,
		Permission: contract.PermMeteringRead,
		ActorID:    agent.ID,
		Action:     "metering.read",
		Resource:   "demo-model",
		Tokens:     tokens,
	})
	fmt.Printf("授权插件求读计量：allow=%v reason=%s\n", allowed.Allow, allowed.ReasonCode)
	if !allowed.Allow {
		return fmt.Errorf("已授权插件被拒绝：%s", allowed.Reason)
	}

	denied := k.pol.Authorize(ctx, policy.Request{
		PluginName: "unregistered-plugin",
		Permission: contract.PermMeteringRead,
		ActorID:    agent.ID,
	})
	if denied.Allow {
		return errors.New("默认拒绝失效：未授权插件被放行")
	}
	fmt.Printf("未授权插件求读计量：allow=false reason=%s（正确）\n", denied.ReasonCode)

	if err := k.aud.Append(ctx, contract.AuditEvent{
		Stage:      contract.StagePolicy,
		Action:     "policy.authorize",
		ActorID:    agent.ID,
		Subject:    pluginName,
		Outcome:    "allow",
		ReasonCode: allowed.ReasonCode,
	}); err != nil {
		return err
	}
	if err := k.aud.Append(ctx, contract.AuditEvent{
		Stage:      contract.StagePolicy,
		Action:     "policy.authorize",
		Subject:    "unregistered-plugin",
		Outcome:    "deny",
		ReasonCode: denied.ReasonCode,
	}); err != nil {
		return err
	}

	// ---------- 3. 计量（幂等去重） ----------
	section("3. 计量：记录消耗事实")
	consumption := contract.Consumption{
		ActorID:        agent.ID,
		Tokens:         tokens,
		Resource:       "demo-model",
		IdempotencyKey: "demo-key-001",
	}
	if err := k.led.Record(consumption); err != nil {
		return fmt.Errorf("写入消耗事实失败：%w", err)
	}
	if err := k.led.Record(consumption); !errors.Is(err, metering.ErrDuplicateKey) {
		return fmt.Errorf("幂等键重复未被拒绝，实际返回：%v", err)
	}
	fmt.Println("同一幂等键重复写入：已拒绝（防重复计费）")

	usage, err := k.led.Usage(ctx, contract.UsageQuery{ActorID: agent.ID})
	if err != nil {
		return fmt.Errorf("聚合用量查询失败：%w", err)
	}
	fmt.Printf("聚合用量：tokens=%d entries=%d（词元仅为计费计量单位，不可转让）\n",
		usage.Tokens, usage.Entries)

	if err := k.aud.Append(ctx, contract.AuditEvent{
		Stage:   contract.StageMetering,
		Action:  "metering.record",
		ActorID: agent.ID,
		Subject: consumption.Resource,
		Outcome: "ok",
		Detail:  map[string]string{"tokens": fmt.Sprintf("%d", usage.Tokens)},
	}); err != nil {
		return err
	}

	// ---------- 4. 结算凭证（只签发，不碰钱） ----------
	section("4. 结算凭证：只签发指令，不碰钱")
	share := tokens / 2
	lines := []settlement.Line{
		{Payee: platform.ID, Tokens: share, Weight: "platform"},
		{Payee: agent.ID, Tokens: tokens - share, Weight: "executor"},
	}
	instruction, err := settlement.New(
		string(enterprise.ID),
		settlement.Period{From: now.Add(-time.Hour), To: now},
		lines,
		"kernelctl 演示：按计量事实生成凭证",
	)
	if err != nil {
		return fmt.Errorf("生成结算凭证失败：%w", err)
	}
	fmt.Printf("凭证号：%s ｜ 合计 %d 词元（Token 守恒校验通过）\n",
		instruction.ID, instruction.TotalTokens)

	if err := k.aud.Append(ctx, contract.AuditEvent{
		Stage:   contract.StageSettlement,
		Action:  "settlement.issue",
		ActorID: enterprise.ID,
		Subject: instruction.ID,
		Outcome: "ok",
		Detail:  map[string]string{"total_tokens": fmt.Sprintf("%d", instruction.TotalTokens)},
	}); err != nil {
		return err
	}

	// ---------- 5. 插件装载（同一契约，无后门） ----------
	section("5. 插件装载：只经三端口接触内核")
	manifest, err := sdk.NewManifest(
		pluginName, "0.0.1", contract.PluginTypeObserver,
		sdk.PermIdentityRead, sdk.PermMeteringRead, sdk.PermAuditWrite,
	)
	if err != nil {
		return fmt.Errorf("插件清单校验失败：%w", err)
	}
	plugin, err := sdk.NewTemplate(manifest)
	if err != nil {
		return fmt.Errorf("插件构造失败：%w", err)
	}
	if err := plugin.Init(ctx, k); err != nil {
		return fmt.Errorf("插件初始化失败：%w", err)
	}
	fmt.Printf("插件 %s v%s 已装载（type=%s）\n", manifest.Name, manifest.Version, string(manifest.Type))
	if err := plugin.Close(ctx); err != nil {
		return fmt.Errorf("插件卸载失败：%w", err)
	}

	if _, err := sdk.NewManifest("bad-plugin", "0.0.1", contract.PluginTypeRisk, "settlement.write"); err == nil {
		return errors.New("未冻结的权限竟然通过了清单校验")
	}
	fmt.Println("声明未冻结权限（settlement.write）：清单校验拒绝（正确）")

	// ---------- 6. 持久化审计 + 链校验 ----------
	section("6. 审计：写入 bbolt + 哈希链校验")
	if err := store.Verify(); err != nil {
		return fmt.Errorf("审计链校验失败：%w", err)
	}
	printTail(store, 7)

	written := store.Height()
	if written != before+7 {
		return fmt.Errorf("本次应新增 7 条事件，实际新增 %d 条", written-before)
	}
	fmt.Printf("本次新增 7 条，累计 %d 条\n", written)

	if err := store.Close(); err != nil {
		return fmt.Errorf("关闭审计库失败：%w", err)
	}
	fmt.Println("审计库已关闭（模拟进程退出）")

	// ---------- 7. 重启校验 ----------
	section("7. 重启校验：重新打开同一个文件")
	reopened, err := auditstore.Open(dataPath)
	if err != nil {
		return fmt.Errorf("重启后打开失败：%w", err)
	}
	if got := reopened.Height(); got != written {
		_ = reopened.Close()
		return fmt.Errorf("重启后事件数不符：期望 %d，实际 %d", written, got)
	}
	if err := reopened.Verify(); err != nil {
		_ = reopened.Close()
		return fmt.Errorf("重启后哈希链校验失败：%w", err)
	}
	printTail(reopened, 7)
	fmt.Printf("重启后事件数 %d（关闭前 %d），哈希链一致\n", reopened.Height(), written)
	if err := reopened.Close(); err != nil {
		return fmt.Errorf("再次关闭失败：%w", err)
	}
	return nil
}

func printTail(store *auditstore.Store, n int) {
	entries, err := store.Entries()
	if err != nil {
		fmt.Printf("读取审计事件失败：%v\n", err)
		return
	}
	fmt.Printf("审计事件（累计）：%d 条\n", len(entries))
	start := 0
	if len(entries) > n {
		start = len(entries) - n
	}
	for i := start; i < len(entries); i++ {
		fmt.Printf("  #%02d %-10s %-22s %-5s hash=%x\n",
			i+1, entries[i].Event.Stage, entries[i].Event.Action,
			entries[i].Event.Outcome, entries[i].Hash[:6])
	}
}

func section(title string) {
	fmt.Printf("\n=== %s ===\n", title)
}
