package main

// 本文件是《阿娇的一天》演示用的**最小内核模拟层**，不是 TVEP 内核本体。
//
// 三条边界必须说清（代码里也标了 MOCK）：
//   1. PUF 是**模拟的**：用固定密钥 + SHA-256 冒充设备指纹。项目没有实现 TPM/HSM 度量，
//      也没有远程证明（见 docs/faq.md Q3）。任何对外材料不得据此声称"硬件信任根"。
//   2. 签名是**模拟的**：SHA-256(key ‖ hash)，不是非对称签名，任何人都能伪造。
//      真实验签方案未实现（决策 5 相关待办）。
//   3. 凭证"上链"指写入本地 bbolt 审计库（只追加 + 哈希链），**不是公链**，
//      不发行任何通证（合规红线：词元仅为计费计量单位）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	auditstore "gitee.com/shenzhen-renaijiao-network_0/tvep/plugins/audit-bbolt"
)

const (
	domainDigital  = "DIGITAL_DOMAIN"
	domainPhysical = "PHYSICAL_DOMAIN"
	domainOps      = "OPERATION_CHAIN"
	domainClaim    = "INFRINGEMENT_CLAIM"
	domainEvidence = "JUDICIAL_EVIDENCE"
)

// credential 是内核签发的一条链式凭证。
type credential struct {
	Seq       int               `json:"seq"`
	Domain    string            `json:"domain"`
	Subject   string            `json:"subject_did"`
	Device    string            `json:"device_puf"`
	PrevHash  string            `json:"prev_hash"`
	Hash      string            `json:"hash"`
	Signature string            `json:"signature"` // [MOCK] 非真实签名
	Payload   map[string]string `json:"payload"`
	IssuedAt  string            `json:"issued_at"`
}

// mockKernel 负责：接收动作 → 调 mock PUF → 生成链式哈希 → 签名 → 落审计库。
type mockKernel struct {
	reg  *deviceRegistry
	aud  *auditstore.Store
	last [32]byte
	seq  int

	issued []credential
}

func newMockKernel(dataPath string) (*mockKernel, error) {
	store, err := auditstore.Open(dataPath)
	if err != nil {
		return nil, err
	}
	return &mockKernel{reg: newDeviceRegistry(), aud: store}, nil
}

func (k *mockKernel) Close() error { return k.aud.Close() }

// issue 生成一条凭证：hash = SHA256(prev_hash ‖ domain ‖ subject ‖ device ‖ payloadJSON)。
// 链式拼接的意义：漏发或篡改任意一条，后续所有 prev_hash 都对不上。
func (k *mockKernel) issue(ctx context.Context, stage contract.AuditStage, domain, subject, device string, payload map[string]string) (credential, error) {
	if payload == nil {
		payload = map[string]string{}
	}
	// encoding/json 对 map 键排序，保证同一输入得到同一字节序列
	raw, err := json.Marshal(payload)
	if err != nil {
		return credential{}, err
	}

	h := sha256.New()
	h.Write(k.last[:])
	h.Write([]byte(domain))
	h.Write([]byte{0})
	h.Write([]byte(subject))
	h.Write([]byte{0})
	h.Write([]byte(device))
	h.Write([]byte{0})
	h.Write(raw)
	sum := h.Sum(nil)

	var cur [32]byte
	copy(cur[:], sum)

	cred := credential{
		Seq:       k.seq + 1,
		Domain:    domain,
		Subject:   subject,
		Device:    device,
		PrevHash:  hex.EncodeToString(k.last[:]),
		Hash:      hex.EncodeToString(cur[:]),
		Signature: mockSign(cur),
		Payload:   payload,
		IssuedAt:  time.Now().UTC().Format(time.RFC3339),
	}

	if err := k.aud.Append(ctx, contract.AuditEvent{
		Stage:      stage,
		Action:     "credential.issue",
		ActorID:    contract.ActorID(subject),
		Subject:    cred.Hash,
		Outcome:    "ok",
		ReasonCode: domain,
		Detail: map[string]string{
			"domain": domain,
			"device": device,
			"seq":    fmt.Sprintf("%d", cred.Seq),
		},
	}); err != nil {
		return credential{}, err
	}

	k.last = cur
	k.seq++
	k.issued = append(k.issued, cred)
	return cred, nil
}

// verifyChain 校验已签发凭证的首尾相连。返回第一个断点位置。
func (k *mockKernel) verifyChain() error {
	var prev [32]byte
	for i, c := range k.issued {
		if c.Seq != i+1 {
			return fmt.Errorf("第 %d 条凭证序号错乱：%d", i+1, c.Seq)
		}
		if c.PrevHash != hex.EncodeToString(prev[:]) {
			return fmt.Errorf("第 %d 条凭证 prev_hash 断裂", i+1)
		}
		prev = mustDecode32(c.Hash)
	}
	return nil
}

// verifyRange 校验凭证切片 [from, to) 内部首尾相连（场景三用）。
func verifyRange(creds []credential, from, to int) error {
	if from < 0 || to > len(creds) || from >= to {
		return fmt.Errorf("非法区间 [%d,%d)", from, to)
	}
	for i := from + 1; i < to; i++ {
		if creds[i].PrevHash != creds[i-1].Hash {
			return fmt.Errorf("第 %d 条与第 %d 条之间断链", i, i+1)
		}
	}
	return nil
}

func mustDecode32(s string) [32]byte {
	var out [32]byte
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		return out
	}
	copy(out[:], b)
	return out
}

// mockSign 是 [MOCK] 签名：真实项目必须换成非对称签名（内核私钥签、外部公钥验）。
func mockSign(h [32]byte) string {
	s := sha256.Sum256(append([]byte("tvep-mock-kernel-key|"), h[:]...))
	return hex.EncodeToString(s[:])
}

// zeroHash 返回全零哈希（链首的 prev_hash）。
func zeroHash() string { return strings.Repeat("0", 64) }

// ---------- 设备与 PUF（模拟） ----------

type deviceRegistry struct {
	devices map[string][]byte // PUF ID -> 模拟密钥
}

func newDeviceRegistry() *deviceRegistry {
	return &deviceRegistry{devices: map[string][]byte{
		"PUF-AJIAO-01":  []byte("secret-ajiao-01"),
		"PUF-ROBOT-02":  []byte("secret-robot-02"),
		"PUF-HACKER-99": []byte("secret-hacker-99"),
	}}
}

func (r *deviceRegistry) Known(id string) bool {
	_, ok := r.devices[id]
	return ok
}

// Measure 是 [MOCK] PUF：真实 PUF 由硅片物理特性输出不可克隆响应，此处用密钥 + 摘要代替。
func (r *deviceRegistry) Measure(id string, data []byte) (string, error) {
	secret, ok := r.devices[id]
	if !ok {
		return "", fmt.Errorf("未知设备 PUF：%s", id)
	}
	h := sha256.New()
	h.Write(secret)
	h.Write([]byte{0})
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---------- 错误类型 ----------

// AuthorizationDeniedError 是没有授权凭证时的拒绝错误（场景五断言用）。
type AuthorizationDeniedError struct {
	OwnerDID     string
	RequesterDID string
	Reason       string
}

func (e *AuthorizationDeniedError) Error() string {
	return fmt.Sprintf("授权被拒：%s 未获得 %s 的授权（%s）", e.RequesterDID, e.OwnerDID, e.Reason)
}

// ForbiddenError 对应 HTTP 403，CLI 环境下以错误码表达。
type ForbiddenError struct {
	Code   int
	Reason string
}

func (e *ForbiddenError) Error() string {
	return fmt.Sprintf("HTTP %d Forbidden：%s", e.Code, e.Reason)
}
