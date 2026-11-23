package checks

import (
	"os"
	"path/filepath"
	"testing"
)

// writeFile 在临时目录里写文件（自动建父目录）。
func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// TestIsLibraryPackage 覆盖 C00 的包名判定：main 不算库。
func TestIsLibraryPackage(t *testing.T) {
	cases := map[string]bool{
		"reconcile": true,
		"plugin":    true,
		"main":      false,
		"":          false,
		"  main  ":  false,
	}
	for name, want := range cases {
		if got := IsLibraryPackage(name); got != want {
			t.Errorf("IsLibraryPackage(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestDocHasNewFunc 覆盖 C00 的导出判定：只认 func New( 签名行。
func TestDocHasNewFunc(t *testing.T) {
	withNew := "package reconcile // import \"example/reconcile\"\n\nfunc New() (*Plugin, error)\n"
	withoutNew := "package reconcile // import \"example/reconcile\"\n\nfunc newPlugin() (*Plugin, error)\n"

	if !DocHasNewFunc(withNew) {
		t.Error("DocHasNewFunc(withNew) = false, want true")
	}
	if DocHasNewFunc(withoutNew) {
		t.Error("DocHasNewFunc(withoutNew) = true, want false (lowercase newPlugin is not exported)")
	}
	if DocHasNewFunc("") {
		t.Error("DocHasNewFunc(empty) = true, want false")
	}
	if got := shortSignature(withNew); got != "func New() (*Plugin, error)" {
		t.Errorf("shortSignature = %q", got)
	}
}

// TestRegistryOrder C00 必须排在 C01 之前：先证明可被 import，再证明实现契约。
func TestRegistryOrder(t *testing.T) {
	specs := Registry()
	if len(specs) == 0 {
		t.Fatal("registry is empty")
	}
	if specs[0].ID != "C00" {
		t.Fatalf("first spec = %s, want C00", specs[0].ID)
	}
	seenC00 := false
	for _, s := range specs {
		if s.ID == "C00" {
			seenC00 = true
			continue
		}
		if s.ID == "C01" && !seenC00 {
			t.Fatal("C01 appears before C00")
		}
	}
	if _, ok := Impls()["C00"]; !ok {
		t.Fatal("C00 is registered but has no implementation")
	}
}

// TestFindPluginAssert 覆盖 C01 的判定逻辑：命中、别名、排除测试文件。
func TestFindPluginAssert(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "plugin.go", "package demo\n\nvar _ contract.Plugin = (*Plugin)(nil)\n")
	writeFile(t, root, "alias.go", "package demo\n\nvar _ plugin_contract.Plugin = (*Other)(nil)\n")
	writeFile(t, root, "skip_test.go", "package demo\n\nvar _ contract.Plugin = (*InTest)(nil)\n")
	writeFile(t, root, "unrelated.go", "package demo\n\nvar _ contract.Kernel = (*K)(nil)\n")

	hits, err := findPluginAssert(root)
	if err != nil {
		t.Fatalf("findPluginAssert: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("want 2 hits (test file excluded), got %d: %v", len(hits), hits)
	}
	// 排序稳定：alias.go 在 plugin.go 之前
	if hits[0] != "alias.go:3" || hits[1] != "plugin.go:3" {
		t.Fatalf("unexpected hits: %v", hits)
	}
}

// TestFindPluginAssertNone 验证"没有任何断言"时返回空，而不是误报。
func TestFindPluginAssertNone(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", "package main\n\nfunc main() {}\n")

	hits, err := findPluginAssert(root)
	if err != nil {
		t.Fatalf("findPluginAssert: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("want no hits, got %v", hits)
	}
}

// TestJudgeC04 覆盖 C04 的判定：幂等通过、事件增长失败、未跑到断言失败。
func TestJudgeC04(t *testing.T) {
	out := func(before, mid, after int) string {
		return "=== RUN TestTVEPConformanceC04\n" +
			"    zz_tvep_conformance_c04_test.go:10: TVEPC04_BEFORE=" + itoa(before) + "\n" +
			"    zz_tvep_conformance_c04_test.go:11: TVEPC04_MID=" + itoa(mid) + "\n" +
			"    zz_tvep_conformance_c04_test.go:12: TVEPC04_AFTER=" + itoa(after) + "\n" +
			"--- PASS: TestTVEPConformanceC04 (0.00s)\n"
	}

	cases := []struct {
		name     string
		exit     int
		output   string
		wantStat string
	}{
		{"idempotent", 0, out(1, 2, 2), StatusPass},
		{"events grew", 0, out(1, 2, 3), StatusFail},
		{"test failed", 1, out(1, 2, 2) + "FAIL\n", StatusFail},
		{"markers missing", 0, "--- PASS: TestTVEPConformanceC04 (0.00s)\n", StatusFail},
	}

	for _, tc := range cases {
		status, evidence := JudgeC04(tc.exit, tc.output)
		if status != tc.wantStat {
			t.Errorf("%s: status = %s, want %s (evidence: %s)", tc.name, status, tc.wantStat, evidence)
		}
		if evidence == "" {
			t.Errorf("%s: evidence must not be empty", tc.name)
		}
	}
}

// TestForbiddenDeps 覆盖 C06 的过滤逻辑：命中、未命中、去重与排序。
func TestForbiddenDeps(t *testing.T) {
	deps := []string{
		"context",
		"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract",
		"gitee.com/shenzhen-renaijiao-network_0/tvep/sdk",
		"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/metering",
		"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/audit",
		"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/metering",
	}

	hits := ForbiddenDeps(deps)
	if len(hits) != 2 {
		t.Fatalf("want 2 forbidden hits, got %d: %v", len(hits), hits)
	}
	if hits[0] != "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/audit" {
		t.Errorf("hits must be sorted: %v", hits)
	}
	if hits[1] != "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/metering" {
		t.Errorf("unexpected second hit: %v", hits)
	}
}

// TestForbiddenDepsAllowsContract 契约包与 sdk 必须放行。
func TestForbiddenDepsAllowsContract(t *testing.T) {
	deps := []string{
		"gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract",
		"gitee.com/shenzhen-renaijiao-network_0/tvep/sdk",
	}
	if hits := ForbiddenDeps(deps); len(hits) != 0 {
		t.Fatalf("contract/sdk must be allowed, got %v", hits)
	}
}

// TestIsForbiddenImport 锁定 C06 的边界规则：
// 只禁内核实现包与 plugins/*；标准库、第三方、契约包、sdk 一律放行。
func TestIsForbiddenImport(t *testing.T) {
	mod := "gitee.com/shenzhen-renaijiao-network_0/tvep"

	forbidden := []string{
		mod + "/kernel/identity",
		mod + "/kernel/metering",
		mod + "/kernel/audit",
		mod + "/kernel/identity/sub",
		mod + "/kernel/policy",
		mod + "/kernel/settlement",
		mod + "/plugins/audit-bbolt",
	}
	allowed := []string{
		"context",
		"fmt",
		"go.etcd.io/bbolt",
		mod + "/kernel/plugin_contract",
		mod + "/sdk",
		"example.com/other/kernel/audit", // 别的模块不受本规则约束
	}

	for _, p := range forbidden {
		if !isForbiddenImport(p) {
			t.Errorf("isForbiddenImport(%q) = false, want true", p)
		}
	}
	for _, p := range allowed {
		if isForbiddenImport(p) {
			t.Errorf("isForbiddenImport(%q) = true, want false", p)
		}
	}
}

// TestVerdictAndExitCode 锁定"判定 → 退出码"映射，防止被悄悄放宽。
func TestVerdictAndExitCode(t *testing.T) {
	pass := []Result{{Status: StatusPass}, {Status: StatusSkip}}
	fail := []Result{{Status: StatusPass}, {Status: StatusFail}}
	manual := []Result{{Status: StatusPass}, {Status: StatusManual}}

	if v := Verdict(Summarize(pass)); v != VerdictPass {
		t.Errorf("verdict = %s, want pass", v)
	}
	if v := Verdict(Summarize(fail)); v != VerdictFail {
		t.Errorf("verdict = %s, want fail", v)
	}
	// fail 优先于 manual：有失败就不能靠人工签字掩盖
	mixed := []Result{{Status: StatusFail}, {Status: StatusManual}}
	if v := Verdict(Summarize(mixed)); v != VerdictFail {
		t.Errorf("verdict = %s, want fail (fail beats manual)", v)
	}
	if v := Verdict(Summarize(manual)); v != VerdictManual {
		t.Errorf("verdict = %s, want manual", v)
	}

	if ExitCode(VerdictPass) != 0 || ExitCode(VerdictFail) != 1 || ExitCode(VerdictManual) != 3 {
		t.Errorf("exit code mapping broken: pass=%d fail=%d manual=%d",
			ExitCode(VerdictPass), ExitCode(VerdictFail), ExitCode(VerdictManual))
	}
}

// itoa 避免为测试引入 strconv，保持判据与生产代码一致的可读性。
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
