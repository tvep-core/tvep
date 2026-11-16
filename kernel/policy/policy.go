// Package policy 是内核的策略模块：v1 最小裁决器。
//
// 只做两件事，刻意不做第三件：
//  1. 按插件清单授予的权限做校验（未授予一律拒绝）；
//  2. 裁决某个调用是否放行，并给出可审计的理由码。
//
// 刻意不做：策略语言、条件表达式、风险评分融合 —— 这些是 v2 的内容，
// 复杂风控属于闭源商业插件（决策 3），内核只保留裁决点与理由码。
//
// # 与母案权利要求 5-7 的关系（法律依据，勿删）
//
// 母案 CN122966377A《数字内容自动分账方法、系统、设备及可读存储介质》的
// 权利要求 5、6、7 保护的是「分账前的安全验证过程」：
//   - 权 5：对分账请求做**意图解析**，并划分为低 / 中 / 高**三态风险**；
//   - 权 6：低风险直接执行、高风险转人工复核、中风险触发**多维度质询**
//     （意图、必要性、潜在危害等）；
//   - 权 7：以**加权评分模型**计算合规得分，达标才放行。
//
// 本包目前只实现二元（放行 / 拒绝），**不包含**三态分级、多维度质询与加权评分。
// 这不是遗漏，是有意收窄（决策 2：v1 只冻结三端口；复杂风控属闭源插件，决策 3）。
// 迭代提醒：补这项能力应作为 v2 策略扩展点或闭源风控插件，不要往 Authorize 里堆 if-else——
// 那会让契约与实现一起失稳，也会把"可裁决"变成"不可测"。
//
// 默认姿态：拒绝。任何未显式 Permit 的能力都不可用。
package policy

import (
	"context"
	"fmt"
	"sync"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

// 理由码。对外审计与排障以此为准，不要改字符串。
const (
	ReasonAllowed          = "allowed"
	ReasonPluginNotGranted = "plugin_permission_not_granted"
	ReasonActorNotFound    = "actor_not_found"
	ReasonInvalidRequest   = "invalid_request"
)

// Decision 是一次裁决结果。
type Decision struct {
	Allow      bool
	ReasonCode string
	Reason     string
}

// Request 是一次待裁决的调用。
type Request struct {
	PluginName string
	Permission string
	ActorID    contract.ActorID
	Action     string
	Resource   string
	Tokens     int64
}

// Engine 是 v1 裁决器。identity 可为空（此时跳过主体存在性校验）。
type Engine struct {
	mu       sync.RWMutex
	identity contract.IdentityPort
	grants   map[string]map[string]struct{}
}

// NewEngine 创建裁决器。
func NewEngine(id contract.IdentityPort) *Engine {
	return &Engine{
		identity: id,
		grants:   make(map[string]map[string]struct{}),
	}
}

// Permit 显式授予某插件若干权限。只接受已冻结的权限串。
func (e *Engine) Permit(pluginName string, permissions ...string) error {
	if pluginName == "" {
		return fmt.Errorf("%w: plugin name empty", contract.ErrPermissionDenied)
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	set := e.grants[pluginName]
	if set == nil {
		set = make(map[string]struct{}, len(permissions))
		e.grants[pluginName] = set
	}
	for _, p := range permissions {
		if !contract.PermissionKnown(p) {
			return fmt.Errorf("%w: unknown permission %q", contract.ErrPermissionDenied, p)
		}
		set[p] = struct{}{}
	}
	return nil
}

// Granted 报告某插件是否已被授予该权限。
func (e *Engine) Granted(pluginName, permission string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	_, ok := e.grants[pluginName][permission]
	return ok
}

// CheckPermission 是插件加载期的权限闸门。
func (e *Engine) CheckPermission(pluginName, permission string) error {
	if !contract.PermissionKnown(permission) {
		return fmt.Errorf("%w: unknown permission %q", contract.ErrPermissionDenied, permission)
	}
	if !e.Granted(pluginName, permission) {
		return fmt.Errorf("%w: plugin %q lacks %q", contract.ErrPermissionDenied, pluginName, permission)
	}
	return nil
}

// Authorize 裁决一次调用。默认拒绝。
//
// 与母案权利要求 5-7 的差距（勿误读为已实现）：
//   - 只输出 allow / deny 二元结果，没有 low / medium / high 三态风险；
//   - 没有意图解析（intent parsing），入参仅 PluginName / Permission / Action / Resource / Tokens；
//   - 没有多维度质询，也没有加权评分模型（weighted scoring）。
//
// 因此：在补齐之前，任何对外材料都不得声称已具备「运行态风险分级」「质询式防护」
// 「加权评分放行」。需要这些能力的场景，走闭源风控插件（决策 3）。
func (e *Engine) Authorize(ctx context.Context, req Request) Decision {
	if req.PluginName == "" || !contract.PermissionKnown(req.Permission) {
		return deny(ReasonInvalidRequest, "plugin name or permission not valid in v1")
	}
	if !e.Granted(req.PluginName, req.Permission) {
		return deny(ReasonPluginNotGranted, fmt.Sprintf("plugin %q lacks %q", req.PluginName, req.Permission))
	}
	if req.Tokens < 0 {
		return deny(ReasonInvalidRequest, "negative token budget")
	}
	if req.ActorID != "" && e.identity != nil {
		if _, err := e.identity.Resolve(ctx, req.ActorID); err != nil {
			return deny(ReasonActorNotFound, err.Error())
		}
	}
	return Decision{Allow: true, ReasonCode: ReasonAllowed, Reason: "granted"}
}

func deny(code, reason string) Decision {
	return Decision{Allow: false, ReasonCode: code, Reason: reason}
}
