package logic

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"base/internal/types"
)

const sampleSearchHTML = `<html><body>
<div class="result">
  <a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fguide%3Fx%3D1">Example <b>Guide</b></a>
  <a class="result__snippet" href="https://example.com/guide">Learn <em>PyTorch</em> &amp; more</a>
</div>
<div class="result">
  <a class="result__a" href="https://docs.example.org/pytorch/load">Direct &amp; Docs</a>
  <a class="result__snippet">Direct snippet text</a>
</div>
<div class="result">
  <a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fguide%3Fx%3D1">Duplicate</a>
</div>
<div class="result">
  <a class="result__a" href="javascript:alert(1)">Bad link</a>
</div>
</body></html>`

func TestDecodeDuckDuckGoURL(t *testing.T) {
	cases := []struct {
		href string
		want string
	}{
		{"https://example.com/docs", "https://example.com/docs"},
		{"//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fguide%3Fx%3D1", "https://example.com/guide?x=1"},
		{"//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fa%2520b", "https://example.com/a%20b"},
		{"//example.com/no-scheme", "https://example.com/no-scheme"},
		{"javascript:alert(1)", ""},
		{"ftp://example.com/file", ""},
		{"https://", ""},
		{"", ""},
		{"   ", ""},
	}
	for _, tc := range cases {
		if got := decodeDuckDuckGoURL(tc.href); got != tc.want {
			t.Errorf("decodeDuckDuckGoURL(%q) = %q, want %q", tc.href, got, tc.want)
		}
	}
}

func TestCleanHTMLText(t *testing.T) {
	got := cleanHTMLText("  <b>Hello</b>\n\t<em>World</em> &amp;  friends  ")
	if got != "Hello World & friends" {
		t.Fatalf("cleanHTMLText = %q", got)
	}
	if cleanHTMLText("<span> </span>") != "" {
		t.Fatalf("tags-only text should be empty")
	}
}

func TestParseWebSearchHTML(t *testing.T) {
	sources := parseWebSearchHTML(sampleSearchHTML, 5)
	if len(sources) != 2 {
		t.Fatalf("len(sources) = %d, want 2: %#v", len(sources), sources)
	}
	if sources[0].Title != "Example Guide" || sources[0].URL != "https://example.com/guide?x=1" || sources[0].Snippet != "Learn PyTorch & more" {
		t.Fatalf("unexpected first source: %#v", sources[0])
	}
	if sources[1].Title != "Direct & Docs" || sources[1].URL != "https://docs.example.org/pytorch/load" || sources[1].Snippet != "Direct snippet text" {
		t.Fatalf("unexpected second source: %#v", sources[1])
	}
	limited := parseWebSearchHTML(sampleSearchHTML, 1)
	if len(limited) != 1 || limited[0].URL != sources[0].URL {
		t.Fatalf("maxResults=1 unexpected: %#v", limited)
	}
	if got := parseWebSearchHTML("<html>no results</html>", 5); len(got) != 0 {
		t.Fatalf("expected no results, got %#v", got)
	}
}

func TestFormatWebSourcesForPrompt(t *testing.T) {
	if formatWebSourcesForPrompt(nil) != "" {
		t.Fatalf("empty sources should format to empty string")
	}
	longSnippet := strings.Repeat("测", 405)
	text := formatWebSourcesForPrompt([]types.AISource{
		{Title: "Doc A", URL: "https://example.com/a", Snippet: "short"},
		{Title: "Doc B", URL: "https://example.com/b", Snippet: longSnippet},
	})
	for _, want := range []string{
		"[1] Doc A",
		"URL: https://example.com/a",
		"摘要: short",
		"[2] Doc B",
		"URL: https://example.com/b",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("formatted sources missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, longSnippet) {
		t.Errorf("long snippet should be truncated to 400 runes")
	}
	if !strings.Contains(text, strings.Repeat("测", 400)+"…") {
		t.Errorf("truncated snippet marker missing")
	}
}

func TestDefaultWebSearchHTTP(t *testing.T) {
	var gotMethod, gotQuery, gotContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotContentType = r.Header.Get("Content-Type")
		_ = r.ParseForm()
		gotQuery = r.Form.Get("q")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var b strings.Builder
		b.WriteString("<html><body>")
		for i := 0; i < 6; i++ {
			fmt.Fprintf(&b, `<div><a class="result__a" href="https://example.com/%d">Result %d</a><a class="result__snippet">Snippet %d</a></div>`, i, i, i)
		}
		b.WriteString("</body></html>")
		_, _ = w.Write([]byte(b.String()))
	}))
	defer srv.Close()

	sources, err := defaultWebSearch(context.Background(), srv.URL, "torch load weights_only", 0)
	if err != nil {
		t.Fatalf("defaultWebSearch error: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("method = %s, want POST", gotMethod)
	}
	if !strings.Contains(gotContentType, "application/x-www-form-urlencoded") {
		t.Fatalf("content-type = %q", gotContentType)
	}
	if gotQuery != "torch load weights_only" {
		t.Fatalf("query = %q", gotQuery)
	}
	if len(sources) != defaultWebSearchResults {
		t.Fatalf("default max results = %d, want %d", len(sources), defaultWebSearchResults)
	}
	if sources[0].URL != "https://example.com/0" || sources[0].Snippet != "Snippet 0" {
		t.Fatalf("unexpected first source: %#v", sources[0])
	}

	limited, err := defaultWebSearch(context.Background(), srv.URL, "q", 2)
	if err != nil || len(limited) != 2 {
		t.Fatalf("maxResults=2 got len=%d err=%v", len(limited), err)
	}
}

func TestDefaultWebSearchErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	if _, err := defaultWebSearch(context.Background(), srv.URL, "q", 3); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("expected status error, got %v", err)
	}

	// 非法 endpoint 触发请求构造错误
	if _, err := defaultWebSearch(context.Background(), "http://[::1", "q", 3); err == nil {
		t.Fatalf("expected invalid endpoint error")
	}

	// 默认 endpoint 为空字符串时回退到 DuckDuckGo 地址（用取消的 ctx 避免真实外网请求）
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := defaultWebSearch(ctx, "", "q", 3); err == nil {
		t.Fatalf("expected canceled context error")
	}
}
