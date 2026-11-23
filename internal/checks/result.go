package checks

import "time"

// Result 是单项检查的结果，字段顺序即 JSON 字段顺序，勿随意调整。
type Result struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	Evidence   string `json:"evidence"`
	DurationMS int64  `json:"duration_ms"`
}

// Summary 是状态计数。
type Summary struct {
	Pass   int `json:"pass"`
	Fail   int `json:"fail"`
	Skip   int `json:"skip"`
	Manual int `json:"manual"`
}

// Report 是对外输出契约。字段顺序与规格一致（plugin 位于 repo 之后）。
type Report struct {
	Tool            string   `json:"tool"`
	ToolVersion     string   `json:"tool_version"`
	ContractVersion string   `json:"contract_version"`
	Repo            string   `json:"repo"`
	Plugin          string   `json:"plugin"`
	Commit          string   `json:"commit"`
	StartedAt       string   `json:"started_at"`
	Items           []Result `json:"items"`
	Summary         Summary  `json:"summary"`
	Verdict         string   `json:"verdict"`
}

// 判定只有三种：任一 fail 即 fail；否则有 manual 即 manual；否则 pass。
const (
	VerdictPass   = "pass"
	VerdictFail   = "fail"
	VerdictManual = "manual"
)

// NewResult 构造结果并记录耗时。
func NewResult(id, name, kind, status, evidence string, started time.Time) Result {
	return Result{
		ID:         id,
		Name:       name,
		Kind:       kind,
		Status:     status,
		Evidence:   evidence,
		DurationMS: time.Since(started).Milliseconds(),
	}
}

// nowForResult 取起点时间，供 passResult / failResult 计算耗时。
func nowForResult() time.Time { return time.Now() }

// passResult 构造一条 pass 结果。
func passResult(id, name, kind, evidence string, started time.Time) Result {
	return NewResult(id, name, kind, StatusPass, evidence, started)
}

// failResult 构造一条 fail 结果。
func failResult(id, name, kind, evidence string, started time.Time) Result {
	return NewResult(id, name, kind, StatusFail, evidence, started)
}

// Summarize 统计各状态数量。
func Summarize(items []Result) Summary {
	var s Summary
	for _, it := range items {
		switch it.Status {
		case StatusPass:
			s.Pass++
		case StatusFail:
			s.Fail++
		case StatusSkip:
			s.Skip++
		case StatusManual:
			s.Manual++
		}
	}
	return s
}

// Verdict 依据 summary 给出总判定。
func Verdict(s Summary) string {
	if s.Fail > 0 {
		return VerdictFail
	}
	if s.Manual > 0 {
		return VerdictManual
	}
	return VerdictPass
}

// ExitCode 把 verdict 映射为进程退出码：
// 0 = 全通过；1 = 有 fail；3 = 无 fail 但存在 manual；2 由调用方用于工具错误。
func ExitCode(verdict string) int {
	switch verdict {
	case VerdictPass:
		return 0
	case VerdictManual:
		return 3
	default:
		return 1
	}
}
