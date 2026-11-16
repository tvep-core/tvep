// Package sdk 是插件作者最常用的便捷层。
//
// 它做两件事：把 contract 的类型与常量别名过来，提供一个最小可复制的插件模板。
// 它不包含内核实现，也不提供任何绕过 contract 的入口 —— sdk 里能做的事，
// 必须都能用 plugin_contract 做到。
//
// **定位澄清**：sdk 提供**常用别名**（类型、插件类型、审计阶段、权限串）；
// **契约本身仍以 `kernel/plugin_contract`（包名 contract）为准**。
// 需要未被别名覆盖的字段或新增契约项时，直接 import contract 即可，这不违反任何约束。
//
// 商业插件（分账、复杂风控）在闭源仓库中同样依赖本包，不享受额外特权。
package sdk

import (
	"context"
	"fmt"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

// APIVersion 是当前契约版本。
const APIVersion = contract.APIVersion

// 契约类型的别名，减少插件里的长导入。
type (
	Manifest         = contract.Manifest
	Plugin           = contract.Plugin
	Kernel           = contract.Kernel
	IdentityPort     = contract.IdentityPort
	MeteringPort     = contract.MeteringPort
	AuditPort        = contract.AuditPort
	Actor            = contract.Actor
	ActorID          = contract.ActorID
	AuditEvent       = contract.AuditEvent
	AuditStage       = contract.AuditStage
	Consumption      = contract.Consumption
	ConsumptionQuery = contract.ConsumptionQuery
	UsageQuery       = contract.UsageQuery
	UsageRecord      = contract.UsageRecord
	PluginType       = contract.PluginType
)

// 权限串别名。v1 只有这三项。
const (
	PermIdentityRead = contract.PermIdentityRead
	PermMeteringRead = contract.PermMeteringRead
	PermAuditWrite   = contract.PermAuditWrite
)

// 插件类型别名。清单里的 Type 只能是这三个值之一。
const (
	PluginTypeSettlement = contract.PluginTypeSettlement
	PluginTypeRisk       = contract.PluginTypeRisk
	PluginTypeObserver   = contract.PluginTypeObserver
)

// 审计阶段别名。写 AuditEvent.Stage 时用它们，不要手写字符串字面量。
const (
	StageIdentity   = contract.StageIdentity
	StagePolicy     = contract.StagePolicy
	StageMetering   = contract.StageMetering
	StageSettlement = contract.StageSettlement
	StagePlugin     = contract.StagePlugin
)

// NewManifest 生成一份通过校验的清单。权限只接受已冻结的三项。
func NewManifest(name, version string, pluginType PluginType, permissions ...string) (Manifest, error) {
	m := Manifest{
		APIVersion:  contract.APIVersion,
		Kind:        contract.KindPlugin,
		Name:        name,
		Version:     version,
		Type:        pluginType,
		Permissions: permissions,
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// Template 是最小插件骨架。业务插件从这里复制起步。
type Template struct {
	manifest Manifest
	kernel   Kernel
	started  time.Time
}

// NewTemplate 用已校验的清单构造模板。
func NewTemplate(m Manifest) (*Template, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &Template{manifest: m}, nil
}

// Manifest 见 contract.Plugin。
func (t *Template) Manifest() Manifest { return t.manifest }

// Init 见 contract.Plugin。这里演示三件事：核对内核不为空、
// 只按声明的权限取用端口、把启动动作写进审计。
func (t *Template) Init(ctx context.Context, k Kernel) error {
	if k == nil || k.Identity() == nil || k.Metering() == nil || k.Audit() == nil {
		return fmt.Errorf("%w: kernel ports incomplete", contract.ErrInvalidManifest)
	}
	t.kernel = k
	t.started = time.Now().UTC()

	for _, p := range t.manifest.Permissions {
		if !contract.PermissionKnown(p) {
			return fmt.Errorf("%w: %q", contract.ErrPermissionDenied, p)
		}
	}

	return k.Audit().Append(ctx, AuditEvent{
		Stage:   contract.StagePlugin,
		Action:  "plugin.init",
		Subject: t.manifest.Name,
		Outcome: "ok",
		Detail:  map[string]string{"version": t.manifest.Version, "type": string(t.manifest.Type)},
	})
}

// Close 见 contract.Plugin，必须幂等。
func (t *Template) Close(ctx context.Context) error {
	if t.kernel == nil {
		return nil
	}
	err := t.kernel.Audit().Append(ctx, AuditEvent{
		Stage:   contract.StagePlugin,
		Action:  "plugin.close",
		Subject: t.manifest.Name,
		Outcome: "ok",
	})
	t.kernel = nil
	return err
}

var _ contract.Plugin = (*Template)(nil)
