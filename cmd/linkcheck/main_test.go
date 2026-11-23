package main

import (
	"os"
	"path/filepath"
	"testing"
)

// writeFile 在临时目录里写一个文件（自动建父目录）。
func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败：%v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入 %s 失败：%v", rel, err)
	}
}

// TestCheckLinksAllResolve 验证存在的相对链接不会被误报。
func TestCheckLinksAllResolve(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/target.md", "# target\n")
	writeFile(t, root, "docs/sub/deep.md", "# deep\n")
	writeFile(t, root, "README.md", "见 [target](docs/target.md) 与 [deep](docs/sub/deep.md)\n"+
		"以及带锚点的 [锚](docs/target.md#section)\n")

	res, err := CheckLinks(root)
	if err != nil {
		t.Fatalf("CheckLinks 失败：%v", err)
	}
	if len(res.Dead) != 0 {
		t.Fatalf("不应有死链，实际：%+v", res.Dead)
	}
	if res.Files != 3 {
		t.Errorf("扫描文件数 = %d, want 3", res.Files)
	}
	if res.Links != 3 {
		t.Errorf("校验链接数 = %d, want 3", res.Links)
	}
}

// TestCheckLinksDetectsDead 验证断链被检出，且行号与目标准确。
func TestCheckLinksDetectsDead(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/ok.md", "# ok\n")
	writeFile(t, root, "README.md",
		"第一行\n第二行 [坏链](docs/missing.md)\n")

	res, err := CheckLinks(root)
	if err != nil {
		t.Fatalf("CheckLinks 失败：%v", err)
	}
	if len(res.Dead) != 1 {
		t.Fatalf("应检出 1 条死链，实际 %d：%+v", len(res.Dead), res.Dead)
	}

	d := res.Dead[0]
	if filepath.ToSlash(d.File) != "README.md" {
		t.Errorf("File = %q, want README.md", d.File)
	}
	if d.Line != 2 {
		t.Errorf("Line = %d, want 2", d.Line)
	}
	if d.Target != "docs/missing.md" {
		t.Errorf("Target = %q, want docs/missing.md", d.Target)
	}
	if filepath.ToSlash(d.Resolved) != "docs/missing.md" {
		t.Errorf("Resolved = %q, want docs/missing.md", d.Resolved)
	}
}

// TestCheckLinksSkipsFenceAndExternal 验证代码围栏、外链、纯锚点不参与校验。
func TestCheckLinksSkipsFenceAndExternal(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "README.md", ""+
		"```markdown\n[fake](not-a-real-file.md)\n```\n"+
		"[外链](https://example.com) [邮件](mailto:a@b.c) [锚点](#top) [ftp](ftp://x/y)\n"+
		"```\n[另一段](still-missing.md)\n```\n")

	res, err := CheckLinks(root)
	if err != nil {
		t.Fatalf("CheckLinks 失败：%v", err)
	}
	if len(res.Dead) != 0 {
		t.Fatalf("围栏内与外链都不应被校验，实际死链：%+v", res.Dead)
	}
	if res.Links != 0 {
		t.Errorf("可校验链接数 = %d, want 0", res.Links)
	}
}

// TestCheckLinksDirectoryTarget 验证链接指向目录时视为存在。
func TestCheckLinksDirectoryTarget(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/keep.md", "# keep\n")
	writeFile(t, root, "README.md", "[目录](docs)\n")

	res, err := CheckLinks(root)
	if err != nil {
		t.Fatalf("CheckLinks 失败：%v", err)
	}
	if len(res.Dead) != 0 {
		t.Fatalf("指向已存在目录的链接不应算死链，实际：%+v", res.Dead)
	}
}

// TestIsCheckable 覆盖链接目标的分类规则（外链/锚点/模板占位/相对路径）。
func TestIsCheckable(t *testing.T) {
	checkable := []string{"docs/a.md", "../b.md", "scripts/c.ps1", "examples/d.py", "docs"}
	skipped := []string{"", "#anchor", "https://x", "http://x", "mailto:a@b", "tel:123", "ftp://x", "{{ .Path }}"}

	for _, s := range checkable {
		if !isCheckable(s) {
			t.Errorf("isCheckable(%q) = false, want true", s)
		}
	}
	for _, s := range skipped {
		if isCheckable(s) {
			t.Errorf("isCheckable(%q) = true, want false", s)
		}
	}
}

// TestStripInlineCode 验证行内代码（`...`）里的示例链接不被当成真链接。
func TestStripInlineCode(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"见 `[文本](相对路径)` 说明", "见  说明"},
		{"`a` 与 `b`", " 与 "},
		{"没有反引号 [x](y.md)", "没有反引号 [x](y.md)"},
		{"未闭合 ` tick", "未闭合 ` tick"},
	}
	for _, tc := range cases {
		if got := stripInlineCode(tc.in); got != tc.want {
			t.Errorf("stripInlineCode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestCheckLinksIgnoresInlineCode 端到端：行内代码里的假链接不产生死链。
func TestCheckLinksIgnoresInlineCode(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "README.md", "格式说明：`[文本](相对路径)` 会被解析\n")

	res, err := CheckLinks(root)
	if err != nil {
		t.Fatalf("CheckLinks: %v", err)
	}
	if len(res.Dead) != 0 {
		t.Fatalf("inline code must be ignored, got %+v", res.Dead)
	}
	if res.Links != 0 {
		t.Errorf("Links = %d, want 0", res.Links)
	}
}

// TestIsTracked 覆盖"目标是否被 git 跟踪"的判定：
// 文件精确命中、目录前缀命中、未跟踪、以及仓库根。
func TestIsTracked(t *testing.T) {
	tracked := map[string]struct{}{
		"README.md":            {},
		"docs/faq.md":          {},
		"docs/evidence/README.md": {},
	}

	cases := []struct {
		rel  string
		want bool
	}{
		{"README.md", true},
		{"docs/faq.md", true},
		{"docs", true},              // 目录：其下有被跟踪文件
		{"docs/", true},             // 尾斜杠
		{"./docs/faq.md", true},     // 带 ./
		{"docs/claims/x.md", false}, // 目录存在但无跟踪文件（模拟 .gitignore）
		{"AGENTS.md", false},        // 未跟踪
		{".", true},                 // 仓库根
	}

	for _, tc := range cases {
		if got := IsTracked(tc.rel, tracked); got != tc.want {
			t.Errorf("IsTracked(%q) = %v, want %v", tc.rel, got, tc.want)
		}
	}
}

// TestCheckLinksTrackedReportsUntracked 验证"存在但未跟踪"会被报成 untracked，
// 而不是 silent pass —— 这是本规则存在的唯一理由。
func TestCheckLinksTrackedReportsUntracked(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "README.md", "见 [私有](private/secret.md)\n")
	writeFile(t, root, "private/secret.md", "# secret\n")

	// 场景一：不启用跟踪校验 —— 文件存在，应无死链
	res, err := CheckLinks(root)
	if err != nil {
		t.Fatalf("CheckLinks: %v", err)
	}
	if len(res.Dead) != 0 {
		t.Fatalf("existence-only should pass, got %+v", res.Dead)
	}

	// 场景二：启用跟踪校验，且只跟踪 README.md —— 应报 untracked
	tracked := map[string]struct{}{"README.md": {}}
	res, err = CheckLinksTracked(root, tracked)
	if err != nil {
		t.Fatalf("CheckLinksTracked: %v", err)
	}
	if len(res.Dead) != 1 {
		t.Fatalf("want 1 untracked dead link, got %d: %+v", len(res.Dead), res.Dead)
	}
	if res.Dead[0].Reason != reasonUntracked {
		t.Errorf("reason = %q, want %q", res.Dead[0].Reason, reasonUntracked)
	}
	if res.Untracked != 1 {
		t.Errorf("Untracked = %d, want 1", res.Untracked)
	}

	// 场景三：把目标也跟踪 —— 应通过
	tracked["private/secret.md"] = struct{}{}
	res, err = CheckLinksTracked(root, tracked)
	if err != nil {
		t.Fatalf("CheckLinksTracked: %v", err)
	}
	if len(res.Dead) != 0 {
		t.Fatalf("tracked target should pass, got %+v", res.Dead)
	}
}
