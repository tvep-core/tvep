package main

import (
	"flag"
	"io"
	"os"
)

// 开关用包级变量保存，供 runCheck 读取。
var (
	flagRepo   *string
	flagPlugin *string
	flagJSON   *string
	flagOnly   *string
)

// newFlagSet 构造 check 子命令的 flag 集合。
func newFlagSet() *flag.FlagSet {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	flagRepo = fs.String("repo", ".", "path to the plugin repository under test")
	flagPlugin = fs.String("plugin", "", "plugin package to check (e.g. ./reconcile); required by C06")
	flagJSON = fs.String("json", "", "write the full report as JSON (use - for stdout)")
	flagOnly = fs.String("only", "", "run only these checks, comma separated (e.g. C01,C04)")

	return fs
}

// jsonWriter 打开输出目标：dest 为 "-" 时写 stdout，否则创建文件。
func jsonWriter(dest string) (io.Writer, func() error, error) {
	if dest == "-" {
		return os.Stdout, func() error { return nil }, nil
	}
	f, err := os.Create(dest)
	if err != nil {
		return nil, nil, err
	}
	return f, f.Close, nil
}
