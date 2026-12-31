#!/usr/bin/env python3
"""M8-2 多模态真实浏览器验收：设置页图像/实时语音能力、/image 画图、Realtime 语音对话与回写。

依赖本地假上游（mock_upstream.py 的图片接口与 --realtime-port）和本地函数临时服务，
由 local_e2e.py 在种子完成后调用；不访问外网。
"""
from __future__ import annotations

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
FAILS: list[str] = []
PASSES: list[str] = []


def check(name: str, ok: bool, detail: str = "") -> None:
    if ok:
        PASSES.append(name)
        print(f"  PASS  {name}")
    else:
        FAILS.append(f"{name}: {detail}")
        print(f"  FAIL  {name} -- {detail}")


def shot(page, name: str) -> None:
    if not SHOT_DIR:
        return
    Path(SHOT_DIR).mkdir(parents=True, exist_ok=True)
    page.screenshot(path=str(Path(SHOT_DIR) / name), full_page=False)


def attach_errors(page) -> list[str]:
    errors: list[str] = []
    page.on("pageerror", lambda e: errors.append("pageerror: " + str(e)))
    page.on("console", lambda m: errors.append("console: " + m.text) if m.type == "error" else None)
    return errors


def wait_loaded(page) -> None:
    try:
        page.wait_for_load_state("networkidle", timeout=12000)
    except PWError:
        page.wait_for_timeout(1200)


def login(page) -> bool:
    page.goto(BASE + "/?login=1", wait_until="domcontentloaded", timeout=30000)
    wait_loaded(page)
    if page.locator("#login-email").count() == 0:
        st = page.evaluate("fetch('/api/session',{credentials:'same-origin'}).then(r=>r.json()).catch(()=>({}))")
        return bool(st.get("user")) and not bool(st.get("is_guest"))
    page.fill("#login-email", EMAIL)
    page.fill("#login-password", PASSWORD)
    page.get_by_role("button", name="登录", exact=True).click()
    for _ in range(30):
        page.wait_for_timeout(500)
        st = page.evaluate("fetch('/api/session',{credentials:'same-origin'}).then(r=>r.json()).catch(()=>({}))")
        if st.get("user") and not st.get("is_guest") and page.locator("#login-email").count() == 0:
            return True
    return False


def main() -> int:
    with sync_playwright() as p:
        args = [
            "--no-sandbox",
            "--use-fake-ui-for-media-stream",
            "--use-fake-device-for-media-stream",
            "--autoplay-policy=no-user-gesture-required",
        ]
        launch = {"headless": True, "args": args}
        if Path(CHROMIUM).exists():
            launch["executable_path"] = CHROMIUM
        browser = p.chromium.launch(**launch)
        ctx = browser.new_context(viewport={"width": 1440, "height": 960}, locale="zh-CN")
        ctx.grant_permissions(["microphone"], origin=BASE)
        ctx.add_init_script("try{localStorage.setItem('bs_onboard_done','1')}catch(e){}")
        page = ctx.new_page()
        errs = attach_errors(page)
        check("多模态 E2E 登录成功", login(page))

        # ---------- 1. 设置页能力面板 ----------
        page.goto(BASE + "/settings?tab=models", wait_until="domcontentloaded", timeout=30000)
        wait_loaded(page)
        page.wait_for_selector("#capabilities-card", timeout=12000)
        page.wait_for_timeout(600)
        card = page.locator("#capabilities-card")
        img_chip = card.locator("button.chip").filter(has_text="图像").first
        img_chip.click()
        page.wait_for_timeout(250)
        img_text = card.inner_text()
        check("设置页图像能力面板显示", "图片生成（AI 绘图）" in img_text, img_text[:160])
        check("设置页图像能力显示使用我的配置", "使用我的配置" in img_text, img_text[:160])
        voice_chip = card.locator("button.chip").filter(has_text="语音").first
        voice_chip.click()
        page.wait_for_timeout(250)
        voice_text = card.inner_text()
        check("设置页语音能力面板含 Realtime 配置", "实时语音对话（Realtime WebSocket）" in voice_text, voice_text[:220])
        check("设置页实时语音显示使用我的配置", "使用我的配置" in voice_text, voice_text[:220])
        shot(page, "e2e-multimodal-settings.png")

        # ---------- 2. /image 画图指令 ----------
        page.goto(BASE + "/", wait_until="domcontentloaded", timeout=30000)
        wait_loaded(page)
        page.wait_for_timeout(700)
        new_btn = page.get_by_role("button", name="开始新对话")
        if new_btn.count() > 0 and new_btn.first.is_visible():
            new_btn.first.click()
            page.wait_for_timeout(400)
        ta = page.locator('.composer textarea[aria-label="输入消息"]').first
        ta.fill("/image 一只在云端奔跑的赛博小猫")
        ta.press("Enter")
        img = page.locator("img.md-image").first
        got_img = False
        try:
            img.wait_for(state="visible", timeout=25000)
            # 前端 done 后会平滑追平剩余正文：先等最终句出现，避免正文还没追平就断言。
            for _ in range(60):
                body_text = page.locator(".messages, main").first.inner_text()
                if "可以直接下载或继续引用。" in body_text:
                    break
                page.wait_for_timeout(150)
            # 图片带 loading="lazy"：先滚入视口再等待真正解码完成。
            img.scroll_into_view_if_needed()
            for _ in range(50):
                if img.evaluate("el => el.complete && el.naturalWidth > 0"):
                    got_img = True
                    break
                page.wait_for_timeout(150)
        except Exception as e:  # noqa: BLE001
            pass
        body_text = page.locator(".messages, main").first.inner_text()
        check("画图指令返回并渲染 Markdown 图片", got_img, f"页面文本片段：{body_text[:200]!r}")
        check("画图助手消息说明已生成并入库", "已为你生成图片" in body_text and "图片已保存到「资料库 → 文件」" in body_text, body_text[:240])
        files_data = page.evaluate("fetch('/api/files').then(r=>r.json()).catch(()=>({}))")
        files = files_data.get("files") or []
        img_files = [f for f in files if str(f.get("name", "")).startswith("AI绘图-")]
        check("生成图片已保存到我的文件", len(img_files) >= 1, json.dumps(files_data, ensure_ascii=False)[:240])
        if got_img:
            src = img.get_attribute("src") or ""
            probe = page.evaluate("""async (src) => {
                try { const r = await fetch(src); const b = await r.arrayBuffer(); return {ok: r.ok, type: r.headers.get('content-type') || '', len: b.byteLength}; }
                catch (e) { return {ok: false, type: '', len: 0}; }
            }""", src)
            check("生成图片 inline 读取返回图片字节", bool(probe.get("ok")) and int(probe.get("len") or 0) > 50 and "image" in str(probe.get("type") or ""), str(probe))
        shot(page, "e2e-multimodal-image-chat.png")

        # ---------- 3. Realtime 实时语音对话 ----------
        new_btn = page.get_by_role("button", name="开始新对话")
        if new_btn.count() > 0 and new_btn.first.is_visible():
            new_btn.first.click()
            page.wait_for_timeout(400)
        voice_sid = page.evaluate("""async () => {
            const q = new URLSearchParams(location.search).get('s');
            if (q) return q;
            try {
                const l = await fetch('/api/sessions').then(r=>r.json());
                const s = (l.sessions||[]).find(x => (x.title||'') === '一只在云端奔跑的赛博小猫');
                return s ? s.id : '';
            } catch (e) { return ''; }
        }""")
        voice_btn = page.locator('button[aria-label="实时语音"]').first
        more = page.locator('button[aria-label="更多功能"]').first
        has_direct = voice_btn.count() > 0 and voice_btn.is_visible()
        has_more = more.count() > 0 and more.is_visible()
        if has_direct:
            check("输入框出现实时语音入口", True)
            voice_btn.click()
        elif has_more:
            more.click()
            page.wait_for_timeout(250)
            voice_entry = page.locator(".menu-item").filter(has_text="实时语音").first
            entry_ok = voice_entry.count() > 0 and voice_entry.is_visible()
            check("输入框更多菜单提供实时语音入口", entry_ok)
            if entry_ok:
                voice_entry.click()
        else:
            check("输入框出现实时语音入口", False, "没有直接按钮或更多菜单")
        vbar = page.locator(".voice-bar").first
        got_bar = False
        try:
            vbar.wait_for(state="visible", timeout=15000)
            got_bar = True
        except Exception:  # noqa: BLE001
            pass
        check("实时语音会话启动并显示语音栏", got_bar and "实时语音" in (vbar.inner_text() if got_bar else ""), (vbar.inner_text()[:160] if got_bar else page.locator("main").first.inner_text()[:200]))
        answered = False
        if got_bar:
            end = time.time() + 20
            while time.time() < end:
                txt = vbar.inner_text()
                if "E2E 实时语音回答" in txt and "E2E 实时语音提问" in txt:
                    answered = True
                    break
                page.wait_for_timeout(300)
            if not answered:
                print("  voice-bar 文本：", vbar.inner_text()[:300])
        check("实时语音收到用户转写与助手回答", answered)
        shot(page, "e2e-multimodal-realtime.png")
        if got_bar:
            page.locator(".voice-bar button", has_text="结束语音").first.click()
            saved = False
            end = time.time() + 10
            while time.time() < end:
                ok = page.evaluate("""async (sid) => {
                    try {
                        let id = sid || new URLSearchParams(location.search).get('s') || '';
                        if (!id) {
                            const l = await fetch('/api/sessions').then(r=>r.json());
                            const s = (l.sessions||[]).find(x => (x.title||'') === 'E2E 实时语音提问');
                            id = s ? s.id : '';
                        }
                        if (!id) return false;
                        const d = await fetch('/api/sessions/' + id).then(r=>r.json());
                        const txt = JSON.stringify(d);
                        return txt.includes('E2E 实时语音回答') && txt.includes('E2E 实时语音提问');
                    } catch (e) { return false; }
                }""", voice_sid)
                if ok:
                    saved = True
                    break
                page.wait_for_timeout(400)
            check("结束实时语音后文字记录回写会话", saved)

        real = [e for e in errs if "Failed to load resource" not in e and "net::ERR" not in e]
        check("多模态浏览器流程无控制台错误", len(real) == 0, "; ".join(real[:3]))
        browser.close()

    print(f"\n[multimodal-e2e] 通过 {len(PASSES)} 项，失败 {len(FAILS)} 项")
    if FAILS:
        for f in FAILS:
            print("  - " + f, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        sys.exit(130)