import io
import json
import threading
import unittest
import urllib.error
import urllib.request
from http.server import ThreadingHTTPServer

import server


class ParseAndExtractTest(unittest.TestCase):
    def test_parse_blocks(self):
        blocks = server.parse_blocks(
            "# 标题\n## 小节\n### 子标题\n- 要点一\n* 要点二\n| A | B |\n|---|---|\n| 1 | 2 |\n正文"
        )
        self.assertEqual(blocks[0], ("h1", "标题"))
        self.assertEqual(blocks[2], ("h3", "子标题"))
        self.assertEqual(blocks[3], ("bullet", "要点一"))
        self.assertEqual(blocks[4], ("bullet", "要点二"))
        self.assertEqual(blocks[5], ("table", [["A", "B"], ["1", "2"]]))
        self.assertEqual(blocks[6], ("para", "正文"))
        self.assertEqual(len(blocks), 7)

    def test_parse_blocks_mistune_ast(self):
        blocks = server.parse_blocks(
            "段落一\n\n**加粗** 与 [链接](https://example.com) 和 `code`\n\n"
            "> 引用段落\n\n1. 有序一\n2. 有序二\n\n```py\nprint(1)\n```\n\n"
            "#### 四级标题\n\n| 名称 | 值 |\n| :--- | ---: |\n| 甲 | 1 |\n| 乙 | 2 |"
        )
        self.assertIn(("para", "段落一"), blocks)
        self.assertIn(("para", "加粗 与 链接 和 code"), blocks)
        self.assertIn(("para", "引用段落"), blocks)
        self.assertIn(("bullet", "有序一"), blocks)
        self.assertIn(("bullet", "有序二"), blocks)
        self.assertIn(("para", "print(1)"), blocks)
        self.assertIn(("h3", "四级标题"), blocks)
        self.assertIn(("table", [["名称", "值"], ["甲", "1"], ["乙", "2"]]), blocks)
        self.assertEqual(server.parse_blocks(""), [])

    def test_extract_text(self):
        self.assertEqual(server.extract_text("a.md", "# 你好".encode()), "# 你好")
        html_text = server.extract_text("page.html", b"<html><head><title>T</title><style>.x{}</style></head><body><h1>Hello</h1><script>evil()</script><p>World &amp; more</p></body></html>")
        self.assertIn("Hello", html_text)
        self.assertIn("World & more", html_text)
        self.assertNotIn("evil", html_text)
        with self.assertRaises(ValueError):
            server.extract_text("a.doc", b"legacy")
        with self.assertRaises(ValueError):
            server.extract_text("a.bin", b"\x00\x01")
        self.assertEqual(server.extract_text("empty.pdf", b""), "")

    def test_extract_generated_formats_roundtrip(self):
        content = "Hello\n- Item one\n| A | B |\n|---|---|\n| 1 | 2 |"
        for kind in ("docx", "pptx", "xlsx", "pdf"):
            try:
                data = server.GEN[kind][0]("Roundtrip", content)
            except ImportError:
                continue
            text = server.extract_text("roundtrip." + kind, data)
            self.assertIn("Hello", text, kind)
            self.assertIn("Item one", text, kind)

    def test_generate_optional_formats(self):
        content = "# 一\n- 内容\n| A | B |\n|---|---|\n| 1 | 2 |"
        for kind in ("docx", "pptx", "xlsx"):
            try:
                data = server.GEN[kind][0]("测试", content)
            except ImportError:
                continue
            self.assertGreater(len(data), 0, kind)
        try:
            data = server.GEN["pdf"][0]("测试", content)
            self.assertGreater(len(data), 0)
        except ImportError:
            pass


class HandlerTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.httpd = ThreadingHTTPServer(("127.0.0.1", 0), server.Handler)
        cls.base = f"http://127.0.0.1:{cls.httpd.server_address[1]}"
        cls.thread = threading.Thread(target=cls.httpd.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.httpd.shutdown()
        cls.httpd.server_close()

    def request(self, path, data=None):
        req = urllib.request.Request(self.base + path, data=data)
        return urllib.request.urlopen(req, timeout=5)

    def test_health_and_errors(self):
        with self.request("/health") as resp:
            self.assertEqual(resp.status, 200)
            self.assertTrue(json.load(resp)["ok"])
        with self.assertRaises(urllib.error.HTTPError) as cm:
            self.request("/nope")
        self.assertEqual(cm.exception.code, 404)

    def test_extract_endpoint(self):
        with self.request("/extract?name=a.md", b"# hi") as resp:
            self.assertEqual(json.load(resp)["text"], "# hi")
        with self.assertRaises(urllib.error.HTTPError) as cm:
            self.request("/extract?name=a.bin", b"\x00")
        self.assertEqual(cm.exception.code, 400)

    def test_generate_endpoint(self):
        body = json.dumps({"kind": "xlsx", "title": "表", "content": "| A |\n|---|\n| 1 |"}).encode()
        try:
            with self.request("/generate", body) as resp:
                self.assertEqual(resp.status, 200)
                self.assertIn("spreadsheet", resp.headers.get("Content-Type", ""))
        except ImportError:
            self.skipTest("openpyxl unavailable")
        with self.assertRaises(urllib.error.HTTPError) as cm:
            self.request("/generate", json.dumps({"kind": "exe"}).encode())
        self.assertEqual(cm.exception.code, 400)


if __name__ == "__main__":
    unittest.main()
