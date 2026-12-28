// Command openapi-gen 从 internal/swagger.Catalog + 反射引擎生成 docs/openapi.yaml。
// Catalog 与运行时路由由 handler 一致性测试强制对齐，因此本文件是派生产物，不手改。
//
// 用法：
//
//	go run ./cmd/openapi-gen            # 生成 docs/openapi.yaml
//	go run ./cmd/openapi-gen -check     # 校验 docs/openapi.yaml 是否与代码一致（CI 用）
//	go run ./cmd/openapi-gen -out x.yaml
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	yaml "gopkg.in/yaml.v2"

	"base/internal/swagger"
)

func main() {
	out := flag.String("out", "docs/openapi.yaml", "output OpenAPI YAML file")
	check := flag.Bool("check", false, "check whether the output file is up to date")
	flag.Parse()

	raw := swagger.Spec(swagger.Catalog)
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		fmt.Fprintf(os.Stderr, "openapi-gen: unmarshal spec: %v\n", err)
		os.Exit(1)
	}
	yb, err := yaml.Marshal(doc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "openapi-gen: marshal yaml: %v\n", err)
		os.Exit(1)
	}

	if *check {
		cur, err := os.ReadFile(*out)
		if err != nil {
			fmt.Fprintf(os.Stderr, "openapi-gen: read %s: %v\n", *out, err)
			os.Exit(1)
		}
		if !bytes.Equal(cur, yb) {
			fmt.Fprintf(os.Stderr, "openapi-gen: %s is out of date; run `go run ./cmd/openapi-gen`\n", *out)
			os.Exit(1)
		}
		fmt.Printf("openapi-gen: %s is up to date\n", *out)
		return
	}
	if err := os.WriteFile(*out, yb, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "openapi-gen: write %s: %v\n", *out, err)
		os.Exit(1)
	}
	fmt.Printf("openapi-gen: wrote %s (%d bytes)\n", *out, len(yb))
}
