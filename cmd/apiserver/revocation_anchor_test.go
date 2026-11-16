package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

// TestRevocationIsAnchoredToChain 验证吊销记录带有链上锚点，且校验通过。
func TestRevocationIsAnchoredToChain(t *testing.T) {
	svc, dbPath := newLifecycleService(t, lifecycleKeys)

	if _, err := svc.keys.revoke([]byte("tk_target_0123456789"), "rotate", "svc-admin"); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	store, err := auditstore.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = store.Close() }()

	revs, err := store.LoadRevocations()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(revs) != 1 {
		t.Fatalf("revocations = %d, want 1", len(revs))
	}
	if revs[0].EventHash == "" {
		t.Fatal("revocation must carry an event_hash anchor")
	}

	rep, err := store.VerifyRevocations()
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !rep.OK || rep.Total != 1 || rep.Anchored != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.Unanchored != 0 || rep.MissingAnchor != 0 || rep.Mismatched != 0 {
		t.Fatalf("unexpected problems: %+v", rep)
	}
}

// TestFakeRevocationIsDetected 验证"绕过接口直接塞一条吊销记录"会被发现（无锚点）。
func TestFakeRevocationIsDetected(t *testing.T) {
	svc, dbPath := newLifecycleService(t, lifecycleKeys)
	if _, err := svc.keys.revoke([]byte("tk_target_0123456789"), "rotate", "svc-admin"); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	// 模拟攻击者直接用 bbolt 写入一条没有链上锚点的吊销记录。
	store, err := auditstore.Open(dbPath)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	if err := store.PutRevocation(auditstore.Revocation{
		KeyHash:   "deadbeef",
		Actor:     "svc-attacker",
		Reason:    "injected",
		RevokedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("inject: %v", err)
	}
	_ = store.Close()

	ro, err := auditstore.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open readonly: %v", err)
	}
	defer func() { _ = ro.Close() }()

	rep, err := ro.VerifyRevocations()
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if rep.OK {
		t.Fatal("injected unanchored revocation must be reported")
	}
	if rep.Unanchored != 1 {
		t.Fatalf("unanchored = %d, want 1 (%+v)", rep.Unanchored, rep)
	}
}

// TestAnchorPointingToNowhereIsDetected 验证"锚点指向不存在的事件"会被发现。
func TestAnchorPointingToNowhereIsDetected(t *testing.T) {
	svc, dbPath := newLifecycleService(t, lifecycleKeys)
	if _, err := svc.keys.revoke([]byte("tk_target_0123456789"), "rotate", "svc-admin"); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	// 读出原记录，改掉 EventHash 后写回（模拟篡改）。
	ro, err := auditstore.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open readonly: %v", err)
	}
	revs, err := ro.LoadRevocations()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	_ = ro.Close()
	if len(revs) != 1 {
		t.Fatalf("revocations = %d", len(revs))
	}
	revs[0].EventHash = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

	w, err := auditstore.Open(dbPath)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	if err := w.PutRevocation(revs[0]); err != nil {
		t.Fatalf("tamper write: %v", err)
	}
	_ = w.Close()

	ro2, err := auditstore.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open readonly 2: %v", err)
	}
	defer func() { _ = ro2.Close() }()

	rep, err := ro2.VerifyRevocations()
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if rep.OK || rep.MissingAnchor != 1 {
		t.Fatalf("expected missing_anchor=1, got %+v", rep)
	}
}

// TestModifiedRevocationContentIsDetected 验证"改吊销原因但保留原锚点"会被发现。
func TestModifiedRevocationContentIsDetected(t *testing.T) {
	svc, dbPath := newLifecycleService(t, lifecycleKeys)
	if _, err := svc.keys.revoke([]byte("tk_target_0123456789"), "rotate", "svc-admin"); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	ro, err := auditstore.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open readonly: %v", err)
	}
	revs, err := ro.LoadRevocations()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	_ = ro.Close()

	revs[0].Reason = "totally different reason"

	w, err := auditstore.Open(dbPath)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	if err := w.PutRevocation(revs[0]); err != nil {
		t.Fatalf("tamper write: %v", err)
	}
	_ = w.Close()

	ro2, err := auditstore.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open readonly 2: %v", err)
	}
	defer func() { _ = ro2.Close() }()

	rep, err := ro2.VerifyRevocations()
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if rep.OK || rep.Mismatched != 1 {
		t.Fatalf("expected mismatched=1, got %+v", rep)
	}
}

// TestHealthDeepReportsRevocationIntegrity 验证 ?deep=1 会报出吊销完整性并降级状态。
func TestHealthDeepReportsRevocationIntegrity(t *testing.T) {
	svc, dbPath := newLifecycleService(t, lifecycleKeys)

	// 干净状态：deep=1 应为 ok 且 revocation_integrity.ok=true
	h := svc.handleHealth
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health?deep=1", nil)
	h(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.RevocationIntegrity == nil || !body.RevocationIntegrity.OK {
		t.Fatalf("expected ok revocation integrity, got %+v", body.RevocationIntegrity)
	}

	// 注入一条无锚点记录 → deep=1 应降级为 degraded
	w, err := auditstore.Open(dbPath)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	if err := w.PutRevocation(auditstore.Revocation{KeyHash: "cafebabe", RevokedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("inject: %v", err)
	}
	_ = w.Close()

	rec2 := httptest.NewRecorder()
	h(rec2, httptest.NewRequest(http.MethodGet, "/api/v1/health?deep=1", nil))

	var body2 healthResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &body2); err != nil {
		t.Fatalf("decode 2: %v", err)
	}
	if body2.Status != "degraded" {
		t.Fatalf("status = %q, want degraded", body2.Status)
	}
	if body2.RevocationIntegrity == nil || body2.RevocationIntegrity.OK {
		t.Fatal("degraded response must report revocation integrity as not ok")
	}
}
