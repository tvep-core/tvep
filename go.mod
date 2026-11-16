// TVEP 2.0 微内核 · 模块路径
//
// 模块路径 = 仓库地址（Go 硬规则）。当前仓库：
//   https://gitee.com/shenzhen-renaijiao-network_0/tvep
// 因此 module 必须为 gitee.com/shenzhen-renaijiao-network_0/tvep，全部 import 已同步。
// 若将来迁移（换组织 / 换平台），必须改这一行 + 全部 .go 文件的 import + README 构建说明，
// 三处不同步就会导致 `go get` 报 "module declares its path as ..."。
//
// 历史：曾短暂使用本地模块名 tvep、后为 github.com/renaijiao/tvep；
// 2026-11-05 定稿为 Gitee 实际仓库地址（见 AGENTS.md 第 10 节）。
//
// 依赖现状（2026-11-05，由 go mod tidy 解析，go.sum 已生成并随仓库提交）：
//   - go.etcd.io/bbolt v1.5.0   审计持久化（纯 Go、无 CGO、单文件 KV）
//   - golang.org/x/sys v0.45.0  间接依赖（bbolt 需要）
//
// go 指令为 1.25.0（bbolt v1.5.0 的要求，tidy 从 1.22 上调），
// 因此**本项目最低 Go 版本为 1.25.0**。
// 升级 bbolt 必须显式改 require 行，并复核 kernel/audit.ChainHash 是否变化——
// 哈希算法一变，已落盘的历史审计数据会全部校验失败。
module gitee.com/shenzhen-renaijiao-network_0/tvep

go 1.25.0

require go.etcd.io/bbolt v1.5.0

require golang.org/x/sys v0.45.0 // indirect
