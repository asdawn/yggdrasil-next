#!/usr/bin/env bash
# P6 C0-3：探活的一行入口，给 cron / systemd timer / Windows 计划任务调。
#
# 三条链路按部署事实自动补齐：
#   /healthz     运维口（绑回环时只能本机探，所以 -probe-url 默认 127.0.0.1）
#   TCP          玩家侧明文口（固件与本机冒烟用）
#   TLS          玩家侧加密口（PC 客户端连这个；没握手=玩家一定连不上）
# 连续 -probe-need 次失败才写事故文件/发通知，恢复时补一条 RECOVERED。
#
# 用法：
#   src/deploy/probe.sh                                   # 用下面的默认值
#   RELIQUIA_PUBLIC_ADDR=game.example.com:7789 RELIQUIA_HTTP_USER=ops RELIQUIA_HTTP_PASS=xxx \
#     RELIQUIA_PROBE_WEBHOOK=https://qyapi.weixin.qq.com/... src/deploy/probe.sh
#   src/deploy/probe.sh -show                            # 只打印将执行的命令
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export RELIQUIA_HOME="${RELIQUIA_HOME:-$(cd "$here/../.." && pwd)}"
cd "$RELIQUIA_HOME"

HTTP="${RELIQUIA_HTTP:-127.0.0.1:7778}"
HTTP_USER="${RELIQUIA_HTTP_USER:-}"
HTTP_PASS="${RELIQUIA_HTTP_PASS:-}"
PUBLIC="${RELIQUIA_PUBLIC_ADDR:-}"
TLS_LISTEN="${RELIQUIA_TLS_LISTEN:-0.0.0.0:7789}"
PLAIN="${RELIQUIA_LISTEN:-0.0.0.0:7777}"
STATE="${RELIQUIA_PROBE_STATE:-logs/probe.state.json}"
ALERT="${RELIQUIA_PROBE_ALERT:-logs/probe-alert.log}"
NEED="${RELIQUIA_PROBE_NEED:-3}"
WEBHOOK="${RELIQUIA_PROBE_WEBHOOK:-}"
ADMIN="${RELIQUIA_ADMIN:-}"
SHOW=0
[[ "${1:-}" == "-show" || "${1:-}" == "--show" ]] && SHOW=1

if [[ -z "$ADMIN" ]]; then
  for c in ./builds/server/reliquia-admin /opt/reliquia/builds/server/reliquia-admin; do
    [[ -f "$c" || -f "$c.exe" ]] && { ADMIN="$c"; break; }
  done
fi
if [[ -z "$ADMIN" || ( ! -f "$ADMIN" && ! -f "$ADMIN.exe" ) ]]; then
  echo "找不到 reliquia-admin，先构建：cd src/server && go build -o ../../builds/server/reliquia-admin ./cmd/reliquia-admin" >&2
  exit 2
fi
[[ -f "$ADMIN" ]] || ADMIN="$ADMIN.exe"

# 玩家侧地址：有公告地址就用它（那才是玩家真连的名字），否则退回监听口的端口 + 127.0.0.1
host_port() { local v="$1"; [[ "$v" == *:* ]] && printf '%s' "${v##*:}" || printf '%s' "$v"; }
tls_dial="$PUBLIC"
if [[ -z "$tls_dial" ]]; then
  tls_dial="127.0.0.1:$(host_port "$TLS_LISTEN")"
fi
plain_dial="127.0.0.1:$(host_port "$PLAIN")"
url_host="$HTTP"
case "$HTTP" in
  0.0.0.0:*|\[::\]:*|:*) url_host="127.0.0.1:${HTTP##*:}" ;;
esac

cmd=("$ADMIN" -probe
  -probe-url "http://${url_host}/healthz"
  -probe-dial "$plain_dial"
  -probe-tls-dial "$tls_dial"
  -probe-state "$STATE" -probe-alert "$ALERT" -probe-need "$NEED")
[[ -n "$HTTP_USER" ]] && cmd+=(-probe-user "$HTTP_USER" -probe-pass "$HTTP_PASS")
[[ -n "$WEBHOOK" ]] && cmd+=(-probe-webhook "$WEBHOOK")
[[ "${RELIQUIA_PROBE_CHAT:-0}" == "1" ]] && cmd+=(-probe-chat)

if [[ "$SHOW" == "1" ]]; then
  echo "命令：$(printf '%q ' "${cmd[@]}")"
  echo "说明：/healthz 走 $url_host，玩家侧 TCP 测 $plain_dial，TLS 测 $tls_dial"
  [[ -z "$WEBHOOK" ]] && echo "提示：没配 RELIQUIA_PROBE_WEBHOOK，事故只写 $ALERT（通知通道见决策 D14）"
  exit 0
fi
exec "${cmd[@]}"
