package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

// writeKeys 写一份临时 API Key 配置，返回路径。
func writeKeys(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "api-keys.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write keys: %v", err)
	}
	return path
}

// newAuthService 构造一个带鉴权能力的 service（库已 seed 若干事件）。
func newAuthService(t *testing.T, seeded int, keysJSON string) *service {
	t.Helper()
	svc := newTestService(seedDB(t, seeded))
	st, err := buildKeyStore(writeKeys(t, keysJSON), "")
	if err != nil {
		t.Fatalf("buildKeyStore: %v", err)
	}
	svc.keys = st
	return svc
}

const okKeys = `{"keys":[
  {"key":"tk_reader_0123456789","actor":"svc-reader","kind":"developer","routes":["api.v1.audit.records"]},
  {"key":"tk_exporter_0123456789","actor":"svc-exporter","kind":"enterprise","routes":["api.v1.audit.export"]},
  {"key":"tk_blind_0123456789","actor":"svc-blind","kind":"agent","routes":[]}
]}`

// lifecycleKeys 覆盖凭证生命周期的四种状态：active / expired / revoked / admin。
const lifecycleKeys = `{"keys":[
  {"key":"tk_active_0123456789","actor":"svc-active","kind":"developer","routes":["api.v1.audit.records"]},
  {"key":"tk_expired_0123456789","actor":"svc-expired","kind":"developer","routes":["api.v1.audit.records"],"expire_at":"2020-01-01T00:00:00Z"},
  {"key":"tk_revoked_0123456789","actor":"svc-revoked","kind":"developer","routes":["api.v1.audit.records"],"status":"revoked"},
  {"key":"tk_admin_0123456789","actor":"svc-admin","kind":"enterprise","routes":["api.v1.admin.revoke","api.v1.audit.records"]},
  {"key":"tk_target_0123456789","actor":"svc-target","kind":"developer","routes":["api.v1.audit.records"]}
]}`

// TestAuthMissingKeyReturns401 验证：无 Authorization 头 → 401，且**不写审计**（防刷库）。
func TestAuthMissingKeyReturns401(t *testing.T) {
	svc := newAuthService(t, 2, okKeys)
	before := countEvents(t, svc.dbPath)

	called := false
	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {
		called = true
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil))

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if called {
		t.Fatal("handler must not be reached without a valid key")
	}
	if got := svc.counters.authnFailures.Load(); got != 1 {
		t.Fatalf("authn_failures = %d, want 1", got)
	}
	if after := countEvents(t, svc.dbPath); after != before {
		t.Fatalf("audit events changed %d -> %d: authn failure must NOT write to the audit chain", before, after)
	}
}

// TestAuthInvalidKeyReturns401 验证：Key 错 → 401，同样不写审计。
func TestAuthInvalidKeyReturns401(t *testing.T) {
	svc := newAuthService(t, 1, okKeys)
	before := countEvents(t, svc.dbPath)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	req.Header.Set("Authorization", "Bearer tk_not_registered")
	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if after := countEvents(t, svc.dbPath); after != before {
		t.Fatalf("invalid key must not write audit events (%d -> %d)", before, after)
	}
}

// TestAuthWrongSchemeReturns401 验证：非 Bearer 方案不被接受。
func TestAuthWrongSchemeReturns401(t *testing.T) {
	svc := newAuthService(t, 1, okKeys)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	req.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestAuthValidKeyPassesAndInjectsPrincipal 验证：认证通过 → 放行，且 principal 已注入 context。
func TestAuthValidKeyPassesAndInjectsPrincipal(t *testing.T) {
	svc := newAuthService(t, 1, okKeys)

	var got principal
	var ok bool
	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {
		got, ok = principalFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	req.Header.Set("Authorization", "Bearer tk_reader_0123456789")
	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !ok || got.Actor != "svc-reader" {
		t.Fatalf("principal not injected correctly: %+v (ok=%v)", got, ok)
	}
	if strings.Contains(got.KeyID, "0123456789") {
		t.Fatalf("KeyID must be masked, got %q", got.KeyID)
	}
}

// TestAuthDeniedRouteReturns403AndWritesSummaryAudit 是本次改动的核心断言：
// 认证通过但路由未授权 → 403，且**写一条摘要审计事件**（调用方 + 路由 + 理由，无请求体）。
func TestAuthDeniedRouteReturns403AndWritesSummaryAudit(t *testing.T) {
	svc := newAuthService(t, 2, okKeys)
	before := countEvents(t, svc.dbPath)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records?secret=should-not-be-logged", nil)
	req.Header.Set("Authorization", "Bearer tk_blind_0123456789") // 该 Key 的 routes 为空
	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if got := svc.counters.authzDenials.Load(); got != 1 {
		t.Fatalf("authz_denials = %d, want 1", got)
	}

	after := countEvents(t, svc.dbPath)
	if after != before+1 {
		t.Fatalf("expected exactly 1 summary audit event, events %d -> %d", before, after)
	}

	last := lastEvent(t, svc.dbPath)
	if last.Action != "http.authz.deny" || last.Outcome != "deny" {
		t.Fatalf("unexpected audit event: action=%q outcome=%q", last.Action, last.Outcome)
	}
	if string(last.ActorID) != "svc-blind" {
		t.Fatalf("audit actor = %q, want svc-blind", last.ActorID)
	}
	// 摘要原则：请求体/查询串不得进入审计事件。
	for _, v := range last.Detail {
		if strings.Contains(v, "should-not-be-logged") {
			t.Fatalf("request payload leaked into audit detail: %v", last.Detail)
		}
	}
	if strings.Contains(last.Subject, "secret=") {
		t.Fatalf("query string leaked into audit subject: %q", last.Subject)
	}
}

// TestRecordsEndpointReturnsTail 验证受保护接口能返回审计记录（默认取最近 N 条）。
func TestRecordsEndpointReturnsTail(t *testing.T) {
	svc := newAuthService(t, 5, okKeys)

	h := svc.requireAuth(routeAuditRecords, svc.handleAuditRecords)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records?limit=2", nil)
	req.Header.Set("Authorization", "Bearer tk_reader_0123456789")
	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var body recordsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if body.Total != 5 || body.Returned != 2 {
		t.Fatalf("total=%d returned=%d, want 5/2", body.Total, body.Returned)
	}
	if body.Actor != "svc-reader" {
		t.Fatalf("actor = %q, want svc-reader", body.Actor)
	}
	if body.Records[len(body.Records)-1].Index != 5 {
		t.Fatalf("tail should end at index 5, got %d", body.Records[len(body.Records)-1].Index)
	}
}

// TestRecordsEndpointRejectsBadLimit 验证 limit 参数校验。
func TestRecordsEndpointRejectsBadLimit(t *testing.T) {
	svc := newAuthService(t, 1, okKeys)

	h := svc.requireAuth(routeAuditRecords, svc.handleAuditRecords)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records?limit=abc", nil)
	req.Header.Set("Authorization", "Bearer tk_reader_0123456789")
	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

// TestBuildAuthRejectsBadConfig 验证"结构性错误"必须拒绝加载。
//
// 注意这里**故意不含 unknown kind**：2026-11-12 起，未知 kind 只降级为 developer 并打 WARN，
// 不再让整份配置加载失败（事故背景：配置里写 kind:"admin" 导致所有 Key 全部 401）。
// 未知 kind 的行为由 keys_kind_test.go 的 TestUnknownKindFallsBackInsteadOfFailing 覆盖。
//
// 保留在此的四种错误都是**无法安全降级**的：
//   - 空 key / 空 actor：降级就等于凭空造一把能通过认证的 Key；
//   - 未知 status：拼错 "active" 时若降级为 active，等于让一把本该失效的 Key 复活；
//   - expire_at 解析失败：降级为"不过期"会让一把本该过期的 Key 永久有效。
//
// 判据：**能降级的（标签类）就降级，不能降级的（凭据语义类）必须报错。**
func TestBuildAuthRejectsBadConfig(t *testing.T) {
	cases := map[string]string{
		"empty key":     `{"keys":[{"key":"","actor":"a"}]}`,
		"empty actor":   `{"keys":[{"key":"k","actor":""}]}`,
		"bad status":    `{"keys":[{"key":"k","actor":"a","status":"pending"}]}`,
		"bad expire_at": `{"keys":[{"key":"k","actor":"a","expire_at":"next week"}]}`,
		"bad json":      `{"keys":`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := buildKeyStore(writeKeys(t, body), ""); err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

// ---------- helpers ----------

func countEvents(t *testing.T, path string) int {
	t.Helper()
	store, err := auditstore.OpenReadOnly(path)
	if err != nil {
		t.Fatalf("open readonly: %v", err)
	}
	defer func() { _ = store.Close() }()
	return store.Height()
}

func lastEvent(t *testing.T, path string) lastEventView {
	t.Helper()
	store, err := auditstore.OpenReadOnly(path)
	if err != nil {
		t.Fatalf("open readonly: %v", err)
	}
	defer func() { _ = store.Close() }()

	entries, err := store.Entries()
	if err != nil || len(entries) == 0 {
		t.Fatalf("entries: %v (len=%d)", err, len(entries))
	}
	e := entries[len(entries)-1].Event
	return lastEventView{
		Stage:      string(e.Stage),
		Action:     e.Action,
		ActorID:    e.ActorID,
		Subject:    e.Subject,
		Outcome:    e.Outcome,
		ReasonCode: e.ReasonCode,
		Detail:     e.Detail,
	}
}

type lastEventView struct {
	Stage      string
	Action     string
	ActorID    contract.ActorID
	Subject    string
	Outcome    string
	ReasonCode string
	Detail     map[string]string
}
