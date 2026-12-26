#!/usr/bin/env python3
"""一键本地全链路 E2E：假模型上游 + 临时 Badseed + 临时账号与资料 + smoke.py。

依赖：Go 工具链、已构建的 web/dist（缺少时可加 --build）、Python3 + Playwright。
不读取也不写入线上环境；临时数据目录结束后自动清理。
"""
from __future__ import annotations

import argparse
import http.cookiejar
import json
import mimetypes
import os
import re
import secrets
import shutil
import signal
import socket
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
EMAIL = "e2e@example.com"
PASSWORD = "BadseedE2E!2026"


def free_port() -> int:
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p


def wait_tcp(port: int, timeout: float) -> None:
    end = time.time() + timeout
    last = None
    while time.time() < end:
        s = socket.socket()
        s.settimeout(0.5)
        try:
            s.connect(("127.0.0.1", port))
            s.close()
            return
        except Exception as e:  # noqa: BLE001
            last = e
            s.close()
        time.sleep(0.25)
    raise RuntimeError(f"等待本地端口 {port} 超时：{last}")


def wait_http(url: str, timeout: float, proc: subprocess.Popen | None = None) -> None:
    end = time.time() + timeout
    last = None
    while time.time() < end:
        if proc is not None and proc.poll() is not None:
            raise RuntimeError(f"进程提前退出（code={proc.returncode}）：{url}")
        try:
            with urllib.request.urlopen(url, timeout=3) as r:
                if r.status == 200:
                    return
        except Exception as e:  # noqa: BLE001
            last = e
        time.sleep(0.4)
    raise RuntimeError(f"等待 {url} 超时：{last}")


def http_json(opener: urllib.request.OpenerDirector, req: urllib.request.Request, timeout: int = 15):
    with opener.open(req, timeout=timeout) as r:
        return r.status, json.loads(r.read().decode("utf-8") or "{}")


def upload_file(opener: urllib.request.OpenerDirector, base: str, name: str, text: str) -> None:
    boundary = "----badseed-e2e-" + secrets.token_hex(8)
    body = (
        f"--{boundary}\r\n"
        f'Content-Disposition: form-data; name="file"; filename="{name}"\r\n'
        f"Content-Type: text/markdown\r\n\r\n"
        f"{text}\r\n"
        f"--{boundary}--\r\n"
    ).encode("utf-8")
    req = urllib.request.Request(base + "/api/files", data=body, method="POST", headers={
        "Content-Type": f"multipart/form-data; boundary={boundary}",
        "Origin": base,
    })
    st, data = http_json(opener, req, timeout=30)
    if st != 200 or not data.get("file", {}).get("id"):
        raise RuntimeError(f"上传 E2E 资料失败：{st} {data}")


def write_workspace_file(opener: urllib.request.OpenerDirector, base: str, rel: str, text: str) -> None:
    from urllib.parse import quote
    req = urllib.request.Request(base + "/api/workspace/file?path=" + quote(rel), data=text.encode("utf-8"), method="PUT",
                                 headers={"Content-Type": "text/plain; charset=utf-8", "Origin": base})
    st, data = http_json(opener, req, timeout=20)
    if st != 200:
        raise RuntimeError(f"写入工作区产物失败：{st} {data}")


def seed_agent_task(opener: urllib.request.OpenerDirector, base: str) -> None:
    req = urllib.request.Request(base + "/api/agent/tasks", method="POST",
                                 data=json.dumps({"message": "只回复：E2E 任务完成"}).encode(),
                                 headers={"Content-Type": "application/json", "Origin": base})
    st, data = http_json(opener, req, timeout=20)
    tid = (data.get("task") or {}).get("id")
    if st != 200 or not tid:
        raise RuntimeError(f"创建 E2E 智能体任务失败：{st} {data}")
    end = time.time() + 30
    while time.time() < end:
        req = urllib.request.Request(base + "/api/agent/tasks/" + tid)
        _, d = http_json(opener, req, timeout=10)
        task = d.get("task") or {}
        if task.get("status") in ("done", "error", "cancelled"):
            if task.get("status") != "done":
                raise RuntimeError(f"E2E 智能体任务未成功：{task.get('status')} {task.get('error')}")
            return
        time.sleep(0.35)
    raise RuntimeError("等待 E2E 智能体任务完成超时")


def put_capability(opener: urllib.request.OpenerDirector, base: str, kind: str, payload: dict) -> None:
    req = urllib.request.Request(base + "/api/capabilities/" + kind, data=json.dumps(payload).encode(),
                                 method="PUT", headers={"Content-Type": "application/json", "Origin": base})
    st, data = http_json(opener, req, timeout=15)
    if st != 200:
        raise RuntimeError(f"配置 E2E 能力 {kind} 失败：{st} {data}")


def seed_chat_session(opener: urllib.request.OpenerDirector, base: str) -> None:
    req = urllib.request.Request(base + "/api/sessions", method="POST", data=b"{}",
                                 headers={"Content-Type": "application/json", "Origin": base})
    st, data = http_json(opener, req, timeout=15)
    if st != 200 or not (data.get("session") or {}).get("id"):
        raise RuntimeError(f"创建 E2E 对话会话失败：{st} {data}")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--build", action="store_true", help="运行前构建前端")
    ap.add_argument("--keep", action="store_true", help="结束后保留临时数据目录与日志")
    ap.add_argument("--screenshots", default=os.getenv("BS_E2E_SCREENSHOT_DIR", ""), help="传给 smoke.py 的截图目录")
    visual = ap.add_mutually_exclusive_group()
    visual.add_argument("--visual", action="store_true", help="在种子数据上对比已有 8 张视觉回归基线（不覆盖基线）")
    visual.add_argument("--visual-update", action="store_true", help="在种子数据上重拍 8 张视觉回归基线并立即对比验证")
    ap.add_argument("--skip-smoke", action="store_true", help="只执行视觉基线步骤，跳过 smoke.py")
    args = ap.parse_args()
    if args.skip_smoke and not (args.visual or args.visual_update):
        ap.error("--skip-smoke 需要与 --visual 或 --visual-update 一起使用")

    if args.build or not (WEB / "dist" / "index.html").exists():
        print("[local-e2e] 构建前端…", flush=True)
        subprocess.run(["npm", "run", "build"], cwd=WEB, check=True)

    data_dir = Path(tempfile.mkdtemp(prefix="badseed-e2e-"))
    log_path = data_dir / "server.log"
    port, mock_port, realtime_port = free_port(), free_port(), free_port()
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
    mock = srv = None
    logf = open(log_path, "wb")
    try:
        print(f"[local-e2e] 启动假模型上游 :{mock_port}（Realtime :{realtime_port}）", flush=True)
        mock = subprocess.Popen([sys.executable, str(HERE / "mock_upstream.py"), "--port", str(mock_port), "--realtime-port", str(realtime_port)],
                                stdout=subprocess.DEVNULL, stderr=subprocess.STDOUT, start_new_session=True)
        wait_http(f"http://127.0.0.1:{mock_port}/health", 15, mock)
        wait_tcp(realtime_port, 15)

        print(f"[local-e2e] 启动临时 Badseed {base}", flush=True)
        srv = subprocess.Popen(["go", "run", "./cmd/badseed"], cwd=SERVER, env=env,
                               stdout=logf, stderr=subprocess.STDOUT, start_new_session=True)
        try:
            wait_http(base + "/api/health", 90, srv)
        except Exception:
            logf.flush()
            try:
                print(log_path.read_text(errors="replace")[-3000:], file=sys.stderr)
            except Exception:
                pass
            raise

        # 通过一次性 magic 登录建立会话，再设置密码供 smoke.py 走真实登录表单
        m = subprocess.run(["go", "run", "./cmd/badseed", "magic", EMAIL], cwd=SERVER, env=env,
                           capture_output=True, text=True, timeout=90)
        urls = re.findall(r"http://[^\s]+/auth/magic\?t=[^\s]+", (m.stdout or "") + "\n" + (m.stderr or ""))
        if not urls:
            raise RuntimeError("未能生成 E2E 账号 magic 登录链接")
        jar = http.cookiejar.CookieJar()
        opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
        opener.open(urls[-1], timeout=20).read()
        req = urllib.request.Request(base + "/api/auth/password", method="POST",
                                     data=json.dumps({"new_password": PASSWORD}).encode(),
                                     headers={"Content-Type": "application/json", "Origin": base})
        st, data = http_json(opener, req, timeout=20)
        if st != 200:
            raise RuntimeError(f"设置 E2E 账号密码失败：{st} {data}")
        upload_file(opener, base, "e2e-notes.md",
                    "E2E 资料引用测试文档。\n人工智能正在改变工作方式。\n引用核验命中片段E2E 已准备好。\n")
        write_workspace_file(opener, base, "outputs/e2e-report.md", "# E2E 工作区产物\n\n由本地 E2E 种子生成，用于验证产物动作。\n")
        seed_agent_task(opener, base)
        seed_chat_session(opener, base)
        put_capability(opener, base, "image", {
            "mode": "own", "base": f"http://127.0.0.1:{mock_port}/v1", "key": "e2e-image-key", "model": "mock-image-1",
        })
        put_capability(opener, base, "realtime", {
            "mode": "own", "base": f"http://127.0.0.1:{realtime_port}/v1", "key": "e2e-realtime-key", "model": "mock-realtime", "voice": "alloy",
        })

        if args.visual or args.visual_update:
            visual_env = os.environ.copy()
            visual_env.update({
                "BS_BASE_URL": base,
                "BS_E2E_EMAIL": EMAIL,
                "BS_E2E_PASSWORD": PASSWORD,
            })
            visual_script = str(HERE / "visual.py")
            if args.visual_update:
                print("[local-e2e] 重拍 8 张视觉回归基线…", flush=True)
                subprocess.run([sys.executable, visual_script, "--update"], cwd=WEB, env=visual_env, check=True, timeout=480)
                print("[local-e2e] 对比刚重拍的视觉基线…", flush=True)
            else:
                print("[local-e2e] 对比已有 8 张视觉回归基线…", flush=True)
            subprocess.run([sys.executable, visual_script], cwd=WEB, env=visual_env, check=True, timeout=480)
            if args.skip_smoke:
                print("[local-e2e] 视觉基线步骤通过（已跳过 smoke）。", flush=True)
                return 0

        print("[local-e2e] 运行 web/e2e/smoke.py（完整桌面 + 移动端）…", flush=True)
        smoke_env = os.environ.copy()
        smoke_env.update({
            "BS_BASE_URL": base,
            "BS_E2E_EMAIL": EMAIL,
            "BS_E2E_PASSWORD": PASSWORD,
            "CHROMIUM_PATH": os.getenv("CHROMIUM_PATH", "/usr/local/bin/chromium"),
        })
        if args.screenshots:
            smoke_env["BS_E2E_SCREENSHOT_DIR"] = args.screenshots
        proc = subprocess.run([sys.executable, str(HERE / "smoke.py")], cwd=WEB, env=smoke_env,
                              text=True, capture_output=True, timeout=600)
        print(proc.stdout[-6000:] if len(proc.stdout) > 6000 else proc.stdout, end="")
        if proc.stderr.strip():
            print(proc.stderr[-2000:], file=sys.stderr)
        smoke_ok = proc.returncode == 0
        if not smoke_ok:
            print(f"[local-e2e] smoke 失败（exit={proc.returncode}），服务日志尾部：", file=sys.stderr)
            try:
                print(log_path.read_text(errors="replace")[-2500:], file=sys.stderr)
            except Exception:
                pass

        print("[local-e2e] 运行 web/e2e/multimodal_e2e.py（图片生成 + 实时语音）…", flush=True)
        mm = subprocess.run([sys.executable, str(HERE / "multimodal_e2e.py")], cwd=WEB, env=smoke_env,
                            text=True, capture_output=True, timeout=300)
        print(mm.stdout[-6000:] if len(mm.stdout) > 6000 else mm.stdout, end="")
        if mm.stderr.strip():
            print(mm.stderr[-2000:], file=sys.stderr)
        if mm.returncode != 0:
            print(f"[local-e2e] multimodal 失败（exit={mm.returncode}），服务日志尾部：", file=sys.stderr)
            try:
                print(log_path.read_text(errors="replace")[-2500:], file=sys.stderr)
            except Exception:
                pass
            return mm.returncode
        return 0 if smoke_ok else proc.returncode
    finally:
        for p in (srv, mock):
            if p is not None and p.poll() is None:
                try:
                    os.killpg(os.getpgid(p.pid), signal.SIGTERM)
                    p.wait(timeout=8)
                except Exception:
                    try:
                        os.killpg(os.getpgid(p.pid), signal.SIGKILL)
                    except Exception:
                        pass
        logf.close()
        if args.keep:
            print(f"[local-e2e] 已保留临时数据：{data_dir}")
        else:
            shutil.rmtree(data_dir, ignore_errors=True)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        sys.exit(130)
