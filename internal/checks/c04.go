package checks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// c04TestFile 是生成到被测插件包目录里的临时测试文件名。
// 前缀 zz_ 使其排在同目录文件之后，便于人工定位；退出前一定会删除。
const c04TestFile = "zz_tvep_conformance_c04_test.go"

// c04TestFunc 是生成测试的函数名，-run 用它精确匹配。
const c04TestFunc = "TestTVEPConformanceC04"

// CheckC04 验证 Close 幂等：连续两次 Close，第二次不得报错、不得新增审计事件。
//
// 做法（D 类）：在 --plugin 指定的插件包目录里生成一个临时 _test.go，
// 内含假内核（三端口），用事件计数判断幂等；跑完立即删除。
//
// v0.1 不做自动探测：必须显式给 --plugin，避免把宿主里的构造函数误认成插件入口。
func CheckC04(ctx context.Context, env Env) (Result, error) {
	const id, name, kind = "C04", "Close 幂等", KindDynamic
	started := nowForResult()

	if env.PluginPkg == "" {
		return Result{}, fmt.Errorf("C04: --plugin is required (e.g. --plugin ./reconcile)")
	}

	pkgName, pkgDir, pkgEvidence, resolveErr := resolvePluginPackage(ctx, env)
	if resolveErr != nil {
		return failResult(id, name, kind, resolveErr.Error(), started), nil
	}

	contractImport, impErr := contractImportPath(env.RepoPath)
	if impErr != nil {
		return failResult(id, name, kind, impErr.Error(), started), nil
	}

	testPath := filepath.Join(pkgDir, c04TestFile)
	if writeErr := os.WriteFile(testPath, []byte(c04TestSource(pkgName, contractImport)), 0o644); writeErr != nil {
		return failResult(id, name, kind, "cannot write temp test: "+writeErr.Error(), started), nil
	}
	defer func() { _ = os.Remove(testPath) }()

	// 注意：cwd 是仓库根（RunGo 固定），所以测试目标必须用插件包模式，
	// 不能写 "."——否则测的是根包，临时文件所在的插件包根本没被执行。
	stdout, stderr, runErr := env.RunGo(ctx, "test", "-count=1", "-v", "-run", c04TestFunc, env.PluginPkg)
	if runErr != nil && stdout == "" && stderr == "" {
		return failResult(id, name, kind, "go test could not start: "+runErr.Error(), started), nil
	}

	status, evidence := JudgeC04(exitCodeOf(runErr), stdout+"\n"+stderr)
	return NewResult(id, name, kind, status, fmt.Sprintf("%s [%s]", evidence, pkgEvidence), started), nil
}

// exitCodeOf 把 RunGo 的 err 还原成退出码（启动失败返回 -1）。
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "exit ") {
		if v, convErr := strconv.Atoi(strings.TrimPrefix(msg, "exit ")); convErr == nil {
			return v
		}
	}
	return -1
}

// resolvePluginPackage 返回插件包名、目录与用于证据的标识。
func resolvePluginPackage(ctx context.Context, env Env) (pkgName, pkgDir, evidence string, err error) {
	stdout, stderr, listErr := env.RunGo(ctx, "list", "-f", "{{.Name}}|{{.Dir}}", env.PluginPkg)
	if listErr != nil {
		return "", "", "", fmt.Errorf("go list %s: %v: %s", env.PluginPkg, listErr, firstLine(stderr))
	}
	parts := strings.Split(strings.TrimSpace(strings.Split(stdout, "\n")[0]), "|")
	if len(parts) != 2 {
		return "", "", "", fmt.Errorf("unexpected go list output for %s: %q", env.PluginPkg, strings.TrimSpace(stdout))
	}
	return parts[0], parts[1], "pkg " + env.PluginPkg + " (name " + parts[0] + ")", nil
}

// JudgeC04 把 go test 的退出码与输出判定为 pass/fail（纯函数，便于单测）。
//
// 通过条件：退出码 0，且能读到 BEFORE/MID/AFTER 三个计数，且 MID == AFTER。
// 只认标记行，不从 PASS 字样推断——避免"测试通过但根本没跑到断言"。
func JudgeC04(exitCode int, output string) (status string, evidence string) {
	before, okBefore := markerValue(output, "TVEPC04_BEFORE=")
	mid, okMid := markerValue(output, "TVEPC04_MID=")
	after, okAfter := markerValue(output, "TVEPC04_AFTER=")

	if exitCode == 0 && okBefore && okMid && okAfter && after == mid {
		return StatusPass, fmt.Sprintf("second Close returned nil; audit events unchanged (before=%d mid=%d after=%d)", before, mid, after)
	}
	if exitCode != 0 {
		return StatusFail, "go test exit " + strconv.Itoa(exitCode) + ": " + firstLine(output)
	}
	if !okBefore || !okMid || !okAfter {
		return StatusFail, "test markers missing (test did not reach the assertions)"
	}
	return StatusFail, fmt.Sprintf("not idempotent: audit events grew on second Close (mid=%d after=%d)", mid, after)
}

// markerValue 读取形如 PREFIX=<int> 的标记。
func markerValue(output, marker string) (int, bool) {
	idx := strings.Index(output, marker)
	if idx < 0 {
		return 0, false
	}
	rest := output[idx+len(marker):]
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	v, err := strconv.Atoi(rest[:end])
	if err != nil {
		return 0, false
	}
	return v, true
}

// contractImportPath 从被测仓库 go.mod 推导契约包导入路径。
func contractImportPath(repoPath string) (string, error) {
	data, err := os.ReadFile(filepath.Join(repoPath, "go.mod"))
	if err != nil {
		return DefaultContractImport, nil // 读不到时回落，由 go build 报真正原因
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "require ") && !strings.Contains(line, "/tvep ") {
			continue
		}
		for _, f := range strings.Fields(line) {
			if strings.HasSuffix(f, "/tvep") {
				return f + "/kernel/plugin_contract", nil
			}
		}
	}
	return DefaultContractImport, nil
}

// c04TestSource 生成临时测试源码：假内核 + 两次 Close + 计数标记。
func c04TestSource(pkgName, contractImport string) string {
	return `package ` + pkgName + `

// 本文件由 tvep-conformance 生成，运行后自动删除。

import (
	"context"
	"testing"

	contract "` + contractImport + `"
)

type confAudit struct{ n int }

func (a *confAudit) Append(ctx context.Context, e contract.AuditEvent) error {
	a.n++
	return nil
}

type confIdentity struct{}

func (confIdentity) Resolve(ctx context.Context, id contract.ActorID) (contract.Actor, error) {
	return contract.Actor{ID: id}, nil
}

func (confIdentity) OwnerOf(ctx context.Context, id contract.ActorID) (contract.Actor, error) {
	return contract.Actor{ID: id}, nil
}

func (confIdentity) Verify(ctx context.Context, credential []byte) (contract.Actor, error) {
	return contract.Actor{ID: "conformance"}, nil
}

type confMetering struct{}

func (confMetering) Usage(ctx context.Context, q contract.UsageQuery) (contract.UsageRecord, error) {
	return contract.UsageRecord{}, nil
}

func (confMetering) Consumptions(ctx context.Context, q contract.ConsumptionQuery) ([]contract.Consumption, error) {
	return nil, nil
}

type confKernel struct{ audit *confAudit }

func (k confKernel) Identity() contract.IdentityPort { return confIdentity{} }
func (k confKernel) Metering() contract.MeteringPort { return confMetering{} }
func (k confKernel) Audit() contract.AuditPort       { return k.audit }

func ` + c04TestFunc + `(t *testing.T) {
	p, err := New()
	if err != nil {
		t.Fatalf("New() returned error: %v", err)
	}
	audit := &confAudit{}
	ctx := context.Background()

	if initErr := p.Init(ctx, confKernel{audit: audit}); initErr != nil {
		t.Fatalf("Init() returned error: %v", initErr)
	}
	before := audit.n

	if closeErr := p.Close(ctx); closeErr != nil {
		t.Fatalf("first Close() returned error: %v", closeErr)
	}
	mid := audit.n

	if closeErr := p.Close(ctx); closeErr != nil {
		t.Fatalf("second Close() returned error, not idempotent: %v", closeErr)
	}
	after := audit.n

	t.Logf("TVEPC04_BEFORE=%d", before)
	t.Logf("TVEPC04_MID=%d", mid)
	t.Logf("TVEPC04_AFTER=%d", after)
}
`
}
