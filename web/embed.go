//go:build embed_web

package web

import (
	"embed"
	"io/fs"
)

// FS 内嵌 Vite 构建产物（dist/），由 `npm run build` 生成后随二进制发布。
// 仅 bff / server 角色以 `-tags embed_web` 构建时启用。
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
