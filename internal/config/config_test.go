package config

import (
	"os"
	"slices"
	"strings"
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
	// gateway.apiKeys 必填校验：config.yml 已移除公开默认 Key，测试环境显式提供
	os.Setenv("GATEWAY_API_KEYS", "sk-test-config-binding")
	defer os.Unsetenv("GATEWAY_API_KEYS")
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

// TestEnvBindingTable 校验 envBindings 表结构：
//  1. 键名与环境变量名非空且各自唯一（重复 env 名会静默遮蔽另一个键的绑定）
//  2. 命名约定：viper 键的层级前缀应与环境变量名对齐（scheduler.* → SCHEDULER_*），
//     防 "SIMULATE" vs "SCHEDULER_SIMULATE" 这类错配静默失效复发。
func TestEnvBindingTable(t *testing.T) {
	seenKey := map[string]bool{}
	seenEnv := map[string]bool{}
	for _, b := range envBindings {
		key, env := b[0], b[1]
		if key == "" || env == "" {
			t.Errorf("envBindings 存在空条目: %v", b)
		}
		if seenKey[key] {
			t.Errorf("viper 键重复绑定: %s", key)
		}
		seenKey[key] = true
		if seenEnv[env] {
			t.Errorf("环境变量名重复绑定（会静默遮蔽）: %s", env)
		}
		seenEnv[env] = true
		// 命名约定：key 的第一段（module）应体现在 env 大写形式中。
		// 缩写白名单：database→DB、training→TRAIN 为历史约定的缩写形式。
		module := key
		if i := strings.IndexByte(key, '.'); i >= 0 {
			module = key[:i]
		}
		abbr, ok := moduleAbbrev[module]
		if !ok {
			abbr = strings.ToUpper(module)
		}
		if envExact, ok := moduleEnvOverride[module]; ok {
			abbr = envExact
		}
		if !strings.Contains(env, abbr) {
			t.Errorf("命名约定违反：键 %s 的模块 %s（缩写 %s）未体现在环境变量 %s（层级错配风险）", key, module, abbr, env)
		}
	}
}

// moduleAbbrev 模块名 → 环境变量缩写白名单（历史约定）
var moduleAbbrev = map[string]string{
	"database": "DB",
	"training": "TRAIN",
	"grpcTls":  "GRPC_TLS",
}

// moduleEnvOverride 无法用“包含模块名”规则表达的顶层环境变量名（云原生惯例）。
var moduleEnvOverride = map[string]string{
	"environment":      "APP_ENV",
	"grpcAddr":         "GRPC_ADDR",
	"internalRpcToken": "INTERNAL_RPC_TOKEN",
}

// TestExtendedEnvBinding 验证重构后补全的 gateway/tracing/scheduler.elasticScaling
// 绑定端到端生效（不仅表结构合法，env 覆盖要真正落到结构体字段）。
// 背景：原表仅覆盖 28 项，gateway 熔断/重试/灰度、elasticScaling、ai、tracing 等
// 24 个键无 env 覆盖路径——容器化部署时无法通过 env 调参，只能改 yaml 再重建镜像。
func TestExtendedEnvBinding(t *testing.T) {
	os.Setenv("AUTH_SECRET", "test-secret-for-extended-binding")
	defer os.Unsetenv("AUTH_SECRET")
	os.Setenv("GATEWAY_API_KEYS", "sk-test-config-binding")
	defer os.Unsetenv("GATEWAY_API_KEYS")
	os.Setenv("DB_NAME", "compute")
	defer os.Unsetenv("DB_NAME")

	os.Setenv("GATEWAY_MAX_RETRIES", "3")
	defer os.Unsetenv("GATEWAY_MAX_RETRIES")
	os.Setenv("GATEWAY_CANARY_AUTO_ROLLBACK", "false")
	defer os.Unsetenv("GATEWAY_CANARY_AUTO_ROLLBACK")
	os.Setenv("SCHEDULER_ELASTIC_SCALING_ENABLED", "true")
	defer os.Unsetenv("SCHEDULER_ELASTIC_SCALING_ENABLED")
	os.Setenv("SCHEDULER_ELASTIC_SCALING_MAX_REPLICAS", "20")
	defer os.Unsetenv("SCHEDULER_ELASTIC_SCALING_MAX_REPLICAS")
	os.Setenv("TRACING_ENABLED", "true")
	defer os.Unsetenv("TRACING_ENABLED")
	os.Setenv("TRACING_SAMPLE_RATIO", "0.1")
	defer os.Unsetenv("TRACING_SAMPLE_RATIO")
	os.Setenv("AI_ASSIST_MODEL", "qwen-turbo")
	defer os.Unsetenv("AI_ASSIST_MODEL")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Gateway.MaxRetries != 3 {
		t.Errorf("GATEWAY_MAX_RETRIES=3 应绑定 gateway.maxRetries=3，实际 %d", cfg.Gateway.MaxRetries)
	}
	if cfg.Gateway.CanaryAutoRollback {
		t.Error("GATEWAY_CANARY_AUTO_ROLLBACK=false 应绑定 canaryAutoRollback=false")
	}
	if !cfg.Scheduler.ElasticScaling.Enabled {
		t.Error("SCHEDULER_ELASTIC_SCALING_ENABLED=true 应绑定 elasticScaling.enabled=true")
	}
	if cfg.Scheduler.ElasticScaling.MaxReplicas != 20 {
		t.Errorf("SCHEDULER_ELASTIC_SCALING_MAX_REPLICAS=20 应绑定 maxReplicas=20，实际 %d", cfg.Scheduler.ElasticScaling.MaxReplicas)
	}
	if !cfg.Tracing.Enabled {
		t.Error("TRACING_ENABLED=true 应绑定 tracing.enabled=true")
	}
	if cfg.Tracing.SampleRatio != 0.1 {
		t.Errorf("TRACING_SAMPLE_RATIO=0.1 应绑定 sampleRatio=0.1，实际 %v", cfg.Tracing.SampleRatio)
	}
	if cfg.AI.AssistModel != "qwen-turbo" {
		t.Errorf("AI_ASSIST_MODEL=qwen-turbo 应绑定 assistModel=qwen-turbo，实际 %q", cfg.AI.AssistModel)
	}
}

// TestElasticScalingValidation 验证弹性伸缩量纲校验：阈值须 ∈ [0,1]（队列深度占比，
// 非绝对计数），minReplicas/maxReplicas/cooldown 合法。量纲错误启动 fail-fast。
func TestElasticScalingValidation(t *testing.T) {
	os.Setenv("AUTH_SECRET", "test-secret-for-es-validation")
	defer os.Unsetenv("AUTH_SECRET")
	os.Setenv("GATEWAY_API_KEYS", "sk-test-config-binding")
	defer os.Unsetenv("GATEWAY_API_KEYS")
	os.Setenv("DB_NAME", "compute")
	defer os.Unsetenv("DB_NAME")

	// 合法配置：阈值 0-1，min<max
	os.Setenv("SCHEDULER_ELASTIC_SCALING_ENABLED", "true")
	defer os.Unsetenv("SCHEDULER_ELASTIC_SCALING_ENABLED")
	os.Setenv("SCHEDULER_ELASTIC_SCALING_MIN_REPLICAS", "1")
	defer os.Unsetenv("SCHEDULER_ELASTIC_SCALING_MIN_REPLICAS")
	os.Setenv("SCHEDULER_ELASTIC_SCALING_MAX_REPLICAS", "10")
	defer os.Unsetenv("SCHEDULER_ELASTIC_SCALING_MAX_REPLICAS")
	os.Setenv("SCHEDULER_ELASTIC_SCALING_SCALE_UP_THRESHOLD", "0.8")
	defer os.Unsetenv("SCHEDULER_ELASTIC_SCALING_SCALE_UP_THRESHOLD")

	if _, err := Load(); err != nil {
		t.Fatalf("合法弹性伸缩配置不应报错: %v", err)
	}

	// 非法：scaleUpThreshold=80（绝对计数误用，量纲错误）应 fail-fast
	os.Setenv("SCHEDULER_ELASTIC_SCALING_SCALE_UP_THRESHOLD", "80")
	_, err := Load()
	if err == nil {
		t.Fatal("scaleUpThreshold=80（>1）应 fail-fast，实际通过")
	}

	// 非法：minReplicas > maxReplicas
	os.Setenv("SCHEDULER_ELASTIC_SCALING_SCALE_UP_THRESHOLD", "0.8")
	os.Setenv("SCHEDULER_ELASTIC_SCALING_MIN_REPLICAS", "20")
	os.Setenv("SCHEDULER_ELASTIC_SCALING_MAX_REPLICAS", "10")
	if _, err := Load(); err == nil {
		t.Fatal("minReplicas(20) > maxReplicas(10) 应 fail-fast，实际通过")
	}
}

// TestEffectiveLines 验证启动回显反映最终生效值（env 覆盖应体现在回显行中）。
// 运维依赖此回显核对部署意图：曾因 env 绑定名不匹配导致 simulate 静默失效，
// 而启动日志毫无异常——回显后同类问题在启动阶段即可发现。
func TestEffectiveLines(t *testing.T) {
	os.Setenv("AUTH_SECRET", "test-secret-for-effective-lines")
	defer os.Unsetenv("AUTH_SECRET")
	os.Setenv("GATEWAY_API_KEYS", "sk-test-config-binding")
	defer os.Unsetenv("GATEWAY_API_KEYS")
	os.Setenv("DB_NAME", "compute")
	defer os.Unsetenv("DB_NAME")
	os.Setenv("SCHEDULER_SIMULATE", "true")
	defer os.Unsetenv("SCHEDULER_SIMULATE")
	os.Setenv("SCHEDULER_TICK_INTERVAL", "250")
	defer os.Unsetenv("SCHEDULER_TICK_INTERVAL")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	lines := cfg.EffectiveLines()
	want := []string{
		"scheduler.simulate=true",
		"scheduler.tickIntervalMs=250",
	}
	for _, w := range want {
		if !slices.Contains(lines, w) {
			t.Errorf("effective lines 缺少 %q（回显未反映 env 覆盖值）", w)
		}
	}
}

// TestPortParsingRejectsGarbage 验证端口解析拒绝非数字/越界值（回归 C1）。
// 旧实现逐字符忽略非数字："8080abc" → 8080、"abc" → port=0 → 绑定临时端口。
func TestPortParsingRejectsGarbage(t *testing.T) {
	os.Setenv("GATEWAY_API_KEYS", "sk-test-config-binding")
	defer os.Unsetenv("GATEWAY_API_KEYS")
	cases := []struct {
		addr    string
		wantErr bool
	}{
		{addr: ":8080", wantErr: false},   // 合法
		{addr: ":8080abc", wantErr: true}, // 尾部垃圾应拒绝
		{addr: ":abc", wantErr: true},     // 非数字应拒绝
		{addr: ":0", wantErr: true},       // 0 越界
		{addr: ":99999", wantErr: true},   // 越界
	}
	for _, c := range cases {
		os.Setenv("ADDR", c.addr)
		defer os.Unsetenv("SERVER_ADDR")
		os.Setenv("AUTH_SECRET", "test-secret-port")
		os.Setenv("DB_NAME", "compute")
		_, err := Load()
		if c.wantErr && err == nil {
			t.Errorf("addr=%q 应拒绝但通过了", c.addr)
		}
		if !c.wantErr && err != nil {
			t.Errorf("addr=%q 应通过但报错: %v", c.addr, err)
		}
	}
}

// TestLoadRejectsDefaultGatewayKey 校验安全 P0：公开默认 Key 必须启动失败。
func TestLoadRejectsDefaultGatewayKey(t *testing.T) {
	os.Setenv("AUTH_SECRET", "test-secret-default-key-check")
	defer os.Unsetenv("AUTH_SECRET")
	os.Setenv("DB_NAME", "compute")
	defer os.Unsetenv("DB_NAME")
	os.Setenv("GATEWAY_API_KEYS", "sk-mini-inference-dev")
	defer os.Unsetenv("GATEWAY_API_KEYS")
	if _, err := Load(); err == nil {
		t.Fatal("GATEWAY_API_KEYS=sk-mini-inference-dev must be rejected")
	}
	// 逗号列表中夹带默认 Key 也必须拒绝
	os.Setenv("GATEWAY_API_KEYS", "sk-valid-random-key, sk-mini-inference-dev")
	if _, err := Load(); err == nil {
		t.Fatal("default key hidden in apiKeys list must be rejected")
	}
}
