// Command tvep-conformance 对第三方 TVEP 插件做认证检查（当前实现 C01 / C04 / C06）。
//
// 用法：
//
//	tvep-conformance check --repo <插件仓库路径> [--json out.json] [--only C01,C04]
//
// 退出码：
//
//	0 = 全部 pass（或 skip）
//	1 = 存在 fail
//	2 = 工具错误（仓库不可用、参数错误、缺少依赖等）
//	3 = 无 fail，但存在 manual 项
//
// 约束：只使用标准库；子进程带 GOPROXY=off（不联网）；不修改被测仓库的已跟踪文件，
// 生成的临时测试文件在退出前删除。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gitee.com/shenzhen-renaijiao-network_0/tvep/internal/checks"
)

const usageText = `tvep-conformance ` + checks.ToolVersion + ` -- TVEP 插件认证检查

用法：
  tvep-conformance check --repo <插件仓库路径> --plugin <插件包> [--json <out.json|->] [--only C01,C04,C06]

参数：
  --repo    被测插件仓库的路径（默认当前目录）
  --plugin  被测插件包，go list 可接受的模式（如 ./reconcile）；C06 必需
  --json    把完整报告写成 JSON；传 - 输出到 stdout
  --only    只跑指定项（逗号分隔，必须已实现）

已实现：C00（插件库化入口）、C01（实现 contract.Plugin）、C04（Close 幂等）、C06（不依赖内核实现包）

退出码：
  0 = 全部通过（pass/skip）
  1 = 存在 fail
  2 = 工具错误
  3 = 存在待人工确认项（manual）
`

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" {
		fmt.Fprint(os.Stdout, usageText)
		os.Exit(exitUsage(len(os.Args) >= 2))
	}

	switch os.Args[1] {
	case "check":
		os.Exit(runCheck(os.Args[2:]))
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n%s", os.Args[1], usageText)
		os.Exit(2)
	}
}

// exitUsage：显式请求帮助时返回 0，否则返回工具错误码。
func exitUsage(isHelp bool) int {
	if isHelp {
		return 0
	}
	return 2
}

func runCheck(args []string) int {
	fs := newFlagSet()
	if err := fs.Parse(args); err != nil {
		return 2
	}

	repoPath := strings.TrimSpace(*flagRepo)
	if repoPath == "" {
		repoPath = "."
	}
	absRepo, err := filepath.Abs(repoPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tvep-conformance: resolve repo path: %v\n", err)
		return 2
	}
	if info, statErr := os.Stat(absRepo); statErr != nil || !info.IsDir() {
		fmt.Fprintf(os.Stderr, "tvep-conformance: repo path not a directory: %s\n", absRepo)
		return 2
	}
	if _, statErr := os.Stat(filepath.Join(absRepo, "go.mod")); statErr != nil {
		fmt.Fprintf(os.Stderr, "tvep-conformance: no go.mod under %s (not a Go module)\n", absRepo)
		return 2
	}

	selected, selectErr := parseOnly(*flagOnly)
	if selectErr != nil {
		fmt.Fprintf(os.Stderr, "tvep-conformance: %v\n", selectErr)
		return 2
	}

	pluginPkg := strings.TrimSpace(*flagPlugin)
	if pluginPkg == "" {
		fmt.Fprint(os.Stderr, "tvep-conformance: --plugin is required, e.g. --plugin ./reconcile\n"+
			"(v0.1 does not auto-detect the plugin package: a host's constructor could be mistaken for the entry point)\n")
		return 2
	}

	tempDir, err := os.MkdirTemp("", "tvep-conformance-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "tvep-conformance: create temp dir: %v\n", err)
		return 2
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	startedAt := time.Now().UTC()
	env := checks.NewEnv(absRepo, pluginPkg, tempDir)

	// 前置校验：包不存在 = 工具用法错误（exit 2），不是插件缺陷（fail）。
	if validateErr := env.ValidatePluginPkg(context.Background()); validateErr != nil {
		fmt.Fprintf(os.Stderr, "tvep-conformance: %v\n", validateErr)
		fmt.Fprintf(os.Stderr, "hint: run `go list ./...` inside %s to see the real package list\n", absRepo)
		return 2
	}

	items, runErr := checks.Run(context.Background(), env, selected)
	if runErr != nil {
		fmt.Fprintf(os.Stderr, "tvep-conformance: %v\n", runErr)
		return 2
	}

	report := checks.Report{
		Tool:            "tvep-conformance",
		ToolVersion:     checks.ToolVersion,
		ContractVersion: checks.ContractVersion,
		Repo:            modulePath(absRepo),
		Plugin:          pluginPkg, // --plugin 的原始入参，如 "./reconcile"
		Commit:          gitCommit(absRepo),
		StartedAt:       startedAt.Format(time.RFC3339),
		Items:           items,
		Summary:         checks.Summarize(items),
	}
	report.Verdict = checks.Verdict(report.Summary)

	printTable(absRepo, report)

	if *flagJSON != "" {
		if writeErr := writeJSON(*flagJSON, report); writeErr != nil {
			fmt.Fprintf(os.Stderr, "tvep-conformance: write json: %v\n", writeErr)
			return 2
		}
	}

	return checks.ExitCode(report.Verdict)
}

// parseOnly 解析 --only；未实现或未知的 ID 一律报错，不静默跳过。
func parseOnly(raw string) (map[string]bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	implemented := make(map[string]bool)
	for _, spec := range checks.Registry() {
		implemented[spec.ID] = true
	}
	selected := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		id := strings.ToUpper(strings.TrimSpace(part))
		if id == "" {
			continue
		}
		if !implemented[id] {
			return nil, fmt.Errorf("check %s is not implemented yet (implemented: %s)", id, strings.Join(implementedIDs(), ","))
		}
		selected[id] = true
	}
	return selected, nil
}

// implementedIDs 返回已实现项 ID，顺序与 Registry 一致。
func implementedIDs() []string {
	specs := checks.Registry()
	ids := make([]string, 0, len(specs))
	for _, s := range specs {
		ids = append(ids, s.ID)
	}
	return ids
}

// modulePath 读 go.mod 的 module 行，失败时回落到目录名。
func modulePath(repoPath string) string {
	data, err := os.ReadFile(filepath.Join(repoPath, "go.mod"))
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "module ") {
				return strings.TrimSpace(strings.TrimPrefix(line, "module "))
			}
		}
	}
	return filepath.Base(repoPath)
}

// gitCommit 取短 commit；不是 git 仓库或 git 不可用时返回空串（不视为错误）。
func gitCommit(repoPath string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--short", "HEAD")
	cmd.Dir = repoPath
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// printTable 打印人读摘要（JSON 用于机器读，两者内容一致）。
func printTable(repoPath string, report checks.Report) {
	fmt.Printf("tvep-conformance %s  contract %s\n", report.ToolVersion, report.ContractVersion)
	fmt.Printf("repo: %s  commit: %s\n\n", report.Repo, emptyDash(report.Commit))

	for _, it := range report.Items {
		fmt.Printf("[%-6s] %-4s %-24s %5dms  %s\n",
			it.Status, it.ID, it.Name, it.DurationMS, it.Evidence)
	}

	fmt.Printf("\nsummary: pass=%d fail=%d skip=%d manual=%d\n",
		report.Summary.Pass, report.Summary.Fail, report.Summary.Skip, report.Summary.Manual)
	fmt.Printf("verdict: %s\n", report.Verdict)
}

func emptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// writeJSON 把报告写成 JSON；dest 为 "-" 时写 stdout。
func writeJSON(dest string, report checks.Report) error {
	enc, closer, err := jsonWriter(dest)
	if err != nil {
		return err
	}
	defer func() { _ = closer() }()

	encoder := json.NewEncoder(enc)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(report)
}
