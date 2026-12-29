package logic

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"base/internal/types"
)

const sampleBingRSS = `<?xml version="1.0" encoding="utf-8" ?><rss version="2.0"><channel><title>必应：pytorch weights_only</title>
<item>
  <title>&lt;b&gt;PyTorch&lt;/b&gt; Docs</title>
  <link>https://pytorch.org/docs/stable/</link>
  <description>Learn &amp; use PyTorch&ensp;tensors &middot; GPU</description>
</item>
<item>
  <title>Example Guide</title>
  <link>https://example.org/guide?x=1</link>
  <description>Second snippet</description>
</item>
<item>
  <title>Duplicate</title>
  <link>https://pytorch.org/docs/stable/</link>
  <description>duplicate should be dropped</description>
</item>
<item>
  <title>Bad link</title>
  <link>javascript:alert(1)</link>
  <description>bad should be dropped</description>
</item>
</channel></rss>`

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

	// 默认 endpoint 为空字符串时回退到 Bing 地址（用取消的 ctx 避免真实外网请求）
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := defaultWebSearch(ctx, "", "q", 3); err == nil {
		t.Fatalf("expected canceled context error")
	}
}

func TestParseBingRSS(t *testing.T) {
	sources, err := parseBingRSS([]byte(sampleBingRSS), 5)
	if err != nil {
		t.Fatalf("parseBingRSS error: %v", err)
	}
	if len(sources) != 2 {
		t.Fatalf("len(sources) = %d, want 2: %#v", len(sources), sources)
	}
	if sources[0].Title != "PyTorch Docs" || sources[0].URL != "https://pytorch.org/docs/stable/" || sources[0].Snippet != "Learn & use PyTorch tensors · GPU" {
		t.Fatalf("unexpected first source: %#v", sources[0])
	}
	if sources[1].Title != "Example Guide" || sources[1].URL != "https://example.org/guide?x=1" || sources[1].Snippet != "Second snippet" {
		t.Fatalf("unexpected second source: %#v", sources[1])
	}
	limited, err := parseBingRSS([]byte(sampleBingRSS), 1)
	if err != nil || len(limited) != 1 || limited[0].URL != sources[0].URL {
		t.Fatalf("maxResults=1 unexpected: sources=%#v err=%v", limited, err)
	}
	if _, err := parseBingRSS([]byte("<html>blocked</html>"), 5); err == nil {
		t.Fatalf("expected parse error for non-RSS body")
	}
	empty, err := parseBingRSS([]byte(`<?xml version="1.0"?><rss version="2.0"><channel></channel></rss>`), 5)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty rss got sources=%#v err=%v", empty, err)
	}
}

func TestDecodeBingURL(t *testing.T) {
	encoded := "a1" + base64.RawURLEncoding.EncodeToString([]byte("https://example.com/bing?x=1"))
	cases := []struct {
		href string
		want string
	}{
		{"https://example.com/docs", "https://example.com/docs"},
		{"https://www.bing.com/ck/a?u=" + encoded + "&ntb=1", "https://example.com/bing?x=1"},
		{"//example.com/no-scheme", "https://example.com/no-scheme"},
		{"javascript:alert(1)", ""},
		{"ftp://example.com/file", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := decodeBingURL(tc.href); got != tc.want {
			t.Errorf("decodeBingURL(%q) = %q, want %q", tc.href, got, tc.want)
		}
	}
}

func TestDefaultWebSearchBingRSS(t *testing.T) {
	var gotMethod, gotQuery, gotFormat, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotQuery = r.URL.Query().Get("q")
		gotFormat = r.URL.Query().Get("format")
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		_, _ = w.Write([]byte(sampleBingRSS))
	}))
	defer srv.Close()

	sources, err := defaultWebSearch(context.Background(), srv.URL+"/search?format=rss", "torch load weights_only", 0)
	if err != nil {
		t.Fatalf("defaultWebSearch error: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Fatalf("method = %s, want GET", gotMethod)
	}
	if gotQuery != "torch load weights_only" || gotFormat != "rss" {
		t.Fatalf("query=%q format=%q", gotQuery, gotFormat)
	}
	if !strings.Contains(gotUA, "Mozilla/5.0") {
		t.Fatalf("unexpected user agent: %q", gotUA)
	}
	if len(sources) != 2 || sources[0].Title != "PyTorch Docs" {
		t.Fatalf("unexpected sources: %#v", sources)
	}

	limited, err := defaultWebSearch(context.Background(), srv.URL+"/search?format=rss", "q", 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("maxResults=1 got len=%d err=%v", len(limited), err)
	}
}
