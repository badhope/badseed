package api

import (
	"strings"
	"testing"
)

func TestHTMLToTextHandlesMalformedAndHiddenContent(t *testing.T) {
	raw := `<!doctype html><html><head><title>示例 &amp; 标题</title>
	<style>.x{color:red}</style><script>var a = "<p>隐藏</p>"; if (a > 1) alert(a)</script></head>
	<body><p data-x="a > b">正文&nbsp;一 &lt;ok&gt;</p><div>第二段<br>换行</div>
	<svg><text>图标文字</text></svg><!-- 注释 --><p>尾段</p></body></html>`
	body, title := htmlToText(raw)
	if title != "示例 & 标题" {
		t.Fatalf("title = %q", title)
	}
	for _, want := range []string{"正文 一 <ok>", "第二段", "换行", "尾段"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body 缺少 %q：%q", want, body)
		}
	}
	for _, hidden := range []string{"隐藏", "alert", "color:red", "图标文字", "注释", "data-x"} {
		if strings.Contains(body, hidden) {
			t.Fatalf("body 不应包含 %q：%q", hidden, body)
		}
	}
	if strings.Contains(body, "示例 & 标题") {
		t.Fatalf("title 不应重复进入正文：%q", body)
	}
}

func TestFallbackExtractTextHTML(t *testing.T) {
	in := []byte(`<html><head><title>上传网页</title></head><body><script>bad()</script><p>第一段</p><p>第二段 &gt; 一段</p></body></html>`)
	got := fallbackExtractText("page.html", in)
	want := "上传网页\n第一段\n第二段 > 一段"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
