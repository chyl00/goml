// Package migrations 内嵌本目录 SQL 迁移文件（go:embed，迁移随二进制发布）。
// 生产发布链：helm pre-install/pre-upgrade hook Job 执行 server -migrate。
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
