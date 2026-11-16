<!--
Gitee Issue 模板：放在仓库根目录的 .gitee/ISSUE_TEMPLATE.md 会被 Gitee 自动加载。
本文件为 Bug 提报模板；请勿删除 HTML 注释（Gitee 不渲染注释，但维护者能读到）。
-->

## 🐞 问题描述

<!-- 一句话说明问题。例如："吊销 Key 后重启服务，Key 又变成可用。" -->

## 🔁 复现命令（必填）

<!-- 请贴能直接复制执行的最小命令序列，不要只写"操作一下"。 -->

```powershell
# 例如：
go run ./cmd/apiserver -keys .\data\api-keys.json -data .\data\audit.db
# 然后：
curl.exe -s -H "Authorization: Bearer tk_xxx" http://127.0.0.1:8080/api/v1/health
```

## ✅ 期望结果

<!-- 你认为应该发生什么。 -->

## ❌ 实际结果

<!-- 贴原文输出（完整报错、HTTP 状态码、JSON 响应）。不要只写"报错"。 -->

```
```

## 🧪 环境（必填）

| 项 | 值 |
|---|---|
| Go 版本 | `go version` 的输出，例如 `go version go1.27.3 windows/amd64` |
| 操作系统 | 例如 `Windows 11 23H2` / `Ubuntu 24.04` |
| CPU 架构 | `amd64` / `arm64` |
| 是否容器 | 是（镜像名）/ 否 |
| 代码版本 | `git rev-parse --short HEAD`，例如 `502b10e` |
| 涉及组件 | `cmd/apiserver` / `kernel/identity` / `plugins/audit-bbolt` / 其他 |

## 🔍 审计状态（涉及审计/吊销时必填）

```powershell
go run ./cmd/kernelctl -verify-only -json -data .\data\audit.db
```

<!-- 请贴输出，但先脱敏：删除 Key、IP、真实业务主体名。 -->

## 🚨 安全提示

- **如果这是安全漏洞（认证绕过 / 伪造审计 / 越权 / 泄露凭证），请不要在这里提报！**
  请发邮件至 **renaijiao_2026@qq.com**，见 [SECURITY.md](../../SECURITY.md)。
- 请勿在 Issue 中粘贴：明文 API Key、身份证/手机号/病历等个人信息、生产库文件。
- 提交前请先搜索是否已有相同 Issue。

## 📎 附件（可选）

<!-- 日志片段、截图。请确保已脱敏。 -->
