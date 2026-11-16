package main

import (
	"testing"
	"time"
)

// TestSummaryFlushWritesDeltaEvent 验证汇总事件落库，且**记的是增量**而不是累计值。
func TestSummaryFlushWritesDeltaEvent(t *testing.T) {
	svc := newGuardedService(t, 5, okKeys)

	svc.counters.authnFailures.Add(5)
	svc.counters.rateLimited.Add(2)
	svc.counters.ipBlocked.Add(1)
	svc.counters.ipBlockedHits.Add(3)
	svc.counters.authzDenials.Add(1)

	p := svc.flushSummary(5 * time.Minute)
	if p.Idle {
		t.Fatal("first flush with counters set must not be idle")
	}
	if got := p.Deltas["authn_failures"]; got != 5 {
		t.Fatalf("delta authn_failures = %d, want 5", got)
	}
	if got := p.Deltas["rate_limited"]; got != 2 {
		t.Fatalf("delta rate_limited = %d, want 2", got)
	}
	if got := p.Deltas["ip_blocked"]; got != 1 {
		t.Fatalf("delta ip_blocked = %d, want 1", got)
	}

	ev := waitForEvent(t, svc.dbPath, "http.security.summary", 3*time.Second)

	if ev.Outcome != "ok" || ev.ReasonCode != "periodic_summary" {
		t.Fatalf("unexpected event: outcome=%q reason=%q", ev.Outcome, ev.ReasonCode)
	}
	if ev.Detail["delta_authn_failures"] != "5" {
		t.Fatalf("detail delta_authn_failures = %q, want 5", ev.Detail["delta_authn_failures"])
	}
	if ev.Detail["delta_rate_limited"] != "2" {
		t.Fatalf("detail delta_rate_limited = %q, want 2", ev.Detail["delta_rate_limited"])
	}
	if ev.Detail["delta_ip_blocked"] != "1" {
		t.Fatalf("detail delta_ip_blocked = %q, want 1", ev.Detail["delta_ip_blocked"])
	}
	if ev.Detail["total_authn_failures"] != "5" {
		t.Fatalf("detail total_authn_failures = %q, want 5", ev.Detail["total_authn_failures"])
	}
	if ev.Detail["window_seconds"] != "300" {
		t.Fatalf("detail window_seconds = %q, want 300", ev.Detail["window_seconds"])
	}
	if ev.Detail["idle"] != "false" {
		t.Fatalf("detail idle = %q, want false", ev.Detail["idle"])
	}
	if ev.Detail["window_start"] == "" || ev.Detail["window_end"] == "" {
		t.Fatal("summary must carry window_start / window_end")
	}
}

// TestSummarySecondFlushIsDelta 验证第二次 flush 只记新增量——这是汇总事件的全部意义。
func TestSummarySecondFlushIsDelta(t *testing.T) {
	svc := newGuardedService(t, 5, okKeys)

	svc.counters.authnFailures.Add(7)
	first := svc.flushSummary(time.Minute)
	if first.Deltas["authn_failures"] != 7 {
		t.Fatalf("first delta = %d, want 7", first.Deltas["authn_failures"])
	}

	svc.counters.authnFailures.Add(2) // 累计变成 9
	second := svc.flushSummary(time.Minute)
	if second.Deltas["authn_failures"] != 2 {
		t.Fatalf("second delta = %d, want 2 (NOT cumulative 9)", second.Deltas["authn_failures"])
	}
	if second.Totals["authn_failures"] != 9 {
		t.Fatalf("second total = %d, want 9", second.Totals["authn_failures"])
	}
}

// TestSummaryIdleFlush 验证无事件时也写一条（心跳），但标记 idle=true，
// 便于消费方过滤，同时证明"监控还活着"。
func TestSummaryIdleFlush(t *testing.T) {
	svc := newGuardedService(t, 5, okKeys)

	first := svc.flushSummary(time.Minute)
	if !first.Idle {
		t.Fatal("flush with zero counters should be idle")
	}
	for k, v := range first.Deltas {
		if v != 0 {
			t.Fatalf("idle flush delta[%s] = %d, want 0", k, v)
		}
	}

	waitForEvent(t, svc.dbPath, "http.security.summary", 3*time.Second)
}

// TestSummaryLoopFlushesOnStop 验证关闭时**补写最后一个窗口**——
// 否则停机前那段时间的攻击记录会随进程消失。
func TestSummaryLoopFlushesOnStop(t *testing.T) {
	svc := newGuardedService(t, 5, okKeys)

	svc.counters.authnFailures.Add(3)

	stop := make(chan struct{})
	done := make(chan struct{})
	go svc.runSummaryLoop(10*time.Minute, stop, done) // 间隔很长，只会触发 stop 分支

	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runSummaryLoop did not return after stop")
	}

	ev := waitForEvent(t, svc.dbPath, "http.security.summary", 3*time.Second)
	if ev.Detail["delta_authn_failures"] != "3" {
		t.Fatalf("shutdown flush delta = %q, want 3", ev.Detail["delta_authn_failures"])
	}
}

// TestSummaryLoopTicks 验证定时触发路径（用 1 秒周期，避免测试等 5 分钟）。
func TestSummaryLoopTicks(t *testing.T) {
	svc := newGuardedService(t, 5, okKeys)
	svc.counters.rateLimited.Add(1)

	stop := make(chan struct{})
	done := make(chan struct{})
	go svc.runSummaryLoop(time.Second, stop, done)
	defer func() {
		close(stop)
		<-done
	}()

	ev := waitForEvent(t, svc.dbPath, "http.security.summary", 4*time.Second)
	if ev.Detail["window_seconds"] != "1" {
		t.Fatalf("window_seconds = %q, want 1", ev.Detail["window_seconds"])
	}
	if _, ok := ev.Detail["delta_authn_failures"]; !ok {
		t.Fatal("summary detail must contain delta_authn_failures")
	}
}
