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
