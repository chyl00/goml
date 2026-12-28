package metrics

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestDeploymentMetricReferencesExist 防止 Grafana / Prometheus 告警规则引用不存在的指标。
// 背景：看板曾整体使用 inference_* 旧名，而代码实际暴露 llm_*，导致线上面板空数据。
// 真源取 internal/metrics/metrics.go 中的 Name: "..." 定义（Vec 未打点前 Gather 不会返回 family）。
func TestDeploymentMetricReferencesExist(t *testing.T) {
	src, err := os.ReadFile("metrics.go")
	if err != nil {
		t.Fatalf("read metrics.go: %v", err)
	}
	nameRe := regexp.MustCompile(`Name:\s*"([a-zA-Z0-9_:]+)"`)
	known := map[string]bool{}
	for _, m := range nameRe.FindAllStringSubmatch(string(src), -1) {
		known[m[1]] = true
	}
	if len(known) == 0 {
		t.Fatal("no metric names found in metrics.go")
	}

	files := []string{
		"../../deployments/grafana/dashboards/compute-platform.json",
		"../../deployments/alerting-rules.yml",
	}
	re := regexp.MustCompile(`\b(?:llm|ai_assist|http|tasks|training|queue|reconcile|drift)_[a-zA-Z0-9_]+\b|\bconcurrency_in_use\b`)
	checked := 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		text := string(raw)
		for _, m := range re.FindAllString(text, -1) {
			name := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(m, "_bucket"), "_sum"), "_count")
			if known[m] || known[name] {
				checked++
				continue
			}
			t.Errorf("%s references unknown metric %q (stripped %q); add it to internal/metrics or fix the query", file, m, name)
		}
	}
	if checked == 0 {
		t.Fatal("contract test did not find any metric references; regex/path may be broken")
	}
}
