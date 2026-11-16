// Package identity 是内核的身份模块：进程内注册表。
//
// 状态：MVP 实现，仅供内部验证。生产实现（外部 IdP / 分布式标识 / 密钥托管）
// 方案未定，不得据此对外承诺身份能力。凭证目前按 SHA-256 摘要存储，
// 仅满足"可查询、可去重"，不具备抗重放与吊销能力 —— 这两点是 v2 的前置条件。
package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

// maxOwnerDepth 限制决策归属链的追溯深度，防环与防超深链。
const maxOwnerDepth = 8

// Registry 实现 contract.IdentityPort。
type Registry struct {
	mu     sync.RWMutex
	now    func() time.Time
	actors map[contract.ActorID]contract.Actor
	creds  map[string]contract.ActorID
}

// NewRegistry 创建空注册表。
func NewRegistry() *Registry {
	return &Registry{
		now:    time.Now,
		actors: make(map[contract.ActorID]contract.Actor),
		creds:  make(map[string]contract.ActorID),
	}
}

// Register 写入或覆盖一个主体。写入口只对内核开放，不经由契约暴露。
func (r *Registry) Register(a contract.Actor) error {
	if a.ID == "" {
		return fmt.Errorf("%w: empty id", contract.ErrInvalidActor)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.actors[a.ID] = a
	return nil
}

// BindCredential 将一个凭证字节串绑定到已登记主体。
func (r *Registry) BindCredential(credential []byte, id contract.ActorID) error {
	if len(credential) == 0 {
		return fmt.Errorf("%w: empty credential", contract.ErrCredentialInvalid)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.actors[id]; !ok {
		return fmt.Errorf("%w: %s", contract.ErrActorNotFound, id)
	}
	r.creds[credKey(credential)] = id
	return nil
}

// Resolve 见 contract.IdentityPort。
func (r *Registry) Resolve(_ context.Context, id contract.ActorID) (contract.Actor, error) {
	r.mu.RLock()
	a, ok := r.actors[id]
	r.mu.RUnlock()
	if !ok {
		return contract.Actor{}, fmt.Errorf("%w: %s", contract.ErrActorNotFound, id)
	}
	if a.Expired(r.now()) {
		return contract.Actor{}, fmt.Errorf("%w: %s expired", contract.ErrActorNotFound, id)
	}
	return a, nil
}

// OwnerOf 追溯决策归属链的根。
func (r *Registry) OwnerOf(ctx context.Context, id contract.ActorID) (contract.Actor, error) {
	seen := make(map[contract.ActorID]struct{}, maxOwnerDepth)
	cur := id
	for i := 0; i < maxOwnerDepth; i++ {
		a, err := r.Resolve(ctx, cur)
		if err != nil {
			return contract.Actor{}, err
		}
		if i == 0 {
			seen[cur] = struct{}{}
		}
		if a.Owner == "" {
			return a, nil
		}
		if _, dup := seen[a.Owner]; dup {
			return contract.Actor{}, fmt.Errorf("%w: %s owner cycle", contract.ErrInvalidActor, id)
		}
		seen[a.Owner] = struct{}{}
		cur = a.Owner
	}
	return contract.Actor{}, fmt.Errorf("%w: %s owner chain too deep", contract.ErrInvalidActor, id)
}

// Verify 见 contract.IdentityPort。
func (r *Registry) Verify(ctx context.Context, credential []byte) (contract.Actor, error) {
	r.mu.RLock()
	id, ok := r.creds[credKey(credential)]
	r.mu.RUnlock()
	if !ok {
		return contract.Actor{}, contract.ErrCredentialInvalid
	}
	return r.Resolve(ctx, id)
}

func credKey(credential []byte) string {
	sum := sha256.Sum256(credential)
	return hex.EncodeToString(sum[:])
}

var _ contract.IdentityPort = (*Registry)(nil)
