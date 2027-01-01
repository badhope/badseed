package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchFeedRSSAndAtom(t *testing.T) {
	rss := `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>示例订阅</title><item><title>第一篇</title><link>https://example.com/post/1</link><guid>post-1</guid></item></channel></rss>`
	atom := `<?xml version="1.0" encoding="utf-8"?><feed xmlns="http://www.w3.org/2005/Atom"><title>Atom 订阅</title><entry><title type="html">Atom &amp; 新文章</title><link rel="alternate" href="https://example.com/atom/1"/><id>atom-1</id><updated>2027-01-01T00:00:00Z</updated></entry></feed>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss.xml":
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			_, _ = w.Write([]byte(rss))
		case "/atom.xml":
			w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
			_, _ = w.Write([]byte(atom))
		case "/empty.xml":
			_, _ = w.Write([]byte(`<rss version="2.0"><channel><title>空</title></channel></rss>`))
		default:
			_, _ = w.Write([]byte(`<html>not a feed</html>`))
		}
	}))
	defer srv.Close()
	old := watchClient
	watchClient = srv.Client()
	defer func() { watchClient = old }()

	fp, title, err := fetchFeed(context.Background(), srv.URL+"/rss.xml")
	if err != nil || title != "第一篇" || !strings.Contains(fp, "post-1|") {
		t.Fatalf("RSS 解析结果异常: fp=%q title=%q err=%v", fp, title, err)
	}
	// Atom 的 <link href="..."> 必须能取到链接指纹，而不是回退为空。
	fp, title, err = fetchFeed(context.Background(), srv.URL+"/atom.xml")
	if err != nil || title != "Atom & 新文章" || fp != "atom-1|Atom & 新文章" {
		t.Fatalf("Atom 解析结果异常: fp=%q title=%q err=%v", fp, title, err)
	}
	if _, _, err := fetchFeed(context.Background(), srv.URL+"/atom-link-only.xml"); err == nil {
		t.Fatal("非订阅页面应返回错误")
	}
	if _, _, err := fetchFeed(context.Background(), srv.URL+"/empty.xml"); err == nil {
		t.Fatal("没有条目的订阅应返回错误")
	}
}

func TestFetchFeedAtomLinkFallback(t *testing.T) {
	atom := `<?xml version="1.0" encoding="utf-8"?><feed xmlns="http://www.w3.org/2005/Atom"><title>A</title><entry><title>只有链接</title><link href="https://example.com/only-link"/></entry></feed>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(atom))
	}))
	defer srv.Close()
	old := watchClient
	watchClient = srv.Client()
	defer func() { watchClient = old }()
	fp, title, err := fetchFeed(context.Background(), srv.URL+"/atom.xml")
	if err != nil || title != "只有链接" || fp != "https://example.com/only-link|只有链接" {
		t.Fatalf("Atom link 回退异常: fp=%q title=%q err=%v", fp, title, err)
	}
}
