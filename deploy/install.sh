#!/usr/bin/env bash
# Badseed 一键本机部署：systemd 宿主安装、Docker Compose 或仅构建文档站。
# 用法：
#   sudo bash deploy/install.sh systemd [--domain example.com] [--with-nginx] [--skip-build]
#   bash deploy/install.sh docker
#   bash deploy/install.sh docs
# 说明：脚本不包含任何服务器地址或密钥；首次安装会生成随机的 /etc/badseed-v2/badseed.env。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MODE="${1:-}"
shift || true
if [ -z "$MODE" ] || [ "$MODE" = "-h" ] || [ "$MODE" = "--help" ]; then
  sed -n '2,7p' "$0" | sed 's/^# \{0,1\}//'
  exit 0
fi

DOMAIN=""
WITH_NGINX=0
SKIP_BUILD=0
while [ $# -gt 0 ]; do
  case "$1" in
    --domain) DOMAIN="${2:-}"; shift 2 ;;
    --with-nginx) WITH_NGINX=1; shift ;;
    --skip-build) SKIP_BUILD=1; shift ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done

log() { printf '[install] %s\n' "$*"; }
need_root() {
  if [ "$(id -u)" -ne 0 ]; then
    echo "该模式需要 root：请用 sudo bash deploy/install.sh ..." >&2
    exit 1
  fi
}

build_docs() {
  python3 "$ROOT/deploy/build_docs_site.py" --out "$ROOT/docs-site" --clean
}

build_docs_optional() {
  if python3 -c 'import markdown' >/dev/null 2>&1; then
    build_docs
  else
    log "未安装 Python markdown 包，跳过离线文档站构建（需要时执行 pip install markdown 后重跑）"
  fi
}

if [ "$MODE" = "docs" ]; then
  build_docs
  log "文档站已生成到 $ROOT/docs-site"
  exit 0
fi

if [ "$MODE" = "docker" ]; then
  command -v docker >/dev/null 2>&1 || { echo "未找到 docker，请先安装 Docker Engine 与 compose 插件" >&2; exit 1; }
  docker compose version >/dev/null 2>&1 || { echo "未找到 docker compose 插件" >&2; exit 1; }
  ENV_FILE="$ROOT/deploy/.env"
  if [ ! -f "$ENV_FILE" ]; then
    cp "$ROOT/deploy/.env.example" "$ENV_FILE"
    SECRET="$(openssl rand -hex 32 2>/dev/null || head -c 48 /dev/urandom | base64 | tr -d '\n/+=' | cut -c1-48)"
    sed -i "s/^BS_SECRET=.*/BS_SECRET=$SECRET/" "$ENV_FILE"
    log "已生成 deploy/.env（请按需修改 BS_PUBLIC_URL / 模型通道后重新执行）"
  fi
  build_docs_optional
  docker compose -f "$ROOT/deploy/docker-compose.yml" --env-file "$ENV_FILE" up -d --build
  log "Docker 部署完成；主服务仅监听 127.0.0.1:4400，请在前方配置 HTTPS 反向代理"
  exit 0
fi

if [ "$MODE" != "systemd" ]; then
  echo "未知模式：$MODE（可选 systemd / docker / docs）" >&2
  exit 2
fi
need_root
command -v systemctl >/dev/null 2>&1 || { echo "未找到 systemctl，当前系统不支持 systemd 模式" >&2; exit 1; }

PREFIX="${BADSEED_PREFIX:-/opt/badseed-v2}"
DATA_DIR="${BADSEED_DATA_DIR:-/var/lib/badseed}"
ETC_DIR="/etc/badseed-v2"
SERVICE_USER="bsv2"

# 运行期需要 bubblewrap、socat 与 Python venv（严格沙箱 / 白名单代理 / 文档服务）；缺失时尽力用系统包管理器安装。
if ! command -v bwrap >/dev/null 2>&1 || ! command -v socat >/dev/null 2>&1 || ! python3 -m venv --help >/dev/null 2>&1; then
  if command -v apt-get >/dev/null 2>&1; then
    DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 || true
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq bubblewrap socat python3-venv >/dev/null 2>&1 || log "bubblewrap / socat / python3-venv 安装失败，请按提示手动补齐"
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y -q bubblewrap socat python3 >/dev/null 2>&1 || log "bubblewrap / socat / python3 安装失败，请按提示手动补齐"
  else
    log "未识别包管理器，请自行确认已安装 bubblewrap、socat 与 python3-venv"
  fi
fi
command -v python3 >/dev/null 2>&1 || { echo "缺少 python3：文档生成/抽取服务需要 Python 3.12+" >&2; exit 1; }
if ! python3 -m venv --help >/dev/null 2>&1; then
  echo "缺少 python3-venv：请安装后重试（Debian/Ubuntu: apt-get install python3-venv）" >&2
  exit 1
fi

if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
  useradd --system --home-dir "$PREFIX" --shell /usr/sbin/nologin "$SERVICE_USER"
fi
mkdir -p "$PREFIX/web" "$DATA_DIR" "$ETC_DIR"
chown -R "$SERVICE_USER:$SERVICE_USER" "$PREFIX" "$DATA_DIR"

BIN_SRC="$PREFIX/badseed"
if [ "$SKIP_BUILD" = "0" ]; then
  log "构建前端与 Go 二进制…"
  (cd "$ROOT/web" && { [ -d node_modules ] || npm ci --no-audit --no-fund || npm install --no-audit --no-fund; } && npm run build >/dev/null)
  BUILD_DIR="$(mktemp -d)"
  trap 'rm -rf "$BUILD_DIR"' EXIT
  (cd "$ROOT/server" && CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o "$BUILD_DIR/badseed" ./cmd/badseed)
  install -m755 "$BUILD_DIR/badseed" "$PREFIX/badseed"
  rm -rf "$PREFIX/web"/* && cp -r "$ROOT/web/dist/." "$PREFIX/web/"
  chown -R "$SERVICE_USER:$SERVICE_USER" "$PREFIX/web"
elif [ ! -x "$BIN_SRC" ]; then
  echo "--skip-build 需要 $BIN_SRC 已存在且可执行" >&2
  exit 1
fi

ENV_FILE="$ETC_DIR/badseed.env"
if [ ! -f "$ENV_FILE" ]; then
  SECRET="$(openssl rand -hex 32 2>/dev/null || head -c 48 /dev/urandom | base64 | tr -d '\n/+=' | cut -c1-48)"
  PUBLIC_URL="http://localhost:4400"
  if [ -n "$DOMAIN" ]; then PUBLIC_URL="https://$DOMAIN"; fi
  cat > "$ENV_FILE" <<ENV
# Badseed 运行配置；由 deploy/install.sh 首次生成，请按需补充模型通道与邮件配置。
BS_DEV=0
BS_ADDR=127.0.0.1:4400
BS_DATA_DIR=$DATA_DIR
BS_WEB_DIR=$PREFIX/web
BS_PUBLIC_URL=$PUBLIC_URL
BS_SECRET=$SECRET
BS_FREE_DAILY=20
BS_MEMORY_AUTO=1
BS_MAX_UPLOAD_MB=20
BS_SANDBOX_STRICT=1
BS_DOCS_URL=http://127.0.0.1:4501
ENV
  chmod 640 "$ENV_FILE"
  chown root:"$SERVICE_USER" "$ENV_FILE"
  log "已生成 $ENV_FILE"
fi

# 文档生成/抽取服务与主服务同机安装：复制 server.py 与锁版本依赖到独立 venv。
install -m644 "$ROOT/docs_service/server.py" "$PREFIX/server.py"
install -m644 "$ROOT/docs_service/requirements.txt" "$PREFIX/requirements.txt"
if [ ! -x "$PREFIX/venv/bin/python" ]; then
  python3 -m venv "$PREFIX/venv"
fi
log "安装文档服务依赖…"
"$PREFIX/venv/bin/pip" install --quiet --disable-pip-version-check --no-input -r "$PREFIX/requirements.txt"
chown -R "$SERVICE_USER:$SERVICE_USER" "$PREFIX"

# 用实际部署前缀/数据目录渲染 systemd 单元，支持 BADSEED_PREFIX / BADSEED_DATA_DIR 覆盖。
sed -e "s#/opt/badseed-v2#$PREFIX#g" -e "s#/var/lib/badseed#$DATA_DIR#g" "$ROOT/deploy/badseed-v2.service" > /etc/systemd/system/badseed-v2.service
sed -e "s#/opt/badseed-v2#$PREFIX#g" "$ROOT/deploy/badseed-docs.service" > /etc/systemd/system/badseed-docs.service
systemctl daemon-reload
systemctl enable --now badseed-docs
systemctl enable --now badseed-v2

build_docs_optional
if [ -d "$ROOT/docs-site" ]; then
  rm -rf "$PREFIX/docs-site" && cp -r "$ROOT/docs-site" "$PREFIX/docs-site"
  chown -R "$SERVICE_USER:$SERVICE_USER" "$PREFIX/docs-site"
fi

if [ "$WITH_NGINX" = "1" ]; then
  command -v nginx >/dev/null 2>&1 || { echo "未找到 nginx，请先安装或去掉 --with-nginx" >&2; exit 1; }
  [ -n "$DOMAIN" ] || { echo "--with-nginx 需要同时提供 --domain" >&2; exit 1; }
  if [ ! -d "/etc/nginx/ssl/$DOMAIN" ]; then
    log "未找到 /etc/nginx/ssl/$DOMAIN/fullchain.pem 与 privkey.pem；请先放置证书（例如 certbot）后再加载 nginx 配置"
  fi
  sed -e "s/badseed\.example\.com/$DOMAIN/g" -e "s#/opt/badseed-v2#$PREFIX#g" "$ROOT/deploy/nginx.badseed.conf" > /etc/nginx/conf.d/badseed.conf
  if nginx -t >/dev/null 2>&1; then
    systemctl reload nginx
    log "nginx 配置已加载：https://$DOMAIN"
  else
    log "nginx -t 未通过，请检查 /etc/nginx/conf.d/badseed.conf 与证书路径"
    nginx -t || true
  fi
fi

log "systemd 部署完成：$PREFIX（服务名 badseed-v2 / badseed-docs，数据目录 $DATA_DIR）"
log "健康检查：curl -fsS http://127.0.0.1:4400/api/health"
