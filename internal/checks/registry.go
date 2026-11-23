package checks

import "context"

// Check 是每项检查的统一签名。
type Check func(ctx context.Context, env Env) (Result, error)

// Spec 描述一项检查的元数据（不含实现）。
type Spec struct {
	ID   string
	Name string
	Kind string
}

// Registry 返回已实现检查的规格，顺序固定（输出稳定性要求）。
//
// 实际项数以本函数返回值为准；未在此登记的项视为未实现，工具会明确报错而不是伪造结果。
// 新增检查时只需加入本切片与 Impls()，不要在注释里维护项数——写死数字会随代码漂移。
func Registry() []Spec {
	return []Spec{
		{ID: "C00", Name: "插件库化入口", Kind: KindStatic},
		{ID: "C01", Name: "实现 contract.Plugin", Kind: KindStatic},
		{ID: "C04", Name: "Close 幂等", Kind: KindDynamic},
		{ID: "C06", Name: "不依赖内核实现包", Kind: KindStatic},
	}
}

// Impls 返回已实现检查的函数表。
func Impls() map[string]Check {
	return map[string]Check{
		"C00": CheckC00,
		"C01": CheckC01,
		"C04": CheckC04,
		"C06": CheckC06,
	}
}

// Run 依次执行选中的检查。selected 为空表示全部已实现项。
func Run(ctx context.Context, env Env, selected map[string]bool) ([]Result, error) {
	impls := Impls()
	results := make([]Result, 0, len(impls))

	for _, spec := range Registry() {
		if len(selected) > 0 && !selected[spec.ID] {
			continue
		}
		fn, ok := impls[spec.ID]
		if !ok {
			continue
		}
		res, err := fn(ctx, env)
		if err != nil {
			return results, err
		}
		results = append(results, res)
	}
	return results, nil
}
