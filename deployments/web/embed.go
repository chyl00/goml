package web

import (
	"embed"
	"io/fs"
)

// FS 内嵌 Vite 构建产物（dist/），由 `npm run build` 生成后随二进制发布。
// 构建顺序：cd deployments/web && npm run build → go build ./cmd/server
//
//go:embed all:dist
var FS embed.FS

// DistFS 返回 dist/ 目录内容的子文件系统（根即 dist 内部），
// 供 WithFileServer 直接以 /web 前缀挂载，避免路径多一层 dist/。
func DistFS() fs.FS {
	sub, err := fs.Sub(FS, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
