package api

import (
	"strings"
	"testing"
)

func TestPreviewRewriteAndBase(t *testing.T) {
	prefix := "/api/workspace/preview/8123"
	in := `<html><head><link rel="stylesheet" href="/style.css"><script src="//cdn.example/x.js"></script></head><body><a href='/about'>a</a><img src=/a.png><form action="/submit"></form><script>const s = 'href="/in-script"'</script><!-- <a href="/in-comment"> --></body></html>`
	out := previewRewriteHTML(in, prefix)
	for _, want := range []string{
		`<base href="/api/workspace/preview/8123/"`,
		`href="/api/workspace/preview/8123/style.css"`,
		`src="//cdn.example/x.js"`,
		`href="/api/workspace/preview/8123/about"`,
		`src="/api/workspace/preview/8123/a.png"`,
		`action="/api/workspace/preview/8123/submit"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("rewritten html missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, `href="/in-script"`) {
		t.Fatalf("script 文本不应被改写:\n%s", out)
	}
	if !strings.Contains(out, `href="/in-comment"`) {
		t.Fatalf("注释内容不应被改写:\n%s", out)
	}
	css := previewRewriteCSS(`body{background:url(/bg.png)} .x{background:url("/x.png")} .y{background:url('//cdn.example/x.png')}`, prefix)
	if !strings.Contains(css, `url(/api/workspace/preview/8123/bg.png)`) || !strings.Contains(css, `url("/api/workspace/preview/8123/x.png")`) {
		t.Fatalf("css rewrite wrong: %s", css)
	}
	if !strings.Contains(css, `url('//cdn.example/x.png')`) {
		t.Fatalf("协议相对 CSS url 不应改写: %s", css)
	}
	if frag := previewRewriteHTML(`<a href="/x">x</a>`, prefix); !strings.Contains(frag, `<base href="/api/workspace/preview/8123/"`) || !strings.Contains(frag, `href="/api/workspace/preview/8123/x"`) {
		t.Fatalf("无 html/head 的片段也要注入 base 并改写: %s", frag)
	}
}
