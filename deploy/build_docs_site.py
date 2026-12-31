#!/usr/bin/env python3
"""把仓库 Markdown 文档构建为可离线部署的静态文档站。

依赖 PyPI 的 markdown 包（pip install markdown）；输出为纯静态 HTML/CSS/JS，不依赖外部 CDN。
用法：python3 deploy/build_docs_site.py [--out docs-site] [--clean]
"""
from __future__ import annotations

import argparse
import html
import shutil
import sys
from pathlib import Path
from urllib.parse import quote

ROOT = Path(__file__).resolve().parents[1]

PAGES = [
    ("index", "文档首页", "README.md", "项目总览、功能、快速开始与路线图"),
    ("runbook", "运行手册", "docs/RUNBOOK.zh-CN.md", "本地启动、部署升级、回滚、备份与故障排查"),
    ("remaining-plan", "剩余工作与收口", "docs/REMAINING-WORK-PLAN.zh-CN.md", "v1.47.0 未完成项清单、展开设计与验收结果"),
    ("acp", "ACP 与编辑器", "docs/ACP.zh-CN.md", "Zed / VS Code 等编辑器的 Agent Client Protocol 接入"),
    ("desktop-mobile", "桌面 / 移动 / PWA", "docs/DESKTOP-MOBILE-PWA.md", "TUI、Windows 连接页、PWA 与移动远控"),
    ("design", "设计规范", "docs/DESIGN.zh-CN.md", "界面与交互设计基线"),
    ("architecture", "架构说明", "docs/ARCHITECTURE.zh-CN.md", "服务端、前端与执行链路架构"),
    ("prd", "产品需求", "docs/PRD.zh-CN.md", "能力范围与接口索引"),
    ("roadmap", "路线图", "docs/ROADMAP.zh-CN.md", "阶段目标与当前状态"),
    ("codex-parity", "Codex 对标计划", "docs/CODEX-PARITY-PLAN.zh-CN.md", "Codex 对标清单、收口说明与非目标"),
    ("zcode-parity", "ZCode 对标计划", "docs/ZCODE-PARITY-PLAN.zh-CN.md", "ZCode 前端/交互对标记录"),
    ("maintenance", "维护审计", "docs/MAINTENANCE-AUDIT.zh-CN.md", "v1.43.0 维护审计与边界"),
    ("infra", "基础设施审计", "docs/INFRA_AUDIT_zh-CN.md", "部署、备份、可观测性与安全审计"),
    ("accessibility", "可访问性审计", "docs/ACCESSIBILITY-AUDIT.zh-CN.md", "键盘、读屏与对比度验收"),
    ("changelog", "变更记录", "docs/CHANGELOG.zh-CN.md", "全部版本记录"),
]

CSS = r"""
:root { --bg:#fafafa; --panel:#fff; --text:#171717; --muted:#666; --line:#e5e5e5; --accent:#171717; --code:#f4f4f5; }
@media (prefers-color-scheme: dark) { :root { --bg:#0a0a0a; --panel:#141414; --text:#fafafa; --muted:#a3a3a3; --line:#2a2a2a; --accent:#fafafa; --code:#1f1f1f; } }
* { box-sizing: border-box; }
html { scroll-behavior: smooth; }
body { margin:0; background:var(--bg); color:var(--text); font:15px/1.7 system-ui,-apple-system,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif; }
a { color:inherit; text-decoration-color:var(--muted); text-underline-offset:2px; }
.layout { display:grid; grid-template-columns: 280px minmax(0, 1fr); min-height:100vh; }
.sidebar { border-right:1px solid var(--line); background:var(--panel); padding:22px 16px; position:sticky; top:0; height:100vh; overflow:auto; }
.brand { display:flex; align-items:center; gap:8px; font-weight:700; font-size:17px; margin:0 0 4px; }
.brand small { color:var(--muted); font-weight:400; font-size:12px; }
.search { width:100%; margin:14px 0; padding:9px 11px; border:1px solid var(--line); border-radius:10px; background:var(--bg); color:var(--text); font:inherit; }
.nav a { display:block; padding:8px 10px; border-radius:9px; text-decoration:none; margin:2px 0; }
.nav a:hover, .nav a[aria-current="page"] { background:var(--bg); }
.nav a span { display:block; font-weight:600; }
.nav a small { display:block; color:var(--muted); font-size:12px; line-height:1.45; }
.main { padding:32px clamp(18px, 4vw, 56px) 80px; max-width:1180px; width:100%; }
.topbar { display:flex; justify-content:space-between; gap:12px; align-items:center; margin-bottom:20px; color:var(--muted); font-size:13px; }
.topbar a { color:var(--muted); }
article { background:var(--panel); border:1px solid var(--line); border-radius:18px; padding:clamp(20px, 4vw, 44px); }
article h1 { font-size:2rem; line-height:1.25; margin-top:0; }
article h2 { font-size:1.35rem; margin-top:2.2em; padding-top:.4em; border-top:1px solid var(--line); }
article h3 { font-size:1.08rem; margin-top:1.8em; }
article img { max-width:100%; height:auto; border:1px solid var(--line); border-radius:12px; }
article pre { background:var(--code); border:1px solid var(--line); border-radius:12px; padding:14px 16px; overflow:auto; font-size:13px; line-height:1.55; }
code { font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace; font-size:.92em; background:var(--code); border-radius:5px; padding:.12em .35em; }
pre code { padding:0; background:transparent; }
blockquote { border-left:3px solid var(--line); margin:1em 0; padding:.2em 1em; color:var(--muted); }
table { width:100%; border-collapse:collapse; display:block; overflow-x:auto; font-size:14px; }
th, td { border:1px solid var(--line); padding:7px 10px; text-align:left; vertical-align:top; }
th { background:var(--code); }
hr { border:0; border-top:1px solid var(--line); margin:2em 0; }
.footer { color:var(--muted); font-size:12px; margin-top:18px; }
@media (max-width: 860px) {
  .layout { display:block; }
  .sidebar { position:static; height:auto; border-right:0; border-bottom:1px solid var(--line); padding:14px; }
  .nav { display:grid; grid-template-columns:repeat(auto-fit,minmax(150px,1fr)); gap:4px; }
  .nav a small { display:none; }
  .main { padding:18px 12px 50px; }
  article { padding:18px; border-radius:14px; }
}
"""

JS = r"""
(function(){
  const input = document.getElementById('doc-search');
  if (!input) return;
  const links = Array.from(document.querySelectorAll('.nav a'));
  input.addEventListener('input', function(){
    const q = input.value.trim().toLowerCase();
    links.forEach(function(a){
      a.style.display = !q || a.textContent.toLowerCase().includes(q) ? '' : 'none';
    });
  });
})();
"""


def render_markdown(text: str, md):
    return md.convert(text)


def rewrite_links(html_body: str, page_id: str, slug_to_page: dict[str, str]) -> str:
    # 绝对站内导航由模板生成；这里只修正文档之间的相对 Markdown 链接与 docs/assets 路径。
    for rel, slug in slug_to_page.items():
        html_body = html_body.replace(f'href="{rel}"', f'href="{slug}.html"')
        html_body = html_body.replace(f'href="./{rel}"', f'href="{slug}.html"')
    # 首页 README 内的 docs/*.md 和 docs/assets/* 路径在扁平站点中改写。
    for rel, slug in slug_to_page.items():
        if rel.startswith("docs/"):
            html_body = html_body.replace(f'href="{rel[5:]}"', f'href="{slug}.html"')
            html_body = html_body.replace(f'src="docs/{rel[7:]}"', f'src="assets/{rel[7:]}"')
            html_body = html_body.replace(f'src="{rel[5:]}"', f'src="assets/{rel[5:]}"')
    html_body = html_body.replace('src="docs/assets/', 'src="assets/')
    html_body = html_body.replace('src="./docs/assets/', 'src="assets/')
    html_body = html_body.replace('src="web/public/icon.svg"', 'src="assets/icon.svg"')
    repo = "https://github.com/badhope/badseed/blob/main/"
    link_rewrites = {
        "LICENSE": repo + "LICENSE",
        "SECURITY.md": repo + "SECURITY.md",
        "CONTRIBUTING.md": repo + "CONTRIBUTING.md",
        "deploy/.env.example": repo + "deploy/.env.example",
        "desktop/windows/README.md": repo + "desktop/windows/README.md",
        "docs/assets/screenshots/": "https://github.com/badhope/badseed/tree/main/docs/assets/screenshots",
    }
    for old_link, new_link in link_rewrites.items():
        html_body = html_body.replace(f'href="{old_link}"', f'href="{new_link}"')
    return html_body


def template(page_id, title, desc, body_html, nav_html, pages):
    return f"""<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{html.escape(title)} · Badseed 文档</title>
<meta name="description" content="{html.escape(desc)}">
<style>{CSS}</style>
</head>
<body>
<div class="layout">
  <aside class="sidebar">
    <div class="brand">Badseed <small>文档站</small></div>
    <input id="doc-search" class="search" type="search" placeholder="筛选文档…" aria-label="筛选文档">
    <nav class="nav" aria-label="文档导航">{nav_html}</nav>
  </aside>
  <main class="main">
    <div class="topbar">
      <span>Badseed 自托管 AI 工作台</span>
      <a href="https://github.com/badhope/badseed" rel="noopener">GitHub</a>
    </div>
    <article>{body_html}</article>
    <div class="footer">由 <code>deploy/build_docs_site.py</code> 从仓库 Markdown 生成 · 离线可读 · 无外部依赖</div>
  </main>
</div>
<script>{JS}</script>
</body>
</html>
"""


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default=str(ROOT / "docs-site"), help="输出目录")
    ap.add_argument("--clean", action="store_true", help="构建前清空输出目录")
    args = ap.parse_args()
    try:
        import markdown
    except ImportError:
        print("缺少 Python markdown 包：请先运行 pip install markdown", file=sys.stderr)
        return 2
    out = Path(args.out).resolve()
    if args.clean and out.exists():
        shutil.rmtree(out)
    out.mkdir(parents=True, exist_ok=True)
    available = []
    for slug, title, rel, desc in PAGES:
        src = ROOT / rel
        if src.exists():
            available.append((slug, title, rel, desc, src))
    slug_to_page = {rel: slug for slug, _, rel, _, _ in available}
    md = markdown.Markdown(extensions=["extra", "tables", "fenced_code", "toc", "sane_lists"])
    for slug, title, rel, desc, src in available:
        md.reset()
        body = render_markdown(src.read_text(encoding="utf-8"), md)
        body = rewrite_links(body, slug, slug_to_page)
        nav_items = []
        for s, t, _, d, _ in available:
            cur = ' aria-current="page"' if s == slug else ""
            nav_items.append(f'<a href="{s}.html"{cur}><span>{html.escape(t)}</span><small>{html.escape(d)}</small></a>')
        page_html = template(slug, title, desc, body, "".join(nav_items), available)
        (out / f"{slug}.html").write_text(page_html, encoding="utf-8")
    assets_src = ROOT / "docs" / "assets"
    target = out / "assets"
    if target.exists():
        shutil.rmtree(target)
    if assets_src.exists():
        shutil.copytree(assets_src, target)
    else:
        target.mkdir(parents=True, exist_ok=True)
    icon_src = ROOT / "web" / "public" / "icon.svg"
    if icon_src.exists():
        shutil.copy2(icon_src, target / "icon.svg")
    # 兼容静态服务器与 nginx alias 的静态标记。
    (out / ".nojekyll").write_text("", encoding="utf-8")
    print(f"docs site built: {len(available)} pages -> {out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
