// Package swagger 从路由目录 + 反射生成 OpenAPI 3.0 文档，并提供 Swagger UI。
// 设计动机：项目有 ~100 条路由、手写 OpenAPI 文档极易与代码漂移。
// 收敛为单目录（catalog.go）+ 反射引擎（本文件）：请求/响应 schema 由 reflect
// 从 types 包结构体自动推导，新增字段无需改文档；目录只维护 method/path/角色/类型指针。
package swagger

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"

	"base/internal/types"
)

// Route 一条 API 路由的文档元数据。
type Route struct {
	Method  string       // GET/POST/PUT/DELETE
	Path    string       // 完整路径（含 /api/v1 前缀）
	Summary string       // 端点说明
	Req     reflect.Type // 请求体类型（GET/DELETE 通常为路径参数类型，可为 nil）
	Resp    reflect.Type // 响应 data 载荷类型（nil = 通用 object）
	Role    string       // 所需角色（admin/viewer/submit；空 = 免鉴权）
	SSE     bool         // 是否流式（SSE）响应
}

// OpenAPI 3.0 文档根对象
type openAPIDoc struct {
	OpenAPI    string                   `json:"openapi"`
	Info       map[string]any           `json:"info"`
	Servers    []map[string]any         `json:"servers"`
	Paths      map[string]map[string]op `json:"paths"`
	Components map[string]any           `json:"components,omitempty"`
}

// op 单个操作
type op struct {
	Summary     string         `json:"summary"`
	OperationID string         `json:"operationId"`
	Responses   map[string]any `json:"responses"`
	Tags        []string       `json:"tags,omitempty"`
	Parameters  []param        `json:"parameters,omitempty"`
	RequestBody any            `json:"requestBody,omitempty"`
}

type param struct {
	Name        string `json:"name"`
	In          string `json:"in"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required"`
	Schema      schema `json:"schema"`
}

type schema struct {
	Type            string             `json:"type,omitempty"`
	Format          string             `json:"format,omitempty"`
	Items           *schema            `json:"items,omitempty"`
	Properties      map[string]*schema `json:"properties,omitempty"`
	Required        []string           `json:"required,omitempty"`
	AdditionalProps *schema            `json:"additionalProperties,omitempty"`
	Ref             string             `json:"$ref,omitempty"`
	Description     string             `json:"description,omitempty"`
	Enum            []string           `json:"enum,omitempty"`
}

// ---- 反射：从 reflect.Type 构建 schema ----

// schemaForType 递归构建 schema；自引用结构体用 $ref 截断。
// 命名结构体：优先落 components，用 $ref（文档紧凑 + 防递归）。
func (d *builder) schemaForType(t reflect.Type) *schema {
	if t.Kind() == reflect.Ptr {
		return d.schemaForType(t.Elem())
	}
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		if t != reflect.TypeOf([]byte{}) {
			return d.primitive(t)
		}
	}
	if t.Kind() == reflect.Map {
		return d.primitive(t)
	}
	if t.Kind() == reflect.Struct && t.PkgPath() == "base/internal/types" {
		if name, ok := d.schemaCache[t]; ok {
			return &schema{Ref: "#/components/schemas/" + name}
		}
		d.schemaCache[t] = t.Name()
		s := d.buildStruct(t)
		d.components[t.Name()] = *s
		return &schema{Ref: "#/components/schemas/" + t.Name()}
	}
	return d.primitive(t)
}

// buildStruct 构建结构体 schema（字段按 json tag）
func (d *builder) buildStruct(t reflect.Type) *schema {
	s := &schema{Type: "object", Properties: map[string]*schema{}}
	required := []string{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, desc, requiredField := fieldMeta(f)
		if name == "" {
			continue // 无 json tag 且非导出语义字段，跳过
		}
		if requiredField {
			required = append(required, name)
		}
		if desc != "" {
			d.setDesc(s, name, desc)
		}
		s.Properties[name] = d.schemaForType(f.Type)
	}
	if len(required) > 0 {
		sort.Strings(required)
		s.Required = required
	}
	return s
}

// fieldMeta 解析 json tag：返回属性名、可选描述、是否必填。
// go-zero 约定：json:"name,optional" = 可选；无 optional = 必填。
func fieldMeta(f reflect.StructField) (name, desc string, required bool) {
	tag := f.Tag.Get("json")
	if tag == "" {
		return "", "", false
	}
	parts := strings.Split(tag, ",")
	name = parts[0]
	if name == "" || name == "-" {
		return "", "", false
	}
	required = !strings.Contains(tag, "optional")
	// path tag 字段是路径参数（GET/DELETE），在 body schema 中标注为路径参数来源
	if f.Tag.Get("path") != "" {
		desc = "路径参数"
	}
	return name, desc, required
}

func (d *builder) setDesc(s *schema, name, desc string) {
	if s.Properties == nil {
		return
	}
	if p := s.Properties[name]; p != nil && p.Ref == "" {
		p.Description = desc
	}
}

// primitive 处理基本类型 / 切片 / map / time.Time
func (d *builder) primitive(t reflect.Type) *schema {
	switch t.Kind() {
	case reflect.String:
		if t == reflect.TypeOf(time.Time{}) {
			return &schema{Type: "string", Format: "date-time"}
		}
		return &schema{Type: "string"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return &schema{Type: "integer", Format: "int64"}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &schema{Type: "integer", Format: "int64"}
	case reflect.Float32, reflect.Float64:
		return &schema{Type: "number"}
	case reflect.Bool:
		return &schema{Type: "boolean"}
	case reflect.Slice, reflect.Array:
		if t == reflect.TypeOf([]byte{}) {
			return &schema{Type: "string", Format: "byte"}
		}
		return &schema{Type: "array", Items: d.schemaForType(t.Elem())}
	case reflect.Map:
		return &schema{
			Type: "object",
			AdditionalProps: &schema{
				Type: d.primitive(t.Elem()).Type,
			},
		}
	case reflect.Struct:
		// 非 types 包结构体（如 mlflow DTO）→ 展开内联 object
		if t == reflect.TypeOf(time.Time{}) {
			return &schema{Type: "string", Format: "date-time"}
		}
		return d.buildStruct(t)
	default:
		return &schema{Type: "string"}
	}
}

// ---- 文档组装 ----

type builder struct {
	components  map[string]schema
	schemaCache map[reflect.Type]string
}

// Spec 构建完整 OpenAPI 文档
func Spec(routes []Route) []byte {
	d := &builder{components: map[string]schema{}, schemaCache: map[reflect.Type]string{}}
	d.components["Envelope"] = *d.schemaForType(reflect.TypeOf(types.Envelope{}))

	paths := map[string]map[string]op{}
	for _, r := range routes {
		o := op{
			Summary:     r.Summary,
			OperationID: slug(r.Method, r.Path),
			Tags:        []string{tagOf(r.Path)},
		}
		if r.Role != "" {
			o.Parameters = append(o.Parameters, authParam())
		}
		// 路径参数：统一从路由模板 :param 解析，字段类型尽量复用 Req 的 path/json tag 定义。
		// 这样无论 Req 是否只含路径字段，OpenAPI 的 {param} 与 parameters 始终一一对应。
		o.Parameters = append(o.Parameters, d.pathParams(r)...)
		// 请求体：有 Req 且非纯路径参数类型时挂 body
		if r.Req != nil && !isPathOnly(r.Req) {
			o.RequestBody = map[string]any{
				"required": true,
				"content": map[string]any{
					"application/json": map[string]any{"schema": d.schemaForType(r.Req)},
				},
			}
		}
		// 响应：统一 envelope{code,message,data}
		dataRef := d.dataSchema(r.Resp)
		o.Responses = map[string]any{
			"200": map[string]any{
				"description": "成功",
				"content": map[string]any{
					"application/json": map[string]any{"schema": d.envelopeSchema(dataRef)},
				},
			},
			"401": map[string]any{"description": "未认证 / token 过期"},
			"403": map[string]any{"description": "权限不足"},
			"422": map[string]any{"description": "请求参数校验失败"},
		}
		if r.SSE {
			o.Responses["200"] = map[string]any{
				"description": "流式响应（SSE）",
				"content": map[string]any{
					"text/event-stream": map[string]any{"schema": d.envelopeSchema(dataRef)},
				},
			}
		}
		key := pathKey(r.Path)
		if paths[key] == nil {
			paths[key] = map[string]op{}
		}
		paths[key][strings.ToLower(r.Method)] = o
	}

	doc := openAPIDoc{
		OpenAPI: "3.0.3",
		Info: map[string]any{
			"title":       "Mini Compute Platform API",
			"version":     "1.0.0",
			"description": "训练任务 / MLflow / 推理网关 / IDE 工作台统一 API。响应统一外壳 {code,msg,data}；code=0 成功；校验失败 code=400。",
		},
		Servers: []map[string]any{
			{"url": "/", "description": "当前服务"},
		},
		Paths:      paths,
		Components: map[string]any{"schemas": d.components},
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return b
}

// dataSchema 响应 data 载荷 schema（未声明类型则通用 object）
func (d *builder) dataSchema(t reflect.Type) *schema {
	if t == nil {
		return &schema{Type: "object"}
	}
	return d.schemaForType(t)
}

// envelopeSchema 包装统一外壳
func (d *builder) envelopeSchema(data *schema) schema {
	return schema{
		Type: "object",
		Properties: map[string]*schema{
			"code": {Type: "integer"},
			"msg":  {Type: "string"},
			"data": data,
		},
		Required: []string{"code", "data"},
	}
}

// pathParams 从路由模板解析 :param 路径参数，并复用 Req 中 path tag 字段的类型/描述。
func (d *builder) pathParams(r Route) []param {
	names := pathParamNames(r.Path)
	if len(names) == 0 {
		return nil
	}
	typed := map[string]reflect.StructField{}
	if r.Req != nil && r.Req.Kind() == reflect.Struct {
		for i := 0; i < r.Req.NumField(); i++ {
			f := r.Req.Field(i)
			if tag := f.Tag.Get("path"); tag != "" {
				typed[tag] = f
			}
		}
	}
	out := make([]param, 0, len(names))
	for _, name := range names {
		p := param{Name: name, In: "path", Required: true, Schema: schema{Type: "string"}}
		if f, ok := typed[name]; ok {
			p.Schema = *d.schemaForType(f.Type)
		}
		out = append(out, p)
	}
	return out
}

// pathParamNames 返回 go-zero 路由模板中 :param 的参数名（按出现顺序）。
func pathParamNames(path string) []string {
	var names []string
	for _, seg := range strings.Split(path, "/") {
		if strings.HasPrefix(seg, ":") && len(seg) > 1 {
			names = append(names, seg[1:])
		}
	}
	return names
}

func authParam() param {
	return param{Name: "Authorization", In: "header", Required: true, Schema: schema{Type: "string"},
		Description: "Bearer <JWT>（viewer/submit 角色）"}
}

func isPathOnly(t reflect.Type) bool {
	if t == nil {
		return true
	}
	hasBody := false
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).Tag.Get("path") == "" {
			hasBody = true
		}
	}
	return !hasBody
}

// pathKey 把 go-zero 的 :param 路径语法转换为 OpenAPI 的 {param} 模板语法。
func pathKey(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		if strings.HasPrefix(seg, ":") && len(seg) > 1 {
			parts[i] = "{" + seg[1:] + "}"
		}
	}
	return strings.Join(parts, "/")
}
func slug(method, path string) string {
	p := strings.Trim(path, "/")
	p = strings.ReplaceAll(p, "/", "_")
	p = strings.ReplaceAll(p, ":", "")
	return strings.ToLower(method) + "_" + p
}
func tagOf(path string) string {
	p := strings.TrimPrefix(path, "/api/v1/")
	if i := strings.IndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return p
}

// ---- HTTP handlers ----

// JSONHandler 返回 OpenAPI JSON（免鉴权，供文档工具/客户端代码生成消费）
func JSONHandler(routes []Route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write(Spec(routes))
	}
}

// UIPath 返回 Swagger UI HTML（CDN 加载，免鉴权，便于浏览器直接浏览）
func UIHTML() []byte {
	return []byte(`<!DOCTYPE html>
<html lang="zh">
<head>
<meta charset="utf-8"/>
<title>Mini Compute Platform API</title>
<link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css"/>
</head>
<body>
<div id="swagger-ui"></div>
<script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
<script>
window.onload = () => SwaggerUIBundle({
  url: "/api/v1/openapi.json",
  dom_id: "#swagger-ui",
  deepLinking: true,
  presets: [SwaggerUIBundle.presets.apis],
});
</script>
</body>
</html>`)
}
