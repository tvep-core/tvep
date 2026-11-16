// Package auditbbolt 是审计日志的**持久化存储适配器**。
//
// 它实现 contract.AuditPort（只追加），并额外提供内核侧才需要的读与校验能力：
// Entries / Verify / Height / Close。插件只能拿到 Append，读与校验留在内核侧。
//
// 选型：go.etcd.io/bbolt —— 纯 Go、单文件、无 CGO、无后台线程。
// 之所以不用 SQLite：审计日志是纯追加 + 哈希链，不需要 SQL；而 modernc.org/sqlite
// 会引入数十个间接依赖，扩大政企交付的供应链审计面。
//
// 持久化语义：
//   - 每条事件在**同一个事务**里写入 entries 与 meta.last_hash，避免「事件写进去、链头没更新」；
//   - bbolt 默认每次提交 fsync，进程崩溃后要么整条事件在，要么整条不在；
//   - 哈希算法复用 kernel/audit.ChainHash，与内存实现完全一致。
package auditbbolt

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/audit"
	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

// ErrClosed 表示存储已关闭。
var ErrClosed = errors.New("auditbbolt: store closed")

var (
	metaBucket    = []byte("meta")
	entryBucket   = []byte("entries")
	revokedBucket = []byte("revoked_keys")
	keyLastHash   = []byte("last_hash")
)

// Revocation 是一条凭证吊销记录。
//
// 为什么放进审计库而不是独立 JSON 文件（2026-11-12 决策）：
//   - 独立文件被误删 = 所有被吊销的 Key 集体复活，是运维炸弹；
//   - 与审计事件同库后，吊销记录可以和 http.key.revoke 事件一起被备份、被同一套流程保护；
//   - 后续可把吊销摘要写入审计事件，使吊销列表获得"可校验"的性质
//     （当前仍未上哈希链，见 docs/decisions.md）。
type Revocation struct {
	KeyHash   string    `json:"key_hash"`
	Actor     string    `json:"actor,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	RevokedBy string    `json:"revoked_by,omitempty"`
	RevokedAt time.Time `json:"revoked_at"`
	// EventHash 是锚定的 http.key.revoke 事件哈希（十六进制）。
	// 有了它，吊销记录就能和哈希链对上：改一条吊销记录会与事件内容不一致，从而被验出。
	// 早期记录可能为空（Unanchored），VerifyRevocations 会把它们单独统计。
	EventHash string `json:"event_hash,omitempty"`
}

// PutRevocationAnchored 在**同一个事务**内：追加 http.key.revoke 事件 + 写入吊销记录。
//
// 为什么必须同事务：如果先写吊销、再写事件，中间失败就会出现"吊销记录没有锚点"；
// 反过来则会出现"事件说吊销了、吊销表里没有"。同事务保证两者要么都在、要么都不在。
func (s *Store) PutRevocationAnchored(ctx context.Context, rev Revocation, e contract.AuditEvent) error {
	if rev.KeyHash == "" {
		return errors.New("auditbbolt: empty key hash")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if rev.RevokedAt.IsZero() {
		rev.RevokedAt = time.Now().UTC()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return ErrClosed
	}

	return s.db.Update(func(tx *bolt.Tx) error {
		sum, err := s.appendInTx(tx, e)
		if err != nil {
			return err
		}
		rev.EventHash = hex.EncodeToString(sum[:])

		b, err := tx.CreateBucketIfNotExists(revokedBucket)
		if err != nil {
			return err
		}
		payload, err := json.Marshal(rev)
		if err != nil {
			return err
		}
		return b.Put([]byte(rev.KeyHash), payload)
	})
}

// RevocationReport 是吊销列表与哈希链的比对结果。
type RevocationReport struct {
	Total         int      `json:"total"`
	Anchored      int      `json:"anchored"`
	Unanchored    int      `json:"unanchored"`     // 无 EventHash（早期数据）
	MissingAnchor int      `json:"missing_anchor"` // EventHash 指向的事件不存在
	Mismatched    int      `json:"mismatched"`     // 事件内容与吊销记录不一致（被改过）
	OK            bool     `json:"ok"`
	Problems      []string `json:"problems,omitempty"` // 最多列 10 条
}

// VerifyRevocations 逐条比对吊销记录与哈希链，发现篡改即报告。
//
// 能发现什么：① 吊销记录被手工改成指向不存在的事件；② 吊销记录内容（reason/key_hash）被改
// 而锚点事件没变；③ 有人绕过接口直接往桶里塞一条没有锚点的吊销记录。
// 不能发现什么：有人把**整条链**连同吊销记录一起重写（那需要重算全链哈希，
// 但 ChainHash 是公开算法——所以本机制防的是"局部篡改"，不是"伪造历史"。
// 真正抗伪造需要签名或外部锚定，见 docs/decisions.md）。
func (s *Store) VerifyRevocations() (RevocationReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rep := RevocationReport{OK: true}
	if s.db == nil {
		return rep, ErrClosed
	}

	err := s.db.View(func(tx *bolt.Tx) error {
		rb := tx.Bucket(revokedBucket)
		if rb == nil {
			return nil // 从未吊销过任何 Key
		}

		// 先建 事件哈希 → 事件 的索引（条目量级与审计链相同，O(n) 扫描一次）。
		index := make(map[string]contract.AuditEvent, s.count)
		if eb := tx.Bucket(entryBucket); eb != nil {
			if err := eb.ForEach(func(_, v []byte) error {
				var rec record
				if err := json.Unmarshal(v, &rec); err != nil {
					return nil // 跳过损坏条目
				}
				index[rec.Hash] = rec.Event
				return nil
			}); err != nil {
				return err
			}
		}

		addProblem := func(msg string) {
			rep.OK = false
			if len(rep.Problems) < 10 {
				rep.Problems = append(rep.Problems, msg)
			}
		}

		return rb.ForEach(func(k, v []byte) error {
			rep.Total++

			var rev Revocation
			if err := json.Unmarshal(v, &rev); err != nil {
				addProblem(fmt.Sprintf("revocation %s: unreadable record", shortHex(k)))
				return nil
			}
			if rev.KeyHash == "" {
				rev.KeyHash = string(k)
			}

			if rev.EventHash == "" {
				rep.Unanchored++
				addProblem(fmt.Sprintf("revocation %s: no chain anchor (written by an old/unknown path)", shortHex(k)))
				return nil
			}

			ev, ok := index[rev.EventHash]
			if !ok {
				rep.MissingAnchor++
				addProblem(fmt.Sprintf("revocation %s: anchor event %s not found in chain", shortHex(k), short(rev.EventHash)))
				return nil
			}

			// 内容一致性：事件里的 key_hash / reason 必须与吊销记录一致。
			if ev.Detail["key_hash"] != rev.KeyHash || (rev.Reason != "" && ev.Detail["reason"] != rev.Reason) {
				rep.Mismatched++
				addProblem(fmt.Sprintf("revocation %s: record contradicts anchor event %s", shortHex(k), short(rev.EventHash)))
				return nil
			}

			rep.Anchored++
			return nil
		})
	})
	if err != nil {
		return rep, err
	}
	return rep, nil
}

// short 截断十六进制摘要串，便于报告可读（不参与任何比较）。
func short(s string) string {
	if len(s) > 16 {
		return s[:16]
	}
	return s
}

func shortHex(b []byte) string {
	if len(b) > 4 {
		b = b[:4]
	}
	return hex.EncodeToString(b)
}

// PutRevocation 写入一条吊销记录（键 = key_hash 十六进制串）。重复写同一把 Key 会覆盖。
func (s *Store) PutRevocation(rev Revocation) error {
	if rev.KeyHash == "" {
		return errors.New("auditbbolt: empty key hash")
	}
	if rev.RevokedAt.IsZero() {
		rev.RevokedAt = time.Now().UTC()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return ErrClosed
	}

	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(revokedBucket)
		if err != nil {
			return err
		}
		payload, err := json.Marshal(rev)
		if err != nil {
			return err
		}
		return b.Put([]byte(rev.KeyHash), payload)
	})
}

// LoadRevocations 返回全部吊销记录，供服务启动时回放到内存状态表。
func (s *Store) LoadRevocations() ([]Revocation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, ErrClosed
	}

	out := make([]Revocation, 0, 8)
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(revokedBucket)
		if b == nil {
			return nil // 桶不存在 = 从未吊销过任何 Key
		}
		return b.ForEach(func(k, v []byte) error {
			var r Revocation
			if err := json.Unmarshal(v, &r); err != nil {
				return nil // 跳过损坏记录，不让一条坏数据阻断启动
			}
			if r.KeyHash == "" {
				r.KeyHash = string(k)
			}
			out = append(out, r)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// record 是落盘格式。哈希用十六进制串，避免 JSON 里出现 32 个数字的数组。
type record struct {
	Seq   uint64              `json:"seq"`
	Prev  string              `json:"prev"`
	Hash  string              `json:"hash"`
	Event contract.AuditEvent `json:"event"`
}

// Store 是 bbolt 支撑的审计存储。
type Store struct {
	mu    sync.Mutex
	db    *bolt.DB
	path  string
	last  [32]byte
	count int
}

var _ contract.AuditPort = (*Store)(nil)

// Open 打开（或创建）审计库。父目录不存在时自动创建。
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("auditbbolt: empty path")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("auditbbolt: 创建数据目录失败：%w", err)
		}
	}

	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, fmt.Errorf("auditbbolt: 打开 %s 失败：%w", path, err)
	}

	s := &Store{db: db, path: path}
	if err := s.loadMeta(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// OpenReadOnly 以只读模式打开审计库，供常驻服务（如 HTTP 健康检查）短时读取。
//
// 为什么需要单独一个入口：
//   - bbolt 写模式持有**独占锁**，一个常驻进程长期持有会让 kernelctl 无法写入、
//     冷备脚本无法取得独占句柄；
//   - 只读模式使用**共享锁**：多个读进程可以并存，只在真正读的瞬间阻塞写者。
//
// 使用约定：**按需打开、用完立刻 Close**，不要长期持有；否则写者会被饿死。
// 尚未实现的优化：Height() 目前仍是 O(n) 遍历计数（见 loadMeta），
// 事件量大时应改用 bucket.Sequence() 或把计数写进 meta。
func OpenReadOnly(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("auditbbolt: empty path")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("auditbbolt: 审计库不可读 %s：%w", path, err)
	}

	db, err := bolt.Open(path, 0o600, &bolt.Options{
		ReadOnly: true,
		Timeout:  time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("auditbbolt: 只读打开 %s 失败：%w", path, err)
	}

	s := &Store{db: db, path: path}
	if err := s.loadMeta(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Path 返回存储文件路径。
func (s *Store) Path() string { return s.path }

// loadMeta 恢复链头与事件计数，保证重启后追加仍然连续。
func (s *Store) loadMeta() error {
	return s.db.View(func(tx *bolt.Tx) error {
		if mb := tx.Bucket(metaBucket); mb != nil {
			if v := mb.Get(keyLastHash); len(v) == 32 {
				copy(s.last[:], v)
			}
		}
		if eb := tx.Bucket(entryBucket); eb != nil {
			n := 0
			if err := eb.ForEach(func(_, _ []byte) error { n++; return nil }); err != nil {
				return fmt.Errorf("auditbbolt: 统计条目失败：%w", err)
			}
			s.count = n
		}
		return nil
	})
}

// Append 见 contract.AuditPort。校验、补全 ID/时间、计算哈希、写入，全在一个事务内完成。
func (s *Store) Append(ctx context.Context, e contract.AuditEvent) error {
	_, err := s.appendEvent(ctx, e)
	return err
}

// appendEvent 与 Append 相同，但返回本次事件的链上哈希（吊销锚定需要它）。
func (s *Store) appendEvent(ctx context.Context, e contract.AuditEvent) ([32]byte, error) {
	if e.Stage == "" || e.Action == "" || e.Outcome == "" {
		return [32]byte{}, audit.ErrInvalidEvent
	}
	if err := ctx.Err(); err != nil {
		return [32]byte{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return [32]byte{}, ErrClosed
	}

	var out [32]byte
	err := s.db.Update(func(tx *bolt.Tx) error {
		sum, err := s.appendInTx(tx, e)
		if err != nil {
			return err
		}
		out = sum
		return nil
	})
	return out, err
}

// appendInTx 在给定事务内追加一条事件，返回其链上哈希。
// 调用方必须持有 s.mu（它会计入 s.last / s.count）。
func (s *Store) appendInTx(tx *bolt.Tx, e contract.AuditEvent) ([32]byte, error) {
	eb, err := tx.CreateBucketIfNotExists(entryBucket)
	if err != nil {
		return [32]byte{}, err
	}
	mb, err := tx.CreateBucketIfNotExists(metaBucket)
	if err != nil {
		return [32]byte{}, err
	}

	seq, err := eb.NextSequence()
	if err != nil {
		return [32]byte{}, err
	}
	if e.ID == "" {
		e.ID = fmt.Sprintf("audit-%08d", seq)
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}

	prev := s.last
	sum := audit.ChainHash(prev, e)

	payload, err := json.Marshal(record{
		Seq:   seq,
		Prev:  hex.EncodeToString(prev[:]),
		Hash:  hex.EncodeToString(sum[:]),
		Event: e,
	})
	if err != nil {
		return [32]byte{}, fmt.Errorf("auditbbolt: 编码事件失败：%w", err)
	}

	key := make([]byte, 8)
	binary.BigEndian.PutUint64(key, seq)
	if err := eb.Put(key, payload); err != nil {
		return [32]byte{}, err
	}
	if err := mb.Put(keyLastHash, sum[:]); err != nil {
		return [32]byte{}, err
	}

	s.last = sum
	s.count++
	return sum, nil
}

// Height 返回已持久化的事件条数。
func (s *Store) Height() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count
}

// Entries 返回全部事件（按写入顺序）。仅内核侧可用，插件拿不到。
func (s *Store) Entries() ([]audit.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, ErrClosed
	}

	out := make([]audit.Entry, 0, s.count)
	err := s.db.View(func(tx *bolt.Tx) error {
		eb := tx.Bucket(entryBucket)
		if eb == nil {
			return nil
		}
		return eb.ForEach(func(_, v []byte) error {
			var rec record
			if err := json.Unmarshal(v, &rec); err != nil {
				return fmt.Errorf("auditbbolt: 解码事件失败：%w", err)
			}
			prevBytes, err := hex.DecodeString(rec.Prev)
			if err != nil {
				return fmt.Errorf("auditbbolt: 解析 prev 失败：%w", err)
			}
			hashBytes, err := hex.DecodeString(rec.Hash)
			if err != nil {
				return fmt.Errorf("auditbbolt: 解析 hash 失败：%w", err)
			}

			var entry audit.Entry
			entry.Event = rec.Event
			copy(entry.Prev[:], prevBytes)
			copy(entry.Hash[:], hashBytes)
			out = append(out, entry)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Verify 重算整条链。重启后调用它，就是「数据还在且没被改过」的证明。
func (s *Store) Verify() error {
	entries, err := s.Entries()
	if err != nil {
		return err
	}
	var prev [32]byte
	for i, entry := range entries {
		if entry.Prev != prev {
			return fmt.Errorf("auditbbolt: 第 %d 条 prev 不匹配（链断裂）", i+1)
		}
		if got := audit.ChainHash(prev, entry.Event); got != entry.Hash {
			return fmt.Errorf("auditbbolt: 第 %d 条哈希不匹配（疑似篡改）", i+1)
		}
		prev = entry.Hash
	}
	return nil
}

// Close 关闭数据库。幂等。
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}
