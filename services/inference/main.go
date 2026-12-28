// Command inference 是推理服务控制面（实例生命周期、发布/回滚、评测、配额与 LLM 管理）。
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
	if err := bootstrap.RunRole(routing.RoleInference, *migrateTo, *bootstrapAdmin); err != nil {
		log.Fatal(err)
	}
}
