package migration

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
)

var schemaIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// EnsureSchema 幂等创建目标 schema（仅 schema 非 public 时执行 DDL）。
// 迁移/引导管理员以管理员账号运行，普通应用账号通过 DSN search_path 访问隔离 schema。
func EnsureSchema(db *sql.DB, schema string) error {
	schema = strings.TrimSpace(schema)
	if schema == "" || schema == "public" {
		return nil
	}
	if !schemaIdentRe.MatchString(schema) {
		return fmt.Errorf("invalid schema identifier %q", schema)
	}
	if _, err := db.Exec(`CREATE SCHEMA IF NOT EXISTS "` + schema + `"`); err != nil {
		return fmt.Errorf("create schema %s: %w", schema, err)
	}
	return nil
}
