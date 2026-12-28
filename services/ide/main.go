// Command ide 是在线 IDE、代码仓库、工作空间与 AI 辅助领域服务。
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
	if err := bootstrap.RunRole(routing.RoleIDE, *migrateTo, *bootstrapAdmin); err != nil {
		log.Fatal(err)
	}
}
