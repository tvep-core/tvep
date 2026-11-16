package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

// newLifecycleService 构造带审计库（吊销记录存于库内 revoked_keys 桶）的 service。
func newLifecycleService(t *testing.T, keysJSON string) (*service, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "audit.db")

	seed, err := auditstore.Open(dbPath)
	if err != nil {
		t.Fatalf("seed open: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatalf("seed close: %v", err)
	}

	svc := &service{dbPath: dbPath, version: "v0.2.0-alpha", started: time.Now().UTC()}

	st, err := buildKeyStore(writeKeys(t, keysJSON), dbPath)
	if err != nil {
		t.Fatalf("buildKeyStore: %v", err)
	}
	svc.keys = st
	svc.ipGuard = newIPGuard(100, time.Minute) // 阈值放宽：避免测试里被封禁干扰断言
	svc.ipGuard.start(dbPath)
	t.Cleanup(svc.ipGuard.close)
	return svc, dbPath
}

// storedRevocations 读取审计库中的吊销记录（用于断言"确实写进了 bbolt"）。
func storedRevocations(t *testing.T, dbPath string) []auditstore.Revocation {
	t.Helper()
	store, err := auditstore.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open readonly: %v", err)
	}
	defer func() { _ = store.Close() }()

	revs, err := store.LoadRevocations()
	if err != nil {
		t.Fatalf("load revocations: %v", err)
	}
	return revs
}

// TestKeyStoreStates 覆盖四种凭证状态：active / expired / revoked / unknown。
func TestKeyStoreStates(t *testing.T) {
	st, err := buildKeyStore(writeKeys(t, lifecycleKeys), "")
	if err != nil {
		t.Fatalf("buildKeyStore: %v", err)
	}

	cases := []struct {
		name   string
		key    string
		reason string
	}{
		{"active", "tk_active_0123456789", ""},
		{"expired", "tk_expired_0123456789", rejectKeyExpired},
		{"revoked", "tk_revoked_0123456789", rejectKeyRevoked},
		{"unknown", "tk_does_not_exist", rejectKeyUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			entry, reason := st.authenticate([]byte(c.key))
			if c.reason == "" {
				if entry == nil {
					t.Fatalf("expected entry, got reject reason %q", reason)
				}
				return
			}
			if entry != nil {
				t.Fatalf("expected rejection %q, got entry %+v", c.reason, entry)
			}
			if reason != c.reason {
				t.Fatalf("reason = %q, want %q", reason, c.reason)
			}
		})
	}
}

// TestExpiredKeyReturns401AndAudits 验证过期 Key → 401 + 异步审计事件。
func TestExpiredKeyReturns401AndAudits(t *testing.T) {
	svc, _ := newLifecycleService(t, lifecycleKeys)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler must not be reached with an expired key")
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	req.Header.Set("Authorization", "Bearer tk_expired_0123456789")

	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "expired") {
		t.Fatalf("body should mention expired: %s", rec.Body.String())
	}

	ev := waitForEvent(t, svc.dbPath, "http.authn.reject", 3*time.Second)
	if ev.ReasonCode != rejectKeyExpired {
		t.Fatalf("audit reason = %q, want %q", ev.ReasonCode, rejectKeyExpired)
	}
	if !strings.HasPrefix(ev.Subject, "tk_e") {
		t.Fatalf("audit subject should be masked key id, got %q", ev.Subject)
	}
}

// TestRevokeMakesKeyImmediatelyInvalid 是本轮核心：吊销后**立刻**失效。
func TestRevokeMakesKeyImmediatelyInvalid(t *testing.T) {
	svc, dbPath := newLifecycleService(t, lifecycleKeys)

	records := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	admin := svc.requireAuth(routeAdminRevoke, svc.handleAdminRevokeKey)

	// ① 吊销前可用
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	req.Header.Set("Authorization", "Bearer tk_target_0123456789")
	before := httptest.NewRecorder()
	records(before, req)
	if before.Code != http.StatusOK {
		t.Fatalf("target key should work before revoke, got %d", before.Code)
	}

	// ② 管理员吊销它
	body := bytes.NewBufferString(`{"key":"tk_target_0123456789","reason":"leaked in chat"}`)
	adminReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/revoke-key", body)
	adminReq.Header.Set("Authorization", "Bearer tk_admin_0123456789")
	adminRec := httptest.NewRecorder()
	admin(adminRec, adminReq)
	if adminRec.Code != http.StatusOK {
		t.Fatalf("revoke status = %d, want 200 (body=%s)", adminRec.Code, adminRec.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(adminRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("revoke response is not JSON: %v", err)
	}
	if resp["status"] != "ok" {
		t.Fatalf("revoke response status = %v", resp["status"])
	}
	if strings.Contains(adminRec.Body.String(), "tk_target_0123456789") {
		t.Fatal("revoke response must NOT echo the plaintext key")
	}

	// ③ 立刻失效
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	req2.Header.Set("Authorization", "Bearer tk_target_0123456789")
	after2 := httptest.NewRecorder()
	records(after2, req2)
	if after2.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key must fail immediately: status = %d, want 401", after2.Code)
	}

	// ④ 吊销记录确实写进了 bbolt 的 revoked_keys 桶（不是 JSON 文件）
	if revs := storedRevocations(t, dbPath); len(revs) != 1 {
		t.Fatalf("revocations in bbolt = %d, want 1", len(revs))
	} else if revs[0].Reason != "leaked in chat" {
		t.Fatalf("revocation reason = %q", revs[0].Reason)
	} else if revs[0].RevokedBy != "svc-admin" {
		t.Fatalf("revoked_by = %q, want svc-admin", revs[0].RevokedBy)
	}
}

// TestRevocationSurvivesRestart 验证重启后吊销依然有效——否则吊销等于没做。
func TestRevocationSurvivesRestart(t *testing.T) {
	svc, dbPath := newLifecycleService(t, lifecycleKeys)

	admin := svc.requireAuth(routeAdminRevoke, svc.handleAdminRevokeKey)
	body := bytes.NewBufferString(`{"key":"tk_target_0123456789","reason":"rotation"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/revoke-key", body)
	req.Header.Set("Authorization", "Bearer tk_admin_0123456789")
	rec := httptest.NewRecorder()
	admin(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke failed: %d", rec.Code)
	}

	// 模拟重启：用同一份配置 + 同一个审计库重新构建。
	st2, err := buildKeyStore(writeKeys(t, lifecycleKeys), dbPath)
	if err != nil {
		t.Fatalf("rebuild store: %v", err)
	}
	if entry, reason := st2.authenticate([]byte("tk_target_0123456789")); entry != nil || reason != rejectKeyRevoked {
		t.Fatalf("after restart: entry=%v reason=%q, want nil/%q", entry, reason, rejectKeyRevoked)
	}
}

// TestRevocationSurvivesLegacyJSONDeletion 是本次重构的核心断言：
// 吊销状态必须只依赖 bbolt —— 删掉旧的 revoked-keys.json（甚至它根本不存在）都不影响。
func TestRevocationSurvivesLegacyJSONDeletion(t *testing.T) {
	svc, dbPath := newLifecycleService(t, lifecycleKeys)

	// ① 吊销 tk_target
	if _, err := svc.keys.revoke([]byte("tk_target_0123456789"), "rotate", "svc-admin"); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	// ② 旧 JSON 文件根本不会被创建
	legacy := filepath.Join(filepath.Dir(dbPath), "revoked-keys.json")
	if _, err := os.Stat(legacy); err == nil {
		t.Fatalf("legacy JSON file should not exist anymore: %s", legacy)
	}

	// ③ 就算有人手工放一个空的旧文件在那儿，也不能影响吊销状态
	if err := os.WriteFile(legacy, []byte(`{"revoked":[]}`), 0o600); err != nil {
		t.Fatalf("write legacy file: %v", err)
	}

	st2, err := buildKeyStore(writeKeys(t, lifecycleKeys), dbPath)
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if entry, reason := st2.authenticate([]byte("tk_target_0123456789")); entry != nil || reason != rejectKeyRevoked {
		t.Fatalf("revocation lost after legacy json touched: entry=%v reason=%q", entry, reason)
	}
}

// TestRevokeIsIdempotent 验证重复吊销不改变首次吊销时间。
func TestRevokeIsIdempotent(t *testing.T) {
	svc, _ := newLifecycleService(t, lifecycleKeys)

	target := []byte("tk_target_0123456789")
	first, err := svc.keys.revoke(target, "first", "svc-admin")
	if err != nil {
		t.Fatalf("first revoke: %v", err)
	}
	second, err := svc.keys.revoke(target, "second", "svc-admin")
	if err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	if !first.RevokedAt.Equal(second.RevokedAt) {
		t.Fatalf("revoked_at changed: %v -> %v", first.RevokedAt, second.RevokedAt)
	}
}

// TestAdminRevokeRequiresPermission 验证吊销接口是独立高权限。
func TestAdminRevokeRequiresPermission(t *testing.T) {
	svc, _ := newLifecycleService(t, lifecycleKeys)

	h := svc.requireAuth(routeAdminRevoke, svc.handleAdminRevokeKey)
	body := bytes.NewBufferString(`{"key":"tk_target_0123456789"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/revoke-key", body)
	req.Header.Set("Authorization", "Bearer tk_active_0123456789") // 只有 records 权限

	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (revoke must be a separate privilege)", rec.Code)
	}
}

// TestAdminRevokeRejectsGET 验证只能用 POST（GET 不得更改状态）。
func TestAdminRevokeRejectsGET(t *testing.T) {
	svc, _ := newLifecycleService(t, lifecycleKeys)

	h := svc.requireAuth(routeAdminRevoke, svc.handleAdminRevokeKey)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/revoke-key?key=tk_target_0123456789", nil)
	req.Header.Set("Authorization", "Bearer tk_admin_0123456789")

	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow = %q, want POST", allow)
	}
}

// TestAdminRevokeUnknownKey404 验证吊销不存在的 Key 返回 404。
func TestAdminRevokeUnknownKey404(t *testing.T) {
	svc, _ := newLifecycleService(t, lifecycleKeys)

	h := svc.requireAuth(routeAdminRevoke, svc.handleAdminRevokeKey)
	body := bytes.NewBufferString(`{"key":"tk_not_a_real_key"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/revoke-key", body)
	req.Header.Set("Authorization", "Bearer tk_admin_0123456789")

	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// TestRevokedKeyAuditIsDeduped 验证"被吊销的 Key 狂刷"不会刷爆审计库：
// 同一把 Key 一分钟内只记一条拒绝事件。
func TestRevokedKeyAuditIsDeduped(t *testing.T) {
	svc, _ := newLifecycleService(t, lifecycleKeys)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {})

	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
		req.Header.Set("Authorization", "Bearer tk_revoked_0123456789")
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("request #%d: status = %d, want 401", i+1, rec.Code)
		}
	}

	waitForEvent(t, svc.dbPath, "http.authn.reject", 3*time.Second)
	// 给异步 worker 一点时间把该写的都写完，再数条数。
	time.Sleep(150 * time.Millisecond)

	if n := countEventsByAction(t, svc.dbPath, "http.authn.reject"); n != 1 {
		t.Fatalf("reject audit events = %d, want exactly 1 (deduped per key per minute)", n)
	}
}

func countEventsByAction(t *testing.T, dbPath, action string) int {
	t.Helper()
	store, err := auditstore.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open readonly: %v", err)
	}
	defer func() { _ = store.Close() }()

	entries, err := store.Entries()
	if err != nil {
		t.Fatalf("entries: %v", err)
	}
	n := 0
	for _, e := range entries {
		if e.Event.Action == action {
			n++
		}
	}
	return n
}
