// Command governance 是项目、审计、看板、收藏与推理治理领域服务。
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
	if err := bootstrap.RunRole(routing.RoleGovernance, *migrateTo, *bootstrapAdmin); err != nil {
		log.Fatal(err)
	}
}
