// Command server 是 Mini Compute Platform 的入口。
//
// 阶段演进路线（三阶段落地点）：
//
//	阶段 1：REST API + PG 状态机 —— 对外契约已通
//	阶段 2：client-go —— Submit 后向 K8s 下发 Job，Controller 回写同步回 PG
//	阶段 3：Redis —— 队列消费、并发限流、幂等缓存
//
// HTTP 框架：go-zero（types/svc/handler/logic/routes 五层分层）。
// 启动：go run ./services/server   （需先执行 migrations/001_init.sql + 002_extensions.sql）
//
// 本文件仅保留 CLI 入口；依赖装配见 internal/bootstrap，后台循环见 internal/worker。
package main

import (
	"flag"
	"log"

	"base/internal/bootstrap"
)

func main() {
	// ---- CLI 参数 ----
	// -migrate：执行内嵌迁移后退出（Helm release hook Job 调用）
	// -bootstrap-admin：执行迁移并一次性创建管理员账号（密码取 BOOTSTRAP_ADMIN_PASSWORD，缺省随机生成并仅打印一次）
	migrateTo := flag.String("migrate", "", "apply embedded migrations then exit (empty = run server)")
	bootstrapAdmin := flag.String("bootstrap-admin", "", "create an admin user once (password from BOOTSTRAP_ADMIN_PASSWORD or generated) then exit")
	role := flag.String("role", "all", "service role: all|bff|identity|task|training|modelasset|inference|ide|governance|gateway|worker")
	flag.Parse()
	if err := bootstrap.RunRole(*role, *migrateTo, *bootstrapAdmin); err != nil {
		log.Fatal(err)
	}
}
