package main

import (
	"testing"
)

// TestSuperAdminKeyAuthenticates 直接复现线上问题：配置里 kind 写了 "admin"。
//
// 2026-11-12 故障：
//   - api-keys.json 中 {"actor":"super-admin","kind":"admin",...}；
//   - 旧实现把 "admin" 判为 unknown kind，`return nil, err` 让**整份配置**加载失败；
//   - 于是所有 Key 全部 401（不是这把 Key 有问题，是全部 Key 都没加载）；
//   - 启动日志里有一行 WARN，但很容易被后续的启动信息淹没。
//
// 修复后：kind 只是标签，不参与授权；未知值降级为 developer 并 WARN，配置照常加载。
func TestSuperAdminKeyAuthenticates(t *testing.T) {
	const cfg = `{"keys":[
      {"key":"tk_super_admin_0123456789abcdef","actor":"super-admin","kind":"admin",
       "routes":["api.v1.audit.export","api.v1.admin.revoke","api.v1.audit.records"]}
    ]}`

	st, err := buildKeyStore(writeKeys(t, cfg), "")
	if err != nil {
		t.Fatalf("kind=admin 不应该让整份配置加载失败：%v", err)
	}

	entry, reason := st.authenticate([]byte("tk_super_admin_0123456789abcdef"))
	if entry == nil {
		t.Fatalf("super-admin Key 认证失败，reason=%q", reason)
	}
	if entry.Actor != "super-admin" {
		t.Fatalf("actor = %q, want super-admin", entry.Actor)
	}
	// admin 收敛到 enterprise（契约里没有 admin 类型）。
	if entry.Kind != "enterprise" {
		t.Fatalf("kind = %q, want enterprise", entry.Kind)
	}
	for _, route := range []string{"api.v1.audit.export", "api.v1.admin.revoke", "api.v1.audit.records"} {
		if !st.allowed(entry.Actor, route) {
			t.Fatalf("actor should be granted %q", route)
		}
	}
}

// TestUnknownKindFallsBackInsteadOfFailing 验证任意拼错的 kind 都不会拖垮整份配置。
func TestUnknownKindFallsBackInsteadOfFailing(t *testing.T) {
	const cfg = `{"keys":[
      {"key":"tk_a_0123456789abcdef","actor":"svc-a","kind":"administrator","routes":["api.v1.audit.records"]},
      {"key":"tk_b_0123456789abcdef","actor":"svc-b","kind":"superuser","routes":["api.v1.audit.records"]},
      {"key":"tk_c_0123456789abcdef","actor":"svc-c","kind":"totally-bogus","routes":["api.v1.audit.records"]}
    ]}`

	st, err := buildKeyStore(writeKeys(t, cfg), "")
	if err != nil {
		t.Fatalf("unknown kind 不应导致加载失败：%v", err)
	}

	for _, key := range []string{
		"tk_a_0123456789abcdef",
		"tk_b_0123456789abcdef",
		"tk_c_0123456789abcdef",
	} {
		if entry, reason := st.authenticate([]byte(key)); entry == nil {
			t.Fatalf("key %q 应可认证，reason=%q", key, reason)
		}
	}
}

// TestKeyWithTrailingSpaceMismatchFails 说明一个真实边界：
// 配置里带尾随空格 → 摘要不同 → 认证失败。这不修（修了等于纵容脏配置），
// 但它能解释"配置看着有、却一直 401"的另一种成因。
func TestKeyWithTrailingSpaceMismatchFails(t *testing.T) {
	const cfg = `{"keys":[
      {"key":"tk_space_0123456789abcdef ","actor":"svc-space","routes":["api.v1.audit.records"]}
    ]}`

	st, err := buildKeyStore(writeKeys(t, cfg), "")
	if err != nil {
		t.Fatalf("buildKeyStore: %v", err)
	}

	// 带空格的原始值可以认证
	if entry, reason := st.authenticate([]byte("tk_space_0123456789abcdef ")); entry == nil {
		t.Fatalf("带空格的 Key 应可认证，reason=%q", reason)
	}
	// 去掉空格后不匹配 —— 这正是"复制粘贴少了个空格"导致 401 的原理
	if entry, reason := st.authenticate([]byte("tk_space_0123456789abcdef")); entry != nil {
		t.Fatalf("去空格后不应匹配，但拿到了 %+v", entry)
	} else if reason != rejectKeyUnknown {
		t.Fatalf("reason = %q, want %q", reason, rejectKeyUnknown)
	}
}

// TestGoodKeySurvivesBadNeighbour 验证一条坏记录不会影响同文件里的其它 Key。
func TestGoodKeySurvivesBadNeighbour(t *testing.T) {
	const cfg = `{"keys":[
      {"key":"tk_good_0123456789abcdef","actor":"svc-good","kind":"developer","routes":["api.v1.audit.records"]},
      {"key":"tk_bad_0123456789abcdef","actor":"svc-bad","kind":"mystery","routes":[]}
    ]}`

	st, err := buildKeyStore(writeKeys(t, cfg), "")
	if err != nil {
		t.Fatalf("buildKeyStore: %v", err)
	}
	if entry, reason := st.authenticate([]byte("tk_good_0123456789abcdef")); entry == nil {
		t.Fatalf("good key 应可认证，reason=%q", reason)
	}
}
