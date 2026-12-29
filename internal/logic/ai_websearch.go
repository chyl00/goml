package logic

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"base/internal/types"
)

const (
	defaultWebSearchEndpoint = "https://html.duckduckgo.com/html/"
	defaultWebSearchResults  = 5
	maxWebSearchBodyBytes    = 512 * 1024
)

var (
	ddgResultLinkRe = regexp.MustCompile(`(?s)<a[^>]*class="[^"]*result__a[^"]*"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	ddgSnippetRe    = regexp.MustCompile(`(?s)<a[^>]*class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</a>`)
	htmlTagRe       = regexp.MustCompile(`(?s)<[^>]+>`)
	whitespaceRe    = regexp.MustCompile(`\s+`)
)

// webSearchFunc 允许单元测试注入替身（默认走真实 HTTP 搜索）。
var webSearchFunc = defaultWebSearch

// defaultWebSearch 调用 DuckDuckGo HTML 端点执行联网检索并解析结果。
// 不依赖第三方 SDK；失败返回错误由上层降级为 warning，不阻塞代码辅助主流程。
func defaultWebSearch(ctx context.Context, endpoint, query string, maxResults int) ([]types.AISource, error) {
	if strings.TrimSpace(endpoint) == "" {
		endpoint = defaultWebSearchEndpoint
	}
	if maxResults <= 0 || maxResults > 10 {
		maxResults = defaultWebSearchResults
	}
	form := url.Values{}
	form.Set("q", query)
	form.Set("kl", "wt-wt")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("build web search request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; MiniComputeIDE/1.0; +https://localhost)")
	client := &http.Client{Timeout: 10 * time.Second, Transport: otelhttp.NewTransport(http.DefaultTransport)}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("web search request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("web search status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWebSearchBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read web search response: %w", err)
	}
	return parseWebSearchHTML(string(body), maxResults), nil
}

// parseWebSearchHTML 解析 DuckDuckGo HTML 结果页（link 列表 + snippet 列表按序号对齐）。
func parseWebSearchHTML(page string, maxResults int) []types.AISource {
	links := ddgResultLinkRe.FindAllStringSubmatch(page, maxResults*2)
	snippets := ddgSnippetRe.FindAllStringSubmatch(page, maxResults*2)
	out := make([]types.AISource, 0, maxResults)
	seen := map[string]struct{}{}
	for i, m := range links {
		rawHref := html.UnescapeString(m[1])
		target := decodeDuckDuckGoURL(rawHref)
		if target == "" {
			continue
		}
		if _, ok := seen[target]; ok {
			continue
		}
		title := cleanHTMLText(m[2])
		if title == "" {
			continue
		}
		snippet := ""
		if i < len(snippets) {
			snippet = cleanHTMLText(snippets[i][1])
		}
		seen[target] = struct{}{}
		out = append(out, types.AISource{Title: title, URL: target, Snippet: snippet})
		if len(out) >= maxResults {
			break
		}
	}
	return out
}

func cleanHTMLText(raw string) string {
	text := htmlTagRe.ReplaceAllString(raw, " ")
	text = html.UnescapeString(text)
	text = whitespaceRe.ReplaceAllString(text, " ")
	return strings.TrimSpace(text)
}

// decodeDuckDuckGoURL 解析 DuckDuckGo 跳转链接中的真实 URL，并过滤非 http(s) 链接。
func decodeDuckDuckGoURL(href string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return ""
	}
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	u, err := url.Parse(href)
	if err == nil && strings.Contains(u.Host, "duckduckgo.com") {
		if target := u.Query().Get("uddg"); target != "" {
			if decoded, err := url.QueryUnescape(target); err == nil {
				href = decoded
			} else {
				href = target
			}
		}
	}
	parsed, err := url.Parse(href)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	return parsed.String()
}

// formatWebSourcesForPrompt 将检索结果格式化为提示词中的编号资料段（限制总长度防止挤爆上下文）。
func formatWebSourcesForPrompt(sources []types.AISource) string {
	if len(sources) == 0 {
		return ""
	}
	var b strings.Builder
	for i, s := range sources {
		snippet := s.Snippet
		if rs := []rune(snippet); len(rs) > 400 {
			snippet = string(rs[:400]) + "…"
		}
		fmt.Fprintf(&b, "[%d] %s\nURL: %s\n摘要: %s\n\n", i+1, s.Title, s.URL, snippet)
	}
	return strings.TrimSpace(b.String())
}
