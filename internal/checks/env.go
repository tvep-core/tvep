// Package checks 实现 tvep-conformance 的逐项检查。
//
// 每项检查一个文件，函数签名统一为 func(ctx context.Context, env Env) (Result, error)。
// 只使用 Go 标准库；不联网（子进程一律带 GOPROXY=off）。
//
// v0.1 的检查以"插件包"为单位（--plugin，例如 ./reconcile），
// 而不是整个仓库（./...）：迁移后的插件仓库里还有宿主（cmd/demo），
// 宿主 import kernel/identity 等实现包是合法的，不应被判违规。
package checks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ToolVersion 是工具自身版本，写入报告。
const ToolVersion = "0.1.0"

// ContractVersion 与 kernel/plugin_contract.APIVersion 对齐。
const ContractVersion = "tvep/v0alpha1"

// 状态只有四种。不存在"部分通过"。
const (
	StatusPass   = "pass"
	StatusFail   = "fail"
	StatusSkip   = "skip"
	StatusManual = "manual"
)

// 检查类型：S=静态，D=动态（生成测试并运行），M=人工。
const (
	KindStatic  = "S"
	KindDynamic = "D"
	KindManual  = "M"
)

// DefaultContractImport 是被测插件通常使用的契约包导入路径。
// 运行时会先从被测仓库 go.mod 推导，推导失败才回落到这里。
const DefaultContractImport = "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"

// Env 是检查运行所需的上下文。
type Env struct {
	// RepoPath 是被测插件仓库的绝对路径。
	RepoPath string
	// PluginPkg 是被测插件包（go list 可接受的模式，如 ./reconcile 或完整导入路径）。
	// 三项检查都依赖它：v0.1 不做自动探测，缺省即视为工具参数错误。
	PluginPkg string
	// GoBin 是 go 可执行文件，默认 "go"。
	GoBin string
	// Timeout 是单条子命令的超时。
	Timeout time.Duration
	// TempDir 是工具自己的临时目录（不写进被测仓库）。
	TempDir string
}

// NewEnv 构造带默认值的 Env。
func NewEnv(repoPath, pluginPkg, tempDir string) Env {
	return Env{
		RepoPath:  repoPath,
		PluginPkg: pluginPkg,
		GoBin:     "go",
		Timeout:   180 * time.Second,
		TempDir:   tempDir,
	}
}

// goEnv 返回子进程环境：禁止联网，禁止自动改 go.mod/go.sum。
func goEnv() []string {
	env := os.Environ()
	return append(env,
		"GOPROXY=off",           // 不联网、不下载依赖
		"GOFLAGS=-mod=readonly", // 不改被测仓库的 go.mod / go.sum
		"GOTOOLCHAIN=local",     // 不因 go 指令升级而自动下载工具链
	)
}

// RunGo 在被测仓库目录下执行 go 子命令。
//
// 返回 stdout / stderr 与 err：err 非 nil 表示"命令未成功"（含非零退出与启动失败）。
// stderr 一律保留并交给调用方——它是证据的一部分，不得丢弃。
func (e Env) RunGo(ctx context.Context, args ...string) (stdout, stderr string, err error) {
	runCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, e.Timeout)
		defer cancel()
	}

	cmd := exec.CommandContext(runCtx, e.GoBin, args...)
	cmd.Dir = e.RepoPath
	cmd.Env = goEnv()

	var out, errb strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errb

	runErr := cmd.Run()
	stdout, stderr = out.String(), errb.String()

	if runErr == nil {
		return stdout, stderr, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return stdout, stderr, fmt.Errorf("exit %d", exitErr.ExitCode())
	}
	return stdout, stderr, runErr
}

// ValidatePluginPkg 确认 --plugin 指向"恰好一个"真实存在的包。
//
// 为什么单独做前置校验：包不存在属于"工具被用错了"（路径写错、迁移未执行），
// 不是"插件不合格"。若放任下去，三项检查会各自报 `directory not found` 并给出
// verdict=fail，把用法错误伪装成插件缺陷——那会误导审核结论。
// 因此这里失败一律映射为 exit 2。
//
// 为什么拒绝多包模式（./...）：go list -deps 会对模式匹配到的所有包取并集，
// 宿主的 kernel/identity|metering|audit 依赖会被算进插件，C06 直接失效。
// 这不是"更严格"，而是"避免判错对象"。
func (e Env) ValidatePluginPkg(ctx context.Context) error {
	if e.PluginPkg == "" {
		return fmt.Errorf("--plugin is required (e.g. --plugin ./reconcile)")
	}
	if strings.Contains(e.PluginPkg, "...") {
		return fmt.Errorf("--plugin must name exactly one package, got %q: "+
			"wildcards like ./... are rejected because they merge the host's dependencies into the plugin's",
			e.PluginPkg)
	}

	stdout, stderr, err := e.RunGo(ctx, "list", "-f", "{{.Name}}", e.PluginPkg)
	if err != nil {
		return fmt.Errorf("package %q not found under %s: %v: %s",
			e.PluginPkg, e.RepoPath, err, firstLine(stderr))
	}

	var names []string
	for _, line := range strings.Split(stdout, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	switch len(names) {
	case 0:
		return fmt.Errorf("package %q resolved to nothing under %s", e.PluginPkg, e.RepoPath)
	case 1:
		return nil
	default:
		return fmt.Errorf("--plugin must name exactly one package, got %q -> %d packages (%s); "+
			"narrow it to the plugin package, e.g. ./reconcile",
			e.PluginPkg, len(names), strings.Join(names, ", "))
	}
}

// PluginDir 解析插件包所在目录。PluginPkg 为空时回落到仓库根目录
// （调用方在为空时本应已报错，这里只作兜底，不参与判定）。
func (e Env) PluginDir(ctx context.Context) (string, error) {
	if e.PluginPkg == "" {
		return e.RepoPath, nil
	}
	stdout, stderr, err := e.RunGo(ctx, "list", "-f", "{{.Dir}}", e.PluginPkg)
	if err != nil {
		return "", fmt.Errorf("go list %s: %v: %s", e.PluginPkg, err, firstLine(stderr))
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	dir := strings.TrimSpace(lines[0])
	if dir == "" {
		return "", fmt.Errorf("go list %s returned empty dir", e.PluginPkg)
	}
	return dir, nil
}

// trimForEvidence 把命令输出压成适合放进 JSON 的单行摘要。
func trimForEvidence(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	if len(s) > max {
		return s[:max] + "..."
	}
	return s
}

// firstLine 取输出的第一行（证据里最常需要的就是这一行）。
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// summarize 优先取 stderr，其次 stdout（失败说明通常落在 stderr）。
func summarize(stdout, stderr string, max int) string {
	if strings.TrimSpace(stderr) != "" {
		return trimForEvidence(stderr, max)
	}
	return trimForEvidence(stdout, max)
}
