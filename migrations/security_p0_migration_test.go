package migrations

import (
	"strings"
	"testing"
)

// TestP0SeedAccountsRemovedAndTenantColumnsAdded 防止 S-01/S-05 回退：
//   - 012 不得再写入公开默认口令账号；
//   - 042 必须包含清理历史默认哈希账号的 DELETE 与业务表归属列/项目成员表。
func TestP0SeedAccountsRemovedAndTenantColumnsAdded(t *testing.T) {
	userSQL, err := FS.ReadFile("012_user.sql")
	if err != nil {
		t.Fatalf("read 012_user.sql: %v", err)
	}
	user := string(userSQL)
	for _, forbidden := range []string{"alice-pass", "bob-pass", "INSERT INTO users"} {
		if strings.Contains(user, forbidden) {
			t.Errorf("012_user.sql must not contain %q after S-01", forbidden)
		}
	}

	secSQL, err := FS.ReadFile("042_security_p0_multitenant.sql")
	if err != nil {
		t.Fatalf("read 042_security_p0_multitenant.sql: %v", err)
	}
	sec := string(secSQL)
	for _, required := range []string{
		"DELETE FROM users",
		"ybmGXg6U3yYRS3g.eJ.IW.Q/tm.LKwgKhjfrNKZhe84QzLovlKaFa", // 仅删除未改密的初始 alice 占位符
		"ALTER TABLE model_version ADD COLUMN IF NOT EXISTS project_id",
		"ALTER TABLE model_version ADD COLUMN IF NOT EXISTS created_by",
		"ALTER TABLE experiment_data ADD COLUMN IF NOT EXISTS project_id",
		"ALTER TABLE experiment_data ADD COLUMN IF NOT EXISTS created_by",
		"ALTER TABLE export_job ADD COLUMN IF NOT EXISTS project_id",
		"ALTER TABLE export_job ADD COLUMN IF NOT EXISTS created_by",
		"ALTER TABLE inference_evaluation ADD COLUMN IF NOT EXISTS project_id",
		"ALTER TABLE inference_evaluation ADD COLUMN IF NOT EXISTS created_by",
		"CREATE TABLE IF NOT EXISTS project_members",
	} {
		if !strings.Contains(sec, required) {
			t.Errorf("042 migration missing %q", required)
		}
	}
}
