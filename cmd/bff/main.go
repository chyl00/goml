// Command bff 是平台统一入口（内嵌 Web UI + 反向代理到各领域微服务）。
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
	if err := bootstrap.RunRole(routing.RoleBFF, *migrateTo, *bootstrapAdmin); err != nil {
		log.Fatal(err)
	}
}
