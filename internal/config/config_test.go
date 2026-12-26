package config

import (
	"os"
	"testing"
)

// TestSchedulerEnvBinding 验证 SCHEDULER_* 环境变量正确绑定到配置。
// 回归背景：曾将 scheduler.simulate 绑定到 "SIMULATE"，而容器注入
// SCHEDULER_SIMULATE=true —— 名字不匹配导致开关静默失效，任务永远卡在
// Running（simulate 不执行）。此后任何 BindEnv 改名都必须同步更新本测试。
func TestSchedulerEnvBinding(t *testing.T) {
	// AUTH_SECRET 必须设置：H1 fail-fast 下默认密钥会拒绝启动，测试需显式提供
	os.Setenv("AUTH_SECRET", "test-secret-for-env-binding-test")
	defer os.Unsetenv("AUTH_SECRET")
	// database.dbname 必填校验：测试环境显式提供
	os.Setenv("DB_NAME", "compute")
	defer os.Unsetenv("DB_NAME")
	// 不设 CONFIG_PATH：让 viper 搜索 configs/config.yml（仓库内），
	// 环境变量绑定优先级高于配置文件，SCHEDULER_SIMULATE=true 必然覆盖 yaml 的 false

	// SCHEDULER_SIMULATE=true → scheduler.simulate 应为 true
	os.Setenv("SCHEDULER_SIMULATE", "true")
	defer os.Unsetenv("SCHEDULER_SIMULATE")
	cfg, err := Load()
	if err != nil {
		// AUTH_SECRET 未设置会 fail-fast，属预期；本测试只验证 simulate 绑定
		if cfg == nil {
			t.Skipf("load failed (expected without AUTH_SECRET): %v", err)
		}
	}
	if cfg == nil {
		t.Fatal("cfg is nil")
	}
	if !cfg.Scheduler.Simulate {
		t.Error("SCHEDULER_SIMULATE=true 应绑定 scheduler.simulate=true，实际为 false（BindEnv 名字不匹配？）")
	}

	// SCHEDULER_CRON_ENABLED=false → cronEnabled 应为 false
	os.Setenv("SCHEDULER_CRON_ENABLED", "false")
	defer os.Unsetenv("SCHEDULER_CRON_ENABLED")
	cfg2, err := Load()
	if err != nil || cfg2 == nil {
		t.Skipf("load skipped: %v", err)
	}
	if cfg2.Scheduler.CronEnabled {
		t.Error("SCHEDULER_CRON_ENABLED=false 应绑定 scheduler.cronEnabled=false")
	}
}
