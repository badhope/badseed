#!/usr/bin/env python3
"""离线阅读与待发送队列 E2E：断网入队（按账号隔离 localStorage）→ 恢复联网自动发出并清空。

使用本地假模型上游 + 临时 Badseed，全程只写 127.0.0.1 临时数据，不访问线上。
"""
from __future__ import annotations

import http.cookiejar
import json
import os
import re
import secrets
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
SERVER = REPO / "server"
EMAIL = "offline-e2e@example.com"
PASSWORD = "BadseedOfflineE2E!2026"
CHROMIUM = os.getenv("CHROMIUM_PATH", "/usr/local/bin/chromium")

from local_e2e import free_port, wait_http  # noqa: E402


def api_post(opener, base, path, payload):
    req = urllib.request.Request(base + path, data=json.dumps(payload).encode(), method="POST",
                                 headers={"Content-Type": "application/json", "Origin": base})
    with opener.open(req, timeout=20) as r:
        return r.status, json.loads(r.read().decode() or "{}")


def main() -> int:
    tmp = Path(tempfile.mkdtemp(prefix="badseed-offline-e2e-"))
    bin_dir, data_dir = tmp / "bin", tmp / "data"
    bin_dir.mkdir(); data_dir.mkdir()
    port, mock_port = free_port(), free_port()
    base = f"http://127.0.0.1:{port}"
    env = os.environ.copy()
    env.update({
        "BS_DATA_DIR": str(data_dir), "BS_ADDR": f"127.0.0.1:{port}", "BS_PUBLIC_URL": base,
        "BS_DEV": "1", "BS_SECRET": secrets.token_hex(24), "BS_HEALTH_PROBE_INTERVAL_SEC": "0",
        "BS_ALERT_PROBE_URLS": base, "BS_BUILTIN_MODELS": "on",
        "BS_UPSTREAM_BASE": f"http://127.0.0.1:{mock_port}/v1", "BS_UPSTREAM_KEY": "e2e-mock-key",
        "BS_SANDBOX_STRICT": "0", "BS_ALLOW_LOCAL_RUNTIME": "1", "BS_DEV_ALLOW_PRIVATE_MODELS": "1",
    })
    procs = []
    logf = open(tmp / "server.log", "wb")
    try:
        subprocess.run(["go", "build", "-o", str(bin_dir / "badseed"), "./cmd/badseed"], cwd=SERVER,
                       check=True, capture_output=True, text=True, timeout=180)
        mock = subprocess.Popen([sys.executable, str(HERE / "mock_upstream.py"), "--port", str(mock_port)],
                                stdout=subprocess.DEVNULL, stderr=subprocess.STDOUT, start_new_session=True)
        procs.append(mock)
        wait_http(f"http://127.0.0.1:{mock_port}/health", 15, mock)
        srv = subprocess.Popen([str(bin_dir / "badseed")], cwd=SERVER, env=env,
                               stdout=logf, stderr=subprocess.STDOUT, start_new_session=True)
        procs.append(srv)
        wait_http(base + "/api/health", 45, srv)
        m = subprocess.run([str(bin_dir / "badseed"), "magic", EMAIL], cwd=SERVER, env=env,
                           capture_output=True, text=True, timeout=60)
        urls = re.findall(r"http://[^\s]+/auth/magic\?t=[^\s]+", (m.stdout or "") + "\n" + (m.stderr or ""))
        if not urls:
            raise RuntimeError("magic 登录链接生成失败：" + (m.stderr or "")[-800:])
        opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        opener.open(urls[-1], timeout=20).read()
        st, _ = api_post(opener, base, "/api/auth/password", {"new_password": PASSWORD})
        if st != 200:
            raise RuntimeError("设置密码失败")

        from playwright.sync_api import sync_playwright
        with sync_playwright() as p:
            launch = {"headless": True, "args": ["--no-sandbox"]}
            if CHROMIUM and os.path.exists(CHROMIUM):
                launch["executable_path"] = CHROMIUM
            browser = p.chromium.launch(**launch)
            ctx = browser.new_context(viewport={"width": 390, "height": 844}, locale="zh-CN", is_mobile=True, has_touch=True)
            page = ctx.new_page()
            page.goto(base + "/?login=1", wait_until="domcontentloaded", timeout=30000)
            page.wait_for_selector("#login-email", timeout=8000)
            page.fill("#login-email", EMAIL)
            page.fill("#login-password", PASSWORD)
            page.get_by_role("button", name="登录", exact=True).click()
            page.wait_for_selector("#login-email", state="detached", timeout=15000)
            page.wait_for_selector('.composer textarea[aria-label="输入消息"]', timeout=15000)
            # 等模型列表加载完成（聊天发送/自动续发都要求 models.length > 0）
            page.wait_for_function("() => !document.querySelector('.model-chip')?.textContent?.includes('添加模型')", timeout=15000)

            ctx.set_offline(True)
            page.wait_for_function("() => navigator.onLine === false", timeout=5000)
            page.wait_for_timeout(300)
            msg = "E2E 离线待发消息 20261231"
            page.fill('.composer textarea[aria-label="输入消息"]', msg)
            page.locator('button.send[title="发送"]').click()
            page.wait_for_selector(".outbox-bar", timeout=5000)
            assert "E2E 离线待发消息" in page.locator(".outbox-bar").inner_text(), page.locator(".outbox-bar").inner_text()
            assert "当前离线" in page.locator(".outbox-bar").inner_text(), page.locator(".outbox-bar").inner_text()
            stored = page.evaluate("""() => {
              const k = Object.keys(localStorage).find(k => k.startsWith('bs_outbox_v1_'));
              return k ? JSON.parse(localStorage.getItem(k)) : null;
            }""")
            assert stored and stored[0]["text"] == msg, f"outbox localStorage 异常：{stored}"

            ctx.set_offline(False)
            page.wait_for_function("() => navigator.onLine === true", timeout=5000)
            for _ in range(60):
                if page.locator(".outbox-bar").count() == 0 and page.get_by_text("E2E 假模型回答：已收到请求。").count() > 0:
                    break
                page.wait_for_timeout(300)
            assert page.locator(".outbox-bar").count() == 0, "联网后 outbox 未清空"
            assert page.get_by_text("E2E 假模型回答：已收到请求。").count() > 0, "联网后未自动发出并收到回答"
            left = page.evaluate("""() => Object.keys(localStorage).filter(k => k.startsWith('bs_outbox_v1_')).map(k => localStorage.getItem(k))""")
            assert not left or all(v == "[]" for v in left), f"outbox 存储残留：{left}"
            browser.close()
        print("[offline-e2e] 通过：断网入队、localStorage 账号隔离存储、恢复联网自动发出并清空", flush=True)
        return 0
    except Exception as e:
        print(f"[offline-e2e] 失败：{e}", file=sys.stderr)
        try:
            logf.flush()
            print((tmp / "server.log").read_text(errors="replace")[-2000:], file=sys.stderr)
        except Exception:
            pass
        return 1
    finally:
        for p in procs:
            if p.poll() is None:
                try:
                    os.killpg(os.getpgid(p.pid), signal.SIGTERM)
                    p.wait(timeout=6)
                except Exception:
                    try:
                        os.killpg(os.getpgid(p.pid), signal.SIGKILL)
                    except Exception:
                        pass
        logf.close()
        shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        sys.exit(130)
