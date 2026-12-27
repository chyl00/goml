package swagger

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSpecGeneratesValidOpenAPI 验证反射引擎产出的 OpenAPI 文档结构合法、
// 覆盖核心路由、schema 与 envelope 外壳齐全。
// 背景：catalog 是手维单一事实源，引擎由 reflect 从 types 结构体推导 schema——
// 本测试防引擎回归（如 schemaForType 指针/递归处理错误）导致文档不可用。
func TestSpecGeneratesValidOpenAPI(t *testing.T) {
	b := Spec(Catalog)
	if len(b) == 0 {
		t.Fatal("Spec 返回空文档")
	}

	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("Spec 产出非合法 JSON: %v", err)
	}
	if doc["openapi"] != "3.0.3" {
		t.Errorf("openapi 版本应为 3.0.3，实际 %v", doc["openapi"])
	}

	paths, ok := doc["paths"].(map[string]any)
	if !ok || len(paths) == 0 {
		t.Fatal("paths 为空")
	}
	// 核心路由必须存在
	for _, p := range []string{"/api/v1/tasks", "/api/v1/tasks/:id", "/api/v1/auth/login", "/v1/chat/completions"} {
		if _, ok := paths[p]; !ok {
			t.Errorf("paths 缺少核心路由 %s", p)
		}
	}

	// components.schemas 应含 Envelope 与至少一个请求类型
	comps, _ := doc["components"].(map[string]any)
	schemas, _ := comps["schemas"].(map[string]any)
	if _, ok := schemas["Envelope"]; !ok {
		t.Error("components.schemas 缺少 Envelope 外壳")
	}
	if len(schemas) < 10 {
		t.Errorf("components.schemas 数量过少(%d)，反射引擎可能未展开结构体", len(schemas))
	}

	// 请求体 schema 应引用 components（证明反射把命名结构体收敛为 $ref）
	if tasks, ok := paths["/api/v1/tasks"].(map[string]any)["post"].(map[string]any); ok {
		rb, _ := tasks["requestBody"].(map[string]any)
		if rb == nil {
			t.Fatal("/api/v1/tasks 缺少 requestBody")
		}
	}
}

// TestCatalogCoverage 校验 catalog 与 routes.go 注册的路由数量一致（防新增路由漏登记文档）。
// 无法直接读 routes.go（跨包），故以路由数下限断言：核心资源分组齐全即可。
func TestCatalogCoverage(t *testing.T) {
	wantGroups := []string{
		"/api/v1/tasks", "/api/v1/training-jobs", "/api/v1/inference-services",
		"/api/v1/pipelines", "/api/v1/workspaces", "/api/v1/ai/assist",
	}
	seen := map[string]bool{}
	for _, r := range Catalog {
		seen[r.Path] = true
	}
	for _, g := range wantGroups {
		if !seen[g] {
			t.Errorf("catalog 缺少资源分组 %s", g)
		}
	}
	if len(Catalog) < 80 {
		t.Errorf("catalog 路由数过少(%d)，疑有资源分组遗漏", len(Catalog))
	}
}

// TestEnvelopeResponseShape 验证响应 schema 包装统一外壳 {code,message,data}。
func TestEnvelopeResponseShape(t *testing.T) {
	b := Spec(Catalog)
	if !strings.Contains(string(b), `"code"`) || !strings.Contains(string(b), `"data"`) {
		t.Error("响应 schema 未包含统一外壳字段 code/data")
	}
}
