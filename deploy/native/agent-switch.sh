# shellcheck shell=bash
# Only a new-cluster enrollment needs this extra confirmation. Console
# commands pipe the invitation on stdin and already supply --yes.
transfer_confirm_switch() {
  local locale=$1 previous=$2 target=$3 allow=$4 response='' question absent cancelled
  if [[ "$locale" == zh ]]; then
    if [[ "$previous" == "$target" ]]; then
      printf '地址仍是 %s，但此 Master 没有原节点的注册记录。\n' "$target" >&2
    else
      printf '切换 Agent  %s → %s\n' "$previous" "$target" >&2
    fi
    printf '请先停止旧任务。旧数据将保留在本机，新集群不会继承任务和进度。\n' >&2
    question='确认切换？'
    absent='请在终端运行并确认切换。无人值守时需明确指定 --switch-master。'
    cancelled='已取消切换。'
  else
    if [[ "$previous" == "$target" ]]; then
      printf 'Same address (%s), but this Master has no record of the original node.\n' "$target" >&2
    else
      printf 'Switch Agent  %s → %s\n' "$previous" "$target" >&2
    fi
    printf 'Stop old tasks first. Old data stays on this disk. The new cluster starts without the old tasks or progress.\n' >&2
    question='Switch to this Master?'
    absent='Run in a terminal to confirm, or explicitly use --switch-master.'
    cancelled='Switch cancelled.'
  fi
  [[ "$allow" == 1 ]] && return 0
  if ! { : </dev/tty; } 2>/dev/null; then printf '%s\n' "$absent" >&2; return 1; fi
  printf '%s [y/N] ' "$question" >&2
  IFS= read -r response </dev/tty || response=''
  case "$response" in
    y|Y|yes|YES|是) return 0;;
    *) printf '%s\n' "$cancelled" >&2; return 2;;
  esac
}
