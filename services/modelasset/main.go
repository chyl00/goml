// Command modelasset 是模型、数据集、实验与产出血缘领域服务。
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
	if err := bootstrap.RunRole(routing.RoleModelAsset, *migrateTo, *bootstrapAdmin); err != nil {
		log.Fatal(err)
	}
}
