package checks

import (
	"context"
	"fmt"
	"strings"
)

// CheckC00 验证"插件库化入口"：
//  1. --plugin 指向的包名不是 main（插件必须是库，不是可执行程序）；
//  2. 该包导出 New() 函数（宿主据此构造插件）。
//
// 为什么放在 C01 之前：C01 只证明"实现了 contract.Plugin"，
// 但 package main 里的实现也能通过断言——那样的插件无法被任何宿主 import。
// C00 先回答"能不能被 import"，C01 才有意义。
func CheckC00(ctx context.Context, env Env) (Result, error) {
	const id, name, kind = "C00", "插件库化入口", KindStatic
	started := nowForResult()

	if env.PluginPkg == "" {
		// 前置校验在 main 里已做；这里只作防御，防止被其他入口调用。
		return Result{}, fmt.Errorf("C00: --plugin is required (e.g. --plugin ./reconcile)")
	}

	pkgName, _, stderr, err := resolvePkgName(ctx, env)
	if err != nil {
		return failResult(id, name, kind,
			fmt.Sprintf("go list %s failed: %v: %s", env.PluginPkg, err, firstLine(stderr)), started), nil
	}

	if !IsLibraryPackage(pkgName) {
		return failResult(id, name, kind, fmt.Sprintf(
			"pkg %s resolves to package %q: plugin must be a library package (not main), otherwise no host can import it",
			env.PluginPkg, pkgName), started), nil
	}

	importPath, _, impStderr, impErr := resolveImportPath(ctx, env)
	if impErr != nil {
		return failResult(id, name, kind,
			fmt.Sprintf("resolve import path of %s failed: %v: %s", env.PluginPkg, impErr, firstLine(impStderr)), started), nil
	}

	docOut, docStderr, docErr := env.RunGo(ctx, "doc", importPath+".New")
	if docErr != nil {
		return failResult(id, name, kind, fmt.Sprintf(
			"pkg %s (name %s): go doc %s.New failed: %v: %s",
			env.PluginPkg, pkgName, importPath, docErr, firstLine(docStderr)), started), nil
	}
	if !DocHasNewFunc(docOut) {
		return failResult(id, name, kind, fmt.Sprintf(
			"pkg %s (name %s): New() not found in exported symbols; host needs an exported constructor",
			env.PluginPkg, pkgName), started), nil
	}

	return passResult(id, name, kind, fmt.Sprintf(
		"pkg %s (name %s); exports %s", env.PluginPkg, pkgName, shortSignature(docOut)), started), nil
}

// IsLibraryPackage 判定包名是否属于"可被 import 的库"。
func IsLibraryPackage(name string) bool {
	name = strings.TrimSpace(name)
	return name != "" && name != "main"
}

// DocHasNewFunc 判定 go doc 输出是否描述了 New 函数。
func DocHasNewFunc(docOut string) bool {
	return strings.Contains(docOut, "func New(")
}

// shortSignature 从 go doc 输出里取函数签名那一行，用于证据摘要。
func shortSignature(docOut string) string {
	for _, line := range strings.Split(docOut, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "func New(") {
			return strings.TrimSpace(line)
		}
	}
	return "New()"
}

// resolvePkgName 取包名（go list -f '{{.Name}}'）。
func resolvePkgName(ctx context.Context, env Env) (name, stdout, stderr string, err error) {
	stdout, stderr, err = env.RunGo(ctx, "list", "-f", "{{.Name}}", env.PluginPkg)
	if err != nil {
		return "", stdout, stderr, err
	}
	name = strings.TrimSpace(strings.Split(stdout, "\n")[0])
	return name, stdout, stderr, nil
}

// resolveImportPath 取完整导入路径（go doc 需要它，相对模式不能直接接 ".New"）。
func resolveImportPath(ctx context.Context, env Env) (importPath, stdout, stderr string, err error) {
	stdout, stderr, err = env.RunGo(ctx, "list", "-f", "{{.ImportPath}}", env.PluginPkg)
	if err != nil {
		return "", stdout, stderr, err
	}
	importPath = strings.TrimSpace(strings.Split(stdout, "\n")[0])
	return importPath, stdout, stderr, nil
}
