package sdk

// sdk_test.go —— 覆盖 NewManifest 的边界条件，以及 Template 的最小生命周期。
//
// 覆盖范围：sdk 是第三方插件作者的直接依赖面，此处的校验结果会作用于所有插件。
// 权限串是大小写敏感的字面量，拼错一个字母即导致运行时拒绝，因此校验发生在构造期。

import (
	"context"
	"errors"
	"testing"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

// ---------- 测试替身（只实现契约，不引入内核实现） ----------

type nopIdentity struct{}

func (nopIdentity) Resolve(context.Context, contract.ActorID) (contract.Actor, error) {
	return contract.Actor{}, nil
}
func (nopIdentity) OwnerOf(context.Context, contract.ActorID) (contract.Actor, error) {
	return contract.Actor{}, nil
}
func (nopIdentity) Verify(context.Context, []byte) (contract.Actor, error) {
	return contract.Actor{}, nil
}

type nopMetering struct{}

func (nopMetering) Usage(context.Context, contract.UsageQuery) (contract.UsageRecord, error) {
	return contract.UsageRecord{}, nil
}
func (nopMetering) Consumptions(context.Context, contract.ConsumptionQuery) ([]contract.Consumption, error) {
	return nil, nil
}

type recordingAudit struct{ events []contract.AuditEvent }

func (r *recordingAudit) Append(_ context.Context, e contract.AuditEvent) error {
	r.events = append(r.events, e)
	return nil
}

type fakeKernel struct {
	id  contract.IdentityPort
	met contract.MeteringPort
	aud contract.AuditPort
}

func (k fakeKernel) Identity() contract.IdentityPort { return k.id }
func (k fakeKernel) Metering() contract.MeteringPort { return k.met }
func (k fakeKernel) Audit() contract.AuditPort       { return k.aud }

func goodKernel() (fakeKernel, *recordingAudit) {
	aud := &recordingAudit{}
	return fakeKernel{id: nopIdentity{}, met: nopMetering{}, aud: aud}, aud
}

// ---------- NewManifest：正常路径 ----------

// TestNewManifestFillsContractFields 验证清单被填成契约要求的样子。
func TestNewManifestFillsContractFields(t *testing.T) {
	m, err := NewManifest("demo", "1.2.3", contract.PluginTypeObserver, PermAuditWrite)
	if err != nil {
		t.Fatalf("NewManifest 失败：%v", err)
	}
	if m.APIVersion != contract.APIVersion {
		t.Errorf("APIVersion = %q, want %q", m.APIVersion, contract.APIVersion)
	}
	if m.Kind != contract.KindPlugin {
		t.Errorf("Kind = %q, want %q", m.Kind, contract.KindPlugin)
	}
	if m.Name != "demo" || m.Version != "1.2.3" {
		t.Errorf("Name/Version = %q/%q", m.Name, m.Version)
	}
	if m.Type != contract.PluginTypeObserver {
		t.Errorf("Type = %q", m.Type)
	}
	if len(m.Permissions) != 1 || m.Permissions[0] != PermAuditWrite {
		t.Errorf("Permissions = %v, want [audit.write]", m.Permissions)
	}
	if err := m.Validate(); err != nil {
		t.Errorf("返回的清单应自洽，Validate 却失败：%v", err)
	}
}

// TestNewManifestAcceptsAllFrozenPermissions 验证三项冻结权限都能声明。
func TestNewManifestAcceptsAllFrozenPermissions(t *testing.T) {
	m, err := NewManifest("all-perms", "0.1.0", contract.PluginTypeRisk,
		PermIdentityRead, PermMeteringRead, PermAuditWrite)
	if err != nil {
		t.Fatalf("三项冻结权限应全部接受，实际报错：%v", err)
	}
	if len(m.Permissions) != 3 {
		t.Errorf("Permissions 数量 = %d, want 3", len(m.Permissions))
	}
}

// TestNewManifestAllowsEmptyPermissions 验证"不申请权限"是合法的。
//
// 注意：合法 ≠ 能干活。清单为空意味着插件不碰任何端口；
// "什么都没有也能装载"与"默认拒绝"是两件事，后者由 policy 负责。
func TestNewManifestAllowsEmptyPermissions(t *testing.T) {
	if _, err := NewManifest("observer-only", "0.1.0", contract.PluginTypeObserver); err != nil {
		t.Fatalf("空权限清单应合法，实际报错：%v", err)
	}
}

// TestNewManifestAcceptsEveryPluginType 验证三种插件类型都合法。
func TestNewManifestAcceptsEveryPluginType(t *testing.T) {
	for _, pt := range []PluginType{contract.PluginTypeSettlement, contract.PluginTypeRisk, contract.PluginTypeObserver} {
		if _, err := NewManifest("t", "0.1.0", pt); err != nil {
			t.Errorf("类型 %q 应被接受，实际报错：%v", pt, err)
		}
	}
}

// ---------- NewManifest：边界与错误路径 ----------

// TestNewManifestRejectsInvalidInput 覆盖所有"构造期就该失败"的输入。
func TestNewManifestRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name    string
		pname   string
		version string
		ptype   PluginType
		perms   []string
		wantErr error
	}{
		{"空名字", "", "0.1.0", contract.PluginTypeObserver, nil, contract.ErrInvalidManifest},
		{"纯空白名字", "   ", "0.1.0", contract.PluginTypeObserver, nil, contract.ErrInvalidManifest},
		{"空版本", "demo", "", contract.PluginTypeObserver, nil, contract.ErrInvalidManifest},
		{"纯空白版本", "demo", "\t\n", contract.PluginTypeObserver, nil, contract.ErrInvalidManifest},
		{"未知类型", "demo", "0.1.0", PluginType("bogus"), nil, contract.ErrInvalidManifest},
		{"空类型", "demo", "0.1.0", PluginType(""), nil, contract.ErrInvalidManifest},
		{"未冻结权限", "demo", "0.1.0", contract.PluginTypeObserver, []string{"settlement.write"}, contract.ErrPermissionDenied},
		{"权限大小写错误", "demo", "0.1.0", contract.PluginTypeObserver, []string{"Audit.Write"}, contract.ErrPermissionDenied},
		{"权限前后有空格", "demo", "0.1.0", contract.PluginTypeObserver, []string{" audit.write"}, contract.ErrPermissionDenied},
		{"权限拼写错误", "demo", "0.1.0", contract.PluginTypeObserver, []string{"audit.writ"}, contract.ErrPermissionDenied},
		{"多个权限其中之一非法", "demo", "0.1.0", contract.PluginTypeObserver,
			[]string{PermIdentityRead, "metering.write"}, contract.ErrPermissionDenied},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, err := NewManifest(c.pname, c.version, c.ptype, c.perms...)
			if err == nil {
				t.Fatalf("应返回错误，实际通过（清单=%+v）", m)
			}
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("错误类型 = %v, want %v（实际信息：%v）", err, c.wantErr, err)
			}
			// 失败时不得返回半成品清单，避免调用方误用。
			if m.Name != "" || m.Version != "" || len(m.Permissions) != 0 {
				t.Errorf("出错时应返回零值清单，实际：%+v", m)
			}
		})
	}
}

// ---------- Template：最小生命周期 ----------

// TestNewTemplateValidatesManifest 验证 NewTemplate 也会校验清单。
func TestNewTemplateValidatesManifest(t *testing.T) {
	if _, err := NewTemplate(Manifest{}); err == nil {
		t.Fatal("零值清单应被拒绝")
	}

	m, err := NewManifest("tpl", "0.1.0", contract.PluginTypeObserver, PermAuditWrite)
	if err != nil {
		t.Fatalf("NewManifest 失败：%v", err)
	}
	if _, err := NewTemplate(m); err != nil {
		t.Fatalf("合法清单应被接受：%v", err)
	}
}

// TestTemplateInitRequiresCompleteKernel 验证端口不全的内核被拒绝。
func TestTemplateInitRequiresCompleteKernel(t *testing.T) {
	m, err := NewManifest("tpl", "0.1.0", contract.PluginTypeObserver, PermAuditWrite)
	if err != nil {
		t.Fatalf("NewManifest 失败：%v", err)
	}
	tpl, err := NewTemplate(m)
	if err != nil {
		t.Fatalf("NewTemplate 失败：%v", err)
	}

	if err := tpl.Init(context.Background(), nil); err == nil {
		t.Fatal("nil 内核应被拒绝")
	}

	// 缺 audit 端口
	partial := fakeKernel{id: nopIdentity{}, met: nopMetering{}}
	if err := tpl.Init(context.Background(), partial); err == nil {
		t.Fatal("缺少 audit 端口的内核应被拒绝")
	}
}

// TestTemplateInitAndIdempotentClose 验证 Init 写审计、Close 幂等。
func TestTemplateInitAndIdempotentClose(t *testing.T) {
	m, err := NewManifest("tpl", "0.1.0", contract.PluginTypeObserver, PermAuditWrite)
	if err != nil {
		t.Fatalf("NewManifest 失败：%v", err)
	}
	tpl, err := NewTemplate(m)
	if err != nil {
		t.Fatalf("NewTemplate 失败：%v", err)
	}
	k, aud := goodKernel()

	if err := tpl.Init(context.Background(), k); err != nil {
		t.Fatalf("Init 失败：%v", err)
	}
	if len(aud.events) != 1 || aud.events[0].Action != "plugin.init" {
		t.Fatalf("Init 应写 1 条 plugin.init，实际：%+v", aud.events)
	}
	if aud.events[0].Detail["version"] != "0.1.0" {
		t.Errorf("Detail.version = %q", aud.events[0].Detail["version"])
	}

	if err := tpl.Close(context.Background()); err != nil {
		t.Fatalf("首次 Close 失败：%v", err)
	}
	afterFirst := len(aud.events)

	if err := tpl.Close(context.Background()); err != nil {
		t.Fatalf("重复 Close 不应报错：%v", err)
	}
	if len(aud.events) != afterFirst {
		t.Fatalf("重复 Close 不应再写审计：%d → %d", afterFirst, len(aud.events))
	}
	if afterFirst != 2 {
		t.Fatalf("事件数 = %d, want 2（init + close）", afterFirst)
	}
}

// TestConstantAliasesMatchContract 验证 sdk 的常量别名与契约一致。
//
// 覆盖范围：别名是"复制"而非"引用同一符号"（Go 的 const 别名是新常量），
// 一旦契约侧改了字符串而 sdk 忘了同步，插件就会写入旧值——而这类错误在
// 编译期完全看不出来，只会在审计库里出现一个"查不到归属"的阶段名。
func TestConstantAliasesMatchContract(t *testing.T) {
	checks := map[string][2]string{
		"PermIdentityRead":   {PermIdentityRead, contract.PermIdentityRead},
		"PermMeteringRead":   {PermMeteringRead, contract.PermMeteringRead},
		"PermAuditWrite":     {PermAuditWrite, contract.PermAuditWrite},
		"PluginTypeSettlement": {string(PluginTypeSettlement), string(contract.PluginTypeSettlement)},
		"PluginTypeRisk":       {string(PluginTypeRisk), string(contract.PluginTypeRisk)},
		"PluginTypeObserver":   {string(PluginTypeObserver), string(contract.PluginTypeObserver)},
		"StageIdentity":        {string(StageIdentity), string(contract.StageIdentity)},
		"StagePolicy":          {string(StagePolicy), string(contract.StagePolicy)},
		"StageMetering":        {string(StageMetering), string(contract.StageMetering)},
		"StageSettlement":      {string(StageSettlement), string(contract.StageSettlement)},
		"StagePlugin":          {string(StagePlugin), string(contract.StagePlugin)},
	}
	for name, pair := range checks {
		if pair[0] != pair[1] {
			t.Errorf("%s = %q, 契约侧为 %q（别名与契约不一致）", name, pair[0], pair[1])
		}
	}

	// 类型也必须保持契约类型，否则赋值给 Manifest.Type / AuditEvent.Stage 会编译失败。
	var _ PluginType = PluginTypeObserver
	var _ AuditStage = StagePlugin
}
