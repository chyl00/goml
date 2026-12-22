package k8s // k8s 层：unstructured ↔ typed 互转辅助

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured" // unstructured.Unstructured：K8s 通用资源对象（map[string]any）
	"k8s.io/apimachinery/pkg/runtime"                   // runtime.DefaultUnstructuredConverter：typed ↔ unstructured 转换器
)

// 【为什么需要互转换】
// K8s API Server 只认 unstructured（即 JSON 本质是 map[string]interface{}），
// 但我们的 Go 代码用 typed Task 结构体（编译时类型安全）。
// 互转换是连接两个世界的桥梁：
//   typed Task（Go 结构体，IDE 补全/编译检查）
//     ↕ runtime.DefaultUnstructuredConverter
//   unstructured.Unstructured（map，K8s API Server 认识）

// runtimeUnmarshal 把 unstructured 对象反序列化为 typed Task
// 参数：item → unstructured 对象（来自 K8s API Server）；t → 目标 typed 结构体指针
// 返回：error（转换失败时）
func runtimeUnmarshal(item *unstructured.Unstructured, t *Task) error {
	return runtime.DefaultUnstructuredConverter.FromUnstructured(item.Object, t)
}

// runtimeToUnstructured 把 typed Task 转为 unstructured 对象
// 参数：t → typed Task 结构体指针
// 返回：(*unstructured.Unstructured, error) → unstructured 对象或错误
func runtimeToUnstructured(t *Task) (*unstructured.Unstructured, error) {
	// typed → map[string]interface{}（K8s API Server 认识的格式）
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(t)
	if err != nil {
		return nil, err
	}
	return &unstructured.Unstructured{Object: obj}, nil
}
