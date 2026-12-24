#!/usr/bin/env bash
# 回滚到上一个线上版本（恢复最近一次发布包保存的 prev.tgz）。
set -euo pipefail
HOST="${DEPLOY_HOST:?请设置 DEPLOY_HOST，例如 root@your-server}"
REMOTE="${DEPLOY_DIR:-/opt/badseed-v2}"
SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=12 -o ControlPath=/tmp/bs2ssh.sock -o ControlMaster=auto -o ControlPersist=15m)
ssh_run() {
  local cmd="$1" i
  for i in 1 2 3 4 5 6; do
    ssh "${SSH_OPTS[@]}" "$HOST" "$cmd" && return 0
    echo "[rollback] ssh 失败，重试 $i/6…" >&2
    sleep 8
  done
  return 1
}
ssh_run "REMOTE='$REMOTE' bash -s" <<'REMOTE'
set -euo pipefail
REL="$(readlink -f "$REMOTE/releases/latest" 2>/dev/null || true)"
if [ -z "$REL" ] || [ ! -f "$REL/prev.tgz" ]; then
  echo "[rollback] 找不到可回滚的备份（releases/latest/prev.tgz）" >&2
  exit 1
fi
systemctl stop badseed-v2
tar -xzf "$REL/prev.tgz" -C "$REMOTE"
chown -R bsv2:bsv2 "$REMOTE/badseed" "$REMOTE/web"
systemctl start badseed-v2
sleep 2
systemctl is-active badseed-v2
curl -fsS http://127.0.0.1:4400/api/health
echo
echo "[rollback] 已回滚到 $REL/prev.tgz"
REMOTE
