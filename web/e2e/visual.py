#!/usr/bin/env python3
"""Badseed 视觉回归基线。

用法：
  BS_BASE_URL=http://127.0.0.1:4400 python3 e2e/visual.py           # 对比基线
  BS_BASE_URL=http://127.0.0.1:4400 python3 e2e/visual.py --update  # 重写基线

需要登录态的页面通过 BS_E2E_EMAIL / BS_E2E_PASSWORD 提供真实测试账号。
基线图片存放在 e2e/visual-baseline/，差异图默认写到 /tmp/badseed-visual-diff/。
"""
from __future__ import annotations

import argparse
import asyncio
import hashlib
import json
import os
import sys
from pathlib import Path

from playwright.async_api import async_playwright

try:
    from PIL import Image, ImageChops
except Exception:  # pragma: no cover
    print("缺少 Pillow，无法做视觉对比：pip install pillow", file=sys.stderr)
    sys.exit(2)

BASE = os.getenv("BS_BASE_URL", "http://127.0.0.1:4400").rstrip("/")
EMAIL = os.getenv("BS_E2E_EMAIL", "")
PASSWORD = os.getenv("BS_E2E_PASSWORD", "")
BASELINE_DIR = Path(os.getenv("BS_VISUAL_BASELINE_DIR", Path(__file__).parent / "visual-baseline"))
DIFF_DIR = Path(os.getenv("BS_VISUAL_DIFF_DIR", "/tmp/badseed-visual-diff"))
MAX_DIFF_RATIO = float(os.getenv("BS_VISUAL_MAX_DIFF_RATIO", "0.0015"))
PIXEL_TOLERANCE = int(os.getenv("BS_VISUAL_PIXEL_TOLERANCE", "18"))
SHOTS = [
    # 名称, 路径, 视口, 是否移动端, 截图范围（None = 整页可视区域，".main" = 主内容区）
    ("desktop-home", "/", (1280, 900), False, ".main"),
    ("desktop-tools", "/tools", (1280, 900), False, ".main"),
    ("desktop-specialty", "/tools/specialties/exam-grader", (1280, 900), False, ".main"),
    ("desktop-settings-models", "/settings?tab=models", (1280, 900), False, ".main"),
    ("mobile-home", "/", (390, 844), True, None),
    ("mobile-library", "/library", (390, 844), True, None),
    ("mobile-tools", "/tools", (390, 844), True, None),
    ("mobile-specialty", "/tools/specialties/exam-grader", (390, 844), True, None),
]
# 固定浏览器时钟：首页问候语按小时变化（上午好 / 中午好 / 下午好），冻结到固定时间避免跨时段假差异
FREEZE_CLOCK_JS = """
(() => {
  const RealDate = Date;
  const fixed = new RealDate('2026-12-31T10:00:00+08:00').getTime();
  function FixedDate(...args) {
    if (!(this instanceof FixedDate)) return new RealDate(fixed).toString();
    return args.length ? new RealDate(...args) : new RealDate(fixed);
  }
  FixedDate.prototype = RealDate.prototype;
  FixedDate.now = () => fixed;
  FixedDate.parse = RealDate.parse;
  FixedDate.UTC = RealDate.UTC;
  window.Date = FixedDate;
})();
"""

# 隐藏会随测试数据/时间变化的区域，只比较布局与样式本身
STABILIZE_CSS = """
*, *::before, *::after { animation: none !important; transition: none !important; caret-color: transparent !important; }
.toast, [data-sonner-toaster], .feedback-fab, .offline-read-banner, .outbox-bar { visibility: hidden !important; }
"""


async def goto_retry(page, url: str, tries: int = 5) -> None:
    last = None
    for _ in range(tries):
        try:
            await page.goto(url, wait_until="domcontentloaded", timeout=25000)
            return
        except Exception as exc:  # 外网抖动时重试
            last = exc
            await page.wait_for_timeout(900)
    raise RuntimeError(f"打开失败：{url}（{last}）")


async def wait_ready(page) -> None:
    try:
        await page.wait_for_selector("button, .main", timeout=15000)
    except Exception:
        pass
    # 等待首屏骨架屏与各页面的“正在读取…”加载态退场，并等接口请求安静，避免把加载中状态截进基线
    try:
        await page.wait_for_load_state("networkidle", timeout=8000)
    except Exception:
        pass
    try:
        await page.wait_for_function("() => !document.querySelector('.ui-skeleton, .spec-loading, .sr-loading, .spinner')", timeout=10000)
    except Exception:
        pass
    try:
        await page.wait_for_function("() => !/正在读取|正在打开|加载中/.test(document.body.innerText || '')", timeout=8000)
    except Exception:
        pass
    try:
        await page.evaluate("() => document.fonts && document.fonts.ready")
    except Exception:
        pass
    await page.wait_for_timeout(1300)


async def login(page) -> None:
    if not EMAIL or not PASSWORD:
        raise RuntimeError("视觉回归需要 BS_E2E_EMAIL / BS_E2E_PASSWORD")
    await goto_retry(page, BASE + "/?login=1")
    await page.wait_for_selector("#login-email", timeout=12000)
    await page.fill("#login-email", EMAIL)
    await page.fill("#login-password", PASSWORD)
    await page.get_by_role("button", name="登录", exact=True).click()
    await page.wait_for_timeout(2600)
    if await page.locator("#login-email").count():
        raise RuntimeError("视觉回归登录未成功")


async def capture(page, path: str, selector: str | None) -> bytes:
    await goto_retry(page, BASE + path)
    await wait_ready(page)
    await page.add_style_tag(content=STABILIZE_CSS)
    await page.wait_for_timeout(350)
    # 版本号每次发版都会变化，不参与视觉回归
    await page.evaluate("""() => {
      const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      const re = /v\\d+\\.\\d+\\.\\d+/g;
      while (walk.nextNode()) {
        const n = walk.currentNode;
        if (n.nodeValue && re.test(n.nodeValue)) n.nodeValue = n.nodeValue.replace(re, 'vX.Y.Z');
      }
    }""")
    # 固定滚动位置，避免继承上一页滚动
    await page.evaluate("() => window.scrollTo(0, 0)")
    if selector:
        target = page.locator(selector).first
        return await target.screenshot(type="png", animations="disabled")
    return await page.screenshot(type="png", animations="disabled")


def compare_images(base_path: Path, cur_path: Path, diff_path: Path) -> tuple[float, tuple[int, int] | None]:
    base = Image.open(base_path).convert("RGB")
    cur = Image.open(cur_path).convert("RGB")
    if base.size != cur.size:
        return 1.0, None
    diff = ImageChops.difference(base, cur)
    # 统计超过容差的像素，避免抗锯齿/亚像素渲染造成误报
    mask = diff.convert("L").point(lambda v: 255 if v > PIXEL_TOLERANCE else 0)
    changed = mask.histogram()[255]
    ratio = changed / max(1, base.size[0] * base.size[1])
    if changed:
        # 在基线图上用红色标出差异区域，便于人工定位
        red = Image.new("RGB", base.size, (230, 60, 45))
        overlay = Image.blend(base, red, 0.72)
        out = Image.composite(overlay, base, mask)
        diff_path.parent.mkdir(parents=True, exist_ok=True)
        out.save(diff_path)
    return ratio, base.size


def write_manifest(results: list[dict]) -> None:
    manifest = {"shots": results}
    (BASELINE_DIR / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")


async def main(update: bool) -> int:
    if update:
        BASELINE_DIR.mkdir(parents=True, exist_ok=True)
    elif not (BASELINE_DIR / "manifest.json").exists():
        print(f"未找到视觉基线：{BASELINE_DIR}，请先运行 python3 e2e/visual.py --update", file=sys.stderr)
        return 2
    failures: list[str] = []
    manifest_shots: list[dict] = []
    async with async_playwright() as p:
        browser = await p.chromium.launch(executable_path="/usr/local/bin/chromium", args=["--no-sandbox"], headless=True)
        contexts = {}
        try:
            for name, path, viewport, mobile, selector in SHOTS:
                key = (viewport, mobile)
                if key not in contexts:
                    ctx = await browser.new_context(
                        viewport={"width": viewport[0], "height": viewport[1]},
                        locale="zh-CN", is_mobile=mobile, has_touch=mobile, device_scale_factor=1,
                    )
                    # 视觉基线截图固定为 reduced-motion：Canvas 动态背景与 3D 种子球只画静态一帧，
                    # 避免动画相位不同造成假差异；真实交互动效由 smoke / 全站巡检与单独帧差断言覆盖。
                    page = await ctx.new_page()
                    await page.add_init_script(FREEZE_CLOCK_JS)
                    await page.emulate_media(reduced_motion="reduce")
                    await login(page)
                    contexts[key] = (ctx, page)
                ctx, page = contexts[key]
                await page.set_viewport_size({"width": viewport[0], "height": viewport[1]})
                png = await capture(page, path, selector)
                cur_path = DIFF_DIR / f"{name}.png"
                cur_path.parent.mkdir(parents=True, exist_ok=True)
                cur_path.write_bytes(png)
                base_path = BASELINE_DIR / f"{name}.png"
                sha = hashlib.sha256(png).hexdigest()[:12]
                item = {"name": name, "path": path, "viewport": list(viewport), "mobile": mobile,
                        "selector": selector, "sha256": sha, "size": Image.open(cur_path).size}
                manifest_shots.append(item)
                if update:
                    base_path.write_bytes(png)
                    print(f"  UPDATE  {name}  {item['size'][0]}×{item['size'][1]}  {sha}")
                    continue
                if not base_path.exists():
                    failures.append(f"{name}: 缺少基线图片，请运行 --update")
                    print(f"  MISSING {name}")
                    continue
                ratio, size = compare_images(base_path, cur_path, DIFF_DIR / f"{name}.diff.png")
                size_note = "" if size else "（尺寸与基线不一致）"
                if ratio > MAX_DIFF_RATIO:
                    failures.append(f"{name}: 差异 {ratio * 100:.3f}% > {MAX_DIFF_RATIO * 100:.2f}%{size_note}")
                    print(f"  FAIL    {name}  差异 {ratio * 100:.3f}%{size_note}  差异图：{DIFF_DIR / (name + '.diff.png')}")
                else:
                    print(f"  PASS    {name}  差异 {ratio * 100:.3f}%")
        finally:
            await browser.close()
    if update:
        write_manifest(manifest_shots)
        # manifest 的时间不写死，避免每次更新产生无意义 diff
        print(f"视觉基线已更新：{len(manifest_shots)} 张 → {BASELINE_DIR}")
        return 0
    # 对比模式下不覆盖 manifest；仅保留当前结果与失败汇总
    if failures:
        print("\n视觉回归失败：")
        for f in failures:
            print(" -", f)
        return 1
    print(f"\n视觉回归通过：{len(manifest_shots)} 张基线全部在容差内（阈值 {MAX_DIFF_RATIO * 100:.2f}%）")
    return 0


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Badseed 视觉回归基线")
    parser.add_argument("--update", action="store_true", help="把当前截图写入 e2e/visual-baseline/")
    args = parser.parse_args()
    sys.exit(asyncio.run(main(args.update)))