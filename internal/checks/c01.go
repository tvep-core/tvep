package checks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// pluginAssertRe 匹配"类型断言插件实现了契约"的常见写法。
//
// 规格原文是检索 `var _ contract.Plugin`；这里放宽到任意导入别名
// （contract / plugin_contract / 其他），语义不变：
// 仍然要求出现一个以 Plugin 为接口的类型断言声明。
var pluginAssertRe = regexp.MustCompile(`var\s+_\s+[\w.]*Plugin\s*=`)

// CheckC01 验证被测插件实现了 contract.Plugin：
//  1. go build <--plugin 指定的包> 成功；
//  2. 该包目录内的非测试 .go 文件中存在 `var _ <alias>.Plugin = ...` 断言。
//
// 断言存在的意义：它是"编译期证明"，比人工阅读可靠。
func CheckC01(ctx context.Context, env Env) (Result, error) {
	const id, name, kind = "C01", "实现 contract.Plugin", KindStatic
	started := nowForResult()

	if env.PluginPkg == "" {
		// v0.1 不做自动探测：避免把宿主里的构造函数误认成插件入口。
		return Result{}, fmt.Errorf("C01: --plugin is required (e.g. --plugin ./reconcile)")
	}

	stdout, stderr, err := env.RunGo(ctx, "build", env.PluginPkg)
	if err != nil {
		return failResult(id, name, kind,
			fmt.Sprintf("go build %s %v: %s", env.PluginPkg, err, summarize(stdout, stderr, 300)), started), nil
	}

	scanDir, dirErr := env.PluginDir(ctx)
	if dirErr != nil {
		return failResult(id, name, kind, "resolve plugin dir: "+dirErr.Error(), started), nil
	}

	hits, scanErr := findPluginAssert(scanDir)
	if scanErr != nil {
		return failResult(id, name, kind, "scan failed: "+scanErr.Error(), started), nil
	}
	if len(hits) == 0 {
		return failResult(id, name, kind,
			"build ok, but no `var _ <pkg>.Plugin = ...` assertion found in non-test .go files", started), nil
	}

	return passResult(id, name, kind,
		fmt.Sprintf("build %s ok; assertion at %s", env.PluginPkg, strings.Join(hits, ", ")), started), nil
}

// findPluginAssert 扫描目录内非测试的 .go 文件，返回命中位置（相对路径:行号，已排序）。
func findPluginAssert(root string) ([]string, error) {
	var hits []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "testdata", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil // 单个文件读不到不影响整体判定
		}
		for i, line := range strings.Split(string(data), "\n") {
			if pluginAssertRe.MatchString(line) {
				rel, relErr := filepath.Rel(root, path)
				if relErr != nil {
					rel = path
				}
				hits = append(hits, fmt.Sprintf("%s:%d", filepath.ToSlash(rel), i+1))
			}
		}
		return nil
	})
	sort.Strings(hits)
	return hits, err
}
