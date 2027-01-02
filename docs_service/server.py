#!/usr/bin/env python3
"""Badseed 文档生成小服务：POST /generate {kind, title, content} -> 文件字节
支持 docx / pptx / xlsx / pdf；content 用 Markdown（标题、列表、引用、代码块、GFM 表格），
块级解析交给 Mistune AST，本服务只把 AST 映射成文档生成器需要的块结构。
只监听本机，由 Go 引擎调用。"""
import io
import json
import re
from html.parser import HTMLParser
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import mistune
import os
PORT = int(os.environ.get("PORT", "4501"))
HOST = os.environ.get("HOST", "127.0.0.1")


_MD = mistune.create_markdown(renderer="ast", plugins=["table"])
_TABLE_SEP_LINE = re.compile(r"^\|?\s*:?-{2,}:?\s*(?:\|\s*:?-{2,}:?\s*)+\|?$")


def _normalize_markdown(content):
    """让紧跟在列表/段落后的 GFM 表格也能被 CommonMark 解析器识别为表格块。"""
    lines = content.splitlines()
    out = []
    for i, line in enumerate(lines):
        stripped = line.strip()
        if stripped.startswith("|") and i + 1 < len(lines) and _TABLE_SEP_LINE.match(lines[i + 1].strip()):
            if out and out[-1].strip() != "":
                out.append("")
        out.append(line)
    return "\n".join(out)


def _inline_text(node):
    """把 Mistune inline AST 展平为纯文本（保留加粗/链接/行内代码的文字）。"""
    if isinstance(node, list):
        return "".join(_inline_text(item) for item in node)
    if not isinstance(node, dict):
        return ""
    kind = node.get("type")
    if kind == "softbreak":
        return " "
    if kind == "linebreak":
        return "\n"
    if kind in ("blank_line", "thematic_break"):
        return ""
    if "raw" in node:
        return str(node.get("raw") or "")
    return "".join(_inline_text(child) for child in node.get("children", []))


def _list_item_text(item):
    parts = []
    for child in item.get("children", []):
        if child.get("type") == "list":
            continue
        text = _inline_text(child).strip()
        if text:
            parts.append(text)
    return " ".join(parts).strip()


def parse_blocks(content):
    """用 Mistune AST 把 Markdown 拆成块：('h1'|'h2'|'h3'|'bullet'|'para'|'table', 内容)。"""
    blocks = []

    def emit(node):
        if isinstance(node, list):
            for item in node:
                emit(item)
            return
        if not isinstance(node, dict):
            return
        kind = node.get("type")
        if kind == "blank_line":
            return
        if kind == "heading":
            level = int((node.get("attrs") or {}).get("level") or 1)
            text = _inline_text(node.get("children", [])).strip()
            if text:
                blocks.append((f"h{max(1, min(level, 3))}", text))
            return
        if kind == "paragraph":
            text = _inline_text(node.get("children", [])).strip()
            if text:
                blocks.append(("para", text))
            return
        if kind == "list":
            for item in node.get("children", []):
                if item.get("type") != "list_item":
                    continue
                text = _list_item_text(item)
                if text:
                    blocks.append(("bullet", text))
                for child in item.get("children", []):
                    if child.get("type") == "list":
                        emit(child)
            return
        if kind == "table":
            rows = []
            for section in node.get("children", []):
                if section.get("type") in ("table_head", "table_body"):
                    row_nodes = section.get("children", [])
                    if section.get("type") == "table_head" and row_nodes and row_nodes[0].get("type") == "table_cell":
                        row_nodes = [section]
                    for row in row_nodes:
                        cells = [re.sub(r"\s+", " ", _inline_text(cell)).strip() for cell in row.get("children", [])]
                        if cells and any(cells):
                            rows.append(cells)
            if rows:
                blocks.append(("table", rows))
            return
        if kind == "block_quote":
            emit(node.get("children", []))
            return
        if kind == "block_code":
            text = str(node.get("raw") or "").rstrip("\n")
            if text:
                blocks.append(("para", text))
            return
        if kind == "thematic_break":
            return
        if "children" in node:
            emit(node.get("children", []))
        else:
            text = _inline_text(node).strip()
            if text:
                blocks.append(("para", text))

    emit(_MD(_normalize_markdown(content or "")))
    return blocks

def gen_docx(title, content):
    from docx import Document
    from docx.shared import Pt
    doc = Document()
    st = doc.styles["Normal"]
    st.font.size = Pt(11)
    if title:
        doc.add_heading(title, level=0)
    for kind, val in parse_blocks(content):
        if kind == "h1":
            doc.add_heading(val, level=1)
        elif kind == "h2":
            doc.add_heading(val, level=2)
        elif kind == "h3":
            doc.add_heading(val, level=3)
        elif kind == "bullet":
            doc.add_paragraph(val, style="List Bullet")
        elif kind == "table":
            cols = max(len(r) for r in val)
            t = doc.add_table(rows=len(val), cols=cols)
            t.style = "Light Grid Accent 1"
            for i, r in enumerate(val):
                for j in range(cols):
                    t.cell(i, j).text = r[j] if j < len(r) else ""
        else:
            doc.add_paragraph(val)
    buf = io.BytesIO()
    doc.save(buf)
    return buf.getvalue()


def gen_pptx(title, content):
    from pptx import Presentation
    from pptx.util import Pt
    prs = Presentation()
    slides = []
    cur = None
    for kind, val in parse_blocks(content):
        if kind in ("h1", "h2"):
            cur = {"title": val, "bullets": []}
            slides.append(cur)
        else:
            if cur is None:
                cur = {"title": title or "Badseed", "bullets": []}
                slides.append(cur)
            if kind == "table":
                for r in val:
                    cur["bullets"].append(" · ".join(r))
            else:
                cur["bullets"].append(val)
    if not slides:
        slides = [{"title": title or "Badseed", "bullets": [content[:200]]}]
    for s in slides:
        lay = prs.slide_layouts[1]  # 标题 + 内容
        slide = prs.slides.add_slide(lay)
        slide.shapes.title.text = s["title"]
        body = slide.placeholders[1].text_frame
        body.clear()
        for i, b in enumerate(s["bullets"][:9]):
            p = body.paragraphs[0] if i == 0 else body.add_paragraph()
            p.text = b[:120]
            p.font.size = Pt(18)
    buf = io.BytesIO()
    prs.save(buf)
    return buf.getvalue()


def gen_xlsx(title, content):
    from openpyxl import Workbook
    wb = Workbook()
    ws = wb.active
    ws.title = (title or "Sheet1")[:28] or "Sheet1"
    for kind, val in parse_blocks(content):
        if kind == "table":
            for r in val:
                ws.append(r)
        else:
            ws.append([val])
    buf = io.BytesIO()
    wb.save(buf)
    return buf.getvalue()


def gen_pdf(title, content):
    from reportlab.lib.pagesizes import A4
    from reportlab.lib.styles import ParagraphStyle
    from reportlab.lib.units import mm
    from reportlab.pdfbase import pdfmetrics
    from reportlab.pdfbase.cidfonts import UnicodeCIDFont
    from reportlab.platypus import SimpleDocTemplate, Paragraph, Spacer, Table, TableStyle
    from reportlab.lib import colors

    pdfmetrics.registerFont(UnicodeCIDFont("STSong-Light"))
    styles = {
        "title": ParagraphStyle("t", fontName="STSong-Light", fontSize=20, leading=28, spaceAfter=10),
        "h1": ParagraphStyle("h1", fontName="STSong-Light", fontSize=15, leading=22, spaceBefore=8, spaceAfter=4),
        "h2": ParagraphStyle("h2", fontName="STSong-Light", fontSize=13, leading=20, spaceBefore=6, spaceAfter=3),
        "h3": ParagraphStyle("h3", fontName="STSong-Light", fontSize=12, leading=18, spaceBefore=4, spaceAfter=2),
        "para": ParagraphStyle("p", fontName="STSong-Light", fontSize=10.5, leading=17, spaceAfter=3),
        "bullet": ParagraphStyle("b", fontName="STSong-Light", fontSize=10.5, leading=17, leftIndent=12, bulletIndent=2, spaceAfter=2),
    }
    buf = io.BytesIO()
    doc = SimpleDocTemplate(buf, pagesize=A4, leftMargin=18 * mm, rightMargin=18 * mm, topMargin=18 * mm, bottomMargin=18 * mm, title=title or "Badseed")
    story = []
    if title:
        story.append(Paragraph(esc(title), styles["title"]))
    for kind, val in parse_blocks(content):
        if kind == "table":
            data = [[Paragraph(esc(c), styles["para"]) for c in r] for r in val]
            cols = max(len(r) for r in val)
            data = [r + [Paragraph("", styles["para"])] * (cols - len(r)) for r in data]
            t = Table(data, repeatRows=1)
            t.setStyle(TableStyle([("GRID", (0, 0), (-1, -1), 0.4, colors.HexColor("#c8ccd4")), ("VALIGN", (0, 0), (-1, -1), "TOP")]))
            story.append(t)
            story.append(Spacer(1, 4))
        elif kind == "bullet":
            story.append(Paragraph(esc(val), styles["bullet"], bulletText="•"))
        else:
            story.append(Paragraph(esc(val), styles.get(kind, styles["para"])))
    doc.build(story)
    return buf.getvalue()


class _HTMLTextExtractor(HTMLParser):
    """用标准库 HTMLParser 抽取网页正文，忽略脚本与样式。"""
    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.parts = []
        self.skip = 0

    def handle_starttag(self, tag, attrs):
        if tag in ("script", "style"):
            self.skip += 1
        elif tag in ("p", "div", "section", "article", "header", "footer", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "br"):
            self.parts.append("\n")

    def handle_endtag(self, tag):
        if tag in ("script", "style") and self.skip > 0:
            self.skip -= 1
        elif tag in ("p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6"):
            self.parts.append("\n")

    def handle_data(self, data):
        if self.skip == 0:
            self.parts.append(data)

    def text(self):
        lines = []
        for raw in "".join(self.parts).splitlines():
            line = " ".join(raw.split()).strip()
            if line:
                lines.append(line)
        return "\n".join(lines).strip()


def _html_to_text(data):
    parser = _HTMLTextExtractor()
    try:
        parser.feed(data.decode("utf-8", errors="ignore"))
        parser.close()
    except Exception:
        return ""
    return parser.text()


def extract_text(name, data):
    """从上传文件里抽取纯文本，供对话当上下文用。"""
    ext = os.path.splitext(name or "")[1].lower()
    if not data:
        return ""
    if ext == ".pdf":
        import fitz  # pymupdf
        doc = fitz.open(stream=data, filetype="pdf")
        parts = []
        for page in doc:
            parts.append(page.get_text("text"))
        doc.close()
        return "\n\n".join(p.strip() for p in parts if p.strip())
    if ext == ".docx":
        from docx import Document
        doc = Document(io.BytesIO(data))
        parts = [p.text.strip() for p in doc.paragraphs if p.text.strip()]
        for tbl in doc.tables:
            for row in tbl.rows:
                cells = [c.text.strip() for c in row.cells]
                if any(cells):
                    parts.append(" | ".join(cells))
        return "\n".join(parts)
    if ext == ".doc":
        raise ValueError("旧版 .doc 暂不支持，请另存为 .docx 后再上传")
    if ext == ".pptx":
        from pptx import Presentation
        prs = Presentation(io.BytesIO(data))
        parts = []
        for i, slide in enumerate(prs.slides, 1):
            texts = []
            for shp in slide.shapes:
                if getattr(shp, "has_text_frame", False) and shp.text_frame.text.strip():
                    texts.append(shp.text_frame.text.strip())
            if texts:
                parts.append(f"## 第 {i} 页\n" + "\n".join(texts))
        return "\n\n".join(parts)
    if ext in (".xlsx", ".xlsm"):
        import openpyxl
        wb = openpyxl.load_workbook(io.BytesIO(data), read_only=True, data_only=True)
        parts = []
        for ws in wb.worksheets:
            lines = []
            for row in ws.iter_rows(values_only=True):
                cells = ["" if c is None else str(c) for c in row]
                if any(c.strip() for c in cells):
                    lines.append(" | ".join(cells).rstrip(" |"))
                if len(lines) >= 500:
                    break
            if lines:
                parts.append(f"## 工作表：{ws.title}\n" + "\n".join(lines))
        wb.close()
        return "\n\n".join(parts)
    if ext in (".html", ".htm"):
        return _html_to_text(data)
    if ext in (".txt", ".md", ".csv", ".json", ".log"):
        return data.decode("utf-8", errors="ignore").strip()
    raise ValueError("不支持抽取该类型：" + ext)


def esc(s):
    return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")


GEN = {
    "docx": (gen_docx, "application/vnd.openxmlformats-officedocument.wordprocessingml.document"),
    "pptx": (gen_pptx, "application/vnd.openxmlformats-officedocument.presentationml.presentation"),
    "xlsx": (gen_xlsx, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"),
    "pdf": (gen_pdf, "application/pdf"),
}


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/health":
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(b'{"ok":true,"service":"badseed-docs","parser":"mistune"}')
            return
        self.send_response(404)
        self.end_headers()

    def do_POST(self):
        if self.path.startswith("/extract"):
            from urllib.parse import urlparse, parse_qs
            try:
                n = int(self.headers.get("Content-Length", 0))
                raw = self.rfile.read(n) if n else b""
                name = (parse_qs(urlparse(self.path).query).get("name") or [""])[0]
                text = extract_text(name, raw)
                out = json.dumps({"text": text[:300000]}, ensure_ascii=False).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json; charset=utf-8")
                self.send_header("Content-Length", str(len(out)))
                self.end_headers()
                self.wfile.write(out)
            except Exception as e:  # noqa
                msg = json.dumps({"error": str(e)}, ensure_ascii=False).encode()
                self.send_response(400)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(msg)))
                self.end_headers()
                self.wfile.write(msg)
            return
        if self.path != "/generate":
            self.send_response(404)
            self.end_headers()
            return
        try:
            n = int(self.headers.get("Content-Length", 0))
            body = json.loads(self.rfile.read(n) or b"{}")
            kind = (body.get("kind") or "docx").lower()
            if kind not in GEN:
                raise ValueError("unsupported kind")
            fn, ctype = GEN[kind]
            data = fn(body.get("title") or "", body.get("content") or "")
            self.send_response(200)
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        except Exception as e:  # noqa
            msg = json.dumps({"error": str(e)}, ensure_ascii=False).encode()
            self.send_response(400)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(msg)))
            self.end_headers()
            self.wfile.write(msg)

    def log_message(self, *a):
        pass


if __name__ == "__main__":
    print(f"badseed docs service on {HOST}:{PORT}", flush=True)
    ThreadingHTTPServer((HOST, PORT), Handler).serve_forever()