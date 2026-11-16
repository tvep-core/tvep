// 本文件已于 2026-11-11 合并进 main.go。
//
// 原因：owner 的启动方式是 `go run ./cmd/apiserver/main.go`（只编译单文件），
// 拆成多文件会导致 buildAuth / requireAuth / handleAuditRecords 全部 undefined。
// 为保证单文件命令可用，鉴权中间件与 Key 配置加载统一收进 main.go。
//
// 保留本文件（而非删除）只为让历史可追溯；**不要在 main.go 里再定义同名符号**。
//
// 若要恢复拆分：把 main.go 中「鉴权」小节整体移回本文件，启动命令同时改为
// `go run ./cmd/apiserver`（按包运行）。
package main
