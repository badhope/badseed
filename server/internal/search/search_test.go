package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCleanQuery(t *testing.T) {
	cases := map[string]string{
		"帮我搜索一下今天北京天气怎么样？":   "今天北京天气怎么样",
		"请帮我查一下 2026 年春节是哪天": "2026 年春节是哪天",
		"联网搜索：DeepSeek 最新模型": "DeepSeek 最新模型",
		"搜索 人工智能 新闻":         "人工智能 新闻",
		"普通的问题":              "普通的问题",
	}
	for in, want := range cases {
		if got := CleanQuery(in); got != want {
			t.Fatalf("CleanQuery(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseBingRSS(t *testing.T) {
	body := []byte(`<?xml version="1.0" encoding="utf-8"?><rss version="2.0"><channel><title>t</title>
<item><title>首条 &amp; 标题</title><link>https://example.com/a</link><description>摘要 &lt;b&gt;一&lt;/b&gt;</description></item>
<item><title>重复链接</title><link>https://example.com/a</link><description>重复</description></item>
<item><title>第二条</title><link>https://example.com/b</link><description>摘要二</description></item>
</channel></rss>`)
	rs := parseBingRSS(body, 5)
	if len(rs) != 2 {
		t.Fatalf("len=%d, want 2", len(rs))
	}
	if rs[0].Index != 1 || rs[0].Title != "首条 & 标题" || rs[0].Snippet != "摘要 一" {
		t.Fatalf("unexpected first: %+v", rs[0])
	}
	if rs[1].URL != "https://example.com/b" {
		t.Fatalf("unexpected second: %+v", rs[1])
	}
}

func TestCleanQueryWeather(t *testing.T) {
	cases := map[string]string{
		"帮我搜索一下 今天潮州天气": "潮州 天气",
		"今天北京天气":        "北京 天气",
		"潮州今天天气":        "潮州 天气",
		"今天天气怎么样":       "今天天气怎么样",
	}
	for in, want := range cases {
		if got := CleanQuery(in); got != want {
			t.Errorf("CleanQuery(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFilterRelevant(t *testing.T) {
	rs := []Result{
		{Title: "Loading...", URL: "https://a.example"},
		{Title: "问卷星_不止问卷调查", URL: "https://b.example", Snippet: "创建调查问卷"},
		{Title: "深圳天气预报", URL: "https://c.example", Snippet: "深圳今天天气"},
	}
	out := filterRelevant("深圳 天气", rs, 5)
	if len(out) != 1 || out[0].URL != "https://c.example" || out[0].Index != 1 {
		t.Fatalf("unexpected relevant result: %+v", out)
	}
	if got := filterRelevant("qzxvbnmklp 这是一个完全不存在的人造词组合 98765", rs, 5); len(got) != 0 {
		t.Fatalf("expected junk query to be filtered, got %+v", got)
	}
}

func TestParseBingHTML(t *testing.T) {
	body := `<ol><li class="b_algo"><h2><a href="/url?q=x">无协议</a></h2></li>
<li class="b_algo"><h2><a href="https://example.com/a">结果 &amp; 一</a></h2><p class="b_lineclamp2">摘要 <b>一</b></p></li>
<li class="b_algo"><h2><a href="https://example.com/b">结果二</a></h2></li>
<li class="b_algo"><h2><a href="https://cn.bing.com/aclick?x=1">广告</a></h2></li></ol>`
	rs := parseBing(body, 5)
	if len(rs) != 2 || rs[0].URL != "https://example.com/a" || rs[0].Title != "结果 & 一" || rs[0].Snippet != "摘要 一" || rs[1].Index != 2 {
		t.Fatalf("unexpected parse result: %+v", rs)
	}
}

func TestActiveProvider(t *testing.T) {
	cases := []struct {
		opt  Options
		want string
	}{
		{Options{}, "bing"},
		{Options{Provider: "searx", SearxURL: "https://searx.example"}, "searx"},
		{Options{Provider: "searx"}, "bing"},
		{Options{Provider: "bocha", APIBase: "https://api.example", APIKey: "k"}, "bocha"},
		{Options{Provider: "bocha", APIBase: "https://api.example"}, "bing"},
		{Options{SearxURL: "https://searx.example", APIBase: "https://api.example", APIKey: "k"}, "searx"},
		{Options{APIBase: "https://api.example", APIKey: "k"}, "bocha"},
	}
	for _, c := range cases {
		if got := ActiveProvider(c.opt); got != c.want {
			t.Errorf("ActiveProvider(%+v) = %q, want %q", c.opt, got, c.want)
		}
	}
}

func TestSearxAndBochaSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			if r.URL.Query().Get("format") != "json" || r.URL.Query().Get("q") != "天气" {
				http.Error(w, "bad query", 400)
				return
			}
			_, _ = w.Write([]byte(`{"results":[{"title":"结果一","url":"https://a.example","content":"摘要"},{"title":"","url":"https://b.example"},{"title":"无链接","url":""}]}`))
		case "/v1/web-search":
			if r.Header.Get("Authorization") != "Bearer test-key" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"data":{"webPages":{"value":[{"name":"博查一","url":"https://c.example","snippet":"片段"},{"name":"博查二","url":"https://d.example","summary":"总结","snippet":"片段"}]}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := client
	client = srv.Client()
	defer func() { client = old }()

	rs, err := searxSearch(context.Background(), "天气", 5, Options{SearxURL: srv.URL})
	if err != nil || len(rs) != 1 || rs[0].Title != "结果一" || rs[0].Index != 1 {
		t.Fatalf("searx = %+v, err=%v", rs, err)
	}
	rs, err = bochaSearch(context.Background(), "天气", 5, Options{APIBase: srv.URL, APIKey: "test-key"})
	if err != nil || len(rs) != 2 || rs[0].Snippet != "片段" || rs[1].Snippet != "总结" {
		t.Fatalf("bocha = %+v, err=%v", rs, err)
	}
	if _, err := searxSearch(context.Background(), "别的", 5, Options{SearxURL: srv.URL}); err == nil {
		t.Error("searx non-200 should error")
	}
	if _, err := bochaSearch(context.Background(), "天气", 5, Options{APIBase: srv.URL, APIKey: "bad"}); err == nil {
		t.Error("bocha non-200 should error")
	}
	if _, err := dispatchSearch(context.Background(), " ", 5, Options{}, "bing"); err == nil {
		t.Error("empty query should error")
	}
}

func TestSearchCachedWith(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"title":"缓存结果","url":"https://a.example","content":"天气"}]}`))
	}))
	defer srv.Close()
	old := client
	client = srv.Client()
	defer func() { client = old }()
	opt := Options{Provider: "searx", SearxURL: srv.URL}
	rs, err := SearchCachedWith(context.Background(), "天气 test", 3, opt)
	if err != nil || len(rs) != 1 {
		t.Fatalf("first search = %+v, err=%v", rs, err)
	}
	srv.Close()
	rs2, err := SearchCachedWith(context.Background(), "天气 test", 3, opt)
	if err != nil || len(rs2) != 1 || rs2[0].Title != "缓存结果" {
		t.Fatalf("cached search = %+v, err=%v", rs2, err)
	}
}

func TestFetchPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><head><style>x</style></head><body><h1>标题</h1><script>bad()</script><p>第一段</p><p>第二段</p></body></html>`))
		case "/pdf":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("%PDF"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := client
	client = srv.Client()
	defer func() { client = old }()
	text, err := FetchPage(context.Background(), srv.URL+"/ok", 500)
	if err != nil || !strings.Contains(text, "标题") || !strings.Contains(text, "第一段") || strings.Contains(text, "bad()") {
		t.Fatalf("FetchPage = %q, err=%v", text, err)
	}
	if _, err := FetchPage(context.Background(), srv.URL+"/pdf", 100); err == nil {
		t.Error("pdf page should be rejected")
	}
	if _, err := FetchPage(context.Background(), srv.URL+"/missing", 100); err == nil {
		t.Error("404 page should error")
	}
}
