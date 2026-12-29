//go:build !embed_web

package web

import (
	"embed"
	"io/fs"
)

// FS 在未启用 embed_web 构建标签时为空文件系统占位；
// 非前端角色（BFF/server 之外的 9 个服务）无需构建或打包 web/dist。
var FS embed.FS

// DistFS 返回空子文件系统；真实 Web UI 仅由启用 embed_web 的 bff/server 内嵌。
func DistFS() fs.FS {
	sub, err := fs.Sub(FS, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
