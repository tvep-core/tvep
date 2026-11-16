package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// TestRateLimiterStrictWindow 是本次修正的核心断言：
// 同一 actor 在 60 秒窗口内**第 61 次必然被拒**，与请求快慢无关（不依赖令牌补充）。
func TestRateLimiterStrictWindow(t *testing.T) {
	base := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	l := newRateLimiter(60)
	l.now = func() time.Time { return base }

	for i := 1; i <= 60; i++ {
		if ok, _ := l.allow("svc-reader"); !ok {
			t.Fatalf("request #%d should be admitted (limit=60)", i)
		}
	}

	ok, retry := l.allow("svc-reader")
	if ok {
		t.Fatal("61st request within the same 60s window must be denied")
	}
	if retry < 1 || retry > 60 {
		t.Fatalf("retry_after = %d, want 1..60", retry)
	}
}

// TestRateLimiterWindowSlides 验证窗口滑动后恢复放行。
func TestRateLimiterWindowSlides(t *testing.T) {
	base := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	current := base
	l := newRateLimiter(2)
	l.now = func() time.Time { return current }

	if ok, _ := l.allow("a"); !ok {
		t.Fatal("#1 should pass")
	}
	if ok, _ := l.allow("a"); !ok {
		t.Fatal("#2 should pass")
	}
	if ok, _ := l.allow("a"); ok {
		t.Fatal("#3 should be denied (limit=2)")
	}

	// 只过了 59 秒：仍在窗口内，继续拒。
	current = base.Add(59 * time.Second)
	if ok, _ := l.allow("a"); ok {
		t.Fatal("still inside the 60s window, must stay denied")
	}

	// 过了 61 秒：最早那次滑出窗口，恢复。
	current = base.Add(61 * time.Second)
	if ok, _ := l.allow("a"); !ok {
		t.Fatal("after the window slides, request should pass again")
	}
}

// TestRateLimiterIsolatedPerActor 验证按调用方隔离。
func TestRateLimiterIsolatedPerActor(t *testing.T) {
	base := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	current := base
	l := newRateLimiter(1)
	l.now = func() time.Time { return current }

	if ok, _ := l.allow("svc-reader"); !ok {
		t.Fatal("svc-reader #1 should pass")
	}
	if ok, _ := l.allow("svc-reader"); ok {
		t.Fatal("svc-reader #2 should be denied")
	}
	if ok, _ := l.allow("svc-other"); !ok {
		t.Fatal("svc-other must not be affected by svc-reader's window")
	}
}

// TestRateLimiterMemoryBounded 验证记录不会无限增长（每次满了就滑出，最多 perMin 条）。
func TestRateLimiterMemoryBounded(t *testing.T) {
	base := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	current := base
	l := newRateLimiter(3)
	l.now = func() time.Time { return current }

	for i := 0; i < 50; i++ {
		current = base.Add(time.Duration(i) * 2 * time.Second) // 每 2 秒一次，窗口一直有空间
		l.allow("a")
	}

	l.mu.Lock()
	n := len(l.hits["a"])
	l.mu.Unlock()
	if n > 3 {
		t.Fatalf("hits slice grew to %d, want <= perMin(3)", n)
	}
}

// TestRequireAuthReturns429 验证 429 响应、Retry-After、计数，且**不写审计**。
func TestRequireAuthReturns429(t *testing.T) {
	svc := newAuthService(t, 2, okKeys)
	svc.limiter = newRateLimiter(1) // 窗口内只允许 1 次
	before := countEvents(t, svc.dbPath)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	req.Header.Set("Authorization", "Bearer tk_reader_0123456789")

	first := httptest.NewRecorder()
	h(first, req)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", first.Code)
	}

	second := httptest.NewRecorder()
	h(second, req.Clone(req.Context()))
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429", second.Code)
	}

	ra := second.Header().Get("Retry-After")
	if ra == "" {
		t.Fatal("429 must carry Retry-After header")
	}
	if n, err := strconv.Atoi(ra); err != nil || n < 1 {
		t.Fatalf("Retry-After = %q, want positive integer", ra)
	}

	var body map[string]any
	if err := json.Unmarshal(second.Body.Bytes(), &body); err != nil {
		t.Fatalf("429 body must be JSON: %v", err)
	}
	if body["status"] != "too_many_requests" {
		t.Fatalf("status field = %v", body["status"])
	}

	if svc.counters.rateLimited.Load() != 1 {
		t.Fatalf("rate_limited = %d, want 1", svc.counters.rateLimited.Load())
	}
	if svc.counters.authzDenials.Load() != 0 {
		t.Fatal("429 must not be counted as an authorization denial")
	}
	if after := countEvents(t, svc.dbPath); after != before {
		t.Fatalf("audit events changed %d -> %d: 429 must not write the audit chain", before, after)
	}
}

// TestRateLimitPrecedesAuthZ 验证顺序：超限调用方先拿 429，
// 避免用合法 Key 无限撞 403、每次都写一条审计。
func TestRateLimitPrecedesAuthZ(t *testing.T) {
	svc := newAuthService(t, 1, okKeys)
	svc.limiter = newRateLimiter(1)
	before := countEvents(t, svc.dbPath)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	req.Header.Set("Authorization", "Bearer tk_blind_0123456789") // 无该路由权限

	first := httptest.NewRecorder()
	h(first, req)
	if first.Code != http.StatusForbidden {
		t.Fatalf("first status = %d, want 403", first.Code)
	}

	second := httptest.NewRecorder()
	h(second, req.Clone(req.Context()))
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429 (limit must precede authz)", second.Code)
	}

	if after := countEvents(t, svc.dbPath); after != before+1 {
		t.Fatalf("expected exactly 1 audit event (the 403), got %d -> %d", before, after)
	}
}

// TestCountersSnapshotKeys 验证对外响应里的计数键名稳定。
func TestCountersSnapshotKeys(t *testing.T) {
	var c counters
	snap := c.snapshot()
	for _, key := range []string{
		"authn_failures", "authz_denials", "rate_limited",
		"ip_blocked", "ip_blocked_hits", "audit_write_failures",
	} {
		if _, ok := snap[key]; !ok {
			t.Fatalf("snapshot missing key %q: %v", key, snap)
		}
	}
}
