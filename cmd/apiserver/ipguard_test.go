package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

// newGuardedService 构造带 IP 封禁的 service（worker 已启动，写库到种子库）。
func newGuardedService(t *testing.T, threshold int, keysJSON string) *service {
	t.Helper()
	svc := newAuthService(t, 1, keysJSON)
	svc.ipGuard = newIPGuard(threshold, time.Minute)
	svc.ipGuard.start(svc.dbPath)
	t.Cleanup(svc.ipGuard.close)
	return svc
}

// TestIPGuardBlocksAfterThreshold 验证失败窗口 → 封禁的转换。
func TestIPGuardBlocksAfterThreshold(t *testing.T) {
	base := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	g := newIPGuard(3, time.Minute)
	g.now = func() time.Time { return base }

	if crossed := g.recordFailure("203.0.113.7"); crossed {
		t.Fatal("#1 must not cross the threshold")
	}
	if crossed := g.recordFailure("203.0.113.7"); crossed {
		t.Fatal("#2 must not cross the threshold")
	}
	if crossed := g.recordFailure("203.0.113.7"); !crossed {
		t.Fatal("#3 must cross the threshold")
	}

	blocked, retry := g.check("203.0.113.7")
	if !blocked {
		t.Fatal("IP should be blocked after crossing threshold")
	}
	if retry < 1 || retry > 60 {
		t.Fatalf("retry_after = %d, want 1..60", retry)
	}
}

// TestIPGuardRecordsExactlyOneEventPerBlock 验证"每次封禁只记一条事件"，
// 否则 1 万次失败就是 1 万条审计 —— 审计自己成了 DoS 面。
func TestIPGuardRecordsExactlyOneEventPerBlock(t *testing.T) {
	base := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	g := newIPGuard(2, time.Minute)
	g.now = func() time.Time { return base }

	g.recordFailure("198.51.100.9")
	g.recordFailure("198.51.100.9") // 跨阈值，入队 1 条

	for i := 0; i < 100; i++ {
		if g.recordFailure("198.51.100.9") {
			t.Fatal("already-blocked IP must not enqueue more events")
		}
	}

	if got := len(g.queue); got != 1 {
		t.Fatalf("queued events = %d, want exactly 1 per block", got)
	}
}

// TestIPGuardBlockExpires 验证封禁到期后自动解除，并重新开始计数。
func TestIPGuardBlockExpires(t *testing.T) {
	base := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	current := base
	g := newIPGuard(1, 30*time.Second)
	g.now = func() time.Time { return current }

	g.recordFailure("203.0.113.1") // 阈值 1，立即封
	if blocked, _ := g.check("203.0.113.1"); !blocked {
		t.Fatal("should be blocked immediately")
	}

	current = base.Add(31 * time.Second)
	if blocked, _ := g.check("203.0.113.1"); blocked {
		t.Fatal("block should expire after blockFor")
	}
}

// TestIPGuardAsyncAuditWritten 是本轮要求的核心测试：
// 证明"异步写入确实落到了 bbolt 审计库"，且内容为摘要（不含原始 IP / Key）。
func TestIPGuardAsyncAuditWritten(t *testing.T) {
	svc := newGuardedService(t, 2, okKeys)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	req.RemoteAddr = "203.0.113.42:5555"
	req.Header.Set("Authorization", "Bearer totally-wrong-key")

	// 两次失败 → 第二次跨阈值（返回 429），同时入队一条异步事件。
	first := httptest.NewRecorder()
	h(first, req)
	if first.Code != http.StatusUnauthorized {
		t.Fatalf("first status = %d, want 401", first.Code)
	}

	second := httptest.NewRecorder()
	h(second, req.Clone(req.Context()))
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("crossing request status = %d, want 429", second.Code)
	}
	if second.Header().Get("Retry-After") == "" {
		t.Fatal("blocking response must carry Retry-After")
	}

	// 异步：轮询等待落库（最多 3 秒）。
	ev := waitForEvent(t, svc.dbPath, "http.authn.block", 3*time.Second)

	if ev.Subject != "203.0.113.x" {
		t.Fatalf("audit subject should be masked IP, got %q", ev.Subject)
	}
	if ev.ReasonCode != "ip_authn_failures_exceeded" {
		t.Fatalf("reason_code = %q", ev.ReasonCode)
	}
	if ev.Detail["failures"] != "2" {
		t.Fatalf("detail.failures = %q, want 2", ev.Detail["failures"])
	}
	if len(ev.Detail["ip_hash"]) != 16 {
		t.Fatalf("ip_hash = %q, want 16 hex chars", ev.Detail["ip_hash"])
	}
	// 摘要原则：原始 IP 与 Key 都不能进审计。
	for k, v := range ev.Detail {
		if strings.Contains(v, "203.0.113.42") {
			t.Fatalf("raw IP leaked into audit detail[%s] = %q", k, v)
		}
		if strings.Contains(strings.ToLower(v), "wrong-key") {
			t.Fatalf("api key leaked into audit detail[%s]", k)
		}
	}
}

// TestIPGuardRejectsValidKeyWhileBlocked 验证封禁期内**连合法 Key 也直接 429**，
// 且在解析 Key 之前返回（authn_failures 不再增长）——这才是省 CPU 的意义。
func TestIPGuardRejectsValidKeyWhileBlocked(t *testing.T) {
	svc := newGuardedService(t, 2, okKeys)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	bad := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	bad.RemoteAddr = "203.0.113.99:1111"
	bad.Header.Set("Authorization", "Bearer nope")
	h(httptest.NewRecorder(), bad)
	h(httptest.NewRecorder(), bad.Clone(bad.Context()))

	if svc.counters.authnFailures.Load() != 2 {
		t.Fatalf("authn_failures = %d, want 2", svc.counters.authnFailures.Load())
	}

	good := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	good.RemoteAddr = "203.0.113.99:2222" // 同 IP，不同端口
	good.Header.Set("Authorization", "Bearer tk_reader_0123456789")

	rec := httptest.NewRecorder()
	h(rec, good)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("blocked IP with VALID key: status = %d, want 429", rec.Code)
	}
	if svc.counters.authnFailures.Load() != 2 {
		t.Fatal("blocked request must not even attempt key verification (authn_failures should stay 2)")
	}
	// 两个计数必须分开：封禁**事件** 1 次（第 2 次失败跨阈值），被拦**请求** 1 次（这次的合法 Key）。
	if svc.counters.ipBlocked.Load() != 1 {
		t.Fatalf("ip_blocked (events) = %d, want 1", svc.counters.ipBlocked.Load())
	}
	if svc.counters.ipBlockedHits.Load() != 1 {
		t.Fatalf("ip_blocked_hits (requests) = %d, want 1", svc.counters.ipBlockedHits.Load())
	}
}

// TestIPGuardDifferentIPsAreIndependent 验证一个 IP 被封不影响其他 IP。
func TestIPGuardDifferentIPsAreIndependent(t *testing.T) {
	svc := newGuardedService(t, 1, okKeys)

	h := svc.requireAuth(routeAuditRecords, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	bad := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	bad.RemoteAddr = "203.0.113.50:1000"
	bad.Header.Set("Authorization", "Bearer nope")
	h(httptest.NewRecorder(), bad) // 阈值 1，立即封

	other := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	other.RemoteAddr = "198.51.100.50:1000"
	other.Header.Set("Authorization", "Bearer tk_reader_0123456789")

	rec := httptest.NewRecorder()
	h(rec, other)
	if rec.Code != http.StatusOK {
		t.Fatalf("other IP should pass, got %d", rec.Code)
	}
}

// TestIPGuardQueueFullDropsInsteadOfBlocking 验证队列满时丢弃事件而非阻塞/panic。
// 没有 worker 消费，必然填满——这正是"审计写不进去也不能拖死鉴权"的场景。
func TestIPGuardQueueFullDropsInsteadOfBlocking(t *testing.T) {
	base := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	g := newIPGuard(1, time.Minute)
	g.now = func() time.Time { return base }

	for i := 0; i < cap(g.queue)+20; i++ {
		ip := "192.0.2." + itoa(i%256) + "-" + itoa(i)
		g.recordFailure(ip)
	}

	if g.dropped.Load() == 0 {
		t.Fatalf("expected some events dropped once the queue filled (cap=%d)", cap(g.queue))
	}
}

// TestClientIPTrustProxy 验证默认不信任 X-Forwarded-For（否则可绕过封禁/嫁祸他人）。
func TestClientIPTrustProxy(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/audit/records", nil)
	r.RemoteAddr = "203.0.113.7:4321"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 10.0.0.1")

	if got := clientIP(r, false); got != "203.0.113.7" {
		t.Fatalf("without trust-proxy, clientIP = %q, want 203.0.113.7", got)
	}
	if got := clientIP(r, true); got != "1.2.3.4" {
		t.Fatalf("with trust-proxy, clientIP = %q, want 1.2.3.4", got)
	}
}

// TestAnonymizeIP 验证脱敏与摘要格式。
func TestAnonymizeIP(t *testing.T) {
	d1, m1 := anonymizeIP("203.0.113.42")
	if m1 != "203.0.113.x" {
		t.Fatalf("masked = %q", m1)
	}
	if len(d1) != 16 {
		t.Fatalf("digest = %q, want 16 hex chars", d1)
	}

	// 同一 IP 摘要稳定
	if d2, _ := anonymizeIP("203.0.113.42"); d2 != d1 {
		t.Fatal("digest must be stable for the same IP")
	}

	// IPv6
	_, m6 := anonymizeIP("2001:db8:85a3:8d3:1319:8a2e:370:7348")
	if !strings.HasSuffix(m6, "::x") {
		t.Fatalf("ipv6 masked = %q", m6)
	}
}

// ---------- helpers ----------

// waitForEvent 轮询等待指定 action 的审计事件出现（异步写入必须靠轮询而不是 sleep 猜）。
func waitForEvent(t *testing.T, dbPath, action string, timeout time.Duration) eventView {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ev, ok := findEvent(dbPath, action); ok {
			return ev
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for audit event %q", action)
	return eventView{}
}

func findEvent(dbPath, action string) (eventView, bool) {
	store, err := auditstore.OpenReadOnly(dbPath)
	if err != nil {
		return eventView{}, false
	}
	defer func() { _ = store.Close() }()

	entries, err := store.Entries()
	if err != nil {
		return eventView{}, false
	}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i].Event
		if e.Action == action {
			return eventView{
				Stage:      string(e.Stage),
				Action:     e.Action,
				ActorID:    string(e.ActorID),
				Subject:    e.Subject,
				Outcome:    e.Outcome,
				ReasonCode: e.ReasonCode,
				Detail:     e.Detail,
			}, true
		}
	}
	return eventView{}, false
}

type eventView struct {
	Stage      string
	Action     string
	ActorID    string
	Subject    string
	Outcome    string
	ReasonCode string
	Detail     map[string]string
}

// itoa 避免为测试引入 strconv（保持测试文件依赖最小）。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
