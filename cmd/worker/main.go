// Command worker 是后台任务执行器与 K8s 控制器（独立于 API 进程部署）。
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
	if err := bootstrap.RunRole(routing.RoleWorker, *migrateTo, *bootstrapAdmin); err != nil {
		log.Fatal(err)
	}
}
