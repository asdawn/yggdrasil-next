#!/usr/bin/env bash
# P6 C0-2：按"别人能连"的口径把服务端起起来。
#
# 为什么需要这个脚本而不是让人手敲 flag：换机部署最容易错的四件事都是"看起来起来了"——
#   ① -listen 0.0.0.0 当成"对外地址"抄进公告（玩家连 0.0.0.0 必然失败）
#   ② 只开了明文口，口令与 token 全程裸奔（C0-1 的 TLS 口忘了开）
#   ③ 运维口绑到公网却没配口令（现在会拒绝启动，这里提前把口令要求说清楚）
#   ④ 证书 SAN 里没有玩家连的那个名字（客户端只报"握手失败"，分不清是不受信还是名字不对）
# 所以：默认就是 TLS + 公告地址 + 明文口收回复环，四项都在启动前检查一遍。
#
# 用法（仓库根或任意目录都行，脚本自己找家目录）：
#   src/deploy/run.sh                       # 用下面的默认值
#   RELIQUIA_PUBLIC_ADDR=game.example.com:7789 RELIQUIA_HTTP_PASS=xxx src/deploy/run.sh
#   src/deploy/run.sh -check                # 只打印将要执行的命令与配置体检，不真启动
#   RELIQUIA_UPDATE_URL=https://dl.example.com/reliquia/ src/deploy/run.sh
#                                       # P6 C0-4：下载站目录（tools/release/export.mjs 产出的 build/ 那一坨）
# 追加参数会原样透传给 reliquia-server：src/deploy/run.sh -strict-digest
set -euo pipefail

# ---- 家目录：脚本在 src/deploy/，仓库根是它的上两级 ----
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export RELIQUIA_HOME="${RELIQUIA_HOME:-$(cd "$here/../.." && pwd)}"
cd "$RELIQUIA_HOME"

# ---- 可覆盖项（systemd 用 EnvironmentFile 注入，本机跑直接带前缀）----
# 端口口径：7777 明文（固件/本机冒烟）、7789 TLS（PC 客户端连这个）、7778 运维口。
LISTEN="${RELIQUIA_LISTEN:-0.0.0.0:7777}"
TLS_LISTEN="${RELIQUIA_TLS_LISTEN:-0.0.0.0:7789}"
PUBLIC="${RELIQUIA_PUBLIC_ADDR:-}"
HTTP="${RELIQUIA_HTTP:-127.0.0.1:7778}"
HTTP_USER="${RELIQUIA_HTTP_USER:-}"
HTTP_PASS="${RELIQUIA_HTTP_PASS:-}"
TLS_DIR="${RELIQUIA_TLS_DIR:-server/tls}"
# 证书 SAN 里必须有玩家实际输入客户端的名字。留空则用公告地址的主机名。
CERT_HOSTS="${RELIQUIA_CERT_HOSTS:-}"
MAPS="${RELIQUIA_MAPS:-royalia,grassland,cave,frostvalley,elfwood,tower,sands,wasteland}"  # C2-5 首发 8 图，首项须=royalia（新号出生图）；trial/event_*/secret 赛季锁定不在列
SAVEDB="${RELIQUIA_SAVEDB:-server/savedb}"
STORE="${RELIQUIA_STORE:-json}"
REQUIRE_TLS="${RELIQUIA_REQUIRE_TLS:-0}"   # 1 = 明文口只允许回环（公网正式服建议 1）
GM_ACCOUNTS="${RELIQUIA_GM_ACCOUNTS:-}"    # 非空 = 开 GM 并收成白名单
UPDATE_URL="${RELIQUIA_UPDATE_URL:-}"      # P6 C0-4：下载站目录（build/ 那一坨传上去后的地址），旧包据此拿新包链接
CHECK_ONLY=0
ARGS=()
for a in "$@"; do
  case "$a" in
    -check|--check) CHECK_ONLY=1 ;;
    *) ARGS+=("$a") ;;
  esac
done

exe() { # Windows 下 .exe 后缀（Git Bash 里两个都能跑，按存在的那个来）
  local base="$1"
  [[ -f "$base" ]] && { printf '%s' "$base"; return; }
  [[ -f "$base.exe" ]] && { printf '%s' "$base.exe"; return; }
  printf '%s' "$base"
}
SERVER="$(exe ./builds/server/reliquia-server)"
ADMIN="$(exe ./builds/server/reliquia-admin)"

# ---- 体检：把"看起来起来了"的那四类提前挡掉 ----
problems=()
if [[ ! -x "$SERVER" && ! -f "$SERVER" ]]; then
  problems+=("找不到 $SERVER —— 先构建：cd src/server && go build -ldflags \"-X main.buildVer=$(git describe --tags --always 2>/dev/null || echo dev)\" -o ../../builds/server/reliquia-server ./cmd/reliquia-server")
fi
if [[ -z "$PUBLIC" ]]; then
  # 不公告不算错（本机跑就这样），但对外服一定要设：/stats、welcome、公告文案都靠它。
  problems+=("RELIQUIA_PUBLIC_ADDR 未设置：服务器不会公告对外地址，玩家只能靠你手抄监听口。请写域名或公网 IP:端口，如 game.example.com:7789")
fi
# 运维口令：非回环必须齐（服务端会直接拒绝启动，这里提前把话说清楚）
case "$HTTP" in
  127.0.0.1:*|localhost:*|\[::1\]:*) ;;
  "") ;;
  *)
    if [[ -z "$HTTP_USER" || -z "$HTTP_PASS" ]]; then
      problems+=("运维口 $HTTP 不在回环上，必须同时给 RELIQUIA_HTTP_USER 与 RELIQUIA_HTTP_PASS（否则 reliquia-server 拒绝启动）")
    fi
    ;;
esac
if [[ "$REQUIRE_TLS" == "1" && "$LISTEN" != 127.0.0.1:* && "$LISTEN" != localhost:* ]]; then
  problems+=("RELIQUIA_REQUIRE_TLS=1 时明文口只能绑回环，请把 RELIQUIA_LISTEN 改成 127.0.0.1:7777（外部走 $TLS_LISTEN）")
fi
[[ -d settings/dataspec ]] || problems+=("缺少 settings/dataspec/ 目录（$RELIQUIA_HOME）——RELIQUIA_HOME 指错了？")

# ---- 证书：缺就现签一套本地链（正式域名证书来了直接替换文件即可，客户端不用重钉 CA）----
if [[ ! -f "$TLS_DIR/server.crt" || ! -f "$TLS_DIR/server.key" ]]; then
  want="localhost,127.0.0.1"
  host_only="${PUBLIC%%:*}"
  [[ -n "$host_only" && "$host_only" != "$PUBLIC" ]] && want="$want,$host_only"
  [[ -n "$CERT_HOSTS" ]] && want="$CERT_HOSTS"
  echo "证书不在 $TLS_DIR，本地链现签（SAN=$want）"
  if [[ "$CHECK_ONLY" == "0" ]]; then
    [[ -x "$ADMIN" || -f "$ADMIN" ]] || { echo "找不到 $ADMIN，无法签证书"; exit 1; }
    "$ADMIN" -mkcert -mkcert-host "$want" -mkcert-dir "$TLS_DIR"
  fi
else
  host_only="${PUBLIC%%:*}"
  if [[ -n "$host_only" && "$host_only" != "$PUBLIC" ]] && ! grep -qa "$host_only" "$TLS_DIR/server.crt" 2>/dev/null; then
    # grep 证书文本只能提示"名字没出现"，真正判 SAN 要看客户端报错——这里当预警用，不拦启动。
    echo "⚠ 现有证书里似乎没有 \"$host_only\"（公告地址的主机名）。玩家按此名连会得到 TLS 握手失败；"
    echo "  重签：$ADMIN -mkcert -mkcert-force -mkcert-host \"$host_only,localhost,127.0.0.1\" -mkcert-dir $TLS_DIR"
  fi
fi

cmd=("$SERVER"
  -dataspec settings/dataspec
  -listen "$LISTEN"
  -tls-listen "$TLS_LISTEN"
  -tls-cert "$TLS_DIR/server.crt" -tls-key "$TLS_DIR/server.key"
  -maps "$MAPS"
  -savedb "$SAVEDB" -store "$STORE"
  -lua src/scripts/combat.lua
  -log-dir logs -http "$HTTP")
[[ -n "$PUBLIC" ]] && cmd+=(-public-addr "$PUBLIC")
[[ -n "$HTTP_USER" ]] && cmd+=(-http-user "$HTTP_USER")
[[ -n "$HTTP_PASS" ]] && cmd+=(-http-pass "$HTTP_PASS")
[[ "$REQUIRE_TLS" == "1" ]] && cmd+=(-require-tls)
[[ -n "$GM_ACCOUNTS" ]] && cmd+=(-allow-gm -gm-accounts "$GM_ACCOUNTS")
[[ -n "$UPDATE_URL" ]] && cmd+=(-update-url "$UPDATE_URL")
cmd+=("${ARGS[@]+"${ARGS[@]}"}")

echo "──────── reliquia-server（src/deploy/run.sh）────────"
echo "工作目录 $RELIQUIA_HOME"
echo "命令：$(printf '%q ' "${cmd[@]}")"
if [[ ${#problems[@]} -gt 0 ]]; then
  echo "配置体检没过的项："
  for p in "${problems[@]}"; do echo "  · $p"; done
  echo "（照上面补齐再跑；-public-addr 留空也能起，但对外服一定设）"
fi
echo "玩家侧接法：PC 客户端 --host=${PUBLIC:-$TLS_LISTEN} --tls --tls-ca=<把 $TLS_DIR/ca.crt 发给他>（分发包已带 ca.crt）"
if [[ -z "$UPDATE_URL" ]]; then
  # 不拦启动：新开服没有"旧包"可指，硬拦会让第一次部署的人莫名其妙。
  # 但发过第二版之后这就是必须的——否则玩家只看到"版本过旧"，却没有地方可去。
  echo "提示：没设 RELIQUIA_UPDATE_URL，版本过旧的客户端只会看到弹窗文案、拿不到下载链接。"
  echo "      出盘后把 build/ 传到静态站，再 RELIQUIA_UPDATE_URL=https://dl.example.com/reliquia/ 重启（P6 C0-4）"
fi
# curl 得给一个真能连的地址：0.0.0.0/: 是"绑所有网卡"，不是"连这里"
http_probe="${HTTP#*:}"
http_disp="$HTTP"
case "$HTTP" in
  0.0.0.0:*|\\[::\\]:*|:*) http_disp="127.0.0.1:$http_probe" ;;
esac
echo "运维侧接法：curl -u '${HTTP_USER:-<用户>}'${HTTP_PASS:+:'$HTTP_PASS'} http://${http_disp}/healthz"
echo "防火墙要放行的端口见 docs/deploy/README.md §2"
echo "──────────────────────────────────────────"
if [[ "$CHECK_ONLY" == "1" ]]; then
  if [[ ${#problems[@]} -gt 0 ]]; then
    echo "-check：以上 $(( ${#problems[@]} )) 项没补齐，不启动"
    exit 1
  fi
  echo "-check：配置体检通过，未启动"
  exit 0
fi
exec "${cmd[@]}"
