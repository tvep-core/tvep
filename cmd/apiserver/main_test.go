package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

// seedDB 写 n 条审计事件后关闭写句柄，返回库路径。
// 必须关闭：bbolt 写模式是独占锁，否则被测服务无法只读打开。
func seedDB(t *testing.T, n int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "audit.db")

	store, err := auditstore.Open(path)
	if err != nil {
		t.Fatalf("open writer failed: %v", err)
	}
	for i := 0; i < n; i++ {
		if err := store.Append(context.Background(), contract.AuditEvent{
			Stage:   contract.StagePlugin,
			Action:  "test.seed",
			Outcome: "ok",
		}); err != nil {
			t.Fatalf("append #%d failed: %v", i+1, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close writer failed: %v", err)
	}
	return path
}

func newTestService(path string) *service {
	return &service{dbPath: path, version: "v0.2.0-alpha", started: time.Now().UTC()}
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) healthResponse {
	t.Helper()
	var body healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not valid JSON: %v (body=%q)", err, rec.Body.String())
	}
	return body
}

// TestHealthOK 验证正常路径：状态、版本、事件数三者都要对。
func TestHealthOK(t *testing.T) {
	svc := newTestService(seedDB(t, 3))

	rec := httptest.NewRecorder()
	svc.handleHealth(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}

	body := decodeBody(t, rec)
	if body.Status != "ok" {
		t.Fatalf("status field = %q, want ok", body.Status)
	}
	if body.Version != "v0.2.0-alpha" {
		t.Fatalf("version = %q, want v0.2.0-alpha", body.Version)
	}
	if body.Audit.Events != 3 {
		t.Fatalf("audit.events = %d, want 3", body.Audit.Events)
	}
	if body.Audit.ChainVerified != nil {
		t.Fatal("chain_verified should be omitted unless deep=1 (it is O(n))")
	}
}

// TestHealthDeepVerifiesChain 验证 ?deep=1 会真的重算哈希链。
func TestHealthDeepVerifiesChain(t *testing.T) {
	svc := newTestService(seedDB(t, 5))

	rec := httptest.NewRecorder()
	svc.handleHealth(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health?deep=1", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := decodeBody(t, rec)
	if body.Audit.ChainVerified == nil || !*body.Audit.ChainVerified {
		t.Fatalf("chain_verified = %v, want true", body.Audit.ChainVerified)
	}
	if body.Audit.Events != 5 {
		t.Fatalf("audit.events = %d, want 5", body.Audit.Events)
	}
}

// TestHealthUnavailableWhenDBMissing 验证依赖不可用时返回 503 而不是 200。
// 这条很重要：健康检查如果对"库打不开"返回 200，监控就形同虚设。
func TestHealthUnavailableWhenDBMissing(t *testing.T) {
	svc := newTestService(filepath.Join(t.TempDir(), "no-such.db"))

	rec := httptest.NewRecorder()
	svc.handleHealth(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	body := decodeBody(t, rec)
	if body.Status != "unavailable" {
		t.Fatalf("status field = %q, want unavailable", body.Status)
	}
	if body.Audit.ChainError == "" {
		t.Fatal("chain_error should explain why the db is unavailable")
	}
}

// TestHealthRejectsNonGET 验证只接受 GET，并带上 Allow 头。
func TestHealthRejectsNonGET(t *testing.T) {
	svc := newTestService(seedDB(t, 1))

	rec := httptest.NewRecorder()
	svc.handleHealth(rec, httptest.NewRequest(http.MethodPost, "/api/v1/health", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
		t.Fatalf("Allow header = %q, want GET", allow)
	}
}

// TestIndexListsEndpoints 验证根路径自述可用（浏览器直接打开时看到 JSON 而不是 404）。
func TestIndexListsEndpoints(t *testing.T) {
	svc := newTestService(seedDB(t, 0))

	rec := httptest.NewRecorder()
	svc.handleIndex(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body struct {
		Service   string   `json:"service"`
		Endpoints []string `json:"endpoints"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if body.Service != "tvep-apiserver" || len(body.Endpoints) == 0 {
		t.Fatalf("unexpected index body: %+v", body)
	}
}

// TestUnknownPathReturns404 验证未定义路径返回 JSON 404（而不是 Go 默认的纯文本）。
func TestUnknownPathReturns404(t *testing.T) {
	svc := newTestService(seedDB(t, 0))

	rec := httptest.NewRecorder()
	svc.handleIndex(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("404 body should be JSON: %v", err)
	}
}
