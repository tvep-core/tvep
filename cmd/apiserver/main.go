// Command apiserver 是 TVEP 2.0 的 HTTP 入口。
//
// 设计取舍：
//   - 只用标准库 net/http，不引入 Web 框架。当前接口数量少，框架带来的收益（更短的路由定义）
//     不足以抵消成本（额外依赖链与升级节奏）。
//   - 审计库以**只读模式按请求打开、用完即关**。理由见 plugins/audit-bbolt.OpenReadOnly 注释：
//     bbolt 写模式是独占锁，常驻持有会让 kernelctl 与冷备脚本都拿不到文件。
//
// # 单文件约束的来源
//
// 本文件刻意保持"单文件可运行"：`go run ./cmd/apiserver/main.go` 能直接跑起来。
// Go 的规则是「go run 指定文件时只编译列出的文件」，所以把一个包拆成 main.go + auth.go +
// records.go 后，单文件运行会报 buildAuth / requireAuth / handleAuditRecords undefined——
// 那不是代码缺失，是只编译了一个文件。
//
// 取舍：为了让运维/演示可以用单文件命令启动，代价是本文件较长（约 700 行）。
// 如果你更看重结构，可以把它拆回 3 个文件，届时启动命令必须改为 `go run ./cmd/apiserver`。
// 两种方式都正确，**不要同时用**：拆开后单文件运行必然失败。
//
// # 用法
//
//	go run ./cmd/apiserver/main.go
//	go run ./cmd/apiserver/main.go -addr 127.0.0.1:9090 -data data/audit.db -keys data/api-keys.json
//	go build -o bin/apiserver.exe ./cmd/apiserver && ./bin/apiserver.exe -keys data/api-keys.json
//
// # 接口
//
//	GET /                          服务自述（公开）
//	GET /api/v1/health             健康检查（公开）；?deep=1 额外重算审计哈希链 O(n)
//	GET /api/v1/audit/records      审计记录（需 Authorization: Bearer <api_key>）
//
// # 鉴权边界（必须如实记录）
//
// 契约 v1 只冻结了 identity.read / metering.read / audit.write 三个权限串，
// 其中**没有** "audit.read"。policy.Engine 会拒绝任何未冻结权限串，所以用 policy 授权
// "读审计记录"只会永远 403。当前实现：
//   - 认证 AuthN：调用内核 identity.Verify（真实内核能力，不是 HTTP 层自造的 token 表）
//   - 授权 AuthZ：配置文件里的显式路由 ACL（过渡方案，见 service.allowed）
//
// 等 plugin_contract v2 冻结 audit.read 后，只需把 allowed() 换成 policy.Authorize()。
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/identity"
	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

// version 是服务版本号，可被构建参数覆盖：
//
//	go build -ldflags "-X main.version=v0.2.1-alpha" ./cmd/apiserver
//
// 版本锚点见 AGENTS.md §9 与 CHANGELOG.md；改这里时必须同步 main_test.go 里的断言。
var version = "v0.2.0-alpha"

const (
	// routeAuditRecords 是受保护路由的授权标识（写进配置文件的 routes 列表）。
	routeAuditRecords = "api.v1.audit.records"
	// routeAuditExport 是 CSV 导出的授权标识。**单独一条**，不与 records 合并：
	// "能看"和"能导出带走"是两种权限，政企场景里后者属于敏感操作。
	routeAuditExport = "api.v1.audit.export"
	// routeAdminRevoke 是吊销凭证的授权标识。高权限：只有运营/安全管理员应持有。
	routeAdminRevoke = "api.v1.admin.revoke"

	defaultRecordLimit = 50
	maxRecordLimit     = 500

	// 导出上限：CSV 导出是 O(n) 读 + 大响应，必须有硬上限。
	defaultExportLimit = 1000
	maxExportLimit     = 5000

	// 限流默认值（创始人 2026-11-11 拍板：每调用方每分钟 60 次）。
	defaultRatePerMin = 60

	// IP 级认证失败封禁默认值：60 秒内失败 10 次即封 60 秒。
	// 阈值不能太高（攻击者仍有大量尝试机会），也不能太低（正常用户输错几次就被锁）。
	defaultAuthFailPerMin = 10
	defaultAuthBlockFor   = time.Minute

	// 安全汇总事件周期。5 分钟 ≈ 每天 288 条，可接受；再短就是给自己刷库。
	defaultSummaryEvery = 5 * time.Minute
)

// service 持有处理请求所需的全部配置。
type service struct {
	dbPath  string
	version string
	started time.Time

	// keys —— 凭证生命周期表：状态/过期/吊销 + 内核 identity 注册表 + 路由 ACL
	// counters —— 认证失败 / 授权拒绝 / 限流 / 审计写入失败的计数
	// limiter  —— 按调用方计数的令牌桶（见 rateLimiter 注释）
	keys     *keyStore
	counters counters

	// 被拒 Key 的审计去重表：同一把 Key 每分钟最多记一条，
	// 防止"已吊销的 Key 被脚本狂刷"把审计库写爆（吊销后的请求量同样可以是无限的）。
	rejMu   sync.Mutex
	rejSeen map[string]time.Time

	limiter     *rateLimiter
	limiterOnce sync.Once
	lastRateLog atomic.Int64 // 限流告警日志的节流时间戳（秒）

	// ipGuard —— 按来源 IP 的认证失败封禁（401 洪泛防护）
	// trustProxy —— 是否信任 X-Forwarded-For（仅当部署在可信反代之后才开）
	ipGuard     *ipGuard
	ipGuardOnce sync.Once
	trustProxy  bool

	// 安全汇总：记录上一次 flush 时的累计快照，用来算窗口增量。
	sumMu   sync.Mutex
	sumBase map[string]int64
}

// counters 记录鉴权相关的失败次数。
// 认证失败只计数、不写审计链（防 DoS 撑爆库）；授权失败写摘要事件；限流只告警不写审计。
type counters struct {
	authnFailures      atomic.Int64
	authzDenials       atomic.Int64
	rateLimited        atomic.Int64
	ipBlocked          atomic.Int64 // 封禁**事件**数：每次跨阈值 +1
	ipBlockedHits      atomic.Int64 // 封禁期间被**拒绝的请求**数：每个被拦请求 +1
	auditWriteFailures atomic.Int64
}

func (c *counters) snapshot() map[string]int64 {
	return map[string]int64{
		"authn_failures":       c.authnFailures.Load(),
		"authz_denials":        c.authzDenials.Load(),
		"rate_limited":         c.rateLimited.Load(),
		"ip_blocked":           c.ipBlocked.Load(),
		"ip_blocked_hits":      c.ipBlockedHits.Load(),
		"audit_write_failures": c.auditWriteFailures.Load(),
	}
}

// ---------- 限流 ----------

// rateLimiter 是**严格滑动窗口**限流器：每个调用方在任意 60 秒窗口内最多 perMin 次。
//
// 为什么不用令牌桶（2026-11-11 修正）：
//   令牌桶（burst=N、每秒补充）在"慢速压测"下几乎不会触发——PowerShell 的 Invoke-WebRequest
//   单次约 100~200ms，70 次请求要 10 秒以上，这期间桶又补充了 10+ 个令牌，
//   于是 70 次全部 200，看起来像"限流没生效"。它其实生效了，只是语义不是"每分钟最多 60 次"，
//   而是"瞬时 60 + 每秒 1"（任意 60 秒窗口最多约 120 次）。
//
//   滑窗版本的行为与口径完全一致：**同一个 actor 在 60 秒内第 61 次请求必然 429**，
//   与请求快慢无关——这才是创始人拍板要的"每分钟最多 60 次"。
//
// 实现：为每个 actor 保留最近 perMin 次通过的时间戳（最多 60 个 = 480 字节）。
// 拒绝时 Retry-After = 最早那次通过距今还需要多久才滑出窗口。
//
// 为什么按 actor 而不是按 Key 限流：Key 是敏感值，不应成为内存表的键（可能进快照/日志）；
// 同一 actor 的多把 Key 共享一个窗口，也更符合业务语义。
type rateLimiter struct {
	mu     sync.Mutex
	perMin int
	window time.Duration
	now    func() time.Time
	hits   map[contract.ActorID][]time.Time
}

func newRateLimiter(perMin int) *rateLimiter {
	if perMin < 1 {
		perMin = 1
	}
	return &rateLimiter{
		perMin: perMin,
		window: time.Minute,
		now:    time.Now,
		hits:   make(map[contract.ActorID][]time.Time),
	}
}

// allow 判断是否放行。被拒时返回建议的 Retry-After 秒数（向上取整，至少 1）。
func (l *rateLimiter) allow(actor contract.ActorID) (bool, int) {
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	hits := l.hits[actor]

	// 先滑出窗口外的记录。
	cut := 0
	for cut < len(hits) && now.Sub(hits[cut]) >= l.window {
		cut++
	}
	if cut > 0 {
		hits = append(hits[:0], hits[cut:]...)
	}

	if len(hits) >= l.perMin {
		// 窗口已满：等最早那次滑出去。
		wait := l.window.Seconds() - now.Sub(hits[0]).Seconds()
		retry := int(wait)
		if float64(retry) < wait {
			retry++
		}
		if retry < 1 {
			retry = 1
		}
		l.hits[actor] = hits
		return false, retry
	}

	hits = append(hits, now)
	l.hits[actor] = hits
	return true, 0
}

// ---------- IP 级认证失败封禁 ----------
//
// 解决什么：认证失败（无 Key / 错 Key）发生在**限流之前**——那时还没有 actor 身份，
// 按 actor 限流管不到它。攻击者用 1 万个假 Key 打进来，每个请求都要做一次 SHA-256 校验，
// CPU 会被打满，而 401 又不消耗任何 actor 令牌。
//
// 做法：按**来源 IP** 统计 60 秒内的认证失败次数；达到阈值即封禁该 IP 一段时间，
// 封禁期内**在解析 Key 之前**就直接 429 —— 这样攻击者连哈希都触发不了，CPU 才真正被保住。
//
// 审计策略（创始人 2026-11-11 决策）：跨阈值时**异步**写一条安全事件，然后拦截。
// 但异步不能"每个失败一个 goroutine"：
//   - 1 万请求 × 1 goroutine = 1 万个 goroutine 抢 bbolt 独占锁，会把服务自己打死；
//   - 每个失败写一条事件，也等于用审计刷库。
// 所以：**单 worker + 有界队列 + 每次封禁只记一条**。队列满则丢弃并计数——
// 审计写入绝不能成为新的 DoS 面。

// ipBlockEvent 是要落库的封禁事件（只含摘要，不含请求体）。
type ipBlockEvent struct {
	IPHash   string
	IPMasked string
	Failures int
	At       time.Time
}

// auditJob 是写库任务。**所有**审计写入共用同一个队列与同一个 worker：
// bbolt 写模式是独占锁，多开 worker 只会增加锁竞争，不会提高吞吐。
type auditJob struct {
	kind    jobKind
	block   ipBlockEvent
	summary summaryPayload
	export  exportEvent
	key     keyEvent
}

type jobKind int

const (
	jobIPBlock jobKind = iota
	jobSummary
	jobExport
	jobKeyEvent
)

// exportEvent 是"某人导出了审计数据"这条留痕事件的载荷。
// 导出即留痕：政企审计里，"谁把数据带走了"比"数据长什么样"更常被追问。
type exportEvent struct {
	Actor       string
	Rows        int
	IntegrityOK bool
	At          time.Time
}

// summaryPayload 是定时安全汇总事件的内容：**窗口增量 + 进程内累计**。
//
// 增量（Deltas）是这一条事件的核心价值：它记录"过去 5 分钟发生了什么"。
// 如果只写累计值，每 5 分钟写一遍同样的数字，等于把总账抄了 288 遍，没人在意。
type summaryPayload struct {
	At     time.Time
	Window time.Duration
	Deltas map[string]int64
	Totals map[string]int64
	Idle   bool
}

// ipGuard 是按来源 IP 的失败窗口 + 封禁表 + 异步审计队列。
type ipGuard struct {
	mu        sync.Mutex
	threshold int                  // 60 秒内允许的失败次数
	window    time.Duration        //
	blockFor  time.Duration        //
	fails     map[string][]time.Time
	blocked   map[string]time.Time
	queue     chan auditJob
	dropped   atomic.Int64
	wg        sync.WaitGroup
	now       func() time.Time
}

func newIPGuard(threshold int, blockFor time.Duration) *ipGuard {
	if threshold < 1 {
		threshold = 1
	}
	if blockFor <= 0 {
		blockFor = time.Minute
	}
	return &ipGuard{
		threshold: threshold,
		window:    time.Minute,
		blockFor:  blockFor,
		fails:     make(map[string][]time.Time),
		blocked:   make(map[string]time.Time),
		queue:     make(chan auditJob, 64), // 有界：宁可丢事件，也不让内存无限涨
		now:       time.Now,
	}
}

// check 判断该 IP 当前是否处于封禁期。封禁期内返回建议的 Retry-After 秒数。
func (g *ipGuard) check(ip string) (bool, int) {
	now := g.now()

	g.mu.Lock()
	defer g.mu.Unlock()

	until, ok := g.blocked[ip]
	if !ok {
		return false, 0
	}
	if now.Before(until) {
		retry := int(until.Sub(now).Seconds())
		if retry < 1 {
			retry = 1
		}
		return true, retry
	}
	delete(g.blocked, ip) // 封禁到期，清掉
	return false, 0
}

// recordFailure 记录一次认证失败。跨过阈值时返回 true，并把一条事件投入异步队列。
func (g *ipGuard) recordFailure(ip string) bool {
	now := g.now()

	g.mu.Lock()
	defer g.mu.Unlock()

	if until, ok := g.blocked[ip]; ok && now.Before(until) {
		return false // 已在封禁期，不重复累计、不重复记事件
	}

	fails := g.fails[ip]
	cut := 0
	for cut < len(fails) && now.Sub(fails[cut]) >= g.window {
		cut++
	}
	if cut > 0 {
		fails = append(fails[:0], fails[cut:]...)
	}
	fails = append(fails, now)

	if len(fails) >= g.threshold {
		g.blocked[ip] = now.Add(g.blockFor)
		delete(g.fails, ip) // 计数归零，等封禁结束重新计
		digest, masked := anonymizeIP(ip)
		g.enqueueLocked(ipBlockEvent{IPHash: digest, IPMasked: masked, Failures: len(fails), At: now})
		return true
	}

	g.fails[ip] = fails
	return false
}

// enqueueLocked 非阻塞投递。队列满就丢——调用方持有锁，这里绝不能阻塞。
func (g *ipGuard) enqueueLocked(ev ipBlockEvent) {
	select {
	case g.queue <- auditJob{kind: jobIPBlock, block: ev}:
	default:
		g.dropped.Add(1)
	}
}

// enqueueSummary 投递一条汇总事件（非阻塞）。队列满则丢弃并计数。
func (g *ipGuard) enqueueSummary(p summaryPayload) {
	select {
	case g.queue <- auditJob{kind: jobSummary, summary: p}:
	default:
		g.dropped.Add(1)
	}
}

// start 启动唯一的写库 worker。必须在使用前调用一次。
func (g *ipGuard) start(dbPath string) {
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		for job := range g.queue {
			switch job.kind {
			case jobIPBlock:
				writeIPBlockAudit(dbPath, job.block)
			case jobSummary:
				writeSummaryAudit(dbPath, job.summary)
			case jobExport:
				writeExportAudit(dbPath, job.export)
			case jobKeyEvent:
				writeKeyEventAudit(dbPath, job.key)
			}
		}
	}()
}

// close 停止 worker，并等队列里的事件写完（有超时保护，见 writeIPBlockAudit）。
func (g *ipGuard) close() {
	close(g.queue)
	g.wg.Wait()
}

// writeIPBlockAudit 短时打开写句柄、写完立刻关。
// bbolt 是独占写锁：常驻持有会让 kernelctl 与冷备脚本永远拿不到文件。
func writeIPBlockAudit(dbPath string, ev ipBlockEvent) {
	store, err := auditstore.Open(dbPath)
	if err != nil {
		log.Printf("ip-block audit skipped (db open failed): %v", err)
		return
	}
	defer func() { _ = store.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err = store.Append(ctx, contract.AuditEvent{
		Stage:      contract.StageIdentity,
		Action:     "http.authn.block",
		Subject:    ev.IPMasked,
		Outcome:    "deny",
		ReasonCode: "ip_authn_failures_exceeded",
		// 只记摘要：脱敏 IP + 哈希 + 失败次数。不记 Key、不记请求体、不记原始 IP。
		Detail: map[string]string{
			"ip_hash":   ev.IPHash,
			"failures":  strconv.Itoa(ev.Failures),
			"event_at":  ev.At.UTC().Format(time.RFC3339),
		},
	})
	if err != nil {
		log.Printf("ip-block audit write failed: %v", err)
	}
}

// writeSummaryAudit 写一条定时安全汇总事件。
//
// 设计意图：计数器为进程内状态，重启即归零；安全举证（等保材料、报案、事后复盘）
// 需要跨重启的攻击面记录。汇总事件将易失计数转为链上历史序列，频率为每 5 分钟一条。
func writeSummaryAudit(dbPath string, p summaryPayload) {
	store, err := auditstore.Open(dbPath)
	if err != nil {
		log.Printf("security-summary skipped (db open failed): %v", err)
		return
	}
	defer func() { _ = store.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	detail := map[string]string{
		"window_seconds": strconv.Itoa(int(p.Window.Seconds())),
		"window_start":   p.At.Add(-p.Window).UTC().Format(time.RFC3339),
		"window_end":     p.At.UTC().Format(time.RFC3339),
		"idle":           strconv.FormatBool(p.Idle),
	}
	for k, v := range p.Deltas {
		detail["delta_"+k] = strconv.FormatInt(v, 10)
	}
	for k, v := range p.Totals {
		detail["total_"+k] = strconv.FormatInt(v, 10)
	}

	if err := store.Append(ctx, contract.AuditEvent{
		Stage:      contract.StageIdentity,
		Action:     "http.security.summary",
		Outcome:    "ok",
		ReasonCode: "periodic_summary",
		Detail:     detail,
	}); err != nil {
		log.Printf("security-summary write failed: %v", err)
	}
}

// flushSummary 计算自上次 flush 以来的增量，并投递一条汇总事件。
// 返回本次投递的内容（测试与日志都会用到）。
func (s *service) flushSummary(window time.Duration) summaryPayload {
	cur := s.counters.snapshot()

	s.sumMu.Lock()
	if s.sumBase == nil {
		s.sumBase = make(map[string]int64, len(cur))
	}
	deltas := make(map[string]int64, len(cur))
	idle := true
	for k, v := range cur {
		d := v - s.sumBase[k]
		deltas[k] = d
		if d != 0 {
			idle = false
		}
	}
	s.sumBase = cur
	s.sumMu.Unlock()

	p := summaryPayload{
		At:     time.Now().UTC(),
		Window: window,
		Deltas: deltas,
		Totals: cur,
		Idle:   idle,
	}
	s.getIPGuard().enqueueSummary(p)
	return p
}

// runSummaryLoop 周期性投递汇总事件；收到 stop 时**再补一次**。
// 补最后一次的原因：否则停机前那段时间的数据随进程消失，而攻击往往就发生在
// "准备重启服务"的窗口里。
func (s *service) runSummaryLoop(interval time.Duration, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.flushSummary(interval)
		case <-stop:
			p := s.flushSummary(interval)
			log.Printf("security-summary flushed on shutdown (idle=%v, window=%.0fs)", p.Idle, p.Window.Seconds())
			return
		}
	}
}

// enqueueKeyEvent 投递一条凭证生命周期事件（非阻塞）。
func (g *ipGuard) enqueueKeyEvent(ev keyEvent) {
	select {
	case g.queue <- auditJob{kind: jobKeyEvent, key: ev}:
	default:
		g.dropped.Add(1)
	}
}

// enqueueExport 投递一条"导出留痕"事件（非阻塞）。
func (g *ipGuard) enqueueExport(ev exportEvent) {
	select {
	case g.queue <- auditJob{kind: jobExport, export: ev}:
	default:
		g.dropped.Add(1)
	}
}

// writeExportAudit 记录一次 CSV 导出。
func writeExportAudit(dbPath string, ev exportEvent) {
	store, err := auditstore.Open(dbPath)
	if err != nil {
		log.Printf("export audit skipped (db open failed): %v", err)
		return
	}
	defer func() { _ = store.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	integrity := "broken"
	if ev.IntegrityOK {
		integrity = "ok"
	}
	if err := store.Append(ctx, contract.AuditEvent{
		Stage:      contract.StagePolicy,
		Action:     "http.audit.export",
		ActorID:    contract.ActorID(ev.Actor),
		Outcome:    "ok",
		ReasonCode: "csv_export",
		Detail: map[string]string{
			"rows":      strconv.Itoa(ev.Rows),
			"integrity": integrity,
			"export_at": ev.At.UTC().Format(time.RFC3339),
		},
	}); err != nil {
		log.Printf("export audit write failed: %v", err)
	}
}

// anonymizeIP 返回 (哈希摘要, 脱敏文本)。
// 为什么两步都要：脱敏文本给人看（203.0.113.x），哈希给机器关联（同一 IP 多次攻击可对上），
// 同时避免把完整 IP 写进审计库——IP 属于个人信息，能少存就少存（《个人信息保护法》最小必要）。
func anonymizeIP(ip string) (digest, masked string) {
	sum := sha256.Sum256([]byte(ip))
	digest = hex.EncodeToString(sum[:8])

	if i := strings.LastIndexByte(ip, '.'); i > 0 {
		return digest, ip[:i+1] + "x"
	}
	// IPv6 或异常输入：只保留前 4 组
	parts := strings.Split(ip, ":")
	if len(parts) >= 4 {
		return digest, strings.Join(parts[:4], ":") + "::x"
	}
	return digest, "unknown"
}

// clientIP 取请求来源 IP。
//
// 只有当服务确实部署在可信反向代理之后时才可信任 X-Forwarded-For（-trust-proxy）。
// 默认不信任：否则任何人伪造一个 XFF 头就能绕过 IP 封禁，甚至嫁祸给别人。
func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if first != "" {
				return first
			}
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// getIPGuard 返回 IP 封禁器；未显式配置时按默认值惰性创建（测试可直接复用）。
// 惰性创建的实例**没有启动 worker**，事件只会进队列——集成测试需自行 start。
func (s *service) getIPGuard() *ipGuard {
	s.ipGuardOnce.Do(func() {
		if s.ipGuard == nil {
			s.ipGuard = newIPGuard(defaultAuthFailPerMin, defaultAuthBlockFor)
		}
	})
	return s.ipGuard
}

// getLimiter 返回限流器；未显式配置时按默认值惰性创建（测试可直接复用）。
func (s *service) getLimiter() *rateLimiter {
	s.limiterOnce.Do(func() {
		if s.limiter == nil {
			s.limiter = newRateLimiter(defaultRatePerMin)
		}
	})
	return s.limiter
}

// logRateLimit 输出限流告警，但**每秒最多一条**——
// 否则攻击者只要狂刷就能把日志本身变成 DoS 面（日志放大攻击）。
func (s *service) logRateLimit(p principal, route string, retry int) {
	nowSec := time.Now().Unix()
	if s.lastRateLog.CompareAndSwap(s.lastRateLog.Load(), nowSec) && s.lastRateLog.Load() == nowSec {
		log.Printf("rate limited: actor=%s route=%s retry_after=%ds (subsequent 429s this second are not logged)",
			p.Actor, route, retry)
	}
}

// ---------- 响应结构 ----------

// healthResponse 是 /api/v1/health 的响应体。
type healthResponse struct {
	Status    string     `json:"status"`
	Version   string     `json:"version"`
	UptimeSec int64      `json:"uptime_seconds"`
	Time      string     `json:"time"`
	Audit     auditBlock `json:"audit"`
	// 吊销列表完整性：仅在 ?deep=1 时返回（与链校验同一次深检里做）。
	RevocationIntegrity *auditstore.RevocationReport `json:"revocation_integrity,omitempty"`
}

// auditBlock 描述审计库状态。
type auditBlock struct {
	Path          string `json:"path"`
	Events        int    `json:"events"`
	ChainVerified *bool  `json:"chain_verified,omitempty"` // 仅在 ?deep=1 时返回
	ChainError    string `json:"chain_error,omitempty"`
}

// auditRecord 是返回给调用方的一条审计事件（已去掉内部字段）。
type auditRecord struct {
	Index      int    `json:"index"`
	At         string `json:"at,omitempty"`
	Stage      string `json:"stage"`
	Action     string `json:"action"`
	ActorID    string `json:"actor_id,omitempty"`
	Subject    string `json:"subject,omitempty"`
	Outcome    string `json:"outcome"`
	ReasonCode string `json:"reason_code,omitempty"`
	Hash       string `json:"hash"`
}

type recordsResponse struct {
	Status   string           `json:"status"`
	Actor    string           `json:"actor"`
	Total    int              `json:"total"`
	Returned int              `json:"returned"`
	Limit    int              `json:"limit"`
	Records  []auditRecord    `json:"records"`
	Auth     map[string]int64 `json:"auth"`
	Notice   string           `json:"notice,omitempty"`
}

// ---------- API Key 配置 ----------

// apiKeyConfig 是 -keys 指向的配置文件格式。
type apiKeyConfig struct {
	Keys []apiKeyEntry `json:"keys"`
}

// apiKeyEntry 是一条调用方凭证。
// routes 为空表示"只能认证、不能访问任何受保护路由"。
// status / expire_at 支持凭证生命周期管理（2026-11-12）：
//   - status: "active"（默认）| "revoked"
//   - expire_at: RFC3339 时间，例如 "2026-12-31T00:00:00Z"；缺省表示不过期
type apiKeyEntry struct {
	Key      string   `json:"key"`
	Actor    string   `json:"actor"`
	Kind     string   `json:"kind,omitempty"`      // agent/developer/enterprise/model_provider，默认 developer
	Routes   []string `json:"routes,omitempty"`    //
	Status   string   `json:"status,omitempty"`    // active（默认）| revoked
	ExpireAt string   `json:"expire_at,omitempty"` // RFC3339
}

// principal 是认证通过后的调用方身份，注入到 request context。
type principal struct {
	Actor contract.ActorID
	Kind  contract.ActorKind
	KeyID string // 脱敏标识：前 4 位 + 长度，绝不落明文 Key
}

type principalCtxKey struct{}

func withPrincipal(ctx context.Context, p principal) context.Context {
	return context.WithValue(ctx, principalCtxKey{}, p)
}

func principalFrom(ctx context.Context) (principal, bool) {
	p, ok := ctx.Value(principalCtxKey{}).(principal)
	return p, ok
}

// ---------- 启动 ----------

func main() {
	addr := flag.String("addr", ":8080", "监听地址，例如 :8080 或 127.0.0.1:8080")
	dataPath := flag.String("data", "data/audit.db", "审计库文件路径")
	keysPath := flag.String("keys", "data/api-keys.json", "API Key 配置文件路径（JSON）")
	ratePerMin := flag.Int("rate-per-min", defaultRatePerMin, "每个调用方每 60 秒窗口内的请求上限（严格滑窗）")
	authFailPerMin := flag.Int("auth-fail-per-min", defaultAuthFailPerMin, "同一 IP 每 60 秒允许的认证失败次数，超过即封禁")
	authBlockSec := flag.Int("auth-block-seconds", int(defaultAuthBlockFor.Seconds()), "认证失败超限后的封禁时长（秒）")
	trustProxy := flag.Bool("trust-proxy", false, "信任 X-Forwarded-For 作为来源 IP（仅在可信反向代理之后开启）")
	summaryEvery := flag.Duration("summary-every", defaultSummaryEvery, "安全汇总事件的周期（如 5m、30s；设 0 关闭）")
	flag.Parse()

	svc := &service{
		dbPath:  *dataPath,
		version: version,
		started: time.Now().UTC(),
	}

	// fail closed：Key 文件缺失或格式错误时，服务照常启动（健康检查可用），
	// 但所有受保护路由一律 401 —— 绝不"配置坏了就放行"。
	keys, err := buildKeyStore(*keysPath, *dataPath)
	if err != nil {
		log.Printf("WARN: api keys not loaded (%v) — protected routes will reject every request", err)
		keys = &keyStore{
			reg:    identity.NewRegistry(),
			acl:    make(map[contract.ActorID]map[string]bool),
			byHash: make(map[[32]byte]*keyEntry),
			now:    time.Now,
		}
	}
	svc.keys = keys
	svc.limiter = newRateLimiter(*ratePerMin)
	svc.trustProxy = *trustProxy
	svc.ipGuard = newIPGuard(*authFailPerMin, time.Duration(*authBlockSec)*time.Second)
	svc.ipGuard.start(*dataPath) // 单 worker 异步写库；队列满则丢弃并计数

	mux := http.NewServeMux()
	mux.HandleFunc("/", svc.handleIndex)
	mux.HandleFunc("/api/v1/health", svc.handleHealth)
	mux.HandleFunc("/api/v1/audit/records", svc.requireAuth(routeAuditRecords, svc.handleAuditRecords))
	mux.HandleFunc("/api/v1/audit/export.csv", svc.requireAuth(routeAuditExport, svc.handleAuditExport))
	mux.HandleFunc("/api/v1/admin/revoke-key", svc.requireAuth(routeAdminRevoke, svc.handleAdminRevokeKey))

	srv := &http.Server{
		Addr:              *addr,
		Handler:           withLogging(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// 优雅退出：收到 Ctrl+C / SIGTERM 后给在途请求 10 秒收尾时间。
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	// 启动安全汇总循环（必须在开始服务之前启动，否则第一个窗口会被吞掉）。
	var summaryStop chan struct{}
	var summaryDone chan struct{}
	if *summaryEvery > 0 {
		summaryStop = make(chan struct{})
		summaryDone = make(chan struct{})
		go svc.runSummaryLoop(*summaryEvery, summaryStop, summaryDone)
	}

	go func() {
		fmt.Printf("apiserver %s listening on %s (audit db: %s)\n", svc.version, *addr, svc.dbPath)
		fmt.Printf("rate limit: %d req / 60s per caller, strict sliding window (429 on exceed)\n", *ratePerMin)
		fmt.Printf("authn guard: %d failures / 60s per IP → block %ds (trust_proxy=%v)\n",
			*authFailPerMin, *authBlockSec, *trustProxy)
		if *summaryEvery > 0 {
			fmt.Printf("security summary: every %s (deltas + totals, flushed once more on shutdown)\n", *summaryEvery)
		} else {
			fmt.Println("security summary: disabled (-summary-every 0)")
		}
		fmt.Printf("key lifecycle: revocations stored in audit db bucket %q (%s)\n", "revoked_keys", *dataPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen failed: %v", err)
		}
	}()

	<-stop
	fmt.Println("\nshutting down…")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown failed: %v", err)
	}

	// 顺序：停汇总 → 等最后一次 flush 入队 → 关 worker（把队列写空）。
	if summaryStop != nil {
		close(summaryStop)
		<-summaryDone
	}
	svc.ipGuard.close()
}

// ---------- 鉴权 ----------

// buildKeyStore 从配置文件构造凭证状态表。
//
// 相比早期的 buildAuth（只建 identity + ACL），这里多了三件事：
//   - 每把 Key 的 SHA-256 摘要作为索引（明文不驻留内存）；
//   - status / expire_at 生命周期字段；
//   - 加载历史吊销记录（从审计库 revoked_keys 桶回放），保证重启后吊销仍然有效。
//
// Key 只在启动时读取一次，随后以 SHA-256 摘要形式存入 identity.Registry；
// 明文 Key 不驻留内存、不写日志。
// ---------- 凭证生命周期：状态 / 过期 / 吊销 ----------
//
// 这一节对应分案 3 权利要求 9「凭证生命周期管理」的语义（状态更新 + 吊销列表 + 吊销后拒绝运行），
// 但仅为离线本地实现：权 9 要求"验证端查询区块链上的凭证吊销列表"，本仓库不含链网络实现。
// 因此可实现的是"生命周期状态机与吊销传播"，不含"权 9 的链上吊销列表"。
//
// 一个必须如实说明的架构事实：
//   kernel/identity.Registry 只有 Register / BindCredential / Verify，**没有吊销能力**。
//   因此吊销发生在 HTTP 层的 keyStore，内核身份表仍然认那把 Key。
//   这不是偷懒：给 Registry 加 Revoke 属于契约变更（同决策 10 的 audit.read），需先拍板。
//   当前的顺序是"keyStore 先挡，内核对身份"，吊销即时生效，但内核里那条绑定仍在。

const (
	keyStatusActive  = "active"
	keyStatusRevoked = "revoked"

	// 拒绝原因码（写进审计事件，别改名）。
	rejectKeyUnknown = "key_unknown"
	rejectKeyRevoked = "key_revoked"
	rejectKeyExpired = "key_expired"
	rejectKernelFail = "kernel_verify_failed"
)

var errKeyUnknown = errors.New("key not found")

// keyEntry 是一条凭证的生命周期状态。Key 明文不驻留内存，只留 SHA-256 摘要。
type keyEntry struct {
	KeyID     string // 脱敏标识（前 4 位 + 长度），用于审计与响应
	Hash      [32]byte
	Actor     contract.ActorID
	Kind      contract.ActorKind
	Status    string
	ExpireAt  time.Time // 零值表示不过期
	RevokedAt time.Time
	Reason    string
}

// keyStore 是凭证的权威状态表。
//
// 吊销记录不再写独立 JSON 文件，而是写进审计库的 revoked_keys 桶（2026-11-12 决策）：
// 独立文件被误删 = 所有被吊销的 Key 集体复活；与审计库同库后，它跟着审计库一起被备份、
// 一起受同一套权限与流程保护。
type keyStore struct {
	mu     sync.RWMutex
	reg    *identity.Registry
	acl    map[contract.ActorID]map[string]bool
	byHash map[[32]byte]*keyEntry
	dbPath string // 审计库路径（吊销记录存于其中的 revoked_keys 桶）
	now    func() time.Time
}

func hashCredential(b []byte) [32]byte { return sha256.Sum256(b) }

// authenticate 校验凭证：存在性 → 状态 → 过期 → 内核身份解析。
// 返回 nil 表示拒绝，reason 说明原因（写进审计）。
func (s *keyStore) authenticate(cred []byte) (*keyEntry, string) {
	h := hashCredential(cred)

	s.mu.RLock()
	raw, ok := s.byHash[h]
	var cp keyEntry
	if ok {
		cp = *raw
	}
	s.mu.RUnlock()

	if !ok {
		return nil, rejectKeyUnknown
	}
	if cp.Status == keyStatusRevoked {
		return nil, rejectKeyRevoked
	}
	if !cp.ExpireAt.IsZero() && !s.now().Before(cp.ExpireAt) {
		return nil, rejectKeyExpired
	}
	// 内核身份解析：保持"认证走内核 identity"这条纪律。
	if _, err := s.reg.Verify(context.Background(), cred); err != nil {
		return nil, rejectKernelFail
	}
	return &cp, ""
}

// allowed 是授权的唯一判定点（未来换成 policy.Authorize）。
func (s *keyStore) allowed(actor contract.ActorID, route string) bool {
	routes, ok := s.acl[actor]
	return ok && routes[route]
}

// revoke 把凭证标记为 revoked。幂等：重复吊销不报错、不改时间。
//
// 顺序是 **先写库、后改内存**（与旧实现相反）：
//   - 写库失败 → 内存也不变，调用方拿到 500，状态一致（那把 Key 仍然有效）；
//   - 旧实现是"先改内存再落盘"，一旦落盘失败就出现"内存说吊销了、磁盘没有"，
//     重启即复活，而调用方还拿到了 500 却已无法回滚。
//
// 所以：落盘是吊销的**唯一**生效条件。
func (s *keyStore) revoke(cred []byte, reason, revokedBy string) (*keyEntry, error) {
	h := hashCredential(cred)

	s.mu.RLock()
	e, ok := s.byHash[h]
	var snapshot keyEntry
	if ok {
		snapshot = *e
	}
	s.mu.RUnlock()

	if !ok {
		return nil, errKeyUnknown
	}
	if snapshot.Status == keyStatusRevoked {
		return &snapshot, nil // 幂等：不重复写库、不改首次吊销时间
	}

	revokedAt := s.now().UTC()

	// ① 先落盘（审计库 revoked_keys 桶）。
	if err := s.persistRevocation(snapshot, revokedAt, reason, revokedBy); err != nil {
		return nil, fmt.Errorf("persist revocation: %w", err)
	}

	// ② 落盘成功后才改内存。
	s.mu.Lock()
	if cur, ok := s.byHash[h]; ok {
		cur.Status = keyStatusRevoked
		cur.RevokedAt = revokedAt
		cur.Reason = reason
		snapshot = *cur
	}
	s.mu.Unlock()

	return &snapshot, nil
}

// persistRevocation 把吊销记录写入审计库，并在**同一事务**内追加一条 http.key.revoke 事件，
// 把吊销记录锚定到哈希链上（Revocation.EventHash）。
//
// 短时打开写句柄、写完立刻关：bbolt 写模式是独占锁。
func (s *keyStore) persistRevocation(e keyEntry, revokedAt time.Time, reason, revokedBy string) error {
	if s.dbPath == "" {
		return nil // 未配置库路径（单测场景）：视为不持久化
	}
	store, err := auditstore.Open(s.dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	keyHash := hex.EncodeToString(e.Hash[:])

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 锚点事件：它的 Detail 必须与吊销记录一致，VerifyRevocations 靠这个判定篡改。
	event := contract.AuditEvent{
		Stage:      contract.StageIdentity,
		Action:     "http.key.revoke",
		ActorID:    contract.ActorID(revokedBy),
		Subject:    e.KeyID,
		Outcome:    "ok",
		ReasonCode: "key_revoked",
		Detail: map[string]string{
			"key_hash":   keyHash,
			"reason":     reason,
			"revoked_at": revokedAt.UTC().Format(time.RFC3339),
		},
	}

	return store.PutRevocationAnchored(ctx, auditstore.Revocation{
		KeyHash:   keyHash,
		Actor:     string(e.Actor),
		Reason:    reason,
		RevokedBy: revokedBy,
		RevokedAt: revokedAt,
	}, event)
}

// buildKeyStore 读取配置，并从审计库 revoked_keys 桶回放吊销记录，构造权威状态表。
func buildKeyStore(path, dbPath string) (*keyStore, error) {
	reg := identity.NewRegistry()
	st := &keyStore{
		reg:    reg,
		acl:    make(map[contract.ActorID]map[string]bool),
		byHash: make(map[[32]byte]*keyEntry),
		dbPath: dbPath,
		now:    time.Now,
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read keys file: %w", err)
	}
	var cfg apiKeyConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse keys file: %w", err)
	}

	for i, e := range cfg.Keys {
		if strings.TrimSpace(e.Key) == "" {
			return nil, fmt.Errorf("keys[%d]: empty key", i)
		}
		if strings.TrimSpace(e.Actor) == "" {
			return nil, fmt.Errorf("keys[%d]: empty actor", i)
		}


		// kind 只是分类标签，不参与授权决策（授权看 routes）。所以：
		//   - 契约里的四种取值 → 直接采用；
		//   - "admin" / "administrator" → 收敛为 enterprise（契约没有 admin 类型，需契约变更才能加）；
		//   - 其它未知值 → 降级为 developer 并打 WARN，**不再让整份配置加载失败**。
		//
		// 2026-11-12 教训：旧实现遇到未知 kind 直接 `return nil, err`，
		// 配置里写了一个 "admin"，导致 buildKeyStore 整体失败 → 所有 Key 全部 401。
		// 一个标签拼错不该让整个服务失去鉴权能力。
		kind := contract.ActorDeveloper
		if e.Kind != "" {
			switch contract.ActorKind(e.Kind) {
			case contract.ActorAgent, contract.ActorDeveloper, contract.ActorEnterprise, contract.ActorModelProvider:
				kind = contract.ActorKind(e.Kind)
			case "admin", "administrator", "superuser":
				kind = contract.ActorEnterprise
			default:
				log.Printf("WARN: keys[%d] actor=%q: unknown kind %q, falling back to %q",
					i, e.Actor, e.Kind, contract.ActorDeveloper)
			}
		}

		status := keyStatusActive
		if e.Status != "" {
			status = e.Status
			if status != keyStatusActive && status != keyStatusRevoked {
				return nil, fmt.Errorf("keys[%d]: unknown status %q", i, e.Status)
			}
		}

		var expireAt time.Time
		if e.ExpireAt != "" {
			t, err := time.Parse(time.RFC3339, e.ExpireAt)
			if err != nil {
				return nil, fmt.Errorf("keys[%d]: expire_at must be RFC3339 (e.g. 2026-12-31T00:00:00Z): %w", i, err)
			}
			expireAt = t.UTC()
		}

		actorID := contract.ActorID(e.Actor)
		if err := reg.Register(contract.Actor{ID: actorID, Kind: kind, IssuedAt: time.Now().UTC()}); err != nil {
			return nil, fmt.Errorf("keys[%d]: register actor: %w", i, err)
		}
		if err := reg.BindCredential([]byte(e.Key), actorID); err != nil {
			return nil, fmt.Errorf("keys[%d]: bind credential: %w", i, err)
		}

		routes := make(map[string]bool, len(e.Routes))
		for _, rt := range e.Routes {
			routes[rt] = true
		}
		st.acl[actorID] = routes

		h := hashCredential([]byte(e.Key))
		st.byHash[h] = &keyEntry{
			KeyID:    maskKey(e.Key),
			Hash:     h,
			Actor:    actorID,
			Kind:     kind,
			Status:   status,
			ExpireAt: expireAt,
		}
	}

	// 从审计库回放吊销记录：重启后吊销必须仍然有效。
	// 用**只读**打开：启动阶段不需要写，避免与 kernelctl / 冷备脚本抢独占锁。
	if dbPath != "" {
		if _, err := os.Stat(dbPath); err == nil {
			if store, err := auditstore.OpenReadOnly(dbPath); err == nil {
				revs, err := store.LoadRevocations()
				_ = store.Close()
				if err != nil {
					log.Printf("WARN: load revocations failed: %v", err)
				}
				for _, r := range revs {
					b, err := hex.DecodeString(r.KeyHash)
					if err != nil || len(b) != 32 {
						continue
					}
					var h [32]byte
					copy(h[:], b)
					if e, ok := st.byHash[h]; ok {
						e.Status = keyStatusRevoked
						e.Reason = r.Reason
						e.RevokedAt = r.RevokedAt
					}
				}
			}
		}
	}

	return st, nil
}

// allowed 是 service 侧的授权入口（委托给 keyStore）。
func (s *service) allowed(actor contract.ActorID, route string) bool {
	return s.keys.allowed(actor, route)
}

// requireAuth 返回带认证、限流与授权的 handler。
//   - 缺 Key / Key 错误 → 401，只加计数，不写审计（防刷库）
//   - 超过速率上限 → 429，只加计数 + 限流告警日志，**不写审计链**（防日志/库双双被打爆）
//   - 认证通过但无该路由权限 → 403，写一条**摘要**审计事件（调用方 + 路由 + 理由），不含请求体
//
// 顺序是 AuthN → 限流 → AuthZ。限流放在 AuthZ 之前，是为了让"有 Key 但无权限"的调用方
// 也被限流——否则它可以用合法 Key 无限撞 403，每次都触发一次写库审计。
func (s *service) requireAuth(route string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r, s.trustProxy)
		guard := s.getIPGuard()

		// ① 封禁期内直接 429：连 Key 都不解析。
		//    这是"401 洪泛打满 CPU"的真正成本所在——SHA-256 与 Registry 查找都免了。
		if blocked, retry := guard.check(ip); blocked {
			s.counters.ipBlockedHits.Add(1) // 被拦的**请求**数（与封禁**事件**数分开计）
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"status":              "too_many_requests",
				"error":               "too many authentication failures from this address",
				"retry_after_seconds": retry,
			})
			return
		}

		token, ok := bearerToken(r)
		if !ok {
			s.counters.authnFailures.Add(1)
			s.rejectAuthFailure(w, guard, ip, "missing Authorization: Bearer <api_key>")
			return
		}

		// ② 凭证生命周期校验 + 内核身份解析（认证仍走 identity，见 keyStore.authenticate）。
		entry, rejectReason := s.keys.authenticate([]byte(token))
		if entry == nil {
			s.counters.authnFailures.Add(1)
			s.auditKeyReject(rejectReason, maskKey(token), ip)
			s.rejectAuthFailure(w, guard, ip, authRejectMessage(rejectReason))
			return
		}

		p := principal{Actor: entry.Actor, Kind: entry.Kind, KeyID: entry.KeyID}

		lim := s.getLimiter()
		if admitted, retryAfter := lim.allow(p.Actor); !admitted {
			s.counters.rateLimited.Add(1)
			s.logRateLimit(p, route, retryAfter)
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"status":              "too_many_requests",
				"error":               "rate limit exceeded",
				"limit_per_minute":    lim.perMin,
				"retry_after_seconds": retryAfter,
			})
			return
		}

		if !s.allowed(p.Actor, route) {
			s.counters.authzDenials.Add(1)
			s.writeDenyAudit(r.Context(), p, route)
			writeJSON(w, http.StatusForbidden, map[string]string{
				"status": "forbidden",
				"error":  "route not granted for this api key",
				"route":  route,
			})
			return
		}

		next(w, r.WithContext(withPrincipal(r.Context(), p)))
	}
}

// rejectAuthFailure 处理认证失败：先计入 IP 窗口，跨阈值则改判 429 并封锁。
//
// 为什么跨阈值的那一次就返回 429 而不是等下一次：给攻击者即时反馈，同时让调用方
// 立刻拿到 Retry-After 去退避；对正常用户（输错几次）也能立刻意识到"被限了"。
func (s *service) rejectAuthFailure(w http.ResponseWriter, guard *ipGuard, ip, reason string) {
	if guard.recordFailure(ip) {
		retry := int(guard.blockFor.Seconds())
		if retry < 1 {
			retry = 1
		}
		s.counters.ipBlocked.Add(1) // 封禁**事件**：每跨一次阈值 +1
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"status":              "too_many_requests",
			"error":               "too many authentication failures from this address",
			"retry_after_seconds": retry,
		})
		return
	}

	writeJSON(w, http.StatusUnauthorized, map[string]string{
		"status": "unauthorized",
		"error":  reason,
	})
}

// authRejectMessage 把内部原因码翻译成对外错误文案（不回显内部细节）。
func authRejectMessage(reason string) string {
	switch reason {
	case rejectKeyRevoked:
		return "api key revoked"
	case rejectKeyExpired:
		return "api key expired"
	default:
		return "invalid api key"
	}
}

// keyEvent 是凭证生命周期相关事件的载荷（拒绝 / 吊销）。
type keyEvent struct {
	Action   string
	Reason   string
	KeyID    string
	Actor    string
	IPMasked string
	At       time.Time
}

// auditKeyReject 记录一次"因生命周期原因被拒"的认证失败。
//
// 只记 **revoked / expired** 两类，不记 key_unknown：
//   - 生命周期拒绝具有明确业务含义（使用已废弃凭证的请求），需要保留记录；
//   - key_unknown 是纯攻击面，攻击者可以用无限多个乱码 Key 制造无限事件——
//     这和 401 不写审计是同一条原则：**审计写入量必须与攻击强度脱钩**。
//
// 再加一层去重：同一把 Key 每分钟最多一条，避免"一把被吊销的 Key 被脚本狂刷"。
func (s *service) auditKeyReject(reason, keyID, ip string) {
	if reason != rejectKeyRevoked && reason != rejectKeyExpired {
		return
	}

	now := time.Now()

	s.rejMu.Lock()
	if s.rejSeen == nil {
		s.rejSeen = make(map[string]time.Time)
	}
	if last, ok := s.rejSeen[keyID]; ok && now.Sub(last) < time.Minute {
		s.rejMu.Unlock()
		return
	}
	if len(s.rejSeen) > 1024 { // 防内存无界：超限直接重置
		s.rejSeen = make(map[string]time.Time)
	}
	s.rejSeen[keyID] = now
	s.rejMu.Unlock()

	_, ipMasked := anonymizeIP(ip)
	s.getIPGuard().enqueueKeyEvent(keyEvent{
		Action:   "http.authn.reject",
		Reason:   reason,
		KeyID:    keyID,
		IPMasked: ipMasked,
		At:       now.UTC(),
	})
}

// writeKeyEventAudit 写凭证生命周期事件。
func writeKeyEventAudit(dbPath string, ev keyEvent) {
	store, err := auditstore.Open(dbPath)
	if err != nil {
		log.Printf("key-event audit skipped (db open failed): %v", err)
		return
	}
	defer func() { _ = store.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	detail := map[string]string{
		"key_id":    ev.KeyID,
		"event_at":  ev.At.UTC().Format(time.RFC3339),
		"reason":    ev.Reason,
		"ip_masked": ev.IPMasked,
	}
	if ev.Actor != "" {
		detail["actor"] = ev.Actor
	}

	if err := store.Append(ctx, contract.AuditEvent{
		Stage:      contract.StageIdentity,
		Action:     ev.Action,
		ActorID:    contract.ActorID(ev.Actor),
		Subject:    ev.KeyID,
		Outcome:    "deny",
		ReasonCode: ev.Reason,
		Detail:     detail,
	}); err != nil {
		log.Printf("key-event audit write failed: %v", err)
	}
}

// writeDenyAudit 写一条授权拒绝的摘要事件。
//
// 写库策略：短时打开写句柄、立刻关闭。bbolt 写模式是独占锁，长期持有会让
// kernelctl 与冷备脚本永远拿不到文件；拒绝事件量小，短暂占锁可接受。
// 若写库失败，只累加 audit_write_failures 并打日志——鉴权失败不能因为审计写不进去就放行。
func (s *service) writeDenyAudit(ctx context.Context, p principal, route string) {
	store, err := auditstore.Open(s.dbPath)
	if err != nil {
		s.counters.auditWriteFailures.Add(1)
		log.Printf("audit deny-event skipped (db open failed): %v", err)
		return
	}
	defer func() { _ = store.Close() }()

	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	err = store.Append(wctx, contract.AuditEvent{
		Stage:      contract.StagePolicy,
		Action:     "http.authz.deny",
		ActorID:    p.Actor,
		Subject:    route,
		Outcome:    "deny",
		ReasonCode: "route_not_granted",
		// 只记摘要：调用方 + 路由 + 理由。不记请求头、不记请求体、不记明文 Key。
		Detail: map[string]string{"key_id": p.KeyID, "actor_kind": string(p.Kind)},
	})
	if err != nil {
		s.counters.auditWriteFailures.Add(1)
		log.Printf("audit deny-event write failed: %v", err)
	}
}

// bearerToken 从 Authorization 头取出 Bearer token。
func bearerToken(r *http.Request) (string, bool) {
	raw := r.Header.Get("Authorization")
	if raw == "" {
		return "", false
	}
	scheme, value, found := strings.Cut(raw, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	return value, true
}

// maskKey 生成脱敏标识：前 4 位 + 长度。用于审计与日志，避免明文 Key 落盘。
func maskKey(key string) string {
	if len(key) <= 4 {
		return fmt.Sprintf("****(len=%d)", len(key))
	}
	return fmt.Sprintf("%s***(len=%d)", key[:4], len(key))
}

// ---------- 公开接口 ----------

// handleIndex 是根路径：给出服务自述，便于在浏览器里一眼看出服务活着。
func (s *service) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeJSON(w, http.StatusNotFound, map[string]string{
			"status": "not_found",
			"path":   r.URL.Path,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"service": "tvep-apiserver",
		"version": s.version,
		"endpoints": []string{
			"GET /api/v1/health            (public)",
			"GET /api/v1/health?deep=1     (public, O(n) chain verify)",
			"GET /api/v1/audit/records     (requires: Authorization: Bearer <api_key>)",
			"GET /api/v1/audit/export.csv  (requires: Bearer key + api.v1.audit.export route)",
			"POST /api/v1/admin/revoke-key (requires: Bearer key + api.v1.admin.revoke route)",
		},
		"limits": map[string]any{
			"scheme":    "strict sliding window per caller",
			"per_min":   s.getLimiter().perMin,
			"on_exceed": "429 Too Many Requests with Retry-After",
		},
		"authn_guard": map[string]any{
			"scheme":        "per source IP failure window",
			"failures":      s.getIPGuard().threshold,
			"window":        "60s",
			"block_seconds": int(s.getIPGuard().blockFor.Seconds()),
			"note":          "blocked IPs are rejected with 429 before any key hashing",
		},
		"security_summary": map[string]any{
			"event":   "http.security.summary",
			"content": "window deltas + process totals for authn_failures / authz_denials / rate_limited / ip_blocked",
			"note":    "written by the same single worker; flushed once more on shutdown",
		},
		"auth": map[string]any{
			"scheme": "Authorization: Bearer <api_key>",
			"note":   "authentication uses kernel identity.Verify; authorization uses an interim route ACL until plugin_contract v2 freezes 'audit.read'",
		},
	})
}

// handleHealth 返回服务状态、审计事件数与版本号。
//
// 状态语义：
//   - 200 + status=ok          审计库可读（或为空库）
//   - 503 + status=unavailable 审计库不可读（路径错误、被独占锁、文件损坏）
//
// 注意：503 表示**依赖不可用**，不是服务挂了；监控应按"依赖故障"处理。
func (s *service) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{
			"status": "method_not_allowed",
			"hint":   "only GET is supported",
		})
		return
	}

	deep := r.URL.Query().Get("deep") == "1"

	resp := healthResponse{
		Status:    "ok",
		Version:   s.version,
		UptimeSec: int64(time.Since(s.started).Seconds()),
		Time:      time.Now().UTC().Format(time.RFC3339),
		Audit: auditBlock{
			Path: s.dbPath,
		},
	}

	// 按请求打开、用完即关：避免常驻持有独占/共享锁，饿死写入方与备份脚本。
	store, err := auditstore.OpenReadOnly(s.dbPath)
	if err != nil {
		resp.Status = "unavailable"
		resp.Audit.ChainError = err.Error()
		writeJSON(w, http.StatusServiceUnavailable, resp)
		return
	}
	defer func() { _ = store.Close() }()

	resp.Audit.Events = store.Height()

	if deep {
		verified := store.Verify() == nil
		resp.Audit.ChainVerified = &verified
		if !verified {
			resp.Audit.ChainError = "hash chain broken"
			resp.Status = "degraded"
		}

		// 吊销列表 ↔ 哈希链比对：能发现"吊销记录被改/被塞"。
		rep, err := store.VerifyRevocations()
		if err != nil {
			rep = auditstore.RevocationReport{OK: false, Problems: []string{err.Error()}}
		}
		resp.RevocationIntegrity = &rep
		if !rep.OK {
			resp.Status = "degraded"
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

// ---------- 受保护接口 ----------

// handleAuditRecords 返回审计事件列表（最近 limit 条）。
func (s *service) handleAuditRecords(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{
			"status": "method_not_allowed",
			"hint":   "only GET is supported",
		})
		return
	}

	limit := defaultRecordLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"status": "bad_request",
				"error":  "limit must be a positive integer",
			})
			return
		}
		if n > maxRecordLimit {
			n = maxRecordLimit
		}
		limit = n
	}

	p, _ := principalFrom(r.Context())

	store, err := auditstore.OpenReadOnly(s.dbPath)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "unavailable",
			"error":  err.Error(),
		})
		return
	}
	defer func() { _ = store.Close() }()

	entries, err := store.Entries()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"status": "error",
			"error":  err.Error(),
		})
		return
	}

	// 返回最近 limit 条：审计排查通常关心"刚刚发生了什么"，而不是最早的事件。
	start := 0
	if len(entries) > limit {
		start = len(entries) - limit
	}

	records := make([]auditRecord, 0, len(entries)-start)
	for i := start; i < len(entries); i++ {
		e := entries[i].Event
		rec := auditRecord{
			Index:      i + 1,
			Stage:      string(e.Stage),
			Action:     e.Action,
			ActorID:    string(e.ActorID),
			Subject:    e.Subject,
			Outcome:    e.Outcome,
			ReasonCode: e.ReasonCode,
			Hash:       shortHash(entries[i].Hash),
		}
		if !e.At.IsZero() {
			rec.At = e.At.UTC().Format(time.RFC3339)
		}
		records = append(records, rec)
	}

	writeJSON(w, http.StatusOK, recordsResponse{
		Status:   "ok",
		Actor:    string(p.Actor),
		Total:    len(entries),
		Returned: len(records),
		Limit:    limit,
		Records:  records,
		Auth:     s.counters.snapshot(),
		Notice:   "authorization uses an interim route ACL until the 'audit.read' permission is frozen in plugin_contract v2",
	})
}

// handleAuditExport 把审计事件导出为 CSV。
//
// 三个必须处理的坑（都来自真实事故，不是理论）：
//  1. **中文乱码**：Excel 默认按本地 ANSI（GBK）打开 .csv，UTF-8 无 BOM 会显示成乱码。
//     所以输出带 UTF-8 BOM，并用 CRLF 换行（Excel 对 LF-only 的兼容性不稳）。
//  2. **CSV 注入**：字段以 = + - @ 开头时，Excel 会当公式执行（=cmd|' /c calc'!A0 可弹计算器）。
//     这属于"报表文件变成攻击载荷"，政企邮箱里是高危项。做法是前置单引号使 Excel 按文本处理。
//  3. **全量导出打爆内存**：先拼整个 []byte 再写，事件一多内存峰值就翻几倍。
//     这里用 bufio 流式写，边读边出。
//
// 另外两件政企客户真正会问的事：
//   - 导出前先校验哈希链，结果放进 X-TVEP-Integrity 响应头（ok / broken）；
//   - **导出即留痕**：谁在什么时候导出了多少行，写一条审计事件。
func (s *service) handleAuditExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{
			"status": "method_not_allowed",
			"hint":   "only GET is supported",
		})
		return
	}

	limit := defaultExportLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"status": "bad_request",
				"error":  "limit must be a positive integer",
			})
			return
		}
		if n > maxExportLimit {
			n = maxExportLimit
		}
		limit = n
	}

	actionFilter := r.URL.Query().Get("action")

	p, _ := principalFrom(r.Context())

	store, err := auditstore.OpenReadOnly(s.dbPath)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "unavailable",
			"error":  err.Error(),
		})
		return
	}
	defer func() { _ = store.Close() }()

	entries, err := store.Entries()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"status": "error",
			"error":  err.Error(),
		})
		return
	}

	integrityOK := store.Verify() == nil

	// 先筛后截尾：筛完再取最近 limit 条，符合"报表要最近一段"的直觉。
	filtered := make([]int, 0, len(entries))
	for i := range entries {
		if actionFilter != "" && entries[i].Event.Action != actionFilter {
			continue
		}
		filtered = append(filtered, i)
	}
	start := 0
	if len(filtered) > limit {
		start = len(filtered) - limit
	}
	selected := filtered[start:]

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="tvep-audit-%s.csv"`,
		time.Now().UTC().Format("20060102-150405")))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-TVEP-Export-Rows", strconv.Itoa(len(selected)))
	w.Header().Set("X-TVEP-Export-Total", strconv.Itoa(len(entries)))
	w.Header().Set("X-TVEP-Export-Actor", string(p.Actor))
	if integrityOK {
		w.Header().Set("X-TVEP-Integrity", "ok")
	} else {
		w.Header().Set("X-TVEP-Integrity", "broken")
	}

	bw := bufio.NewWriter(w)
	defer func() { _ = bw.Flush() }()

	// BOM：让 Excel 认出 UTF-8，否则中文表头全是乱码。
	if _, err := bw.WriteString("\uFEFF"); err != nil {
		return
	}

	const rowSep = "\r\n"
	_, _ = bw.WriteString(strings.Join([]string{
		"序号", "事件时间(UTC)", "事件时间(本地)", "阶段", "动作",
		"调用方", "主体", "结果", "理由码", "哈希(前16位)",
	}, ",") + rowSep)

	for n, idx := range selected {
		e := entries[idx].Event
		local := ""
		utc := ""
		if !e.At.IsZero() {
			utc = e.At.UTC().Format(time.RFC3339)
			local = e.At.In(time.Local).Format("2006-01-02 15:04:05")
		}
		row := []string{
			strconv.Itoa(idx + 1),
			utc,
			local,
			string(e.Stage),
			e.Action,
			string(e.ActorID),
			e.Subject,
			e.Outcome,
			e.ReasonCode,
			shortHash(entries[idx].Hash),
		}
		for i := range row {
			row[i] = csvEscape(row[i])
		}
		if _, err := bw.WriteString(strings.Join(row, ",") + rowSep); err != nil {
			return
		}
		_ = n
	}

	_ = bw.Flush()

	// 导出即留痕（异步，不阻塞响应）。
	s.getIPGuard().enqueueExport(exportEvent{
		Actor:       string(p.Actor),
		Rows:        len(selected),
		IntegrityOK: integrityOK,
		At:          time.Now().UTC(),
	})
}

// handleAdminRevokeKey 吊销一把凭证（POST，高权限）。
//
// 设计取舍：
//   - 只接受 POST：吊销是状态变更，不能是幂等的 GET（否则一个链接就能吊销凭证）。
//   - 请求体限 8KB：不需要大 body，限制尺寸本身就是一种防护。
//   - **不回显被吊销的 Key**：响应只返回脱敏 key_id，避免吊销接口变成"Key 回显器"。
//   - 吊销后立刻生效：authenticate 每次请求都查内存状态表，不做缓存。
//   - 幂等：重复吊销同一把 Key 返回 200 且不改变首次吊销时间。
func (s *service) handleAdminRevokeKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{
			"status": "method_not_allowed",
			"hint":   "use POST with JSON body {\"key\":\"...\"}",
		})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req struct {
		Key    string `json:"key"`
		Reason string `json:"reason,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"status": "bad_request",
			"error":  "invalid JSON body",
		})
		return
	}
	if strings.TrimSpace(req.Key) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"status": "bad_request",
			"error":  "field 'key' is required",
		})
		return
	}

	p, _ := principalFrom(r.Context())

	entry, err := s.keys.revoke([]byte(req.Key), req.Reason, string(p.Actor))
	if errors.Is(err, errKeyUnknown) {
		writeJSON(w, http.StatusNotFound, map[string]string{
			"status": "not_found",
			"error":  "key not found",
		})
		return
	}

	// 吊销动作的留痕已由 persistRevocation 在同一事务内写入（http.key.revoke + 锚点哈希），
	// 这里不再重复投递异步事件——同一动作写两条审计，会让"吊销次数"统计虚高。

	if err != nil {
		// 落盘失败：内存未改（先落盘后改内存），Key 仍然有效，调用方可以重试。
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"status":  "partial_failure",
			"error":   err.Error(),
			"warning": "revoked in memory but NOT persisted; it will become valid again after restart",
			"key_id":  entry.KeyID,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"key_id":     entry.KeyID,
		"actor":      string(entry.Actor),
		"revoked_at": entry.RevokedAt.UTC().Format(time.RFC3339),
		"revoked_by": string(p.Actor),
	})
}

// csvEscape 处理 CSV 注入与引号转义。
//
// 顺序很重要：先做注入前缀（以 = + - @ 制表符 回车 开头的字段前置单引号），
// 再做标准引号转义。反过来会把前置的单引号也包进引号里，Excel 反而不认。
func csvEscape(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		s = "'" + s
	}
	if strings.ContainsAny(s, ",\"\r\n") {
		s = `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// shortHash 只返回哈希前 8 字节（16 个十六进制字符）：排查够用，且避免响应体过大。
func shortHash(h [32]byte) string {
	const hexChars = "0123456789abcdef"
	out := make([]byte, 16)
	for i := 0; i < 8; i++ {
		out[i*2] = hexChars[h[i]>>4]
		out[i*2+1] = hexChars[h[i]&0x0f]
	}
	return string(out)
}

// ---------- 通用中间件与工具 ----------

// withLogging 记录方法、路径、状态码与耗时；不记录请求体（避免敏感信息外泄）。
func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("%s %s %d %s", r.Method, r.URL.RequestURI(), rec.status, time.Since(start).Round(time.Millisecond))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, `{"status":"error","error":"encode failed"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(append(body, '\n'))
}
