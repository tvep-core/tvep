package checks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// tvepModule 是主仓库模块路径，用于区分"内核包"与标准库/第三方依赖。
const tvepModule = "gitee.com/shenzhen-renaijiao-network_0/tvep"

// isForbiddenImport 判断某个 import path 是否属于"插件不得依赖的内核实现包"。
//
// 允许：kernel/plugin_contract、sdk（插件的唯一依赖面）。
// 禁止：identity / metering / audit / policy / settlement / plugins/*
func isForbiddenImport(p string) bool {
	if !strings.HasPrefix(p, tvepModule+"/") {
		return false // 标准库与第三方依赖不在此检查范围
	}
	rest := strings.TrimPrefix(p, tvepModule+"/")

	switch {
	case rest == "kernel/plugin_contract", rest == "sdk":
		return false
	case rest == "kernel/identity" || strings.HasPrefix(rest, "kernel/identity/"):
		return true
	case rest == "kernel/metering" || strings.HasPrefix(rest, "kernel/metering/"):
		return true
	case rest == "kernel/audit" || strings.HasPrefix(rest, "kernel/audit/"):
		return true
	case rest == "kernel/policy" || strings.HasPrefix(rest, "kernel/policy/"):
		return true
	case rest == "kernel/settlement" || strings.HasPrefix(rest, "kernel/settlement/"):
		return true
	case strings.HasPrefix(rest, "plugins/"):
		return true
	}
	return false
}

// CheckC06 验证插件包不依赖内核实现包。
//
// 只对插件包求依赖（不是 ./...）：迁移后的仓库里还有宿主 cmd/demo，
// 宿主本来就要 import identity / metering / audit 来装配内核。
func CheckC06(ctx context.Context, env Env) (Result, error) {
	started := nowForResult()

	if env.PluginPkg == "" {
		// v0.1：必须显式指定 --plugin；缺省视为工具参数错误（由 main 映射为 exit 2）
		return Result{}, fmt.Errorf("C06: --plugin is required (e.g. --plugin ./reconcile)")
	}

	stdout, stderr, err := env.RunGo(ctx, "list", "-deps", "-f", "{{.ImportPath}}", env.PluginPkg)
	if err != nil {
		return failResult("C06", "不依赖内核实现包", KindStatic,
			"go list failed: "+firstLine(stderr), started), nil
	}

	var hits []string
	total := 0
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		p := strings.TrimSpace(line)
		if p == "" {
			continue
		}
		total++
		if isForbiddenImport(p) {
			hits = append(hits, p)
		}
	}

	if len(hits) > 0 {
		sort.Strings(hits)
		files := importersOf(ctx, env, hits)
		evidence := fmt.Sprintf(
			"plugin imports kernel implementation packages (%d): %s",
			len(hits), strings.Join(hits, ", "))
		if len(files) > 0 {
			evidence += "; imported by: " + strings.Join(files, ", ")
		}
		evidence += " | hint: plugins must not reuse kernel/audit helpers such as ChainHash; compute your own digest with crypto/sha256 instead"
		return failResult("C06", "不依赖内核实现包", KindStatic, evidence, started), nil
	}

	return passResult("C06", "不依赖内核实现包", KindStatic,
		fmt.Sprintf("pkg=%s deps=%d, no forbidden imports", env.PluginPkg, total), started), nil
}

// importersOf 找出插件包里哪些文件 import 了违禁包，便于直接定位要改的文件。
//
// 只扫插件包目录的非测试 .go 文件；定位不到时返回空（不影响判定）。
func importersOf(ctx context.Context, env Env, imports []string) []string {
	dir, err := env.PluginDir(ctx)
	if err != nil {
		return nil
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		return nil
	}

	seen := make(map[string]bool)
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		data, fileErr := os.ReadFile(filepath.Join(dir, e.Name()))
		if fileErr != nil {
			continue
		}
		src := string(data)
		for _, imp := range imports {
			if strings.Contains(src, `"`+imp+`"`) && !seen[e.Name()] {
				seen[e.Name()] = true
				files = append(files, e.Name())
				break
			}
		}
	}
	sort.Strings(files)
	return files
}

// ForbiddenDeps 从依赖列表里筛出违禁项（纯函数，便于单测）。
func ForbiddenDeps(deps []string) []string {
	var hits []string
	seen := make(map[string]bool, len(deps))
	for _, dep := range deps {
		if dep == "" || seen[dep] {
			continue
		}
		if isForbiddenImport(dep) {
			seen[dep] = true
			hits = append(hits, dep)
		}
	}
	sort.Strings(hits)
	return hits
}
