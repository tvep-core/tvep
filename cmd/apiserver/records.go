// 本文件已于 2026-11-11 合并进 main.go（原因见 auth.go 顶部说明）。
//
// GET /api/v1/audit/records 的 handler 现在位于 main.go 的「受保护接口」小节，
// 包含 handleAuditRecords 与 shortHash。
//
// 若要恢复拆分：把 main.go 中「受保护接口」小节整体移回本文件，启动命令同时改为
// `go run ./cmd/apiserver`。
package main
