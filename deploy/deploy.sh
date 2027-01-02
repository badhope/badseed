#!/usr/bin/env bash
# Badseed 一键构建、发布、健康检查与自动回滚。
# 用法：DEPLOY_HOST=root@your-server DEPLOY_DIR=/opt/badseed-v2 deploy/deploy.sh
# 说明：脚本通过 SSH 发布，需提前配置免密登录；不会保存任何服务器地址或密钥。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
HOST="${DEPLOY_HOST:?请设置 DEPLOY_HOST，例如 root@your-server}"
REMOTE="${DEPLOY_DIR:-/opt/badseed-v2}"
SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=12 -o ControlPath=/tmp/bs2ssh.sock -o ControlMaster=auto -o ControlPersist=15m)
[ -n "${DEPLOY_PROXY_JUMP:-}" ] && SSH_OPTS+=(-J "$DEPLOY_PROXY_JUMP")

ssh_run() {
  local cmd="$1" i
  for i in 1 2 3 4 5 6; do
    ssh "${SSH_OPTS[@]}" "$HOST" "$cmd" && return 0
    echo "[deploy] ssh 失败，重试 $i/6…" >&2
    sleep 8
  done
  return 1
}
scp_run() {
  local src="$1" dst="$2" i
  for i in 1 2 3 4 5 6; do
    scp -o BatchMode=yes -o ConnectTimeout=12 -o ControlPath=/tmp/bs2ssh.sock ${DEPLOY_PROXY_JUMP:+-J "$DEPLOY_PROXY_JUMP"} "$src" "$HOST:$dst" && return 0
    echo "[deploy] scp 失败，重试 $i/6…" >&2
    sleep 8
  done
  return 1
}

VERSION="$(grep -o 'const Version = "[^"]*"' "$ROOT/server/internal/version/version.go" | head -1 | cut -d'"' -f2)"
[ -n "$VERSION" ] || { echo "无法读取版本号" >&2; exit 1; }
echo "[deploy] 版本 v$VERSION"

echo "[deploy] 构建前端…"
(cd "$ROOT/web" && npm run build >/dev/null)
echo "[deploy] 构建离线文档站…"
python3 "$ROOT/deploy/build_docs_site.py" --out "$ROOT/docs-site" --clean >/dev/null
echo "[deploy] 构建 Linux 二进制…"
mkdir -p "$ROOT/.local/release"
rm -rf "$ROOT/.local/release"/*
(cd "$ROOT/server" && CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -trimpath -tags "netgo,osusergo" -ldflags="-s -w -linkmode external -extldflags '-static'" -o "$ROOT/.local/release/badseed" ./cmd/badseed && CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -trimpath -tags "netgo,osusergo" -ldflags="-s -w -linkmode external -extldflags '-static'" -o "$ROOT/.local/release/badseed-cli" ./cmd/badseed-cli && CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -trimpath -tags "netgo,osusergo" -ldflags="-s -w -linkmode external -extldflags '-static'" -o "$ROOT/.local/release/badseed-ops" ./cmd/badseed-ops)
mkdir -p "$ROOT/.local/release/web"
cp -r "$ROOT/web/dist/." "$ROOT/.local/release/web/"
mkdir -p "$ROOT/.local/release/docs-site"
cp -r "$ROOT/docs-site/." "$ROOT/.local/release/docs-site/"
# 文档生成/抽取小服务与 Go 主服务同源发布：此前 deploy.sh 只更新 Go/前端，生产 server.py 会停留旧版本。
mkdir -p "$ROOT/.local/release/docs_service"
cp "$ROOT/docs_service/server.py" "$ROOT/.local/release/docs_service/server.py"
cp "$ROOT/docs_service/requirements.txt" "$ROOT/.local/release/docs_service/requirements.txt"
# 发布包校验和：远端解包前校验，发布目录保留 SHA256SUMS 便于事后核验。
(cd "$ROOT/.local/release" && sha256sum badseed badseed-cli badseed-ops web/index.html docs-site/index.html docs_service/server.py docs_service/requirements.txt > SHA256SUMS)
tar -C "$ROOT/.local/release" -czf "$ROOT/.local/release.tgz" badseed badseed-cli badseed-ops web docs-site docs_service SHA256SUMS
PKG_HASH="$(sha256sum "$ROOT/.local/release.tgz" | awk '{print $1}')"
printf '%s  bsv2pkg.tgz\n' "$PKG_HASH" > "$ROOT/.local/release.tgz.sha256"
echo "[deploy] 发布包 sha256=$PKG_HASH"
scp_run "$ROOT/.local/release.tgz" "/tmp/bsv2pkg.tgz"
scp_run "$ROOT/.local/release.tgz.sha256" "/tmp/bsv2pkg.tgz.sha256"

# 远端发布脚本先落到本地临时文件，再通过 stdin 每次重试完整送入：
# 直接把 here-doc 挂在 ssh 命令上时，首次连接失败会耗掉 stdin，重试的空脚本会误报成功。
REMOTE_SCRIPT="$(mktemp)"
trap 'rm -f "$REMOTE_SCRIPT"' EXIT
cat > "$REMOTE_SCRIPT" <<'REMOTE'
set -euo pipefail
export EXPECT REMOTE
# 工作区命令/插件/LSP 依赖 bubblewrap 做文件系统与密钥隔离，白名单代理模式依赖 socat 做沙箱内 TCP↔Unix 转发；缺失时尽力补装一次。
if { ! command -v bwrap >/dev/null 2>&1 || ! command -v socat >/dev/null 2>&1; } && command -v apt-get >/dev/null 2>&1; then
  DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 || true
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq bubblewrap socat >/dev/null 2>&1 || echo "[deploy] bubblewrap/socat 安装失败，将沿用降级沙箱或禁用白名单模式" >&2
fi
TS="$(date +%Y%m%d-%H%M%S)"
REL="$REMOTE/releases/$TS"
mkdir -p "$REL"
# 保存当前线上版本用于自动回滚
if [ -f "$REMOTE/badseed" ]; then
  PREV_PATHS="badseed badseed-cli badseed-ops web"
  [ -d "$REMOTE/docs-site" ] && PREV_PATHS="$PREV_PATHS docs-site"
  tar -C "$REMOTE" -czf "$REL/prev.tgz" $PREV_PATHS
fi
if [ -f "$REMOTE/server.py" ]; then
  cp -a "$REMOTE/server.py" "$REL/prev-server.py"
fi
(cd /tmp && sha256sum -c bsv2pkg.tgz.sha256)
rm -rf /tmp/bsv2x && mkdir -p /tmp/bsv2x && tar -C /tmp/bsv2x -xzf /tmp/bsv2pkg.tgz
(cd /tmp/bsv2x && sha256sum -c SHA256SUMS)
systemctl stop badseed-v2
install -m755 /tmp/bsv2x/badseed "$REMOTE/badseed"
# 保留历史带哈希的静态资源：手机上打开的旧页面/添加到主屏幕的 PWA 可能跨越多次发布，
# 切到专项、工作区、工具或某个对话时才按需加载旧分块。只留上一版会让跨 2 次发布的旧页直接 404。
# 保留 45 天内（最多 1200 个文件，约 50 个构建）的历史资源，按最后修改时间淘汰最旧的；资源带哈希，不会被新版本覆盖污染。
rm -rf /tmp/bsv2assets && mkdir -p /tmp/bsv2assets
if [ -d "$REMOTE/web/assets" ]; then
  cp -a "$REMOTE/web/assets/." /tmp/bsv2assets/ 2>/dev/null || true
fi
(cd /tmp/bsv2x/web/assets && ls -1) > /tmp/bsv2newassets.txt
rm -rf "$REMOTE/web"/* && cp -r /tmp/bsv2x/web/* "$REMOTE/web/"
mkdir -p "$REMOTE/web/assets"
if [ -d /tmp/bsv2assets ]; then cp -an /tmp/bsv2assets/. "$REMOTE/web/assets/" 2>/dev/null || true; fi
# 清理超过 45 天的旧资源，并在文件过多时按时间从旧到新回收，避免体积无限增长。
find "$REMOTE/web/assets" -maxdepth 1 -type f -mtime +45 -delete 2>/dev/null || true
if [ "$(find "$REMOTE/web/assets" -maxdepth 1 -type f | wc -l)" -gt 1200 ]; then
  find "$REMOTE/web/assets" -maxdepth 1 -type f -printf '%T@ %p\n' | sort -n | head -n "$(( $(find "$REMOTE/web/assets" -maxdepth 1 -type f | wc -l) - 1200 ))" | cut -d' ' -f2- | xargs -r rm -f
fi
cp /tmp/bsv2newassets.txt "$REMOTE/web/build-assets.txt"
# 离线文档站与站点代码同源发布；/docs/ 由 Nginx 从 $REMOTE/docs-site 直接提供。
rm -rf "$REMOTE/docs-site" && cp -r /tmp/bsv2x/docs-site "$REMOTE/docs-site"
install -m755 /tmp/bsv2x/badseed-cli "$REMOTE/badseed-cli"
install -m755 /tmp/bsv2x/badseed-ops "$REMOTE/badseed-ops"
ln -sfn "$REMOTE/badseed-cli" /usr/local/bin/badseed-cli
ln -sfn "$REMOTE/badseed-ops" /usr/local/bin/badseed-ops
chown -R bsv2:bsv2 "$REMOTE/badseed" "$REMOTE/badseed-cli" "$REMOTE/badseed-ops" "$REMOTE/web" "$REMOTE/docs-site"
# 生产开启严格沙箱：bubblewrap 不可用时拒绝子进程命令，而不是静默降级为无隔离执行。
mkdir -p /etc/systemd/system/badseed-v2.service.d
cat > /etc/systemd/system/badseed-v2.service.d/sandbox-strict.conf <<'UNIT'
[Service]
Environment=BS_SANDBOX_STRICT=1
UNIT
# cgroup v2 委派：把服务主进程放进 app 子组，父组因此没有内部进程，可启用 cpu/memory/pids 控制器并创建任务级 cgroup。
cat > /etc/systemd/system/badseed-v2.service.d/sandbox-resources.conf <<'UNIT'
[Service]
Delegate=yes
DelegateSubgroup=app
UNIT
# 清理早期手工测试用的重复 drop-in，统一由仓库维护的 sandbox-resources.conf 管理。
rm -f /etc/systemd/system/badseed-v2.service.d/cgroup-delegate.conf
systemctl daemon-reload
systemctl start badseed-v2
OK=0
for i in $(seq 1 15); do
  sleep 1
  H="$(curl -fsS http://127.0.0.1:4400/api/health 2>/dev/null || true)"
  if echo "$H" | grep -q "\"version\":\"$EXPECT\"" && echo "$H" | grep -q '"sandbox":"bwrap' && echo "$H" | grep -q '"resources":{"available":true'; then OK=1; break; fi
done
if [ "$OK" != "1" ]; then
  echo "[deploy] 健康检查失败，自动回滚…" >&2
  if [ -f "$REL/prev.tgz" ]; then
    systemctl stop badseed-v2 || true
    tar -xzf "$REL/prev.tgz" -C "$REMOTE"
    ln -sfn "$REMOTE/badseed-cli" /usr/local/bin/badseed-cli
    ln -sfn "$REMOTE/badseed-ops" /usr/local/bin/badseed-ops
    chown -R bsv2:bsv2 "$REMOTE/badseed" "$REMOTE/badseed-cli" "$REMOTE/badseed-ops" "$REMOTE/web" "$REMOTE/docs-site"
    systemctl start badseed-v2 || true
  fi
  exit 1
fi
ln -sfn "$REL" "$REMOTE/releases/latest"
# 同步文档服务 server.py 到生产（仅更新已安装 docs 服务的实例），并验证 /health；失败时恢复旧文件。
if [ -f "$REMOTE/server.py" ] && [ -f /tmp/bsv2x/docs_service/server.py ]; then
  # 文档服务依赖通过 requirements.txt 与代码同源发布：缺依赖时安装一次，安装失败由健康检查回滚旧 server.py。
  if [ -x "$REMOTE/venv/bin/pip" ] && [ -f /tmp/bsv2x/docs_service/requirements.txt ]; then
    if ! "$REMOTE/venv/bin/python" -c "import mistune, docx, pptx, openpyxl, reportlab, pymupdf" >/dev/null 2>&1; then
      "$REMOTE/venv/bin/pip" install --quiet --disable-pip-version-check --no-input -r /tmp/bsv2x/docs_service/requirements.txt || echo "[deploy] 警告：文档服务依赖安装失败，将回滚旧 server.py" >&2
    fi
  fi
  install -m644 -o bsv2 -g bsv2 /tmp/bsv2x/docs_service/server.py "$REMOTE/server.py"
  install -m644 -o bsv2 -g bsv2 /tmp/bsv2x/docs_service/requirements.txt "$REMOTE/requirements.txt"
  if systemctl cat badseed-docs.service >/dev/null 2>&1; then
    systemctl restart badseed-docs || true
    DOC_OK=0
    for i in $(seq 1 12); do
      sleep 1
      if curl -fsS http://127.0.0.1:4501/health 2>/dev/null | grep -q '"ok":true'; then DOC_OK=1; break; fi
    done
    if [ "$DOC_OK" != "1" ]; then
      echo "[deploy] 警告：badseed-docs 健康检查失败，恢复旧 server.py" >&2
      if [ -f "$REL/prev-server.py" ]; then
        install -m644 -o bsv2 -g bsv2 "$REL/prev-server.py" "$REMOTE/server.py"
      fi
      systemctl restart badseed-docs || true
    else
      echo "[deploy] 文档服务已同步并通过健康检查"
    fi
  fi
fi
# 发布目录校验和按实际安装路径生成，便于在部署目录直接执行 sha256sum -c releases/latest/SHA256SUMS。
( cd "$REMOTE"
  MANIFEST_FILES="badseed badseed-cli badseed-ops web/index.html docs-site/index.html"
  [ -f server.py ] && MANIFEST_FILES="$MANIFEST_FILES server.py"
  [ -f requirements.txt ] && MANIFEST_FILES="$MANIFEST_FILES requirements.txt"
  # shellcheck disable=SC2086
  sha256sum $MANIFEST_FILES > "$REL/SHA256SUMS"
)
# 上线成功后清理旧回滚包；只保留当前最新发布目录。
rm -f "$REL/prev.tgz" "$REL/prev-server.py"
ls -1dt "$REMOTE"/releases/2* 2>/dev/null | tail -n +2 | xargs -r rm -rf
rm -rf /tmp/bsv2x /tmp/bsv2pkg.tgz /tmp/bsv2pkg.tgz.sha256 /tmp/bsv2assets /tmp/bsv2newassets.txt
echo "[deploy] 已上线 v$EXPECT，发布包：$REL"
curl -fsS http://127.0.0.1:4400/api/health
REMOTE
ssh_script_run() {
  local i
  for i in 1 2 3 4 5 6; do
    ssh "${SSH_OPTS[@]}" "$HOST" "REMOTE='$REMOTE' EXPECT='$VERSION' bash -s" < "$REMOTE_SCRIPT" && return 0
    echo "[deploy] 远端发布脚本失败，重试 $i/6…" >&2
    sleep 8
  done
  return 1
}
ssh_script_run
rm -rf "$ROOT/.local/release" "$ROOT/.local/release.tgz" "$ROOT/.local/release.tgz.sha256"
echo "[deploy] 完成"
