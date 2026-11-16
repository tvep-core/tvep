package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

// seedCustom 写入指定的审计事件，返回库路径（写完立即关闭写句柄）。
func seedCustom(t *testing.T, events []contract.AuditEvent) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "audit.db")

	store, err := auditstore.Open(path)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	for i := range events {
		if err := store.Append(context.Background(), events[i]); err != nil {
			t.Fatalf("append #%d: %v", i+1, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	return path
}

func newExportService(t *testing.T, dbPath string) *service {
	t.Helper()
	svc := &service{dbPath: dbPath, version: "v0.2.0-alpha", started: time.Now().UTC()}
	st, err := buildKeyStore(writeKeys(t, okKeys), "")
	if err != nil {
		t.Fatalf("buildKeyStore: %v", err)
	}
	svc.keys = st
	svc.ipGuard = newIPGuard(10, time.Minute)
	svc.ipGuard.start(dbPath)
	t.Cleanup(svc.ipGuard.close)
	return svc
}

// TestAuditExportRequiresAuth 验证导出同样受鉴权保护（无 Key → 401）。
func TestAuditExportRequiresAuth(t *testing.T) {
	svc := newExportService(t, seedCustom(t, nil))

	h := svc.requireAuth(routeAuditExport, svc.handleAuditExport)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v1/audit/export.csv", nil))

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestAuditExportIsSeparatePermission 验证"能看记录"不等于"能导出"。
// 这是政企场景的分权要求：审计员可看，导出需另外授权。
func TestAuditExportIsSeparatePermission(t *testing.T) {
	svc := newExportService(t, seedCustom(t, nil))

	h := svc.requireAuth(routeAuditExport, svc.handleAuditExport)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/export.csv", nil)
	req.Header.Set("Authorization", "Bearer tk_reader_0123456789") // 只有 records 权限

	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("reader must NOT be able to export: status = %d, want 403", rec.Code)
	}
}

// TestAuditExportCSV 是主测试：BOM、表头、CRLF、含逗号/引号字段、注入前缀。
func TestAuditExportCSV(t *testing.T) {
	dbPath := seedCustom(t, []contract.AuditEvent{
		{Stage: contract.StageIdentity, Action: "http.authn.block", Subject: `203.0.113.x`, Outcome: "deny", ReasonCode: "ip_authn_failures_exceeded"},
		{Stage: contract.StagePolicy, Action: "http.authz.deny", Subject: `a,b"c`, Outcome: "deny", ReasonCode: "route_not_granted"},
		{Stage: contract.StageIdentity, Action: `=cmd|' /c calc'!A0`, Outcome: "deny", ReasonCode: "csv_injection_probe"},
	})
	svc := newExportService(t, dbPath)

	h := svc.requireAuth(routeAuditExport, svc.handleAuditExport)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/export.csv", nil)
	req.Header.Set("Authorization", "Bearer tk_exporter_0123456789")

	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, `attachment; filename="tvep-audit-`) {
		t.Fatalf("content-disposition = %q", cd)
	}
	if integ := rec.Header().Get("X-TVEP-Integrity"); integ != "ok" {
		t.Fatalf("X-TVEP-Integrity = %q, want ok", integ)
	}
	if rows := rec.Header().Get("X-TVEP-Export-Rows"); rows != "3" {
		t.Fatalf("X-TVEP-Export-Rows = %q, want 3", rows)
	}
	if actor := rec.Header().Get("X-TVEP-Export-Actor"); actor != "svc-exporter" {
		t.Fatalf("X-TVEP-Export-Actor = %q", actor)
	}

	body := rec.Body.String()

	// ① BOM：没有它 Excel 打开是乱码。
	if !strings.HasPrefix(body, "\uFEFF") {
		t.Fatal("CSV must start with a UTF-8 BOM for Excel")
	}
	// ② 中文表头 + CRLF。
	if !strings.Contains(body, "序号,事件时间(UTC),事件时间(本地)") {
		t.Fatalf("header row missing or wrong:\n%s", firstLine(body))
	}
	if !strings.Contains(body, "\r\n") {
		t.Fatal("CSV must use CRLF line endings")
	}
	// ③ 含逗号与引号的字段必须被正确引用、双写引号。
	if !strings.Contains(body, `"a,b""c"`) {
		t.Fatalf("comma/quote field not escaped properly:\n%s", body)
	}
	// ④ CSV 注入：以 = 开头的动作必须被前置单引号，否则 Excel 会当公式执行。
	if !strings.Contains(body, `'=cmd`) {
		t.Fatalf("formula-injection payload not neutralised:\n%s", body)
	}
	if strings.Contains(body, "\n=cmd") {
		t.Fatal("payload still starts a cell with '=' — Excel would execute it")
	}
}

// TestAuditExportLeavesAuditTrail 验证"导出即留痕"：导出动作本身写一条审计事件。
func TestAuditExportLeavesAuditTrail(t *testing.T) {
	svc := newExportService(t, seedCustom(t, []contract.AuditEvent{
		{Stage: contract.StageIdentity, Action: "http.authn.block", Outcome: "deny"},
		{Stage: contract.StagePolicy, Action: "http.authz.deny", Outcome: "deny"},
	}))

	h := svc.requireAuth(routeAuditExport, svc.handleAuditExport)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/export.csv", nil)
	req.Header.Set("Authorization", "Bearer tk_exporter_0123456789")
	h(httptest.NewRecorder(), req)

	ev := waitForEvent(t, svc.dbPath, "http.audit.export", 3*time.Second)
	if ev.Detail["rows"] != "2" {
		t.Fatalf("export audit rows = %q, want 2", ev.Detail["rows"])
	}
	if ev.Detail["integrity"] != "ok" {
		t.Fatalf("export audit integrity = %q, want ok", ev.Detail["integrity"])
	}
	if ev.ActorID != "svc-exporter" {
		t.Fatalf("export audit actor = %q", ev.ActorID)
	}
}

// TestAuditExportLimitAndFilter 验证 limit 与 action 过滤。
func TestAuditExportLimitAndFilter(t *testing.T) {
	svc := newExportService(t, seedCustom(t, []contract.AuditEvent{
		{Stage: contract.StageIdentity, Action: "http.authn.block", Outcome: "deny"},
		{Stage: contract.StagePolicy, Action: "http.authz.deny", Outcome: "deny"},
		{Stage: contract.StagePolicy, Action: "http.authz.deny", Outcome: "deny"},
	}))

	h := svc.requireAuth(routeAuditExport, svc.handleAuditExport)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/export.csv?action=http.authz.deny&limit=1", nil)
	req.Header.Set("Authorization", "Bearer tk_exporter_0123456789")

	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rows := rec.Header().Get("X-TVEP-Export-Rows"); rows != "1" {
		t.Fatalf("filtered rows = %q, want 1", rows)
	}
}

// TestCSVEscape 单测转义规则（注入优先级 > 引号转义）。
func TestCSVEscape(t *testing.T) {
	cases := map[string]string{
		"plain":      "plain",
		"a,b":        `"a,b"`,
		`a"b`:        `"a""b"`,
		"=1+1":       "'=1+1",
		"+86":        "'+86",
		"-1":         "'-1",
		"@user":      "'@user",
		"=a,b":       `"'=a,b"`,
		"line\nfeed": `"line` + "\n" + `feed"`,
	}
	for in, want := range cases {
		if got := csvEscape(in); got != want {
			t.Fatalf("csvEscape(%q) = %q, want %q", in, got, want)
		}
	}
}

func firstLine(s string) string {
	if i := strings.Index(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}
