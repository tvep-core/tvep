// Command linkcheck 检查 Markdown 文件中的相对路径链接是否可用。
//
// 存在原因：PowerShell 版本的死链检测曾因字符串插值（`$var:` 被解析为驱动器引用）
// 导致整份脚本无法解析。用 Go 重写可以避免 shell 语法差异，并且能被 `go test` 锁定行为。
//
// 两条判据：
//  1. 目标在本地存在（否则本机读者点不开）；
//  2. 目标被 git 跟踪（否则**推送到远端后是死链**——本地存在不代表远端存在）。
//
// 判据 2 专治"公开文档引用 .gitignore 里的私有文件"：
// 过去本地 linkcheck 查不出来，因为文件在磁盘上确实存在。
//
// 检查范围：指定根目录下所有 *.md（默认递归整个仓库，跳过 .git）。
//
// 跳过规则：
//   - 绝对 URL（http/https/mailto/tel/ftp）
//   - 纯锚点（#section）
//   - 代码围栏（``` ... ```）内的内容——那是示例，不是链接
//
// 锚点（file.md#x）只校验文件部分，不校验锚点是否存在。
//
// 用法：
//   go run ./cmd/linkcheck                  # 存在性 + git 跟踪
//   go run ./cmd/linkcheck -tracked=false   # 只查本地是否存在
//   go run ./cmd/linkcheck -json
//
// 退出码：0 = 无死链；1 = 存在死链；2 = 运行错误。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// linkRe 匹配内联链接 [文本](目标)。目标在第一个 ')' 或空白处结束（兼容 "(url "title")"）。
var linkRe = regexp.MustCompile(`\[[^\]]*\]\(\s*([^)\s]+)`)

// 死链原因。
const (
	reasonMissing   = "missing"   // 磁盘上不存在
	reasonUntracked = "untracked" // 存在但未被 git 跟踪（远端会是死链）
)

// DeadLink 是一条断链记录。
type DeadLink struct {
	File     string `json:"file"`     // 相对 root 的路径
	Line     int    `json:"line"`     // 1-based 行号
	Target   string `json:"target"`   // 原始链接目标
	Resolved string `json:"resolved"` // 解析后的相对路径
	Reason   string `json:"reason"`   // missing | untracked
}

// Result 是一次检查的汇总。
type Result struct {
	Root      string     `json:"root"`
	Files     int        `json:"files"`     // 扫描的 md 文件数
	Links     int        `json:"links"`     // 需要校验的相对链接数（已排除外链与锚点）
	TrackedOn bool       `json:"tracked"`   // 是否启用了 git 跟踪校验
	Dead      []DeadLink `json:"dead"`      // 断链列表
	Untracked int        `json:"untracked"` // 其中因未跟踪而断链的条数
}

// CheckLinks 只校验"本地存在"，不做 git 跟踪校验。
func CheckLinks(root string) (Result, error) {
	return check(root, nil)
}

// CheckLinksTracked 额外校验"目标被 git 跟踪"。
// tracked 为仓库相对路径集合（slash 分隔）；为 nil 时退化为 CheckLinks。
func CheckLinksTracked(root string, tracked map[string]struct{}) (Result, error) {
	return check(root, tracked)
}

func check(root string, tracked map[string]struct{}) (Result, error) {
	res := Result{Root: root, TrackedOn: tracked != nil}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return res, fmt.Errorf("解析根目录失败：%w", err)
	}

	var mdFiles []string
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".md") {
			mdFiles = append(mdFiles, path)
		}
		return nil
	})
	if err != nil {
		return res, fmt.Errorf("遍历目录失败：%w", err)
	}

	sort.Strings(mdFiles)

	// 启用跟踪校验时，只检查"会被发布"的 md：
	// 私有文档（.gitignore 内）之间的互链不该报警——它们不会被推送到远端。
	if tracked != nil {
		public := mdFiles[:0]
		for _, f := range mdFiles {
			rel, relErr := filepath.Rel(absRoot, f)
			if relErr != nil {
				public = append(public, f)
				continue
			}
			if IsTracked(filepath.ToSlash(rel), tracked) {
				public = append(public, f)
			}
		}
		mdFiles = public
	}

	res.Files = len(mdFiles)

	for _, file := range mdFiles {
		dead, links, err := checkFile(absRoot, file, tracked)
		if err != nil {
			return res, err
		}
		res.Links += links
		res.Dead = append(res.Dead, dead...)
	}
	for _, d := range res.Dead {
		if d.Reason == reasonUntracked {
			res.Untracked++
		}
	}

	return res, nil
}

// checkFile 检查单个 Markdown 文件。
func checkFile(absRoot, file string, tracked map[string]struct{}) ([]DeadLink, int, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, 0, fmt.Errorf("打开 %s 失败：%w", file, err)
	}
	defer func() { _ = f.Close() }()

	relFile, err := filepath.Rel(absRoot, file)
	if err != nil {
		relFile = file
	}
	dir := filepath.Dir(file)

	var dead []DeadLink
	links := 0
	inFence := false
	lineNo := 0

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) // 容忍超长行
	for scanner.Scan() {
		lineNo++
		line := scanner.Text()

		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}

		// 去掉行内代码（`...`）：里面写的是示例，不是真链接。
		// 例：CHANGELOG 里写 `[文本](相对路径)` 是在描述格式，不该被判成死链。
		line = stripInlineCode(line)

		for _, m := range linkRe.FindAllStringSubmatch(line, -1) {
			target := strings.TrimSpace(m[1])
			if !isCheckable(target) {
				continue
			}
			links++

			pathPart := target
			if i := strings.IndexAny(pathPart, "#?"); i >= 0 {
				pathPart = pathPart[:i]
			}
			if pathPart == "" {
				continue
			}

			resolved := filepath.Clean(filepath.Join(dir, filepath.FromSlash(pathPart)))
			relResolved, relErr := filepath.Rel(absRoot, resolved)
			if relErr != nil {
				relResolved = resolved
			}
			relSlash := filepath.ToSlash(relResolved)

			if _, statErr := os.Stat(resolved); statErr != nil {
				dead = append(dead, DeadLink{
					File: relFile, Line: lineNo, Target: target,
					Resolved: relSlash, Reason: reasonMissing,
				})
				continue
			}

			// 目标存在，但若未被 git 跟踪，推送到远端后仍是死链。
			if tracked != nil && !IsTracked(relSlash, tracked) {
				dead = append(dead, DeadLink{
					File: relFile, Line: lineNo, Target: target,
					Resolved: relSlash, Reason: reasonUntracked,
				})
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, 0, fmt.Errorf("读取 %s 失败：%w", file, err)
	}

	return dead, links, nil
}

// IsTracked 判断仓库相对路径是否被 git 跟踪（纯函数，便于单测）。
//
// 文件：精确匹配。目录：只要其下有任一被跟踪文件即视为已跟踪
// （链接到目录时，远端能否打开取决于目录里有内容被推送）。
func IsTracked(rel string, tracked map[string]struct{}) bool {
	rel = strings.TrimPrefix(filepath.ToSlash(rel), "./")
	rel = strings.TrimSuffix(rel, "/")
	if rel == "." {
		return true // 链接到仓库根目录，恒可用
	}
	if _, ok := tracked[rel]; ok {
		return true
	}
	prefix := rel + "/"
	for p := range tracked {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// stripInlineCode 删除行内代码片段（`...`），返回可安全解析链接的文本。
//
// 只处理成对的单反引号；未闭合时原样返回（宁可多报，不可漏报）。
func stripInlineCode(line string) string {
	const tick = "`"
	if !strings.Contains(line, tick) {
		return line
	}
	parts := strings.Split(line, tick)
	if len(parts)%2 == 0 { // 反引号个数为奇数 → 未闭合
		return line
	}
	var b strings.Builder
	for i, p := range parts {
		if i%2 == 0 { // 偶数段在代码外
			b.WriteString(p)
		}
	}
	return b.String()
}

// isCheckable 判断链接目标是否需要做本地存在性校验。
func isCheckable(target string) bool {
	if target == "" || strings.HasPrefix(target, "#") {
		return false
	}
	lower := strings.ToLower(target)
	for _, prefix := range []string{"http://", "https://", "mailto:", "tel:", "ftp://"} {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	// 模板占位符，例如 {{ .Path }}
	if strings.HasPrefix(target, "{{") {
		return false
	}
	return true
}

// loadTracked 用 `git ls-files -z` 取被跟踪文件集合；不是 git 仓库时返回 false。
func loadTracked(root string) (map[string]struct{}, bool) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, false
	}
	out, err := exec.Command("git", "-C", absRoot, "ls-files", "-z").Output()
	if err != nil {
		return nil, false
	}

	tracked := make(map[string]struct{}, 256)
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" {
			continue
		}
		tracked[filepath.ToSlash(p)] = struct{}{}
	}
	return tracked, true
}

func main() {
	root := flag.String("root", ".", "扫描根目录")
	asJSON := flag.Bool("json", false, "以 JSON 输出结果")
	requireTracked := flag.Bool("tracked", true, "要求链接目标被 git 跟踪（远端可用）；非 git 仓库时自动跳过")
	flag.Parse()

	var tracked map[string]struct{}
	if *requireTracked {
		var ok bool
		tracked, ok = loadTracked(*root)
		if !ok {
			fmt.Fprintln(os.Stderr, "linkcheck: not a git repository (or git not available); tracked check disabled")
			tracked = nil
		}
	}

	res, err := CheckLinksTracked(*root, tracked)
	if err != nil {
		fmt.Fprintf(os.Stderr, "linkcheck: %v\n", err)
		os.Exit(2)
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
	} else {
		for _, d := range res.Dead {
			fmt.Printf("%s:%d -> %s  (%s: %s)\n", d.File, d.Line, d.Target, d.Reason, d.Resolved)
		}
		mode := "existence only"
		if res.TrackedOn {
			mode = "existence + git tracked"
		}
		fmt.Printf("checked %d link(s) in %d file(s) [%s]; dead links: %d (untracked: %d)\n",
			res.Links, res.Files, mode, len(res.Dead), res.Untracked)
	}

	if len(res.Dead) > 0 {
		os.Exit(1)
	}
}
