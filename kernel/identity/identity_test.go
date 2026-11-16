package identity_test

import (
	"context"
	"errors"
	"testing"
	"time"

	identity "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/identity"
	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

func actor(id string, owner contract.ActorID) contract.Actor {
	return contract.Actor{
		ID:       contract.ActorID(id),
		Kind:     contract.ActorAgent,
		Owner:    owner,
		IssuedAt: time.Now().UTC(),
	}
}

// TestOwnerChainResolvesToRoot 验证归属链能一路追到责任主体，且根节点返回自身。
func TestOwnerChainResolvesToRoot(t *testing.T) {
	reg := identity.NewRegistry()
	ctx := context.Background()

	for _, a := range []contract.Actor{
		{ID: "ent-1", Kind: contract.ActorEnterprise},
		{ID: "dev-1", Kind: contract.ActorDeveloper, Owner: "ent-1"},
		{ID: "agent-1", Kind: contract.ActorAgent, Owner: "dev-1"},
	} {
		if err := reg.Register(a); err != nil {
			t.Fatalf("注册 %s 失败：%v", a.ID, err)
		}
	}

	root, err := reg.OwnerOf(ctx, "agent-1")
	if err != nil {
		t.Fatalf("追溯失败：%v", err)
	}
	if root.ID != "ent-1" {
		t.Fatalf("根节点应为 ent-1，实际 %s", root.ID)
	}

	self, err := reg.OwnerOf(ctx, "ent-1")
	if err != nil {
		t.Fatalf("根节点追溯失败：%v", err)
	}
	if self.ID != "ent-1" {
		t.Fatalf("无上级时应返回自身，实际 %s", self.ID)
	}
}

// TestOwnerCycleRejected 验证环检测：A 归 B、B 归 A 属于数据损坏，必须显式报错，
// 否则追溯会变成死循环，把调用方拖死。
func TestOwnerCycleRejected(t *testing.T) {
	reg := identity.NewRegistry()
	ctx := context.Background()

	if err := reg.Register(actor("a", "b")); err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if err := reg.Register(actor("b", "a")); err != nil {
		t.Fatalf("注册失败：%v", err)
	}

	if _, err := reg.OwnerOf(ctx, "a"); !errors.Is(err, contract.ErrInvalidActor) {
		t.Fatalf("二元环应返回 ErrInvalidActor，实际：%v", err)
	}
}

// TestSelfCycleRejected 验证自指：A 的 owner 是自己。
func TestSelfCycleRejected(t *testing.T) {
	reg := identity.NewRegistry()

	if err := reg.Register(actor("self", "self")); err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if _, err := reg.OwnerOf(context.Background(), "self"); !errors.Is(err, contract.ErrInvalidActor) {
		t.Fatalf("自指应返回 ErrInvalidActor，实际：%v", err)
	}
}

// TestOwnerChainTooDeep 验证深度限制：超过 maxOwnerDepth 的链同样拒绝，
// 防止有人用超长链把追溯成本做成拒绝服务。
func TestOwnerChainTooDeep(t *testing.T) {
	reg := identity.NewRegistry()

	// a0 → a1 → … → a8，共 9 个节点，末端无上级
	const nodes = 9
	for i := 0; i < nodes; i++ {
		var owner contract.ActorID
		if i < nodes-1 {
			owner = contract.ActorID("a" + string(rune('0'+i+1)))
		}
		if err := reg.Register(actor("a"+string(rune('0'+i)), owner)); err != nil {
			t.Fatalf("注册 a%d 失败：%v", i, err)
		}
	}

	if _, err := reg.OwnerOf(context.Background(), "a0"); !errors.Is(err, contract.ErrInvalidActor) {
		t.Fatalf("过深链应返回 ErrInvalidActor，实际：%v", err)
	}
}

// TestOwnerDanglingReference 验证「链断裂」：owner 指向一个未登记的主体。
// 这种数据在真实系统里很常见（主体被删了、迁移漏了），必须报错而不是悄悄当成根节点——
// 否则责任主体会被错记成"无上级"，等于把责任抹掉。
func TestOwnerDanglingReference(t *testing.T) {
	reg := identity.NewRegistry()

	if err := reg.Register(actor("agent-1", "ghost-enterprise")); err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if _, err := reg.OwnerOf(context.Background(), "agent-1"); !errors.Is(err, contract.ErrActorNotFound) {
		t.Fatalf("悬空归属应返回 ErrActorNotFound，实际：%v", err)
	}
}

// TestResolveUnknownActor 验证未登记主体。
func TestResolveUnknownActor(t *testing.T) {
	reg := identity.NewRegistry()
	if _, err := reg.Resolve(context.Background(), "nobody"); !errors.Is(err, contract.ErrActorNotFound) {
		t.Fatalf("未登记主体应返回 ErrActorNotFound，实际：%v", err)
	}
}

// TestResolveExpiredActor 验证过期主体按"不存在"处理 —— 过期凭证不能继续产生计量。
func TestResolveExpiredActor(t *testing.T) {
	reg := identity.NewRegistry()
	expired := actor("old-agent", "")
	expired.ExpiresAt = time.Now().UTC().Add(-time.Hour)

	if err := reg.Register(expired); err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if _, err := reg.Resolve(context.Background(), "old-agent"); !errors.Is(err, contract.ErrActorNotFound) {
		t.Fatalf("过期主体应返回 ErrActorNotFound，实际：%v", err)
	}
}

// TestVerifyCredential 覆盖三种情形：正常凭证、未登记凭证、被篡改的凭证。
//
// 说明：当前凭证实现是「字节串的 SHA-256 摘要 → 主体」的查表，不含签名与有效期校验，
// 因此这里能验证的是"未登记的字节串一律拒绝"，不等于实现了签名验证。
// 真正的伪造签名场景要等 v2 的凭证方案（密钥托管 / 吊销）落地，见 docs/architecture.md。
func TestVerifyCredential(t *testing.T) {
	reg := identity.NewRegistry()
	ctx := context.Background()

	if err := reg.Register(actor("agent-1", "")); err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	credential := []byte("credential-abc")
	if err := reg.BindCredential(credential, "agent-1"); err != nil {
		t.Fatalf("绑定凭证失败：%v", err)
	}

	got, err := reg.Verify(ctx, credential)
	if err != nil {
		t.Fatalf("合法凭证验证失败：%v", err)
	}
	if got.ID != "agent-1" {
		t.Fatalf("解析出的主体错误：%s", got.ID)
	}

	if _, err := reg.Verify(ctx, []byte("credential-xyz")); !errors.Is(err, contract.ErrCredentialInvalid) {
		t.Fatalf("未登记凭证应返回 ErrCredentialInvalid，实际：%v", err)
	}

	// 篡改：在合法凭证后追加一个字节
	tampered := append(append([]byte{}, credential...), 0x00)
	if _, err := reg.Verify(ctx, tampered); !errors.Is(err, contract.ErrCredentialInvalid) {
		t.Fatalf("篡改后的凭证应返回 ErrCredentialInvalid，实际：%v", err)
	}
}

// TestBindCredentialValidation 验证绑定前置条件。
func TestBindCredentialValidation(t *testing.T) {
	reg := identity.NewRegistry()

	if err := reg.BindCredential([]byte("cred"), "ghost"); !errors.Is(err, contract.ErrActorNotFound) {
		t.Fatalf("绑定到未登记主体应返回 ErrActorNotFound，实际：%v", err)
	}

	if err := reg.Register(actor("agent-1", "")); err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if err := reg.BindCredential(nil, "agent-1"); !errors.Is(err, contract.ErrCredentialInvalid) {
		t.Fatalf("空凭证应返回 ErrCredentialInvalid，实际：%v", err)
	}
}

// TestRegisterRejectsEmptyID 验证空标识被拒。
func TestRegisterRejectsEmptyID(t *testing.T) {
	reg := identity.NewRegistry()
	if err := reg.Register(contract.Actor{}); !errors.Is(err, contract.ErrInvalidActor) {
		t.Fatalf("空 ID 应返回 ErrInvalidActor，实际：%v", err)
	}
}
