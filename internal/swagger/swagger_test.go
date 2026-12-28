package swagger

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSpecGeneratesValidOpenAPI 验证反射引擎产出的 OpenAPI 文档结构合法、
// 覆盖核心路由、schema 与 envelope 外壳齐全，且同路径多方法不会被覆盖。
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
	// 核心路由必须存在，且路径参数使用 OpenAPI 标准 {param} 语法
	for _, p := range []string{"/api/v1/tasks", "/api/v1/tasks/{id}", "/api/v1/auth/login", "/v1/chat/completions"} {
		if _, ok := paths[p]; !ok {
			t.Errorf("paths 缺少核心路由 %s", p)
		}
	}

	// 同一路径的多个 HTTP 方法必须合并保存在同一个 PathItem 中
	tasks, _ := paths["/api/v1/tasks"].(map[string]any)
	if tasks == nil {
		t.Fatal("/api/v1/tasks 不是对象")
	}
	if _, ok := tasks["post"]; !ok {
		t.Error("/api/v1/tasks 缺少 POST 操作（同路径方法被覆盖？）")
	}
	if _, ok := tasks["get"]; !ok {
		t.Error("/api/v1/tasks 缺少 GET 操作（同路径方法被覆盖？）")
	}

	// 路径参数名必须取自 path tag（id），不能是字段名 ID
	taskGet, _ := paths["/api/v1/tasks/{id}"].(map[string]any)["get"].(map[string]any)
	if taskGet == nil {
		t.Fatal("/api/v1/tasks/{id} 缺少 GET 操作")
	}
	params, _ := taskGet["parameters"].([]any)
	foundID := false
	for _, raw := range params {
		p, _ := raw.(map[string]any)
		if p["in"] == "path" && p["name"] == "id" && p["required"] == true {
			foundID = true
		}
	}
	if !foundID {
		t.Errorf("GET /api/v1/tasks/{id} 缺少 path 参数 id（required=true），实际 parameters=%v", params)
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

	// 请求体 schema 应引用 components，且文档内全部 $ref 必须能解析
	if tasksPost, ok := tasks["post"].(map[string]any); ok {
		if _, has := tasksPost["requestBody"]; !has {
			t.Fatal("/api/v1/tasks POST 缺少 requestBody")
		}
	}
	assertAllRefsResolve(t, doc, schemas)
}

// assertAllRefsResolve 校验文档中每个 $ref 都指向 components.schemas 中存在的定义。
// 可捕获 schema 缓存跨调用共享导致第二次生成缺失 components 的回归。
func assertAllRefsResolve(t *testing.T, doc map[string]any, schemas map[string]any) {
	t.Helper()
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				const prefix = "#/components/schemas/"
				if !strings.HasPrefix(ref, prefix) {
					t.Errorf("非法 $ref: %s", ref)
				} else if _, ok := schemas[strings.TrimPrefix(ref, prefix)]; !ok {
					t.Errorf("悬空 $ref: %s", ref)
				}
			}
			for _, child := range x {
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(doc)
}

// TestSpecIsolatedBetweenCalls 连续生成两次必须得到等价且自包含的文档，
// 防止包级缓存污染后续调用（并发请求 /api/v1/openapi.json 场景）。
func TestSpecIsolatedBetweenCalls(t *testing.T) {
	_ = Spec(Catalog)
	second := Spec(Catalog)
	var doc map[string]any
	if err := json.Unmarshal(second, &doc); err != nil {
		t.Fatalf("第二次生成非法 JSON: %v", err)
	}
	schemas, _ := doc["components"].(map[string]any)["schemas"].(map[string]any)
	if len(schemas) < 10 {
		t.Fatalf("第二次生成 schemas 数量异常: %d", len(schemas))
	}
	assertAllRefsResolve(t, doc, schemas)
}

// TestCatalogCoverage 校验 catalog 覆盖核心资源分组，且不存在重复的 METHOD+PATH。
func TestCatalogCoverage(t *testing.T) {
	wantGroups := []string{
		"/api/v1/tasks", "/api/v1/training-jobs", "/api/v1/inference-services",
		"/api/v1/pipelines", "/api/v1/workspaces", "/api/v1/ai/assist",
		"/api/v1/model-versions", "/api/v1/experiment-data", "/api/v1/exports",
	}
	seenPath := map[string]bool{}
	seenOp := map[string]bool{}
	for _, r := range Catalog {
		seenPath[r.Path] = true
		key := r.Method + " " + r.Path
		if seenOp[key] {
			t.Errorf("catalog 存在重复操作: %s", key)
		}
		seenOp[key] = true
	}
	for _, g := range wantGroups {
		if !seenPath[g] {
			t.Errorf("catalog 缺少资源分组 %s", g)
		}
	}
	if len(Catalog) < 120 {
		t.Errorf("catalog 路由数过少(%d)，疑有资源分组遗漏", len(Catalog))
	}
}

// TestCatalogIDEAndExperimentRoutes 覆盖实验管理/IDE 中新增且前端已调用的路由。
func TestCatalogIDEAndExperimentRoutes(t *testing.T) {
	want := []string{
		"GET /api/v1/model-versions/ablation-groups",
		"POST /api/v1/model-versions/:id/archive",
		"GET /api/v1/experiment-data/:id/lineage",
		"GET /api/v1/exports/:id/download",
		"PUT /api/v1/workspaces/:id",
		"PUT /api/v1/repos/:id",
		"GET /api/v1/repos/:id/file",
		"PUT /api/v1/repos/:id/file",
		"DELETE /api/v1/repos/:id/file",
		"POST /api/v1/repos/:id/fs/mkdir",
		"POST /api/v1/repos/:id/fs/move",
		"GET /api/v1/repos/:id/commits/:hash",
		"POST /api/v1/repos/:id/commits/:hash/rollback",
		"GET /api/v1/repos/:id/experiment-runs/:runId",
		"POST /api/v1/repos/:id/experiment-runs/:runId/cancel",
		"GET /api/v1/ai/assist/config",
	}
	seen := map[string]bool{}
	for _, r := range Catalog {
		seen[r.Method+" "+r.Path] = true
	}
	for _, w := range want {
		if !seen[w] {
			t.Errorf("catalog 缺少路由 %s", w)
		}
	}
}

// TestEnvelopeResponseShape 验证响应 schema 包装统一外壳 {code,message,data}。
func TestEnvelopeResponseShape(t *testing.T) {
	b := Spec(Catalog)
	if !strings.Contains(string(b), `"code"`) || !strings.Contains(string(b), `"data"`) {
		t.Error("响应 schema 未包含统一外壳字段 code/data")
	}
}
