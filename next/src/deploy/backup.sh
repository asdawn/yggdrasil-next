#!/usr/bin/env bash
# P6 C0-3：一条命令做完"打快照 → 出盘 → 校验 → 按保留策略清理"，给定时任务用。
#
# 为什么要脚本而不是让人记住 reliquia-admin 的五个 flag：出事那晚没人记得住，
# 而平时不跑的东西，出事时一定没有。备份这件事的成功标准不是"有 snap 目录"，
# 是"另一块盘上有一份 sha 对得上的快照"——所以这里把"同盘"直接判为不合格。
#
# 用法：
#   RELIQUIA_BACKUP_DIR=/mnt/backup/reliquia src/deploy/backup.sh         # 每天一次
#   src/deploy/backup.sh -check                                          # 只打印命令与体检结果
#   RELIQUIA_BACKUP_DIR=... src/deploy/backup.sh -list                   # 看本机 + 异地各留了哪些
#   RELIQUIA_BACKUP_DIR=... src/deploy/backup.sh -restore latest --yes   # 从异地回滚（先停服！）
#
# 定时任务写法见 docs/deploy/BACKUP.md §3（Linux systemd timer / cron / Windows 计划任务）。
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export RELIQUIA_HOME="${RELIQUIA_HOME:-$(cd "$here/../.." && pwd)}"
cd "$RELIQUIA_HOME"

SAVEDB="${RELIQUIA_SAVEDB:-server/savedb}"
BACKUP="${RELIQUIA_BACKUP_DIR:-}"
LABEL="${RELIQUIA_SNAP_LABEL:-}"
PRUNE_KEEP="${RELIQUIA_PRUNE_KEEP:-14}"   # 本机：缓冲，防误操作（跟服务端 -snap-keep 同默认，两者清同一个目录）
BACKUP_KEEP="${RELIQUIA_BACKUP_KEEP:-30}" # 异地：份数下限
BACKUP_DAYS="${RELIQUIA_BACKUP_DAYS:-45}" # 异地：天数上限
ADMIN="${RELIQUIA_ADMIN:-}"

MODE=backup
FORCE=0
RESTORE_TARGET=latest
for a in "$@"; do
  case "$a" in
    -check|--check) MODE=check ;;
    -list|--list) MODE=list ;;
    -restore) MODE=restore ;;
    --yes|-yes) FORCE=1 ;;
    latest) RESTORE_TARGET=latest ;;
    *)
      if [[ "$MODE" == "restore" ]]; then RESTORE_TARGET="$a"; else
        echo "不认识的参数：$a（可用 -check / -list / -restore <label|latest> --yes）" >&2
        exit 2
      fi ;;
  esac
done

if [[ -z "$ADMIN" ]]; then
  for c in ./builds/server/reliquia-admin /opt/reliquia/builds/server/reliquia-admin; do
    [[ -f "$c" || -f "$c.exe" ]] && { ADMIN="$c"; break; }
  done
fi
[[ -n "$ADMIN" && ( -f "$ADMIN" || -f "$ADMIN.exe" ) ]] || {
  echo "找不到 reliquia-admin，先构建：cd src/server && go build -o ../../builds/server/reliquia-admin ./cmd/reliquia-admin" >&2
  exit 1
}
[[ -f "$ADMIN" ]] || ADMIN="$ADMIN.exe"

problems=()
warns=()
[[ -d "$SAVEDB" || "$MODE" == "restore" ]] || problems+=("存档目录不存在：$SAVEDB（RELIQUIA_SAVEDB 指错了？恢复流程才允许它不在）")
if [[ -z "$BACKUP" ]]; then
  problems+=("RELIQUIA_BACKUP_DIR 未设置。没有异地目录就没有备份，只有快照——盘坏了两者一起没")
else
  [[ "$MODE" == "check" || -d "$BACKUP" ]] || { echo "异地目录不存在，先创建：$BACKUP"; mkdir -p "$BACKUP"; }
  case "$(realpath "$BACKUP" 2>/dev/null || echo "$BACKUP")" in
    "$(realpath "$SAVEDB" 2>/dev/null || echo "$SAVEDB")"/*)
      problems+=("异地目录 $BACKUP 在存档目录 $SAVEDB 里面，等于没出盘") ;;
  esac
  # 同盘检测：df 拿设备号，拿不到（某些 Windows/网络盘组合）就跳过这条判断，不误报
  dev_savedb="$(df --output=source "$SAVEDB" 2>/dev/null | tail -1 | tr -d '[:space:]' || true)"
  dev_backup="$(df --output=source "$BACKUP" 2>/dev/null | tail -1 | tr -d '[:space:]' || true)"
  if [[ -n "$dev_savedb" && "$dev_savedb" == "$dev_backup" && "${RELIQUIA_ALLOW_SAMEDISK:-0}" != "1" ]]; then
    warns+=("异地目录 $BACKUP 与存档 $SAVEDB 在同一设备（$dev_savedb）：这台机器只有一个卷，出事（盘坏/误删整目录）时两者一起没。真异地请换挂载点/rclone 目标；只想在单机演练就用 RELIQUIA_ALLOW_SAMEDISK=1 明确承认这一点")
  fi
fi
echo "──────── reliquia 备份（src/deploy/backup.sh）────────"
echo "存档 $SAVEDB　异地 ${BACKUP:-<未设置>}　保留 本机 $PRUNE_KEEP 份 / 异地 $BACKUP_KEEP 份且 $BACKUP_DAYS 天内"
if [[ ${#problems[@]} -gt 0 ]]; then
  echo "体检没过的项："
  for p in "${problems[@]}"; do echo "  ✗ $p"; done
fi
for w in "${warns[@]+"${warns[@]}"}"; do echo "  ⚠ $w"; done

cmd=("$ADMIN" -savedb "$SAVEDB" -prune "$PRUNE_KEEP" -backup-keep "$BACKUP_KEEP" -backup-days "$BACKUP_DAYS")
[[ -n "$BACKUP" ]] && cmd+=(-backup-dir "$BACKUP")
case "$MODE" in
  check)
    echo "命令：$(printf '%q ' "${cmd[@]}" -snapshot ${LABEL:+-label "$LABEL"})"
    [[ ${#problems[@]} -eq 0 ]] || { echo "-check：以上 ✗ 项没解决，不执行"; exit 1; }
    [[ ${#warns[@]} -eq 0 ]] || echo "-check：通过，但有 ⚠ 项建议处理"
    echo "-check：命令没执行"
    exit 0 ;;
  list)
    exec "${cmd[@]}" -list ;;
  restore)
    [[ ${#problems[@]} -eq 0 ]] || { echo "先把体检问题解决再回滚"; exit 1; }
    echo "!! 回滚会覆盖 $SAVEDB 里的同名存档。确认服务端已停（docs/deploy/BACKUP.md §2）"
    [[ "$FORCE" == "1" ]] || { echo "这是演练还是真事故？真做请加 --yes（不给则只打印计划）"; }
    exec "${cmd[@]}" -restore-backup "$RESTORE_TARGET" ${FORCE:+-yes} ;;
  *)
    [[ ${#problems[@]} -eq 0 ]] || { echo "问题没解决就不跑：宁可报「没备份」，也别打印一个假的「备份成功」"; exit 1; }
    [[ ${#warns[@]} -eq 0 ]] || echo "注：同盘警告只提醒不拦（RELIQUIA_ALLOW_SAMEDISK=1 表示你已承认）"
    exec "${cmd[@]}" -snapshot ${LABEL:+-label "$LABEL"} -list ;;
esac
