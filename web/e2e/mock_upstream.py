#!/usr/bin/env python3
"""OpenAI 兼容的本地假上游，供仓库内 E2E 回归使用。

只实现对话补全（流式/非流式）、图片生成、模型列表，以及可选的 Realtime 假 WebSocket 上游，
不访问外网、不需要密钥。
"""
from __future__ import annotations

import argparse
import asyncio
import base64
import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

# 1x1 合法 PNG，供图片生成链路验证入库、inline 读取与浏览器渲染。
PNG_1X1_B64 = (
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
)


async def realtime_handler(ws):
    """按 Realtime 事件协议做最小假上游：发一次用户转写 + 助手回答与一小段静音音频。"""
    try:
        await ws.send(json.dumps({"type": "session.created", "session": {"id": "sess-e2e-realtime"}}))
    except Exception:
        return
    replied = False
    async for raw in ws:
        if isinstance(raw, (bytes, bytearray)):
            continue
        try:
            ev = json.loads(raw)
        except Exception:
            continue
        typ = ev.get("type")
        if typ == "session.update":
            await ws.send(json.dumps({"type": "session.updated", "session": {"id": "sess-e2e-realtime"}}))
        elif typ == "input_audio_buffer.append" and not replied:
            replied = True
            await ws.send(json.dumps({
                "type": "conversation.item.input_audio_transcription.completed",
                "transcript": "E2E 实时语音提问",
            }, ensure_ascii=False))
            await ws.send(json.dumps({"type": "response.created", "response": {"id": "resp-e2e-1"}}))
            await ws.send(json.dumps({
                "type": "response.audio_transcript.delta", "response_id": "resp-e2e-1", "item_id": "item-e2e-1", "delta": "E2E 实时语音回答",
            }, ensure_ascii=False))
            await ws.send(json.dumps({
                "type": "response.audio_transcript.done", "response_id": "resp-e2e-1", "item_id": "item-e2e-1", "transcript": "E2E 实时语音回答",
            }, ensure_ascii=False))
            # 24kHz PCM16 短静音，验证音频增量播放路径
            await ws.send(json.dumps({"type": "response.audio.delta", "response_id": "resp-e2e-1", "item_id": "item-e2e-1", "delta": base64.b64encode(b"\x00\x00" * 2400).decode()}))
            await ws.send(json.dumps({"type": "response.done", "response": {"id": "resp-e2e-1", "status": "completed"}}))


def start_realtime_thread(host: str, port: int) -> None:
    import websockets

    def run() -> None:
        loop = asyncio.new_event_loop()
        asyncio.set_event_loop(loop)
        async def main() -> None:
            async with websockets.serve(realtime_handler, host, port, ping_interval=None):
                await asyncio.Future()
        loop.run_until_complete(main())

    threading.Thread(target=run, name="mock-realtime", daemon=True).start()


REMOTE_TASK_MARKER = "E2E_REMOTE_TASK"
REMOTE_PROOF_TEXT = "E2E_REMOTE_MARKER_20261231"


def message_text(msg: dict) -> str:
    c = msg.get("content", "")
    if isinstance(c, list):
        c = " ".join(str(x.get("text", "")) for x in c if isinstance(x, dict))
    return str(c or "").strip()


def reply_text(messages: list[dict]) -> str:
    last = ""
    for m in reversed(messages or []):
        if m.get("role") == "user":
            last = message_text(m)
            break
    if last.startswith("只回复："):
        return last[len("只回复："):].strip() or "已完成"
    return "E2E 假模型回答：已收到请求。"


def remote_task_script(messages: list[dict]) -> dict | None:
    """含 E2E_REMOTE_TASK 的对话：先 remote write，等待工具结果后 remote exec 核验，再给最终回答。"""
    idx = -1
    for i, m in enumerate(messages or []):
        if m.get("role") == "user" and REMOTE_TASK_MARKER in message_text(m):
            idx = i
    if idx < 0:
        return None
    steps = sum(
        1 for m in (messages or [])[idx + 1:]
        if m.get("role") == "assistant" and m.get("tool_calls")
    )
    if steps == 0:
        return {
            "kind": "tool", "id": "call_e2e_remote_write", "name": "remote",
            "args": {"action": "write", "path": "e2e-remote-proof.txt", "content": REMOTE_PROOF_TEXT + "\n"},
        }
    if steps == 1:
        return {
            "kind": "tool", "id": "call_e2e_remote_exec", "name": "remote",
            "args": {"action": "exec", "command": "cat e2e-remote-proof.txt"},
        }
    return {"kind": "text", "content": f"E2E_REMOTE_DONE 远程文件已写入并核验：{REMOTE_PROOF_TEXT}"}


class Handler(BaseHTTPRequestHandler):
    server_version = "BadseedMockUpstream/1.0"

    def log_message(self, fmt, *args):  # 保持测试输出安静
        return

    def _json(self, code: int, payload: dict) -> None:
        raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        if self.path in ("/health", "/"):
            self._json(200, {"ok": True, "service": "badseed-mock-upstream"})
            return
        if self.path.rstrip("/").endswith("/models"):
            self._json(200, {"object": "list", "data": [
                {"id": "mock-fast", "object": "model", "owned_by": "badseed-e2e"},
                {"id": "mock-smart", "object": "model", "owned_by": "badseed-e2e"},
            ]})
            return
        self._json(404, {"error": {"message": "not found"}})

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        try:
            body = json.loads(self.rfile.read(length) or b"{}")
        except Exception:
            self._json(400, {"error": {"message": "invalid json"}})
            return
        if self.path.rstrip("/").endswith("/images/generations"):
            prompt = str(body.get("prompt") or "").strip()
            try:
                n = max(1, min(4, int(body.get("n") or 1)))
            except Exception:
                n = 1
            self._json(200, {
                "created": int(time.time()),
                "data": [{"b64_json": PNG_1X1_B64, "revised_prompt": prompt} for _ in range(n)],
            })
            return
        if not self.path.rstrip("/").endswith("/chat/completions"):
            self._json(404, {"error": {"message": "only /chat/completions and /images/generations are mocked"}})
            return
        model = str(body.get("model") or "mock-fast")
        messages = body.get("messages") or []
        script = remote_task_script(messages)
        stream = bool(body.get("stream"))
        cid = f"chatcmpl-e2e-{int(time.time() * 1000)}"
        usage = {"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20}
        if script and script.get("kind") == "tool":
            call = {
                "id": script["id"], "type": "function",
                "function": {"name": script["name"], "arguments": json.dumps(script["args"], ensure_ascii=False)},
            }
            if not stream:
                self._json(200, {
                    "id": cid, "object": "chat.completion", "created": int(time.time()), "model": model,
                    "choices": [{"index": 0, "message": {"role": "assistant", "content": None, "tool_calls": [call]}, "finish_reason": "tool_calls"}],
                    "usage": usage,
                })
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream; charset=utf-8")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("Connection", "keep-alive")
            self.end_headers()
            args = call["function"]["arguments"]
            third = max(1, len(args) // 3)
            chunks = [{
                "id": cid, "object": "chat.completion.chunk", "created": int(time.time()), "model": model,
                "choices": [{"index": 0, "delta": {"role": "assistant", "content": None, "tool_calls": [{
                    "index": 0, "id": call["id"], "type": "function",
                    "function": {"name": call["function"]["name"], "arguments": ""},
                }]}, "finish_reason": None}],
            }]
            for i in range(0, len(args), third):
                chunks.append({
                    "id": cid, "object": "chat.completion.chunk", "created": int(time.time()), "model": model,
                    "choices": [{"index": 0, "delta": {"tool_calls": [{
                        "index": 0, "function": {"arguments": args[i:i + third]},
                    }]}, "finish_reason": None}],
                })
            chunks.append({
                "id": cid, "object": "chat.completion.chunk", "created": int(time.time()), "model": model,
                "choices": [{"index": 0, "delta": {}, "finish_reason": "tool_calls"}],
                "usage": usage,
            })
            try:
                for chunk in chunks:
                    self.wfile.write(("data: " + json.dumps(chunk, ensure_ascii=False) + "\n\n").encode("utf-8"))
                    self.wfile.flush()
                self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError):
                return
            return
        content = script["content"] if script else reply_text(messages)
        if not stream:
            self._json(200, {
                "id": cid, "object": "chat.completion", "created": int(time.time()), "model": model,
                "choices": [{"index": 0, "message": {"role": "assistant", "content": content}, "finish_reason": "stop"}],
                "usage": usage,
            })
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream; charset=utf-8")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "keep-alive")
        self.end_headers()
        chunks = []
        step = max(1, len(content) // 3)
        for i in range(0, len(content), step):
            chunks.append({
                "id": cid, "object": "chat.completion.chunk", "created": int(time.time()), "model": model,
                "choices": [{"index": 0, "delta": {"content": content[i:i + step]}, "finish_reason": None}],
            })
        chunks.append({
            "id": cid, "object": "chat.completion.chunk", "created": int(time.time()), "model": model,
            "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
            "usage": usage,
        })
        try:
            for chunk in chunks:
                self.wfile.write(("data: " + json.dumps(chunk, ensure_ascii=False) + "\n\n").encode("utf-8"))
                self.wfile.flush()
            self.wfile.write(b"data: [DONE]\n\n")
            self.wfile.flush()
        except (BrokenPipeError, ConnectionResetError):
            return


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=4423)
    ap.add_argument("--realtime-port", type=int, default=0, help="可选：同时启动 Realtime 假 WebSocket 上游端口")
    args = ap.parse_args()
    if args.realtime_port:
        start_realtime_thread(args.host, args.realtime_port)
    srv = ThreadingHTTPServer((args.host, args.port), Handler)
    print(f"mock upstream listening on http://{args.host}:{args.port}", flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        srv.server_close()


if __name__ == "__main__":
    main()
