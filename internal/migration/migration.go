// Package migration 按序应用内嵌 SQL 迁移（幂等：IF NOT EXISTS / ON CONFLICT）。
// 供 server -migrate 子命令与 Helm release hook Job 调用。
package migration

import (
	"database/sql"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"base/migrations"
)

// Apply 按文件名顺序应用全部迁移（migrations/*.sql）
func Apply(db *sql.DB) error {
	entries, err := fs.ReadDir(migrations.FS, "migrations")
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		content, err := migrations.FS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		if _, err := db.Exec(string(content)); err != nil {
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
	}
	return nil
}
