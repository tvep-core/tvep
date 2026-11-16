package helloworld

import (
	"context"
	"strings"
	"testing"

	plugin_contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

// ---------- 测试替身：只实现契约，不引入内核实现 ----------
//
// 插件测试**不该**依赖真实内核（identity.Registry / metering.Ledger / bbolt）。
// 只实现三个端口接口的最小替身，测试才能快、稳、且不产生磁盘副作用。

type fakeIdentity struct{}

func (fakeIdentity) Resolve(context.Context, plugin_contract.ActorID) (plugin_contract.Actor, error) {
	return plugin_contract.Actor{}, nil
}
func (fakeIdentity) OwnerOf(context.Context, plugin_contract.ActorID) (plugin_contract.Actor, error) {
	return plugin_contract.Actor{}, nil
}
func (fakeIdentity) Verify(context.Context, []byte) (plugin_contract.Actor, error) {
	return plugin_contract.Actor{}, nil
}

type fakeMetering struct{}

func (fakeMetering) Usage(context.Context, plugin_contract.UsageQuery) (plugin_contract.UsageRecord, error) {
	return plugin_contract.UsageRecord{}, nil
}
func (fakeMetering) Consumptions(context.Context, plugin_contract.ConsumptionQuery) ([]plugin_contract.Consumption, error) {
	return nil, nil
}

// fakeAudit 记录所有 Append 调用，供断言"插件确实写了审计"。
type fakeAudit struct{ events []plugin_contract.AuditEvent }

func (f *fakeAudit) Append(_ context.Context, e plugin_contract.AuditEvent) error {
	f.events = append(f.events, e)
	return nil
}

type fakeKernel struct {
	id  plugin_contract.IdentityPort
	met plugin_contract.MeteringPort
	aud plugin_contract.AuditPort
}

func (k fakeKernel) Identity() plugin_contract.IdentityPort { return k.id }
func (k fakeKernel) Metering() plugin_contract.MeteringPort { return k.met }
func (k fakeKernel) Audit() plugin_contract.AuditPort       { return k.aud }

// newKernel 返回一个端口齐备的替身内核 + 可断言的审计替身。
func newKernel() (fakeKernel, *fakeAudit) {
	aud := &fakeAudit{}
	return fakeKernel{id: fakeIdentity{}, met: fakeMetering{}, aud: aud}, aud
}

// mustNew 构造插件并断言清单合法（任何一步失败都直接终止）。
func mustNew(t *testing.T) *Plugin {
	t.Helper()
	p, err := New()
	if err != nil {
		t.Fatalf("New() 失败：%v", err)
	}
	return p
}

// ---------- 清单 ----------

// TestManifestIsValid 验证清单能过契约校验，且只申请了 audit.write。
func TestManifestIsValid(t *testing.T) {
	m := mustNew(t).Manifest()

	if err := m.Validate(); err != nil {
		t.Fatalf("清单未通过校验：%v", err)
	}
	if m.APIVersion != plugin_contract.APIVersion {
		t.Fatalf("APIVersion = %q, want %q", m.APIVersion, plugin_contract.APIVersion)
	}
	if m.Name != "hello-world" {
		t.Fatalf("Name = %q", m.Name)
	}
	if len(m.Permissions) != 1 || m.Permissions[0] != plugin_contract.PermAuditWrite {
		t.Fatalf("权限应只有 audit.write，实际 %v（最小权限原则）", m.Permissions)
	}
}

// ---------- Init ----------

// TestInitRejectsIncompleteKernel 验证端口不全的内核会被拒绝。
// 这条对应 02 节：插件只经三端口接触内核，缺一个就不该进入服务状态。
func TestInitRejectsIncompleteKernel(t *testing.T) {
	p := mustNew(t)

	cases := map[string]fakeKernel{
		"nil kernel":      {},
		"missing audit":   {id: fakeIdentity{}, met: fakeMetering{}},
		"missing identity": {met: fakeMetering{}, aud: &fakeAudit{}},
	}
	for name, k := range cases {
		t.Run(name, func(t *testing.T) {
			var kernel plugin_contract.Kernel
			if name != "nil kernel" {
				kernel = k
			}
			if err := p.Init(context.Background(), kernel); err == nil {
				t.Fatal("端口不全时应返回错误")
			}
		})
	}
}

// TestInitWritesAudit 验证 Init 会写一条 hello.init 审计（03 节：有副作用必须留痕）。
func TestInitWritesAudit(t *testing.T) {
	p := mustNew(t)
	k, aud := newKernel()

	if err := p.Init(context.Background(), k); err != nil {
		t.Fatalf("Init 失败：%v", err)
	}

	if len(aud.events) != 1 {
		t.Fatalf("Init 应写 1 条审计，实际 %d", len(aud.events))
	}
	e := aud.events[0]
	if e.Action != "hello.init" {
		t.Fatalf("Action = %q, want hello.init", e.Action)
	}
	if e.Stage != plugin_contract.StagePlugin {
		t.Fatalf("Stage = %q, want plugin", e.Stage)
	}
	if e.Outcome != "ok" {
		t.Fatalf("Outcome = %q, want ok", e.Outcome)
	}
	if e.Subject != "hello-world" {
		t.Fatalf("Subject = %q, want hello-world", e.Subject)
	}
	if e.Detail["version"] != "0.1.0" {
		t.Fatalf("Detail.version = %q", e.Detail["version"])
	}
}

// ---------- 业务动作 ----------

// TestGreetBeforeInitFails 验证未 Init 就调用业务会报错（而不是静默什么都不做）。
func TestGreetBeforeInitFails(t *testing.T) {
	p := mustNew(t)
	if err := p.Greet(context.Background(), "world"); err == nil {
		t.Fatal("未 Init 时 Greet 应返回错误")
	}
}

// TestGreetWritesAudit 验证业务动作也写审计，且 Detail 里带摘要。
func TestGreetWritesAudit(t *testing.T) {
	p := mustNew(t)
	k, aud := newKernel()
	if err := p.Init(context.Background(), k); err != nil {
		t.Fatalf("Init 失败：%v", err)
	}

	if err := p.Greet(context.Background(), "world"); err != nil {
		t.Fatalf("Greet 失败：%v", err)
	}

	if len(aud.events) != 2 {
		t.Fatalf("应有 2 条审计（init + greet），实际 %d", len(aud.events))
	}
	e := aud.events[1]
	if e.Action != "hello.greet" || e.Subject != "world" || e.Outcome != "ok" {
		t.Fatalf("greet 事件字段不符：%+v", e)
	}
	if !strings.Contains(e.Detail["greeting"], "world") {
		t.Fatalf("Detail.greeting = %q", e.Detail["greeting"])
	}
}

// ---------- Close 幂等 ----------

// TestCloseIsIdempotent 是本文件最重要的一条（06 节错误 4）。
// 宿主会在异常路径上重复调用 Close；第二次必须不写审计、不报错。
func TestCloseIsIdempotent(t *testing.T) {
	p := mustNew(t)
	k, aud := newKernel()
	if err := p.Init(context.Background(), k); err != nil {
		t.Fatalf("Init 失败：%v", err)
	}

	if err := p.Close(context.Background()); err != nil {
		t.Fatalf("首次 Close 失败：%v", err)
	}
	afterFirst := len(aud.events)

	if err := p.Close(context.Background()); err != nil {
		t.Fatalf("重复 Close 不应报错：%v", err)
	}
	if len(aud.events) != afterFirst {
		t.Fatalf("重复 Close 不应再写审计：%d → %d", afterFirst, len(aud.events))
	}

	// init + close = 2 条，且第二条是 hello.close
	if afterFirst != 2 {
		t.Fatalf("事件数 = %d, want 2（init + close）", afterFirst)
	}
	if aud.events[1].Action != "hello.close" {
		t.Fatalf("最后一条 Action = %q, want hello.close", aud.events[1].Action)
	}
}

// TestCloseWithoutInitIsNoop 验证从未 Init 时的 Close 是安全的空操作。
func TestCloseWithoutInitIsNoop(t *testing.T) {
	p := mustNew(t)
	if err := p.Close(context.Background()); err != nil {
		t.Fatalf("未初始化的 Close 应返回 nil，实际：%v", err)
	}
}
