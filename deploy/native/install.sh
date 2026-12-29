#!/usr/bin/env bash
# Install or upgrade the Master or Agent as a native service.
set -euo pipefail
umask 077
# BEGIN embedded download source
# shellcheck shell=bash
# Embedded in the standalone Unix installers by scripts/sync-installer-source.py.
# Location describes the public egress IP, including a configured HTTPS proxy.
transfer_release_url() {
  local url=${1%/} legacy=https://moonwx.s3.cn-north-1.jdcloud-oss.com/osstransfer
  case "$url" in
    "$legacy"|"$legacy"/*) url=https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer${url#"$legacy"} ;;
  esac
  printf '%s\n' "$url"
}

# jdoss-internal is the same bucket through JD Cloud's internal endpoint: hosts
# in the cn-north-1 (Beijing) region download without public bandwidth.
transfer_oss_base() {
  if [[ "$1" == jdoss-internal ]]; then printf '%s\n' https://moonwx.s3-internal.cn-north-1.jdcloud-oss.com/oss-transfer
  else printf '%s\n' https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer; fi
}

transfer_country() {
  local response country
  response=$(curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 2 --max-time 3 --max-filesize 4096 \
    -A OSS-Transfer-Installer https://www.cloudflare.com/cdn-cgi/trace 2>/dev/null) || response=''
  country=$(printf '%s\n' "$response" | tr -d '\r' | awk -F= '$1=="loc" {print $2}')
  if [[ "$country" =~ ^[A-Z]{2}$ && "$country" != XX ]]; then printf '%s\n' "$country"; return; fi
  response=$(curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 2 --max-time 3 --max-filesize 4096 \
    -A OSS-Transfer-Installer https://ipinfo.io/country 2>/dev/null) || response=''
  country=$(printf '%s' "$response" | tr -d '\r\n')
  [[ "$country" =~ ^[A-Z]{2}$ && "$country" != XX ]] || return 1
  printf '%s\n' "$country"
}

transfer_source_probe() {
  local source=$1 version=${2#v} url connect=2 total=5
  if [[ "$source" == github ]]; then
    url=https://api.github.com/repos/MoonWX/oss-transfer/releases/latest
    [[ "$version" == latest ]] || url=https://api.github.com/repos/MoonWX/oss-transfer/releases/tags/v$version
  else
    url=$(transfer_oss_base "$source")/latest/manifest.tsv
    [[ "$version" == latest ]] || url=$(transfer_oss_base "$source")/v$version/manifest.tsv
    # The internal endpoint answers within milliseconds where it is routed and
    # not at all elsewhere, so hosts outside JD Cloud give up on it quickly.
    [[ "$source" != jdoss-internal ]] || { connect=1; total=3; }
  fi
  curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout "$connect" --max-time "$total" \
    -A OSS-Transfer-Installer "$url" -o /dev/null 2>/dev/null
}

transfer_select_source() {
  local requested=$1 version=$2 selected other country
  case "$requested" in
    github|jdoss|jdoss-internal) printf '%s\n' "$requested"; return;;
    auto) ;;
    *) printf 'Invalid download source: %s\n' "$requested" >&2; return 1;;
  esac
  # A host that reaches JD Cloud's internal endpoint downloads through it: no
  # public bandwidth is used and no location lookup is needed.
  if transfer_source_probe jdoss-internal "$version"; then printf '%s\n' jdoss-internal; return; fi
  country=$(transfer_country) || country=''
  selected=github; [[ "$country" != CN ]] || selected=jdoss
  if ! transfer_source_probe "$selected" "$version"; then
    other=jdoss; [[ "$selected" != jdoss ]] || other=github
    transfer_source_probe "$other" "$version" || return 1
    printf '%s is unavailable; using %s.\n' "$selected" "$other" >&2
    selected=$other
  fi
  printf '%s\n' "$selected"
}

# shellcheck shell=bash
# Shared by the standalone Unix installers. Keep this helper dependency-free.
# GitHub supplies an authenticated SHA-256 digest for each uploaded release asset:
# https://docs.github.com/en/rest/releases/assets#get-a-release-asset

# Check tools before a missing filter can masquerade as a bad manifest or
# checksum. Minimal hosts can also have an unusable awk alternatives link.
transfer_require_tools() {
  local tool
  for tool in "$@"; do
    if [[ "$tool" == awk ]]; then
      awk 'BEGIN {exit 0}' </dev/null >/dev/null 2>&1 ||
        fail "$(say 'Cannot run awk. Install gawk or mawk, or check PATH and execute permissions, then retry.' '无法运行 awk。请安装 gawk 或 mawk，或检查 PATH 和执行权限后重试。')"
    else
      command -v "$tool" >/dev/null 2>&1 ||
        fail "$(say "Missing command: ${tool}. Install coreutils or check PATH, then retry." "找不到命令 ${tool}。请安装 coreutils 或检查 PATH 后重试。")"
    fi
  done
}

transfer_source_sha256() (
  set -o pipefail
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'
  elif [[ -x /sbin/sha256 ]]; then /sbin/sha256 -q "$1"
  else shasum -a 256 "$1" | awk '{print $1}'; fi
)

# Credentials, installation records and automatic cache hits must stay under
# the installing account's control. Allow the sticky system temp directory.
transfer_trusted_file() {
  local path=$1 mode
  [[ "$path" == /* && "$path/" != */../* && "$path" != *[$'\t\r\n']* && -f "$path" && ! -L "$path" && -O "$path" ]] || return 1
  while [[ -n "$path" && "$path" != / ]]; do
    if [[ "$OSTYPE" == darwin* || "$OSTYPE" == freebsd* ]]; then mode=$(stat -Lf '%Lp' "$path") || return 1
    else mode=$(stat -c '%a' "$path") || return 1; fi
    [[ "$mode" =~ ^[0-7]{3,4}$ ]] || return 1
    if [[ -L "$path" ]]; then
      [[ "$OSTYPE" == darwin* && "$path" =~ ^/(var|tmp|etc)$ ]] || return 1
    else
      [[ -O "$path" ]] || return 1
    fi
    (( (8#$mode & 0022) == 0 )) || [[ -d "$path" && -k "$path" ]] || return 1
    ((EUID == 0)) || break
    path=${path%/*}
  done
}

transfer_source_error() { printf 'Error: %s\n' "$*" >&2; return 1; }

# Parse JSON rather than relying on the API's whitespace or property ordering.
# Only validated ASCII release metadata is printed; release notes are ignored.
transfer_github_metadata() {
  LC_ALL=C awk -v wanted="$2" '
  function error() { bad=1; exit 1 }
  function ws() { while (substr(input,pos,1) ~ /^[ \t\r\n]$/) pos++ }
  function hex4(s, n,i,c) {
    if (length(s)!=4 || s ~ /[^0-9a-fA-F]/) error()
    n=0
    for (i=1;i<=4;i++) { c=index("0123456789abcdef",tolower(substr(s,i,1)))-1; n=n*16+c }
    return n
  }
  function string( result,c,escape,code) {
    if (substr(input,pos++,1)!="\"") error()
    result=""
    while (pos<=length(input)) {
      c=substr(input,pos++,1)
      if (c=="\"") return result
      if (c ~ /^[[:cntrl:]]$/) error()
      if (c!="\\") { result=result c; continue }
      escape=substr(input,pos++,1)
      if (escape=="\"" || escape=="\\" || escape=="/") result=result escape
      else if (escape=="b") result=result "\b"
      else if (escape=="f") result=result "\f"
      else if (escape=="n") result=result "\n"
      else if (escape=="r") result=result "\r"
      else if (escape=="t") result=result "\t"
      else if (escape=="u") {
        code=hex4(substr(input,pos,4))
        # Relevant release fields are ASCII. Preserve other escapes so they
        # cannot become an accepted filename, version or metadata key.
        if (code>0 && code<128) result=result sprintf("%c",code)
        else result=result "\\u" substr(input,pos,4)
        pos+=4
      } else error()
    }
    error()
  }
  function key_path(key) { gsub(/~/,"~0",key); gsub(/\//,"~1",key); return key }
  function scalar(path,type,value, parts,count,index_) {
    if (path=="/tag_name") { tag=value; tagtype=type }
    if (path=="/draft") { draft=value; drafttype=type }
    count=split(path,parts,"/")
    if (count==4 && parts[2]=="assets" && parts[3] ~ /^(0|[1-9][0-9]*)$/) {
      index_=parts[3]
      if (parts[4]=="name") { names[index_]=value; nametypes[index_]=type }
      if (parts[4]=="size") { sizes[index_]=value; sizetypes[index_]=type }
      if (parts[4]=="digest") { hashes[index_]=value; hashtypes[index_]=type }
      if (parts[4]=="browser_download_url") { urls[index_]=value; urltypes[index_]=type }
    }
  }
  function value(path,depth, c,id,key,index_,token,remainder) {
    if (depth>64) error()
    ws(); c=substr(input,pos,1)
    if (c=="{") {
      if (depth==0) rootobject=1
      id=++objects; pos++; ws()
      if (substr(input,pos,1)=="}") { pos++; return }
      while (1) {
        ws(); key=string()
        if ((id SUBSEP key) in seen) error()
        seen[id SUBSEP key]=1
        ws(); if (substr(input,pos++,1)!=":") error()
        value(path "/" key_path(key),depth+1)
        ws(); c=substr(input,pos++,1)
        if (c=="}") return
        if (c!=",") error()
      }
    }
    if (c=="[") {
      if (path=="/assets") assetsarray=1
      pos++; ws(); index_=0
      if (substr(input,pos,1)=="]") { pos++; return }
      while (1) {
        value(path "/" index_++,depth+1)
        ws(); c=substr(input,pos++,1)
        if (c=="]") return
        if (c!=",") error()
      }
    }
    if (c=="\"") { token=string(); scalar(path,"string",token); return }
    remainder=substr(input,pos)
    if (match(remainder,/^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?/)) {
      token=substr(remainder,1,RLENGTH); pos+=RLENGTH; scalar(path,"number",token); return
    }
    if (substr(remainder,1,4)=="true" || substr(remainder,1,4)=="null") {
      token=substr(remainder,1,4); pos+=4; scalar(path,token,token); return
    }
    if (substr(remainder,1,5)=="false") { pos+=5; scalar(path,"false","false"); return }
    error()
  }
  { input=input $0 "\n"; if (length(input)>2097152) error() }
  END {
    if (bad) exit 1
    pos=1; value("",0); ws()
    if (bad || pos<=length(input) || !rootobject || !assetsarray) exit 1
    if (tagtype!="string" || tag !~ /^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$/ || drafttype!="false") exit 1
    matches=0
    for (i in names) if (names[i]==wanted) { selected=i; matches++ }
    if (matches!=1 || nametypes[selected]!="string" || hashtypes[selected]!="string" || sizetypes[selected]!="number" || urltypes[selected]!="string") exit 1
    hash=hashes[selected]
    if (substr(hash,1,7)!="sha256:" || length(hash)!=71 || substr(hash,8) ~ /[^a-f0-9]/) exit 1
    if (sizes[selected] !~ /^[1-9][0-9]*$/ || length(sizes[selected])>12) exit 1
    expected="https://github.com/MoonWX/oss-transfer/releases/download/" tag "/" wanted
    if (urls[selected]!=expected) exit 1
    printf "%s\t%s\t%s\t%s\n",tag,substr(hash,8),sizes[selected],urls[selected]
  }' "$1"
}

transfer_source_fetch() {
  curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 600 --retry 2 --max-filesize "$3" "$1" -o "$2"
}

transfer_source_member() {
  local archive=$1 member=$2 destination=$3 entry
  entry=$(LC_ALL=C tar -tvzf "$archive" -- "$member") || return 1
  [[ "$entry" == -* && "$entry" != *$'\n'* ]] || return 1
  tar -xOzf "$archive" -- "$member" > "$destination"
}

transfer_source_text() { if [[ "${OSS_TRANSFER_INSTALL_LANG:-en}" == zh ]]; then printf '%s\n' "$2"; else printf '%s\n' "$1"; fi; }

# A proxy or a stale mirror may serve a different, valid release for a pinned
# URL. Check before fetching any program, including the native installer.
transfer_check_version() {
  local requested=$1 actual=$2 directory=$3
  [[ "$requested" == latest || "$requested" == "$actual" ]] && return 0
  if [[ -n "$directory" ]]; then
    transfer_source_error "$(transfer_source_text "Local release files are version $actual, not $requested; remove --version or use --source to download" "本地安装包版本为 ${actual}，不是 ${requested}；请去掉 --version，或使用 --source 在线下载")"
  else
    transfer_source_error "$(transfer_source_text "Requested v$requested but the download source returned v$actual. Check the release URL or choose another source." "指定版本为 v${requested}，下载源返回了 v${actual}。请检查下载地址或更换下载源。")"
  fi
}

# Verify a platform archive through its internal SHA256SUMS and VERSION, then
# write manifest.tsv beside it in WORK. An empty expected version accepts the
# version recorded in the archive (an offline copy has no external metadata).
transfer_archive_manifest() (
  set -o pipefail
  local work=$1 platform=$2 arch=$3 digest=$4 size=$5 expected_version=$6
  local root=oss-transfer-$platform-$arch name actual version commit role payload expected length
  name=$root.tar.gz
  transfer_source_member "$work/$name" "$root/VERSION" "$work/VERSION" && transfer_source_member "$work/$name" "$root/SHA256SUMS" "$work/SHA256SUMS" || { transfer_source_error 'Invalid archive metadata members'; return 1; }
  [[ $(wc -c < "$work/VERSION") -lt 4096 && $(wc -c < "$work/SHA256SUMS") -lt 4096 ]] || { transfer_source_error 'Archive metadata too large'; return 1; }
  actual=$(awk -v platform="$platform/$arch" -v version="$expected_version" '
    { separator=index($0,": "); if (!separator) exit 1; key=substr($0,1,separator-1); value=substr($0,separator+2); if (key in fields) exit 1; fields[key]=value }
    END {
      if (version!="" && fields["Version"]!=version) exit 1
      if (fields["Version"] !~ /^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$/ || fields["Platform"]!=platform || length(fields["FullCommit"])!=40 || fields["FullCommit"] ~ /[^a-f0-9]/) exit 1
      print fields["Version"] "\t" fields["FullCommit"]
    }
  ' "$work/VERSION") || { transfer_source_error 'Archive identity does not match the release'; return 1; }
  IFS=$'\t' read -r version commit <<< "$actual" || return 1
  # Exactly three executables and VERSION are checksummed by scripts/build.sh.
  awk '
    NF!=2 { bad=1; exit 1 }
    { hash=$1; name=$2; sub(/^\*/,"",name); if (length(hash)!=64 || hash ~ /[^a-f0-9]/ || name !~ /^(oss-transfer-(master|agent|cli)|VERSION)$/ || name in seen) { bad=1; exit 1 }; seen[name]=1; print name "\t" hash; count++ }
    END { if (bad || count!=4) exit 1 }
  ' "$work/SHA256SUMS" > "$work/checksums.tsv" || { transfer_source_error 'Invalid internal checksum manifest'; return 1; }
  expected=$(awk -F '\t' '$1=="VERSION" {print $2}' "$work/checksums.tsv")
  [[ $(transfer_source_sha256 "$work/VERSION") == "$expected" ]] || { transfer_source_error 'Archive VERSION checksum mismatch'; return 1; }
  printf 'format\toss-transfer-go-v1\nversion\t%s\ncommit\t%s\n' "$version" "$commit" > "$work/manifest.tsv" || return 1
  for role in master agent cli; do
    payload=oss-transfer-$role
    transfer_source_member "$work/$name" "$root/$payload" "$work/$payload" || { transfer_source_error "Invalid archive executable: $role"; return 1; }
    expected=$(awk -F '\t' -v name="$payload" '$1==name {print $2}' "$work/checksums.tsv")
    [[ $(transfer_source_sha256 "$work/$payload") == "$expected" ]] || { transfer_source_error "Archive executable checksum mismatch: $role"; return 1; }
    length=$(wc -c < "$work/$payload" | tr -d '[:space:]') || return 1
    [[ "$length" != 0 ]] || { transfer_source_error "Empty archive executable: $role"; return 1; }
    printf 'file\t%s\t%s\t%s\t%s-%s-%s\t%s\t%s\n' "$platform" "$arch" "$role" "$payload" "$platform" "$arch" "$expected" "$length" >> "$work/manifest.tsv" || return 1
  done
  printf 'archive\t%s\t%s\t%s\t%s\t%s\n' "$platform" "$arch" "$name" "$digest" "$size" >> "$work/manifest.tsv"
)

transfer_asset_row() {
  local path=$1 name=$2 hash size
  [[ -s "$path" ]] || { transfer_source_error "Empty installer: $name"; return 1; }
  hash=$(transfer_source_sha256 "$path") || return 1
  size=$(wc -c < "$path" | tr -d '[:space:]') || return 1
  printf 'asset\t%s\t%s\t%s\n' "$name" "$hash" "$size"
}

# Produce a local package directory for the existing native installer. The
# archive digest comes from GitHub; the installer is pinned to the FullCommit
# recorded inside that verified archive, never to a moving branch or latest.
transfer_github_prepare() (
  set -o pipefail
  local requested=${1#v} platform=$2 arch=$3 destination=$4
  local name root api tag digest size url actual commit installer installer_path
  case "$platform/$arch" in
    linux/amd64|linux/arm64|linux/armv7|linux/riscv64|linux/loong64|darwin/amd64|darwin/arm64|freebsd/amd64|freebsd/arm64) ;;
    *) transfer_source_error 'Unsupported GitHub release platform'; return 1;;
  esac
  [[ "$requested" == latest || "$requested" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || { transfer_source_error 'Invalid GitHub release version'; return 1; }
  [[ -d "$destination" && ! -L "$destination" ]] || { transfer_source_error 'Package directory must be a regular directory'; return 1; }
  root=oss-transfer-$platform-$arch
  name=$root.tar.gz
  transfer_download_work=$(mktemp -d "$destination/.github-download.XXXXXX") || return 1
  trap 'rm -rf -- "$transfer_download_work"' EXIT
  api=https://api.github.com/repos/MoonWX/oss-transfer/releases/latest
  [[ "$requested" == latest ]] || api=https://api.github.com/repos/MoonWX/oss-transfer/releases/tags/v$requested
  transfer_source_fetch "$api" "$transfer_download_work/release.json" 2097152 || { transfer_source_error 'Cannot fetch GitHub release metadata'; return 1; }
  actual=$(transfer_github_metadata "$transfer_download_work/release.json" "$name") || { transfer_source_error 'Invalid GitHub release metadata or missing archive checksum'; return 1; }
  IFS=$'\t' read -r tag digest size url <<< "$actual" || return 1
  [[ "$requested" == latest || "$tag" == v$requested ]] || { transfer_source_error 'GitHub release version mismatch'; return 1; }
  transfer_source_fetch "$url" "$transfer_download_work/$name" "$size" || { transfer_source_error 'Cannot download GitHub release archive'; return 1; }
  [[ $(wc -c < "$transfer_download_work/$name" | tr -d '[:space:]') == "$size" && $(transfer_source_sha256 "$transfer_download_work/$name") == "$digest" ]] || { transfer_source_error 'GitHub archive checksum mismatch'; return 1; }
  transfer_archive_manifest "$transfer_download_work" "$platform" "$arch" "$digest" "$size" "${tag#v}" || return 1
  commit=$(awk -F '\t' '$1=="commit" {print $2}' "$transfer_download_work/manifest.tsv")
  # Keep all installers at the verified archive commit. A Master retains these
  # files to install Agents without requiring their hosts to reach the internet.
  for installer in native-install.sh install.sh Install.ps1; do
    case "$installer" in
      native-install.sh) installer_path=deploy/native/install.sh;;
      Install.ps1) installer_path=deploy/native/Install.ps1;;
      *) installer_path=install.sh;;
    esac
    if ! transfer_source_fetch "https://raw.githubusercontent.com/MoonWX/oss-transfer/$commit/$installer_path" "$transfer_download_work/$installer" 1048576; then
      [[ "$installer_path" == deploy/native/* ]] && transfer_source_fetch "https://raw.githubusercontent.com/MoonWX/oss-transfer/$commit/deploy/go/${installer_path#deploy/native/}" "$transfer_download_work/$installer" 1048576 || { transfer_source_error "Cannot fetch the versioned native installer: $installer"; return 1; }
    fi
    transfer_asset_row "$transfer_download_work/$installer" "$installer" >> "$transfer_download_work/manifest.tsv" || return 1
  done
  for name in "$name" manifest.tsv native-install.sh install.sh Install.ps1; do
    [[ ! -e "$destination/$name" && ! -L "$destination/$name" ]] || { transfer_source_error 'Package directory already contains release files'; return 1; }
  done
  mv "$transfer_download_work/$root.tar.gz" "$transfer_download_work/manifest.tsv" "$transfer_download_work/native-install.sh" "$transfer_download_work/install.sh" "$transfer_download_work/Install.ps1" "$destination/"

)

# Offline variant: build manifest.tsv for this host's platform archive copied
# from a GitHub Release, without any network access. The archive's internal
# SHA256SUMS and VERSION are still verified. Prefer installer contents from
# the invoking script over unverified files next to the archive.
transfer_local_prepare() {
  transfer_prepare_archive "$1/oss-transfer-$2-$3.tar.gz" "$2" "$3" "$4" '' '' "${@:5}"
}

# Validate the private copy before extracting anything. A cached archive is
# pinned by the installation record, independently of SHA256SUMS inside it.
transfer_prepare_archive() (
  set -o pipefail
  local archive=$1 platform=$2 arch=$3 destination=$4 want_hash=$5 want_size=$6
  local source name installer candidate index digest size
  local -a fallbacks=("${@:7}")
  name=oss-transfer-$platform-$arch.tar.gz
  source=$(dirname "$archive") || return 1
  [[ -d "$destination" && ! -L "$destination" ]] || { transfer_source_error 'Package directory must be a regular directory'; return 1; }
  if [[ ! -f "$archive" || -L "$archive" ]]; then
    transfer_source_error "$(transfer_source_text \
      "Missing $name in $source. Put install.sh and $name from the same release together. Add manifest.tsv to verify the archive." \
      "$source 中缺少 ${name}。请将同一版本的 install.sh 和 ${name} 放在一起。可同时放入 manifest.tsv 校验压缩包。")"
    return 1
  fi
  transfer_download_work=$(mktemp -d "$destination/.local-package.XXXXXX") || return 1
  trap 'rm -rf -- "$transfer_download_work"' EXIT
  cp "$archive" "$transfer_download_work/$name" || return 1
  size=$(wc -c < "$transfer_download_work/$name" | tr -d '[:space:]') || return 1
  digest=$(transfer_source_sha256 "$transfer_download_work/$name") || return 1
  if [[ ( -n "$want_hash" && "$digest" != "$want_hash" ) || ( -n "$want_size" && "$size" != "$want_size" ) ]]; then
    transfer_source_error "$(transfer_source_text 'Archive checksum mismatch' '安装包大小或 SHA-256 不匹配')"
    return 1
  fi
  transfer_archive_manifest "$transfer_download_work" "$platform" "$arch" "$digest" "$size" '' || return 1
  for installer in native-install.sh install.sh Install.ps1; do
    candidate=
    for ((index = 0; index + 1 < ${#fallbacks[@]}; index += 2)); do
      if [[ "${fallbacks[index]}" == "$installer" && -f "${fallbacks[index+1]}" && ! -L "${fallbacks[index+1]}" ]]; then
        candidate=${fallbacks[index+1]}
        break
      fi
    done
    if [[ -z "$candidate" && -f "$source/$installer" && ! -L "$source/$installer" ]]; then candidate=$source/$installer; fi
    [[ -n "$candidate" ]] || continue
    cp "$candidate" "$transfer_download_work/$installer" || return 1
    transfer_asset_row "$transfer_download_work/$installer" "$installer" >> "$transfer_download_work/manifest.tsv" || return 1
  done
  for installer in "$name" manifest.tsv native-install.sh install.sh Install.ps1; do
    [[ ! -e "$destination/$installer" && ! -L "$destination/$installer" ]] || { transfer_source_error 'Package directory already contains release files'; return 1; }
    [[ ! -e "$transfer_download_work/$installer" ]] || mv "$transfer_download_work/$installer" "$destination/" || return 1
  done
)

# Offline bundles: use release files beside the installer, then in the current
# directory. A piped installer has no file of its own and keeps downloading.
transfer_local_package_dir() {
  local script=$1 platform=$2 arch=$3 directory
  [[ -n "$script" && -f "$script" ]] || return 1
  for directory in "$(cd "$(dirname "$script")" && pwd -P)" "$(pwd -P)"; do
    if [[ -f "$directory/manifest.tsv" && ! -L "$directory/manifest.tsv" ]] ||
       [[ -f "$directory/oss-transfer-$platform-$arch.tar.gz" && ! -L "$directory/oss-transfer-$platform-$arch.tar.gz" ]]; then
      printf '%s\n' "$directory"
      return 0
    fi
  done
  return 1
}

# shellcheck shell=bash
# Shared by the standalone Unix installers. Succeeds when release version $1
# has lower Semantic Versioning precedence than $2 (4.1.41 < 4.2.0-rc.1 <
# 4.2.0). Build metadata is ignored; an unparsable version never compares.
transfer_version_older() {
  LC_ALL=C awk -v left="$1" -v right="$2" '
  function parse(value, parts,   dash, core, fields, i) {
    sub(/\+.*/, "", value)
    dash = index(value, "-")
    if (dash) { parts["pre"] = substr(value, dash + 1); core = substr(value, 1, dash - 1) }
    else { parts["pre"] = ""; core = value }
    if (split(core, fields, ".") != 3) return 0
    for (i = 1; i <= 3; i++) { if (fields[i] !~ /^[0-9]+$/) return 0; parts[i] = fields[i] + 0 }
    return dash == 0 || parts["pre"] ~ /^[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*$/
  }
  function prerelease_before(x, y,   xs, ys, nx, ny, i, xn, yn) {
    nx = split(x, xs, "."); ny = split(y, ys, ".")
    for (i = 1; i <= nx && i <= ny; i++) {
      xn = xs[i] ~ /^[0-9]+$/; yn = ys[i] ~ /^[0-9]+$/
      if (xn && yn) { if (xs[i] + 0 != ys[i] + 0) return xs[i] + 0 < ys[i] + 0 }
      else if (xn != yn) return xn
      else if (xs[i] "" != ys[i] "") return xs[i] "" < ys[i] ""
    }
    return nx < ny
  }
  BEGIN {
    if (!parse(left, a) || !parse(right, b)) exit 1
    for (i = 1; i <= 3; i++) if (a[i] != b[i]) exit !(a[i] < b[i])
    if (a["pre"] == b["pre"] || a["pre"] == "") exit 1
    if (b["pre"] == "") exit 0
    exit !prerelease_before(a["pre"], b["pre"])
  }'
}

# END embedded download source
role=
original_args=("$@")
release_url=
package_dir=
source=auto
requested_version=latest
adopt_config=
cli_path=
replace_cli=0
had_cli=0
had_cli_sidecars=0
had_data_cli_connections=0
cli_changed=0
cli_migrated=0
root_dir=
install_dir=
config_dir=
data_dir=
backup_dir=
service_name=
listen=0.0.0.0:1685
master_url=
token_stdin=0
switch_master=0
upgrade=0
uninstall=0
install_queue=0
background=0
background_action=''
dry_run=0
keep_data=0
force=0
yes=0
user_service=0
startup_timeout=120
local_stage=
lang=${OSS_TRANSFER_INSTALL_LANG:-}
# Service definition locations; isolated tests replace them.
systemd_unit_dir=/etc/systemd/system
rc_dir=/usr/local/etc/rc.d
pid_dir=/var/run
say() { if [[ "${lang:-en}" == zh ]]; then printf '%s\n' "$2"; else printf '%s\n' "$1"; fi; }
# A calling installer passes a private file in OSS_TRANSFER_INSTALL_RESULT to
# learn whether this run changed anything ("installed") or not ("unchanged").
report_result() {
  local file=${OSS_TRANSFER_INSTALL_RESULT:-}
  [[ "$file" == /* && -f "$file" && ! -L "$file" ]] || return 0
  printf '%s\t%s\n' "$1" "${service_name:-}" >> "$file" || true
}
usage() {
  cat <<'EOF'
Usage: bash install.sh [--role master|agent] [--upgrade] [options]
  --lang en|zh         Output language (default: system locale)
  --release-url URL    Release directory (default: public latest)
  --source auto|github|jdoss|jdoss-internal  Download source (default: jdoss-internal where JD Cloud's Beijing internal network is reachable, otherwise by public IP location)
  --version VERSION   Release version (default: latest)
  --package-dir DIR    Install verified files from a local release directory
  --upgrade            Back up and upgrade an existing installation
  --install-queue      Add the bundled queue component offline, without a restart.
                       Automatic for Linux and macOS amd64/arm64 Masters.
                       Use --cli-path for a matching CLI in another directory.
  --adopt-config FILE   Install a service for stopped, existing Go data
  --cli-path FILE       CLI location (default: global when available)
  --replace-cli         Back up and replace an existing unmanaged CLI
  --listen HOST:PORT   Master listener (default 0.0.0.0:1685; first install only)
  --master-url URL     Master URL for Agent enrollment or rejoining
  --token-stdin        Read the Agent invitation token from standard input
  --switch-master      Confirm a fresh Agent for another cluster, keeping old data
                       Requires a new invitation. --yes alone never switches.
  --service-name NAME  Isolated service name
  --root-dir DIR       Keep programs, configuration and data under one directory
  --install-dir DIR --config-dir DIR --data-dir DIR --backup-dir DIR
  --user               Linux: current-user background process. macOS: LaunchAgent
  --startup-timeout N  Readiness timeout, 10–600 seconds (default 120)
  --force              Reinstall the same version, or install a version older than
                       the one that last used the existing data
  --yes                Skip routine prompts. Switching clusters still needs confirmation.

Uninstall: bash install.sh --uninstall [--role master|agent] [--keep-data] [--dry-run] [--yes]
  --dry-run           Show the uninstall plan without stopping a service or deleting files
  Lists, then removes the services, programs, installation records, CLI and
  (unless --keep-data) configuration, data and upgrade backups. Only
  installations recorded by this installer are touched; --service-name,
  --root-dir, --install-dir and --user select one of them.
EOF
}
fail() { printf 'Error: %s\n' "$*" >&2; exit 1; }
while (($#)); do
  case "$1" in
    --version) (($# >= 2)) || fail 'Missing value: --version'; requested_version=$2; shift 2;;
    --lang|--role|--source|--release-url|--package-dir|--adopt-config|--cli-path|--root-dir|--install-dir|--config-dir|--data-dir|--backup-dir|--service-name|--listen|--master-url|--startup-timeout)
      (($# >= 2)) || fail "Missing value: $1"
      key=${1#--}; key=${key//-/_}; printf -v "$key" '%s' "$2"; shift 2 ;;
    --token-stdin) token_stdin=1; shift;;
    --switch-master) switch_master=1; shift;;
    --upgrade) upgrade=1; shift;;
    --uninstall) uninstall=1; shift;;
    --install-queue) install_queue=1; shift;;
    --background-action)
      [[ "${2:-}" =~ ^(start|stop|restart|status)$ ]] || fail 'Invalid background action'
      background_action=$2; shift 2;;
    --dry-run) dry_run=1; shift;;
    --keep-data) keep_data=1; shift;;
    --force) force=1; shift;;
    --replace-cli) replace_cli=1; shift;;
    --yes) yes=1; shift;;
    --user) user_service=1; shift;;
    --help|-h) usage; exit 0;;
    *) fail "Unknown option: $1";;
  esac
done
if [[ -z "$lang" ]]; then
  case "${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}" in zh*) lang=zh;; *) lang=en;; esac
fi
[[ "$lang" == en || "$lang" == zh ]] || fail '--lang must be en or zh'
export OSS_TRANSFER_INSTALL_LANG=$lang
[[ -z "$role" || "$role" == master || "$role" == agent ]] || fail 'Role must be master or agent'
[[ -z "$adopt_config" || "$upgrade" == 0 ]] || fail 'Choose --adopt-config or --upgrade'
if ((switch_master)); then
  [[ "$role" == agent && -n "$master_url" && -z "$background_action" ]] && ((upgrade == 0 && force == 0 && uninstall == 0 && install_queue == 0)) ||
    fail "$(say 'Use --switch-master only with a new Agent invitation, without --upgrade or --force.' '请使用新 Agent 邀请切换集群，去掉 --upgrade 和 --force。')"
fi
if ((install_queue)); then
  [[ "${role:-master}" == master && "$source" == auto && "$requested_version" == latest && "$listen" == 0.0.0.0:1685 && "$startup_timeout" == 120 &&
     -z "$adopt_config$release_url$package_dir$master_url$config_dir$data_dir$backup_dir" ]] &&
    ((uninstall == 0 && upgrade == 0 && force == 0 && dry_run == 0 && keep_data == 0 && replace_cli == 0 && token_stdin == 0)) ||
    fail "$(say 'Use --install-queue separately on a native Master.' '请在原生 Master 上单独使用 --install-queue。')"
  role=master
elif ((uninstall)); then
  # Uninstalling never downloads or installs anything.
  [[ "$source" == auto && "$listen" == 0.0.0.0:1685 && "$startup_timeout" == 120 && "$upgrade" == 0 && "$force" == 0 && "$replace_cli" == 0 && "$token_stdin" == 0 && -z "$adopt_config$release_url$package_dir$cli_path$master_url$config_dir$data_dir$backup_dir" && "$requested_version" == latest ]] ||
    fail "$(say '--uninstall accepts only --role, --dry-run, --keep-data, --service-name, --root-dir, --install-dir, --user, --lang and --yes' '--uninstall 只能与 --role、--dry-run、--keep-data、--service-name、--root-dir、--install-dir、--user、--lang 和 --yes 一起使用')"
elif ((dry_run)); then
  fail "$(say '--dry-run requires --uninstall' '--dry-run 需与 --uninstall 一起使用')"
elif ((keep_data)); then
  fail "$(say '--keep-data is used with --uninstall' '--keep-data 需与 --uninstall 一起使用')"
fi
if [[ ! "$startup_timeout" =~ ^[0-9]+$ ]] || ((startup_timeout < 10 || startup_timeout > 600)); then fail 'Invalid readiness timeout'; fi
[[ "$source" == auto || "$source" == github || "$source" == jdoss || "$source" == jdoss-internal ]] || fail '--source must be auto, github, jdoss or jdoss-internal'
requested_version=${requested_version#v}
[[ "$requested_version" == latest || "$requested_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] || fail 'Invalid version'
release_url=$(transfer_release_url "$release_url")
[[ -z "$release_url" || -z "$package_dir" ]] || fail 'Choose --release-url or --package-dir'
os=$(uname -s)
case "$os" in
  Linux) platform=linux;;
  Darwin) platform=darwin;;
  FreeBSD) platform=freebsd; ((user_service == 0)) || fail '--user is macOS only';;
  *) fail 'Supported platforms: Linux, macOS and FreeBSD';;
esac
case "$(uname -m)" in x86_64|amd64) arch=amd64;; arm64|aarch64) arch=arm64;; armv7l|armv7) arch=armv7;; riscv64) arch=riscv64;; loongarch64|loong64) arch=loong64;; *) fail 'Unsupported CPU architecture';; esac
if ((user_service == 0)) && [[ $(id -u) != 0 ]]; then fail 'Run this installer as root'; fi
if [[ -z "${background_action:-}" ]] && ((uninstall == 0 && install_queue == 0)); then
  transfer_require_tools awk dirname mktemp wc tr
  if [[ -n "$package_dir" ]]; then transfer_require_tools cp; fi
fi
safe_path() {
  local value=$1 part=$1 target
  [[ "$value" == /* && "$value" != / && "$value" != *'/../'* && "$value" != *'/./'* && "$value" != */ && "$value" != */. && "$value" != */.. && "$value" != *'//'* ]] || fail "Use a clean absolute path: $value"
  [[ "$value" != *[$'\n\r\t"\\%$`']* ]] || fail 'Unsupported character in installation path'
  while [[ "$part" != / ]]; do
    if [[ -L "$part" ]]; then
      target=$(readlink "$part")
      if [[ "$platform" != darwin || ! "$part" =~ ^/(var|tmp|etc)$ || "$target" != "private$part" && "$target" != "/private$part" ]]; then fail "Symlink in installation path: $part"; fi
    fi
    [[ ! -e "$part" || -d "$part" ]] || fail "Not a directory: $part"
    part=$(dirname "$part")
  done
}
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | awk '{print $1}'; elif [[ -x /sbin/sha256 ]]; then /sbin/sha256 -q "$1"; else shasum -a 256 "$1" | awk '{print $1}'; fi; }
# Read existing service definitions without evaluating their contents. This also
# discovers older installations with custom directories or service names.
metadata_field() { awk -F '\t' -v key="$2" '$1==key {print $2}' "$1"; }
# Configuration values are discovery hints only. The downloaded binary validates
# the complete JSON and confirms all paths before any existing file is changed.
config_field() {
  LC_ALL=C sed -nE 's/.*"'"$2"'"[[:space:]]*:[[:space:]]*"([^"\\]*)".*/\1/p' "$1"
}
# Print one unit property. systemd 219 (CentOS 7 / RHEL 7) has no
# `systemctl show --value`; every version prints NAME=VALUE for -p NAME.
systemd_property() {
  local output
  output=$(systemctl show "$1" -p "$2") || return 1
  printf '%s\n' "$output" | awk -v key="$2=" 'index($0, key) == 1 && !found {found=1; print substr($0, length(key) + 1)}'
}
# The running systemd's version, 0 when it cannot be told.
systemd_version() {
  local version
  version=$(systemctl --version 2>/dev/null | awk 'NR == 1 {print $2 + 0}') || version=0
  printf '%s\n' "${version:-0}"
}
# A service may open a million files: each object moving at once holds up to
# six descriptors. systemd 227 added TasksMax; the Agent bounds its blocked
# file calls to a third of it, and an older systemd sets no task limit.
systemd_limits() {
  printf 'LimitNOFILE=1048576\n'
  if (( $(systemd_version) >= 227 )); then printf 'TasksMax=4096\n'; fi
}
# A managed Agent may have a mount guard even when its shared disk is
# offline. Accept only this one, literal setting, never a general override.
# Compare the bytes to systemd's effective value instead of sourcing the file.
systemd_mount_guard() {
  local LC_ALL=C path env name rule spec point seen=:
  local -a mounts
  path=$(systemd_property "$service_name" DropInPaths) || return 1
  [[ -n "$path" ]] || return 0
  [[ "$role" == agent && "$upgrade" == 1 && "$user_service" == 0 && -f "$metadata" ]] || return 1
  name=${path##*/}
  [[ "$path" == "$unit.d/$name" && "$name" =~ ^[a-zA-Z0-9_-]+[.]conf$ ]] || return 1
  transfer_trusted_file "$path" || return 1
  [[ $(systemd_property "$service_name" FragmentPath) == "$unit" &&
     $(systemd_property "$service_name" NeedDaemonReload) == no ]] || return 1
  env=$(systemd_property "$service_name" Environment) || return 1
  rule='(/[a-zA-Z0-9_.+-]+)+=[a-zA-Z0-9_.+-]+'
  [[ "$env" =~ ^OSS_TRANSFER_REQUIRED_MOUNTS=$rule(:$rule)*$ ]] || return 1
  IFS=: read -r -a mounts <<< "${env#*=}"
  for spec in "${mounts[@]}"; do
    point=${spec%=*}
    [[ "$point/" != */./* && "$point/" != */../* && "$seen" != *":$point:"* ]] || return 1
    seen+="$point:"
  done
  cmp -s "$path" <(printf '[Service]\nEnvironment=%s\n' "$env") || return 1
  printf '%s\n%s\n' "$path" "$env"
}
verify_mount_guard() {
  local current
  current=$(systemd_mount_guard) || return 1
  [[ "$current" == "$mount_guard" ]]
}
default_root() {
  if [[ "$platform" == linux && "${user_service:-0}" == 1 ]]; then printf '%s/.local/share/oss-transfer\n' "$HOME"
  elif [[ "$platform" == linux ]]; then printf '/opt/oss-transfer\n'
  elif [[ "$platform" == freebsd ]]; then printf '/usr/local/lib/oss-transfer\n'
  elif ((user_service)); then printf '%s/Library/Application Support/OSS Transfer\n' "$HOME"
  else printf '/Library/Application Support/OSS Transfer\n'; fi
}
# Collect installer-managed installations into candidates. Installation
# metadata (install.tsv) is the record of ownership; service definitions only
# lead to installations with custom directories.
add_candidate() {
  local directory=$1 existing item_role item_name
  [[ -f "$directory/install.tsv" && ! -L "$directory/install.tsv" ]] || return 0
  item_role=$(metadata_field "$directory/install.tsv" role)
  item_name=$(metadata_field "$directory/install.tsv" serviceName)
  [[ "$item_role" == master || "$item_role" == agent ]] || return 0
  [[ -z "$want_role" || "$want_role" == "$item_role" ]] || return 0
  [[ -z "$want_service" || "$want_service" == "$item_name" ]] || return 0
  for existing in ${candidates[@]+"${candidates[@]}"}; do [[ "$existing" != "$directory" ]] || return 0; done
  candidates+=("$directory")
}
discover_installations() {
  local want_role=$1 want_service=$2 item_role definition definitions installed_binary directory
  candidates=()
  for item_role in master agent; do
    if [[ "$platform" == linux ]]; then
      add_candidate "$root_dir/$item_role/bin"
      if ((root_explicit == 0)); then
        add_candidate "/opt/oss-transfer/$item_role"
        add_candidate "/opt/oss-transfer-go/$item_role"
      fi
    elif [[ "$platform" == freebsd ]]; then add_candidate "$root_dir/$item_role/bin"; if ((root_explicit == 0)); then add_candidate "/usr/local/lib/oss-transfer/$item_role"; fi
    elif ((user_service)); then add_candidate "$root_dir/$item_role/bin"
    else add_candidate "$root_dir/$item_role/bin"; if ((root_explicit == 0)); then add_candidate "/usr/local/lib/oss-transfer/$item_role"; fi; fi
  done
  if ((root_explicit)); then :
  elif [[ "$platform" == linux ]]; then
    for definition in "$systemd_unit_dir"/*.service; do
      [[ -f "$definition" && ! -L "$definition" ]] || continue
      installed_binary=$(sed -nE 's#^ExecStart="([^"]*/oss-transfer-(master|agent))" .*#\1#p' "$definition")
      [[ -z "$installed_binary" ]] || add_candidate "$(dirname "$installed_binary")"
    done
  elif [[ "$platform" == freebsd ]]; then
    for definition in "$rc_dir"/*; do
      [[ -f "$definition" && ! -L "$definition" ]] || continue
      directory=$(sed -n 's/^# oss-transfer-install: //p' "$definition")
      [[ -z "$directory" ]] || add_candidate "$directory"
    done
  else
    if ((user_service)); then definitions="$HOME/Library/LaunchAgents"; else definitions=/Library/LaunchDaemons; fi
    for definition in "$definitions"/*.plist; do
      [[ -f "$definition" && ! -L "$definition" ]] || continue
      installed_binary=$(/usr/libexec/PlistBuddy -c 'Print :ProgramArguments:0' "$definition" 2>/dev/null || true)
      case "$installed_binary" in */oss-transfer-master|*/oss-transfer-agent) add_candidate "$(dirname "$installed_binary")";; esac
    done
  fi
}
# The optional driver lives in the platform CLI. Export it beside the Master
# so publication is atomic even when TMPDIR is on a different filesystem.
queue_stage=
queue_path=
queue_sha=
queue_previous=
queue_changed=0
queue_supported() {
  [[ "$role" == master && ( "$platform" == linux || "$platform" == darwin ) && ( "$arch" == amd64 || "$arch" == arm64 ) ]] &&
    ! transfer_version_older "$version" 4.1.51
}
clean_queue_stage() {
  if [[ -n "${queue_stage:-}" ]]; then rm -rf -- "$queue_stage"; fi
}
# Only the program and its identity are consumed. Never treat names from the
# checksum file as paths or execute an existing, unidentified companion.
queue_digest() {
  local folder=$1 name digest
  [[ -d "$folder" && ! -L "$folder" && -f "$folder/SHA256SUMS" && ! -L "$folder/SHA256SUMS" ]] || return 1
  for name in VERSION oss-transfer-queue; do
    [[ -f "$folder/$name" && ! -L "$folder/$name" ]] || return 1
    digest=$(awk -v name="$name" '$2==name && NF==2 {print $1}' "$folder/SHA256SUMS") || return 1
    [[ "$digest" =~ ^[a-f0-9]{64}$ && $(sha256 "$folder/$name") == "$digest" ]] || return 1
  done
  printf '%s\n' "$digest"
}
queue_is_current() {
  local digest
  [[ -x "$queue_path" && -f "$metadata" && ! -L "$metadata" ]] && transfer_trusted_file "$queue_path" || return 1
  digest=$(metadata_field "$metadata" queueSHA256)
  [[ "$digest" =~ ^[a-f0-9]{64}$ && $(sha256 "$queue_path") == "$digest" ]]
}
export_queue() {
  # Older CLIs discover the Master even for this offline subcommand. Supply
  # a loopback origin so a missing or stale connection file cannot block it.
  OSS_TRANSFER_MASTER_SERVER=http://127.0.0.1:1 OSS_TRANSFER_LANG=en "$1" queue export "$2"
}
prepare_queue() {
  local program=$1 cli=$2 bundle revision recorded='' old_cli
  queue_path=$install_dir/oss-transfer-queue
  if [[ -L "$queue_path" || -e "$queue_path" && ! -f "$queue_path" ]]; then
    fail "$(say "Unsafe queue component path: $queue_path" "队列组件路径不是普通文件：$queue_path")"
  fi
  queue_stage=$(mktemp -d "$install_dir/.queue.XXXXXXXX")
  bundle=$queue_stage/export
  if ! export_queue "$cli" "$bundle" >"$queue_stage/export.log" 2>&1; then
    if ((install_queue == 0)) && [[ ! -e "$queue_path" ]] && grep -Fq 'This CLI does not include the queue component.' "$queue_stage/export.log"; then
      say 'This CLI has no external queue component. Skipping it.' '此 CLI 不含外部队列组件，已跳过。' >&2
      return 0
    fi
    fail "$(say 'Cannot export the queue component. Check free space and use the CLI from the same official package as the Master.' '无法导出队列组件。请检查磁盘空间，并使用与 Master 同一正式包中的 CLI。')"
  fi
  queue_sha=$(queue_digest "$bundle") || fail "$(say 'Queue component checksum mismatch.' '队列组件校验失败。')"
  queue_identity=$("$program" --version)
  "$cli" --version --json > "$queue_stage/cli.json"
  revision=$(awk '$1=="Commit:" {print $2}' "$bundle/VERSION")
  [[ -n "$revision" && "$queue_identity" == "oss-transfer-master $version ($revision, built "* &&
     $(awk '$1=="Version:" {print $2}' "$bundle/VERSION") == "$version" &&
     $(awk '$1=="Platform:" {print $2}' "$bundle/VERSION") == "$platform/$arch" &&
     $(config_field "$queue_stage/cli.json" version) == "$version" &&
     $(config_field "$queue_stage/cli.json" commit) == "$revision" &&
     $("$bundle/oss-transfer-queue" --version) == "oss-transfer-queue $version ($revision) "* ]] ||
    fail "$(say 'Master, CLI and queue component builds differ. Use the same platform package.' 'Master、CLI 和队列组件的版本、提交号或平台不符，请使用同一平台包。')"
  chmod 755 "$bundle/oss-transfer-queue"
  if [[ -f "$queue_path" ]]; then
    transfer_trusted_file "$queue_path" || fail "$(say "Unsafe queue component permissions: $queue_path" "队列组件权限不安全：$queue_path")"
    queue_previous=$(sha256 "$queue_path")
    if [[ "$queue_previous" == "$queue_sha" && -x "$queue_path" ]]; then return 0; fi
    if [[ -f "$metadata" && ! -L "$metadata" ]]; then recorded=$(metadata_field "$metadata" queueSHA256); fi
    if [[ "$queue_previous" != "$recorded" ]]; then
      # Older scripts did not record the driver. Accept a manual export only
      # if it is byte-for-byte identical to the old managed CLI's payload.
      old_cli=${previous_cli:-}
      [[ "$cli" != "$cli_path" && -z "$recorded" && -n "$old_cli" && "$old_cli" == "$cli_path" ]] &&
        transfer_trusted_file "$metadata" && transfer_trusted_file "$old_cli" &&
        export_queue "$old_cli" "$queue_stage/old" >/dev/null 2>&1 &&
        [[ $(queue_digest "$queue_stage/old") == "$queue_previous" ]] ||
        fail "$(say "Unrecognized file kept at $queue_path. Check it and move it aside before retrying." "已保留来源不明的文件 ${queue_path}，请核实并移走后重试。")"
    fi
  fi
}
publish_queue() {
  local ready=$queue_stage/export/oss-transfer-queue
  if [[ -n "$queue_previous" ]]; then
    [[ -f "$queue_path" && ! -L "$queue_path" && $(sha256 "$queue_path") == "$queue_previous" ]] || return 1
    if [[ "$queue_previous" == "$queue_sha" && -x "$queue_path" ]]; then return 0; fi
    mv -f "$ready" "$queue_path" || return 1
  elif [[ "$platform" == linux ]]; then
    ln -T "$ready" "$queue_path" || return 1
  else
    ln -h "$ready" "$queue_path" && [[ "$ready" -ef "$queue_path" ]] || return 1
  fi
  queue_changed=1
}
# Repair only the companion of an installed Master, without a release lookup,
# service-manager calls, a database backup, or rewriting the CLI and config.
repair_queue() {
  local original
  safe_path "$install_dir"
  metadata=$install_dir/install.tsv
  binary=$install_dir/oss-transfer-master
  queue_path=$install_dir/oss-transfer-queue
  transfer_trusted_file "$metadata" && transfer_trusted_file "$binary" && [[ -x "$binary" && $(metadata_field "$metadata" role) == master ]] ||
    fail "$(say "No trusted Master installation in $install_dir." "$install_dir 下没有可信的 Master 安装记录或程序。")"
  original=$(sha256 "$metadata")
  service_name=${service_name:-$(metadata_field "$metadata" serviceName)}
  [[ "$service_name" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$ && "$service_name" == "$(metadata_field "$metadata" serviceName)" ]] ||
    fail "$(say 'Master service name mismatch.' 'Master 服务名不匹配。')"
  version=$(metadata_field "$metadata" version)
  [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] && queue_supported ||
    fail "$(say 'Use a supported Linux or macOS amd64/arm64 Master package with a bundled CLI.' '请使用包含队列组件的 Linux 或 macOS amd64、arm64 正式包。')"
  cli_path=${cli_path:-$(metadata_field "$metadata" cliPath)}
  [[ -n "$cli_path" ]] || cli_path=$install_dir/oss-transfer-cli
  safe_path "$(dirname "$cli_path")"
  [[ "$cli_path" == */oss-transfer-cli && -x "$cli_path" ]] && transfer_trusted_file "$cli_path" ||
    fail "$(say 'Missing or unsafe CLI. Pass --cli-path with the matching oss-transfer-cli.' 'CLI 缺失或权限不安全，请用 --cli-path 指定配套的 oss-transfer-cli。')"
  prepare_queue "$binary" "$cli_path"
  [[ -n "$queue_sha" ]] || return 0
  if [[ "$queue_previous" == "$queue_sha" && -x "$queue_path" ]]; then
    say "Queue component v$version is already installed." "队列组件 v$version 已安装。"
    report_result unchanged
    return 0
  fi
  awk -F '\t' '$1!="queueSHA256"' "$metadata" > "$queue_stage/install.tsv"
  printf 'queueSHA256\t%s\n' "$queue_sha" >> "$queue_stage/install.tsv"
  if [[ -n "$queue_previous" ]]; then ln "$queue_path" "$queue_stage/previous"; fi
  [[ ! -L "$metadata" && $(sha256 "$metadata") == "$original" && ! -L "$binary" && $("$binary" --version) == "$queue_identity" ]] ||
    fail "$(say 'Installation changed. Retry after the upgrade.' '安装记录已变化，请在升级完成后重试。')"
  publish_queue || fail "$(say 'Cannot install the queue component.' '无法安装队列组件。')"
  if ! mv -f "$queue_stage/install.tsv" "$metadata"; then
    if [[ -f "$queue_stage/previous" ]]; then mv -f "$queue_stage/previous" "$queue_path"
    elif [[ "$queue_path" -ef "$queue_stage/export/oss-transfer-queue" ]]; then rm -f -- "$queue_path"; fi
    fail "$(say 'Could not save the queue installation record.' '无法更新队列安装记录。')"
  fi
  say "Queue component v$version installed. No Master restart needed." "队列组件 v$version 已安装，无需重启 Master。"
  report_result installed
}
# Linux without a service manager. Reuse the native service configuration,
# readiness, database backup and rollback. Never execute a definition file.
linux_unit() {
  local saved='' definition=$install_dir/background.service sys=$systemd_unit_dir/$service_name.service state path
  if [[ -f "$install_dir/install.tsv" && ! -L "$install_dir/install.tsv" ]]; then
    saved=$(metadata_field "$install_dir/install.tsv" unit)
  fi
  if [[ "$saved" == "$definition" ]]; then
    background=1
  elif [[ -n "$saved" && "$saved" != "$sys" ]]; then
    fail 'Existing installation identity does not match'
  elif ((user_service)); then
    [[ -z "$saved" ]] || fail "$(say 'This installation uses systemd. Run again without --user.' '该安装由 systemd 管理，请去掉 --user 后重试。')"
    background=1
  elif command -v systemctl >/dev/null && state=$(systemd_property "$service_name" LoadState 2>/dev/null) && [[ -n "$state" ]]; then
    unit=$sys
    return
  else
    # A broken bus must never silently convert an existing service.
    for path in "$sys" "/run/systemd/system/$service_name.service" "/usr/lib/systemd/system/$service_name.service" "/lib/systemd/system/$service_name.service"; do
      if [[ -n "$saved" || -e "$path" || -L "$path" || -d /run/systemd/system || $(cat /proc/1/comm 2>/dev/null) == systemd ]]; then
        fail "$(say "Cannot reach systemd for $service_name. Restore systemd and retry. Existing files were kept." "无法连接 systemd。请恢复 systemd 后重试，已保留 ${service_name} 原有文件。")"
      fi
    done
    background=1
  fi
  unit=$definition
  [[ -r /proc/self/cmdline && -r /proc/self/stat ]] ||
    fail "$(say 'Background mode needs /proc. Mount procfs in this environment first.' '后台运行需要 /proc，请先挂载 procfs。')"
  background_check_state "$unit" "$install_dir/oss-transfer-$role"
  if [[ -e "$unit" || -L "$unit" ]]; then
    background_definition "$unit" "$install_dir/oss-transfer-$role" "$config_dir/service.json" ||
      fail "$(say 'Background service definition differs from this installation.' '后台进程记录与安装目录不一致。')"
  fi
}
background_definition() {
  [[ -f "$1" && ! -L "$1" && -O "$1" ]] && [[ $(cat "$1") == "ExecStart=\"$2\" --config \"$3\"" ]]
}
# Never signal a process based on a PID alone. Match argument boundaries,
# user and a random launch token, including after a reboot or PID reuse.
background_processes() {
  local definition=$1 state=$1.pid parent='' child='' tag='' word directory record executable settings
  local -a argv=()
  bg_parent='' bg_child=''
  [[ ! -e "$state" && ! -L "$state" ]] && return 0
  [[ -f "$state" && ! -L "$state" && -O "$state" ]] || return 1
  IFS=$'\t' read -r parent child tag < "$state" || return 0
  [[ "$tag" =~ ^[a-f0-9]{64}$ && "$parent" =~ ^[1-9][0-9]*$ && "$child" =~ ^[0-9]+$ ]] || return 0
  directory=${definition%/*}
  record=$directory/install.tsv
  [[ -f "$record" && ! -L "$record" && -O "$record" ]] || return 1
  executable=$directory/oss-transfer-$(metadata_field "$record" role)
  settings=$(metadata_field "$record" config)
  background_definition "$definition" "$executable" "$settings" || return 1
  if [[ -O "/proc/$parent" && -r "/proc/$parent/cmdline" ]]; then
    { while IFS= read -r -d '' word; do argv+=("$word"); done < "/proc/$parent/cmdline"; } 2>/dev/null || true
    if [[ "${argv[3]:-}" == "oss-transfer-background-$tag" && "${argv[4]:-}" == "$state" &&
          "${argv[5]:-}" == "$executable" && "${argv[6]:-}" == "$settings" && "${argv[7]:-}" == "$tag" ]]; then bg_parent=$parent; fi
  fi
  if [[ "$child" != 0 && -O "/proc/$child" && -r "/proc/$child/cmdline" ]]; then
    argv=()
    { while IFS= read -r -d '' word; do argv+=("$word"); done < "/proc/$child/cmdline"; } 2>/dev/null || true
    if [[ "${argv[0]:-}" == "$executable" && "${argv[1]:-}" == --config && "${argv[2]:-}" == "$settings" &&
          "/proc/$child/exe" -ef "$executable" ]]; then
      { while IFS= read -r -d '' word; do
        if [[ "$word" == "OSS_TRANSFER_BACKGROUND=$tag" ]]; then bg_child=$child; break; fi
      done < "/proc/$child/environ"; } 2>/dev/null || true
    fi
  fi
}
# Serialize changes before writing ready.request, not just before launching
# the child. An atomic link works on minimal hosts without the flock utility.
# The target disappears if the installer itself is killed.
background_locks=()
background_lock() {
  local lock=$1/background.service.lock owner=/proc/$$/stat current misses=0 deadline=$((SECONDS+30))
  [[ -d "$1" && ! -L "$1" && -O "$1" && -r "$owner" ]] || fail "Cannot manage $1"
  while ! ln -sT "$owner" "$lock" 2>/dev/null; do
    current=$(readlink "$lock" 2>/dev/null || true)
    if [[ "$current" =~ ^/proc/([1-9][0-9]*)/stat$ ]]; then
      misses=0
      if [[ ! -e "$current" ]] && ! kill -0 "${BASH_REMATCH[1]}" 2>/dev/null; then
        [[ $(readlink "$lock" 2>/dev/null) != "$current" ]] || rm -f -- "$lock"
      fi
    else
      # The lock may have been released between ln and readlink. Retry
      # once before reporting a filesystem that cannot create safe links.
      misses=$((misses+1))
      if [[ -n "$current" || -e "$lock" && ! -L "$lock" || ! -w "$1" || "$misses" -gt 1 ]]; then
        fail "$(say "Cannot safely lock $1. Files were kept." "无法锁定 $1，已保留原文件。")"
      fi
    fi
    ((SECONDS < deadline)) || fail "$(say "Another operation is still running at $1. Retry later." "请稍后重试，$1 中的操作尚未完成。")"
    sleep 0.2
  done
  background_locks+=("$lock")
}
background_unlock() {
  local lock
  for lock in ${background_locks[@]+"${background_locks[@]}"}; do
    [[ -z "${1:-}" || "$lock" == "$1/background.service.lock" ]] || continue
    [[ -L "$lock" && $(readlink "$lock") == "/proc/$$/stat" ]] || continue
    rm -f -- "$lock"
  done
}
# A lost or truncated PID record must never make a live service look stopped.
# Check both the supervisor lock and the executable, including orphaned children.
background_idle() {
  local definition=$1 executable=$2 link
  [[ -r /proc/self/cmdline && ! -L "$definition" && ! -L "$definition.pid" ]] || return 1
  if [[ -f "$definition" ]]; then
    if command -v flock >/dev/null; then
      (exec 9<"$definition" && flock -n 9) || return 1
    else
      for link in /proc/[0-9]*/fd/9; do [[ ! "$link" -ef "$definition" ]] || return 1; done
    fi
  fi
  if [[ -f "$executable" ]]; then
    for link in /proc/[0-9]*/exe; do
      [[ ! "$link" -ef "$executable" ]] || return 1
    done
  fi
  return 0
}
background_check_state() {
  local bg_parent bg_child
  if ! background_processes "$1" || { [[ -z "$bg_parent$bg_child" ]] && ! background_idle "$1" "$2"; }; then
    fail "$(say "Cannot verify the background process. Check $1.pid. Files were kept." "无法确认后台进程，请检查 $1.pid。已保留原文件。")"
  fi
}
background_active() {
  local bg_parent bg_child
  background_processes "$1" && [[ -n "$bg_parent$bg_child" ]]
}
background_pid() {
  local bg_parent bg_child
  background_processes "$1" && [[ -n "$bg_child" ]] && printf '%s\n' "$bg_child"
}
# Run in a detached Bash. The program receives no invitation or login token.
background_supervise() {
  local state=$1 executable=$2 settings=$3 tag=$4 child='' stopping=0 code installer=$PPID
  umask 077
  trap '' HUP
  trap 'stopping=1; if [[ -n "$child" ]]; then kill -TERM "$child" 2>/dev/null || true; fi' INT TERM
  publish_pid() {
    local tmp
    tmp=$(mktemp "$state.XXXXXX") || return 1
    printf '%s\t%s\t%s\n' "$$" "${child:-0}" "$tag" > "$tmp" && mv -f -- "$tmp" "$state" || { rm -f -- "$tmp"; return 1; }
  }
  publish_pid || exit 1
  while ((stopping == 0)); do
    OSS_TRANSFER_BACKGROUND=$tag "$executable" --config "$settings" 9<&- &
    child=$!
    if ! publish_pid || ((stopping)); then kill -TERM "$child" 2>/dev/null || true; wait "$child"; exit 1; fi
    wait "$child"; code=$?
    if ((stopping)); then wait "$child" 2>/dev/null || true; break; fi
    child=
    # A removed Agent (78) must never rejoin on its own.
    ((code != 0 && code != 78)) || break
    # Let the installer diagnose or roll back a failed first launch. After
    # the installing transaction ends, unexpected exits need a restart.
    if [[ -L "${state%.pid}.lock" && $(readlink "${state%.pid}.lock") == "/proc/$installer/stat" ]]; then break; fi
    publish_pid || exit 1
    sleep 5 9<&-
  done
}
background_start() {
  local definition=$1 executable=$2 settings=$3 directory=$4 tag process bg_parent bg_child deadline
  background_definition "$definition" "$executable" "$settings" || return 1
  background_processes "$definition" || return 1
  [[ -z "$bg_parent$bg_child" ]] && background_idle "$definition" "$executable" || return 1
  tag=$(nonce) || return 1
  [[ "$tag" =~ ^[a-f0-9]{64}$ ]] || return 1
  (
    trap '' HUP
    unset TRANSFER_JOIN_TOKEN OSS_TRANSFER_JOIN_TOKEN OSS_TRANSFER_AUTH_TOKEN OSS_TRANSFER_INSTALL_RESULT BASH_ENV
    cd "$directory" || exit 1
    exec 9<"$definition" || exit 1
    if command -v flock >/dev/null; then flock -n 9 || exit 1; fi
    ulimit -Sn "$(ulimit -Hn)" 2>/dev/null || true
    exec bash -c "$(declare -f background_supervise); background_supervise \"\$@\"" \
      "oss-transfer-background-$tag" "$definition.pid" "$executable" "$settings" "$tag"
  ) </dev/null >/dev/null 2>&1 &
  process=$!
  deadline=$((SECONDS+10))
  while kill -0 "$process" 2>/dev/null && ((SECONDS < deadline)); do
    if background_processes "$definition" && [[ "$bg_parent" == "$process" ]]; then return 0; fi
    sleep 0.1
  done
  return 1
}
background_stop() {
  local definition=$1 bg_parent bg_child executable deadline=$((SECONDS+50))
  [[ -r /proc/self/cmdline && ! -L "$definition.pid" ]] || return 1
  # A --keep-data reinstall has config and a database but no install.tsv yet.
  if [[ ! -e "$definition" && ! -e "$definition.pid" ]]; then
    background_idle "$definition" "$binary" || return 1
    return 0
  fi
  executable="${definition%/*}/oss-transfer-$(metadata_field "${definition%/*}/install.tsv" role)" || return 1
  background_processes "$definition" || return 1
  if [[ -n "$bg_parent" ]]; then kill -TERM "$bg_parent" 2>/dev/null || true
  elif [[ -n "$bg_child" ]]; then kill -TERM "$bg_child" 2>/dev/null || true; fi
  while [[ -n "$bg_parent$bg_child" ]]; do
    ((SECONDS < deadline)) || return 1
    sleep 0.2
    background_processes "$definition" || return 1
  done
  background_idle "$definition" "$executable" || return 1
  rm -f -- "$definition.pid"
}

active() { if ((background)); then background_active "$unit"; elif [[ "$platform" == linux ]]; then systemctl is-active --quiet "$service_name"; elif [[ "$platform" == freebsd ]]; then "$unit" onestatus >/dev/null 2>&1; else launchctl print "$domain/$service_name" >/dev/null 2>&1; fi; }
stop_service() {
  local old_pid load_state deadline=$((SECONDS+50))
  # A bare return inside an ERR trap can reuse the original failure status.
  if ((background)); then background_stop "$unit" || return 1; return 0; fi
  old_pid=$(service_pid || true)
  if [[ "$platform" == linux ]]; then
    load_state=$(systemd_property "$service_name" LoadState) || return 1
    # Failed first-time adoption removes the unit but preserves installation
    # metadata for a retry. An absent unit has nothing to stop; state backup
    # below still requires the database's exclusive lock.
    if [[ "$load_state" != not-found ]]; then
      systemctl stop "$service_name" || return 1
    elif [[ "$old_pid" != 0 && -n "$old_pid" ]]; then
      return 1
    fi
  elif [[ "$platform" == freebsd ]]; then
    if [[ -f "$unit" ]] && active; then "$unit" onestop || return 1; fi
  else
    launchctl bootout "$domain/$service_name" 2>/dev/null || ! launchctl print "$domain/$service_name" >/dev/null 2>&1 || return 1
  fi
  if [[ "$old_pid" =~ ^[1-9][0-9]*$ ]]; then
    while kill -0 "$old_pid" 2>/dev/null; do
      ((SECONDS < deadline)) || return 1
      sleep 1
    done
  fi
}
start_service() {
  # Return failures to the caller's ERR trap. With errexit, a failing
  # simple command inside this function can otherwise bypass rollback.
  if [[ "${background:-0}" == 1 ]]; then
    background_start "$unit" "$binary" "$config" "$data_dir" || return 1
  elif [[ "$platform" == linux ]]; then
    systemctl daemon-reload || return 1
    if [[ -n "${mount_guard:-}" ]]; then verify_mount_guard || return 1; fi
    systemctl start "$service_name" || return 1
  elif [[ "$platform" == freebsd ]]; then
    "$unit" onestart || return 1
  else
    launchctl bootstrap "$domain" "$unit" || return 1
  fi
}
service_pid() {
  if ((background)); then background_pid "$unit"; elif [[ "$platform" == linux ]]; then systemd_property "$service_name" MainPID; elif [[ "$platform" == freebsd ]]; then if [[ -f "$child_pidfile" && ! -L "$child_pidfile" ]]; then cat "$child_pidfile"; fi; else launchctl print "$domain/$service_name" 2>/dev/null | awk '$1=="pid" && $2=="=" {print $3;exit}'; fi
}
nonce() { od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }
# Keep this check before any installation files, backup or service are changed.
# Socket owners come from the OS, never from an old readiness marker.
listener_address() {
  # Normalize compressed IPv6 and IPv4-mapped addresses without a DNS/runtime
  # dependency. Ordinary IPv4 uses the same representation as ::ffff:a.b.c.d.
  printf '%s\n' "$1" | awk '
    { address=tolower($0); zone=""; if (index(address,"%")) { split(address,z,"%"); address=z[1]; zone="%" z[2] }
      if (index(address,".")) {
        n=split(address,segments,":"); split(segments[n],v4,".")
        tail=sprintf("%x:%x",v4[1]*256+v4[2],v4[3]*256+v4[4])
        if (n==1) address="::ffff:" tail
        else { sub(/[^:]+$/,tail,address) }
      }
      n=split(address,halves,"::"); left=split(halves[1],a,":"); if (halves[1]=="") left=0
      right=0; if (n==2 && halves[2]!="") right=split(halves[2],b,":")
      result=""
      for (i=1;i<=left;i++) { sub(/^0+/,"",a[i]); result=result (result!=""?":":"") (a[i]==""?"0":a[i]) }
      if (n==2) for (i=0;i<8-left-right;i++) result=result (result!=""?":":"") "0"
      for (i=1;i<=right;i++) { sub(/^0+/,"",b[i]); result=result (result!=""?":":"") (b[i]==""?"0":b[i]) }
      print result zone
    }'
}
# Minimal Linux systems can have neither ss nor lsof. /proc/net is scoped
# to this network namespace. Only an inode owned by the old Master is ours.
proc_listeners() {
  local target=$1 owner=$2 file owned=$work/listener-inodes
  local -a tables=()
  for file in /proc/net/tcp /proc/net/tcp6; do
    [[ -e "$file" ]] || continue
    [[ -r "$file" ]] || return 1
    tables+=("$file")
  done
  ((${#tables[@]})) || return 1
  : > "$owned"
  if [[ "$owner" =~ ^[1-9][0-9]*$ ]]; then
    LC_ALL=C ls -l "/proc/$owner/fd/" 2>/dev/null | sed -n 's/.* -> socket:\[\([0-9]*\)\]$/\1/p' > "$owned" || true
  fi
  # All supported Linux targets store each 32-bit address word little-endian.
  LC_ALL=C awk -v port="$(printf '%04X' "$((10#$target))")" -v owner="$owner" '
    function octet(h) {return (index("0123456789ABCDEF",substr(h,1,1))-1)*16+index("0123456789ABCDEF",substr(h,2,1))-1}
    FILENAME==ARGV[1] {ours[$1]=1; next}
    $4=="0A" {
      split(toupper($2),raw,":"); if(raw[2]!=port) next
      hex=""; for(i=1;i<=length(raw[1]);i+=8) for(j=6;j>=0;j-=2) hex=hex substr(raw[1],i+j,2)
      address=""
      if(length(hex)==8) {
        family=4
        for(i=1;i<=8;i+=2) address=address (i>1?".":"") octet(substr(hex,i,2))
      } else if(length(hex)==32) {
        family=6
        for(i=1;i<=32;i+=4) address=address (i>1?":":"") substr(hex,i,4)
        address=(hex=="00000000000000000000000000000000"?"::":address)
        address="[" address "]"
      } else exit 1
      print address ":" port "\t" (($10 in ours)?owner:"unknown") "\t" family "\tunknown"
    }' "$owned" "${tables[@]}"
}
check_listener() {
  [[ "$role" == master ]] || return 0
  local address port host rows pid endpoint owner old_pid=0 raw errors host_addresses item family v6only normalized overlap
  address=$(awk -F '\t' '$1=="listen"{print $2}' "$work/config.tsv")
  port=${address##*:}; host=${address%:*}; host=${host#[}; host=${host%]}
  host_addresses=$host
  case "$host" in
    ''|0.0.0.0|::|127.*|*:*|[0-9]*.[0-9]*.[0-9]*.[0-9]*) ;;
    *)
      if command -v getent >/dev/null 2>&1; then
        host_addresses=$(getent ahosts "$host" 2>/dev/null | awk '{print $1}' | sort -u) || true
        if [[ -z "$host_addresses" ]]; then host_addresses=$(getent hosts "$host" 2>/dev/null | awk '{print $1}' | sort -u) || true; fi
      elif [[ "$platform" == darwin ]]; then
        host_addresses=$(dscacheutil -q host -a name "$host" | awk '/ip_address:|ipv6_address:/ {print $2}') || true
      fi
      [[ -n "$host_addresses" && "$host_addresses" != "$host" ]] || fail "Cannot resolve listener $address for the port check; use a numeric listen address"
      ;;
  esac
  raw=$work/listeners.raw; rows=$work/listeners.tsv; errors=$work/listeners.error
  if [[ "$platform" == linux ]] && command -v ss >/dev/null 2>&1; then
    # CentOS 7.0-7.4 ship iproute 3.10: its ss has no -H, and the oldest
    # builds print users:(("name",PID,FD)) rather than pid=PID.
    ss -ltnpe "sport = :$port" > "$raw" 2> "$errors" || fail "Cannot inspect listening port $port with ss"
    awk '$1=="State" && $2=="Recv-Q" {next} { address=$4; family="unknown"; v6only="unknown"; if (address ~ /^\[/ || /v6only:/) family=6; else if (address ~ /^[0-9]+\./) family=4; if (/v6only:1/) v6only=1; else if (/v6only:0/) v6only=0; owners=0; rest=$0; while (match(rest,/pid=[0-9]+/)) { pid=substr(rest,RSTART+4,RLENGTH-4); print address "\t" pid "\t" family "\t" v6only; rest=substr(rest,RSTART+RLENGTH); owners++ } rest=owners ? "" : $0; while (match(rest,/",[0-9]+,[0-9]+\)/)) { split(substr(rest,RSTART+2,RLENGTH-3),old,","); print address "\t" old[1] "\t" family "\t" v6only; rest=substr(rest,RSTART+RLENGTH); owners++ } if (!owners) print address "\tunknown\t" family "\t" v6only }' "$raw" > "$rows"
  elif [[ "$platform" == freebsd ]]; then
    sockstat -l -P tcp -p "$port" > "$raw" 2> "$errors" || fail "Cannot inspect listening port $port with sockstat"
    awk 'NR>1 {family="unknown"; v6only="unknown"; if ($5=="tcp4") family=4; else if ($5=="tcp6") {family=6; v6only=1} else if ($5=="tcp46") {family=6; v6only=0}; print $6 "\t" $3 "\t" family "\t" v6only}' "$raw" > "$rows"
  elif command -v lsof >/dev/null 2>&1; then
    if ! lsof -nP -a -iTCP:"$port" -sTCP:LISTEN -Fptn > "$raw" 2> "$errors"; then
      [[ ! -s "$errors" && ! -s "$raw" ]] || fail "Cannot inspect listening port $port with lsof"
    fi
    awk '/^p/ {pid=substr($0,2); family="unknown"} /^tIPv4/ {family=4} /^tIPv6/ {family=6} /^n/ {print substr($0,2) "\t" (pid ? pid : "unknown") "\t" family "\tunknown"}' "$raw" > "$rows"
  elif [[ "$platform" == linux ]]; then
    if ((existed)); then old_pid=$(service_pid || true); fi
    proc_listeners "$port" "$old_pid" > "$rows" || fail "$(say 'Cannot inspect listening ports. Provide /proc/net, ss or lsof.' '无法检查端口。请挂载 /proc/net 或安装 ss、lsof 之一。')"
  else
    fail 'Port inspection requires ss (iproute2) or lsof; install either before retrying'
  fi
  if ((existed)); then old_pid=$(service_pid || true); fi
  while IFS=$'\t' read -r endpoint pid family v6only; do
    [[ -n "$endpoint" ]] || continue
    endpoint=${endpoint%:*}; endpoint=${endpoint#[}; endpoint=${endpoint%]}
    # Go's tcp wildcard listeners use both address families when supported.
    # Specific IPv6 and IPv4 sockets can coexist; a v6-only wildcard must not
    # block a specific IPv4 listener. Unknown cross-family overlap is left to
    # the real bind and startup diagnostic instead of refusing a valid setup.
    if [[ -n "$host" && "$host" != 0.0.0.0 && "$host" != :: ]]; then
      overlap=0
      while IFS= read -r item; do
        normalized=$(listener_address "$item")
        if [[ "$normalized" == 0:0:0:0:0:ffff:* ]]; then
          [[ "$family" != 6 || "$v6only" == 0 || "$v6only" == unknown && "$(listener_address "$endpoint")" == 0:0:0:0:0:ffff:* ]] || continue
        elif [[ "$family" == 4 || "$family" == unknown && "$endpoint" == '*' ]]; then continue
        fi
        if [[ "$endpoint" == '*' || "$endpoint" == 0.0.0.0 || "$endpoint" == :: || "$normalized" == "$(listener_address "$endpoint")" ]]; then overlap=1; fi
      done <<< "$host_addresses"
      ((overlap)) || continue
    fi
    [[ "$pid" =~ ^[1-9][0-9]*$ && "$pid" == "$old_pid" ]] && continue
    owner='unknown process'
    if [[ "$pid" =~ ^[1-9][0-9]*$ ]]; then owner=$(ps -p "$pid" -o comm= 2>/dev/null || true); owner=${owner:-process}; fi
    fail "Cannot listen on $address: port $port is already in use by $owner (PID $pid). Stop or reconfigure that service, or select another port. No installation files or services were changed."
  done < "$rows"
}
prepare_start() {
  agent_waiting_for_master=0
  launch_id=$(nonce) || return 1
  startup_log_lines=0
  [[ ! -f "$log_file" ]] || startup_log_lines=$(wc -l < "$log_file" | tr -d ' ') || return 1
  startup_previous_attempt=
  if [[ "$platform" == linux && "${background:-0}" == 0 ]]; then startup_previous_attempt=$(systemd_property "$service_name" ExecMainStartTimestampMonotonic 2>/dev/null || true); fi
  mkdir -p "$data_dir/runtime" && chmod 700 "$data_dir/runtime" || return 1
  printf '%s\n' "$launch_id" > "$ready_file.request" && chmod 600 "$ready_file.request" || return 1
}
startup_failure() {
  local status attempt code value detail
  if [[ -f "$log_file" ]]; then
    detail=$(tail -n +$((startup_log_lines+1)) "$log_file" | sed -n '/^Service failed:/p' | tail -n 1)
    if [[ -n "$detail" ]]; then
      # Avoid printing arbitrary service errors, which can contain endpoint
      # credentials. The private log retains the full diagnostic.
      case "$detail" in
        *'address already in use'*) printf 'Startup failed: the listen address is already in use.\n' >&2;;
        *'permission denied'*) printf 'Startup failed: permission denied.\n' >&2;;
        *'enrollment was revoked'*) say 'Startup failed: this Agent was removed from the cluster on the Master. Copy a new join command from Nodes > Add node, or uninstall it with --uninstall --role agent.' '启动失败：此 Agent 已在 Master 上被移除。请从“执行节点 > 添加节点”复制新的加入命令重新加入，或使用 --uninstall --role agent 卸载。' >&2;;
        *) printf 'The service reported a startup failure.\n' >&2;;
      esac
      printf 'Service: %s; log: %s\n' "$service_name" "$log_file" >&2
      return 0
    fi
  fi
  if [[ "${background:-0}" == 1 ]]; then
    if ! background_active "$unit"; then
      say "Process stopped. Check $log_file" "进程已停止，请查看 $log_file" >&2
      return 0
    fi
  elif [[ "$platform" == linux ]]; then
    status=$(systemctl show "$service_name" -p ExecMainStartTimestampMonotonic -p ExecMainCode -p ExecMainStatus 2>/dev/null) || return 1
    attempt=$(printf '%s\n' "$status" | sed -n 's/^ExecMainStartTimestampMonotonic=//p')
    code=$(printf '%s\n' "$status" | sed -n 's/^ExecMainCode=//p')
    value=$(printf '%s\n' "$status" | sed -n 's/^ExecMainStatus=//p')
    if [[ -n "$attempt" && "$attempt" != 0 && "$attempt" != "$startup_previous_attempt" && "$code" =~ ^[123]$ && "$value" =~ ^[0-9]+$ && "$value" != 0 ]]; then
      printf 'Startup failed: %s exited with status %s (code %s). Check %s and journalctl -u %s.\n' "$service_name" "$value" "$code" "$log_file" "$service_name" >&2
      return 0
    fi
  fi
  return 1
}
wait_ready() {
  local started=$SECONDS deadline=$((SECONDS+startup_timeout)) next_notice=$((SECONDS+10)) pid
  printf "$(say 'Waiting for %s to become ready (up to %ss)...' '正在等待 %s 就绪（最多 %s 秒）…')\n" "$service_name" "$startup_timeout"
  while ((SECONDS < deadline)); do
    pid=$(service_pid || true)
    if [[ "$pid" =~ ^[1-9][0-9]*$ ]] && "$binary" --config "$config" --check-ready --expect-pid "$pid" --expect-launch-id "$launch_id" >/dev/null 2>&1; then return 0; fi
    if startup_failure; then return 1; fi
    # Only an ordinary in-place upgrade may finish in the reconnect loop.
    # The Agent must attest to this launch and PID. Logs and liveness alone
    # cannot distinguish an unreachable Master from a rejected identity.
    if [[ "$role" == agent && "$existed" == 1 && "$enrollment_requested" == 0 && "$pid" =~ ^[1-9][0-9]*$ && -f "$ready_file" ]] &&
       "$binary" --config "$config" --check-waiting-for-master --expect-pid "$pid" --expect-launch-id "$launch_id" >/dev/null 2>&1; then
      agent_waiting_for_master=1
      return 0
    fi
    if ((SECONDS >= next_notice)); then
      printf "$(say 'Still waiting for %s (%ss elapsed); log: %s' '仍在等待 %s（已等待 %s 秒）；日志: %s')\n" "$service_name" "$((SECONDS-started))" "$log_file"
      next_notice=$((SECONDS+10))
    fi
    sleep 1
  done
  printf "$(say 'Startup timed out after %ss. Check %s and the %s service status.' '启动等待超过 %s 秒。请检查日志 %s 和 %s 服务状态。')\n" "$startup_timeout" "$log_file" "$service_name" >&2
  return 1
}
commit_start() {
  local committed_file="$ready_file.committed" temporary_file=
  # Remote scan copies may be reclaimed only after database rollback is no
  # longer possible. Failure keeps the backup and leaves reclamation paused.
  if [[ "$launch_id" =~ ^[a-f0-9]{64}$ && ! -L "$committed_file" && ( ! -e "$committed_file" || -f "$committed_file" ) ]] &&
     temporary_file=$(mktemp "$committed_file.XXXXXX") &&
     printf '%s\n' "$launch_id" > "$temporary_file" &&
     chmod 600 "$temporary_file" && mv -f "$temporary_file" "$committed_file"; then
    return 0
  fi
  [[ -z "$temporary_file" ]] || rm -f "$temporary_file" || true
  printf 'Warning: could not confirm the installation for scan cleanup; the service remains available.\n' >&2
  return 1
}
print_initial_credentials() {
  [[ "$role" == master && -f "$log_file" ]] || return 0
  local password token
  # Existing logs retain first-install credentials. Only print a password
  # generated during the startup that this installer just verified.
  password=$(tail -n +$((startup_log_lines+1)) "$log_file" |
    sed -n 's/^Initial password: \([A-Za-z0-9_-][A-Za-z0-9_-]*\)$/\1/p' | tail -n 1)
  if [[ -n "$password" ]]; then
    printf '\n%s: admin\n%s: %s\n' "$(say 'Initial administrator' '初始管理员')" "$(say 'Initial password' '初始密码')" "$password"
  else
    # Fixed-version installs and downgrades can still run the earlier setup UI.
    token=$(tail -n +$((startup_log_lines+1)) "$log_file" |
      sed -n 's/^Open the console to complete setup\. Setup token: \([A-Za-z0-9_-][A-Za-z0-9_-]*\)$/\1/p' | tail -n 1)
    [[ -z "$token" ]] || printf '\n%s: %s\n' "$(say 'Setup token' '初始化密钥')" "$token"
  fi
}
console_url() {
  local address host port candidate
  address=$(awk -F '\t' '$1=="listen"{print $2}' "$work/config.tsv")
  host=${address%:*}; port=${address##*:}; host=${host#[}; host=${host%]}
  if [[ -z "$host" || "$host" == 0.0.0.0 || "$host" == :: ]]; then
    # Inspect local interfaces only. Printing an address must not depend on an
    # external IP lookup, and must retain the listener's actual custom port.
    candidate=$(hostname -I 2>/dev/null | tr ' ' '\n' | awk '/^[0-9]+\./ && $0 !~ /^127\./ {print; exit}') || candidate=
    if [[ -z "$candidate" ]] && command -v ifconfig >/dev/null 2>&1; then
      candidate=$(ifconfig 2>/dev/null | awk '$1=="inet" && $2 !~ /^127\./ {print $2; exit}') || candidate=
    fi
    host=${candidate:-localhost}
  fi
  [[ "$host" != *:* ]] || host=[$host]
  printf 'http://%s:%s\n' "$host" "$port"
}
print_console_access() {
  local binding
  # Reinstalls keep the existing configuration, even when the initial
  # installation default would have published another address.
  binding=$(awk -F '\t' '$1=="listen"{print $2}' "$work/config.tsv")
  case "${binding%:*}" in
    ''|0.0.0.0|'[::]') say 'Web UI listens on all interfaces. Restrict access to trusted IPs.' 'Web 控制台监听所有网卡，请限制来源 IP。';;
  esac
  printf '%s: %s\n' "$(say 'Web UI' '访问地址')" "$(console_url)"
}
background_status() {
  local bg_parent bg_child request
  background_processes "$unit" || return 1
  if [[ -z "$bg_parent$bg_child" ]]; then
    say "$service_name stopped." "$service_name 已停止。"
  elif [[ -z "$bg_child" ]]; then
    say "$service_name restarting." "$service_name 正在重启。"
  elif [[ -f "$ready_file.request" && ! -L "$ready_file.request" ]] &&
       IFS= read -r request < "$ready_file.request" && [[ "$request" =~ ^[a-f0-9]{64}$ ]]; then
    if "$binary" --config "$config" --check-ready --expect-pid "$bg_child" --expect-launch-id "$request" >/dev/null 2>&1; then
      say "$service_name running." "$service_name 运行中。"
    elif [[ "$role" == agent ]] && "$binary" --config "$config" --check-waiting-for-master --expect-pid "$bg_child" --expect-launch-id "$request" >/dev/null 2>&1; then
      say "$service_name waiting for Master." "$service_name 正在等待 Master。"
    else
      say "$service_name starting." "$service_name 正在启动。"
    fi
  else
    say "$service_name readiness unknown." "$service_name 就绪状态未知。"
  fi
}
# These operations use only the installed, owned files. Never download or
# reinstall a release just to restart it after a host reboot.
background_control() {
  local directory selected target operation saved_role=$role saved_service=$service_name
  local -a targets=()
  [[ "$platform" == linux ]] || fail "$(say 'These commands manage Linux background installations only.' '该命令仅管理 Linux 后台进程。')"
  safe_path "$root_dir"
  if [[ -n "$install_dir" ]]; then
    safe_path "$install_dir"
    targets=("$install_dir")
  else
    discover_installations "$role" "$service_name"
    for directory in ${candidates[@]+"${candidates[@]}"}; do
      [[ $(metadata_field "$directory/install.tsv" unit) == "$directory/background.service" ]] || continue
      targets+=("$directory")
    done
  fi
  ((${#targets[@]})) || fail "$(say 'No Linux background installation found. Check the account and --root-dir.' '未找到后台安装，请核对安装账号和 --root-dir。')"
  work=$(mktemp -d "${TMPDIR:-/tmp}/oss-transfer-control.XXXXXX")
  trap 'background_unlock; rm -rf -- "$work"' EXIT
  # Verify all roles before changing any of them. Never use a service name
  # or a PID supplied by a caller to select an arbitrary process.
  for directory in "${targets[@]}"; do
    safe_path "$directory"
    metadata=$directory/install.tsv
    transfer_trusted_file "$metadata" || fail "Unsafe or missing installation record: $metadata"
    if [[ "$background_action" != status ]]; then background_lock "$directory"; fi
    role=$(metadata_field "$metadata" role)
    service_name=$(metadata_field "$metadata" serviceName)
    unit=$directory/background.service
    config=$(metadata_field "$metadata" config)
    binary=$directory/oss-transfer-$role
    [[ ( "$role" == master || "$role" == agent ) && ( -z "$saved_role" || "$role" == "$saved_role" ) &&
       ( -z "$saved_service" || "$saved_service" == "$service_name" ) && $(metadata_field "$metadata" unit) == "$unit" &&
       "$config" == /*/service.json && ! -L "$unit.pid" && ( ! -e "$unit.pid" || -f "$unit.pid" ) ]] &&
       background_definition "$unit" "$binary" "$config" || fail "Background installation does not match $metadata"
    background_check_state "$unit" "$binary"
    if [[ "$background_action" != stop ]]; then
      transfer_trusted_file "$binary" && [[ -x "$binary" ]] && transfer_trusted_file "$config" &&
        "$binary" --config "$config" --check-config > /dev/null || fail "Check the installation at $directory"
    fi
  done
  background=1
  existed=1
  enrollment_requested=0
  # Stop the Agent first and start the Master first.
  for operation in stop start status; do
    [[ "$background_action" == "$operation" || ( "$background_action" == restart && "$operation" != status ) ]] || continue
    for selected in master agent; do
      target=$selected
      if [[ "$operation" == stop ]]; then
        if [[ "$selected" == master ]]; then target=agent; else target=master; fi
      fi
      for directory in "${targets[@]}"; do
        metadata=$directory/install.tsv
        [[ $(metadata_field "$metadata" role) == "$target" ]] || continue
        role=$target
        service_name=$(metadata_field "$metadata" serviceName)
        unit=$directory/background.service
        binary=$directory/oss-transfer-$role
        config=$(metadata_field "$metadata" config)
        if [[ "$operation" == stop ]]; then
          background_stop "$unit" || fail "$(say "Cannot stop $service_name. Files were kept." "未能停止 ${service_name}，已保留原文件。")"
          say "$service_name stopped." "$service_name 已停止。"
          continue
        fi
        "$binary" --config "$config" --check-config > "$work/config.tsv"
        data_dir=$(metadata_field "$work/config.tsv" dataDirectory)
        ready_file=$(metadata_field "$work/config.tsv" readyFile)
        log_file=$(metadata_field "$work/config.tsv" logFile)
        safe_path "$data_dir"
        safe_path "$(dirname "$ready_file")"
        safe_path "$(dirname "$log_file")"
        [[ "$data_dir" == "$(metadata_field "$metadata" dataDir)" && ! -L "$ready_file.request" &&
           ! -L "$ready_file.committed" && ! -L "$log_file" ]] || fail "Unsafe service configuration: $config"
        if [[ "$operation" == status ]]; then
          background_status
          continue
        elif background_active "$unit"; then
          background_status
        else
          check_listener
          prepare_start
          start_service || fail "$(say "Cannot start $service_name. Check its status before retrying." "无法启动 ${service_name}，请先确认进程状态。")"
          if ! wait_ready; then
            background_stop "$unit" || true
            fail "$(say "Startup failed. Check $log_file" "启动失败，请查看 $log_file")"
          fi
          commit_start || true
          if ((agent_waiting_for_master)); then say "$service_name waiting for Master." "$service_name 正在等待 Master。"
          else say "$service_name started." "$service_name 已启动。"; fi
        fi
        if [[ "$role" == master ]]; then print_console_access; fi
      done
    done
  done
}
# END service lifecycle

# BEGIN uninstall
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
# Uninstall plans every change before making one: the plan lists what is
# removed and kept, and nothing outside installer-recorded paths is touched.
uninstall_targets=()
uninstall_remaining=()
uninstall_services=()
uninstall_actions=()
uninstall_removed=()
uninstall_kept=()
uninstall_reinstall=()
uninstall_agent=0
uninstall_master=0
path_depth() { local value=${1//[!\/]/}; printf '%s\n' "${#value}"; }
# Directories that are never removed as a whole, even when recorded.
protected_directory() {
  case "$1" in
    /|/bin|/boot|/dev|/etc|/home|/lib|/lib64|/mnt|/media|/opt|/proc|/root|/run|/sbin|/srv|/sys|/tmp|/usr|/usr/local|/usr/local/lib|/usr/local/etc|/var|/var/lib|/var/backups|/var/tmp|/Users|/Library|/Applications|/System|/private|/private/var|/private/tmp) return 0;;
  esac
  [[ "$1" != "${HOME:-/}" ]] || return 0
  (( $(path_depth "$1") < 2 ))
}
listed_in() {
  local wanted=$1 item; shift
  for item in "$@"; do [[ "$item" != "$wanted" ]] || return 0; done
  return 1
}
# Another remaining installation's recorded paths inside DIRECTORY.
contains_other_installation() {
  local directory=$1 other field value
  for other in ${uninstall_remaining[@]+"${uninstall_remaining[@]}"}; do
    [[ "$other" != "$directory" && "$other" != "$directory/"* ]] || return 0
    for field in config dataDir backupDir cliPath; do
      value=$(metadata_field "$other/install.tsv" "$field")
      [[ -z "$value" || ( "$value" != "$directory" && "$value" != "$directory/"* ) ]] || return 0
    done
  done
  return 1
}
plan_remove_file() {
  local path=$1 label=$2
  [[ -e "$path" || -L "$path" ]] || return 0
  [[ -f "$path" && ! -L "$path" ]] || fail "$(say "Not a regular file; nothing was removed: $path" "不是普通文件，未做任何更改：$path")"
  uninstall_actions+=("file	$path")
  [[ -z "$label" ]] || uninstall_removed+=("$label: $path")
}
plan_uninstall() {
  local directory=$1 metadata=$1/install.tsv item_role item_service item_config item_unit item_cli item_backup item_data item_root
  local binary expected config_parent shared other suffix item_version item_hash
  item_role=$(metadata_field "$metadata" role)
  item_service=$(metadata_field "$metadata" serviceName)
  item_config=$(metadata_field "$metadata" config)
  item_unit=$(metadata_field "$metadata" unit)
  item_cli=$(metadata_field "$metadata" cliPath)
  item_backup=$(metadata_field "$metadata" backupDir)
  item_data=$(metadata_field "$metadata" dataDir)
  item_root=$(metadata_field "$metadata" rootDir)
  [[ "$item_role" == master || "$item_role" == agent ]] && [[ "$item_service" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$ && "$item_config" == /*/service.json ]] ||
    fail "$(say "Invalid installation record; nothing was removed: $metadata" "安装记录无效，未做任何更改：$metadata")"
  [[ ( -z "$role" || "$role" == "$item_role" ) && ( -z "$service_name" || "$service_name" == "$item_service" ) ]] ||
    fail "$(say "Uninstall target does not match $metadata" "卸载目标与安装记录不符：$metadata")"
  if [[ -f "$item_config" && ! -L "$item_config" ]]; then
    local recorded_data recorded_name
    recorded_data=$(config_field "$item_config" dataDirectory)
    recorded_name=$(config_field "$item_config" serviceName)
    [[ ( -z "$recorded_data" || -z "$item_data" || "$recorded_data" == "$item_data" ) && ( -z "$recorded_name" || "$recorded_name" == "$item_service" ) ]] ||
      fail "$(say "Configuration does not match $metadata" "配置与安装记录不符：$metadata")"
  fi
  if [[ -z "$item_data" && -f "$item_config" && ! -L "$item_config" ]]; then item_data=$(config_field "$item_config" dataDirectory); fi
  safe_path "$directory"
  config_parent=$(dirname "$item_config"); safe_path "$config_parent"
  [[ -z "$item_data" ]] || safe_path "$item_data"
  [[ -z "$item_backup" ]] || safe_path "$item_backup"
  [[ -z "$item_root" ]] || safe_path "$item_root"
  if [[ -n "$item_cli" ]]; then
    safe_path "$(dirname "$item_cli")"
    [[ "$(basename "$item_cli")" == oss-transfer-cli ]] || fail "$(say "Invalid CLI path in $metadata" "$metadata 中的 CLI 路径无效")"
  fi
  binary=$directory/oss-transfer-$item_role
  case "$platform" in
    linux)
      if [[ "$item_unit" == "$directory/background.service" ]]; then
        expected=$item_unit
        if [[ -e "$expected" ]]; then background_definition "$expected" "$binary" "$item_config" || fail "Invalid background service definition: $expected"; fi
        background_check_state "$expected" "$binary"
      elif ((user_service)); then
        fail "$(say 'This installation uses systemd. Run again without --user.' '该安装由 systemd 管理，请去掉 --user 后重试。')"
      else expected=$systemd_unit_dir/$item_service.service; fi;;
    freebsd) expected=$rc_dir/$item_service;;
    *) if ((user_service)); then expected=$HOME/Library/LaunchAgents/$item_service.plist; else expected=/Library/LaunchDaemons/$item_service.plist; fi;;
  esac
  [[ -z "$item_unit" || "$item_unit" == "$expected" ]] ||
    fail "$(say "$item_service is recorded with service definition $item_unit, not $expected; nothing was removed (macOS: add --user for a LaunchAgent)" "$item_service 记录的服务定义是 ${item_unit}，不是 ${expected}；未做任何更改（macOS 用户服务请加 --user）")"
  [[ ! -L "$expected" ]] || fail "$(say "Service definition is a symlink; nothing was removed: $expected" "服务定义是符号链接，未做任何更改：$expected")"
  if [[ -f "$expected" ]]; then
    # Never stop a service that runs anything but this installation.
    case "$platform" in
      linux) grep -Fx "ExecStart=\"$binary\" --config \"$item_config\"" "$expected" >/dev/null;;
      freebsd) grep -Fx "# oss-transfer-install: $directory" "$expected" >/dev/null;;
      *) [[ $(/usr/libexec/PlistBuddy -c 'Print :ProgramArguments:0' "$expected" 2>/dev/null) == "$binary" ]];;
    esac || fail "$(say "Service $item_service does not run $binary; nothing was removed" "服务 $item_service 运行的不是 ${binary}；未做任何更改")"
    uninstall_services+=("$item_service	$expected")
    uninstall_removed+=("$(say Service 服务): $item_service ($expected)")
  fi
  [[ "$item_role" == agent ]] && uninstall_agent=1
  [[ "$item_role" == master ]] && uninstall_master=1
  plan_remove_file "$binary" "$(say Program 程序)"
  local companion=$directory/oss-transfer-queue digest
  if [[ "$item_role" == master && ( -e "$companion" || -L "$companion" ) ]]; then
    digest=$(metadata_field "$metadata" queueSHA256)
    if [[ "$digest" =~ ^[a-f0-9]{64}$ && -f "$companion" && ! -L "$companion" && $(sha256 "$companion") == "$digest" ]]; then
      plan_remove_file "$companion" "$(say 'Queue component' 队列组件)"
    else
      uninstall_kept+=("$(say 'Unmanaged or modified queue component' '手动部署或已变更的队列组件'): $companion")
    fi
  fi
  plan_remove_file "$metadata" "$(say 'Installation record' 安装记录)"
  if [[ -n "$item_cli" ]]; then
    shared=
    for other in ${uninstall_remaining[@]+"${uninstall_remaining[@]}"}; do
      [[ $(metadata_field "$other/install.tsv" cliPath) != "$item_cli" ]] || shared=$other
    done
    if [[ -n "$shared" ]]; then
      uninstall_kept+=("CLI: $item_cli ($(say "used by $shared" "仍由 $shared 使用"))")
    elif ! listed_in "file	$item_cli" ${uninstall_actions[@]+"${uninstall_actions[@]}"}; then
      plan_remove_file "$item_cli" CLI
      for suffix in cluster.json local-auth.json update.lock; do plan_remove_file "$item_cli.$suffix" "$(say 'CLI state' 'CLI 状态文件')"; done
    fi
  fi
  if ((keep_data)); then
    uninstall_kept+=("$(say Configuration 配置): $item_config")
    [[ -z "$item_data" ]] || uninstall_kept+=("$(say Data 数据): $item_data")
    [[ -z "$item_backup" || ! -d "$item_backup" ]] || uninstall_kept+=("$(say 'Upgrade backups' 升级备份): $item_backup")
    # Record the release that last used the kept data: reinstalling an older
    # one over it asks first, and the reinstall command names this version.
    item_version=$(metadata_field "$metadata" version)
    [[ "$item_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] || item_version=
    # Keep the digest outside the package cache across --keep-data. The first
    # line remains the version read by previous installers.
    item_hash=$(metadata_field "$metadata" archiveSHA256)
    [[ "$item_hash" =~ ^[0-9a-f]{64}$ ]] || item_hash=
    [[ -z "$item_version" ]] || uninstall_actions+=("version	$config_parent	$item_version	$item_hash")
    uninstall_reinstall+=("$item_role	$item_version	$directory	$config_parent	$item_root")
  else
    plan_remove_file "$item_config" "$(say Configuration 配置)"
    plan_remove_file "$config_parent/installed-version" ''
    uninstall_actions+=("rmdir	$config_parent")
    if [[ -n "$item_data" && -d "$item_data" ]]; then
      if [[ -L "$item_data" ]] || protected_directory "$item_data" || contains_other_installation "$item_data" || ! transfer_state_owned "$item_data" "$item_role"; then
        uninstall_kept+=("$(say Data 数据): $item_data ($(say 'not removed automatically: it holds other files or is a shared directory; check and delete it yourself' '未自动删除：其中有其他文件或是共享目录，请检查后手动删除'))")
      else
        uninstall_actions+=("data	$item_data	$item_role")
        uninstall_removed+=("$(say Data 数据): $item_data")
      fi
    fi
    if [[ -n "$item_backup" && -d "$item_backup" && ! -L "$item_backup" ]]; then
      uninstall_actions+=("backups	$item_backup	$item_service" "rmdir	$item_backup")
      uninstall_removed+=("$(say 'Upgrade backups' 升级备份): $item_backup/$item_service-YYYYMMDDTHHMMSSZ.*")
    fi
  fi
  uninstall_actions+=("rmdir	$directory")
  if [[ -n "$item_root" && "$directory" == "$item_root/$item_role/bin" ]]; then
    uninstall_actions+=("rmdir	$item_root/$item_role" "rmdir	$item_root")
  fi
}
# Per-user CLI logins and preferences, removed with the last installation.
plan_cli_sessions() {
  local home user base session
  for user in root "${SUDO_USER:-}"; do
    [[ "$user" =~ ^[A-Za-z_][A-Za-z0-9_.-]{0,31}$ ]] || continue
    if [[ "$user" == root ]]; then home=${HOME:-}
    elif command -v getent >/dev/null 2>&1; then home=$(getent passwd "$user" | cut -d: -f6)
    elif [[ "$platform" == darwin ]]; then home=$(dscl . -read "/Users/$user" NFSHomeDirectory 2>/dev/null | awk '{print $2}')
    else home=; fi
    [[ "$home" == /* && "$home" != / ]] || continue
    if [[ "$platform" == darwin ]]; then base=$home/Library/Application\ Support/oss-transfer-cli; else base=$home/.config/oss-transfer-cli; fi
    [[ -d "$base" && ! -L "$base" ]] || continue
    transfer_state_path "$base" || continue
    listed_in "rmdir	$base" ${uninstall_actions[@]+"${uninstall_actions[@]}"} && continue
    for session in "$base"/*.json; do
      [[ "${session##*/}" =~ ^(config|[a-f0-9]{64})\.json$ ]] || continue
      plan_remove_file "$session" ''
    done
    uninstall_actions+=("rmdir	$base")
    uninstall_removed+=("$(say 'CLI logins and preferences' 'CLI 登录会话和偏好设置'): $base")
  done
}
stop_owned_service() {
  local name=$1 definition=$2 domain=system
  if [[ "$platform" == linux && "$definition" == */background.service && "$definition" != "$systemd_unit_dir/$name.service" ]]; then
    background_stop "$definition" || return 1
  elif [[ "$platform" == linux ]]; then
    systemctl stop "$name" || return 1
  elif [[ "$platform" == freebsd ]]; then
    if "$definition" onestatus >/dev/null 2>&1; then "$definition" onestop || return 1; fi
  else
    ((user_service == 0)) || domain=gui/$(id -u)
    launchctl bootout "$domain/$name" 2>/dev/null || ! launchctl print "$domain/$name" >/dev/null 2>&1 || return 1
  fi
}
remove_owned_service() {
  local name=$1 definition=$2 pidfile
  if [[ "$platform" == linux && "$definition" == */background.service && "$definition" != "$systemd_unit_dir/$name.service" ]]; then
    rm -f -- "$definition"
  elif [[ "$platform" == linux ]]; then
    systemctl disable "$name" >/dev/null 2>&1 || true
    rm -f -- "$definition"
    systemctl daemon-reload || true
    systemctl reset-failed "$name" >/dev/null 2>&1 || true
  elif [[ "$platform" == freebsd ]]; then
    rm -f -- "$definition"
    for pidfile in "$pid_dir/$name.pid" "$pid_dir/$name.supervisor.pid"; do
      [[ ! -f "$pidfile" || -L "$pidfile" ]] || rm -f -- "$pidfile"
    done
  else
    rm -f -- "$definition"
  fi
}
# The installer command that reinstalls each kept installation with its own
# release, role and paths. A Master and the local Agent under the same root
# are reinstalled together, as the combined installation does.
reinstall_commands() {
  local item item_role item_version directory config_parent item_root command master_root='' agent_root='' together=0
  for item in ${uninstall_reinstall[@]+"${uninstall_reinstall[@]}"}; do
    IFS=$'\t' read -r item_role item_version directory config_parent item_root <<< "$item"
    [[ -n "$item_root" && "$directory" == "$item_root/$item_role/bin" ]] || continue
    if [[ "$item_role" == master ]]; then master_root=$item_root; else agent_root=$item_root; fi
  done
  [[ -z "$master_root" || "$master_root" != "$agent_root" ]] || together=1
  for item in ${uninstall_reinstall[@]+"${uninstall_reinstall[@]}"}; do
    IFS=$'\t' read -r item_role item_version directory config_parent item_root <<< "$item"
    [[ "$item_role" != agent || "$together" == 0 ]] || continue
    command="bash install.sh --role $item_role"
    [[ -z "$item_version" ]] || command+=" --version $item_version"
    if [[ -n "$item_root" && "$directory" == "$item_root/$item_role/bin" ]]; then
      [[ "$item_root" == "$(default_root)" ]] || command+=" --root-dir $(printf '%q' "$item_root")"
    else
      command+=" --install-dir $(printf '%q' "$directory") --config-dir $(printf '%q' "$config_parent")"
    fi
    if [[ "$item_role" == master ]]; then
      if ((together)); then command+=' --with-agent'; else command+=' --without-agent'; fi
    fi
    ((user_service == 0)) || command+=' --user'
    printf '  %s\n' "$command"
  done
}
run_uninstall() {
  local directory answer item kind first second third leftover suffix
  local -a leftovers=()
  if [[ -n "$install_dir" ]]; then
    safe_path "$install_dir"
    if [[ ! -e "$install_dir" ]]; then say 'Already uninstalled.' '已卸载。'; return 0; fi
    [[ -f "$install_dir/install.tsv" && ! -L "$install_dir/install.tsv" ]] || fail "$(say "No installation record in $install_dir" "$install_dir 中没有安装记录")"
    candidates=("$install_dir")
  else
    discover_installations "$role" "$service_name"
  fi
  uninstall_targets=(${candidates[@]+"${candidates[@]}"})
  if ((${#uninstall_targets[@]} == 0)); then
    say 'No installation made by this installer was found; nothing to uninstall. Use --root-dir, --install-dir or (macOS) --user for a custom installation.' '未找到由安装脚本安装的服务，无需卸载。自定义位置的安装请指定 --root-dir、--install-dir，macOS 用户服务请加 --user。'
    return 0
  fi
  # Every other installation counts, wherever it is, when deciding what is shared.
  local selected_root=$root_explicit
  if [[ "$platform" != linux || "$user_service" == 0 ]]; then root_explicit=0; fi
  discover_installations '' ''
  root_explicit=$selected_root
  for directory in ${candidates[@]+"${candidates[@]}"}; do
    listed_in "$directory" "${uninstall_targets[@]}" || uninstall_remaining+=("$directory")
  done
  for directory in "${uninstall_targets[@]}"; do plan_uninstall "$directory"; done
  if ((keep_data == 0 && ${#uninstall_remaining[@]} == 0)); then plan_cli_sessions; fi
  say 'Installations to uninstall:' '将卸载以下安装：'
  for directory in "${uninstall_targets[@]}"; do
    printf '  %s (%s): %s\n' "$(metadata_field "$directory/install.tsv" serviceName)" "$(metadata_field "$directory/install.tsv" role)" "$directory"
  done
  say 'Will remove:' '将删除：'
  for item in ${uninstall_removed[@]+"${uninstall_removed[@]}"}; do printf '  %s\n' "$item"; done
  if ((${#uninstall_kept[@]})); then
    say 'Will keep:' '将保留：'
    for item in "${uninstall_kept[@]}"; do printf '  %s\n' "$item"; done
  fi
  if ((keep_data == 0)); then say 'This deletes local databases and keys. Back them up first, or use --keep-data.' '将删除本机数据库和密钥。请先备份，或使用 --keep-data 保留。'; fi
  if ((${dry_run:-0})); then say 'Dry run. Nothing changed.' '仅预览，未做更改。'; return 0; fi
  if ((yes == 0)); then
    { : </dev/tty; } 2>/dev/null || fail "$(say 'Add --yes to uninstall without a prompt' '无交互终端，请加 --yes 确认卸载')"
    read -r -p "$(say 'Uninstall? [y/N] ' '确认卸载？[y/N] ')" answer </dev/tty
    [[ "$answer" == y || "$answer" == Y ]] || { say 'Cancelled; nothing was changed.' '已取消，未做任何更改。'; return 0; }
  fi
  if [[ "$platform" == linux ]]; then
    for directory in "${uninstall_targets[@]}"; do
      if [[ $(metadata_field "$directory/install.tsv" unit) == "$directory/background.service" ]]; then
        trap background_unlock EXIT
        background_lock "$directory"
      fi
    done
  fi
  # Stop every service before removing any file, so a failure leaves a
  # complete installation behind.
  for item in ${uninstall_services[@]+"${uninstall_services[@]}"}; do
    IFS=$'\t' read -r first second <<< "$item"
    printf "$(say 'Stopping %s...' '正在停止 %s…')\n" "$first"
    stop_owned_service "$first" "$second" || fail "$(say "Cannot stop $first; its files were kept. Stop it and retry." "无法停止 ${first}，已保留其文件。请停止该服务后重试。")"
  done
  for item in ${uninstall_services[@]+"${uninstall_services[@]}"}; do
    IFS=$'\t' read -r first second <<< "$item"
    remove_owned_service "$first" "$second"
  done
  for item in ${uninstall_actions[@]+"${uninstall_actions[@]}"}; do
    IFS=$'\t' read -r kind first second third <<< "$item"
    case "$kind" in
      file) rm -f -- "$first";;
      data)
        transfer_prune_state "$first" "$second" || fail "$(say "Cannot safely clean $first" "无法安全清理 $first")"
        [[ ! -d "$first" ]] || leftovers+=("$first");;
      backups)
        # Only this service's own backups: <service>-<UTC timestamp>.<random>,
        # exactly as created below. A prefix alone would also match a service
        # whose name extends this one (oss-transfer-agent-b).
        for leftover in "$first/$second-"*; do
          [[ -d "$leftover" && ! -L "$leftover" ]] || continue
          suffix=${leftover##*/}; suffix=${suffix#"$second-"}
          [[ "$suffix" =~ ^[0-9]{8}T[0-9]{6}Z\.[A-Za-z0-9]+$ ]] || continue
          if command -v mountpoint >/dev/null && mountpoint -q "$leftover"; then continue; fi
          # Upgrade backups can contain operator notes or unrelated files.
          # Remove only the files produced by the installer and its helper.
          local saved
          for saved in database database.key backup.json service.json install.tsv unit binary queue cli \
                       cli.cluster.json cli.local-auth.json data-cli.cluster.json data-cli.local-auth.json; do
            [[ -f "$leftover/$saved" && ! -L "$leftover/$saved" ]] || continue
            rm -f -- "$leftover/$saved"
          done
          rmdir -- "$leftover" 2>/dev/null || true
        done
        # The backup retention lock is shared by the directory's installations;
        # it goes only when nothing else is left there.
        if [[ $(ls -A "$first") == .retention.lock && -f "$first/.retention.lock" && ! -L "$first/.retention.lock" ]]; then
          rm -f -- "$first/.retention.lock"
        fi;;
      version)
        if [[ -d "$first" && ! -L "$first" && ! -L "$first/installed-version" ]]; then
          {
            printf '%s\n' "$second"
            if [[ -n "$third" ]]; then printf 'archiveSHA256\t%s\n' "$third"; fi
          } > "$first/installed-version"
        fi;;
      rmdir)
        if [[ "$platform" == linux && -L "$first/background.service.lock" ]]; then background_unlock "$first"; fi
        if [[ -d "$first" && ! -L "$first" ]]; then
          if [[ -z $(ls -A "$first") ]]; then rmdir -- "$first"
          elif ! listed_in "$first" ${leftovers[@]+"${leftovers[@]}"}; then leftovers+=("$first"); fi
        fi;;
    esac
  done
  for leftover in ${leftovers[@]+"${leftovers[@]}"}; do
    [[ ! -d "$leftover" ]] || printf "$(say 'Kept (contains other files): %s' '已保留（目录中还有其他文件）：%s')\n" "$leftover"
  done
  printf '\n=== %s ===\n' "$(say 'Uninstalled' '卸载完成')"
  if ((keep_data)); then
    say 'Configuration and data were kept. To reinstall with them, run:' '已保留配置和数据。如需沿用，请运行：'
    reinstall_commands
    ((uninstall_agent == 0)) || say 'Keep this node on the Master if you reinstall it; removing it there makes the kept identity unusable.' '如需重新安装，请勿在 Master 上移除此节点，否则保留的身份将无法再使用。'
  else
    ((uninstall_agent == 0)) || say 'If the node is still listed on the Master, remove it there: Nodes page, or oss-transfer-cli agent remove NODE --yes.' '如果 Master 上仍显示此节点，请在 Master 上移除：执行节点页面，或运行 oss-transfer-cli agent remove 节点 --yes。'
  fi
  ((uninstall_master == 0)) || say 'Agents that joined this Master can no longer reach it; uninstall them on their hosts with --uninstall --role agent.' '加入此 Master 的执行节点将无法再连接它；请在各自主机上运行安装脚本 --uninstall --role agent 卸载。'
}
# END uninstall
root_explicit=0; [[ -z "$root_dir" ]] || root_explicit=1
root_dir=${root_dir:-$(default_root)}
if [[ "$platform" == linux && "$user_service" == 1 ]]; then root_explicit=1; fi
if [[ -n "${background_action:-}" ]]; then
  background_control
  exit 0
fi
if ((uninstall)); then
  safe_path "$root_dir"
  run_uninstall
  exit 0
fi
if ((install_queue)); then
  safe_path "$root_dir"
  if [[ -z "$install_dir" ]]; then
    discover_installations master "$service_name"
    if ((root_explicit)); then
      want_role=master want_service=$service_name add_candidate "$root_dir/master"
    fi
    ((${#candidates[@]})) || fail "$(say 'No managed Master found. Specify --install-dir with the Master program directory.' '未找到已安装的 Master，请用 --install-dir 指定 Master 程序目录。')"
    if ((${#candidates[@]} != 1)); then
      printf '  %s\n' "${candidates[@]}" >&2
      fail "$(say 'Multiple Masters found. Select one with --service-name or --install-dir.' '发现多个 Master，请用 --service-name 或 --install-dir 选择。')"
    fi
    install_dir=${candidates[0]}
  fi
  if [[ "$platform" == linux && -f "$install_dir/background.service" ]]; then
    safe_path "$install_dir"
    trap 'background_unlock; clean_queue_stage' EXIT
    background_lock "$install_dir"
  else
    trap clean_queue_stage EXIT
  fi
  repair_queue
  exit 0
fi
if ((upgrade == 0)); then role=${role:-master}; fi
safe_path "$root_dir"
partial_backup=0
# A normal rerun also recognizes an installation whose binary or service was
# removed. Prefer saved paths; selecting a new root never moves existing data.
if [[ -n "$role" && -z "$adopt_config" ]]; then
  if [[ -z "$install_dir" ]]; then
    for candidate in "$root_dir/$role/bin" "$root_dir/$role"; do
      if [[ -f "$candidate/install.tsv" && ! -L "$candidate/install.tsv" ]]; then
        [[ -z "$service_name" || $(metadata_field "$candidate/install.tsv" serviceName) == "$service_name" ]] || continue
        install_dir=$candidate; break
      fi
    done
    if [[ -z "$install_dir" && "$platform" == linux && "$root_explicit" == 0 && -f "/opt/oss-transfer-go/$role/install.tsv" && ! -L "/opt/oss-transfer-go/$role/install.tsv" ]]; then
      if [[ -z "$service_name" || $(metadata_field "/opt/oss-transfer-go/$role/install.tsv" serviceName) == "$service_name" ]]; then install_dir=/opt/oss-transfer-go/$role; fi
    fi
    if [[ -z "$install_dir" ]]; then
      if [[ "$platform" == linux ]]; then legacy_bin=/opt/oss-transfer/$role; legacy_config=/etc/oss-transfer/$role
      elif [[ "$platform" == freebsd ]]; then legacy_bin=/usr/local/lib/oss-transfer/$role; legacy_config=/usr/local/etc/oss-transfer/$role
      elif ((user_service)); then legacy_bin="$HOME/Library/Application Support/OSS Transfer/$role/bin"; legacy_config="$HOME/Library/Application Support/OSS Transfer/$role/config"
      else legacy_bin=/usr/local/lib/oss-transfer/$role; legacy_config="/Library/Application Support/OSS Transfer/$role/config"; fi
      if ((root_explicit == 0)) && [[ -f "$legacy_bin/install.tsv" && ! -L "$legacy_bin/install.tsv" && ( -z "$service_name" || $(metadata_field "$legacy_bin/install.tsv" serviceName) == "$service_name" ) ]]; then install_dir=$legacy_bin
      elif [[ -f "$root_dir/$role/config/service.json" && ! -L "$root_dir/$role/config/service.json" ]]; then
        install_dir=$root_dir/$role/bin; config_dir=${config_dir:-$root_dir/$role/config}
      elif ((root_explicit == 0)) && [[ -f "$legacy_config/service.json" && ! -L "$legacy_config/service.json" && ( -z "$service_name" || $(config_field "$legacy_config/service.json" serviceName) == "$service_name" ) ]]; then
        install_dir=$legacy_bin; config_dir=${config_dir:-$legacy_config}
      fi
    fi
  fi
  if [[ -n "$install_dir" && -f "$install_dir/install.tsv" && ! -L "$install_dir/install.tsv" ]]; then
    upgrade=1
  elif [[ -n "$config_dir" && -f "$config_dir/service.json" && ! -L "$config_dir/service.json" ]]; then
    install_dir=${install_dir:-$root_dir/$role/bin}
    upgrade=1
  fi
fi
trusted_master_release() {
  [[ "$role" == agent && -n "$master_url" ]] || return 1
  local origin=${master_url%/} suffix
  [[ "$origin" =~ ^https?://(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9.-]+)(:[0-9]{1,5})?$ ]] || return 1
  [[ "$release_url" == "$origin"/api/agents/bootstrap/*/files ]] || return 1
  suffix=${release_url#"$origin"/api/agents/bootstrap/}; suffix=${suffix%/files}
  [[ "$suffix" =~ ^[A-Za-z0-9_-]+$ ]]
}
if [[ -z "$release_url" && -z "$package_dir" ]]; then
  # A copied offline bundle beside this installer (or in the current
  # directory) is used directly and never triggers a download.
  if [[ "$source" == auto ]] && package_dir=$(transfer_local_package_dir "${BASH_SOURCE[0]:-}" "$platform" "$arch"); then
    printf '%s: %s\n' "$(say 'Using local release files (offline)' '使用本地安装包目录（离线）')" "$package_dir"
  else
    package_dir=
    selected_source=$(transfer_select_source "$source" "$requested_version") || fail 'Cannot select a download source; use --source or --release-url'
    printf '%s: %s\n' "$(say 'Download source' '下载源')" "$selected_source"
    if [[ "$selected_source" == github ]]; then
      source_stage=$(mktemp -d "${TMPDIR:-/tmp}/oss-transfer-download.XXXXXX")
      trap 'rm -rf -- "$source_stage"' EXIT
      transfer_github_prepare "$requested_version" "$platform" "$arch" "$source_stage" || fail 'GitHub release verification failed'
      # Bash before 4.4 treats an empty "${array[@]}" as unset under set -u.
      bash "${BASH_SOURCE[0]}" ${original_args[@]+"${original_args[@]}"} --package-dir "$source_stage"
      exit 0
    fi
    release_part=$requested_version; [[ "$requested_version" == latest ]] || release_part=v$requested_version
    release_url=$(transfer_oss_base "$selected_source")/$release_part
  fi
fi
if [[ -n "$package_dir" && -L "$package_dir/manifest.tsv" ]]; then
  fail "$(say 'Use a regular file for manifest.tsv, not a symbolic link.' '请使用原始 manifest.tsv 文件，不支持符号链接。')"
fi
# An archive copied from a GitHub Release has no manifest.tsv beside it. Build
# one from the archive's internal checksums without contacting any server.
if [[ -n "$package_dir" && ! -e "$package_dir/manifest.tsv" ]]; then
  [[ -d "$package_dir" ]] || fail "$(say "Package directory not found: $package_dir" "安装包目录不存在：$package_dir")"
  local_stage=$(mktemp -d "${TMPDIR:-/tmp}/oss-transfer-local.XXXXXX")
  trap 'rm -rf -- "$local_stage"' EXIT
  transfer_local_prepare "$package_dir" "$platform" "$arch" "$local_stage" native-install.sh "${BASH_SOURCE[0]:-}" || fail "$(say 'Offline package verification failed' '离线安装包校验失败')"
  say "No manifest.tsv found; verified $package_dir/oss-transfer-$platform-$arch.tar.gz with its internal checksums." "未找到 manifest.tsv，已按压缩包内置校验和验证 $package_dir/oss-transfer-$platform-$arch.tar.gz。"
  package_dir=$local_stage
fi
if ((upgrade)); then
  if [[ -z "$install_dir" ]]; then
    discover_installations "$role" "$service_name"
    ((${#candidates[@]})) || fail 'No managed installation found; use --install-dir for an installation without a service definition'
    upgrade_plan() {
      local directory
      say 'Services to upgrade' '将升级以下服务'
      for directory in "${candidates[@]}"; do
        printf '  %s  %s\n' "$(metadata_field "$directory/install.tsv" serviceName)" "$directory"
      done
    }
    if ((yes == 0)); then
      # The caller pipes stdout through tee. Keep the whole interactive plan
      # on the same stream as the prompt so the last service cannot trail it.
      upgrade_plan >&2
      read -r -p "$(say 'Back up and upgrade? [y/N] ' '备份并升级？[y/N] ')" answer </dev/tty
      [[ "$answer" == y || "$answer" == Y ]] || exit 0
    else
      upgrade_plan
    fi
    # Resolve latest once so every installed role receives the same release.
    if [[ "$release_url" == */latest ]]; then
      [[ "$release_url" =~ ^https://[A-Za-z0-9.-]+(:[0-9]+)?/[A-Za-z0-9._~/-]+$ || "$release_url" =~ ^http://(127\.0\.0\.1|localhost)(:[0-9]+)?/[A-Za-z0-9._~/-]+$ ]] || fail 'Release URL must use HTTPS'
      pin_work=$(mktemp -d "${TMPDIR:-/tmp}/oss-transfer-version.XXXXXX")
      trap 'rm -rf -- "$pin_work"' EXIT
      protocol=https; [[ "$release_url" != http://* ]] || protocol=http,https
      curl -fsSL --globoff --proto "=$protocol" --proto-redir "=$protocol" --connect-timeout 10 --max-time 600 --retry 2 "$release_url/manifest.tsv" -o "$pin_work/latest.tsv"
      [[ $(wc -c < "$pin_work/latest.tsv") -lt 65536 && $(metadata_field "$pin_work/latest.tsv" format) == oss-transfer-go-v1 ]] || fail 'Invalid release manifest'
      pinned_version=$(metadata_field "$pin_work/latest.tsv" version)
      [[ "$pinned_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] || fail 'Invalid latest release version'
      release_url="${release_url%/latest}/v$pinned_version"
      curl -fsSL --globoff --proto "=$protocol" --proto-redir "=$protocol" --connect-timeout 10 --max-time 600 --retry 2 "$release_url/manifest.tsv" -o "$pin_work/versioned.tsv"
      [[ $(sha256 "$pin_work/latest.tsv") == "$(sha256 "$pin_work/versioned.tsv")" ]] || fail 'Latest and versioned release manifests differ; retry after publication finishes'
    fi
    # Each installation reports whether it changed; the caller (or this loop)
    # ends with one line when none did.
    own_result=
    if [[ -z "${OSS_TRANSFER_INSTALL_RESULT:-}" ]]; then
      own_result=$(mktemp "${TMPDIR:-/tmp}/oss-transfer-result.XXXXXX")
      export OSS_TRANSFER_INSTALL_RESULT=$own_result
    fi
    for directory in "${candidates[@]}"; do
      if [[ -n "$release_url" ]]; then
        bash "${BASH_SOURCE[0]}" ${original_args[@]+"${original_args[@]}"} --install-dir "$directory" --release-url "$release_url" --yes
      else
        # Pass the resolved local directory so each child stays offline.
        bash "${BASH_SOURCE[0]}" ${original_args[@]+"${original_args[@]}"} --install-dir "$directory" ${package_dir:+--package-dir "$package_dir"} --yes
      fi
    done
    if [[ -n "$own_result" ]]; then
      if [[ -s "$own_result" ]] && ! grep -qv $'^unchanged\t' "$own_result"; then printf '\n=== %s ===\n' "$(say 'Nothing changed' '无需更改')"; fi
      rm -f -- "$own_result"
    fi
    exit 0
  fi
  installed_metadata=$install_dir/install.tsv
  saved_root_dir=
  if [[ -f "$installed_metadata" && ! -L "$installed_metadata" ]]; then
    saved_role=$(metadata_field "$installed_metadata" role)
    [[ "$saved_role" == master || "$saved_role" == agent ]] || fail 'Invalid installed role'
    [[ -z "$role" || "$role" == "$saved_role" ]] || fail 'Installed role differs from --role'
    role=$saved_role
    service_name=${service_name:-$(metadata_field "$installed_metadata" serviceName)}
    saved_config=$(metadata_field "$installed_metadata" config)
    saved_data=$(metadata_field "$installed_metadata" dataDir)
    saved_root_dir=$(metadata_field "$installed_metadata" rootDir)
  else
    [[ -n "$role" && -n "$config_dir" ]] || fail 'No installation configuration found'
    saved_config=$config_dir/service.json
    saved_data=
  fi
  [[ "$saved_config" == /*/service.json && -f "$saved_config" && ! -L "$saved_config" ]] || fail 'Existing service configuration is missing or symlinked'
  config_dir=${config_dir:-$(dirname "$saved_config")}
  safe_path "$install_dir"
  safe_path "$(dirname "$saved_config")"
  installed_binary=$install_dir/oss-transfer-$role
  [[ ! -L "$installed_binary" && ( ! -e "$installed_binary" || -f "$installed_binary" ) ]] || fail 'Existing program is a link or non-file'
  if [[ -x "$installed_binary" ]] &&
     checked_data=$("$installed_binary" --config "$saved_config" --check-config 2>/dev/null | awk -F '\t' '$1=="dataDirectory"{print $2}') &&
     [[ -n "$checked_data" ]]; then
    saved_data=$checked_data
  else
    # Treat an unreadable program like a missing one. Use the saved path only
    # for discovery. The verified candidate must validate the configuration
    # before stopping the service, even when the version is unchanged.
    partial_backup=1
  fi
  if [[ -z "$saved_data" ]]; then
    saved_data=$(config_field "$saved_config" dataDirectory)
  fi
  service_name=${service_name:-$(config_field "$saved_config" serviceName)}
  [[ -n "$service_name" && -n "$saved_data" ]] || fail 'Existing configuration must contain serviceName and dataDirectory'
  data_dir=${data_dir:-$saved_data}
  # Only installations explicitly recorded as a unified layout retain their
  # root during automatic discovery. Older backupDir values may point at
  # temporary shared storage and are deliberately not inherited.
  if ((root_explicit == 0)) && [[ -n "$saved_root_dir" && "$install_dir" == "$saved_root_dir/$role/bin" && "$config_dir" == "$saved_root_dir/$role/config" && "$data_dir" == "$saved_root_dir/$role/data" ]]; then
    safe_path "$saved_root_dir"
    root_dir=$saved_root_dir
  fi
fi
role=${role:-master}
if [[ "$platform" == linux && "${root_explicit:-0}" == 0 && -z "$install_dir" && "$upgrade" == 0 && -f "/opt/oss-transfer-go/$role/install.tsv" ]]; then
  fail 'Installation exists; rerun with --upgrade'
fi
if [[ "$platform" == freebsd ]]; then
  service_name=${service_name:-oss_transfer_$role}
  [[ "$service_name" =~ ^[A-Za-z][A-Za-z0-9_]{0,99}$ ]] || fail 'FreeBSD service names must start with a letter and contain only letters, digits and underscores'
else
  service_name=${service_name:-oss-transfer-$role}
fi
[[ "$service_name" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$ ]] || fail 'Invalid service name'
if [[ "$platform" == linux ]]; then
  install_dir=${install_dir:-$root_dir/$role/bin}
  config_dir=${config_dir:-$root_dir/$role/config}
  data_dir=${data_dir:-$root_dir/$role/data}
  if [[ "$install_dir" == "$root_dir/$role/bin" || "$user_service" == 1 ]]; then backup_dir=${backup_dir:-$root_dir/$role/backups}; else backup_dir=${backup_dir:-/var/backups/oss-transfer/$role}; fi
elif [[ "$platform" == freebsd ]]; then
  [[ -f /etc/rc.subr && -x /usr/sbin/daemon ]] || fail 'FreeBSD rc.d and daemon are required'
  install_dir=${install_dir:-$root_dir/$role/bin}
  config_dir=${config_dir:-$root_dir/$role/config}
  data_dir=${data_dir:-$root_dir/$role/data}
  if [[ "$install_dir" == "$root_dir/$role/bin" ]]; then backup_dir=${backup_dir:-$root_dir/$role/backups}; else backup_dir=${backup_dir:-/var/backups/oss-transfer/$role}; fi
  unit=/usr/local/etc/rc.d/$service_name
  rc_name=$service_name
  supervisor_pidfile=/var/run/$service_name.supervisor.pid
  child_pidfile=/var/run/$service_name.pid
else
  command -v launchctl >/dev/null || fail 'launchd is required'
  if ((user_service)); then
    base="$root_dir/$role"
    install_dir=${install_dir:-$base/bin}
    unit="$HOME/Library/LaunchAgents/$service_name.plist"
    domain=gui/$(id -u)
  else
    base="$root_dir/$role"
    install_dir=${install_dir:-$base/bin}
    unit=/Library/LaunchDaemons/$service_name.plist
    domain=system
  fi
  config_dir=${config_dir:-$base/config}
  data_dir=${data_dir:-$base/data}
  backup_dir=${backup_dir:-$base/backups}
fi

for path in "$install_dir" "$config_dir" "$data_dir" "$backup_dir"; do safe_path "$path"; done
for left in "$install_dir" "$config_dir" "$data_dir" "$backup_dir"; do
  for right in "$install_dir" "$config_dir" "$data_dir" "$backup_dir"; do
    [[ "$left" == "$right" ]] && continue
    [[ "$left" != "$right/"* ]] || fail 'Binary, config, data and backup directories must not contain one another'
  done
done
[[ "$install_dir" != "$config_dir" && "$install_dir" != "$data_dir" && "$install_dir" != "$backup_dir" && "$config_dir" != "$data_dir" && "$config_dir" != "$backup_dir" && "$data_dir" != "$backup_dir" ]] || fail 'Installation directories must be separate'
config=$config_dir/service.json
binary=$install_dir/oss-transfer-$role
metadata=$install_dir/install.tsv
if [[ "$platform" == linux ]]; then
  linux_unit
  if ((background)) && [[ ! -s "${OSS_TRANSFER_INSTALL_RESULT:-}" ]]; then
    resume='bash install.sh start'
    [[ -z "${SUDO_USER:-}" || "$user_service" == 1 ]] || resume="sudo $resume"
    if [[ "$install_dir" != "$root_dir/$role/bin" ]]; then resume+=" --install-dir $(printf %q "$install_dir")"
    elif [[ "$root_dir" != "$(default_root)" ]]; then resume+=" --root-dir $(printf %q "$root_dir")"; fi
    ((user_service == 0)) || resume+=' --user'
    say "Background mode. After a reboot, run $resume" "后台运行，不随系统启动。重启后执行 $resume"
  fi
fi
global_cli=/usr/local/bin/oss-transfer-cli
if ((user_service)); then global_cli=$HOME/.local/bin/oss-transfer-cli; fi
previous_cli=''
if [[ -f "$metadata" && ! -L "$metadata" ]]; then previous_cli=$(metadata_field "$metadata" cliPath); fi

cli_belongs_to_data() {
  local cli=$1 path
  [[ -f "$config" && ! -L "$config" ]] || return 1
  for path in "$cli.cluster.json" "$cli.local-auth.json" "$data_dir/cli-cluster.json" "$data_dir/cli-local-auth.json"; do
    [[ -f "$path" && ! -L "$path" ]] || return 1
  done
  [[ $(config_field "$data_dir/cli-local-auth.json" role) == "$role" ]] || return 1
  cmp -s "$cli.cluster.json" "$data_dir/cli-cluster.json" && cmp -s "$cli.local-auth.json" "$data_dir/cli-local-auth.json"
}
if [[ -z "$previous_cli" ]] && cli_belongs_to_data "$global_cli"; then previous_cli=$global_cli; fi

default_cli_path() {
  local installed=$1
  if [[ ! -e "$global_cli" && ! -L "$global_cli" && ! -e "$global_cli.cluster.json" && ! -L "$global_cli.cluster.json" && ! -e "$global_cli.local-auth.json" && ! -L "$global_cli.local-auth.json" ]]; then
    if [[ -z "$installed" || "$role" == agent && "$installed" == "$install_dir/oss-transfer-cli" ]]; then
      printf '%s\n' "$global_cli"
      return
    fi
  fi
  printf '%s\n' "${installed:-$install_dir/oss-transfer-cli}"
}
cli_path=${cli_path:-$(default_cli_path "$previous_cli")}
safe_path "$(dirname "$cli_path")"
[[ "$cli_path" != *[$'\n\r\t"\\%$`']* && "$(basename "$cli_path")" == oss-transfer-cli ]] || fail 'CLI path must end in oss-transfer-cli'
for path in "$config_dir" "$data_dir" "$backup_dir"; do
  [[ "$cli_path" != "$path" && "$cli_path" != "$path/"* ]] || fail 'CLI must be outside configuration, data and backup directories'
done
[[ ! -L "$cli_path" && ( ! -e "$cli_path" || -f "$cli_path" ) ]] || fail 'CLI path must be a regular file'
for path in "$cli_path.cluster.json" "$cli_path.local-auth.json"; do
  [[ ! -L "$path" && ( ! -e "$path" || -f "$path" ) ]] || fail "CLI connection must be a regular file: $path"
  if [[ -f "$path" ]]; then had_cli_sidecars=1; fi
done
for path in "$data_dir/cli-cluster.json" "$data_dir/cli-local-auth.json"; do
  [[ ! -L "$path" && ( ! -e "$path" || -f "$path" ) ]] || fail "CLI connection must be a regular file: $path"
  if [[ -f "$path" ]]; then had_data_cli_connections=1; fi
done
existed=0
if [[ -f "$metadata" && ! -L "$metadata" ]]; then
  [[ -z "$adopt_config" ]] || fail 'Existing installation found; rerun without --adopt-config'
  existed=1
  [[ $(awk -F '\t' '$1=="role"{print $2}' "$metadata") == "$role" && $(awk -F '\t' '$1=="serviceName"{print $2}' "$metadata") == "$service_name" && $(awk -F '\t' '$1=="config"{print $2}' "$metadata") == "$config" && $(awk -F '\t' '$1=="unit"{print $2}' "$metadata") == "$unit" ]] || fail 'Existing installation identity does not match'
  [[ ! -L "$binary" && ( ! -e "$binary" || -f "$binary" ) && -f "$config" && ! -L "$config" ]] || fail 'Existing installation configuration is missing or symlinked'
elif [[ -z "$adopt_config" && -f "$config" && ! -L "$config" ]]; then
  existed=1
  [[ ! -L "$binary" && ( ! -e "$binary" || -f "$binary" ) ]] || fail 'Existing program is a link or non-file'
  say 'Existing configuration found; preserving its data.' '已发现原有配置，将保留现有数据。'
  # A leftover service is accepted only if it names these exact program and
  # config paths. An unrelated service must never be stopped by recovery.
  if [[ -f "$unit" ]]; then
    if [[ "$platform" == linux ]]; then
      grep -Fx "ExecStart=\"$binary\" --config \"$config\"" "$unit" >/dev/null || fail 'Existing service does not match this installation'
    elif [[ "$platform" == darwin ]]; then
      [[ $(/usr/libexec/PlistBuddy -c 'Print :ProgramArguments:0' "$unit") == "$binary" && $(/usr/libexec/PlistBuddy -c 'Print :ProgramArguments:2' "$unit") == "$config" ]] || fail 'Existing service does not match this installation'
    else
      grep -Fx "# oss-transfer-install: $install_dir" "$unit" >/dev/null || fail 'Existing service does not match this installation'
    fi
  fi
else
  ((upgrade == 0)) || fail 'No managed installation found; V4.0.x requires database migration first'
  for path in "$install_dir" "$config_dir" "$data_dir"; do
    [[ -n "$adopt_config" && "$path" == "$data_dir" ]] && continue
    [[ ! -e "$path" || -z $(ls -A "$path") ]] || fail "Refusing nonempty directory without its service.json: $path"
  done
  [[ ! -e "$unit" && ! -L "$unit" ]] || fail "Service already exists: $service_name"
fi
if ((existed)) && [[ ! -f "$binary" || ! -f "$metadata" ]]; then partial_backup=1; fi
if [[ -f "$cli_path" ]]; then had_cli=1; fi
if ((had_cli || had_cli_sidecars)); then
  if ((existed == 0)) || [[ ! -f "$metadata" ]] || [[ $(awk -F '\t' '$1=="cliPath"{print $2}' "$metadata") != "$cli_path" ]]; then
    if ! ((existed)) || ! cli_belongs_to_data "$cli_path"; then
      ((replace_cli)) || fail "CLI already exists: $cli_path; use --replace-cli to back it up and replace it, or choose --cli-path"
    fi
  fi
fi
if ((existed)); then
  if [[ -n "$previous_cli" && "$previous_cli" != "$cli_path" ]]; then
    # Only move this Agent's own CLI into an unused global slot. In particular,
    # an existing Master's CLI is never adopted or replaced by an Agent upgrade.
    [[ "$role" == agent && "$previous_cli" == "$install_dir/oss-transfer-cli" && "$cli_path" == "$global_cli" && ! -e "$cli_path" && ! -L "$cli_path" && ! -e "$cli_path.cluster.json" && ! -L "$cli_path.cluster.json" && ! -e "$cli_path.local-auth.json" && ! -L "$cli_path.local-auth.json" ]] || fail 'CLI relocation requires this Agent own CLI and an unused global path'
    [[ -f "$previous_cli" && ! -L "$previous_cli" ]] || fail 'Installed CLI is missing or symlinked'
    for path in "$previous_cli.cluster.json" "$previous_cli.local-auth.json"; do
      [[ ! -L "$path" && ( ! -e "$path" || -f "$path" ) ]] || fail "CLI connection must be a regular file: $path"
    done
    cli_migrated=1
  fi
fi
[[ ! -L "$unit" ]] || fail 'Service definition is a symlink'
mount_guard=
if [[ "$platform" == linux && "$background" == 0 ]]; then
  # A failed query must not be reported as an existing unmanaged service.
  load_state=$(systemd_property "$service_name" LoadState) || fail "Cannot query systemd for $service_name; check that systemd is running"
  if ((existed == 0)) && [[ "$load_state" != not-found ]]; then fail 'An unmanaged service already exists'; fi
  if ((existed)); then
    mount_guard=$(systemd_mount_guard) || fail "$(say 'Review service overrides before upgrading. Only a single Agent mount guard is supported.' '请检查服务附加配置。仅支持单独设置 Agent 挂载保护。')"
  fi
elif [[ "$platform" == darwin ]]; then
  if ((existed == 0)) && launchctl print "$domain/$service_name" >/dev/null 2>&1; then fail 'An unmanaged launchd service already exists'; fi
fi
work=$(mktemp -d "${TMPDIR:-/tmp}/oss-transfer-install.XXXXXX")
backup=
owned_backup=
was_active=0
agent_maintenance_started=0
agent_waiting_for_master=0
enrollment_requested=0
enrollment_attempted=0
enrollment_failed=0
enrollment_plan=''
switch_from=''
switch_token=''
switch_started=0
switch_archive=''
was_enabled=0
had_unit=0
[[ ! -f "$unit" ]] || had_unit=1
cleanup() {
  local result=$?
  if [[ "${background:-0}" == 1 ]]; then background_unlock; fi
  if [[ -n "${queue_stage:-}" ]]; then clean_queue_stage; fi
  rm -rf -- "$work"
  [[ -z "${local_stage:-}" ]] || rm -rf -- "$local_stage"
  if [[ -n "$backup" && -d "$backup" ]]; then
    if [[ "${enrollment_plan:-}" == switch && "$result" == 0 ]]; then
      printf '%s: %s\n' "$(say 'Previous configuration' '原配置备份')" "$backup"
    else
      printf '%s: %s\n' "$(say 'Backup retained' '已保留备份')" "$backup" >&2
    fi
  fi
  return "$result"
}
trap cleanup EXIT
fetch() {
  local name=$1 protocol=https
  if [[ "$release_url" == http://* ]]; then protocol=http,https; fi
  if [[ -n "$package_dir" ]]; then
    local source_file=$package_dir/$name
    # A single offline install.sh stages any missing installer assets next
    # to this private runner. Never substitute for an existing or linked
    # file. The Master verifies each asset against the release manifest.
    case "$name" in
      install.sh|native-install.sh|Install.ps1)
        if [[ ! -e "$source_file" && ! -L "$source_file" && -n "${BASH_SOURCE[0]:-}" ]]; then
          source_file=$(dirname "${BASH_SOURCE[0]}")/$name
        fi;;
    esac
    [[ -f "$source_file" && ! -L "$source_file" ]] || fail "Release file missing: $name"
    cp "$source_file" "$work/$name"
  else
    # An invited Master may be an IPv6 literal; curl 7.29 would glob its brackets.
    curl --fail --silent --show-error --location --globoff --proto "=$protocol" --proto-redir "=$protocol" --connect-timeout 10 --max-time 600 --retry 2 "$release_url/$name" -o "$work/$name"
  fi
}
if [[ -n "$release_url" ]]; then
  release_url=${release_url%/}
  [[ "$release_url" =~ ^https://[A-Za-z0-9.-]+(:[0-9]+)?/[A-Za-z0-9._~/-]+$ || "$release_url" =~ ^http://(127\.0\.0\.1|localhost)(:[0-9]+)?/[A-Za-z0-9._~/-]+$ ]] || trusted_master_release || fail 'Release URL must use HTTPS or the invited Master'
fi
fetch manifest.tsv
[[ $(wc -c < "$work/manifest.tsv") -lt 65536 ]] || fail 'Manifest too large'
[[ $(awk -F '\t' '$1=="format"{print $2}' "$work/manifest.tsv") == oss-transfer-go-v1 ]] || fail 'Unknown release format'
version=$(awk -F '\t' '$1=="version"{print $2}' "$work/manifest.tsv")
[[ "$version" =~ ^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$ ]] || fail 'Invalid release version'
transfer_check_version "$requested_version" "$version" "$package_dir" || exit 1
if [[ -n "$release_url" && -n "${OSS_TRANSFER_INSTALL_MANIFEST_SHA256:-}" ]]; then
  [[ $(sha256 "$work/manifest.tsv") == "$OSS_TRANSFER_INSTALL_MANIFEST_SHA256" ]] ||
    fail "$(say 'The download source changed during installation. Retry with a consistent release.' '安装期间下载源的清单已变更。请在版本一致后重试。')"
fi
if [[ "$release_url" == */latest ]]; then
  [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || fail 'Invalid latest release version'
  latest_manifest_sha=$(sha256 "$work/manifest.tsv")
  release_url="${release_url%/latest}/v$version"
  fetch manifest.tsv
  [[ $(sha256 "$work/manifest.tsv") == "$latest_manifest_sha" ]] || fail 'Latest and versioned release manifests differ; retry after publication finishes'
fi
# Data written by a newer release may not be readable by an older one. The
# installation record names the release that last used the data; after an
# uninstall with --keep-data, a marker beside the kept configuration does.
check_recorded_version() {
  local recorded_version='' answer
  if ((existed)); then
    if [[ -f "$metadata" && ! -L "$metadata" ]]; then recorded_version=$(metadata_field "$metadata" version)
    elif [[ -f "$config_dir/installed-version" && ! -L "$config_dir/installed-version" ]]; then recorded_version=$(head -n 1 "$config_dir/installed-version")
    fi
  fi
  [[ -n "$recorded_version" ]] && transfer_version_older "$version" "$recorded_version" || return 0
  if ((force)); then
    say "Warning: installing $version, older than $recorded_version, which last used this data (--force)." "警告：将安装 ${version}，比上次使用这些数据的 ${recorded_version} 更旧（已加 --force）。" >&2
  elif ((yes == 0)) && { : </dev/tty; } 2>/dev/null; then
    read -r -p "$(say "The $service_name data was last used by $recorded_version; $version is older and may not read it. Install $version anyway? [y/N] " "${service_name} 的数据上次由 ${recorded_version} 使用；${version} 是更旧的版本，可能无法读取这些数据。仍要安装 ${version} 吗？[y/N] ")" answer </dev/tty
    if [[ "$answer" != y && "$answer" != Y ]]; then
      say 'Cancelled; nothing was changed.' '已取消，未做任何更改。'
      report_result unchanged
      exit 0
    fi
  else
    fail "$(say "The $service_name data was last used by $recorded_version; $version is older and may not read it. Nothing was changed. Add --version $recorded_version to install that release, or --force to install $version anyway." "${service_name} 的数据上次由 ${recorded_version} 使用；${version} 是更旧的版本，可能无法读取这些数据。未做任何更改。请加 --version ${recorded_version} 安装该版本，或加 --force 仍安装 ${version}。")"
  fi
}
check_recorded_version
# Rerunning the same release over a complete, running installation changes
# nothing. Anything missing or stale, an enrollment, adoption or CLI change
# still runs the installation, which repairs it.
installation_current() {
  local installed_cli_version job
  ((existed && ${partial_backup:-0} == 0 && force == 0 && replace_cli == 0 && cli_migrated == 0 && token_stdin == 0)) || return 1
  [[ -z "$adopt_config" && -z "${TRANSFER_JOIN_TOKEN:-}" ]] || return 1
  [[ -f "$metadata" && ! -L "$metadata" && -f "$binary" && ! -L "$binary" && -f "$unit" && ! -L "$unit" && -f "$cli_path" && ! -L "$cli_path" ]] || return 1
  [[ $(metadata_field "$metadata" version) == "$version" && $(metadata_field "$metadata" cliPath) == "$cli_path" ]] || return 1
  [[ $("$binary" --version 2>/dev/null) == "oss-transfer-$role $version "* ]] || return 1
  installed_cli_version=$("$cli_path" --version --json 2>/dev/null | sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p') || return 1
  [[ "$installed_cli_version" == "$version" ]] || return 1
  if [[ "${background:-0}" == 1 ]]; then background_pid "$unit" >/dev/null || return 1
  elif [[ "$platform" == linux ]]; then systemctl is-active --quiet "$service_name" || return 1
  elif [[ "$platform" == freebsd ]]; then "$unit" onestatus >/dev/null 2>&1 || return 1
  else
    # A loaded job is not necessarily running: a revoked Agent or a cleanly
    # stopped Master stays loaded. Only the job's own (top-level) state counts.
    job=$(launchctl print "$domain/$service_name" 2>/dev/null) || return 1
    grep -qx $'\tstate = running' <<< "$job" || return 1
  fi
  # A Master also keeps the release's Agent packages.
  if [[ "$role" == master ]] && [[ $(awk -F '\t' '$1=="asset" && ($2=="install.sh" || $2=="native-install.sh" || $2=="Install.ps1") {print $2}' "$work/manifest.tsv" | LC_ALL=C sort -u | wc -l | tr -d ' ') == 3 ]]; then
    [[ -f "$data_dir/packages/manifest.tsv" && ! -L "$data_dir/packages/manifest.tsv" && $(metadata_field "$data_dir/packages/manifest.tsv" version) == "$version" ]] || return 1
  fi
}
# A skipped reinstall still says where the installation is and how to use it,
# as a completed one does; tooling reads the Installation/CLI/Tasks labels.
print_current_installation() {
  printf '\n%s: %s\n%s: %s\n' "$(say 'Service' '服务')" "$service_name" "$(say 'Configuration' '配置文件')" "$config"
  printf 'Installation: %s\n' "$install_dir"
  printf 'CLI: %s\n' "$cli_path"
  printf 'Tasks: %q task list\n' "$cli_path"
}
if installation_current; then
  queue_path=$install_dir/oss-transfer-queue
  if queue_supported && ! queue_is_current; then
    repair_queue
    if ((queue_changed)); then
      print_current_installation
      exit 0
    fi
  fi
  if ((yes == 0)) && { : </dev/tty; } 2>/dev/null; then
    read -r -p "$(say "$service_name v$version is already installed and running. Reinstall it anyway? [y/N] " "$service_name v$version 已安装且正在运行。仍要重新安装吗？[y/N] ")" answer </dev/tty
    if [[ "$answer" != y && "$answer" != Y ]]; then
      say "Nothing was changed." "未做任何更改。"
      print_current_installation
      report_result unchanged
      exit 0
    fi
  else
    say "$service_name is already v$version and running; nothing was changed. Add --force to reinstall it." "$service_name 已是 v$version 且正在运行，未做任何更改。如需重新安装，请加 --force。"
    print_current_installation
    report_result unchanged
    exit 0
  fi
fi
filename=oss-transfer-$role-$platform-$arch
record=$(awk -F '\t' -v os="$platform" -v arch="$arch" -v role="$role" '$1=="file" && $2==os && $3==arch && $4==role {print $5 "\t" $6 "\t" $7}' "$work/manifest.tsv")
IFS=$'\t' read -r listed checksum length <<< "$record"
[[ "$listed" == "$filename" && "$checksum" =~ ^[a-f0-9]{64}$ && "$length" =~ ^[0-9]+$ && "$record" != *$'\n'* ]] || fail 'Missing or invalid platform binary'
cli_filename=oss-transfer-cli-$platform-$arch
cli_record=$(awk -F '\t' -v os="$platform" -v arch="$arch" '$1=="file" && $2==os && $3==arch && $4=="cli" {print $5 "\t" $6 "\t" $7}' "$work/manifest.tsv")
IFS=$'\t' read -r cli_listed cli_checksum cli_length <<< "$cli_record"
[[ "$cli_listed" == "$cli_filename" && "$cli_checksum" =~ ^[a-f0-9]{64}$ && "$cli_length" =~ ^[0-9]+$ && "$cli_record" != *$'\n'* ]] || fail 'Missing or invalid CLI manifest entry'
archive_name='' archive_checksum='' previous_archive=''
if [[ -f "$metadata" && ! -L "$metadata" ]]; then previous_archive=$(metadata_field "$metadata" archiveSHA256)
elif [[ -f "$config_dir/installed-version" && ! -L "$config_dir/installed-version" ]]; then previous_archive=$(metadata_field "$config_dir/installed-version" archiveSHA256); fi
if awk -F '\t' '$1=="archive" {found=1} END {exit !found}' "$work/manifest.tsv"; then
  archive_root=oss-transfer-$platform-$arch
  archive_name=$archive_root.tar.gz
  archive_record=$(awk -F '\t' -v os="$platform" -v arch="$arch" '$1=="archive" && $2==os && $3==arch {if (NF!=6) print "invalid"; else print $4 "\t" $5 "\t" $6}' "$work/manifest.tsv")
  IFS=$'\t' read -r archive_listed archive_checksum archive_length <<< "$archive_record"
  [[ "$archive_listed" == "$archive_name" && "$archive_checksum" =~ ^[a-f0-9]{64}$ && "$archive_length" =~ ^[0-9]+$ && "$archive_record" != *$'\n'* ]] || fail 'Missing or invalid platform archive'
  command -v tar >/dev/null || fail 'tar is required to read release archives'
  fetch "$archive_name"
  [[ $(wc -c < "$work/$archive_name" | tr -d ' ') == "$archive_length" && $(sha256 "$work/$archive_name") == "$archive_checksum" ]] || fail 'Archive checksum mismatch'
  extract_binary() {
    local member="$archive_root/oss-transfer-$1" destination=$2 entry
    entry=$(LC_ALL=C tar -tvzf "$work/$archive_name" -- "$member") || fail "Archive member missing: $member"
    [[ "$entry" == -* && "$entry" != *$'\n'* ]] || fail "Archive member must be one regular file: $member"
    # Write only this literal member to our chosen temporary file. Never let
    # archive paths, links or other entries create files on the target host.
    tar -xOzf "$work/$archive_name" -- "$member" > "$work/$destination" || fail "Cannot read archive member: $member"
  }
  extract_binary "$role" "$filename"
  extract_binary cli "$cli_filename"
else
  # Releases before archive-based installation expose individual binaries.
  fetch "$filename"
  fetch "$cli_filename"
fi
[[ $(wc -c < "$work/$filename" | tr -d ' ') == "$length" && $(sha256 "$work/$filename") == "$checksum" ]] || fail 'Binary checksum mismatch'
[[ $(wc -c < "$work/$cli_filename" | tr -d ' ') == "$cli_length" && $(sha256 "$work/$cli_filename") == "$cli_checksum" ]] || fail 'CLI checksum mismatch'
chmod 700 "$work/$filename"
chmod 700 "$work/$cli_filename"
# Keep a complete, verified installer set on the Master. Older release layouts
# without all three installers remain usable through the upstream join route.
master_packages=
if [[ "$role" == master && -n "${archive_name:-}" ]]; then
  package_assets=$(awk -F '\t' '$1=="asset" && ($2=="install.sh" || $2=="native-install.sh" || $2=="Install.ps1") {print $2}' "$work/manifest.tsv" | LC_ALL=C sort -u | wc -l | tr -d ' ')
  if [[ "$package_assets" == 3 ]]; then
    master_packages=$work/master-packages
    mkdir "$master_packages"
    cp "$work/manifest.tsv" "$work/$archive_name" "$master_packages/"
    for asset in install.sh native-install.sh Install.ps1; do
      record=$(awk -F '\t' -v name="$asset" '$1=="asset" && $2==name {if(NF!=4) print "invalid"; else print $3 "\t" $4}' "$work/manifest.tsv")
      IFS=$'\t' read -r asset_checksum asset_length <<< "$record"
      [[ "$asset_checksum" =~ ^[a-f0-9]{64}$ && "$asset_length" =~ ^[0-9]+$ && "$record" != *$'\n'* ]] || fail "Invalid installer manifest entry: $asset"
      fetch "$asset"
      [[ $(wc -c < "$work/$asset" | tr -d ' ') == "$asset_length" && $(sha256 "$work/$asset") == "$asset_checksum" ]] || fail "Installer checksum mismatch: $asset"
      cp "$work/$asset" "$master_packages/$asset"
    done
    # Offline bundles may include additional platforms. Retain only archives
    # named by this exact manifest, and verify each one before publishing it.
    if [[ -n "$package_dir" ]]; then
      while IFS=$'\t' read -r kind asset_os asset_arch asset checksum length extra; do
        [[ "$kind" == archive && "$asset" != "$archive_name" ]] || continue
        [[ "$asset_os" =~ ^[a-z0-9]+$ && "$asset_arch" =~ ^[a-z0-9]+$ && ( "$asset" == "oss-transfer-$asset_os-$asset_arch.tar.gz" || "$asset" == "oss-transfer-$asset_os-$asset_arch.zip" ) && -z "$extra" && "$checksum" =~ ^[a-f0-9]{64}$ && "$length" =~ ^[0-9]+$ ]] || fail 'Invalid offline platform archive entry'
        [[ -e "$package_dir/$asset" || -L "$package_dir/$asset" ]] || continue
        [[ -f "$package_dir/$asset" && ! -L "$package_dir/$asset" ]] || fail "Offline archive must be a regular file: $asset"
        [[ $(wc -c < "$package_dir/$asset" | tr -d ' ') == "$length" && $(sha256 "$package_dir/$asset") == "$checksum" ]] || fail "Offline archive checksum mismatch: $asset"
        cp "$package_dir/$asset" "$master_packages/$asset"
      done < "$work/manifest.tsv"
    fi
  fi
fi
# A standalone Agent has no Master package directory. Keep only the current
# host archive. Never remove a directory or replace an unrecognized file.
publish_agent_archive() {
  local folder=$data_dir/packages target=$data_dir/packages/$archive_name old staged
  [[ "$role" == agent && -n "$archive_name" ]] || return 0
  [[ ! -L "$folder" ]] || return 1
  [[ -d "$folder" ]] || mkdir -m 700 "$folder" || return 1
  [[ -O "$folder" && ! -L "$target" ]] || return 1
  if [[ -e "$target" ]]; then
    transfer_trusted_file "$target" || return 1
    old=$(sha256 "$target") || return 1
    [[ "$old" != "$archive_checksum" ]] || return 0
    [[ "$old" == "$previous_archive" ]] || return 1
  fi
  staged=$(mktemp "$folder/.archive.XXXXXX") || return 1
  if ! cp "$work/$archive_name" "$staged" || [[ $(sha256 "$staged") != "$archive_checksum" ]] || ! mv -f "$staged" "$target"; then
    rm -f -- "$staged"
    return 1
  fi
}
publish_master_packages() {
  [[ -n "$master_packages" ]] || return 0
  local destination=$data_dir/packages staged previous
  [[ ! -L "$destination" && ( ! -e "$destination" || -d "$destination" ) ]] || return 1
  staged=$(mktemp -d "$data_dir/.packages-new.XXXXXX") || return 1
  chmod 700 "$staged"
  if ! cp "$master_packages/"* "$staged/"; then rm -rf -- "$staged"; return 1; fi
  previous=$(mktemp -d "$data_dir/.packages-old.XXXXXX") || { rm -rf -- "$staged"; return 1; }
  rmdir "$previous" || return 1
  if [[ -d "$destination" ]] && ! mv "$destination" "$previous"; then rm -rf -- "$staged"; return 1; fi
  if ! mv "$staged" "$destination"; then
    if [[ -d "$previous" ]]; then mv "$previous" "$destination" || true; fi
    rm -rf -- "$staged"; return 1
  fi
  [[ ! -d "$previous" ]] || rm -rf -- "$previous"
}
[[ $("$work/$filename" --version) == "oss-transfer-$role $version "* ]] || fail 'Binary version or platform check failed'
[[ $("$work/$cli_filename" --version --json | sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p') == "$version" ]] || fail 'CLI version or platform check failed'
if [[ "$role" == agent ]]; then
  if ((token_stdin)); then
    IFS= read -r TRANSFER_JOIN_TOKEN || true
    [[ -n "${TRANSFER_JOIN_TOKEN:-}" ]] || fail 'Copy a new Agent join command from Nodes > Add node'
  fi
  if [[ -n "${TRANSFER_JOIN_TOKEN:-}" ]]; then
    [[ -n "$master_url" ]] || fail 'Copy a new Agent join command from Nodes > Add node'
    enrollment_requested=1
    export TRANSFER_JOIN_TOKEN
  fi
fi
if ((existed)) || [[ -n "$adopt_config" ]]; then
  source_config=${adopt_config:-$config}
  [[ -f "$source_config" && ! -L "$source_config" ]] || fail 'Existing configuration must be a regular file'
  "$work/$filename" --config "$source_config" --check-config > "$work/config.tsv"
  [[ $(awk -F '\t' '$1=="serviceName"{print $2}' "$work/config.tsv") == "$service_name" ]] || fail 'Configured service name differs from installed service'
  actual_data=$(awk -F '\t' '$1=="dataDirectory"{print $2}' "$work/config.tsv")
  [[ "$actual_data" == "$data_dir" ]] || fail "Configured data directory differs; rerun with --data-dir '$actual_data'"
  cp -p "$source_config" "$work/service.json"
else
  if [[ "$role" == agent ]]; then
    [[ -n "$master_url" ]] || fail 'Copy an Agent join command from Nodes > Add node'
    ((enrollment_requested)) || fail 'Copy an Agent join command from Nodes > Add node'
  fi
  if [[ "$role" == master ]]; then listen_json=",\"listen\":\"$listen\""; else listen_json=; fi
  [[ "$listen" != *[$'\n\r\t"\\']* ]] || fail 'Invalid listener'
  printf '{"serviceName":"%s","dataDirectory":"%s","readyFile":"%s/runtime/ready","logFile":"%s/logs/service.log"%s}\n' "$service_name" "$data_dir" "$data_dir" "$data_dir" "$listen_json" > "$work/service.json"
  "$work/$filename" --config "$work/service.json" --check-config > "$work/config.tsv"
fi
ready_file=$(awk -F '\t' '$1=="readyFile"{print $2}' "$work/config.tsv")
log_file=$(awk -F '\t' '$1=="logFile"{print $2}' "$work/config.tsv")
for path in "$ready_file" "$ready_file.request" "$ready_file.committed" "$log_file"; do
  safe_path "$(dirname "$path")"
  [[ ! -L "$path" && ( ! -e "$path" || -f "$path" ) ]] || fail "Service file is a link or non-file: $path"
done
database=$data_dir/$role.db
if [[ "$role" == agent && ( -e "$data_dir/.oss-transfer-switching" || -L "$data_dir/.oss-transfer-switching" ) ]]; then
  [[ $(metadata_field "$work/config.tsv" enrollmentPlan) == 1 ]] ||
    fail "$(say 'Use the current Agent package to recover an interrupted switch.' '上次切换中断，请用新版 Agent 安装包恢复。')"
  say 'Restoring files from an interrupted Agent switch…' '上次切换中断，正在恢复原 Agent 文件…'
  OSS_TRANSFER_JOIN_TOKEN='' "$work/$filename" --config "$work/service.json" --rollback-master-switch
fi
[[ ! -L "$database" && ( ! -e "$database" || -f "$database" ) ]] || fail 'Database must be a regular file'
[[ ! -e "$data_dir/CURRENT" && ! -e "$data_dir/rocksdb/CURRENT" ]] || fail 'RocksDB requires an explicit migration; Java data will not be replaced'
if ((existed)) || [[ -n "$adopt_config" ]]; then [[ -s "$database" ]] || fail 'Existing Go database missing; refusing to initialize an empty replacement'; fi
# Service-managed data directories do not support an individually mounted DB.
if [[ "$platform" == linux ]] && command -v mountpoint >/dev/null && mountpoint -q "$database" 2>/dev/null; then fail 'Database file is a mount point'; fi
if ((switch_master)) && { ((enrollment_requested == 0)) || [[ ! -s "$database" ]]; }; then
  fail "$(say 'Switching requires an existing Agent and a new invitation.' '切换集群需要已有 Agent 和新邀请。')"
fi
if ((yes == 0 && enrollment_requested == 0)) || [[ "$yes" == 0 && ! -s "$database" ]]; then
  printf '%s %s %s (%s/%s)\n' "$([[ $existed == 1 ]] && printf Upgrade || printf Install)" "$role" "$version" "$platform" "$arch"
  read -r -p 'Continue? [y/N] ' answer </dev/tty
  [[ "$answer" == y || "$answer" == Y ]] || exit 0
fi
maintain_backups() {
  local action=$1 result count
  local args=(--backup-maintenance "$action" --backup-dir "$backup_dir" --config "$config")
  if [[ "$action" == complete ]]; then args+=(--backup-entry "$(basename "$backup")"); fi
  if ! result=$(trap - ERR; "$work/$filename" "${args[@]}"); then
    printf 'Warning: could not finish upgrade backup maintenance (%s). Check %s.\n' "$action" "$backup_dir" >&2
    return 1
  fi
  if [[ "$action" == prune ]]; then
    count=$(printf '%s\n' "$result" | sed -n 's/.*"count"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p')
    if [[ "$count" =~ ^[0-9]+$ ]] && ((count > 0)); then
      printf "$(say 'Removed %s completed upgrade backup(s).' '已清理 %s 个已完成升级的旧备份。')\n" "$count"
    fi
  fi
}
finish_backup() {
  local path name
  [[ -n "$backup" ]] || return 0
  if ((existed && ${partial_backup:-0} == 0)); then
    # Keep this snapshot through a disconnected upgrade. It is eligible for
    # the next normal cleanup, after the operator can check reconnection.
    if maintain_backups complete && ((agent_waiting_for_master == 0)); then maintain_backups prune || true; fi
  else
    # CLI replacement and database adoption do not create a complete managed
    # upgrade snapshot. Only remove the directory made by this invocation.
    if [[ "$backup" != "$owned_backup" || "$(dirname "$backup")" != "$backup_dir" || "$backup" != "$backup_dir/$service_name-"* || ! -d "$backup" || -L "$backup" ]]; then
      printf 'Warning: temporary backup path changed; retained %s.\n' "$backup" >&2
      return 0
    fi
    for path in "$backup"/* "$backup"/.[!.]* "$backup"/..?*; do
      [[ -e "$path" || -L "$path" ]] || continue
      name=${path##*/}
      if [[ "$name" != database && "$name" != database.key && "$name" != service.json && "$name" != cli && "$name" != cli.cluster.json && "$name" != cli.local-auth.json && "$name" != data-cli.cluster.json && "$name" != data-cli.local-auth.json && "$name" != binary && "$name" != queue && "$name" != install.tsv && "$name" != unit || ! -f "$path" || -L "$path" ]]; then
        printf 'Warning: unexpected temporary backup contents; retained %s.\n' "$backup" >&2
        return 0
      fi
    done
    if ! rm -f -- "$backup/database" "$backup/database.key" "$backup/service.json" "$backup/cli" "$backup/cli.cluster.json" "$backup/cli.local-auth.json" "$backup/data-cli.cluster.json" "$backup/data-cli.local-auth.json" "$backup/binary" "$backup/queue" "$backup/install.tsv" "$backup/unit" || ! rmdir -- "$backup"; then
      printf 'Warning: could not remove temporary backup: %s\n' "$backup" >&2
    fi
  fi
}
check_backup_space() {
  local path size required=65536 available probe
  # Only completed, managed backups are pruned before this check. Unrecognized
  # or failed upgrade backups must not be removed to make room.
  mkdir -p "$backup_dir" || fail "Cannot create backup directory: $backup_dir. The service has not been stopped."
  probe=$(mktemp "$backup_dir/.oss-transfer-write.XXXXXX") || fail "Cannot write to backup directory: $backup_dir. The service has not been stopped."
  if ! printf 'backup preflight\n' > "$probe"; then
    rm -f -- "$probe" || true
    fail "Cannot write to backup directory: $backup_dir. The service has not been stopped."
  fi
  rm -f -- "$probe" || fail "Cannot remove backup directory probe: $backup_dir. The service has not been stopped."
  for path in "$database" "$database.key" "$binary" "${queue_path:-}" "$cli_path" "$cli_path.cluster.json" "$cli_path.local-auth.json" "$data_dir/cli-cluster.json" "$data_dir/cli-local-auth.json"; do
    [[ -f "$path" ]] || continue
    if [[ "${enrollment_plan:-}" == switch || "${enrollment_plan:-}" == inspect || "${enrollment_plan:-}" == pending ]]; then
      [[ "$path" != "$database" && "$path" != "$database.key" ]] || continue
    fi
    size=$(LC_ALL=C ls -ln "$path" | awk '{print $5}')
    [[ "$size" =~ ^[0-9]+$ ]] || fail "Cannot determine backup size: $path"
    required=$((required+(size+1023)/1024))
  done
  available=$(LC_ALL=C df -Pk "$backup_dir" | awk 'END {print $4}')
  [[ "$available" =~ ^[0-9]+$ ]] || fail "Cannot determine available backup space: $backup_dir"
  if ((available < required)); then
    fail "Not enough space for the upgrade backup: $backup_dir needs $(((required+1023)/1024)) MiB; $((available/1024)) MiB available. Free space or choose --backup-dir on another disk. The service has not been stopped."
  fi
}
# END backup preflight
backup_cli_sidecars() {
  local suffix kind path name
  for suffix in cluster.json local-auth.json; do
    for kind in cli data-cli; do
      path=$cli_path.$suffix
      if [[ "$kind" == data-cli ]]; then path=$data_dir/cli-$suffix; fi
      [[ ! -L "$path" && ( ! -e "$path" || -f "$path" ) ]] || return 1
      [[ -f "$path" ]] || continue
      name=$kind.$suffix
      # The backup is private before any credential bytes are copied.
      (umask 077; set -C; cat "$path" > "$backup/$name") || return 1
    done
  done
}
restore_cli_sidecars() {
  local suffix kind path saved temporary
  for suffix in cluster.json local-auth.json; do
    for kind in cli data-cli; do
      path=$cli_path.$suffix
      if [[ "$kind" == data-cli ]]; then path=$data_dir/cli-$suffix; fi
      saved=${backup:+$backup/$kind.$suffix}
      [[ ! -L "$path" && ( ! -e "$path" || -f "$path" ) && ! -L "$saved" && ( ! -e "$saved" || -f "$saved" ) ]] || return 1
      if [[ -f "$saved" ]]; then
        temporary=$(mktemp "$path.restore.XXXXXX") || return 1
        if ! chmod 600 "$temporary" || ! cat "$saved" > "$temporary"; then rm -f "$temporary"; return 1; fi
        if [[ "$suffix" == cluster.json ]] && ! chmod 644 "$temporary"; then rm -f "$temporary"; return 1; fi
        if ! mv -f "$temporary" "$path"; then rm -f "$temporary"; return 1; fi
      else
        rm -f "$path" || return 1
      fi
    done
  done
}
finish_agent_maintenance() {
  ((agent_maintenance_started)) || return 0
  if [[ "$agent_waiting_for_master" == 0 ]] && "$work/$filename" --config "$config" --upgrade-maintenance end --upgrade-maintenance-file "$work/agent-maintenance.json" >/dev/null 2>&1; then
    agent_maintenance_started=0
  else
    say 'Agent upgrade protection may still be active. It expires automatically within 30 minutes.' '任务保护可能仍在生效，最长 30 分钟后自动解除。' >&2
  fi
}
# What to do after this run's join failed, from the Agent's explanation: the
# Master refuses an unusable invitation with 403 and a registered node or
# address with 409. Only a request that never reached the Master is a
# connection problem.
enrollment_advice() {
  local reason
  reason=$(cat "$work/enroll.log" 2>/dev/null) || reason=
  if grep -q 'does not support Agent enrollment checks' <<< "$reason"; then
    say 'Update the destination Master and generate a new join command. Keep the original Agent data.' '请先更新目标 Master，再生成加入指令。请保留原 Agent 数据。'
  elif grep -q 'HTTP 403' <<< "$reason"; then
    say 'The Master rejected the invitation: it is invalid, has expired (invitations are valid for 30 minutes) or was already used by another node. Generate a new join command for this host in Nodes > Add node and run it.' 'Master 拒绝了加入凭证：凭证无效、已过期（有效期 30 分钟）或已被其他节点使用。请在“执行节点 → 添加节点”中为这台主机重新生成加入命令后运行。'
  elif grep -q 'HTTP 409' <<< "$reason"; then
    say 'The Master rejected the join: this node, or another node with the same address, is already registered. A node that is still registered does not need to join again; to rejoin, remove the old node in Nodes first, then generate a new join command.' 'Master 拒绝了加入：此节点或同一地址的其他节点已注册。仍在册的节点无需重新加入；如需重新加入，请先在“执行节点”中移除旧节点，再重新生成加入命令。'
  elif grep -qiE 'dial tcp|no such host|connection refused|network is unreachable|i/o timeout|deadline exceeded|x509|certificate' <<< "$reason"; then
    say 'Agent data and enrollment state were retained. Check the connection to the Master, then run the same command again.' '已保留 Agent 数据和注册状态。请检查与 Master 的连接，然后重新运行同一条命令。'
  else
    say 'Agent data and enrollment state were retained. Fix the problem above, then run the same command again; it retries with the same identity.' '已保留 Agent 数据和注册状态。请解决上述问题后重新运行同一条命令，将以同一身份重试。'
  fi
}
# BEGIN Agent enrollment preflight
# Even a console command containing --yes must not silently replace an Agent.
check_enrollment() {
  local mode=$1 plan previous
  if ! plan=$(trap - ERR; OSS_TRANSFER_JOIN_TOKEN="$TRANSFER_JOIN_TOKEN" "$work/$filename" --config "$work/service.json" --master-url "$master_url" --plan-enrollment "$mode" 2>"$work/enroll.log"); then
    cat "$work/enroll.log" >&2
    enrollment_advice >&2
    return 1
  fi
  IFS=$'\t' read -r enrollment_plan previous <<< "$plan"
  case "${enrollment_plan:-}" in
    switch)
      if [[ -n "$switch_from" && "$switch_from" != "$previous" ]]; then
        say 'The previous Master changed. Run the command again.' '原 Master 已变化，请重新运行安装命令。' >&2
        return 1
      fi
      if [[ -z "$switch_from" ]]; then
        transfer_confirm_switch "$lang" "$previous" "$master_url" "$switch_master" || return $?
        switch_from=$previous
      fi;;
    inspect) [[ "$mode" == check ]] || return 1;;
    pending)
      if ((switch_master)); then
        say 'Finish the first enrollment without --switch-master.' '请去掉 --switch-master，先完成首次加入。' >&2
        return 1
      fi
      # An unfinished enrollment has no snapshot eligible for automatic pruning.
      partial_backup=1;;
    current|rejoin|legacy)
      if [[ "$enrollment_plan" == legacy && "$switch_master" == 1 ]]; then
        say 'Update the Master before switching.' '切换前请先更新目标 Master。' >&2
        return 1
      fi
      if [[ -n "$switch_from" ]]; then
        say 'Agent registration changed. Run the command again.' '节点注册状态已变化，请重新运行安装命令。' >&2
        return 1
      fi;;
    *) say 'Cannot verify Agent registration.' '无法核对节点归属。' >&2; return 1;;
  esac
}
# END Agent enrollment preflight
rollback() {
  local result=$? restore_ready=1
  trap - ERR INT TERM
  set +e
  if ((existed)); then say 'Restoring the previous installation.' '正在恢复原安装。' >&2; fi
  if [[ -f "$unit" ]] && ! stop_service >/dev/null 2>&1; then
    printf 'Rollback stopped: the service could not be stopped. Current files retained; backup: %s\n' "$backup" >&2
    exit 1
  fi
  if ((${queue_changed:-0})); then
    if [[ -n "$queue_previous" ]]; then
      if ! cp -p "$backup/queue" "$queue_stage/restore" || ! mv -f "$queue_stage/restore" "$queue_path"; then
        printf 'Queue rollback failed; backup: %s\n' "$backup" >&2; exit 1
      fi
    elif [[ "$queue_path" -ef "$queue_stage/export/oss-transfer-queue" ]]; then
      rm -f -- "$queue_path"
    fi
  fi
  if ((${switch_started:-0})); then
    if ! OSS_TRANSFER_JOIN_TOKEN="$switch_token" "$work/$filename" --config "$work/service.json" --master-url "$master_url" --rollback-master-switch; then
      say 'Cannot verify the original Agent. Files retained. The service remains stopped.' '无法核对原 Agent，已保留文件，服务保持停止。' >&2
      exit 1
    fi
    enrollment_requested=0
  fi
  if ((cli_changed)); then
    if ((had_cli)); then
      if ! cp -p "$backup/cli" "$cli_path.restore" || ! mv -f "$cli_path.restore" "$cli_path"; then
        printf 'CLI rollback failed; backup: %s\n' "$backup" >&2; exit 1
      fi
    else
      rm -f "$cli_path"
    fi
    if ! restore_cli_sidecars; then printf 'CLI connection rollback failed; backup: %s\n' "$backup" >&2; exit 1; fi
  fi
  if ((existed)); then
    if ((enrollment_attempted == 0)) && [[ -f "$backup/database" ]] && ! "$work/$filename" --config "$backup/service.json" --restore-state "$backup/database"; then
      printf 'Database rollback incomplete. Current files retained; backup: %s\n' "$backup" >&2
      exit 1
    fi
    if [[ -f "$backup/binary" ]]; then cp -p "$backup/binary" "$binary.restore" && mv -f "$binary.restore" "$binary"; else rm -f "$binary"; fi
    cp -p "$backup/service.json" "$config"
    if [[ -f "$backup/install.tsv" ]]; then cp -p "$backup/install.tsv" "$metadata"; else rm -f "$metadata"; fi
    if [[ -f "$backup/unit" ]]; then cp -p "$backup/unit" "$unit"; else rm -f "$unit"; fi
    if [[ "$platform" == linux && "${background:-0}" == 0 ]]; then systemctl daemon-reload; fi
    if ((was_active)) && [[ -f "$backup/binary" ]]; then
      if prepare_start && start_service && wait_ready; then finish_agent_maintenance;
      else
        restore_ready=0
        printf '%s: %s\n' "$(say 'Files restored. Original service not ready. Check the log' '文件已恢复，原服务尚未就绪，请查看日志')" "$log_file" >&2
      fi
    fi
  else
    rm -f "$unit"
    if [[ "$platform" == linux && "${background:-0}" == 0 ]]; then systemctl daemon-reload; fi
    if ((enrollment_attempted == 0)) && [[ -n "$adopt_config" && -f "$backup/database" ]]; then
      if ! "$work/$filename" --config "$work/service.json" --restore-state "$backup/database"; then
        printf 'Database rollback incomplete. Current database retained; backup: %s\n' "$backup" >&2
        exit 1
      fi
      printf 'Restored the adopted database. Backup: %s\n' "$backup" >&2
    fi
    printf 'Installation failed. Files retained for diagnosis; log: %s\n' "$log_file" >&2
    # A failed join is not a startup error; enrollment_advice explains it.
    if ((enrollment_failed)); then :
    elif [[ -s "$database" ]]; then
      printf 'After correcting the startup error, retry with --upgrade.\n' >&2
    else
      printf 'No database was initialized. Inspect the startup error before retrying.\n' >&2
    fi
  fi
  if ((${switch_started:-0} && enrollment_failed == 0 && restore_ready)); then
    say 'Previous Agent restored. Generate a fresh command if the invitation was used.' '已恢复原 Agent。邀请已使用时，请从新 Master 重新生成加入指令。' >&2
  elif ((enrollment_failed)); then
    enrollment_advice >&2
  elif ((enrollment_attempted)); then
    say 'The Agent joined the cluster; its data and identity were retained. Fix the problem above, then run the same command again.' 'Agent 已加入集群，数据和身份信息已保留。请解决上述问题后重新运行同一条命令。' >&2
  fi
  [[ $result != 0 ]] || result=1
  exit "$result"
}
check_listener
if ((background)); then
  mkdir -p "$install_dir"
  background_lock "$install_dir"
  if ((existed == 0)) && [[ -f "$metadata" ]]; then fail 'Another installation just completed. Run again to check its status.'; fi
  background_check_state "$unit" "$binary"
fi
# Finish the export and verify the driver before stopping an existing service.
if queue_supported; then
  mkdir -p "$install_dir"
  prepare_queue "$work/$filename" "$work/$cli_filename"
fi
if ((enrollment_requested)) && [[ -s "$database" ]]; then
  if [[ $(metadata_field "$work/config.tsv" enrollmentPlan) == 1 ]]; then
    check_enrollment check || { status=$?; if [[ "$status" == 2 ]]; then exit 0; fi; exit 1; }
    if [[ "${enrollment_plan:-}" == current && -f "$data_dir/cli-cluster.json" && $(config_field "$data_dir/cli-cluster.json" masterUrl) == "$master_url" ]] &&
       (token_stdin=0; unset TRANSFER_JOIN_TOKEN; installation_current); then
      say 'Agent already joined this Master.' 'Agent 已加入此 Master。'
      print_current_installation
      report_result unchanged
      exit 0
    fi
  elif ((switch_master)) || { [[ -f "$data_dir/cli-cluster.json" ]] && [[ $(config_field "$data_dir/cli-cluster.json" masterUrl) != "$master_url" ]]; }; then
    fail "$(say 'This package cannot switch Masters. Update the Master and use its new invitation.' '此安装包不支持切换集群。请先更新 Master，再使用新邀请。')"
  fi
fi
if [[ -n "$mount_guard" ]]; then
  verify_mount_guard || fail "$(say 'Agent mount guard changed. Check it before retrying.' 'Agent 挂载保护已变化，请核对后重试。')"
fi
if ((existed)) && [[ "${enrollment_plan:-}" != switch && "${enrollment_plan:-}" != inspect ]]; then
  maintain_backups prune || true
fi
if ((existed || had_cli || had_cli_sidecars || had_data_cli_connections)) || [[ -n "$adopt_config" ]]; then
  check_backup_space
fi
mkdir -p "$install_dir" "$config_dir" "$data_dir" "$backup_dir" "$(dirname "$unit")"
chmod 700 "$install_dir" "$config_dir" "$data_dir" "$backup_dir"
if ((existed)); then
  backup=$(mktemp -d "$backup_dir/$service_name-$(date -u +%Y%m%dT%H%M%SZ).XXXXXX")
  owned_backup=$backup
  printf '%s: %s\n' "$(say 'Backup' '备份')" "$backup"
  if [[ -f "$binary" ]]; then cp -p "$binary" "$backup/binary"; fi
  if [[ -n "$queue_previous" && ( "$queue_previous" != "$queue_sha" || ! -x "$queue_path" ) ]]; then
    cp -p "$queue_path" "$backup/queue"
  fi
  cp -p "$config" "$backup/service.json"
  if [[ -f "$metadata" ]]; then cp -p "$metadata" "$backup/install.tsv"; fi
  if [[ -f "$unit" ]]; then cp -p "$unit" "$backup/unit"; fi
  if active; then was_active=1; fi
  if [[ "$platform" == linux && "$background" == 0 ]] && systemctl is-enabled --quiet "$service_name"; then was_enabled=1; fi
  if [[ "$role" == agent && "$enrollment_requested" == 0 ]]; then
    say 'Protecting Agent tasks during the upgrade...' '正在保护升级期间的 Agent 任务…'
    # Older Agents may have no local grant. Maintenance suppresses takeover,
    # but is not required to stop the service and take a consistent backup.
    if "$work/$filename" --config "$config" --upgrade-maintenance begin --upgrade-maintenance-file "$work/agent-maintenance.json" >/dev/null 2>&1; then
      agent_maintenance_started=1
    else
      say 'Continuing the local upgrade without confirmed protection. Other nodes may take over tasks while this Agent is offline.' '未确认任务保护，继续本地升级。Agent 离线期间，其他节点可能接管任务。' >&2
    fi
  fi
  trap rollback ERR INT TERM
  printf "$(say 'Stopping %s...' '正在停止 %s…')\n" "$service_name"
  stop_service
  if [[ "${enrollment_plan:-}" == inspect ]]; then
    check_enrollment offline || {
      status=$?
      if [[ "$status" == 2 ]]; then
        enrollment_requested=0
        if ((was_active)); then prepare_start; start_service; wait_ready; fi
        trap - ERR INT TERM
        partial_backup=1 finish_backup
        exit 0
      fi
      false
    }
    if [[ "${enrollment_plan:-}" != switch ]]; then (check_backup_space); fi
  fi
  # Recheck the database lock after stopping the service; a manual process may
  # still own it. Take a consistent snapshot only when all writers are stopped.
  if [[ "${enrollment_plan:-}" != switch && "${enrollment_plan:-}" != pending ]]; then
    "$work/$filename" --config "$backup/service.json" --backup-state "$backup/database"
  fi
elif [[ -n "$adopt_config" ]]; then
  backup=$(mktemp -d "$backup_dir/$service_name-$(date -u +%Y%m%dT%H%M%SZ).XXXXXX")
  owned_backup=$backup
  printf '%s: %s\n' "$(say 'Backup' '备份')" "$backup"
  cp -p "$work/service.json" "$backup/service.json"
  if [[ "${enrollment_plan:-}" != switch && "${enrollment_plan:-}" != pending ]]; then
    "$work/$filename" --config "$backup/service.json" --backup-state "$backup/database"
  fi
fi
if ((had_cli || had_cli_sidecars || had_data_cli_connections)); then
  if [[ -z "$backup" ]]; then
    backup=$(mktemp -d "$backup_dir/$service_name-$(date -u +%Y%m%dT%H%M%SZ).XXXXXX")
    owned_backup=$backup
    printf '%s: %s\n' "$(say 'Backup' '备份')" "$backup"
  fi
  if ((had_cli)); then cp -p "$cli_path" "$backup/cli"; fi
  backup_cli_sidecars
fi
trap rollback ERR INT TERM
printf "$(say 'Installing %s %s...' '正在安装 %s %s…')\n" "$role" "$version"
cp "$work/$filename" "$binary.new"
chmod 755 "$binary.new"
mv -f "$binary.new" "$binary"
if [[ ! -d "$(dirname "$cli_path")" ]]; then
  mkdir -p "$(dirname "$cli_path")"
  chmod 755 "$(dirname "$cli_path")"
fi
cp "$work/$cli_filename" "$cli_path.new"
chmod 755 "$cli_path.new"
mv -f "$cli_path.new" "$cli_path"
cli_changed=1
if [[ -n "$queue_sha" ]]; then publish_queue; fi
if ((existed == 0)); then cp "$work/service.json" "$config"; chmod 600 "$config"; fi
printf 'role\t%s\nserviceName\t%s\nconfig\t%s\nunit\t%s\nversion\t%s\n' "$role" "$service_name" "$config" "$unit" "$version" > "$metadata"
printf 'cliPath\t%s\nbackupDir\t%s\ndataDir\t%s\n' "$cli_path" "$backup_dir" "$data_dir" >> "$metadata"
if [[ -n "${archive_checksum:-}" ]]; then printf 'archiveSHA256\t%s\n' "$archive_checksum" >> "$metadata"; fi
if [[ -n "${queue_sha:-}" ]]; then printf 'queueSHA256\t%s\n' "$queue_sha" >> "$metadata"; fi
if [[ "$install_dir" == "$root_dir/$role/bin" && "$config_dir" == "$root_dir/$role/config" && "$data_dir" == "$root_dir/$role/data" ]]; then
  printf 'rootDir\t%s\n' "$root_dir" >> "$metadata"
fi
if ((enrollment_requested)); then
  if [[ "${enrollment_plan:-}" == switch ]]; then
    switch_token=$TRANSFER_JOIN_TOKEN
    switch_started=1
    say 'Joining the new Master…' '正在加入新集群…'
    if ! OSS_TRANSFER_JOIN_TOKEN="$switch_token" "$work/$filename" --config "$work/service.json" --master-url "$master_url" --switch-master >"$work/switch.path" 2>"$work/enroll.log"; then
      cat "$work/enroll.log" >&2
      enrollment_failed=1
      false
    fi
    switch_archive=$(cat "$work/switch.path")
    printf '%s: %s\n' "$(say 'Previous Agent data' '原 Agent 数据')" "$switch_archive"
    # The new service publishes its own connection and administrative grant.
    rm -f -- "$cli_path.cluster.json" "$cli_path.local-auth.json"
  else
    if ((existed)) || [[ -n "$adopt_config" ]]; then
      say 'Rejoining the Agent to the cluster...' '正在将 Agent 重新加入集群…'
    fi
    # A join may commit on the Master even when its response is lost. Keep the
    # durable pending/new identity on failure so the next attempt is idempotent.
    enrollment_attempted=1
    enrollment_args=(--enroll-only)
    if [[ "${enrollment_plan:-}" == rejoin || "${enrollment_plan:-}" == current ]]; then
      enrollment_args=(--reconnect-master "${enrollment_plan:-}")
      if [[ "${enrollment_plan:-}" == current ]]; then enrollment_attempted=0; fi
    fi
    # The Agent's explanation decides the advice if the join fails.
    if ! OSS_TRANSFER_JOIN_TOKEN="$TRANSFER_JOIN_TOKEN" "$binary" --config "$config" --master-url "$master_url" "${enrollment_args[@]}" 2> "$work/enroll.log"; then
      cat "$work/enroll.log" >&2
      enrollment_failed=1
      false
    fi
    cat "$work/enroll.log" >&2
  fi
fi
unset TRANSFER_JOIN_TOKEN
if ((background)); then
  printf 'ExecStart="%s" --config "%s"\n' "$binary" "$config" > "$unit"
elif [[ "$platform" == linux ]]; then
  service_limits=$(systemd_limits)
  cat > "$unit" <<EOF
[Unit]
Description=OSS Transfer Go $role
After=network-online.target
Wants=network-online.target
[Service]
Type=simple
ExecStart="$binary" --config "$config"
WorkingDirectory=$data_dir
Restart=on-failure
RestartSec=5
# The Agent exits with 78 after the Master removed it; do not restart it.
RestartPreventExitStatus=78
TimeoutStopSec=45
KillMode=control-group
UMask=0077
$service_limits
[Install]
WantedBy=multi-user.target
EOF
elif [[ "$platform" == freebsd ]]; then
  cat > "$unit" <<EOF
#!/bin/sh
# PROVIDE: $rc_name
# REQUIRE: NETWORKING
# KEYWORD: shutdown
# oss-transfer-install: $install_dir
. /etc/rc.subr
name="$rc_name"
rcvar="\${name}_enable"
command="/usr/sbin/daemon"
pidfile="$supervisor_pidfile"
procname="/usr/sbin/daemon"
command_args="-f -r -R 5 -P $supervisor_pidfile -p $child_pidfile -- \"$binary\" --config \"$config\""
load_rc_config "\$name"
: \${${rc_name}_enable:=YES}
run_rc_command "\$1"
EOF
else
  xml() { printf '%s' "$1" | sed 's/\&/\&amp;/g;s/</\&lt;/g;s/>/\&gt;/g'; }
  cat > "$unit" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>$(xml "$service_name")</string>
<key>ProgramArguments</key><array><string>$(xml "$binary")</string><string>--config</string><string>$(xml "$config")</string></array>
<key>WorkingDirectory</key><string>$(xml "$data_dir")</string>
<key>RunAtLoad</key><true/><key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ThrottleInterval</key><integer>5</integer><key>ExitTimeOut</key><integer>45</integer>
<key>Umask</key><integer>63</integer>
</dict></plist>
EOF
  plutil -lint "$unit" >/dev/null
fi
if [[ "$platform" == freebsd ]]; then chmod 755 "$unit"; else chmod 644 "$unit"; fi
prepare_start
printf "$(say 'Starting %s...' '正在启动 %s…')\n" "$service_name"
start_service
wait_ready
if [[ "$platform" == linux && "${background:-0}" == 0 ]]; then
  if ((existed == 0 || had_unit == 0 || was_enabled)); then systemctl enable "$service_name" >/dev/null; fi
fi
trap - ERR INT TERM
finish_agent_maintenance
unset switch_token
if commit_start; then
  if [[ "${enrollment_plan:-}" != switch ]]; then finish_backup; fi
  if ((cli_migrated)); then rm -f "$previous_cli" "$previous_cli.cluster.json" "$previous_cli.local-auth.json"; fi
fi
if ! publish_master_packages; then
  if [[ "$role" == master ]]; then
    print_console_access
    print_initial_credentials
  fi
  fail "$(say 'Service installed, but could not retain Agent packages; rerun the installer to repair the package cache' '服务已就绪，但 Agent 安装包保存失败。请重新运行安装脚本修复。')"
fi
if ! publish_agent_archive; then
  say 'Agent installed. Could not cache the archive for offline use.' 'Agent 已安装，离线安装包未能缓存。' >&2
fi
# The installation record now names the release that uses the data.
rm -f -- "$config_dir/installed-version"
printf '\n%s: %s\n%s: %s\n%s: %s\n' "$(say 'Service' '服务')" "$service_name" "$(say 'Configuration' '配置文件')" "$config" "$(say 'Log' '日志')" "$log_file"
# These two labels are also consumed by installation tooling.
printf 'Installation: %s\n' "$install_dir"
printf 'CLI: %s\n' "$cli_path"
printf 'Tasks: %q task list\n' "$cli_path"
if [[ -n "$queue_sha" ]]; then printf '%s: %s\n' "$(say 'Queue component' 队列组件)" "$queue_path"; fi
if ((agent_waiting_for_master)); then
  printf '\n=== %s %s · %s ===\n' "$role" "$version" "$(say 'Upgraded locally, waiting for the Master. The Agent will reconnect automatically.' '本机升级完成，等待连接 Master。Agent 会自动重连。')"
else
  printf '\n=== %s %s · %s ===\n' "$role" "$version" "$(say 'Installed successfully' '安装成功')"
fi
report_result installed
if [[ "$role" == master ]]; then
  print_console_access
fi
print_initial_credentials
