package ratelimit

import "testing"

func TestParseRateRulesAndMatch(t *testing.T) {
	rules := parseRateRules("POST /api/v1/tasks:50,POST /api/v1/tasks/:id/cancel:5,GET /api/v1/repos/*:100")
	if len(rules) != 3 {
		t.Fatalf("want 3 rules, got %d", len(rules))
	}
	cases := []struct {
		method, path string
		ok           bool
		pattern      string
	}{
		{"POST", "/api/v1/tasks", true, "/api/v1/tasks"},
		{"POST", "/api/v1/tasks/abc123/cancel", true, "/api/v1/tasks/:id/cancel"},
		{"GET", "/api/v1/repos/r1/files/a/b", true, "/api/v1/repos/*"},
		{"POST", "/api/v1/tasks/abc123/logs", false, ""},
		{"GET", "/api/v1/tasks", false, ""},
	}
	for _, c := range cases {
		r, ok := matchRule(rules, c.method, c.path)
		if ok != c.ok || r.pattern != c.pattern {
			t.Errorf("match %s %s = (%v,%q), want (%v,%q)", c.method, c.path, ok, r.pattern, c.ok, c.pattern)
		}
	}
}

func TestParseRateRulesSkipsMalformed(t *testing.T) {
	if got := parseRateRules("bad,POST /x:abc,POST /y:0,POST /z:3"); len(got) != 1 || got[0].limit != 3 {
		t.Fatalf("unexpected rules: %+v", got)
	}
}
