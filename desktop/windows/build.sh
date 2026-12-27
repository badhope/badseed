#!/usr/bin/env bash
# 构建 Badseed Desktop（Windows x64 单 EXE）。可在 Linux/macOS/WSL/Git Bash 中运行。
set -euo pipefail
cd "$(dirname "$0")"

VERSION="$(tr -d '[:space:]' < VERSION)"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo local)"
BUILT_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
OUT="dist/BadseedDesktop-windows-amd64.exe"

mkdir -p dist cmd/badseed-desktop

RSRC="${RSRC:-$(command -v rsrc || true)}"
if [ -z "$RSRC" ]; then
  for cand in "$(go env GOPATH)/bin/rsrc" "$(go env GOPATH)/bin/rsrc.exe"; do
    if [ -x "$cand" ]; then RSRC="$cand"; break; fi
  done
fi
if [ -z "$RSRC" ]; then
  echo "[desktop] 未找到 rsrc，安装 github.com/akavel/rsrc@v0.10.2 ..."
  go install github.com/akavel/rsrc@v0.10.2
  RSRC="$(go env GOPATH)/bin/rsrc"
fi

"$RSRC" -arch amd64 -manifest assets/app.manifest -ico assets/badseed.ico -o cmd/badseed-desktop/rsrc_windows_amd64.syso

echo "[desktop] 运行平台无关单元测试..."
go test ./internal/desktop -count=1

echo "[desktop] 构建 $OUT（v$VERSION / $COMMIT）..."
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -H=windowsgui -X badseed.local/desktop/internal/buildinfo.Version=$VERSION -X badseed.local/desktop/internal/buildinfo.Commit=$COMMIT -X badseed.local/desktop/internal/buildinfo.BuiltAt=$BUILT_AT" \
  -o "$OUT" ./cmd/badseed-desktop

if command -v sha256sum >/dev/null 2>&1; then
  (cd dist && sha256sum BadseedDesktop-windows-amd64.exe > BadseedDesktop-windows-amd64.exe.sha256)
elif command -v shasum >/dev/null 2>&1; then
  (cd dist && shasum -a 256 BadseedDesktop-windows-amd64.exe > BadseedDesktop-windows-amd64.exe.sha256)
fi

ls -lh "$OUT"
file "$OUT" 2>/dev/null || true
cat dist/BadseedDesktop-windows-amd64.exe.sha256 2>/dev/null || true
