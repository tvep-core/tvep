// Command tamper 是一个**故意破坏数据**的演示工具：篡改一条吊销记录，用来证明
// `GET /api/v1/health?deep=1` 的吊销完整性校验真的能发现篡改。
//
// ⚠️ 用途与边界：
//   - 仅用于**安全测试验证 / 客户演示**，不要对着生产库运行；
//   - 它**绕过 HTTP 接口**直接改 bbolt 桶，模拟"有文件写权限的人偷偷改数据"；
//   - 改动前会把原始记录备份到 -backup 指定的文件，可用 -restore 还原；
//   - 必须显式加 -confirm 才会真正修改（防止手滑与脚本误触）。
//
// 为什么不在 plugins/audit-bbolt 里提供"改吊销记录"的 API：
//   ��样的 API 一旦存在，就等于给生产代码留下了篡改后门。演示工具就该待在演示的位置，
//   自己按已知 schema 直接写桶——这也更真实地模拟了攻击者的路径。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"

	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

// revokedBucket 必须与 plugins/audit-bbolt/store.go 中的桶名保持一致。
var revokedBucket = []byte("revoked_keys")

// backupFile 是篡改前的原始记录，用于 -restore。
type backupFile struct {
	DataPath string            `json:"data_path"`
	SavedAt  string            `json:"saved_at"`
	Records  map[string][]byte `json:"records"` // key(hex) → 原始 JSON
}

func main() {
	dataPath := flag.String("data", "data/audit.db", "审计库路径")
	backupPath := flag.String("backup", "data/tamper-backup.json", "篡改前的原始记录备份路径")
	listOnly := flag.Bool("list", false, "只列出吊销记录，不修改")
	restore := flag.Bool("restore", false, "从备份还原（撤销篡改）")
	confirm := flag.Bool("confirm", false, "确认执行篡改（不加此参数只做检查）")
	newReason := flag.String("reason", "TAMPERED-BY-DEMO", "篡改后的 reason 值")
	keyHash := flag.String("key-hash", "", "只篡改指定 key_hash（十六进制）；不填则按下列规则挑选")
	latest := flag.Bool("latest", true, "挑选**最新**一条（默认）；设为 false 则挑最早一条")
	requireAnchor := flag.Bool("require-anchor", true, "只挑带链上锚点（event_hash 非空）的记录；早期无锚点记录跳过")
	flag.Parse()

	if _, err := os.Stat(*dataPath); err != nil {
		fatalf("审计库不存在：%s（先用 kernelctl 生成，或跑一次吊销）", *dataPath)
	}

	db, err := bolt.Open(*dataPath, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		fatalf("打开审计库失败（可能被其他进程占用）：%v", err)
	}
	defer func() { _ = db.Close() }()

	if *listOnly {
		if err := listRevocations(db); err != nil {
			fatalf("列出吊销记录失败：%v", err)
		}
		return
	}

	if *restore {
		if err := doRestore(db, *backupPath); err != nil {
			fatalf("还原失败：%v", err)
		}
		fmt.Println("\n✅ 已还原。再跑一次深检应回到 ok:")
		fmt.Printf("   curl.exe -s \"http://127.0.0.1:8080/api/v1/health?deep=1\"\n")
		return
	}

	// 挑选目标记录：默认挑「最新一条且带锚点」。
	// 为什么默认不是第一条：早期数据可能没有 event_hash（v1 阶段写入的），
	// 篡改它只会被判为 unanchored，演示不出「内容与锚点不一致」这个最有说服力的场景。
	key, original, err := selectRevocation(db, *keyHash, *latest, *requireAnchor)
	if err != nil {
		fatalf("读取吊销记录失败：%v", err)
	}
	if key == nil {
		total, anchored := countRevocations(db)
		fatalf("没有可篡改的记录（共 %d 条，其中带锚点 %d 条）。\n"+
			"   请先吊销一把新 Key（会写入锚点）：\n"+
			"     curl.exe -s -X POST -H \"Authorization: Bearer <admin-key>\" -H \"Content-Type: application/json\" "+
			"-d '{\\\"key\\\":\\\"tk_...\\\"}' http://127.0.0.1:8080/api/v1/admin/revoke-key\n"+
			"   或用 -require-anchor=false 强行篡改无锚点记录（只会验出 unanchored）", total, anchored)
	}

	var rev auditstore.Revocation
	if err := json.Unmarshal(original, &rev); err != nil {
		fatalf("吊销记录无法解析：%v", err)
	}

	fmt.Println("将要篡改的记录：")
	fmt.Printf("  key_hash   : %s\n", rev.KeyHash)
	fmt.Printf("  revoked_by : %s\n", rev.RevokedBy)
	fmt.Printf("  event_hash : %s\n", rev.EventHash)
	fmt.Printf("  reason(旧) : %q\n", rev.Reason)
	fmt.Printf("  reason(新) : %q\n", *newReason)

	if rev.EventHash == "" {
		fmt.Println("\n⚠️ 这条记录没有链上锚点（早期数据），篡改它会被判为 unanchored；")
		fmt.Println("   要做「内容与锚点不一致」的演示，请先吊销一把新 Key。")
	}

	if !*confirm {
		fmt.Println("\n未加 -confirm，未做任何修改。确认要篡改请重跑并追加 -confirm。")
		os.Exit(2)
	}

	// 备份后写入篡改值。
	if err := saveBackup(*backupPath, *dataPath, map[string][]byte{string(key): original}); err != nil {
		fatalf("备份失败（为安全起见中止）：%v", err)
	}

	rev.Reason = *newReason
	tampered, err := json.Marshal(rev)
	if err != nil {
		fatalf("编码失败：%v", err)
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(revokedBucket)
		if b == nil {
			return fmt.Errorf("bucket %q 不存在", revokedBucket)
		}
		return b.Put(key, tampered)
	}); err != nil {
		fatalf("写入篡改值失败：%v", err)
	}

	fmt.Println("\n✅ 已篡改一条吊销记录（保留原锚点 event_hash，只改 reason）。")
	fmt.Println("   这模拟的是「有人绕过接口直接改库」。")
	fmt.Println("\n现在重新请求深检，应看到 degraded + mismatched:")
	fmt.Println(`   curl.exe -s "http://127.0.0.1:8080/api/v1/health?deep=1"`)
	fmt.Println("\n还原命令：")
	fmt.Printf("   go run ./cmd/tamper -restore -backup %s\n", *backupPath)
}

func listRevocations(db *bolt.DB) error {
	return db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(revokedBucket)
		if b == nil {
			fmt.Println("（没有 revoked_keys 桶：从未吊销过任何 Key）")
			return nil
		}
		n := 0
		if err := b.ForEach(func(k, v []byte) error {
			n++
			var rev auditstore.Revocation
			if err := json.Unmarshal(v, &rev); err != nil {
				fmt.Printf("  [%d] %x  <无法解析>\n", n, k)
				return nil
			}
			fmt.Printf("  [%d] key_hash=%s%s\n      reason=%q revoked_by=%s event_hash=%s\n",
				n, rev.KeyHash, anchorMark(rev.EventHash), rev.Reason, rev.RevokedBy, shortStr(rev.EventHash))
			return nil
		}); err != nil {
			return err
		}
		if n == 0 {
			fmt.Println("（桶存在但没有记录）")
		}
		return nil
	})
}

// anchorMark 在列表里直观标出"这条能不能演示 mismatched"。
func anchorMark(eventHash string) string {
	if eventHash == "" {
		return "  ← 无锚点（篡改只会验出 unanchored）"
	}
	return "  ← 已锚定（可验出 mismatched）"
}

// selectRevocation 按规则挑选要篡改的记录。
//
// 三条规则（优先级从高到低）：
//  1. 指定了 -key-hash：只认这一条；
//  2. -require-anchor=true（默认）：跳过 event_hash 为空的早期记录——篡改它只能验出
//     unanchored，演示不出"内容与锚点不一致"这个最有说服力的场景；
//  3. -latest=true（默认）取最新一条；false 取最早一条。
//
// 为什么"最新"是默认：吊销记录以 key_hash 为键，bbolt 按字节序排列，**不是插入序**——
// 所以"第一条"既不是最早也不是最新，纯属随机。按 revoked_at 取最大值才是真的"最新"。
func selectRevocation(db *bolt.DB, wantKeyHash string, latest, requireAnchor bool) ([]byte, []byte, error) {
	var bestKey, bestVal []byte
	var bestAt time.Time

	err := db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(revokedBucket)
		if b == nil {
			return nil
		}

		return b.ForEach(func(k, v []byte) error {
			var rev auditstore.Revocation
			if err := json.Unmarshal(v, &rev); err != nil {
				return nil // 跳过无法解析的记录
			}
			if wantKeyHash != "" && rev.KeyHash != wantKeyHash {
				return nil
			}
			if requireAnchor && rev.EventHash == "" {
				return nil
			}

			if bestKey == nil {
				bestKey = append([]byte(nil), k...)
				bestVal = append([]byte(nil), v...)
				bestAt = rev.RevokedAt
				return nil
			}

			better := rev.RevokedAt.After(bestAt) // latest=true 取更晚的
			if !latest {
				better = rev.RevokedAt.Before(bestAt)
			}
			if better {
				bestKey = append(bestKey[:0], k...)
				bestVal = append(bestVal[:0], v...)
				bestAt = rev.RevokedAt
			}
			return nil
		})
	})
	return bestKey, bestVal, err
}

// countRevocations 返回 (总数, 带锚点数)，用于"挑不到"时给人清楚的下一步提示。
func countRevocations(db *bolt.DB) (total, anchored int) {
	_ = db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(revokedBucket)
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			total++
			var rev auditstore.Revocation
			if err := json.Unmarshal(v, &rev); err == nil && rev.EventHash != "" {
				anchored++
			}
			return nil
		})
	})
	return total, anchored
}

func saveBackup(path, dataPath string, records map[string][]byte) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	bf := backupFile{
		DataPath: dataPath,
		SavedAt:  time.Now().UTC().Format(time.RFC3339),
		Records:  records,
	}
	body, err := json.MarshalIndent(bf, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o600)
}

func doRestore(db *bolt.DB, backupPath string) error {
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		return fmt.Errorf("备份文件不可读（%s）：%w", backupPath, err)
	}
	var bf backupFile
	if err := json.Unmarshal(raw, &bf); err != nil {
		return fmt.Errorf("备份文件格式错误：%w", err)
	}
	if len(bf.Records) == 0 {
		return fmt.Errorf("备份里没有记录")
	}

	return db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(revokedBucket)
		if err != nil {
			return err
		}
		for k, v := range bf.Records {
			if err := b.Put([]byte(k), v); err != nil {
				return err
			}
		}
		return nil
	})
}

func shortStr(s string) string {
	if len(s) > 16 {
		return s[:16]
	}
	return s
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "tamper: "+format+"\n", args...)
	os.Exit(1)
}
