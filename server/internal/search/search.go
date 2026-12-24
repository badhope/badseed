package search

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	stdhtml "html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"

	"badseed.local/internal/safehttp"
)

const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36"

var client = safehttp.NewClient(12 * time.Second)

type Result struct {
	Index   int    `json:"index"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

var reQueryPrefix = regexp.MustCompile(`(?i)^\s*(请|麻烦)?\s*(帮我|帮忙)?\s*(联网搜索一下|联网搜索|网上搜索一下|网上搜索|搜索一下|搜索|搜一下|搜一搜|查一下|查一查|查找一下|查找|查询一下|查询|search\s+for|search|look\s+up|google)\s*[:：,，]?\s*`)

// CleanQuery 把“帮我搜索一下今天北京天气怎么样？”这类口语请求收成适合搜索引擎的查询词，
// 去掉开头的礼貌语和“搜索/查一下”等动词，避免整句口语把搜索结果带偏。
func CleanQuery(query string) string {
	q := strings.TrimSpace(query)
	if q == "" {
		return ""
	}
	if i := strings.IndexByte(q, '\n'); i > 0 {
		q = strings.TrimSpace(q[:i])
	}
	for i := 0; i < 2; i++ {
		next := strings.TrimSpace(reQueryPrefix.ReplaceAllString(q, ""))
		if next == q || next == "" {
			break
		}
		q = next
	}
	q = reSpace.ReplaceAllString(q, " ")
	q = strings.TrimSpace(strings.TrimRight(q, "。.!！?？,，;； "))
	q = truncate(q, 120)
	if q == "" {
		return strings.TrimSpace(query)
	}

	// 中文天气查询里“今天/明天+地名+天气”常被必应错误分词，只搜出“今天”类泛结果。
	// 去掉时间词，收敛成“地名 天气”，天气预报页本身已包含当日与未来几天的信息。
	if strings.ContainsAny(q, "天气气温降雨下雨台风") {
		cleaned := q
		for _, w := range []string{"今天", "今日", "明天", "后天", "现在", "当前", "实时", "本周", "这周", "周末", "最近"} {
			cleaned = strings.ReplaceAll(cleaned, w, " ")
		}
		cleaned = strings.Join(strings.Fields(strings.ReplaceAll(cleaned, "天气", " ")), " ")
		if cleaned != "" && !strings.ContainsAny(cleaned, "怎么 如何 为什么 吗 呢") {
			q = cleaned + " 天气"
		}
	}
	return q
}

// Search 默认走必应中国站：先试结构化 RSS，失败或空结果再回退 HTML 解析，全程无需 API key。
func Search(ctx context.Context, query string, n int) ([]Result, error) {
	if n <= 0 || n > 10 {
		n = 5
	}
	q := CleanQuery(query)
	if q == "" {
		return nil, errors.New("empty query")
	}
	rs, rssErr := bingRSS(ctx, q, n*2)
	rs = filterRelevant(q, rs, n)
	if len(rs) > 0 {
		return rs, nil
	}
	rs, htmlErr := bingHTML(ctx, q, n*2)
	rs = filterRelevant(q, rs, n)
	if len(rs) > 0 {
		return rs, nil
	}
	if rssErr != nil && htmlErr != nil {
		return nil, fmt.Errorf("bing search failed: %v", htmlErr)
	}
	return []Result{}, nil
}

func bingRSS(ctx context.Context, q string, n int) ([]Result, error) {
	u := "https://cn.bing.com/search?format=rss&q=" + url.QueryEscape(q) + "&setlang=zh-CN&cc=cn"
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/rss+xml, application/xml;q=0.9, */*;q=0.5")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("bing rss %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	return parseBingRSS(body, n), nil
}

type bingRSSDoc struct {
	Channel struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
		} `xml:"item"`
	} `xml:"channel"`
}

func parseBingRSS(body []byte, n int) []Result {
	var doc bingRSSDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil
	}
	out := make([]Result, 0, n)
	seen := map[string]bool{}
	for _, it := range doc.Channel.Items {
		if len(out) >= n {
			break
		}
		link := strings.TrimSpace(stdhtml.UnescapeString(it.Link))
		title := clean(it.Title)
		if link == "" || title == "" || !strings.HasPrefix(link, "http") || seen[link] {
			continue
		}
		seen[link] = true
		out = append(out, Result{
			Index:   len(out) + 1,
			Title:   title,
			URL:     link,
			Snippet: truncate(clean(it.Description), 220),
		})
	}
	return out
}

// bingHTML 是 RSS 不可用时的兜底：解析 cn.bing.com 网页结果。
func bingHTML(ctx context.Context, query string, n int) ([]Result, error) {
	u := "https://cn.bing.com/search?q=" + url.QueryEscape(query) + "&setlang=zh-CN&count=10"
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("bing %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	return parseBing(string(body), n), nil
}

var reSpace = regexp.MustCompile(`\s+`)

// 用 x/net/html 标准解析器提取文本，不再用正则切 HTML。
func collectText(n *xhtml.Node, b *strings.Builder) {
	if n == nil {
		return
	}
	if n.Type == xhtml.TextNode {
		b.WriteString(n.Data)
		return
	}
	if n.Type == xhtml.ElementNode {
		switch n.Data {
		case "script", "style", "noscript", "svg", "template":
			return
		case "br":
			b.WriteByte('\n')
			return
		case "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "section", "article":
			b.WriteByte('\n')
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectText(c, b)
	}
}

func textContent(n *xhtml.Node) string {
	var b strings.Builder
	collectText(n, &b)
	return b.String()
}

func clean(s string) string {
	doc, err := xhtml.Parse(strings.NewReader(s))
	if err == nil {
		s = textContent(doc)
	}
	s = strings.NewReplacer("&ensp;", " ", "&nbsp;", " ", "&#0183;", "·", "&#183;", "·").Replace(s)
	return reSpace.ReplaceAllString(strings.TrimSpace(s), " ")
}

func attr(n *xhtml.Node, key string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func hasClassPrefix(n *xhtml.Node, prefix string) bool {
	for _, f := range strings.Fields(attr(n, "class")) {
		if strings.HasPrefix(f, prefix) {
			return true
		}
	}
	return false
}

func findFirst(n *xhtml.Node, pred func(*xhtml.Node) bool) *xhtml.Node {
	if n == nil {
		return nil
	}
	if n.Type == xhtml.ElementNode && pred(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if got := findFirst(c, pred); got != nil {
			return got
		}
	}
	return nil
}

func parseBing(body string, n int) []Result {
	doc, err := xhtml.Parse(strings.NewReader(body))
	if err != nil {
		return nil
	}
	out := make([]Result, 0, n)
	seen := map[string]bool{}
	var walk func(*xhtml.Node)
	walk = func(node *xhtml.Node) {
		if len(out) >= n {
			return
		}
		if node.Type == xhtml.ElementNode && node.Data == "li" && hasClassPrefix(node, "b_algo") {
			h2 := findFirst(node, func(x *xhtml.Node) bool { return x.Data == "h2" })
			a := findFirst(h2, func(x *xhtml.Node) bool { return x.Data == "a" && attr(x, "href") != "" })
			if a != nil {
				link := strings.TrimSpace(attr(a, "href"))
				if strings.HasPrefix(link, "//") {
					link = "https:" + link
				}
				if strings.HasPrefix(link, "http") && !strings.Contains(link, "bing.com/aclick") && !seen[link] {
					title := clean(textContent(a))
					snip := ""
					if p := findFirst(node, func(x *xhtml.Node) bool { return x.Data == "p" && hasClassPrefix(x, "b_lineclamp") }); p != nil {
						snip = clean(textContent(p))
					}
					if title != "" {
						seen[link] = true
						out = append(out, Result{Index: len(out) + 1, Title: title, URL: link, Snippet: truncate(snip, 220)})
					}
				}
			}
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

// FetchPage 抓网页并抽正文，给模型当资料用。
func FetchPage(ctx context.Context, pageURL string, maxRunes int) (string, error) {
	if maxRunes <= 0 {
		maxRunes = 1500
	}
	req, err := http.NewRequestWithContext(ctx, "GET", pageURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("fetch %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if ct != "" && !strings.Contains(ct, "text/html") && !strings.Contains(ct, "text/plain") {
		return "", errors.New("not html")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 600<<10))
	if err != nil {
		return "", err
	}
	doc, err := xhtml.Parse(strings.NewReader(string(raw)))
	if err != nil {
		return "", err
	}
	if body := findFirst(doc, func(x *xhtml.Node) bool { return x.Data == "body" }); body != nil {
		// 页面正文只取 body，忽略 head 里的标题、meta 与样式。
		doc = body
	}
	s := clean(textContent(doc))
	lines := []string{}
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if len([]rune(l)) > 1 {
			lines = append(lines, l)
		}
	}
	return truncate(strings.Join(lines, "\n"), maxRunes), nil
}

func truncate(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes]) + "…"
}

var (
	reLatinWord = regexp.MustCompile(`[a-zA-Z0-9]+`)
	enStopWords = map[string]bool{"the": true, "is": true, "in": true, "of": true, "to": true, "and": true, "a": true, "an": true, "for": true, "on": true, "at": true, "with": true, "what": true, "how": true}
)

// filterRelevant 去掉必应返回的“Loading.../Microsoft Community”这类壳结果，以及和查询词毫无交集的跑偏结果。
// 中文长词按二元组匹配，避免整句没有空格时全部被过滤；没有一条相关时返回空列表，让上层明确提示“没有搜到相关网页”。
func filterRelevant(query string, rs []Result, n int) []Result {
	if len(rs) == 0 {
		return rs
	}
	var latin []string
	var hanRuns []string
	for _, m := range regexp.MustCompile(`[a-zA-Z0-9]+|[\p{Han}]+`).FindAllString(query, -1) {
		r := []rune(m)
		if r[0] < 128 {
			w := strings.ToLower(m)
			if len(w) >= 2 && !enStopWords[w] {
				latin = append(latin, w)
			}
		} else {
			hanRuns = append(hanRuns, m)
		}
	}
	out := make([]Result, 0, n)
	for _, it := range rs {
		if len(out) >= n {
			break
		}
		lowTitle := strings.ToLower(it.Title)
		if it.Title == "" || strings.Contains(lowTitle, "loading...") || lowTitle == "microsoft community" || lowTitle == "microsoft" {
			continue
		}
		hay := strings.ToLower(it.Title + " " + it.Snippet)
		relevant := len(latin) == 0 && len(hanRuns) == 0
		for _, w := range latin {
			if strings.Contains(hay, w) {
				relevant = true
				break
			}
		}
		if !relevant {
			for _, run := range hanRuns {
				rr := []rune(run)
				if len(rr) <= 2 {
					if strings.Contains(hay, run) {
						relevant = true
						break
					}
					continue
				}
				seen := map[string]bool{}
				hits := 0
				for i := 0; i+1 < len(rr); i++ {
					bg := string(rr[i : i+2])
					if !seen[bg] && strings.Contains(hay, bg) {
						seen[bg] = true
						hits++
					}
				}
				if hits >= 2 || (len(rr) <= 4 && hits*2 >= len(rr)-1) {
					relevant = true
					break
				}
			}
		}
		if !relevant {
			continue
		}
		it.Index = len(out) + 1
		out = append(out, it)
	}
	return out
}
