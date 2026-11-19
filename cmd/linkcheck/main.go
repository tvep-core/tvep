// Command linkcheck 检查 Markdown 文件中的相对路径链接是否存在。
//
// 存在原因：PowerShell 版本的死链检测曾因字符串插值（`$var:` 被解析为驱动器引用）
// 导致整份脚本无法解析。用 Go 重写可以避免 shell 语法差异，并且能被 `go test` 锁定行为。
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
//   go run ./cmd/linkcheck                 # 检查当前目录
//   go run ./cmd/linkcheck -root .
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
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// linkRe 匹配内联链接 [文本](目标)。目标在第一个 ')' 或空白处结束（用于兼容 "(url "title")" 写法）。
var linkRe = regexp.MustCompile(`\[[^\]]*\]\(\s*([^)\s]+)`)

// DeadLink 是一条断链记录。
type DeadLink struct {
	File     string `json:"file"`     // 相对 root 的路径
	Line     int    `json:"line"`     // 1-based 行号
	Target   string `json:"target"`   // 原始链接目标
	Resolved string `json:"resolved"` // 解析后的相对路径
}

// Result 是一次检查的汇总。
type Result struct {
	Root  string     `json:"root"`
	Files int        `json:"files"`  // 扫描的 md 文件数
	Links int        `json:"links"`  // 需要校验的相对链接数（已排除外链与锚点）
	Dead  []DeadLink `json:"dead"`   // 断链列表
}

// CheckLinks 扫描 root 下所有 *.md，返回检查结果。
func CheckLinks(root string) (Result, error) {
	res := Result{Root: root}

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
	res.Files = len(mdFiles)

	for _, file := range mdFiles {
		dead, links, err := checkFile(absRoot, file)
		if err != nil {
			return res, err
		}
		res.Links += links
		res.Dead = append(res.Dead, dead...)
	}

	return res, nil
}

// checkFile 检查单个 Markdown 文件。
func checkFile(absRoot, file string) ([]DeadLink, int, error) {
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
			if _, statErr := os.Stat(resolved); statErr != nil {
				relResolved, relErr := filepath.Rel(absRoot, resolved)
				if relErr != nil {
					relResolved = resolved
				}
				dead = append(dead, DeadLink{
					File:     relFile,
					Line:     lineNo,
					Target:   target,
					Resolved: relResolved,
				})
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, 0, fmt.Errorf("读取 %s 失败：%w", file, err)
	}

	return dead, links, nil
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

func main() {
	root := flag.String("root", ".", "扫描根目录")
	asJSON := flag.Bool("json", false, "以 JSON 输出结果")
	flag.Parse()

	res, err := CheckLinks(*root)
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
			fmt.Printf("%s:%d -> %s  (missing: %s)\n", d.File, d.Line, d.Target, d.Resolved)
		}
		fmt.Printf("checked %d link(s) in %d file(s); dead links: %d\n",
			res.Links, res.Files, len(res.Dead))
	}

	if len(res.Dead) > 0 {
		os.Exit(1)
	}
}
