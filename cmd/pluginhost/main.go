// Command pluginhost 是"最小宿主"参考实现：把内核装配起来，加载一个插件，跑一次，再卸载。
//
// 背景：v1 不提供插件加载器（无 plugins.json、无动态发现）。
// 插件是同进程 Go 代码，挂载点为宿主中的一行 `plugin.Init(ctx, k)`。
// 本文件提供该行所需的完整上下文，用于验证装载、调用、卸载与链校验的闭环。
//
//	装配内核 → 构造插件 → Init（写审计）→ 业务调用（写审计）→ Close（写审计）→ 校验哈希链
//
// 用法：
//
//	go run ./cmd/pluginhost
//	go run ./cmd/pluginhost -data data/audit.db
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/identity"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/metering"
	plugin_contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
	helloworld "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/hello-world"
)

// hostKernel 把三个端口转给具体实现。注意它**只**实现 contract.Kernel 的三个访问器，
// 不额外暴露任何方法 —— 插件拿到的就是这个窄接口，没有后门。
type hostKernel struct {
	id  *identity.Registry
	led *metering.Ledger
	aud *auditstore.Store
}

func (h *hostKernel) Identity() plugin_contract.IdentityPort { return h.id }
func (h *hostKernel) Metering() plugin_contract.MeteringPort { return h.led }
func (h *hostKernel) Audit() plugin_contract.AuditPort       { return h.aud }

var _ plugin_contract.Kernel = (*hostKernel)(nil)

func main() {
	dataPath := flag.String("data", "data/audit.db", "审计库文件路径（bbolt 单文件）")
	flag.Parse()

	if err := run(context.Background(), *dataPath); err != nil {
		fmt.Fprintf(os.Stderr, "\n[FAIL] %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dataPath string) error {
	// ---------- 1. 装配内核 ----------
	store, err := auditstore.Open(dataPath)
	if err != nil {
		return fmt.Errorf("打开审计库失败：%w", err)
	}
	defer func() { _ = store.Close() }()

	before := store.Height()

	k := &hostKernel{
		id:  identity.NewRegistry(),
		led: metering.NewLedger(),
		aud: store,
	}

	fmt.Printf("契约版本：%s\n", plugin_contract.APIVersion)
	fmt.Printf("审计库：%s（启动时已有事件 %d 条）\n", dataPath, before)

	// ---------- 2. 构造插件并校验清单 ----------
	plugin, err := helloworld.New()
	if err != nil {
		return fmt.Errorf("插件构造失败（清单不合法）：%w", err)
	}
	m := plugin.Manifest()
	fmt.Printf("插件清单：name=%s version=%s type=%s permissions=%v\n",
		m.Name, m.Version, string(m.Type), m.Permissions)

	// ---------- 3. 挂载（v1 的挂载点就是这一行）----------
	if err := plugin.Init(ctx, k); err != nil {
		return fmt.Errorf("插件装载失败：%w", err)
	}
	fmt.Printf("插件 %s v%s 已装载\n", m.Name, m.Version)

	// ---------- 4. 调用一次业务动作 ----------
	if err := plugin.Greet(ctx, "world"); err != nil {
		return fmt.Errorf("业务调用失败：%w", err)
	}
	fmt.Println("业务调用完成：hello.greet subject=world")

	// ---------- 5. 卸载（必须幂等）----------
	if err := plugin.Close(ctx); err != nil {
		return fmt.Errorf("插件卸载失败：%w", err)
	}
	if err := plugin.Close(ctx); err != nil { // 第二次调用应无副作用
		return fmt.Errorf("重复卸载失败（Close 应幂等）：%w", err)
	}
	fmt.Println("插件已卸载（Close 调用两次，第二次无副作用）")

	// ---------- 6. 校验：审计链必须自洽 ----------
	if err := store.Verify(); err != nil {
		return fmt.Errorf("哈希链校验失败：%w", err)
	}
	after := store.Height()
	fmt.Printf("审计事件：%d → %d（新增 %d 条）\n", before, after, after-before)
	fmt.Println("哈希链：通过")
	fmt.Printf("events=%d\n", after)
	fmt.Println("chain=ok")

	log.SetOutput(os.Stderr) // 保持 stdout 干净，便于脚本解析 events= / chain=
	return nil
}
