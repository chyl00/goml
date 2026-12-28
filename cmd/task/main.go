// Command task 是任务调度、定时任务与集群管理领域服务。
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
	if err := bootstrap.RunRole(routing.RoleTask, *migrateTo, *bootstrapAdmin); err != nil {
		log.Fatal(err)
	}
}
