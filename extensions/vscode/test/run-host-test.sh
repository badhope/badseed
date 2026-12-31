#!/usr/bin/env bash
# 在真实 VSCode 扩展宿主内运行扩展测试。
# 用法：bash test/run-host-test.sh [代码目录]
# VSCODE_BIN 可指定已解压的 VS Code 可执行文件；否则使用 /tmp/vscode/code，再不行尝试 PATH 中的 code。
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
EXT="$(cd "$HERE/.." && pwd)"
CODE_BIN="${VSCODE_BIN:-/tmp/vscode/code}"
if [ ! -x "$CODE_BIN" ]; then
  CODE_BIN="$(command -v code || true)"
fi
[ -n "$CODE_BIN" ] && [ -x "$CODE_BIN" ] || { echo "未找到 VS Code 可执行文件，请设置 VSCODE_BIN 或先解压 VS Code 到 /tmp/vscode" >&2; exit 1; }
RUN_DIR="$(mktemp -d)"
trap 'rm -rf "$RUN_DIR"' EXIT
# 扩展宿主接收 --extensionTestsPath 指向的模块并调用其 run()。
set +e
if command -v xvfb-run >/dev/null 2>&1; then
  xvfb-run -a "$CODE_BIN" --no-sandbox --disable-gpu --disable-updates --skip-welcome --skip-release-notes --disable-workspace-trust \
    --password-store=basic --user-data-dir "$RUN_DIR/user" --extensions-dir "$RUN_DIR/ext" \
    --extensionDevelopmentPath "$EXT" --extensionTestsPath "$HERE/host-suite.js" 2>&1 | tee "$RUN_DIR/out.log"
  STATUS=${PIPESTATUS[0]}
else
  "$CODE_BIN" --no-sandbox --disable-gpu --disable-updates --skip-welcome --skip-release-notes --disable-workspace-trust \
    --password-store=basic --user-data-dir "$RUN_DIR/user" --extensions-dir "$RUN_DIR/ext" \
    --extensionDevelopmentPath "$EXT" --extensionTestsPath "$HERE/host-suite.js" 2>&1 | tee "$RUN_DIR/out.log"
  STATUS=${PIPESTATUS[0]}
fi
set -e
grep -q '\[host-test\] VSCode extension host OK' "$RUN_DIR/out.log" || STATUS=1
exit "$STATUS"
