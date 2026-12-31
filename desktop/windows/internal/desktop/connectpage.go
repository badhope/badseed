package desktop

import (
	"bytes"
	"html/template"
	"strings"
)

// buildVersion 用于 User-Agent 与连接页展示，Windows 入口启动时由 buildinfo.Version 注入。
var buildVersion = "1.0.0"

// SetBuildVersion 注入当前桌面端版本号。
func SetBuildVersion(v string) {
	if strings.TrimSpace(v) != "" {
		buildVersion = strings.TrimSpace(v)
	}
}

// ConnectPageData 是本地连接页的渲染数据。
type ConnectPageData struct {
	Version      string
	DefaultURL   string
	Recent       []string
	CloseToTray  bool
	Hotkey       string
	InitialError string
}

// ConnectPageHTML 生成内嵌于客户端的本地连接页（中性 ZCode 视觉）。
func ConnectPageHTML(data ConnectPageData) string {
	if data.DefaultURL == "" {
		data.DefaultURL = DefaultServerURL
	}
	if data.Version == "" {
		data.Version = buildVersion
	}
	if data.Hotkey == "" {
		data.Hotkey = "Ctrl+Alt+B"
	}
	var buf bytes.Buffer
	if err := connectPageTpl.Execute(&buf, data); err != nil {
		return fallbackConnectHTML()
	}
	return buf.String()
}

func fallbackConnectHTML() string {
	return `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>Badseed Desktop</title>` +
		`<body style="background:#FAFAFA;color:#171717;font-family:Microsoft YaHei,sans-serif;padding:48px">` +
		`<h1>Badseed Desktop</h1><p>连接页加载失败。请从托盘菜单选择「切换服务器…」重试。</p></body></html>`
}

var connectPageTpl = template.Must(template.New("connect").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Badseed Desktop</title>
<style>
  :root {
    --bg: #FAFAFA; --panel: #FFFFFF; --ink: #171717; --ink-2: #404040; --sub: #6B6B6B;
    --line: rgba(10,10,10,.10); --line-strong: rgba(10,10,10,.18); --soft: #F5F5F5; --danger: #DC2626;
  }
  * { box-sizing: border-box; }
  html, body { min-height: 100%; }
  body {
    margin: 0; color: var(--ink);
    font-family: "Microsoft YaHei UI", "Microsoft YaHei", "PingFang SC", "Noto Sans SC", system-ui, sans-serif;
    background: var(--bg);
  }
  .wrap {
    position: relative; max-width: 1120px; margin: 0 auto; min-height: 100vh;
    padding: 46px 52px; display: grid; grid-template-columns: 1.05fr .95fr; gap: 56px; align-items: center;
  }
  .eyebrow { font-size: 11.5px; letter-spacing: .18em; color: var(--sub); text-transform: uppercase; margin-bottom: 18px; }
  .brandline { display: flex; align-items: center; gap: 13px; margin-bottom: 34px; }
  .mark { width: 52px; height: 52px; flex: none; }
  .brandline b { font-size: 20px; letter-spacing: -.01em; display: block; color: var(--ink); }
  .brandline span { display: block; font-size: 11px; letter-spacing: .12em; color: var(--sub); margin-top: 3px; }
  h1.hero {
    margin: 0; font-weight: 650; font-size: clamp(44px, 5.2vw, 68px); line-height: 1.08; letter-spacing: -.035em;
    color: var(--ink);
  }
  .hero-lead { margin: 22px 0 30px; max-width: 470px; color: var(--sub); font-size: 14.5px; line-height: 1.9; }
  .points { display: flex; flex-direction: column; gap: 11px; padding: 0; margin: 0; list-style: none; }
  .points li { display: flex; gap: 11px; align-items: flex-start; color: var(--ink-2); font-size: 13.5px; line-height: 1.7; }
  .points i { width: 6px; height: 6px; border-radius: 50%; background: var(--ink); flex: none; margin-top: 8px; }
  .side { display: flex; flex-direction: column; gap: 16px; min-width: 0; }
  .card {
    background: var(--panel); color: var(--ink); border: 1px solid var(--line); border-radius: 16px; padding: 32px 32px 26px;
    box-shadow: 0 8px 28px rgba(0,0,0,.05);
  }
  .card-head { display: flex; justify-content: space-between; gap: 12px; align-items: center; margin-bottom: 16px; }
  .card-kicker { font-size: 11px; letter-spacing: .14em; color: var(--sub); text-transform: uppercase; }
  .version-pill { font-size: 11px; padding: 5px 10px; border-radius: 999px; border: 1px solid var(--line); color: var(--sub); background: var(--soft); white-space: nowrap; }
  .card h2 { margin: 0 0 8px; font-size: 26px; line-height: 1.25; letter-spacing: -.02em; color: var(--ink); }
  .card p.sub { margin: 0 0 22px; color: var(--sub); font-size: 13.5px; line-height: 1.8; }
  label.field-label { display: block; font-size: 12px; font-weight: 600; color: var(--ink-2); margin: 0 0 8px; }
  .input-row { display: flex; gap: 10px; align-items: stretch; }
  #server {
    flex: 1; min-width: 0; height: 48px; border-radius: 10px; border: 1px solid var(--line-strong);
    background: var(--panel); color: var(--ink); padding: 0 14px; font-size: 14px; outline: none;
    font-family: "Cascadia Mono", "Consolas", "Microsoft YaHei UI", monospace;
    transition: border-color .15s, box-shadow .15s;
  }
  #server:focus { border-color: var(--ink); box-shadow: 0 0 0 3px rgba(10,10,10,.08); }
  button { font-family: inherit; cursor: pointer; }
  button:focus-visible, a:focus-visible, input:focus-visible { outline: 2px solid var(--ink); outline-offset: 2px; }
  #server::placeholder { color: var(--sub); }
  .btn-primary {
    height: 48px; border: 0; border-radius: 10px; padding: 0 18px; background: var(--ink); color: var(--bg);
    font-weight: 600; font-size: 14px; white-space: nowrap; transition: background .15s, transform .15s;
  }
  .btn-primary:hover:not(:disabled) { background: #262626; }
  .btn-primary:active:not(:disabled) { transform: translateY(1px); }
  .btn-primary:disabled { opacity: .55; cursor: wait; }
  .hint { margin-top: 10px; color: var(--sub); font-size: 12px; line-height: 1.7; }
  .status { margin-top: 14px; min-height: 22px; font-size: 12.5px; line-height: 1.65; color: var(--ink-2); border-radius: 8px; overflow-wrap: anywhere; }
  .status:empty { display: none; }
  .status[data-kind=busy] { color: var(--ink-2); }
  .status[data-kind=err] { color: var(--danger); background: #FEF2F2; padding: 9px 11px; border: 1px solid rgba(220,38,38,.2); }
  .recent { margin-top: 22px; padding-top: 18px; border-top: 1px dashed var(--line-strong); }
  .recent-title { font-size: 11.5px; letter-spacing: .1em; color: var(--sub); margin-bottom: 9px; }
  .recent-list { display: flex; flex-direction: column; gap: 7px; }
  .recent-item {
    display: flex; align-items: center; gap: 9px; width: 100%; text-align: left; min-height: 44px;
    padding: 9px 12px; border-radius: 9px; border: 1px solid var(--line);
    background: var(--panel); color: var(--ink-2); font-size: 12.5px; overflow-wrap: anywhere; transition: background .15s, border-color .15s;
  }
  .recent-item:hover { background: var(--soft); border-color: var(--line-strong); }
  .recent-item b { flex: none; color: var(--sub); font-family: Consolas, monospace; font-size: 11px; }
  .card-foot { margin-top: 22px; padding-top: 14px; border-top: 1px solid var(--line); display: flex; justify-content: space-between; gap: 8px 14px; align-items: center; flex-wrap: wrap; }
  .meta { color: var(--sub); font-size: 11.5px; line-height: 1.6; flex: 1 1 210px; }
  .link-btn { border: 0; background: none; color: var(--ink); font-weight: 600; font-size: 12.5px; padding: 9px 4px; min-height: 44px; display: inline-flex; align-items: center; text-decoration: underline; text-underline-offset: 3px; border-radius: 8px; }
  .link-btn:hover { color: #404040; }
  @media (prefers-reduced-motion: reduce) { * { transition: none !important; } }
  .footnote { color: var(--sub); font-size: 11.5px; line-height: 1.7; padding: 0 6px; }
  @media (max-width: 980px) {
    .wrap { grid-template-columns: 1fr; gap: 30px; padding: 34px 26px; align-items: start; }
    h1.hero { font-size: 44px; }
    .hero-lead { margin: 16px 0 20px; }
    .points { display: none; }
  }
  @media (max-width: 560px) {
    .wrap { padding: 24px 16px; }
    .card { padding: 24px 20px; border-radius: 14px; }
    .input-row { flex-direction: column; }
    .btn-primary { width: 100%; }
  }
</style>
</head>
<body>
<div class="wrap">
  <section class="brand">
    <div class="eyebrow">BADSEED · WINDOWS CLIENT</div>
    <div class="brandline">
      <svg class="mark" viewBox="0 0 96 96" aria-hidden="true"><rect x="6" y="6" width="84" height="84" rx="22" fill="#0A0A0A"/><text x="48" y="62" text-anchor="middle" font-size="44" font-weight="700" fill="#FAFAFA" font-family="system-ui,-apple-system,sans-serif">B</text></svg>
      <div><b>Badseed Desktop</b><span>WINDOWS · v{{.Version}}</span></div>
    </div>
    <h1 class="hero">把想法<br>种下。</h1>
    <p class="hero-lead">一个轻量的 Windows 桌面入口，连接你自己的 Badseed 自托管工作台。界面、对话、资料与自动化仍然都在服务器上，客户端只负责原生外壳与桌面体验。</p>
    <ul class="points">
      <li><i></i><span>系统自带 WebView2，单 EXE 即开即用，不捆绑 Chromium</span></li>
      <li><i></i><span>托盘常驻、全局快捷键 <b>{{.Hotkey}}</b> 随时唤出，窗口位置自动记忆</span></li>
      <li><i></i><span>不复制业务代码：登录态、流式对话、工作区与更新全部复用现有服务端</span></li>
    </ul>
  </section>

  <section class="side">
    <form class="card" id="connect-form" autocomplete="off" novalidate>
      <div class="card-head">
        <span class="card-kicker">CONNECT</span>
        <span class="version-pill">Windows x64 · v{{.Version}}</span>
      </div>
      <h2>连接到你的 Badseed</h2>
      <p class="sub">输入官方站点或自托管实例地址。连接前会请求 <code>/api/health</code> 确认对方确实是 Badseed 服务。</p>
      <label class="field-label" for="server">服务器地址</label>
      <div class="input-row">
        <input id="server" name="server" type="text" inputmode="url" autocomplete="url" spellcheck="false" aria-describedby="server-hint" value="{{.DefaultURL}}" placeholder="https://bs.badhope.top">
        <button class="btn-primary" id="connect" type="submit">测试并连接 →</button>
      </div>
      <div class="hint" id="server-hint">支持 <code>https://</code> 域名或同网段 <code>http://</code> 地址；也可以带子路径，例如 <code>https://example.com/badseed</code>。</div>
      <div class="status" id="status" role="status" aria-live="polite"{{if .InitialError}} data-kind="err"{{end}}>{{.InitialError}}</div>
      {{if .Recent}}
      <div class="recent">
        <div class="recent-title">最近连接</div>
        <div class="recent-list">
          {{range .Recent}}<button type="button" class="recent-item" data-recent="{{.}}"><b>↗</b><span>{{.}}</span></button>{{end}}
        </div>
      </div>
      {{end}}
      <div class="card-foot">
        <span class="meta">按 <b>{{.Hotkey}}</b> 显示/隐藏窗口{{if .CloseToTray}} · 关闭收进托盘{{end}}</span>
        <button type="button" class="link-btn" id="browser">在浏览器中打开</button>
      </div>
    </form>
    <div class="footnote">数据与账号只保存在你的 Badseed 服务器与你本机的 WebView2 登录态中。遇到连接问题，可从托盘菜单选择「切换服务器…」重试。</div>
  </section>
</div>
<script>
(function () {
  var form = document.getElementById('connect-form');
  var input = document.getElementById('server');
  var button = document.getElementById('connect');
  var statusEl = document.getElementById('status');
  var browserBtn = document.getElementById('browser');
  var busy = false;
  var timer = null;

  function setStatus(text, kind) {
    statusEl.textContent = text || '';
    statusEl.setAttribute('data-kind', kind || '');
  }
  function finish(res) {
    if (timer) { clearTimeout(timer); timer = null; }
    busy = false;
    button.disabled = false;
    button.textContent = '测试并连接 →';
    form.removeAttribute('aria-busy');
    if (res && res.ok === false) {
      setStatus(res.error || '连接失败，请检查服务器地址。', 'err');
      input.focus();
    }
  }
  window.__badseedConnectResult = finish;
  window.__badseedRetry = function () { submit(); };

  function submit() {
    if (busy) return;
    var url = (input.value || '').trim();
    if (!url) { setStatus('请输入服务器地址。', 'err'); input.focus(); return; }
    if (typeof window.badseedConnect !== 'function') {
      setStatus('桌面桥接尚未就绪，请稍候重试或直接用浏览器打开。', 'err');
      return;
    }
    busy = true;
    button.disabled = true;
    button.textContent = '正在检查服务器…';
    form.setAttribute('aria-busy', 'true');
    setStatus('正在检查 /api/health 并确认服务版本…', 'busy');
    timer = setTimeout(function () { finish({ ok: false, error: '连接超时，请检查地址与网络后重试。' }); }, 16000);
    try {
      var p = window.badseedConnect(url);
      if (p && typeof p.catch === 'function') {
        p.catch(function (e) { finish({ ok: false, error: '桌面桥接调用失败：' + (e && e.message ? e.message : e) }); });
      }
    } catch (e) {
      finish({ ok: false, error: '桌面桥接调用失败：' + (e && e.message ? e.message : e) });
    }
  }
  form.addEventListener('submit', function (e) { e.preventDefault(); submit(); });
  var recent = document.querySelectorAll('[data-recent]');
  for (var i = 0; i < recent.length; i++) {
    recent[i].addEventListener('click', function () {
      input.value = this.getAttribute('data-recent') || '';
      submit();
    });
  }
  browserBtn.addEventListener('click', async function () {
    var url = (input.value || '').trim() || input.defaultValue;
    if (typeof window.badseedOpenExternal !== 'function') {
      setStatus('当前环境不支持打开系统浏览器。', 'err');
      return;
    }
    try {
      var res = await window.badseedOpenExternal(url);
      var data = res;
      if (typeof res === 'string') { try { data = JSON.parse(res); } catch (e) { data = null; } }
      if (data && data.ok === false) {
        setStatus(data.error || '无法打开系统浏览器，请检查服务器地址。', 'err');
      }
    } catch (e) {
      setStatus('无法打开系统浏览器：' + (e && e.message ? e.message : e), 'err');
    }
  });
  setTimeout(function () { try { input.focus(); input.select(); } catch (e) { /* 忽略 */ } }, 120);
})();
</script>
</body>
</html>`))
