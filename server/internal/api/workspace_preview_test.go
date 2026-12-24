package api

import (
	"strings"
	"testing"
)

func TestPreviewRewriteAndBase(t *testing.T) {
	prefix := "/api/workspace/preview/8123"
	in := `<html><head><link rel="stylesheet" href="/style.css"><script src="//cdn.example/x.js"></script></head><body><a href="/about">a</a><img src="/a.png"></body></html>`
	out := previewInjectBase(previewRewriteURLs(in, prefix), prefix)
	for _, want := range []string{
		`<base href="/api/workspace/preview/8123/">`,
		`href="/api/workspace/preview/8123/style.css"`,
		`src="//cdn.example/x.js"`,
		`href="/api/workspace/preview/8123/about"`,
		`src="/api/workspace/preview/8123/a.png"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("rewritten html missing %q:\n%s", want, out)
		}
	}
	css := previewRewriteURLs(`body{background:url(/bg.png)} .x{background:url("/x.png")}`, prefix)
	if !strings.Contains(css, `url(/api/workspace/preview/8123/bg.png)`) || !strings.Contains(css, `url("/api/workspace/preview/8123/x.png")`) {
		t.Fatalf("css rewrite wrong: %s", css)
	}
}
