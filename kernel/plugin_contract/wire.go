package contract

// 本文件是「进程外插件」的预留层（对应 docs/decisions.md 决策 6）。
//
// Go 原生 plugin 包在 Windows 上基本不可用、且要求插件与宿主版本严格一致，
// 商业插件大概率要以 gRPC / WASM / 子进程形态运行。为了让 v1 的三端口
// 将来能被搬到一个进程边界后面，代码必须始终遵守下面三条约束：
//
//  1. 端口参数与返回值只使用可无损 JSON 表示的类型：string / int64 / bool /
//     struct / []T / map[string]string / time.Time（按 RFC3339Nano 传输）。
//     禁止 channel、func、接口类型的参数、以及需要跨边界传递的指针语义。
//  2. error 值不跨边界。边界上只传 ErrorCode 字符串，接收方用 FromCode 还原。
//     说明文案（sentinel 的字符串内容）可以改，Code 一经发布不得改动。
//  3. 给端口加方法 = 破坏性变更 = 主版本递增 + 兼容矩阵更新（决策 3）。
//
// 本文件不引入任何依赖，也不改变 v1 的方法集合。

import (
	"errors"
	"fmt"
)

// ErrorCode 是 error 在进程边界上的稳定表示。
type ErrorCode string

// 已登记的错误码。与 contract.go 中的 sentinel 一一对应。
const (
	CodeUnknown           ErrorCode = "unknown"
	CodeUnknownCode       ErrorCode = "unknown_code"
	CodeActorNotFound     ErrorCode = "actor_not_found"
	CodeInvalidActor      ErrorCode = "invalid_actor"
	CodeCredentialInvalid ErrorCode = "credential_invalid"
	CodeInvalidQuery      ErrorCode = "invalid_query"
	CodeInvalidManifest   ErrorCode = "invalid_manifest"
	CodePermissionDenied  ErrorCode = "permission_denied"
	CodeVersionMismatch   ErrorCode = "version_mismatch"
)

// ErrUnknownCode 表示收到本地未登记的错误码（版本不匹配或实现错误）。
var ErrUnknownCode = errors.New("contract: unknown error code")

var sentinelTable = []struct {
	code ErrorCode
	err  error
}{
	{CodeActorNotFound, ErrActorNotFound},
	{CodeInvalidActor, ErrInvalidActor},
	{CodeCredentialInvalid, ErrCredentialInvalid},
	{CodeInvalidQuery, ErrInvalidQuery},
	{CodeInvalidManifest, ErrInvalidManifest},
	{CodePermissionDenied, ErrPermissionDenied},
	{CodeVersionMismatch, ErrVersionMismatch},
}

// CodeOf 把本地 error 映射为边界上的错误码。
// nil 返回空串；无法识别的错误返回 CodeUnknown —— 调用方不得据此放行。
func CodeOf(err error) ErrorCode {
	if err == nil {
		return ""
	}
	for _, entry := range sentinelTable {
		if errors.Is(err, entry.err) {
			return entry.code
		}
	}
	if errors.Is(err, ErrUnknownCode) {
		return CodeUnknownCode
	}
	return CodeUnknown
}

// FromCode 把边界上的错误码还原为本地 sentinel，便于 errors.Is 判断。
// 未登记的码返回 ErrUnknownCode，而不是构造一个"看起来能用"的错误。
func FromCode(code ErrorCode) error {
	for _, entry := range sentinelTable {
		if entry.code == code {
			return entry.err
		}
	}
	if code == CodeUnknown || code == CodeUnknownCode {
		return ErrUnknownCode
	}
	return fmt.Errorf("%w: %q", ErrUnknownCode, code)
}

// RegisteredCodes 返回全部已登记错误码，供契约测试与文档生成使用。
// 返回副本，调用方修改不影响内部表。
func RegisteredCodes() []ErrorCode {
	out := make([]ErrorCode, 0, len(sentinelTable)+2)
	out = append(out, CodeUnknown, CodeUnknownCode)
	for _, entry := range sentinelTable {
		out = append(out, entry.code)
	}
	return out
}
