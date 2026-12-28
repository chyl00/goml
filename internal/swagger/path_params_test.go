package swagger

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestPathParamsGeneratedFromRouteTemplate 校验所有含 :param 的目录路由：
// 1) OpenAPI path 使用 {param} 模板语法；
// 2) 每个 {param} 都在对应操作的 parameters 中有 in=path、required=true 的定义。
func TestPathParamsGeneratedFromRouteTemplate(t *testing.T) {
	spec := Spec(Catalog)
	var doc map[string]any
	if err := json.Unmarshal(spec, &doc); err != nil {
		t.Fatalf("非法 OpenAPI JSON: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	checked := 0
	for _, r := range Catalog {
		wantPath := pathKey(r.Path)
		item, ok := paths[wantPath].(map[string]any)
		if !ok {
			t.Errorf("缺少 OpenAPI path %s（来源 %s %s）", wantPath, r.Method, r.Path)
			continue
		}
		op, ok := item[strings.ToLower(r.Method)].(map[string]any)
		if !ok {
			t.Errorf("path %s 缺少方法 %s", wantPath, strings.ToLower(r.Method))
			continue
		}
		names := pathParamNames(r.Path)
		if len(names) == 0 {
			continue
		}
		checked++
		declared := map[string]bool{}
		params, _ := op["parameters"].([]any)
		for _, raw := range params {
			p, _ := raw.(map[string]any)
			if p["in"] == "path" && p["required"] == true {
				if name, _ := p["name"].(string); name != "" {
					declared[name] = true
				}
			}
		}
		for _, name := range names {
			if !declared[name] {
				t.Errorf("%s %s 缺少路径参数定义 %q（parameters=%v）", r.Method, r.Path, name, params)
			}
		}
	}
	if checked == 0 {
		t.Fatal("Catalog 中没有任何带路径参数的路由，测试无效")
	}
}

// TestCatalogMethodsLowercase 校验 OpenAPI 方法键为小写（OpenAPI 3 规范要求）。
func TestCatalogMethodsLowercase(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(Spec(Catalog), &doc); err != nil {
		t.Fatal(err)
	}
	paths, _ := doc["paths"].(map[string]any)
	for p, raw := range paths {
		item, _ := raw.(map[string]any)
		for method := range item {
			if method != strings.ToLower(method) {
				t.Errorf("path %s 使用了非小写方法键 %q", p, method)
			}
		}
	}
}
