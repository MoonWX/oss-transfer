#!/usr/bin/env bash
# Run OSS Transfer without systemd or Docker.
#
# Put this script next to the programs of a release archive
# (oss-transfer-master, oss-transfer-agent, oss-transfer-cli) and run:
#
#   ./oss-transfer-run.sh master start [--listen 0.0.0.0:1685]   (later starts reuse the last --listen)
#   ./oss-transfer-run.sh agent start --join-url 'http://MASTER:1685/api/agents/bootstrap/TOKEN'   (to join or rejoin)
#   ./oss-transfer-run.sh agent start                                                            (later starts)
#   ./oss-transfer-run.sh master|agent stop|restart|status|logs
#   ./oss-transfer-run.sh master|agent uninstall [--data DIR] [--keep-data] [--dry-run] [--yes]
#
# A small supervisor restarts the program if it exits, and stops for good when
# an Agent was removed on the Master (exit status 78). Data and logs live in
# <data>/ (default: <this directory>/data/<role>); change it with --data DIR.
# For start at boot, add to root's crontab: @reboot /path/oss-transfer-run.sh master start
# shellcheck disable=SC1111 # Chinese messages quote with “ ”.
set -euo pipefail
# BEGIN embedded data cleanup
# shellcheck shell=bash
# Shared by the self-contained installers and the manual launcher. Never
# recursively delete a configured data directory: it can also hold user files.
transfer_state_path() {
  local path=$1 part=$1 target
  [[ "$path" == /*/* && "$path" != */ && "$path" != *//* && "$path/" != */../* && "$path/" != */./* &&
     "$path" != *[$'\r\n\t']* && "$path" != "${HOME:-/}" ]] || return 1
  case "$path" in /usr/local|/usr/local/lib|/usr/local/etc|/var/lib|/var/backups|/var/tmp|/private/var|/private/tmp) return 1;; esac
  while [[ "$part" != / ]]; do
    if [[ -L "$part" ]]; then
      target=$(readlink "$part") || return 1
      [[ "$(uname -s)" == Darwin && "$part" =~ ^/(var|tmp|etc)$ && ( "$target" == "private$part" || "$target" == "/private$part" ) ]] || return 1
    fi
    [[ ! -e "$part" || -d "$part" ]] || return 1
    part=${part%/*}
    [[ -n "$part" ]] || break
  done
}

transfer_state_owned() {
  local directory=$1 name=$2 other=master entry
  [[ "$name" == master || "$name" == agent ]] || return 1
  [[ "$name" != master ]] || other=agent
  transfer_state_path "$directory" || return 1
  [[ ! -e "$directory/$other.db" && ! -L "$directory/$other.db" && ! -L "$directory/$name.db" && ! -L "$directory/$name.db.key" ]] || return 1
  [[ -f "$directory/$name.db" ]] && return 0
  # A failed first start may have produced only these files.
  for entry in "$directory"/* "$directory"/.[!.]* "$directory"/..?*; do
    [[ -e "$entry" || -L "$entry" ]] || continue
    case "${entry##*/}" in
      logs|runtime|run|"$name.db.key"|cli-cluster.json|cli-local-auth.json) ;;
      *) return 1;;
    esac
  done
}

# Only descend through the product's directory layout. No glob here is
# passed to rm. Links, mounted subtrees and unknown files stay in place.
transfer_prune_state() {
  local base=$1 name=$2 sub=${3:-} dir=$1 entry rel file
  if [[ -z "$sub" ]]; then
    transfer_state_owned "$base" "$name" || return 1
  else
    dir=$base/$sub
    [[ -d "$dir" && ! -L "$dir" ]] || return 0
    if command -v mountpoint >/dev/null && mountpoint -q "$dir"; then return 0; fi
  fi
  for entry in "$dir"/* "$dir"/.[!.]* "$dir"/..?*; do
    [[ -e "$entry" && ! -L "$entry" ]] || continue
    rel=${entry#"$base"/}; file=${entry##*/}
    if [[ -d "$entry" ]]; then
      case "$rel" in
        logs|runtime|runtime/updates|spool|comparisons|packages|run) ;;
        *) [[ "$rel" =~ ^(comparisons|runtime/updates)/[0-9a-f]{32}$ ]] || continue;;
      esac
      transfer_prune_state "$base" "$name" "$rel" || return 1
      continue
    fi
    [[ -f "$entry" ]] || continue
    case "$rel" in
      "$name.db"|"$name.db.key"|cli-cluster.json|cli-local-auth.json|logs/service.log|runtime/ready|runtime/ready.request|runtime/ready.committed|runtime/updates/status.json) ;;
      run/supervisor.pid|run/"$name.pid"|run/stop|run/listen|run/joined) ;;
      packages/manifest.tsv|packages/install.sh|packages/native-install.sh|packages/Install.ps1|packages/oss-transfer-run.sh|packages/SHA256SUMS) ;;
      packages/*) [[ "$file" =~ ^oss-transfer-((agent|master|cli)-)?(darwin|windows|linux|freebsd)-(amd64|arm64|armv7|riscv64|loong64)(\.tar\.gz|\.exe|\.zip)?$ ]] || continue;;
      logs/*) [[ "$file" =~ ^service\.log\.[0-9]+(\.gz)?$ ]] || continue;;
      spool/*) [[ "$file" =~ ^(oss-transfer-part-[0-9]+|\.oss-transfer-[0-9a-f]{32}-[0-9a-f]{16}\.tmp)$ ]] || continue;;
      comparisons/*/rows.jsonl|runtime/updates/*/request.json|runtime/updates/*/installer.log|runtime/updates/*/helper.log|runtime/updates/*/update-helper) ;;
      *) continue;;
    esac
    rm -f -- "$entry" || return 1
  done
  rmdir -- "$dir" 2>/dev/null || true
}
# END embedded data cleanup
# BEGIN embedded Agent switch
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
# END embedded Agent switch

manual_command=$0
# BEGIN manual commands
usage() {
  cat <<EOF
Usage: bash $manual_command master start [--listen HOST:PORT] [--data DIR]
       bash $manual_command agent start|restart [--join-url URL] [--data DIR] [--switch-master]
       --switch-master  Confirm a new cluster and keep the previous Agent data
       bash $manual_command master|agent stop|restart|status|logs [--data DIR]
       bash $manual_command master|agent uninstall [--data DIR] [--keep-data] [--dry-run] [--yes]
EOF
  exit "${1:-2}"
}
[[ "${1:-}" != --help && "${1:-}" != -h ]] || usage 0
if [[ "${1:-}" == --uninstall && "${2:-}" == --role && $# -ge 3 ]]; then
  selected=$3; shift 3; set -- "$selected" uninstall "$@"
fi
[[ $# -ge 2 ]] || usage
role=$1 action=$2; shift 2
[[ "$role" == master || "$role" == agent ]] || usage
dir=$(cd "$(dirname "$0")" && pwd)
yes=0 dry_run=0 keep_data=0 switch_master=0
[[ "$action" != --uninstall ]] || action=uninstall
case "$action" in start|stop|restart|status|logs|uninstall) ;; *) usage;; esac
data="$dir/data/$role" listen="" join_url=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --data|--listen|--join-url)
      if [[ -z "${2:-}" || "$2" == --* ]]; then
        echo "缺少参数值 / missing value: $1" >&2
        exit 2
      fi
      case "$1" in
        --data) data=$2;;
        --listen) listen=$2;;
        --join-url) join_url=$2;;
      esac
      shift 2;;
    --keep-data) keep_data=1; shift;;
    --switch-master) switch_master=1; shift;;
    --dry-run) dry_run=1; shift;;
    --yes) yes=1; shift;;
    *) echo "未知选项 / unknown option: $1" >&2; usage;;
  esac
done
if [[ "$action" != uninstall ]] && ((keep_data || yes || dry_run)); then usage; fi
# Validate the whole invocation before a restart stops the current program.
if [[ -n "$listen" && ( "$role" != master || ( "$action" != start && "$action" != restart ) ) ]]; then
  echo "--listen 仅用于启动或重启 Master / use --listen with master start or restart" >&2
  exit 2
fi
if [[ -n "$join_url" && ( "$role" != agent || ( "$action" != start && "$action" != restart ) ) ]]; then
  echo "--join-url 仅用于启动或重启 Agent / use --join-url with agent start or restart" >&2
  exit 2
fi
if ((switch_master)) && [[ "$role" != agent || -z "$join_url" ]]; then
  echo '--switch-master 需要新 Agent 邀请 / supply a new Agent invitation' >&2
  exit 2
fi
# The invitation link must not carry the installer's query (?lang=zh …).
join_url=${join_url%%\?*}
binary="$dir/oss-transfer-$role"
[[ "$data" == /* ]] || data="$PWD/${data#./}"
[[ "$data" == / ]] || data=${data%/}
if [[ "$action" != uninstall ]]; then
  [[ -x "$binary" ]] || { echo "找不到 $binary / program not found" >&2; exit 1; }
  if [[ "$action" == start || "$action" == restart ]]; then mkdir -p "$data/logs" "$data/run"; fi
else
  if ! transfer_state_path "$data" || [[ -L "$data/run" || -L "$binary" || -e "$dir/install.tsv" ]]; then
    echo "无法确认独立运行目录 / unsafe or managed installation: $data" >&2; exit 1
  fi
fi
log="$data/logs/service.log" pidfile="$data/run/supervisor.pid" childfile="$data/run/$role.pid" stopfile="$data/run/stop"
# A digest of the join link this Agent last joined with. The link is a secret
# until it is used, so only its digest is kept.
joinfile="$data/run/joined"

# PID files survive a reboot or a container restart, and their numbers can
# then belong to unrelated processes. A recorded PID is acted on only when
# that process's command line shows it is ours; /proc also works in minimal
# containers without ps.
process_args() {
  if [[ -d /proc/self ]]; then { tr '\0' ' ' < "/proc/$1/cmdline"; } 2>/dev/null
  else ps -ww -p "$1" -o args= 2>/dev/null; fi
}
# Prints the PID of this data directory's supervisor. Its name carries the
# token recorded beside the PID; a PID file written before tokens names the
# role's supervisor.
supervisor_pid() {
  local pid='' token='' args
  { read -r pid token < "$pidfile"; } 2>/dev/null || [[ -n "$pid" ]] || return 1
  [[ "$pid" =~ ^[1-9][0-9]*$ ]] || return 1
  args=$(process_args "$pid") || return 1
  if [[ -n "$token" ]]; then [[ "$args" == *" oss-transfer-supervisor-$token "* ]] || return 1
  else [[ "$args" == *" oss-transfer-supervisor "*"/oss-transfer-$role "* ]] || return 1; fi
  printf '%s\n' "$pid"
}
# Prints the PID of the program itself, which the supervisor runs as
# "<binary> --data-dir <data> …". ps may show non-ASCII paths escaped, so
# without /proc the program is recognised by its name.
program_pid() {
  local pid='' args
  { read -r pid < "$childfile"; } 2>/dev/null || [[ -n "$pid" ]] || return 1
  [[ "$pid" =~ ^[1-9][0-9]*$ ]] || return 1
  args=$(process_args "$pid") || return 1
  [[ "$args" == *"$binary --data-dir $data "* || ( ! -d /proc/self && "$args" == *"/oss-transfer-$role --data-dir "* ) ]] || return 1
  printf '%s\n' "$pid"
}
running() { supervisor_pid > /dev/null; }
program_up() { program_pid > /dev/null; }

# The Master's address of the last successful start. Agents keep the address
# they joined with, so a start without --listen (restart, @reboot) reuses it.
# A Master started by an earlier version of this script has no listen file;
# the command line of its program names the address.
listenfile="$data/run/listen" saved_listen=""
if [[ "$role" == master && "$action" != uninstall ]]; then
  listen_option=' --listen ([^ ]+)'
  if [[ -f "$listenfile" ]]; then saved_listen=$(head -n 1 "$listenfile")
  elif pid=$(program_pid) && [[ "$(process_args "$pid")" =~ $listen_option ]]; then
    saved_listen=${BASH_REMATCH[1]}
    printf '%s\n' "$saved_listen" > "$listenfile"
  fi
fi
explicit_listen=$listen
listen=${listen:-${saved_listen:-0.0.0.0:1685}}

args=(--data-dir "$data")
[[ "$role" == master ]] && args+=(--listen "$listen")

link_digest() {
  local digest
  digest=$( { sha256sum || shasum -a 256 || cksum; } <<< "$1" 2>/dev/null) || return 1
  printf '%s\n' "${digest%% *}"
}
# Whether this Agent has joined with the link $1: the program then only asks
# the Master to confirm the link again.
joined_with() {
  local recorded='' digest
  [[ -f "$data/agent.db" ]] || return 1
  { read -r recorded < "$joinfile"; } 2>/dev/null || return 1
  digest=$(link_digest "$1") || return 1
  [[ -n "$recorded" && "$recorded" == "$digest" ]]
}
# Whether a failed join got no answer from the Master: the request failed or
# timed out, or the Master (or a proxy in front of it) could not take it now.
# Only an HTTP 4xx answer refuses the link.
join_unanswered() { grep -q '^enroll Agent: ' <<< "$1" && ! grep -q '^enroll Agent: HTTP 4' <<< "$1"; }

# The Master's explanation of a refused join, and what to do about it.
join_advice() {
  if grep -q 'HTTP 403' <<< "$1"; then
    echo "Master 拒绝了加入链接：链接无效、已过期（有效期 30 分钟）或已被其他节点使用。请在控制台“执行节点 → 添加节点”为这台主机生成新的加入链接，再用 --join-url 运行 start。"
    echo "The Master rejected the join link: it is invalid, has expired (links are valid for 30 minutes) or was already used by another node. Create a new join link for this host in Nodes > Add node, then run start with --join-url."
  elif grep -q 'HTTP 409' <<< "$1"; then
    echo "Master 拒绝了加入：此节点或同一地址的其他节点已注册。仍在册的节点无需重新加入，直接运行 start（不加 --join-url）即可；如需重新加入，请先在控制台移除旧节点，再生成新的加入链接。"
    echo "The Master rejected the join: this node, or another node with the same address, is already registered. A node that is still registered does not need to join again; run start without --join-url. To rejoin, remove the old node in the console first, then create a new join link."
  elif grep -qiE 'dial tcp|no such host|connection refused|network is unreachable|i/o timeout|deadline exceeded|x509|certificate' <<< "$1"; then
    echo "无法连接 Master。请确认加入链接中的地址可以从本机访问，再重新运行同一条命令。"
    echo "The Master could not be reached. Check that the address in the join link is reachable from this host, then run the same command again."
  fi
}

# Check an invitation before stopping the supervisor. Older Agents may
# have no local grant, so the definitive check can require the DB lock.
enrollment_plan='' switched=0 was_running=0 previous_digest=''
manual_agent_plan() {
  local result previous code
  if ! result=$("$binary" --data-dir "$data" --join-url "$join_url" --plan-enrollment "$1" 2>&1); then
    printf '%s\n' "$(printf '%s\n' "$result" | head -n 1)" >&2
    join_advice "$result" >&2
    return 1
  fi
  IFS=$'\t' read -r enrollment_plan previous <<< "$result"
  case "$enrollment_plan" in
    switch)
      transfer_confirm_switch "${OSS_TRANSFER_INSTALL_LANG:-zh}" "$previous" "${join_url%/api/agents/bootstrap/*}" "$switch_master" || {
        code=$?
        if [[ "$code" == 2 && "$1" == check ]]; then exit 0; fi
        return 1
      };;
    inspect) [[ "$1" == check ]] || return 1;;
    pending)
      if ((switch_master)); then
        echo '请去掉 --switch-master，先完成首次加入。 / Finish the first enrollment without --switch-master.' >&2
        return 1
      fi;;
    rejoin|current) ;;
    legacy)
      if ((switch_master)); then
        echo '切换前请先更新目标 Master。 / Update the destination Master before switching.' >&2
        return 1
      fi;;
    *) return 1;;
  esac
}
manual_restore() {
  local result=$?
  trap - EXIT
  if ((result != 0)); then
    if ((switched)); then
      if running; then stop; fi
      "$binary" --data-dir "$data" --join-url "$join_url" --rollback-master-switch || exit 1
      switched=0
      if [[ -n "$previous_digest" ]]; then printf '%s\n' "$previous_digest" > "$joinfile"; else rm -f "$joinfile"; fi
    fi
    if ((was_running)) && ! running; then
      join_url=''
      start
    fi
  fi
  exit "$result"
}

start() {
  if running; then
    if [[ -n "$join_url" ]]; then
      if [[ "$role" == agent ]] && joined_with "$join_url"; then
        echo "agent 已在运行，并已用此链接加入（如需重启请用 restart） / agent is already running and joined with this link (use restart to restart it)"; return 0
      fi
      echo "$role 已在运行，本次没有使用 --join-url。如需用新链接重新加入，请运行 restart --join-url …" >&2
      echo "$role is already running; --join-url was not used. To rejoin with a new link, run restart --join-url …" >&2
      exit 1
    fi
    if [[ "$role" == master && -n "$explicit_listen" && -z "$saved_listen" ]]; then
      echo "master 已在运行，但无法确认它的监听地址；本次没有使用 --listen。如需确保监听 ${explicit_listen}，请运行 restart --listen $explicit_listen" >&2
      echo "The Master is already running, but its listen address is unknown; --listen was not used. To make sure it listens on $explicit_listen, run restart --listen $explicit_listen" >&2
    elif [[ "$role" == master && -n "$explicit_listen" && "$explicit_listen" != "$saved_listen" ]]; then
      echo "master 已在运行，本次没有使用 --listen。如需改为监听 ${explicit_listen}，请运行 restart --listen $explicit_listen" >&2
      echo "The Master is already running; --listen was not used. To listen on $explicit_listen, run restart --listen $explicit_listen" >&2
      exit 1
    fi
    echo "$role 已在运行（如需重启请用 restart） / $role is already running (use restart to restart it)"; return 0
  fi
  # Whatever these files name is not running as ours any more.
  rm -f "$pidfile" "$childfile"
  if [[ "$role" == agent && -n "$join_url" ]]; then
    local operation=(--enroll-only)
    if [[ "$enrollment_plan" == inspect ]]; then manual_agent_plan offline; fi
    case "$enrollment_plan" in
      switch) switched=1; operation=(--switch-master);;
      current|rejoin) operation=(--reconnect-master "$enrollment_plan");;
    esac
    echo "正在加入 Master… / joining the Master…"
    if output=$("$binary" --join-url "$join_url" --data-dir "$data" "${operation[@]}" 2>&1); then
      if ((switched)); then
        [[ -s "$data/.oss-transfer-awaiting-master" ]] || exit 1
        printf '原 Agent 数据 / Previous Agent data: %s\n' "$output"
      fi
      printf '%s\n' "$output" >> "$log"
      link_digest "$join_url" > "$joinfile" || rm -f "$joinfile"
    else
      printf '%s\n' "$output" >> "$log"
      if joined_with "$join_url" && join_unanswered "$output"; then
        # The link it joined with only had to be confirmed. The Agent of a
        # removed node stops by itself once it reaches the Master.
        echo "注意 / note: $(printf '%s\n' "$output" | tail -n 1)" >&2
        echo "无法向 Master 确认加入链接。本机已用此链接加入，Agent 照常启动，Master 可以访问后会自动连接。" >&2
        echo "The join link could not be confirmed with the Master. This host already joined with this link, so the Agent starts and connects once the Master can be reached." >&2
      else
        echo "加入失败 / joining failed: $(printf '%s\n' "$output" | tail -n 1)" >&2
        join_advice "$output" >&2
        echo "日志 / log: $log" >&2
        exit 1
      fi
    fi
  elif [[ "$role" == agent && ! -f "$data/agent.db" ]]; then
    echo "首次启动需要 --join-url（在控制台“添加节点”或 oss-transfer-cli agent invite 获取） / the first start needs --join-url (from Nodes > Add node, or oss-transfer-cli agent invite)" >&2; exit 1
  fi
  if [[ "$role" == master && -n "$explicit_listen" && -n "$saved_listen" && "$explicit_listen" != "$saved_listen" ]]; then
    echo "注意：监听地址从 $saved_listen 改为 ${listen}。按原地址加入的执行节点需要能通过新地址访问 Master。"
    echo "Note: the listen address changes from $saved_listen to $listen. Agents that joined with the old address must be able to reach the Master at the new one."
  fi
  rm -f "$stopfile"
  # Only this start's output counts: the log keeps earlier runs, whose initial
  # password may belong to a database that no longer exists.
  offset=0; [[ ! -f "$log" ]] || offset=$(wc -c < "$log" | tr -d ' ')
  token=$(od -An -N8 -tx1 /dev/urandom 2>/dev/null | tr -d ' \n') || token=
  token=${token:-$$$RANDOM}
  # The supervisor loop runs detached; it restarts the program 5 s after an
  # unexpected exit and stops when asked to, or when the Agent was revoked (78).
  # OSS_TRANSFER_LAUNCHER tells the program how it is run: neither the
  # installer nor online updates replace programs started by this script.
  # shellcheck disable=SC2016 # Expanded by the supervisor's own shell.
  OSS_TRANSFER_LAUNCHER=run-script nohup bash -c '
    binary=$1 log=$2 stopfile=$3 childfile=$4; shift 4
    child=
    trap "[[ -z \$child ]] || kill -TERM \$child 2>/dev/null; wait \$child 2>/dev/null; exit 0" TERM INT
    while [[ ! -f "$stopfile" ]]; do
      "$binary" "$@" >> "$log" 2>&1 & child=$!
      echo $child > "$childfile"
      wait $child && code=0 || code=$?
      child=
      rm -f "$childfile"
      [[ -f "$stopfile" || $code -eq 78 ]] && break
      echo "$(date -u +%FT%TZ) supervisor: exited with $code, restarting in 5 s" >> "$log"
      sleep 5
    done' "oss-transfer-supervisor-$token" "$binary" "$log" "$stopfile" "$childfile" "${args[@]}" > /dev/null 2>&1 &
  supervisor=$!
  echo "$supervisor $token" > "$pidfile"
  # Started means the program came up. The Master says so in its log: it
  # prints "Master listening on" last, after any initial password, which a
  # first start on a slow machine can take well over a few seconds to reach.
  # An Agent has to stay up for a few seconds.
  state=starting
  if [[ "$role" == master ]]; then
    for _ in $(seq 1 60); do
      segment=$(tail -c +"$((offset + 1))" "$log" 2>/dev/null) || segment=
      if [[ "$segment" == *"Master listening on "* ]]; then state=ready; break; fi
      # This shell started the supervisor, so its PID is still its own.
      if [[ "$segment" == *"supervisor: exited with"* ]] || ! kill -0 "$supervisor" 2>/dev/null; then state=failed; break; fi
      sleep 1
    done
    # Earlier releases print the password just after that line.
    if [[ "$state" == ready && "$segment" != *"Initial password: "* ]]; then
      sleep 1; segment=$(tail -c +"$((offset + 1))" "$log" 2>/dev/null) || segment=
    fi
  else
    if ((switched)); then
      echo '正在等待新 Master 确认连接… / Waiting for the new Master…'
      for _ in $(seq 1 60); do
        [[ -e "$data/.oss-transfer-awaiting-master" ]] || break
        kill -0 "$supervisor" 2>/dev/null || break
        sleep 1
      done
      if [[ -e "$data/.oss-transfer-awaiting-master" ]]; then
        echo '新 Master 未确认连接，正在恢复原 Agent。 / No connection to the new Master. Restoring the previous Agent.' >&2
        stop >/dev/null
        exit 1
      fi
    else
      sleep 4
    fi
    if program_up; then state=ready; else state=failed; fi
  fi
  if [[ "$state" == failed ]] || ! program_up; then
    echo "$role 未能保持运行，已停止。最近的日志： / $role did not stay up and was stopped. The latest log:" >&2; tail -n 20 "$log" >&2
    stop >/dev/null; exit 1
  fi
  echo "$role 已启动 / $role started (pid $(program_pid))"
  echo "日志 / log: $log"
  [[ "$role" == master ]] || return 0
  printf '%s\n' "$listen" > "$listenfile"
  if [[ "$state" != ready ]]; then
    echo "master 尚未开始监听，可能仍在初始化（例如升级数据库）。请稍后用 status 和 logs 查看；本次如生成初始密码，也会写在 $log 中。"
    echo "The Master is not listening yet and may still be initializing (for example upgrading its database). Check it later with status and logs; an initial password, if this start creates one, is written to $log as well."
  else
    # Print the password alone on its line so that copying it, by selection
    # or double-click, cannot pick up neighbouring text.
    password=$(printf '%s\n' "$segment" | sed -n 's/^Initial password: //p' | tail -n 1)
    if [[ -n "$password" ]]; then
      echo "初始账号 / username: admin"
      echo "初始密码 / password:"
      echo "$password"
      echo "首次登录后需要修改密码。 / Change the password at the first sign-in."
    else
      echo "本次启动没有生成新的初始密码。如果尚未修改首次启动时显示的初始密码（$log 中 “Initial password” 一行），它仍然有效。忘记密码时，先运行 bash $manual_command master stop，再运行 $binary --data-dir $data --reset-admin-password"
      echo "This start created no new initial password. The initial password shown at the first start (the \"Initial password\" line in $log) stays valid until it is changed. If you forgot the password, run bash $manual_command master stop, then $binary --data-dir $data --reset-admin-password"
    fi
  fi
  host=${listen%:*} port=${listen##*:}
  host=${host#[}; host=${host%]}
  case "$host" in
    ''|0.0.0.0|::)
      echo 'Web 控制台监听所有网卡，请限制来源 IP。 / Web UI listens on all interfaces. Restrict access to trusted IPs.'
      host='<本机IP / host IP>';;
    *:*) host="[$host]";;
  esac
  echo "监听地址 / listen address: $listen"
  echo "控制台 / console: http://$host:$port"
}

stop() {
  local pid
  if ! pid=$(supervisor_pid); then
    rm -f "$pidfile" "$childfile"; echo "$role 未运行 / $role is not running"; return 0
  fi
  touch "$stopfile"
  kill -TERM "$pid" 2>/dev/null || true
  for _ in $(seq 1 45); do running || break; sleep 1; done
  if running; then
    echo "45 秒内未停止，强制结束 / not stopped within 45 s; killing it"
    pkill -KILL -P "$pid" 2>/dev/null || true; kill -KILL "$pid" 2>/dev/null || true
  fi
  rm -f "$pidfile" "$childfile"; echo "$role 已停止 / $role stopped"
}

uninstall_role() {
  local reply pid='' child='' path other=master last=0
  [[ "$role" != master ]] || other=agent
  if [[ ! -e "$binary" && ! -e "$data" ]]; then echo "$role 已卸载 / already uninstalled"; return 0; fi
  if [[ ! -d "$data" || ( "$data" != "$dir/data/$role" && -e "$dir/data/$role/run/supervisor.pid" ) ]]; then
    echo "请核对启动时使用的数据目录 / check the launcher's --data directory: $data" >&2; return 1
  fi
  [[ ! -e "$binary" || -f "$binary" ]] || { echo "非普通文件 / not a program: $binary" >&2; return 1; }
  if [[ -d "$data" ]]; then
    if [[ ! -d "$data/run" && ( -e "$binary" || -f "$data/$role.db" ) ]]; then
      echo "无法确认启动脚本的数据目录 / no launcher state in $data" >&2; return 1
    fi
    for path in "$pidfile" "$childfile" "$stopfile"; do
      [[ ! -L "$path" && ( ! -e "$path" || -f "$path" ) ]] || { echo "无效的状态文件 / unsafe state file: $path" >&2; return 1; }
    done
    if ((keep_data == 0)) && ! transfer_state_owned "$data" "$role"; then
      [[ ! -e "$binary" && ! -e "$data/$role.db" ]] && { echo "$role 已卸载 / already uninstalled"; return 0; }
      echo "无法确认数据目录 / unrecognized data directory: $data" >&2; return 1
    fi
    if pid=$(supervisor_pid); then
      local args
      args=$(process_args "$pid")
      [[ "$args" == *" $binary $log $stopfile $childfile --data-dir $data "* || "$args" == *" $binary $log $stopfile $childfile --data-dir $data" ]] ||
        { echo "进程与目录不符 / supervisor path mismatch" >&2; return 1; }
    elif program_up; then
      echo "主进程仍在运行，请先停止 / stop the orphaned $role process first" >&2; return 1
    fi
    child=$(program_pid) || child=''
  fi
  echo "卸载 / uninstall: $binary"
  if ((keep_data)); then echo "保留数据和密钥 / keep data and keys: $data"
  else echo "删除本机数据库、密钥和运行文件 / remove local database, key and runtime files: $data"; fi
  if [[ ! -e "$dir/oss-transfer-$other" && ! -L "$dir/oss-transfer-$other" ]]; then
    last=1
    [[ ! -f "$dir/oss-transfer-cli" ]] || echo "移除 CLI / remove CLI: $dir/oss-transfer-cli"
  fi
  if ((dry_run)); then echo '仅预览 / dry run'; return 0; fi
  if ((yes == 0)); then
    { : </dev/tty; } 2>/dev/null || { echo '无终端，请加 --yes / use --yes without a terminal' >&2; return 1; }
    read -r -p '确认卸载？/ Uninstall? [y/N] ' reply </dev/tty
    [[ "$reply" == y || "$reply" == Y ]] || { echo '已取消 / cancelled'; return 0; }
  fi
  if [[ -n "$pid" ]]; then
    [[ "$(supervisor_pid)" == "$pid" ]] || { echo "进程已变更 / supervisor changed" >&2; return 1; }
    touch "$stopfile"
    kill -TERM "$pid"
    for _ in $(seq 1 45); do
      if ! running && ! program_up; then break; fi
      sleep 1
    done
    if running || program_up || { [[ -n "$child" ]] && kill -0 "$child" 2>/dev/null; }; then
      echo '进程未停止，已保留文件 / process still running, files kept' >&2; return 1
    fi
  fi
  if [[ -d "$data" ]]; then
    if ((keep_data)); then
      rm -f -- "$pidfile" "$childfile" "$stopfile"
    else
      transfer_prune_state "$data" "$role" || return 1
      [[ ! -d "$data" ]] || echo "保留其他文件 / other files kept: $data"
      if [[ "$data" == "$dir/data/$role" ]]; then rmdir -- "$dir/data" 2>/dev/null || true; fi
    fi
  fi
  rm -f -- "$binary"
  if ((last)); then
    for path in "$dir/oss-transfer-cli" "$dir/oss-transfer-cli.cluster.json" "$dir/oss-transfer-cli.local-auth.json" "$dir/oss-transfer-cli.update.lock"; do
      [[ ! -f "$path" || -L "$path" ]] || rm -f -- "$path"
    done
  fi
  echo "$role 已卸载 / uninstalled"
  echo '如有手动添加的自启动项，请移除 / remove any manually added startup entry'
}

if [[ "$role" == agent && ( "$action" == start || "$action" == restart ) &&
      ( -e "$data/.oss-transfer-switching" || -L "$data/.oss-transfer-switching" ) ]]; then
  echo '上次切换中断，正在恢复原 Agent 文件… / Restoring files from an interrupted Agent switch…'
  OSS_TRANSFER_JOIN_TOKEN='' "$binary" --data-dir "$data" --rollback-master-switch
fi
if ((switch_master)) && [[ ! -s "$data/agent.db" ]]; then
  echo '未找到原 Agent / no existing Agent to switch' >&2
  exit 1
fi
if [[ "$role" == agent && -n "$join_url" && -s "$data/agent.db" ]] && ! joined_with "$join_url"; then
  manual_agent_plan check
  if [[ "$enrollment_plan" == switch || "$enrollment_plan" == inspect ]]; then
    if running; then was_running=1; action=restart; fi
    if [[ -f "$joinfile" && ! -L "$joinfile" ]]; then previous_digest=$(head -n 1 "$joinfile"); fi
    trap manual_restore EXIT
  elif [[ "$enrollment_plan" == current && "$action" == start ]] && running; then
    echo 'Agent 已加入此集群 / already joined this Master'
    exit 0
  fi
fi
case "$action" in
  uninstall) uninstall_role;;
  start) start;;
  stop) stop;;
  restart) stop; start;;
  status)
    if pid=$(program_pid); then echo "$role 正在运行 (pid $pid) / $role is running (pid $pid)"
    elif running; then echo "$role 正在重启（程序反复退出，见 ${log}） / $role is restarting (the program keeps exiting; see $log)"; exit 3
    else echo "$role 未运行 / $role is not running"; exit 3; fi;;
  logs) tail -n 50 -f "$log";;
  *) usage;;
esac
