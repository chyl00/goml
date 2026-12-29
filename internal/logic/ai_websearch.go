package logic

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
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
	defaultWebSearchEndpoint = "https://cn.bing.com/search"
	defaultWebSearchResults  = 5
	maxWebSearchBodyBytes    = 512 * 1024
	webSearchUserAgent       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

var (
	ddgResultLinkRe = regexp.MustCompile(`(?s)<a[^>]*class="[^"]*result__a[^"]*"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	ddgSnippetRe    = regexp.MustCompile(`(?s)<a[^>]*class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</a>`)
	htmlTagRe       = regexp.MustCompile(`(?s)<[^>]+>`)
)

// webSearchFunc 允许单元测试注入替身（默认走真实 HTTP 搜索）。
var webSearchFunc = defaultWebSearch

// defaultWebSearch 执行联网检索。
//
// 默认使用国内可访问的 Bing 搜索 RSS 输出（https://cn.bing.com/search?format=rss），
// 避免 DuckDuckGo 在境内网络不可达/超时；若配置了 DuckDuckGo HTML 端点仍兼容旧解析逻辑。
// 失败返回错误由上层降级为 warning，不阻塞代码辅助主流程。
func defaultWebSearch(ctx context.Context, endpoint, query string, maxResults int) ([]types.AISource, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		endpoint = defaultWebSearchEndpoint
	}
	maxResults = normalizeWebSearchLimit(maxResults)
	if isBingSearchEndpoint(endpoint) {
		return searchBingRSS(ctx, endpoint, query, maxResults)
	}
	return searchDuckDuckGoHTML(ctx, endpoint, query, maxResults)
}

func normalizeWebSearchLimit(maxResults int) int {
	if maxResults <= 0 || maxResults > 10 {
		return defaultWebSearchResults
	}
	return maxResults
}

func isBingSearchEndpoint(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "bing.com" || strings.HasSuffix(host, ".bing.com") {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(u.Query().Get("format")), "rss")
}

// searchBingRSS 调用 Bing 的 RSS 搜索输出并解析结果。
// RSS 比 HTML 页面结构稳定，响应体通常只有几 KB，适合作为默认搜索源。
func searchBingRSS(ctx context.Context, endpoint, query string, maxResults int) ([]types.AISource, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("build web search request: invalid endpoint %q", endpoint)
	}
	q := u.Query()
	q.Set("q", query)
	if strings.TrimSpace(q.Get("format")) == "" {
		q.Set("format", "rss")
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build web search request: %w", err)
	}
	req.Header.Set("User-Agent", webSearchUserAgent)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Accept", "application/rss+xml, application/xml;q=0.9, text/xml;q=0.8, */*;q=0.1")

	body, err := doWebSearchRequest(ctx, req)
	if err != nil {
		return nil, err
	}
	return parseBingRSS(body, maxResults)
}

// searchDuckDuckGoHTML 调用 DuckDuckGo HTML 端点（兼容旧配置）。
func searchDuckDuckGoHTML(ctx context.Context, endpoint, query string, maxResults int) ([]types.AISource, error) {
	form := url.Values{}
	form.Set("q", query)
	form.Set("kl", "wt-wt")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("build web search request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", webSearchUserAgent)

	body, err := doWebSearchRequest(ctx, req)
	if err != nil {
		return nil, err
	}
	return parseWebSearchHTML(string(body), maxResults), nil
}

func doWebSearchRequest(ctx context.Context, req *http.Request) ([]byte, error) {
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
	return body, nil
}

type bingRSSDocument struct {
	XMLName xml.Name `xml:"rss"`
	Channel struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
		} `xml:"item"`
	} `xml:"channel"`
}

// parseBingRSS 解析 Bing RSS 搜索结果，过滤非法/重复链接并限制返回数量。
func parseBingRSS(body []byte, maxResults int) ([]types.AISource, error) {
	maxResults = normalizeWebSearchLimit(maxResults)
	body = bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	var doc bingRSSDocument
	decoder := xml.NewDecoder(bytes.NewReader(body))
	// 某些查询的 Bing RSS 描述会包含 HTML 命名实体（非严格 XML），补充常见映射避免解析失败。
	decoder.Entity = map[string]string{
		"nbsp": "\u00a0", "ensp": "\u2002", "emsp": "\u2003", "thinsp": "\u2009",
		"middot": "\u00b7", "bull": "\u2022", "hellip": "\u2026", "mdash": "\u2014", "ndash": "\u2013",
		"lsquo": "\u2018", "rsquo": "\u2019", "ldquo": "\u201c", "rdquo": "\u201d",
		"copy": "\u00a9", "reg": "\u00ae", "trade": "\u2122", "laquo": "\u00ab", "raquo": "\u00bb",
	}
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse web search rss: %w", err)
	}
	out := make([]types.AISource, 0, maxResults)
	seen := map[string]struct{}{}
	for _, item := range doc.Channel.Items {
		target := decodeBingURL(item.Link)
		if target == "" {
			continue
		}
		title := cleanHTMLText(item.Title)
		if title == "" {
			continue
		}
		if _, ok := seen[target]; ok {
			continue
		}
		seen[target] = struct{}{}
		out = append(out, types.AISource{
			Title:   title,
			URL:     target,
			Snippet: cleanHTMLText(item.Description),
		})
		if len(out) >= maxResults {
			break
		}
	}
	return out, nil
}

// decodeBingURL 解析 Bing 跳转链接（/ck/a?u=a1<base64url>）并过滤非 http(s) 链接。
func decodeBingURL(href string) string {
	href = html.UnescapeString(strings.TrimSpace(href))
	if href == "" {
		return ""
	}
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if (host == "bing.com" || strings.HasSuffix(host, ".bing.com")) && strings.Contains(u.Path, "/ck/a") {
		raw := u.Query().Get("u")
		if strings.HasPrefix(raw, "a1") {
			raw = raw[2:]
		}
		if raw != "" {
			if decoded, decodeErr := base64.RawURLEncoding.DecodeString(raw); decodeErr == nil {
				href = string(decoded)
			} else if decoded, decodeErr := base64.URLEncoding.DecodeString(raw); decodeErr == nil {
				href = string(decoded)
			}
		}
	}
	return normalizeHTTPURL(href)
}

func normalizeHTTPURL(href string) string {
	parsed, err := url.Parse(strings.TrimSpace(href))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	return parsed.String()
}

// parseWebSearchHTML 解析 DuckDuckGo HTML 结果页（link 列表 + snippet 列表按序号对齐）。
func parseWebSearchHTML(page string, maxResults int) []types.AISource {
	maxResults = normalizeWebSearchLimit(maxResults)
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
	return strings.Join(strings.Fields(text), " ")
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
	return normalizeHTTPURL(href)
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
