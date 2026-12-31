package api

import (
	"strings"

	"golang.org/x/net/html"
)

var htmlSkipTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "svg": true, "template": true,
}

var htmlBlockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true, "br": true,
	"dd": true, "div": true, "dl": true, "dt": true, "fieldset": true, "figcaption": true,
	"figure": true, "footer": true, "form": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "header": true, "hr": true, "li": true,
	"main": true, "nav": true, "ol": true, "p": true, "pre": true, "section": true,
	"table": true, "td": true, "th": true, "tr": true, "ul": true,
}

// htmlToText 用标准 HTML 分词器把网页转换成本地可检索的正文，并单独返回 <title>。
// 相比正则剥离，能正确处理属性里的 ">"、实体、畸形标签以及 script/style 内容。
func htmlToText(raw string) (text, title string) {
	z := html.NewTokenizer(strings.NewReader(raw))
	var body, titleBuf strings.Builder
	skipDepth := 0
	inTitle := false
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return normalizeHTMLText(body.String()), normalizeHTMLLine(titleBuf.String())
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if htmlSkipTags[tag] {
				if tt == html.StartTagToken {
					skipDepth++
				}
				continue
			}
			if skipDepth > 0 {
				continue
			}
			if tag == "title" && tt == html.StartTagToken {
				inTitle = true
				continue
			}
			if tag == "br" {
				if !inTitle {
					body.WriteByte('\n')
				}
				continue
			}
			if htmlBlockTags[tag] && !inTitle {
				body.WriteByte('\n')
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if htmlSkipTags[tag] {
				if skipDepth > 0 {
					skipDepth--
				}
				continue
			}
			if tag == "title" {
				inTitle = false
				continue
			}
			if skipDepth > 0 {
				continue
			}
			if htmlBlockTags[tag] && !inTitle {
				body.WriteByte('\n')
			}
		case html.TextToken:
			if skipDepth > 0 {
				continue
			}
			s := string(z.Text())
			if inTitle {
				titleBuf.WriteString(s)
			} else {
				body.WriteString(s)
			}
		}
	}
}

func normalizeHTMLLine(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

func normalizeHTMLText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	var out []string
	blank := false
	for _, ln := range lines {
		ln = normalizeHTMLLine(ln)
		if ln == "" {
			if len(out) > 0 && !blank {
				out = append(out, "")
				blank = true
			}
			continue
		}
		out = append(out, ln)
		blank = false
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}
