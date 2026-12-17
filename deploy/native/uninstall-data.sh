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
