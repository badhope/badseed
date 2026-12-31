package api

import (
	"fmt"
	"html"
	"net/http"
	"strings"

	"badseed.local/internal/store"
)

// handleExamAnswerSheet 生成可直接打印/另存 PDF 的标准答题卡模板。
// 统一题号框、姓名学号区和留白格式后，学生拍照更规整，服务端倾斜/裁边预处理也更稳定。
func (a *API) handleExamAnswerSheet(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	title := strings.TrimSpace(b.Title)
	if title == "" {
		title = "测验答题卡"
	}
	esc := html.EscapeString
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>`)
	sb.WriteString(esc(title))
	sb.WriteString(` · 答题卡</title><style>
@page { size: A4; margin: 12mm 12mm 14mm; }
* { box-sizing: border-box; }
body { margin: 0; background: #F5F5F5; font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", "Noto Sans CJK SC", sans-serif; font-size: 13px; line-height: 1.55; }
.toolbar { position: sticky; top: 0; z-index: 2; display: flex; justify-content: space-between; align-items: center; gap: 12px; padding: 10px 16px; background: #FFFFFF; color: #171717; border-bottom: 1px solid rgba(10,10,10,.10); }
.toolbar span { font-size: 12px; opacity: .78; }
.toolbar button { border: 0; border-radius: 8px; padding: 8px 16px; background: #0A0A0A; color: #FAFAFA; font-weight: 700; cursor: pointer; }
.sheet { width: 210mm; max-width: 100%; margin: 16px auto; padding: 12mm 12mm 10mm; background: #fff; box-shadow: 0 4px 18px rgba(0,0,0,.08); border: 1px solid rgba(10,10,10,.06); }
.head { text-align: center; border-bottom: 2px solid #111; padding-bottom: 10px; }
.head h1 { margin: 0; font-size: 22px; letter-spacing: .05em; }
.head p { margin: 4px 0 0; font-size: 12px; color: #555; }
.meta { display: grid; grid-template-columns: 1.4fr 1.2fr 1fr; gap: 10px; margin: 14px 0 8px; }
.field { border: 1px solid #111; border-radius: 4px; padding: 8px 10px; font-size: 14px; min-height: 38px; }
.field b { font-weight: 600; margin-right: 6px; }
.tip { margin: 8px 0 14px; padding: 8px 10px; border: 1px dashed #999; border-radius: 6px; font-size: 11.5px; color: #444; }
.q { border: 1px solid #222; border-radius: 6px; margin: 0 0 12px; padding: 10px 12px 8px; page-break-inside: avoid; break-inside: avoid; }
.q-head { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; margin-bottom: 7px; }
.q-head b { font-size: 14px; }
.q-head span { font-size: 11.5px; color: #555; white-space: nowrap; }
.q-title { font-size: 12px; color: #444; margin: 0 0 7px; }
.write { border: 1px solid #b5b5b5; border-radius: 4px; background-image: repeating-linear-gradient(to bottom, transparent 0, transparent 27px, #e3e3e3 27px, #e3e3e3 28px); padding: 4px 8px; }
.write.choice { min-height: 58px; }
.write.small { min-height: 116px; }
.write.mid { min-height: 190px; }
.write.large { min-height: 290px; }
.foot { display: flex; justify-content: space-between; font-size: 11px; color: #666; padding-top: 8px; border-top: 1px solid #ccc; }
@media print {
  body { background: #fff; }
  .toolbar { display: none !important; }
  .sheet { width: auto; max-width: none; margin: 0; padding: 0; box-shadow: none; }
}
</style></head><body>
<div class="toolbar"><span>标准答题卡 · 浏览器打印或另存为 PDF（A4）</span><button onclick="window.print()">打印 / 另存 PDF</button></div>
<div class="sheet">
<div class="head"><h1>`)
	sb.WriteString(esc(title))
	sb.WriteString(`</h1><p>`)
	metaBits := []string{}
	if b.Subject != "" {
		metaBits = append(metaBits, esc(b.Subject))
	}
	if b.Grade != "" {
		metaBits = append(metaBits, esc(b.Grade))
	}
	if b.ClassName != "" {
		metaBits = append(metaBits, esc(b.ClassName))
	}
	if b.TotalScore > 0 {
		metaBits = append(metaBits, "满分 "+trimNum(b.TotalScore)+" 分")
	}
	metaBits = append(metaBits, fmt.Sprintf("共 %d 题", len(b.Questions)))
	sb.WriteString(strings.Join(metaBits, " · "))
	sb.WriteString(`</p></div>
<div class="meta"><div class="field"><b>姓名</b></div><div class="field"><b>学号</b></div><div class="field"><b>班级</b></div></div>
<div class="tip">作答要求：请用黑色签字笔在对应题号框内作答，字迹清晰；选择题/填空题直接写出答案，解答题写清步骤。拍照上传时请保证四角完整入镜、光线均匀、避免反光；多页试卷请按页码顺序拍摄。</div>
`)
	for i, q := range b.Questions {
		typ := examQuestionTypeLabel(q.Type)
		boxCls := "large"
		switch q.Type {
		case "choice", "judgment":
			boxCls = "choice"
		case "fill":
			boxCls = "small"
		case "calculation", "experiment":
			boxCls = "mid"
		}
		if q.MaxScore >= 15 && boxCls == "mid" {
			boxCls = "large"
		}
		sb.WriteString(`<div class="q"><div class="q-head"><b>第 `)
		sb.WriteString(esc(firstNonEmpty(q.No, fmt.Sprintf("%d", i+1))))
		sb.WriteString(` 题</b><span>`)
		sb.WriteString(esc(typ))
		sb.WriteString(` · `)
		sb.WriteString(trimNum(q.MaxScore))
		sb.WriteString(` 分</span></div>`)
		if strings.TrimSpace(q.Title) != "" {
			sb.WriteString(`<div class="q-title">`)
			sb.WriteString(esc(q.Title))
			sb.WriteString(`</div>`)
		}
		sb.WriteString(`<div class="write `)
		sb.WriteString(boxCls)
		sb.WriteString(`"></div></div>`)
	}
	sb.WriteString(`<div class="foot"><span>请核对题号与页码，不要漏答</span><span>由 Badseed 改试卷助手生成</span></div>
</div></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
	_, _ = w.Write([]byte(sb.String()))
}

func examQuestionTypeLabel(t string) string {
	switch t {
	case "choice":
		return "选择题"
	case "judgment":
		return "判断题"
	case "fill":
		return "填空题"
	case "calculation":
		return "计算题"
	case "experiment":
		return "实验题"
	case "essay":
		return "解答/论述题"
	default:
		return "题目"
	}
}
