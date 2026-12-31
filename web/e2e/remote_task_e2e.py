#!/usr/bin/env python3
"""真实 SSH 长任务 + 移动端浏览器审批 E2E。

链路：假模型上游（脚本化 remote 工具调用）→ 临时 Badseed → 真实 SSH/SFTP 测试服务器
（cmd/badseed-sshtest）→ 项目绑定远程工作区 → 创建 remote 运行时任务 → 390×844
移动端浏览器进入任务中心点击「去确认」→ 在任务详情里两次「允许执行」→ 任务完成并校验
远程主机文件真的被写入。全程只使用 127.0.0.1 临时数据目录，结束后自动清理。
"""
from __future__ import annotations

import argparse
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
import urllib.error
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
SERVER = REPO / "server"
WEB = REPO / "web"
EMAIL = "remote-e2e@example.com"
PASSWORD = "BadseedRemoteE2E!2026"
SSH_USER = "deploy"
SSH_PASSWORD = "badseed-test"
MARKER = "E2E_REMOTE_TASK"
PROOF = "E2E_REMOTE_MARKER_20261231"
CHROMIUM = os.getenv("CHROMIUM_PATH", "/usr/local/bin/chromium")

from local_e2e import free_port, wait_http  # noqa: E402  （复用本地 E2E 的端口/健康检查）


def api_call(opener: urllib.request.OpenerDirector, base: str, method: str, path: str,
             payload: dict | None = None, timeout: int = 30) -> tuple[int, dict]:
    data = None if payload is None else json.dumps(payload, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request(base + path, data=data, method=method,
                                 headers={"Content-Type": "application/json", "Origin": base})
    try:
        with opener.open(req, timeout=timeout) as r:
            raw = r.read().decode("utf-8") or "{}"
            return r.status, json.loads(raw)
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", errors="replace")
        try:
            return e.code, json.loads(raw or "{}")
        except Exception:
            return e.code, {"error": raw}


def expect(cond: bool, msg: str) -> None:
    if not cond:
        raise RuntimeError(msg)


def build_binaries(bin_dir: Path) -> None:
    for name, pkg in (("badseed", "./cmd/badseed"), ("badseed-sshtest", "./cmd/badseed-sshtest")):
        proc = subprocess.run(["go", "build", "-o", str(bin_dir / name), pkg], cwd=SERVER,
                              capture_output=True, text=True, timeout=180)
        if proc.returncode != 0:
            raise RuntimeError(f"构建 {pkg} 失败：{proc.stderr[-2000:]}")


def start_ssh_test(bin_path: Path, root: Path) -> tuple[subprocess.Popen, dict]:
    proc = subprocess.Popen([str(bin_path), "-root", str(root), "-user", SSH_USER, "-password", SSH_PASSWORD],
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, start_new_session=True)
    line = proc.stdout.readline() if proc.stdout else ""
    if proc.poll() is not None or not line.strip():
        err = proc.stderr.read() if proc.stderr else ""
        raise RuntimeError(f"启动 badseed-sshtest 失败：{err[-1200:]}")
    try:
        info = json.loads(line)
    except Exception as e:
        raise RuntimeError(f"解析 badseed-sshtest 输出失败：{line!r} {e}") from e
    expect(int(info.get("port") or 0) > 0, f"SSH 测试服务器端口异常：{info}")
    return proc, info


def wait_task_state(opener: urllib.request.OpenerDirector, base: str, task_id: str,
                    desired: tuple[str, ...], timeout: float) -> dict:
    end = time.time() + timeout
    last = {}
    while time.time() < end:
        st, data = api_call(opener, base, "GET", f"/api/agent/tasks/{task_id}", timeout=10)
        expect(st == 200, f"读取任务失败：{st} {data}")
        last = data.get("task") or {}
        if last.get("status") in desired:
            return last
        if last.get("status") == "error":
            raise RuntimeError(f"远程任务进入 error：{last.get('error')}")
        time.sleep(0.3)
    raise RuntimeError(f"等待任务状态 {desired} 超时，最后状态：{last.get('status')} / {last.get('error')}")


def mobile_approve(base: str, task_id: str, shot_dir: Path | None) -> tuple[int, str]:
    from playwright.sync_api import sync_playwright

    approved = 0
    final_text = ""
    shot_dir = shot_dir or Path(tempfile.mkdtemp(prefix="badseed-remote-shots-"))
    shot_dir.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as p:
        launch: dict = {"headless": True, "args": ["--no-sandbox"]}
        if CHROMIUM and os.path.exists(CHROMIUM):
            launch["executable_path"] = CHROMIUM
        browser = p.chromium.launch(**launch)
        ctx = browser.new_context(viewport={"width": 390, "height": 844}, locale="zh-CN", is_mobile=True, has_touch=True)
        page = ctx.new_page()
        errors: list[str] = []
        page.on("pageerror", lambda e: errors.append(str(e)))

        page.goto(base + "/?login=1", wait_until="domcontentloaded", timeout=30000)
        try:
            page.wait_for_selector("#login-email", timeout=6000)
        except Exception:
            pass
        expect(page.locator("#login-email").count() > 0, "移动端登录表单未出现")
        page.fill("#login-email", EMAIL)
        page.fill("#login-password", PASSWORD)
        page.get_by_role("button", name="登录", exact=True).click()
        page.wait_for_selector("#login-email", state="detached", timeout=15000)

        page.goto(base + "/tasks", wait_until="domcontentloaded", timeout=30000)
        page.wait_for_selector(".task-overview", timeout=15000)
        card = page.locator(".task-card", has_text=MARKER).first
        card.wait_for(state="visible", timeout=15000)
        expect(card.locator(".task-title").count() > 0, "任务卡片缺少标题")
        screenshot = lambda name: shot_dir / name
        page.screenshot(path=str(screenshot("mobile-task-waiting.png")), full_page=True)

        # 任务中心卡片在 waiting 时显示「去确认」；若列表刷新略晚则等待按钮就绪。
        confirm = card.get_by_role("button", name="去确认")
        try:
            confirm.wait_for(state="visible", timeout=10000)
        except Exception:
            pass
        expect(confirm.count() > 0 and confirm.is_visible(), f"任务卡片未显示「去确认」：{card.inner_text()[:200]}")
        confirm.click()
        page.wait_for_selector(".task-detail-drawer", timeout=10000)

        deadline = time.time() + 75
        shot_approval = False
        while time.time() < deadline:
            res = page.locator(".task-detail-result")
            if res.count():
                txt = res.first.inner_text()
                if "E2E_REMOTE_DONE" in txt:
                    final_text = txt
                    break
            err = page.locator(".task-detail-result.err")
            if err.count():
                raise RuntimeError("任务失败：" + err.first.inner_text())
            pending = page.locator(".task-detail-approval")
            if pending.count() > 0:
                btn = pending.first.locator("button", has_text="允许执行")
                if btn.count() and btn.first.is_enabled():
                    summary = pending.first.inner_text().replace("\n", " | ")
                    if not shot_approval:
                        page.screenshot(path=str(screenshot("mobile-task-approval.png")), full_page=True)
                        shot_approval = True
                    btn.first.click()
                    approved += 1
                    print(f"[remote-e2e] 移动端第 {approved} 次点击「允许执行」：{summary}", flush=True)
                    # 等待此次审批从抽屉移除（或任务已出结果），避免重复点击同一个事件。
                    wait_click = time.time()
                    while time.time() - wait_click < 12:
                        if page.locator(".task-detail-approval").count() == 0:
                            break
                        if page.locator(".task-detail-result").count() > 0:
                            break
                        page.wait_for_timeout(200)
                    continue
            page.wait_for_timeout(400)
        if not final_text:
            raise RuntimeError(f"等待远程任务完成超时，已批准 {approved} 次；抽屉文本：{page.locator('.task-detail-drawer').inner_text()[:800]}")
        page.screenshot(path=str(screenshot("mobile-task-done.png")), full_page=True)
        expect(not errors, f"移动端页面出现 JS 错误：{errors[:3]}")
        browser.close()
    return approved, final_text


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--keep", action="store_true", help="保留临时数据与日志")
    ap.add_argument("--screenshots", default=os.getenv("BS_REMOTE_E2E_SCREENSHOT_DIR", ""), help="移动端任务/审批截图目录")
    args = ap.parse_args()

    tmp = Path(tempfile.mkdtemp(prefix="badseed-remote-e2e-"))
    bin_dir = tmp / "bin"
    data_dir = tmp / "data"
    remote_root = tmp / "remote-root"
    log_path = tmp / "server.log"
    for d in (bin_dir, data_dir, remote_root):
        d.mkdir(parents=True, exist_ok=True)
    port, mock_port = free_port(), free_port()
    base = f"http://127.0.0.1:{port}"
    secret = secrets.token_hex(24)
    env = os.environ.copy()
    env.update({
        "BS_DATA_DIR": str(data_dir),
        "BS_ADDR": f"127.0.0.1:{port}",
        "BS_PUBLIC_URL": base,
        "BS_DEV": "1",
        "BS_SECRET": secret,
        "BS_HEALTH_PROBE_INTERVAL_SEC": "0",
        "BS_ALERT_PROBE_URLS": base,
        "BS_BUILTIN_MODELS": "on",
        "BS_UPSTREAM_BASE": f"http://127.0.0.1:{mock_port}/v1",
        "BS_UPSTREAM_KEY": "e2e-mock-key",
        "BS_SANDBOX_STRICT": "0",
        "BS_ALLOW_LOCAL_RUNTIME": "1",
        "BS_DEV_ALLOW_PRIVATE_MODELS": "1",
    })
    procs: list[subprocess.Popen] = []
    logf = open(log_path, "wb")
    try:
        print(f"[remote-e2e] 构建临时二进制（{tmp}）…", flush=True)
        build_binaries(bin_dir)

        print(f"[remote-e2e] 启动假模型上游 :{mock_port}", flush=True)
        mock = subprocess.Popen([sys.executable, str(HERE / "mock_upstream.py"), "--port", str(mock_port)],
                                stdout=subprocess.DEVNULL, stderr=subprocess.STDOUT, start_new_session=True)
        procs.append(mock)
        wait_http(f"http://127.0.0.1:{mock_port}/health", 15, mock)

        print(f"[remote-e2e] 启动临时 Badseed {base}（SSH 远程根目录 {remote_root}）", flush=True)
        srv = subprocess.Popen([str(bin_dir / "badseed")], cwd=SERVER, env=env,
                               stdout=logf, stderr=subprocess.STDOUT, start_new_session=True)
        procs.append(srv)
        wait_http(base + "/api/health", 45, srv)

        ssh_proc, ssh_info = start_ssh_test(bin_dir / "badseed-sshtest", remote_root)
        procs.append(ssh_proc)
        print(f"[remote-e2e] 真实 SSH/SFTP 测试服务器 127.0.0.1:{ssh_info['port']}，指纹 {ssh_info['host_key_fingerprint'][:24]}…", flush=True)

        # 一次性 magic 登录建立普通账号会话并设置密码
        m = subprocess.run([str(bin_dir / "badseed"), "magic", EMAIL], cwd=SERVER, env=env,
                           capture_output=True, text=True, timeout=60)
        urls = re.findall(r"http://[^\s]+/auth/magic\?t=[^\s]+", (m.stdout or "") + "\n" + (m.stderr or ""))
        expect(bool(urls), f"未能生成 E2E 账号 magic 登录链接：{m.stderr[-800:]}")
        jar = http.cookiejar.CookieJar()
        opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
        opener.open(urls[-1], timeout=20).read()
        st, data = api_call(opener, base, "POST", "/api/auth/password", {"new_password": PASSWORD})
        expect(st == 200, f"设置 E2E 账号密码失败：{st} {data}")

        # 1) 不带主机指纹创建 SSH 连接：由服务端真实探测并返回 409 + 指纹
        conn_payload = {
            "name": "真实 SSH 测试机", "protocol": "ssh",
            "host": ssh_info["host"], "port": ssh_info["port"],
            "username": ssh_info["username"], "auth_type": "password", "secret": ssh_info["password"],
            "default_root": str(remote_root),
        }
        st, data = api_call(opener, base, "POST", "/api/remote/connections", conn_payload)
        expect(st == 409 and data.get("code") == "host_key_required",
               f"缺少主机指纹时代理应返回 409 host_key_required，实际：{st} {data}")
        expect(data.get("host_key_fingerprint") == ssh_info["host_key_fingerprint"],
               f"服务端探测指纹与 SSH 测试服务器不一致：{data.get('host_key_fingerprint')} != {ssh_info['host_key_fingerprint']}")
        print("[remote-e2e] 主机指纹探测返回一致（409 host_key_required）", flush=True)

        # 2) 确认指纹后创建连接
        conn_payload.update({
            "host_key_fingerprint": data["host_key_fingerprint"],
            "host_key_type": data.get("host_key_type") or ssh_info["host_key_type"],
        })
        st, data = api_call(opener, base, "POST", "/api/remote/connections", conn_payload)
        expect(st == 200, f"创建 SSH 远程连接失败：{st} {data}")
        conn_id = (data.get("connection") or {}).get("id")
        expect(bool(conn_id), f"创建远程连接响应缺少 id：{data}")

        # 3) 新建独立项目并绑定远程连接与远程根目录
        st, data = api_call(opener, base, "POST", "/api/projects", {"name": "SSH 远程长任务 E2E 项目"})
        expect(st == 200, f"创建项目失败：{st} {data}")
        project_id = (data.get("project") or {}).get("id")
        expect(bool(project_id), f"创建项目响应缺少 id：{data}")
        st, data = api_call(opener, base, "PUT", f"/api/projects/{project_id}/remote",
                            {"connection_id": conn_id, "remote_root": str(remote_root)})
        expect(st == 200, f"绑定项目远程工作区失败：{st} {data}")
        print(f"[remote-e2e] 项目已绑定远程连接（project={project_id}, connection={conn_id}）", flush=True)

        # 4) 创建 remote 运行时任务；假模型会脚本化调用 remote write → remote exec cat → 最终文本
        st, data = api_call(opener, base, "POST", "/api/agent/tasks", {
            "message": f"{MARKER} 请把核验标记写入远程文件 e2e-remote-proof.txt，再执行命令读取核验，最后汇报结果。",
            "permission_mode": "confirm",
            "project_id": project_id, "runtime": "remote",
        })
        expect(st == 200, f"创建远程任务失败：{st} {data}")
        task_id = (data.get("task") or {}).get("id")
        expect(bool(task_id), f"创建远程任务响应缺少 id：{data}")
        task = wait_task_state(opener, base, task_id, ("waiting",), 40)
        print(f"[remote-e2e] 远程任务 {task_id} 进入 waiting（等待人工审批）", flush=True)

        # 5) 移动端浏览器进入任务中心，两次批准 remote write / remote exec
        approved, final_text = mobile_approve(base, task_id, Path(args.screenshots) if args.screenshots else None)
        expect(approved >= 2, f"应至少批准 2 次（write+exec），实际 {approved} 次")
        expect("E2E_REMOTE_DONE" in final_text and PROOF in final_text,
               f"移动端任务结果缺少完成标记：{final_text!r}")

        # 6) 核对真实远程根目录文件与 API 最终状态
        proof_path = remote_root / "e2e-remote-proof.txt"
        expect(proof_path.exists(), f"远程根目录未出现 {proof_path}")
        content = proof_path.read_text(encoding="utf-8")
        expect(content == PROOF + "\n", f"远程文件内容不符合预期：{content!r}")
        task = wait_task_state(opener, base, task_id, ("done",), 20)
        expect((task.get("result") or "").find(PROOF) >= 0, f"任务最终结果未包含核验标记：{task.get('result')!r}")
        print(f"[remote-e2e] 通过：移动端批准 {approved} 次，SSH 远程文件内容核验一致，任务 {task_id} 完成", flush=True)
        print(f"[remote-e2e] 任务结果：{final_text}", flush=True)
        return 0
    except Exception as e:
        print(f"[remote-e2e] 失败：{e}", file=sys.stderr)
        try:
            logf.flush()
            tail = log_path.read_text(errors="replace")[-4000:]
            if tail.strip():
                print("---- Badseed 日志尾部 ----\n" + tail, file=sys.stderr)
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
        if args.keep:
            print(f"[remote-e2e] 已保留临时目录：{tmp}")
        else:
            shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        sys.exit(130)
