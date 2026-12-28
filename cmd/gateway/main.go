// Command gateway 是模型推理数据面（OpenAI 兼容 /v1、Triton /v2、路由、限流与用量统计）。
package main

import (
	"flag"
	"log"

	"base/internal/bootstrap"
	"base/internal/routing"
)

func main() {
	migrateTo := flag.String("migrate", "", "apply embedded migrations then exit")
	bootstrapAdmin := flag.String("bootstrap-admin", "", "create an admin user once then exit")
	flag.Parse()
	if err := bootstrap.RunRole(routing.RoleGateway, *migrateTo, *bootstrapAdmin); err != nil {
		log.Fatal(err)
	}
}
