package policy_test

import (
	"context"
	"errors"
	"testing"

	identity "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/identity"
	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/policy"
)

func allowedRequest(plugin, perm string) policy.Request {
	return policy.Request{
		PluginName: plugin,
		Permission: perm,
		Action:     "metering.read",
		Resource:   "demo-model",
		Tokens:     100,
	}
}

// TestDefaultDeny 是内核的第一道防线：
// 没有显式 Permit 的插件，哪怕申请的是已冻结的合法权限，也必须被拒。
func TestDefaultDeny(t *testing.T) {
	engine := policy.NewEngine(nil)

	for _, perm := range []string{
		contract.PermIdentityRead,
		contract.PermMeteringRead,
		contract.PermAuditWrite,
	} {
		d := engine.Authorize(context.Background(), allowedRequest("never-permitted", perm))
		if d.Allow {
			t.Fatalf("未授权插件申请 %s 竟然被放行", perm)
		}
		if d.ReasonCode != policy.ReasonPluginNotGranted {
			t.Fatalf("理由码应为 %s，实际 %s", policy.ReasonPluginNotGranted, d.ReasonCode)
		}
	}
}

// TestPermitGrantsOnlyNamedPermission 验证授权是逐条生效的，不是"给了就全开"。
func TestPermitGrantsOnlyNamedPermission(t *testing.T) {
	engine := policy.NewEngine(nil)

	if err := engine.Permit("demo", contract.PermMeteringRead); err != nil {
		t.Fatalf("授权失败：%v", err)
	}

	ok := engine.Authorize(context.Background(), allowedRequest("demo", contract.PermMeteringRead))
	if !ok.Allow {
		t.Fatalf("已授权权限被拒：%s", ok.Reason)
	}
	if ok.ReasonCode != policy.ReasonAllowed {
		t.Fatalf("放行理由码应为 %s，实际 %s", policy.ReasonAllowed, ok.ReasonCode)
	}

	denied := engine.Authorize(context.Background(), allowedRequest("demo", contract.PermAuditWrite))
	if denied.Allow {
		t.Fatal("未授予的 audit.write 被放行")
	}
	if denied.ReasonCode != policy.ReasonPluginNotGranted {
		t.Fatalf("理由码应为 %s，实际 %s", policy.ReasonPluginNotGranted, denied.ReasonCode)
	}
}

// TestPermitRejectsUnfrozenPermission 验证 v1 的权限白名单是封闭集合：
// 任何未冻结的权限串（例如未来的 settlement.write）直接拒发，防止插件先行依赖。
func TestPermitRejectsUnfrozenPermission(t *testing.T) {
	engine := policy.NewEngine(nil)

	for _, bad := range []string{"settlement.write", "token.transfer", "audit.read", ""} {
		if err := engine.Permit("demo", bad); !errors.Is(err, contract.ErrPermissionDenied) {
			t.Fatalf("未冻结权限 %q 应被拒发，实际：%v", bad, err)
		}
		if engine.Granted("demo", bad) {
			t.Fatalf("未冻结权限 %q 竟然被记入授权表", bad)
		}
	}

	if err := engine.Permit("", contract.PermMeteringRead); !errors.Is(err, contract.ErrPermissionDenied) {
		t.Fatalf("空插件名应被拒，实际：%v", err)
	}
}

// TestReasonCodesAreStable 是"理由码稳定性"的守卫。
// 这些字符串会进审计日志、进客诉排查、进对账核对，改一个字就是历史数据口径断裂。
func TestReasonCodesAreStable(t *testing.T) {
	cases := map[string]string{
		policy.ReasonAllowed:          "allowed",
		policy.ReasonPluginNotGranted: "plugin_permission_not_granted",
		policy.ReasonActorNotFound:    "actor_not_found",
		policy.ReasonInvalidRequest:   "invalid_request",
	}
	for got, want := range cases {
		if got != want {
			t.Fatalf("理由码被改动：期望 %q，实际 %q（审计历史将无法对齐）", want, got)
		}
	}
}

// TestAuthorizeRejectsInvalidRequest 覆盖非法入参，全部按"拒绝"处理。
func TestAuthorizeRejectsInvalidRequest(t *testing.T) {
	engine := policy.NewEngine(nil)
	if err := engine.Permit("demo", contract.PermMeteringRead); err != nil {
		t.Fatalf("授权失败：%v", err)
	}
	ctx := context.Background()

	cases := []struct {
		name string
		req  policy.Request
	}{
		{"空插件名", policy.Request{Permission: contract.PermMeteringRead}},
		{"未冻结权限", policy.Request{PluginName: "demo", Permission: "settlement.write"}},
		{"词元为负", policy.Request{PluginName: "demo", Permission: contract.PermMeteringRead, Tokens: -1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := engine.Authorize(ctx, tc.req)
			if d.Allow {
				t.Fatal("非法请求被放行")
			}
			if d.ReasonCode != policy.ReasonInvalidRequest {
				t.Fatalf("理由码应为 %s，实际 %s", policy.ReasonInvalidRequest, d.ReasonCode)
			}
		})
	}
}

// TestAuthorizeChecksActor 验证裁决会核对主体是否存在：编造的主体会被拒。
func TestAuthorizeChecksActor(t *testing.T) {
	reg := identity.NewRegistry()
	if err := reg.Register(contract.Actor{ID: "agent-1", Kind: contract.ActorAgent}); err != nil {
		t.Fatalf("注册失败：%v", err)
	}

	engine := policy.NewEngine(reg)
	if err := engine.Permit("demo", contract.PermMeteringRead); err != nil {
		t.Fatalf("授权失败：%v", err)
	}

	known := allowedRequest("demo", contract.PermMeteringRead)
	known.ActorID = "agent-1"
	if d := engine.Authorize(context.Background(), known); !d.Allow {
		t.Fatalf("已登记主体被拒：%s", d.Reason)
	}

	unknown := allowedRequest("demo", contract.PermMeteringRead)
	unknown.ActorID = "ghost-agent"
	d := engine.Authorize(context.Background(), unknown)
	if d.Allow {
		t.Fatal("未登记主体被放行")
	}
	if d.ReasonCode != policy.ReasonActorNotFound {
		t.Fatalf("理由码应为 %s，实际 %s", policy.ReasonActorNotFound, d.ReasonCode)
	}
}

// TestCheckPermission 覆盖加载期的权限闸门。
func TestCheckPermission(t *testing.T) {
	engine := policy.NewEngine(nil)

	if err := engine.CheckPermission("demo", contract.PermMeteringRead); !errors.Is(err, contract.ErrPermissionDenied) {
		t.Fatalf("未授权即校验应失败，实际：%v", err)
	}
	if err := engine.Permit("demo", contract.PermMeteringRead); err != nil {
		t.Fatalf("授权失败：%v", err)
	}
	if err := engine.CheckPermission("demo", contract.PermMeteringRead); err != nil {
		t.Fatalf("已授权却校验失败：%v", err)
	}
	if err := engine.CheckPermission("demo", "settlement.write"); !errors.Is(err, contract.ErrPermissionDenied) {
		t.Fatalf("未冻结权限应校验失败，实际：%v", err)
	}
	if engine.Granted("other", contract.PermMeteringRead) {
		t.Fatal("授权不应跨插件生效")
	}
}
