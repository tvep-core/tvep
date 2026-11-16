// Package contract 是 TVEP 2.0 内核与任何插件之间唯一的接口事实源。
//
// 版本策略（决策 2）：v1 只冻结三个端口 —— 身份查询、计量读取、审计写入。
// 策略注册与结算扩展点推迟到 v2；此处刻意不为它们预留空接口，
// 以免插件作者对尚未定稿的扩展点形成依赖。
//
// 硬约束：
//  1. 词元（Token）仅为 AI 服务计费计量单位。契约中不存在任何可转让、
//     可拆分、可交易的权益类型，也不得由插件引入。
//  2. 插件只能经由 Kernel 暴露的三个端口接触内核，不得反向依赖具体实现。
//  3. 内核未显式授予的能力，一律按拒绝处理。
//
// 跨进程插件（gRPC / WASM / 子进程）的可序列化与错误码约束见 wire.go。
package contract

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// APIVersion 是契约版本号。破坏性变更必须递增版本并同步 sdk 与文档。
	APIVersion = "tvep/v0alpha1"
	// KindPlugin 是插件清单的 kind。
	KindPlugin = "plugin"
)

// 已冻结的权限串。v1 只有这三项，新增权限属于破坏性变更。
const (
	PermIdentityRead = "identity.read"
	PermMeteringRead = "metering.read"
	PermAuditWrite   = "audit.write"
)

var knownPermissions = map[string]struct{}{
	PermIdentityRead: {},
	PermMeteringRead: {},
	PermAuditWrite:   {},
}

// PermissionKnown 报告权限串是否属于 v1 已冻结集合。
// 策略层用它拒绝任何未经冻结的权限声明。
func PermissionKnown(p string) bool {
	_, ok := knownPermissions[p]
	return ok
}

var (
	ErrActorNotFound     = errors.New("contract: actor not found")
	ErrInvalidActor      = errors.New("contract: invalid actor")
	ErrCredentialInvalid = errors.New("contract: credential invalid")
	ErrInvalidQuery      = errors.New("contract: invalid query")
	ErrInvalidManifest   = errors.New("contract: invalid manifest")
	ErrPermissionDenied  = errors.New("contract: permission denied")
	ErrVersionMismatch   = errors.New("contract: plugin api version mismatch")
)

// ActorID 是参与方的稳定标识。
type ActorID string

// ActorKind 区分被计量的主体类型。
type ActorKind string

const (
	ActorAgent         ActorKind = "agent"
	ActorDeveloper     ActorKind = "developer"
	ActorEnterprise    ActorKind = "enterprise"
	ActorModelProvider ActorKind = "model_provider"
)

// Actor 是可被计量、可被结算的参与方。
// Owner 表达决策归属：该主体行为最终由谁承担责任（为空表示自身即责任主体）。
type Actor struct {
	ID          ActorID
	Kind        ActorKind
	Owner       ActorID
	DisplayName string
	IssuedAt    time.Time
	ExpiresAt   time.Time // 零值表示不过期
	Attributes  map[string]string
}

// Expired 报告主体在给定时刻是否已失效。
func (a Actor) Expired(at time.Time) bool {
	return !a.ExpiresAt.IsZero() && !at.Before(a.ExpiresAt)
}

// IdentityPort 是端口一：身份查询。只读，不提供注册与吊销（属内核内部）。
type IdentityPort interface {
	// Resolve 按标识查询主体。未登记或已失效返回 ErrActorNotFound。
	Resolve(ctx context.Context, id ActorID) (Actor, error)
	// OwnerOf 返回决策归属链的根（责任主体）。无上级时返回自身。
	OwnerOf(ctx context.Context, id ActorID) (Actor, error)
	// Verify 校验凭证并解析出主体。凭证方案未定，实现须自行定义字节格式。
	Verify(ctx context.Context, credential []byte) (Actor, error)
}

// UsageQuery 是计量读取的时间窗查询。
type UsageQuery struct {
	ActorID ActorID
	From    time.Time
	To      time.Time
}

// UsageRecord 是聚合视图：某个主体在时间窗内的词元消耗。
// Tokens 只是计费计量单位，不构成任何权益凭证。
type UsageRecord struct {
	ActorID ActorID
	From    time.Time
	To      time.Time
	Tokens  int64
	Entries int
}

// Consumption 是一条可核验的消耗事实。
type Consumption struct {
	EventID        string
	ActorID        ActorID
	At             time.Time
	Tokens         int64
	Resource       string // 模型或服务标识
	IdempotencyKey string // 去重键，防止重复计费
}

// ConsumptionQuery 是明细查询。
type ConsumptionQuery struct {
	ActorID ActorID
	From    time.Time
	To      time.Time
	Limit   int
}

// MeteringPort 是端口二：计量读取。
// 接口刻意不含任何写入方法 —— 计量的写入权只在内核内部（kernel/metering）。
type MeteringPort interface {
	// Usage 返回聚合用量。
	Usage(ctx context.Context, q UsageQuery) (UsageRecord, error)
	// Consumptions 返回时间窗内的消耗明细。
	Consumptions(ctx context.Context, q ConsumptionQuery) ([]Consumption, error)
}

// AuditStage 标记审计事件所属环节，与内核数据流 identity→policy→metering→settlement 对齐。
type AuditStage string

const (
	StageIdentity   AuditStage = "identity"
	StagePolicy     AuditStage = "policy"
	StageMetering   AuditStage = "metering"
	StageSettlement AuditStage = "settlement"
	StagePlugin     AuditStage = "plugin"
)

// AuditEvent 是一条不可篡改锚定的审计事件。
type AuditEvent struct {
	ID         string
	At         time.Time
	Stage      AuditStage
	Action     string
	ActorID    ActorID
	Subject    string
	Outcome    string // allow | deny | ok | error
	ReasonCode string
	Detail     map[string]string
}

// AuditPort 是端口三：审计写入。
// 只追加，不提供查询与修改 —— 插件不能读审计库，避免篡改与侧信道。
type AuditPort interface {
	Append(ctx context.Context, e AuditEvent) error
}

// PluginType 是插件的能力类别。v1 只用于声明，不参与运行时加载决策。
type PluginType string

const (
	PluginTypeSettlement PluginType = "settlement"
	PluginTypeRisk       PluginType = "risk"
	PluginTypeObserver   PluginType = "observer"
)

// Manifest 是插件清单。清单不合格的插件不得加载。
type Manifest struct {
	APIVersion  string
	Kind        string
	Name        string
	Version     string
	Type        PluginType
	Permissions []string
	Description string
}

// Validate 校验清单：版本、类别、权限必须在已冻结集合内。
func (m Manifest) Validate() error {
	if m.APIVersion != APIVersion {
		return fmt.Errorf("%w: got %q want %q", ErrVersionMismatch, m.APIVersion, APIVersion)
	}
	if m.Kind != KindPlugin {
		return fmt.Errorf("%w: kind %q", ErrInvalidManifest, m.Kind)
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("%w: name empty", ErrInvalidManifest)
	}
	if strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("%w: version empty", ErrInvalidManifest)
	}
	switch m.Type {
	case PluginTypeSettlement, PluginTypeRisk, PluginTypeObserver:
	default:
		return fmt.Errorf("%w: type %q", ErrInvalidManifest, m.Type)
	}
	for _, p := range m.Permissions {
		if _, ok := knownPermissions[p]; !ok {
			return fmt.Errorf("%w: unknown permission %q", ErrPermissionDenied, p)
		}
	}
	return nil
}

// Kernel 是内核暴露给插件的全部能力。v1 只有三个访问器，不提供其他入口。
type Kernel interface {
	Identity() IdentityPort
	Metering() MeteringPort
	Audit() AuditPort
}

// Plugin 是插件的生命周期契约。
type Plugin interface {
	Manifest() Manifest
	// Init 在内核授予权限后调用；返回错误则插件不进入服务状态。
	Init(ctx context.Context, k Kernel) error
	// Close 必须幂等，且不得阻塞内核退出。
	Close(ctx context.Context) error
}
