#!/usr/bin/env python3
"""Badseed 仓库内前端冒烟回归。

默认只跑公开页面；提供 BS_E2E_EMAIL / BS_E2E_PASSWORD 后追加登录后的页面、快捷键、
移动端布局与焦点圈闭检查。脚本不写入业务数据，可重复运行。

依赖：Python 3 + playwright（本机 Chromium 可用时自动使用，也可用 CHROMIUM_PATH 指定）。
"""
import json
import os
import sys
import time
from pathlib import Path
from playwright.sync_api import sync_playwright, Error as PWError

BASE = os.getenv("BS_BASE_URL", "http://127.0.0.1:4400").rstrip("/")
EMAIL = os.getenv("BS_E2E_EMAIL", "")
PASSWORD = os.getenv("BS_E2E_PASSWORD", "")
SHOT_DIR = os.getenv("BS_E2E_SCREENSHOT_DIR", "")
CHROMIUM = os.getenv("CHROMIUM_PATH", "/usr/local/bin/chromium")

FAILS = []
PASSES = []


def check(name: str, ok: bool, detail: str = ""):
    if ok:
        PASSES.append(name)
        print(f"  PASS  {name}")
    else:
        FAILS.append(f"{name}: {detail}")
        print(f"  FAIL  {name} -- {detail}")


def shot(page, name: str):
    if not SHOT_DIR:
        return
    Path(SHOT_DIR).mkdir(parents=True, exist_ok=True)
    page.screenshot(path=str(Path(SHOT_DIR) / name), full_page=False)


def attach_errors(page):
    errors = []
    page.on("pageerror", lambda e: errors.append("pageerror: " + str(e)))
    page.on("console", lambda m: errors.append("console: " + m.text) if m.type == "error" else None)
    return errors


def wait_ready(page):
    try:
        page.wait_for_load_state("networkidle", timeout=12000)
    except PWError:
        page.wait_for_timeout(1200)


def title_has(page, keyword: str):
    return keyword in page.title()


def assert_no_errors(name: str, errors):
    # 401/403 等浏览器网络日志不算脚本错误；其余前端运行时错误必须为 0。
    real = [e for e in errors if "Failed to load resource" not in e and "net::ERR" not in e]
    check(f"{name} 无控制台错误", len(real) == 0, "; ".join(real[:3]))


def goto(page, path: str, keyword: str, errors, wait_ms: int = 500):
    page.goto(BASE + path, wait_until="domcontentloaded", timeout=30000)
    wait_ready(page)
    page.wait_for_timeout(wait_ms)
    check(f"{path} 标题包含「{keyword}」", title_has(page, keyword), f"实际标题：{page.title()}")


def session_state(page):
    try:
        return page.evaluate("fetch('/api/session', {credentials:'same-origin'}).then(r => r.json()).catch(() => ({}))")
    except PWError:
        return {}


def login_if_needed(page):
    # 匿名首页默认是访客对话，不是登录页；显式带 ?login=1 打开登录表单。
    page.goto(BASE + "/?login=1", wait_until="domcontentloaded", timeout=30000)
    wait_ready(page)
    if page.locator("#login-email").count() == 0:
        return not bool(session_state(page).get("is_guest"))
    page.fill("#login-email", EMAIL)
    page.fill("#login-password", PASSWORD)
    page.get_by_role("button", name="登录", exact=True).click()
    ok = False
    for _ in range(30):
        page.wait_for_timeout(500)
        st = session_state(page)
        if st.get("user") and not st.get("is_guest") and page.locator("#login-email").count() == 0:
            ok = True
            break
    check("真实登录表单登录成功", ok, "未取得普通账号登录态")
    return ok


def login_small_screen(page):
    """移动端/横屏登录：等待表单真正出现再提交，避免本地快响应时误跳过。"""
    page.goto(BASE + "/?login=1", wait_until="domcontentloaded", timeout=30000)
    wait_ready(page)
    try:
        page.wait_for_selector("#login-email", timeout=4000)
    except Exception:
        pass
    if page.locator("#login-email").count() > 0:
        page.fill("#login-email", EMAIL)
        page.fill("#login-password", PASSWORD)
        page.get_by_role("button", name="登录", exact=True).click()
    try:
        page.wait_for_selector(".chat-top-back, .rail", timeout=12000)
    except Exception:
        pass
    page.wait_for_timeout(500)


def open_mobile_nav(page) -> bool:
    """移动端首屏为对话首页：点左上角菜单按钮展开全屏导航与最近对话。"""
    for sel in (".chat-top-back", ".mobile-page-bar button", ".mobile-nav-btn"):
        loc = page.locator(sel)
        if loc.count() and loc.first.is_visible():
            loc.first.tap()
            page.wait_for_timeout(450)
            return page.locator(".shell.mobile-nav-open").count() == 1
    return False


def main():
    with sync_playwright() as p:
        launch_args = ["--no-sandbox"]
        launch = {"headless": True, "args": launch_args}
        if Path(CHROMIUM).exists():
            launch["executable_path"] = CHROMIUM
        browser = p.chromium.launch(**launch)

        # ---------- 1. 未登录公开面 ----------
        print("\n[1] 公开页面")
        ctx = browser.new_context(viewport={"width": 1440, "height": 960}, locale="zh-CN")
        page = ctx.new_page()
        errs = attach_errors(page)
        goto(page, "/", "Badseed", errs)
        check("首页可打开", page.locator("#root").count() == 1 and len(page.locator("#root").inner_text()) > 10)
        for path, kw in [("/try", "免登录体验"), ("/privacy", "隐私政策"), ("/terms", "用户协议")]:
            goto(page, path, kw, errs)
        goto(page, "/tools?tab=compare", "多模型对比", errs, wait_ms=700)
        active_tab = page.locator('.hub-tab[aria-selected="true"]').inner_text().strip() if page.locator('.hub-tab[aria-selected="true"]').count() else ""
        check("工具对比深链默认选中多模型对比", active_tab == "多模型对比", f"实际选中：{active_tab!r}")
        goto(page, "/tools?tab=remote", "远程工作区", errs, wait_ms=600)
        guest_remote = page.locator("main").inner_text()
        check("未登录远程工作区展示登录引导", "登录后使用远程工作区" in guest_remote, guest_remote[:100])
        assert_no_errors("公开页面", errs)
        shot(page, "e2e-public.png")
        ctx.close()

        # ---------- 2. 登录后的桌面主链路 ----------
        if EMAIL and PASSWORD:
            print("\n[2] 登录后桌面主链路")
            ctx = browser.new_context(viewport={"width": 1440, "height": 960}, locale="zh-CN")
            page = ctx.new_page()
            errs = attach_errors(page)
            logged_in = login_if_needed(page)
            if logged_in:
                check("登录后标题为 Badseed", title_has(page, "Badseed"), page.title())
                check("输入框有可读标签", page.locator('.composer textarea[aria-label="输入消息"]').count() == 1)

                # 对话草稿：写一半刷新，自动恢复；清空后不残留
                draft_text = "E2E 草稿恢复测试：断网也不丢"
                ta = page.locator('.composer textarea[aria-label="输入消息"]').first
                ta.fill(draft_text)
                page.wait_for_timeout(500)
                page.reload()
                wait_ready(page)
                page.wait_for_timeout(800)
                ta = page.locator('.composer textarea[aria-label="输入消息"]').first
                restored = ta.input_value() if ta.count() else ""
                check("刷新后自动恢复对话草稿", restored == draft_text, f"实际：{restored!r}")
                if ta.count():
                    ta.fill("")
                    page.wait_for_timeout(450)
                cleared = page.evaluate("localStorage.getItem('bs_chat_draft')")
                check("清空输入后对话草稿已移除", not cleared, f"残留：{cleared!r}")

                # `/` 聚焦输入框
                page.locator("body").click(position={"x": 5, "y": 5})
                page.keyboard.press("/")
                page.wait_for_timeout(200)
                focused = page.evaluate("document.activeElement && document.activeElement.classList.contains('composer') ? true : document.activeElement?.tagName === 'TEXTAREA' && document.activeElement.getAttribute('aria-label') === '输入消息'")
                check("快捷键 / 聚焦对话输入框", bool(focused))

                # 模型菜单键盘可用：打开后焦点进菜单，方向键移动，Esc 关闭并回到触发按钮
                if page.locator(".model-chip").count():
                    page.locator(".model-chip").click()
                    page.wait_for_timeout(300)
                    in_menu = page.evaluate("!!document.activeElement && document.activeElement.classList.contains('menu-item')")
                    check("模型菜单打开后焦点进入菜单", bool(in_menu))
                    before = page.evaluate("document.activeElement && document.activeElement.innerText")
                    page.keyboard.press("ArrowDown")
                    page.wait_for_timeout(120)
                    after = page.evaluate("document.activeElement && document.activeElement.innerText")
                    check("模型菜单支持方向键移动", before != after)
                    page.keyboard.press("Escape")
                    page.wait_for_timeout(300)
                    closed = page.locator(".composer .menu").count() == 0
                    back = page.evaluate("!!document.activeElement && document.activeElement.classList.contains('model-chip')")
                    check("Esc 关闭模型菜单并把焦点还给触发按钮", closed and back, f"closed={closed} back={back}")

                # Ctrl+K 打开全局命令面板，可搜索操作，Esc 关闭
                page.keyboard.press("Control+k")
                page.wait_for_timeout(500)
                check("Ctrl+K 打开全局命令面板", page.locator(".cmd-dialog").count() == 1 and page.locator(".cmd-dialog").is_visible())
                if page.locator(".cmd-dialog").count():
                    page.locator(".cmd-input-row input").fill("改试卷")
                    page.wait_for_timeout(450)
                    first_cmd = page.locator(".cmd-item").first.inner_text() if page.locator(".cmd-item").count() else ""
                    check("命令面板可搜索操作", "改试卷" in first_cmd, f"首项：{first_cmd!r}")
                page.keyboard.press("Escape")
                page.wait_for_timeout(300)
                check("Esc 关闭命令面板", page.locator(".cmd-dialog").count() == 0)
                page.keyboard.press("Control+k")
                page.wait_for_timeout(350)
                page.locator(".cmd-input-row input").fill("改试卷")
                page.wait_for_timeout(400)
                page.keyboard.press("Enter")
                page.wait_for_timeout(900)
                check("命令面板回车直接执行操作", "/tools/specialties/exam-grader" in page.url and page.locator(".cmd-dialog").count() == 0, f"当前 {page.url}")

                # 侧栏导航：资料库 -> 笔记 -> 工具
                page.get_by_role("button", name="资料库 · 资料、产物、笔记与关于我").click()
                page.wait_for_timeout(900)
                check("资料库导航与标题同步", "/library" in page.url and title_has(page, "资料库"), f"{page.url} / {page.title()}")
                try:
                    page.wait_for_function("() => !document.querySelector('.ui-skeleton-wrap')", timeout=8000)
                except Exception:
                    pass
                check("资料库骨架屏不残留", page.locator(".ui-skeleton-wrap").count() == 0)
                if page.locator(".file-search").count():
                    page.locator(".file-search").fill("五年级")
                    page.wait_for_timeout(350)
                    check("资料库搜索写入 URL", "sq=" in page.url, page.url)
                    page.reload()
                    wait_ready(page)
                    page.wait_for_timeout(800)
                    kept = page.locator(".file-search").input_value() if page.locator(".file-search").count() else ""
                    check("资料库搜索刷新后保持", kept == "五年级" and "sq=" in page.url, f"值={kept!r} 地址={page.url}")
                    if page.locator(".file-search-clear").count():
                        page.locator(".file-search-clear").click()
                        page.wait_for_timeout(300)
                    check("清空资料搜索后移除 URL 参数", "sq=" not in page.url, page.url)
                page.get_by_role("tab", name="产物").click()
                try:
                    page.wait_for_selector(".artifact-actions", timeout=6000)
                except Exception:
                    pass
                page.wait_for_timeout(250)
                artifact_actions = page.locator(".artifact-actions").first.inner_text() if page.locator(".artifact-actions").count() else ""
                check("产物卡提供统一动作", all(k in artifact_actions for k in ["继续对话", "存笔记", "进工作区", "下载"]), f"动作：{artifact_actions[:80]!r}")
                page.get_by_role("tab", name="笔记").click()
                page.wait_for_timeout(700)
                check("资料库分区切换并同步 URL", "tab=notes" in page.url and title_has(page, "笔记"), f"{page.url} / {page.title()}")
                if page.locator(".notes-search").count():
                    page.locator(".notes-search").fill("东北")
                    page.wait_for_timeout(350)
                    check("笔记搜索写入 URL", "sq=" in page.url, page.url)
                    page.reload()
                    wait_ready(page)
                    page.wait_for_timeout(800)
                    kept = page.locator(".notes-search").input_value() if page.locator(".notes-search").count() else ""
                    check("笔记搜索刷新后保持", kept == "东北" and "sq=" in page.url, f"值={kept!r} 地址={page.url}")
                    page.locator(".notes-search").fill("")
                    page.wait_for_timeout(300)
                page.get_by_role("button", name="工具 · 助手、专项工具、远程工作区与多模型对比").click()
                page.wait_for_timeout(800)
                check("工具导航与标题同步", "/tools" in page.url and title_has(page, "工具"), f"{page.url} / {page.title()}")
                page.get_by_role("button", name="对话 · 普通问答与工作区执行").click()
                page.wait_for_timeout(700)
                check("回到对话并同步标题", title_has(page, "Badseed") and page.locator(".composer textarea").count() > 0)
                shot(page, "e2e-desktop-chat.png")

                for path, kw in [("/settings", "设置"), ("/automation", "自动化"), ("/agent", "工作区"), ("/tasks", "任务中心"), ("/tools/specialties/exam-grader", "改试卷")]:
                    goto(page, path, kw, errs, wait_ms=900)
                    check(f"{path} 无错误占位", page.locator(".ui-error").count() == 0)

                # 跨会话任务中心：概览、状态筛选同步 URL、列表或空态可用
                goto(page, "/tasks", "任务中心", errs, wait_ms=300)
                try:
                    page.wait_for_selector(".task-overview", timeout=7000)
                except Exception:
                    pass
                page.wait_for_timeout(300)
                check("任务中心显示概览与五个筛选", page.locator(".task-overview").count() == 1 and page.locator(".task-filter").count() == 5)
                check("任务中心显示任务列表或空态", page.locator(".task-card").count() > 0 or page.locator(".ui-empty").count() == 1)
                page.locator(".task-filter", has_text="待确认").click()
                page.wait_for_timeout(450)
                check("任务中心筛选同步到地址栏", "f=waiting" in page.url, page.url)
                page.locator(".task-filter", has_text="全部").click()
                page.wait_for_timeout(450)
                check("任务中心筛选可回到全部", "f=" not in page.url, page.url)

                # 设置页能力自检
                goto(page, "/settings?tab=models", "设置", errs, wait_ms=900)
                self_check = page.locator(".cap-self-check")
                check("设置页显示能力自检", self_check.count() == 1 and "服务：" in self_check.inner_text() and "模型：" in self_check.inner_text())
                if self_check.count():
                    page.get_by_role("button", name="重新自检").click()
                    try:
                        page.wait_for_function("() => { const el = document.querySelector('.cap-self-check'); return el && el.innerText.includes('自检完成'); }", timeout=8000)
                    except Exception:
                        pass
                    page.wait_for_timeout(200)
                    check("能力自检可重新检查", "自检完成" in self_check.inner_text(), self_check.inner_text()[:120])

                # 后台推送（标准 Web Push）入口与接口状态
                goto(page, "/settings?tab=prefs", "设置", errs, wait_ms=800)
                push_card = page.locator(".card", has_text="后台推送（PWA / 手机）")
                push_status = page.evaluate("fetch('/api/push/status', {credentials:'same-origin'}).then(r => r.json()).catch(() => ({}))")
                check("设置页显示后台推送入口", push_card.count() == 1 and push_card.locator("button").count() >= 1)
                check("Web Push 状态接口返回订阅公钥与设备上限", bool(push_status.get("public_key")) and isinstance(push_status.get("max"), int), str(push_status)[:120])
                check("Web Push 状态返回 VAPID 联系地址配置结果", isinstance(push_status.get("subject_configured"), bool), str(push_status)[:120])

                # 设置页模型来源：三档自动路由与平台通道文案一致性（有路由数据时检查）
                goto(page, "/settings", "设置", errs, wait_ms=800)
                source_card = page.locator("#account-model-source")
                if source_card.count() and source_card.locator(".auto-route-grid").count():
                    route_items = source_card.locator(".auto-route-item")
                    route_text = source_card.locator(".auto-route-grid").inner_text()
                    check("设置页展示快速/深度/看图三档路由", route_items.count() == 3 and all(k in route_text for k in ("快速对话", "深度思考", "看图理解")), route_text[:120])
                if source_card.count() and "平台通道" in source_card.inner_text():
                    check("平台模型可用时不再误报没有模型来源", "还没有配置任何模型来源" not in source_card.inner_text(), source_card.inner_text()[:140])

                # 多模型对比：深链直达与保存/分享/历史入口
                goto(page, "/tools?tab=compare", "多模型对比", errs, wait_ms=800)
                compare_tab = page.locator('.hub-tab[aria-selected="true"]').inner_text().strip() if page.locator('.hub-tab[aria-selected="true"]').count() else ""
                check("登录后工具对比深链选中多模型对比", compare_tab == "多模型对比", f"实际选中：{compare_tab!r}")
                compare_head = page.locator(".compare-head").inner_text() if page.locator(".compare-head").count() else ""
                check("多模型对比提供保存/分享/历史入口", all(k in compare_head for k in ("保存", "分享", "历史")), compare_head[:120])

                # 远程工作区：深链、连接管理与项目绑定入口
                goto(page, "/tools?tab=remote", "远程工作区", errs, wait_ms=800)
                remote_tab = page.locator('.hub-tab[aria-selected="true"]').inner_text().strip() if page.locator('.hub-tab[aria-selected="true"]').count() else ""
                check("登录后工具远程深链选中远程工作区", remote_tab == "远程工作区", f"实际选中：{remote_tab!r}")
                remote_main = page.locator("main").inner_text() if page.locator("main").count() else ""
                remote_entry_ok = all(k in remote_main for k in ("远程连接", "新建连接", "项目绑定")) and ("选择项目" in remote_main or "还没有项目" in remote_main)
                check("远程工作区展示连接与项目绑定入口", remote_entry_ok, remote_main[:160])

                # 未注册 API 与旧专项地址：返回明确 404 / 迁移页，不再静默落回对话
                legacy_api = page.evaluate("fetch('/api/specialties/exam-grader/extract-key', {method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body:'{}'}).then(async r => ({status:r.status, text:await r.text()})).catch(e => ({status:0, text:String(e)}))")
                check("旧同步提取接口返回 JSON 404", legacy_api.get("status") == 404 and "接口不存在" in legacy_api.get("text", ""), str(legacy_api)[:120])
                goto(page, "/specialties/exam-grader", "页面不存在", errs, wait_ms=500)
                check("旧专项书签显示迁移提示页", "页面不存在或已迁移" in page.locator("main").inner_text() and page.get_by_role("button", name="打开工具").count() == 1)

                # 反馈自动附带最近错误摘要
                page.evaluate("window.dispatchEvent(new ErrorEvent('error', { message: 'E2E 反馈上下文测试错误' }))")
                page.wait_for_timeout(250)
                page.evaluate("window.dispatchEvent(new Event('bs:open-feedback'))")
                page.wait_for_timeout(500)
                fb = page.locator(".fb-context")
                check("反馈面板自动附带最近错误摘要", fb.count() == 1 and "E2E 反馈上下文测试错误" in fb.inner_text(), fb.inner_text()[:120] if fb.count() else "未出现")
                if page.locator("button[aria-label='关闭问题反馈']").count():
                    page.locator("button[aria-label='关闭问题反馈']").click()
                    page.wait_for_timeout(300)

                # 改试卷自定义弹窗焦点圈闭与 Esc 关闭
                goto(page, "/tools/specialties/exam-grader", "改试卷", errs, wait_ms=900)
                page.locator(".main button", has_text="新建批改").first.click()
                page.wait_for_timeout(450)
                in_modal = page.evaluate("!!document.activeElement && !!document.activeElement.closest('.exam-modal')")
                check("新建批改弹窗打开后焦点进入弹窗", bool(in_modal))
                for _ in range(14):
                    page.keyboard.press("Tab")
                still_modal = page.evaluate("!!document.activeElement && !!document.activeElement.closest('.exam-modal')")
                check("Tab 不会把焦点漏出批改弹窗", bool(still_modal))
                page.keyboard.press("Escape")
                page.wait_for_timeout(350)
                check("Esc 关闭新建批改弹窗", page.locator(".exam-modal").count() == 0)
                if page.locator(".exam-trends-summary").count():
                    page.locator(".exam-trends-summary").click()
                    page.wait_for_timeout(450)
                    check("改试卷成绩趋势卡可展开并显示柱状数据", page.locator(".exam-trends-body").count() == 1 and page.locator(".exam-trend-col").count() >= 1, page.locator(".exam-trends-body").inner_text()[:100] if page.locator(".exam-trends-body").count() else "未展开")

                # 资料引用原文高亮：拦截正文返回含命中片段的文本
                fdata = page.evaluate("""async () => {
                  const r = await fetch('/api/files', {credentials:'same-origin'});
                  const d = await r.json();
                  const f = (d.files || [])[0];
                  return f ? {id: f.id, name: f.name} : null;
                }""")
                if fdata:
                    fid = fdata["id"]
                    snip = "引用核验命中片段E2E"
                    fake_text = "开头一些无关正文。中间内容……" + snip + "……后面还有更多正文用于验证定位。"
                    def _handle_text(route):
                        if route.request.method == "GET":
                            route.fulfill(status=200, content_type="application/json", body=json.dumps({"id": fid, "name": fdata["name"], "text": fake_text, "chars": len(fake_text)}))
                        else:
                            route.continue_()
                    page.route("**/api/files/" + fid + "/text", _handle_text)
                    try:
                        page.goto(BASE + "/library?tab=files&focus=" + fid + "&offset=15&snippet=" + snip, wait_until="domcontentloaded")
                        wait_ready(page)
                        page.wait_for_timeout(1000)
                        mark_ok = page.locator(".kb-highlight mark").count() > 0 and snip in page.locator(".kb-highlight mark").first.inner_text()
                        check("资料引用原文精确高亮", mark_ok, "未找到标记片段")
                    finally:
                        page.unroute("**/api/files/" + fid + "/text", _handle_text)
                else:
                    check("资料引用原文高亮测试可取得文件", False, "当前账号没有资料文件")

                # 工作区任务描述草稿：写一半刷新自动恢复；检查点覆盖已有任务
                goto(page, "/agent", "工作区", errs, wait_ms=900)
                check("工作区任务显示四阶段检查点", page.locator(".agent-checkpoints").count() > 0 and page.locator(".agent-checkpoints .agent-cp").count() >= 4)
                ad = page.locator('textarea[aria-label="描述工作区任务"]').first
                if ad.count():
                    agent_draft = "E2E 工作区草稿：刷新后还能接着写"
                    ad.fill(agent_draft)
                    page.wait_for_timeout(500)
                    page.reload()
                    wait_ready(page)
                    page.wait_for_timeout(900)
                    ad = page.locator('textarea[aria-label="描述工作区任务"]').first
                    restored = ad.input_value() if ad.count() else ""
                    check("刷新后自动恢复工作区草稿", restored == agent_draft, f"实际：{restored!r}")
                    if ad.count():
                        ad.fill("")
                        page.wait_for_timeout(450)
                    cleared = page.evaluate("localStorage.getItem('bs_agent_draft')")
                    check("清空后工作区草稿已移除", not cleared, f"残留：{cleared!r}")
                else:
                    check("工作区输入框可定位", False, "未找到描述工作区任务输入框")

                # 专项市场：自定义 Agent Plugins 包创建 / 打开 / 删除
                goto(page, "/tools?tab=specialties", "专项市场", errs, wait_ms=900)
                page.wait_for_selector(".market-actions", timeout=8000)
                check("专项页展示 Agent Plugins 市场入口", page.locator(".market-actions button", has_text="创建专项").count() > 0 and "Agent Plugins 1.0" in page.locator(".spec-head").inner_text())
                page.locator(".market-actions button", has_text="创建专项").click()
                page.wait_for_selector(".market-editor", timeout=4000)
                page.locator('.market-editor input[placeholder="例如：周报整理"]').fill("E2E 周报助手")
                page.locator('.market-editor input[placeholder="weekly-report"]').fill("e2e-weekly")
                page.locator('.market-editor input').nth(2).fill("E2E 自定义专项说明")
                page.locator(".market-editor textarea.market-prompt").fill("E2E 技能说明：收到输入后只回复完成。")
                page.locator(".market-editor button", has_text="保存专项").click()
                try:
                    page.wait_for_selector(".market-card:has-text('E2E 周报助手')", timeout=8000)
                    plugin_ok = True
                except Exception:
                    plugin_ok = False
                check("可创建自定义专项并出现在我的专项", plugin_ok and page.locator(".market-card", has_text="E2E 周报助手").count() > 0)
                pkg_info = page.evaluate("""async () => {
                  const d = await (await fetch('/api/specialty-market/plugins/e2e-weekly', {credentials:'same-origin'})).json();
                  return d.plugin || null;
                }""")
                check("自定义专项保存为 Agent Plugins 1.0 标准包", bool(pkg_info) and "agent-plugins.org/schemas/1.0.0" in (pkg_info or {}).get("schema", "") and (pkg_info or {}).get("skill") == "e2e-weekly", str((pkg_info or {}).get("schema")))
                page.locator(".market-card", has_text="E2E 周报助手").locator("button", has_text="打开").click()
                try:
                    page.wait_for_selector('textarea[aria-label="任务输入"]', timeout=7000)
                    runner_ok = "/tools/specialties/plugin/e2e-weekly" in page.url and "E2E 周报助手" in page.locator(".sr-head").inner_text()
                except Exception:
                    runner_ok = False
                check("自定义专项可打开独立运行页", runner_ok, page.url)
                goto(page, "/tools?tab=specialties", "专项市场", errs, wait_ms=700)
                card = page.locator(".market-card", has_text="E2E 周报助手")
                if card.count():
                    card.locator("button", has_text="删除").click()
                    page.wait_for_selector(".dlg-content", timeout=3000)
                    page.locator(".dlg-content button.danger").click()
                    try:
                        page.locator(".market-card", has_text="E2E 周报助手").wait_for(state="detached", timeout=5000)
                    except Exception:
                        pass
                check("可删除自定义专项", page.locator(".market-card", has_text="E2E 周报助手").count() == 0)

                # 轻量工作流：创建两步流程（第二步前人工确认）→ 运行 → 确认 → 完成 → 删除
                goto(page, "/automation", "自动化", errs, wait_ms=700)
                page.locator(".auto-tabs button", has_text="工作流").click()
                page.wait_for_selector(".wf-hero", timeout=6000)
                check("自动化包含工作流编排分区", "工作流编排" in page.locator(".wf-hero").inner_text())
                page.locator(".wf-hero-actions button", has_text="新建工作流").click()
                page.wait_for_selector(".wf-editor", timeout=4000)
                page.locator('.wf-editor input[placeholder="例如：周报生产线"]').fill("E2E 两步流程")
                page.locator('.wf-editor input[aria-label="第 1 步名称"]').fill("先回复")
                page.locator('.wf-editor textarea[aria-label="第 1 步任务说明"]').fill("只回复：第一步完成")
                page.locator(".wf-steps-edit button", has_text="加一步").click()
                page.locator('.wf-editor input[aria-label="第 2 步名称"]').fill("再回复")
                page.locator('.wf-editor textarea[aria-label="第 2 步任务说明"]').fill("只回复：第二步完成")
                page.locator(".wf-step-edit").nth(1).locator('input[type="checkbox"]').first.check()
                page.locator(".wf-editor button", has_text="保存工作流").click()
                try:
                    page.wait_for_selector(".wf-card:has-text('E2E 两步流程')", timeout=8000)
                    wf_ok = True
                except Exception:
                    wf_ok = False
                check("可创建工作流并展示步骤链", wf_ok and page.locator(".wf-card", has_text="E2E 两步流程").count() > 0)
                wcard = page.locator(".wf-card", has_text="E2E 两步流程")
                if wcard.count():
                    wcard.locator("button", has_text="运行").click()
                    page.wait_for_selector(".wf-run-box textarea", timeout=3000)
                    page.locator(".wf-run-box textarea").fill("E2E 工作流输入")
                    page.locator(".wf-run-box button", has_text="开始运行").click()
                    try:
                        page.wait_for_selector(".wf-approval", timeout=60000)
                        wait_ok = True
                    except Exception:
                        wait_ok = False
                    check("工作流在人工确认步骤前暂停", wait_ok and page.locator(".wf-approval").count() > 0)
                    if wait_ok:
                        page.locator(".wf-approval button", has_text="确认并继续").click()
                        try:
                            page.wait_for_selector(".wf-detail .agent-status.done", timeout=90000)
                            done_ok = True
                        except Exception:
                            done_ok = False
                        check("工作流确认后顺序执行完成", done_ok and page.locator(".wf-step-result.status-done").count() == 2, f"status={page.locator('.wf-detail .agent-status').inner_text() if page.locator('.wf-detail .agent-status').count() else ''}")
                    wcard = page.locator(".wf-card", has_text="E2E 两步流程")
                    if wcard.count():
                        wcard.locator("button", has_text="删除").click()
                        page.wait_for_selector(".dlg-content", timeout=3000)
                        page.locator(".dlg-content button.danger").click()
                        try:
                            page.locator(".wf-card", has_text="E2E 两步流程").wait_for(state="detached", timeout=5000)
                        except Exception:
                            pass
                    check("可删除工作流", page.locator(".wf-card", has_text="E2E 两步流程").count() == 0)

                # 通知中心：全部/未读筛选与全部标为已读入口（筛选只读，不改已读状态）
                goto(page, "/automation?tab=notifs", "自动化", errs, wait_ms=700)
                try:
                    page.wait_for_selector(".notif-head", timeout=5000)
                except Exception:
                    pass
                notif_head = page.locator(".notif-head").inner_text() if page.locator(".notif-head").count() else ""
                check("通知中心提供全部/未读筛选与全部已读", all(k in notif_head for k in ("全部", "未读", "全部标为已读")), notif_head[:100])
                if page.locator(".notif-actions button.chip", has_text="未读").count():
                    all_rows = page.locator(".notif-row").count()
                    page.locator(".notif-actions button.chip", has_text="未读").click()
                    page.wait_for_timeout(350)
                    unread_rows = page.locator(".notif-row").count()
                    check("通知中心未读筛选不增加行数", unread_rows <= all_rows, f"all={all_rows} unread={unread_rows}")
                    page.locator(".notif-actions button.chip", has_text="全部").click()
                    page.wait_for_timeout(250)

                # 长对话窗口化：用 75 条消息模拟长会话，首屏只渲染最近 60 条，可手动加载更早
                sid = page.evaluate("""async () => {
                  const r = await fetch('/api/sessions', {credentials:'same-origin'});
                  const d = await r.json();
                  const list = (d.sessions || d || []).filter(x => (x.kind || 'chat') !== 'agent');
                  return list.length ? list[0].id : '';
                }""")
                if sid:
                    fake_msgs = [
                        {"id": i + 1, "session_id": sid, "role": "user" if i % 2 == 0 else "assistant",
                         "content": f"长对话窗口化测试消息 {i + 1}", "model": "test", "created_at": 1790000000 + i}
                        for i in range(75)
                    ]
                    def _handle_session(route):
                        if route.request.method == "GET" and route.request.url.split("?")[0].endswith("/api/sessions/" + sid):
                            route.fulfill(status=200, content_type="application/json",
                                          body=json.dumps({"session": {"id": sid, "title": "长对话测试", "model_id": "test", "created_at": 1790000000, "updated_at": 1790000100}, "messages": fake_msgs}))
                        else:
                            route.continue_()
                    page.route("**/api/sessions/" + sid, _handle_session)
                    try:
                        page.goto(BASE + "/?s=" + sid, wait_until="domcontentloaded")
                        wait_ready(page)
                        page.wait_for_timeout(1000)
                        shown = page.locator(".chat-col .msg").count()
                        more = page.locator(".chat-window-more").count()
                        check("长对话首屏只渲染最近 60 条", shown == 60 and more == 1, f"实际渲染 {shown} 条，加载入口 {more}")
                        if more:
                            page.locator(".chat-window-more button").click()
                            page.wait_for_timeout(400)
                            after = page.locator(".chat-col .msg").count()
                            check("点击后加载全部更早消息", after == 75 and page.locator(".chat-window-more").count() == 0, f"加载后 {after} 条")
                        seed = page.locator(".context-bar")
                        collapsed = seed.count() == 1 and seed.evaluate("el => el.classList.contains('is-collapsed')") and seed.locator(".context-bar-actions").count() == 0
                        if seed.count() == 1:
                            seed.locator(".context-bar-toggle").click()
                            page.wait_for_timeout(150)
                        expanded = seed.locator(".context-bar-actions button").count() >= 4 and "存为笔记" in seed.inner_text()
                        if seed.count() == 1:
                            seed.locator(".context-bar-toggle").click()
                            page.wait_for_timeout(100)
                            re_collapsed = seed.evaluate("el => el.classList.contains('is-collapsed')") and seed.locator(".context-bar-actions").count() == 0
                        else:
                            re_collapsed = False
                        check("对话顶部上下文条默认折叠，展开后才显示统计与统一动作", collapsed and expanded and re_collapsed, f"折叠={collapsed} 展开={expanded} 可再收起={re_collapsed}")
                        why = page.locator(".model-why").first
                        check("助手回答提供模型与判断依据", why.count() == 1)
                        if why.count():
                            why.locator("summary").click()
                            page.wait_for_timeout(200)
                            why_text = why.inner_text()
                            check("模型与判断依据可展开查看", "本次模型" in why_text and "自动冷却" in why_text, why_text[:100])
                    finally:
                        page.unroute("**/api/sessions/" + sid, _handle_session)
                        page.goto(BASE + "/", wait_until="domcontentloaded")
                        wait_ready(page)
                        page.wait_for_timeout(600)
                else:
                    check("长对话窗口化测试可取得会话 ID", False, "当前账号没有历史会话")
                assert_no_errors("登录后桌面", errs)
            ctx.close()
            if not logged_in:
                print("  登录失败，跳过移动端登录态检查")
                browser.close()
                print(f"\n结果：通过 {len(PASSES)} 项，失败 {len(FAILS)} 项")
                for f in FAILS:
                    print(" -", f)
                sys.exit(1)

            # ---------- 3. 移动端 390px ----------
            print("\n[3] 移动端 390px")
            ctx = browser.new_context(viewport={"width": 390, "height": 844}, locale="zh-CN", is_mobile=True, has_touch=True)
            page = ctx.new_page()
            errs = attach_errors(page)
            login_small_screen(page)

            # 移动端菜单焦点圈闭（对话首页左上角菜单按钮展开全屏导航）
            page.wait_for_selector(".chat-top-back", timeout=10000)
            opened_nav = open_mobile_nav(page)
            check("移动端侧栏可打开", opened_nav and page.locator(".shell.mobile-nav-open").count() == 1)
            in_rail = page.evaluate("!!document.activeElement && !!document.activeElement.closest('.rail')")
            check("侧栏打开后焦点落在侧栏内", bool(in_rail))
            for _ in range(6):
                page.keyboard.press("Tab")
            still_in_rail = page.evaluate("!!document.activeElement && !!document.activeElement.closest('.rail')")
            check("Tab 不会把焦点漏出移动端侧栏", bool(still_in_rail))
            page.keyboard.press("Escape")
            page.wait_for_timeout(400)
            check("Esc 收起移动端侧栏且页面不后退", page.locator(".shell.mobile-nav-open").count() == 0 and page.url.startswith(BASE), page.url)

            # 移动端命令面板：从侧栏按钮进入，可搜索、Esc 关闭
            open_mobile_nav(page)
            page.locator('.rail-list-actions button[aria-label="搜索对话、资料与命令"]').click()
            page.wait_for_timeout(500)
            check("移动端可打开命令面板", page.locator(".cmd-dialog").count() == 1 and page.locator(".cmd-dialog").is_visible())
            if page.locator(".cmd-dialog").count():
                page.locator(".cmd-input-row input").fill("笔记")
                page.wait_for_timeout(450)
                cmd_overflow = page.evaluate("() => { const d=document.querySelector('.cmd-dialog'); return !!d && d.getBoundingClientRect().right > window.innerWidth + 1; }")
                check("移动端命令面板不超出屏幕", not cmd_overflow)
                check("移动端命令面板可搜索", page.locator(".cmd-item").count() > 0)
            page.keyboard.press("Escape")
            page.wait_for_timeout(350)
            check("Esc 关闭移动端命令面板", page.locator(".cmd-dialog").count() == 0)

            # 移动端连续旅程：侧栏切资料库 → 查看正文 → 笔记分区 → 工具远程页签 → 回到对话
            def mobile_nav(label: str):
                open_mobile_nav(page)
                page.get_by_role("button", name=label).tap()
                page.wait_for_timeout(750)

            mobile_nav("资料库 · 资料、产物、笔记与关于我")
            check("移动端连续链路：进入资料库", "/library" in page.url and title_has(page, "资料库"), f"{page.url} / {page.title()}")
            try:
                page.wait_for_selector(".file-row", timeout=8000)
            except Exception:
                pass
            check("移动端连续链路：种子资料可见", page.locator(".file-row").count() >= 1)
            txt_btn = page.locator(".file-row").first.get_by_role("button", name="正文")
            if txt_btn.count():
                txt_btn.tap()
                page.wait_for_timeout(500)
                ocr = page.locator(".ocr-text").first.inner_text() if page.locator(".ocr-text").count() else ""
                check("移动端连续链路：打开文件正文", "E2E 资料引用测试文档" in ocr, ocr[:80])
                page.locator(".ocr-panel").get_by_role("button", name="关闭").tap()
                page.wait_for_timeout(250)
            page.get_by_role("tablist", name="资料库分区").get_by_role("tab", name="笔记").tap()
            page.wait_for_timeout(700)
            check("移动端连续链路：切到笔记分区", "tab=notes" in page.url and page.locator(".notes-layout, .notes-empty").count() >= 1, page.url)
            mobile_nav("工具 · 助手、专项工具、远程工作区与多模型对比")
            page.get_by_role("tablist", name="工具分区").get_by_role("tab", name="远程工作区").tap()
            page.wait_for_timeout(600)
            try:
                page.wait_for_selector(".remote-intro", timeout=7000)
            except Exception:
                pass
            check("移动端连续链路：工具页切到远程工作区", "tab=remote" in page.url and page.locator(".remote-intro").count() == 1, page.url)
            mobile_nav("对话 · 普通问答与工作区执行")
            check("移动端连续链路：回到对话输入框可用", title_has(page, "Badseed") and page.locator('.composer textarea[aria-label="输入消息"]').count() == 1)

            for path, kw in [("/", "Badseed"), ("/library", "资料库"), ("/library?tab=notes", "笔记"), ("/agent", "工作区"), ("/automation", "自动化"), ("/automation?tab=workflows", "自动化"), ("/automation?tab=notifs", "自动化"), ("/tools", "工具"), ("/tools?tab=specialties", "工具"), ("/tools?tab=compare", "多模型对比"), ("/tools?tab=remote", "远程工作区"), ("/settings", "设置"), ("/settings?tab=models", "设置"), ("/settings?tab=prefs", "设置"), ("/tasks", "任务中心"), ("/tools/specialties/exam-grader", "改试卷")]:
                page.goto(BASE + path, wait_until="domcontentloaded", timeout=30000)
                wait_ready(page)
                if path == "/tasks":
                    try:
                        page.wait_for_selector(".task-overview", timeout=7000)
                    except Exception:
                        pass
                if path == "/automation?tab=workflows":
                    try:
                        page.wait_for_selector(".wf-top", timeout=7000)
                    except Exception:
                        pass
                if path == "/tools?tab=specialties":
                    try:
                        page.wait_for_selector(".market-actions", timeout=7000)
                    except Exception:
                        pass
                if path == "/tools?tab=compare":
                    try:
                        page.wait_for_selector(".compare-head", timeout=7000)
                    except Exception:
                        pass
                if path == "/tools?tab=remote":
                    try:
                        page.wait_for_selector(".remote-intro", timeout=7000)
                    except Exception:
                        pass
                if path == "/automation?tab=notifs":
                    try:
                        page.wait_for_selector(".notif-head", timeout=7000)
                    except Exception:
                        pass
                page.wait_for_timeout(700)
                ok_title = title_has(page, kw)
                overflow = page.evaluate("""() => {
                  const els = [document.documentElement, document.body, document.querySelector('.main'), document.querySelector('.page'), document.querySelector('.hub-body')].filter(Boolean);
                  return els.some(el => el.scrollWidth > el.clientWidth + 2);
                }""")
                check(f"移动端 {path} 标题「{kw}」", ok_title, page.title())
                check(f"移动端 {path} 无横向溢出", not overflow, "存在 scrollWidth > clientWidth")
                if path == "/tools?tab=remote":
                    tabs_fit = page.evaluate("""() => { const tabs=[...document.querySelectorAll('.hub-tabs .hub-tab')]; return tabs.length===4 && tabs.every(t => { const r=t.getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth + 1; }); }""")
                    check("移动端工具页四个分区完整显示", tabs_fit)
                tiny = page.evaluate("""() => {
                  const bad = [];
                  const sel = 'button,a[href],input,select,textarea,summary,[role="button"]';
                  for (const el of document.querySelectorAll(sel)) {
                    const r = el.getBoundingClientRect();
                    if (r.width < 1 || r.height < 1) continue;
                    const cs = getComputedStyle(el);
                    if (cs.display === 'none' || cs.visibility === 'hidden') continue;
                    if (el.closest('[aria-hidden="true"]')) continue;
                    if (r.right < 0 || r.left > innerWidth || r.bottom < 0 || r.top > innerHeight) continue;
                    let w = r.width, h = r.height;
                    if (el.matches('input[type=checkbox],input[type=radio]')) {
                      const lab = el.closest('label') || (el.id && document.querySelector('label[for="' + el.id + '"]'));
                      if (lab) { const lr = lab.getBoundingClientRect(); w = Math.max(w, lr.width); h = Math.max(h, lr.height); }
                    }
                    if (w < 43.5 || h < 43.5) bad.push({cls: String(el.className).slice(0,30), w: Math.round(w), h: Math.round(h)});
                  }
                  return bad;
                }""")
                check(f"移动端 {path} 触控目标≥44px", len(tiny) == 0, str(tiny[:3]))
                if path == "/tools/specialties/exam-grader":
                    shot(page, "e2e-mobile-exam.png")
            assert_no_errors("移动端", errs)
            ctx.close()

            # 横屏 844x390：六个主页面仍可打开且不横向溢出
            print("\n[4] 移动横屏 844×390")
            ctx2 = browser.new_context(viewport={"width": 844, "height": 390}, locale="zh-CN", is_mobile=True, has_touch=True)
            page2 = ctx2.new_page()
            errs2 = attach_errors(page2)
            login_small_screen(page2)
            for path, kw in [("/", "Badseed"), ("/library", "资料库"), ("/agent", "工作区"), ("/settings?tab=models", "设置"), ("/tools/specialties/exam-grader", "改试卷"), ("/tools?tab=remote", "远程工作区")]:
                page2.goto(BASE + path, wait_until="domcontentloaded", timeout=30000)
                wait_ready(page2)
                page2.wait_for_timeout(700)
                check(f"横屏 {path} 标题「{kw}」", title_has(page2, kw), page2.title())
                over2 = page2.evaluate("""() => {
                  const els = [document.documentElement, document.body, document.querySelector('.main'), document.querySelector('.page'), document.querySelector('.hub-body'), document.querySelector('.cap-self-check')].filter(Boolean);
                  return els.some(el => el.scrollWidth > el.clientWidth + 2);
                }""")
                check(f"横屏 {path} 无横向溢出", not over2, "存在 scrollWidth > clientWidth")
            if page2.locator(".cap-self-check").count() == 0:
                page2.goto(BASE + "/settings?tab=models", wait_until="domcontentloaded", timeout=30000)
                page2.wait_for_timeout(900)
            assert_no_errors("移动横屏", errs2)
            ctx2.close()
        else:
            print("\n[2/3] 未提供 BS_E2E_EMAIL / BS_E2E_PASSWORD，跳过登录后与移动端登录检查")

        browser.close()

    print(f"\n结果：通过 {len(PASSES)} 项，失败 {len(FAILS)} 项")
    if FAILS:
        print("失败项：")
        for f in FAILS:
            print(" -", f)
        sys.exit(1)


if __name__ == "__main__":
    main()