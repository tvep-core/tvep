// Package helloworld 是"最小可用插件"参考实现，供第三方开发者复制起步。
//
// 它刻意只做三件事，把插件契约的要点全部暴露出来而不夹带业务：
//  1. 提供一份能通过校验的清单（Manifest）；
//  2. Init 时**只**经三端口接触内核，并把启动动作写进审计；
//  3. Close 幂等，并把卸载动作也写进审计。
//
// 依赖面只有两个包：kernel/plugin_contract（契约）与 sdk（类型别名 + 清单构造器）。
// 插件**不能**导入 kernel/metering、kernel/audit 等实现包——那是内核内部，
// 绕过端口直连存储会导致审计链断裂（见 docs/plugin-guide.md 第 06 节）。
package helloworld

import (
	"context"
	"fmt"
	"time"

	// 注意：包声明是 `package contract`（见 kernel/plugin_contract/contract.go:14），
	// 与目录名不一致。不写别名时，本文件里必须用 `contract.X` 引用；
	// 这里显式起别名 `plugin_contract`，是为了让"目录即包名"的直觉与代码一致。
	plugin_contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
	"gitee.com/shenzhen-renaijiao-network_0/tvep/sdk"
)

// Plugin 是插件本体。字段保持私有：外部只能通过契约方法使用它。
type Plugin struct {
	manifest plugin_contract.Manifest
	kernel   plugin_contract.Kernel
}

// New 构造插件。清单在构造期就校验一次：版本、类型、权限任一不合法即返回错误，
// 这样"写错权限串"会在启动时立刻暴露，而不是等到运行时被策略层拒绝。
func New() (*Plugin, error) {
	m, err := sdk.NewManifest(
		"hello-world", // 插件名：出现在审计事件的 subject 里
		"0.1.0",       // 插件版本
		plugin_contract.PluginTypeObserver,
		sdk.PermAuditWrite, // v1 只有三项权限，写入审计是插件最常用的一项
	)
	if err != nil {
		return nil, err
	}
	return &Plugin{manifest: m}, nil
}

// Manifest 见 contract.Plugin。
func (p *Plugin) Manifest() plugin_contract.Manifest { return p.manifest }

// Init 见 contract.Plugin。
//
// 三件事：检查内核端口齐备、保存内核引用、写一条初始化审计事件。
// 注意这里**没有任何配置解析**——v1 的挂载点就是调用方的一行 `plugin.Init(ctx, k)`。
func (p *Plugin) Init(ctx context.Context, k plugin_contract.Kernel) error {
	if k == nil || k.Identity() == nil || k.Metering() == nil || k.Audit() == nil {
		return fmt.Errorf("hello-world: kernel ports incomplete")
	}
	p.kernel = k

	return k.Audit().Append(ctx, plugin_contract.AuditEvent{
		Stage:   plugin_contract.StagePlugin,
		Action:  "hello.init",
		Subject: p.manifest.Name,
		Outcome: "ok",
		Detail: map[string]string{
			"version": p.manifest.Version,
			"type":    string(p.manifest.Type),
			"at":      time.Now().UTC().Format(time.RFC3339),
		},
	})
}

// Greet 是本示例唯一的业务动作：向某人打招呼，并**把这次调用写进审计**。
//
// 这一行 Append 就是本指南想传达的核心纪律：
// **插件做了任何有副作用的事，必须留痕**。没有留痕的动作，事后无法举证。
func (p *Plugin) Greet(ctx context.Context, who string) error {
	if p.kernel == nil {
		return fmt.Errorf("hello-world: not initialized")
	}
	return p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{
		Stage:   plugin_contract.StagePlugin,
		Action:  "hello.greet",
		Subject: who,
		Outcome: "ok",
		Detail:  map[string]string{"greeting": "hello, " + who},
	})
}

// Close 见 contract.Plugin：必须幂等（重复调用不报错、不重复写审计）。
func (p *Plugin) Close(ctx context.Context) error {
	if p.kernel == nil {
		return nil // 幂等：已关闭或从未初始化
	}
	err := p.kernel.Audit().Append(ctx, plugin_contract.AuditEvent{
		Stage:   plugin_contract.StagePlugin,
		Action:  "hello.close",
		Subject: p.manifest.Name,
		Outcome: "ok",
	})
	p.kernel = nil
	return err
}

var _ plugin_contract.Plugin = (*Plugin)(nil)
