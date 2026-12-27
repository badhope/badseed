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

// ConnectPageHTML 生成内嵌于客户端的本地连接页（Nocturne Seed 视觉）。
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
		`<body style="background:#07110d;color:#f3e9d2;font-family:Microsoft YaHei,sans-serif;padding:48px">` +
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
    --forest: #07110d; --forest-2: #0c1c14; --paper: #f3e9d2; --paper-2: #ece0c5;
    --ink: #142019; --muted: #556558; --lime: #c8f36a; --lime-ink: #0b1511;
    --line: rgba(20, 32, 25, .14); --ember: #e8623c;
  }
  * { box-sizing: border-box; }
  html, body { min-height: 100%; }
  body {
    margin: 0; color: var(--paper);
    font-family: "Microsoft YaHei UI", "Microsoft YaHei", "PingFang SC", "Noto Sans SC", system-ui, sans-serif;
    background:
      radial-gradient(1100px 680px at 82% 18%, rgba(200, 243, 106, .10), transparent 64%),
      radial-gradient(800px 600px at 6% 92%, rgba(47, 107, 63, .26), transparent 66%),
      linear-gradient(160deg, #07110d 0%, #0a1711 46%, #07110d 100%);
  }
  body::before {
    content: ""; position: fixed; inset: 0; pointer-events: none; opacity: .5;
    background:
      radial-gradient(2px 2px at 14% 22%, rgba(200,243,106,.5), transparent 60%),
      radial-gradient(1.5px 1.5px at 78% 16%, rgba(243,233,210,.45), transparent 60%),
      radial-gradient(2px 2px at 88% 70%, rgba(200,243,106,.38), transparent 60%),
      radial-gradient(1.5px 1.5px at 32% 84%, rgba(243,233,210,.3), transparent 60%);
  }
  .wrap {
    position: relative; max-width: 1180px; margin: 0 auto; min-height: 100vh;
    padding: 46px 52px; display: grid; grid-template-columns: 1.05fr .95fr; gap: 56px; align-items: center;
  }
  .eyebrow {
    font-size: 11.5px; letter-spacing: .22em; color: #9eb4a6; text-transform: uppercase; margin-bottom: 18px;
  }
  .brandline { display: flex; align-items: center; gap: 13px; margin-bottom: 34px; }
  .mark { width: 58px; height: 58px; flex: none; filter: drop-shadow(0 10px 24px rgba(0,0,0,.35)); }
  .brandline b { font-size: 20px; letter-spacing: .01em; display: block; }
  .brandline span { display: block; font-size: 11px; letter-spacing: .18em; color: #9eb4a6; margin-top: 3px; }
  h1.hero {
    margin: 0; font-family: "Noto Serif SC", "Source Han Serif SC", "Songti SC", "STSong", "SimSun", serif;
    font-weight: 700; font-size: clamp(46px, 5.4vw, 72px); line-height: 1.06; letter-spacing: -.04em;
    color: #f2f0e6;
  }
  .hero-lead { margin: 22px 0 30px; max-width: 470px; color: #b7c7ba; font-size: 14.5px; line-height: 1.9; }
  .points { display: flex; flex-direction: column; gap: 11px; padding: 0; margin: 0; list-style: none; }
  .points li { display: flex; gap: 11px; align-items: flex-start; color: #cfdccf; font-size: 13.5px; line-height: 1.7; }
  .points i {
    width: 7px; height: 7px; border-radius: 50%; background: var(--lime); flex: none; margin-top: 7px;
    box-shadow: 0 0 0 4px rgba(200,243,106,.12);
  }
  .side { display: flex; flex-direction: column; gap: 16px; min-width: 0; }
  .card {
    background: linear-gradient(165deg, #f6eedc 0%, var(--paper) 48%, var(--paper-2) 100%);
    color: var(--ink); border-radius: 26px; padding: 34px 34px 28px;
    box-shadow: 0 30px 80px rgba(0,0,0,.42), inset 0 0 0 1px rgba(20,32,25,.08);
  }
  .card-head { display: flex; justify-content: space-between; gap: 12px; align-items: center; margin-bottom: 16px; }
  .card-kicker { font-size: 11px; letter-spacing: .16em; color: #506254; text-transform: uppercase; }
  .version-pill {
    font-size: 11px; padding: 5px 10px; border-radius: 999px; border: 1px solid rgba(20,32,25,.16);
    color: #2f4a37; background: rgba(255,255,255,.35); white-space: nowrap;
  }
  .card h2 {
    margin: 0 0 8px; font-family: "Noto Serif SC", "Source Han Serif SC", "SimSun", serif;
    font-size: 28px; line-height: 1.2; letter-spacing: -.02em; color: #142019;
  }
  .card p.sub { margin: 0 0 22px; color: #4d5f51; font-size: 13.5px; line-height: 1.8; }
  label.field-label { display: block; font-size: 12px; font-weight: 700; color: #2c3f32; margin: 0 0 8px; }
  .input-row { display: flex; gap: 10px; align-items: stretch; }
  #server {
    flex: 1; min-width: 0; height: 50px; border-radius: 14px; border: 1px solid rgba(20,32,25,.22);
    background: rgba(255,251,241,.82); color: #142019; padding: 0 15px; font-size: 14px; outline: none;
    font-family: "Cascadia Mono", "Consolas", "Microsoft YaHei UI", monospace;
    transition: border-color .15s, box-shadow .15s;
  }
  #server:focus { border-color: #355f2b; box-shadow: 0 0 0 3px rgba(53,95,43,.16); }
  button { font-family: inherit; cursor: pointer; }
  button:focus-visible, a:focus-visible, input:focus-visible { outline: 2px solid #1e4627; outline-offset: 2px; }
  #server::placeholder { color: #6b7b6d; }
  .btn-primary {
    height: 50px; border: 0; border-radius: 14px; padding: 0 20px; background: var(--lime); color: var(--lime-ink);
    font-weight: 800; font-size: 14px; white-space: nowrap; box-shadow: 0 10px 24px rgba(90,130,20,.18);
    transition: filter .15s, transform .15s;
  }
  .btn-primary:hover:not(:disabled) { filter: brightness(1.04); }
  .btn-primary:active:not(:disabled) { transform: translateY(1px); }
  .btn-primary:disabled { opacity: .62; cursor: wait; }
  .hint { margin-top: 10px; color: #516355; font-size: 12px; line-height: 1.7; }
  .status {
    margin-top: 14px; min-height: 22px; font-size: 12.5px; line-height: 1.65; color: #4d5f51;
    border-radius: 10px; overflow-wrap: anywhere;
  }
  .status:empty { display: none; }
  .status[data-kind=busy] { color: #3c5b46; }
  .status[data-kind=err] { color: #a63a25; background: rgba(232,98,60,.10); padding: 9px 11px; border: 1px solid rgba(180,71,47,.25); }
  .recent { margin-top: 22px; padding-top: 18px; border-top: 1px dashed rgba(20,32,25,.16); }
  .recent-title { font-size: 11.5px; letter-spacing: .12em; color: #516355; margin-bottom: 9px; }
  .recent-list { display: flex; flex-direction: column; gap: 7px; }
  .recent-item {
    display: flex; align-items: center; gap: 9px; width: 100%; text-align: left; min-height: 44px;
    padding: 10px 12px; border-radius: 11px; border: 1px solid rgba(20,32,25,.13);
    background: rgba(255,251,241,.46); color: #263a2d; font-size: 12.5px; overflow-wrap: anywhere;
    transition: background .15s, border-color .15s;
  }
  .recent-item:hover { background: rgba(255,251,241,.88); border-color: rgba(53,95,43,.34); }
  .recent-item:active { background: rgba(255,251,241,1); }
  .recent-item b { flex: none; color: #2f6b3f; font-family: Consolas, monospace; font-size: 11px; }
  .card-foot {
    margin-top: 22px; padding-top: 14px; border-top: 1px solid rgba(20,32,25,.11);
    display: flex; justify-content: space-between; gap: 8px 14px; align-items: center; flex-wrap: wrap;
  }
  .meta { color: #526456; font-size: 11.5px; line-height: 1.6; flex: 1 1 210px; }
  .link-btn {
    border: 0; background: none; color: #2f5a36; font-weight: 700; font-size: 12.5px;
    padding: 9px 4px; min-height: 38px; display: inline-flex; align-items: center;
    text-decoration: underline; text-underline-offset: 3px; border-radius: 8px;
  }
  .link-btn:hover { color: #142019; }
  @media (prefers-reduced-motion: reduce) {
    * { transition: none !important; }
  }
  .footnote { color: #8fa596; font-size: 11.5px; line-height: 1.7; padding: 0 6px; }
  @media (max-width: 980px) {
    .wrap { grid-template-columns: 1fr; gap: 30px; padding: 34px 26px; align-items: start; }
    h1.hero { font-size: 44px; }
    .hero-lead { margin: 16px 0 20px; }
    .points { display: none; }
  }
  @media (max-width: 560px) {
    .wrap { padding: 24px 16px; }
    .card { padding: 24px 20px; border-radius: 20px; }
    .input-row { flex-direction: column; }
    .btn-primary { width: 100%; }
  }
</style>
</head>
<body>
<div class="wrap">
  <section class="brand">
    <div class="eyebrow">NOCTURNE SEED · WINDOWS CLIENT</div>
    <div class="brandline">
      <svg class="mark" viewBox="0 0 96 96" aria-hidden="true">
        <circle cx="48" cy="48" r="43" fill="#0c1b14" stroke="#9fb86a" stroke-width="2"/>
        <circle cx="48" cy="48" r="35" fill="none" stroke="#8fae5e" stroke-width="1" stroke-dasharray="2 5" opacity=".55"/>
        <path d="M48 27C36 34 33 49 40 62C47 59 52 52 49 43C46 38 47 33 48 27Z" fill="#f3e9d2"/>
        <path d="M49 47C55 36 67 34 74 37C70 48 60 54 49 47Z" fill="#c8f36a"/>
        <path d="M48 63C48 54 48 48 49 42" stroke="#1b3525" stroke-width="2" fill="none"/>
        <circle cx="72" cy="24" r="4" fill="#c8f36a"/>
      </svg>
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
