#!/usr/bin/env bash
# Public installer: default to native services; Compose is an explicit option.
set +x
set -euo pipefail
umask 077
# The brace group is parsed in full before it runs; a truncated piped download
# therefore fails with a syntax error instead of running a partial script.
{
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
# BEGIN embedded native installer
# Generated from deploy/native/install.sh; offline maintenance and installation fallback.
transfer_embedded_native_installer() {
  cat <<'OSS_TRANSFER_EMBEDDED_NATIVE_INSTALLER'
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
OSS_TRANSFER_EMBEDDED_NATIVE_INSTALLER
}
# END embedded native installer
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
# BEGIN embedded offline assets
# Generated by scripts/sync-installer-source.py.
transfer_embedded_windows_installer() {
  cat <<'OSS_TRANSFER_EMBEDDED_WINDOWS_INSTALLER'
﻿# Native Go service installation. Run from an elevated PowerShell session.
# .\Install.ps1 -Uninstall [-Role master|agent] [-KeepData] [-DryRun] [-Yes]
[CmdletBinding()]
param(
    [ValidateSet('master','agent')][string]$Role,
    [ValidateSet('auto','github','jdoss','jdoss-internal')][string]$Source = 'auto',
    [ValidateSet('en','zh')][string]$Lang,
    [string]$Version = 'latest',
    [string]$ReleaseUrl,
    [string]$PackageDir,
    [string]$AdoptConfig,
    [string]$CliPath,
    [switch]$ReplaceCli,
    [string]$InstallDir,
    [string]$ConfigDir,
    [string]$DataDir,
    [string]$BackupDir,
    [string]$RootDir,
    [string]$ServiceName,
    [string]$Listen = '0.0.0.0:1685',
    [string]$MasterUrl,
    [string]$JoinUrl,
    [switch]$SwitchMaster,
    [switch]$Upgrade,
    [switch]$Uninstall,
    [switch]$KeepData,
    [switch]$DryRun,
    [switch]$WithAgent,
    [switch]$WithoutAgent,
    [switch]$Yes,
    # Install a release older than the one that last used the data.
    [switch]$Force,
    [ValidateRange(10,600)][int]$StartupTimeout = 120
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
function Resolve-InstallLanguage([string]$Requested,[string]$Inherited,[string]$Culture) {
    if ($Requested -in @('en','zh')) { return $Requested }
    if ($Inherited -in @('en','zh')) { return $Inherited }
    if ($Culture.StartsWith('zh',[StringComparison]::OrdinalIgnoreCase)) { return 'zh' }
    return 'en'
}
function Get-InstallText([string]$English,[string]$Chinese) {
    if ($Lang -eq 'zh') { return $Chinese }
    return $English
}
$Lang = Resolve-InstallLanguage $Lang $env:OSS_TRANSFER_INSTALL_LANG (Get-UICulture).Name
# Source resolution is kept separate from service operations so malformed downloads
# are rejected before an existing installation is stopped.
function Protect-Directory([string]$Path) {
    [IO.Directory]::CreateDirectory($Path) | Out-Null
    $acl = New-Object Security.AccessControl.DirectorySecurity
    $acl.SetAccessRuleProtection($true,$false)
    foreach ($sid in @('S-1-5-18','S-1-5-32-544',$identity.User.Value)) {
        $principal = New-Object Security.Principal.SecurityIdentifier($sid)
        $rule = New-Object Security.AccessControl.FileSystemAccessRule($principal,'FullControl','ContainerInherit,ObjectInherit','None','Allow')
        $acl.AddAccessRule($rule)
    }
    Set-Acl -LiteralPath $Path -AclObject $acl
}
function Normalize-ReleaseVersion([string]$Value) {
    if ($Value -ceq 'latest') { return $Value }
    if ($Value -cnotmatch '^v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?\z') { throw 'Version must be latest or a release such as v4.1.5.' }
    return 'v' + ($Value -replace '^v','')
}
function Assert-RequestedRelease([string]$Requested,[string]$Actual,[string]$Directory) {
    if ($Requested -ceq 'latest' -or $Requested -ceq ('v'+$Actual)) { return }
    if ($Directory) {
        throw ((Get-InstallText 'Local release files are version {0}, not {1}. Check -PackageDir or -Version.' '本地安装包版本为 {0}，需要 {1}。请检查 -PackageDir 或 -Version。') -f $Actual,$Requested.Substring(1))
    }
    throw ((Get-InstallText 'The download source returned version {0}, expected {1}.' '下载源返回的版本为 {0}，需要 {1}。') -f $Actual,$Requested.Substring(1))
}
# Mirrors transfer_version_older in release-version.sh: $true when release
# $Candidate has lower Semantic Versioning precedence than $Recorded
# (4.1.41 < 4.2.0-rc.1 < 4.2.0). An unparsable version never compares.
function Test-OlderRelease([string]$Candidate,[string]$Recorded) {
    $pattern = '^([0-9]+)\.([0-9]+)\.([0-9]+)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+.*)?$'
    $left = [Regex]::Match($Candidate,$pattern)
    $right = [Regex]::Match($Recorded,$pattern)
    if (-not $left.Success -or -not $right.Success) { return $false }
    for ($i = 1; $i -le 3; $i++) {
        $x = [decimal]$left.Groups[$i].Value; $y = [decimal]$right.Groups[$i].Value
        if ($x -ne $y) { return ($x -lt $y) }
    }
    $leftPre = $left.Groups[4].Value; $rightPre = $right.Groups[4].Value
    if ($leftPre -ceq $rightPre -or -not $leftPre) { return $false }
    if (-not $rightPre) { return $true }
    $xs = $leftPre.Split('.'); $ys = $rightPre.Split('.')
    for ($i = 0; $i -lt $xs.Count -and $i -lt $ys.Count; $i++) {
        $xNumeric = $xs[$i] -match '^[0-9]+$'; $yNumeric = $ys[$i] -match '^[0-9]+$'
        if ($xNumeric -and $yNumeric) {
            if ([decimal]$xs[$i] -ne [decimal]$ys[$i]) { return ([decimal]$xs[$i] -lt [decimal]$ys[$i]) }
        } elseif ($xNumeric -ne $yNumeric) {
            return $xNumeric
        } elseif ($xs[$i] -cne $ys[$i]) {
            return ([string]::CompareOrdinal($xs[$i],$ys[$i]) -lt 0)
        }
    }
    return ($xs.Count -lt $ys.Count)
}
# The release that last used an installation's data, from its install.json;
# empty when the record does not name one.
function Get-RecordedVersion($Record) {
    if ($Record -and $Record.PSObject.Properties['version']) { return [string]$Record.version }
    return ''
}
function Normalize-ReleaseUrl([string]$Value) {
    $url = $Value.TrimEnd('/')
    $legacy = 'https://moonwx.s3.cn-north-1.jdcloud-oss.com/osstransfer'
    if ($url -ceq $legacy -or $url.StartsWith($legacy + '/', [StringComparison]::Ordinal)) {
        return 'https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer' + $url.Substring($legacy.Length)
    }
    return $url
}
function Test-MasterPackageUrl([string]$Value,[string]$Origin) {
    $uri = $null; $master = $null
    if (-not [Uri]::TryCreate($Value,[UriKind]::Absolute,[ref]$uri) -or -not [Uri]::TryCreate($Origin,[UriKind]::Absolute,[ref]$master)) { return $false }
    return $uri.Scheme -in @('http','https') -and -not $uri.UserInfo -and -not $uri.Query -and -not $uri.Fragment -and
        $uri.GetLeftPart([UriPartial]::Authority) -ceq $master.GetLeftPart([UriPartial]::Authority) -and
        -not $master.UserInfo -and -not $master.Query -and -not $master.Fragment -and $master.AbsolutePath -eq '/' -and
        $uri.AbsolutePath -cmatch '^/api/agents/bootstrap/[A-Za-z0-9_-]+/files$'
}
function Test-ReleaseDownloadUrl([string]$Value,[string]$Origin,[string]$AgentMaster) {
    $uri = $null
    if (-not [Uri]::TryCreate($Value,[UriKind]::Absolute,[ref]$uri) -or $uri.UserInfo -or $uri.Query -or $uri.Fragment) { return $false }
    if (Test-MasterPackageUrl $Origin $AgentMaster) {
        # A join link may use a private HTTP address; its downloads must stay
        # under that exact invitation rather than redirecting credentials.
        $base = [Uri]($Origin.TrimEnd('/')+'/')
        return $uri.GetLeftPart([UriPartial]::Authority) -ceq $base.GetLeftPart([UriPartial]::Authority) -and
            $uri.AbsolutePath.StartsWith($base.AbsolutePath,[StringComparison]::Ordinal) -and
            $uri.AbsolutePath.Substring($base.AbsolutePath.Length) -cmatch '^[A-Za-z0-9._-]+$'
    }
    return $uri.Scheme -eq 'https' -or ($uri.Scheme -eq 'http' -and $uri.IsLoopback)
}
function Invoke-SourceRequest([string]$Url,[int]$Timeout = 20,[string]$Target) {
    $arguments = @{Uri=$Url; UseBasicParsing=$true; TimeoutSec=$Timeout; Headers=@{'User-Agent'='oss-transfer-installer'; Accept='application/vnd.github+json'}}
    if ($Target) { $arguments.OutFile=$Target; $arguments.PassThru=$true }
    try { $response = Invoke-WebRequest @arguments }
    catch { throw [Net.WebException]::new('Could not download release metadata or archive.', $_.Exception) }
    if ($response.BaseResponse.PSObject.Properties['ResponseUri']) { $finalUri = $response.BaseResponse.ResponseUri } else { $finalUri = $response.BaseResponse.RequestMessage.RequestUri }
    if ($finalUri.Scheme -cne 'https') { throw 'Download redirected to an insecure URL.' }
    if (-not $Target) { return [string]$response.Content }
}
function Get-PublicIPCountry {
    try {
        $trace = Invoke-SourceRequest 'https://www.cloudflare.com/cdn-cgi/trace' 3
        $locations = @($trace -split "\r?\n" | Where-Object { $_ -cmatch '^loc=[A-Z]{2}$' })
        if ($locations.Count -eq 1 -and $locations[0] -cne 'loc=XX') { return $locations[0].Substring(4) }
    } catch { }
    try {
        $country = (Invoke-SourceRequest 'https://ipinfo.io/country' 3).Trim()
        if ($country -cmatch '^[A-Z]{2}$' -and $country -cne 'XX') { return $country }
    } catch { }
    return ''
}
function Get-SourceMetadata([string]$Selected,[string]$RequestedVersion,[string]$Architecture) {
    if ($Selected -in @('jdoss','jdoss-internal')) {
        # jdoss-internal is the same bucket through JD Cloud's internal endpoint.
        $base = if ($Selected -eq 'jdoss-internal') { 'https://moonwx.s3-internal.cn-north-1.jdcloud-oss.com/oss-transfer' } else { 'https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer' }
        $url = "$base/$RequestedVersion"
        $manifest = Invoke-SourceRequest "$url/manifest.tsv"
        if ([Text.Encoding]::UTF8.GetByteCount($manifest) -ge 65536) { throw 'Manifest too large.' }
        $rows = @($manifest -split "\r?\n")
        if (@($rows | Where-Object { $_ -ceq "format`toss-transfer-go-v1" }).Count -ne 1) { throw 'Unknown release format.' }
        $versions = @($rows | Where-Object { $_.StartsWith("version`t") })
        $commits = @($rows | Where-Object { $_.StartsWith("commit`t") })
        if ($versions.Count -ne 1 -or $versions[0] -cnotmatch '^version\t([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)$') { throw 'Invalid release version.' }
        $tag = 'v' + $Matches[1]
        if ($commits.Count -ne 1 -or $commits[0] -cnotmatch '^commit\t[a-f0-9]{40}$') { throw 'Invalid release commit.' }
        if ($RequestedVersion -ne 'latest' -and $tag -cne $RequestedVersion) { throw 'Requested and published release versions differ.' }
        if ($RequestedVersion -eq 'latest') {
            $url = "$base/$tag"
            # Once metadata identifies a version, a partial publication is fatal.
            try { $pinned = Invoke-SourceRequest "$url/manifest.tsv" }
            catch { throw 'Could not verify the versioned release manifest.' }
            if ($manifest -cne $pinned) { throw 'Latest and versioned release manifests differ; retry after publication finishes.' }
        }
        return @{Source=$Selected; Version=$tag; ReleaseUrl=$url}
    }
    $endpoint = if ($RequestedVersion -eq 'latest') { 'latest' } else { 'tags/' + $RequestedVersion }
    $body = Invoke-SourceRequest "https://api.github.com/repos/MoonWX/oss-transfer/releases/$endpoint"
    if ([Text.Encoding]::UTF8.GetByteCount($body) -gt 1048576) { throw 'Release metadata too large.' }
    $release = $body | ConvertFrom-Json
    if ($release.tag_name -isnot [string] -or $release.tag_name -cnotmatch '^v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?\z' -or $release.draft -isnot [bool] -or $release.draft -ne $false -or $release.assets -isnot [Array]) { throw 'Invalid GitHub release identity.' }
    if ($RequestedVersion -ne 'latest' -and $release.tag_name -cne $RequestedVersion) { throw 'Requested and published release versions differ.' }
    $name = "oss-transfer-windows-$Architecture.zip"
    $assets = @($release.assets | Where-Object { $_.name -ceq $name })
    if ($assets.Count -ne 1) { throw 'Missing or duplicate GitHub platform archive.' }
    $asset = $assets[0]
    $expectedURL = "https://github.com/MoonWX/oss-transfer/releases/download/$($release.tag_name)/$name"
    if ($asset.browser_download_url -cne $expectedURL -or $asset.digest -cnotmatch '^sha256:[a-f0-9]{64}$' -or [string]$asset.size -cnotmatch '^[1-9][0-9]{0,9}$' -or [long]$asset.size -gt 2147483647) { throw 'Invalid GitHub archive URL, checksum or size.' }
    return @{Source='github'; Version=[string]$release.tag_name; Name=$name; Url=$expectedURL; Hash=$asset.digest.Substring(7); Size=[long]$asset.size; Architecture=$Architecture}
}
function Resolve-DownloadSource([string]$Preference,[string]$RequestedVersion,[string]$Architecture) {
    $selected = $Preference
    if ($selected -eq 'auto') {
        # A host that reaches JD Cloud's internal endpoint downloads through it:
        # no public bandwidth is used and no location lookup is needed. The
        # endpoint answers at once where it is routed and not at all elsewhere.
        try {
            Invoke-SourceRequest "https://moonwx.s3-internal.cn-north-1.jdcloud-oss.com/oss-transfer/$RequestedVersion/manifest.tsv" 2 | Out-Null
            $selected = 'jdoss-internal'
        } catch {
            $selected = if ((Get-PublicIPCountry) -ceq 'CN') { 'jdoss' } else { 'github' }
        }
    }
    try { return Get-SourceMetadata $selected $RequestedVersion $Architecture }
    catch [Net.WebException] {
        if ($Preference -ne 'auto') { throw }
        # The internal endpoint and the public mirror serve the same bucket.
        $alternate = if ($selected -eq 'jdoss') { 'github' } else { 'jdoss' }
        Write-Warning ((Get-InstallText 'Could not reach {0}; trying {1}.' '无法连接 {0}，正在尝试 {1}。') -f $selected,$alternate)
        return Get-SourceMetadata $alternate $RequestedVersion $Architecture
    }
}
function Get-RegularZipEntry($Archive,[string]$Name,[long]$MaximumSize) {
    $entries = @($Archive.Entries | Where-Object { $_.FullName -ceq $Name })
    if ($entries.Count -ne 1) { throw "Archive member must occur once: $Name" }
    $entry = $entries[0]
    $kind = ($entry.ExternalAttributes -shr 16) -band 0xF000
    if ($kind -notin @(0,0x8000) -or ($entry.ExternalAttributes -band 0x10) -ne 0 -or $entry.Length -le 0 -or $entry.Length -gt $MaximumSize) { throw "Invalid regular archive member: $Name" }
    return $entry
}
function Read-ZipEntryText($Entry) {
    $stream = $Entry.Open()
    try {
        $reader = [IO.StreamReader]::new($stream,[Text.UTF8Encoding]::new($false,$true))
        try { return $reader.ReadToEnd() } finally { $reader.Dispose() }
    } finally { $stream.Dispose() }
}
function Get-ZipEntryHash($Entry) {
    $stream = $Entry.Open()
    $sha = [Security.Cryptography.SHA256]::Create()
    try { return ([BitConverter]::ToString($sha.ComputeHash($stream))).Replace('-','').ToLowerInvariant() }
    finally { $sha.Dispose(); $stream.Dispose() }
}
# Verify a Windows platform archive through its internal SHA256SUMS and VERSION
# and return its manifest rows. An empty expected version accepts the version
# recorded in a locally copied archive, which has no external metadata.
function New-ArchiveManifest([string]$ArchivePath,[string]$Name,[string]$Architecture,[string]$Hash,[long]$Size,[string]$ExpectedVersion) {
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [IO.Compression.ZipFile]::OpenRead($ArchivePath)
    try {
        $root = "oss-transfer-windows-$Architecture/"
        $versionEntry = Get-RegularZipEntry $zip ($root+'VERSION') 65535
        $sumEntry = Get-RegularZipEntry $zip ($root+'SHA256SUMS') 65535
        $checksums = @{}
        foreach ($line in ((Read-ZipEntryText $sumEntry) -split "\r?\n")) {
            if (-not $line) { continue }
            if ($line -cnotmatch '^([a-f0-9]{64}) [ *](VERSION|oss-transfer-(?:master|agent|cli)\.exe)$') { throw 'Invalid package checksum entry.' }
            if ($checksums.ContainsKey($Matches[2])) { throw 'Duplicate package checksum entry.' }
            $checksums[$Matches[2]] = $Matches[1]
        }
        if ($checksums.Count -ne 4 -or (Get-ZipEntryHash $versionEntry) -cne $checksums['VERSION']) { throw 'Package VERSION checksum mismatch.' }
        $fields = @{}
        foreach ($line in ((Read-ZipEntryText $versionEntry) -split "\r?\n")) {
            if (-not $line) { continue }
            if ($line -cnotmatch '^([A-Za-z]+): (.+)$' -or $fields.ContainsKey($Matches[1])) { throw 'Invalid package VERSION entry.' }
            $fields[$Matches[1]] = $Matches[2]
        }
        if (($ExpectedVersion -and $fields['Version'] -cne $ExpectedVersion) -or $fields['Version'] -cnotmatch '^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?\z' -or $fields['Platform'] -cne "windows/$Architecture" -or $fields['FullCommit'] -cnotmatch '^[a-f0-9]{40}$' -or $fields['Commit'] -cnotmatch '^[a-f0-9]{7,40}$' -or -not $fields['FullCommit'].StartsWith($fields['Commit'],[StringComparison]::Ordinal)) { throw 'Package version, commit or platform differs from the release.' }
        $manifest = [Collections.Generic.List[string]]::new()
        $manifest.Add("format`toss-transfer-go-v1")
        $manifest.Add("version`t$($fields['Version'])")
        $manifest.Add("commit`t$($fields['FullCommit'])")
        foreach ($program in @('master','agent','cli')) {
            $member = "oss-transfer-$program.exe"
            $entry = Get-RegularZipEntry $zip ($root+$member) 2147483647
            if (-not $checksums.ContainsKey($member) -or (Get-ZipEntryHash $entry) -cne $checksums[$member]) { throw 'Package binary checksum mismatch.' }
            $manifest.Add("file`twindows`t$Architecture`t$program`toss-transfer-$program-windows-$Architecture.exe`t$($checksums[$member])`t$($entry.Length)")
        }
        $manifest.Add("archive`twindows`t$Architecture`t$Name`t$Hash`t$Size")
        return @{Rows=$manifest; Commit=$fields['FullCommit']}
    } finally { $zip.Dispose() }
}
function Add-InstallerAsset($Manifest,[string]$Path,[string]$Name) {
    $assetSize = (Get-Item -LiteralPath $Path).Length
    if ($assetSize -lt 1 -or $assetSize -gt 1048576) { throw 'Installer has an invalid size.' }
    $assetHash = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
    $Manifest.Add("asset`t$Name`t$assetHash`t$assetSize")
}
function New-GitHubPackage($Release,[string]$Directory) {
    [IO.Directory]::CreateDirectory($Directory) | Out-Null
    $archivePath = Join-Path $Directory $Release.Name
    Invoke-SourceRequest $Release.Url 600 $archivePath
    if ((Get-Item -LiteralPath $archivePath).Length -ne $Release.Size -or (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant() -cne $Release.Hash) { throw 'Archive checksum mismatch.' }
    $archive = New-ArchiveManifest $archivePath $Release.Name $Release.Architecture $Release.Hash $Release.Size $Release.Version.Substring(1)
    $manifest = $archive.Rows
    foreach ($assetName in @('install.sh','native-install.sh','Install.ps1')) {
        $paths = switch ($assetName) {
            'native-install.sh' { @('deploy/native/install.sh','deploy/go/install.sh') }
            'Install.ps1' { @('deploy/native/Install.ps1','deploy/go/Install.ps1') }
            default { @('install.sh') }
        }
        $assetPath = Join-Path $Directory $assetName
        $downloaded = $false
        foreach ($path in $paths) {
            try {
                Invoke-SourceRequest "https://raw.githubusercontent.com/MoonWX/oss-transfer/$($archive.Commit)/$path" 60 $assetPath
                $downloaded = $true
                break
            } catch [Net.WebException] { }
        }
        if (-not $downloaded) { throw "Could not download the pinned installer: $assetName" }
        Add-InstallerAsset $manifest $assetPath $assetName
    }
    [IO.File]::WriteAllText((Join-Path $Directory 'manifest.tsv'),(($manifest -join "`n")+"`n"),[Text.UTF8Encoding]::new($false))
}
function Test-LocalReleaseFile([string]$Path) {
    return (Test-Path -LiteralPath $Path -PathType Leaf) -and -not ((Get-Item -LiteralPath $Path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)
}
# Offline bundles: release files beside this script, then in the current
# directory. A script piped into PowerShell has no directory and keeps downloading.
function Find-LocalPackageDirectory([string]$ScriptRoot,[string]$Architecture) {
    if (-not $ScriptRoot) { return '' }
    foreach ($directory in @($ScriptRoot,(Get-Location).ProviderPath)) {
        foreach ($name in @('manifest.tsv',"oss-transfer-windows-$Architecture.zip")) {
            if (Test-LocalReleaseFile (Join-Path $directory $name)) { return $directory }
        }
    }
    return ''
}
# Build manifest.tsv for an archive copied from a GitHub Release without any
# network access; the archive's internal checksums are still verified.
function New-LocalPackage([string]$Source,[string]$Architecture,[string]$Directory,[string]$Installer) {
    $name = "oss-transfer-windows-$Architecture.zip"
    $sourceArchive = Join-Path $Source $name
    if (-not (Test-LocalReleaseFile $sourceArchive)) {
        throw ((Get-InstallText '{0} has neither manifest.tsv nor {1}. Copy the complete release (manifest.tsv, {1}, Install.ps1) from the GitHub Release or https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/ into one directory.' '{0} 中既没有 manifest.tsv，也没有本机所需的 {1}。请从 GitHub Release 或 https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/ 下载完整发布文件（manifest.tsv、{1}、Install.ps1）放入同一目录。') -f $Source,$name)
    }
    [IO.Directory]::CreateDirectory($Directory) | Out-Null
    $archivePath = Join-Path $Directory $name
    Copy-Item -LiteralPath $sourceArchive -Destination $archivePath
    $hash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    $archive = New-ArchiveManifest $archivePath $name $Architecture $hash (Get-Item -LiteralPath $archivePath).Length ''
    $manifest = $archive.Rows
    foreach ($assetName in @('install.sh','native-install.sh','Install.ps1')) {
        $candidate = Join-Path $Source $assetName
        if (-not (Test-LocalReleaseFile $candidate)) {
            if ($assetName -ne 'Install.ps1' -or -not $Installer -or -not (Test-LocalReleaseFile $Installer)) { continue }
            $candidate = $Installer
        }
        $assetPath = Join-Path $Directory $assetName
        Copy-Item -LiteralPath $candidate -Destination $assetPath
        Add-InstallerAsset $manifest $assetPath $assetName
    }
    [IO.File]::WriteAllText((Join-Path $Directory 'manifest.tsv'),(($manifest -join "`n")+"`n"),[Text.UTF8Encoding]::new($false))
}

function Assert-DirectoryPath([string]$Path) {
    if (-not [IO.Path]::IsPathRooted($Path) -or $Path.StartsWith('\\') -or $Path -match '[\x00-\x1f"%]' -or [IO.Path]::GetFullPath($Path).TrimEnd('\') -cne $Path -or $Path -match '^[A-Za-z]:$') { throw "Use a clean local absolute path: $Path" }
    $ancestor = $Path
    while ($ancestor) {
        if (Test-Path -LiteralPath $ancestor) {
            $item = Get-Item -LiteralPath $ancestor -Force
            if (-not $item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Directory is a link or non-directory: $ancestor" }
        }
        $ancestor = Split-Path $ancestor -Parent
    }
}
function Assert-RegularFile([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf) -or ((Get-Item -LiteralPath $Path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Expected a regular file: $Path" }
}
function Read-InstallationRoot($Record,[string]$Directory) {
    if (-not $Record.PSObject.Properties['rootDir'] -or -not $Record.rootDir) { return '' }
    $savedRoot = [string]$Record.rootDir
    $roleBase = Join-Path $savedRoot $Record.role
    if (-not $Directory.Equals((Join-Path $roleBase 'bin'),[StringComparison]::OrdinalIgnoreCase) -or
        -not ([string]$Record.config).Equals((Join-Path (Join-Path $roleBase 'config') 'service.json'),[StringComparison]::OrdinalIgnoreCase) -or
        -not $Record.PSObject.Properties['dataDir'] -or
        -not ([string]$Record.dataDir).Equals((Join-Path $roleBase 'data'),[StringComparison]::OrdinalIgnoreCase)) {
        throw 'Recorded installation root does not match its configuration and data directories.'
    }
    return $savedRoot
}
function Write-UTF8([string]$Path,[string]$Text) { [IO.File]::WriteAllText($Path,$Text,(New-Object Text.UTF8Encoding($false))) }

# Uninstall is resolved entirely from local installation records. Inspect
# every target and any shared CLI before stopping the first service.
function Get-UninstallTargets {
    $locations = @{}
    $defaultRoot = Join-Path $env:ProgramData 'OSS Transfer'
    foreach ($kind in @('master','agent')) {
        foreach ($baseDir in @($RootDir,$defaultRoot)) { $locations[(Join-Path $baseDir "$kind\bin")] = $true }
        $locations[(Join-Path $env:ProgramFiles "OSS Transfer\$kind")] = $true
    }
    if ($InstallDir) { $locations[$InstallDir] = $true }
    $services = @{}
    foreach ($svc in @(Get-CimInstance Win32_Service -ErrorAction Stop)) {
        $services[$svc.Name] = $svc
        if ($svc.PathName -match '^"([^"]+\\oss-transfer-(?:master|agent)\.exe)"(?:\s|$)') {
            $locations[(Split-Path $Matches[1] -Parent)] = $true
        }
    }
    foreach ($directory in @($locations.Keys | Sort-Object)) {
        $recordPath = Join-Path $directory 'install.json'
        if (-not (Test-Path -LiteralPath $recordPath)) { continue }
        Assert-DirectoryPath $directory
        Assert-RegularFile $recordPath
        $record = Get-Content -LiteralPath $recordPath -Raw -Encoding UTF8 | ConvertFrom-Json
        $kind = [string]$record.role
        $name = [string]$record.serviceName
        if ($kind -notin @('master','agent') -or $name -notmatch '^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$') { throw "Invalid installation record: $recordPath" }
        $selected = ((-not $InstallDir -or $directory -eq $InstallDir) -and
            (-not $rootExplicit -or $directory.StartsWith($RootDir+[IO.Path]::DirectorySeparatorChar,[StringComparison]::OrdinalIgnoreCase)) -and
            (-not $Role -or $Role -eq $kind) -and (-not $ServiceName -or $ServiceName -eq $name))
        if (-not $selected -and $directory -eq $InstallDir) { throw "Uninstall target does not match $recordPath" }
        $cli = if ($record.PSObject.Properties['cliPath']) { [string]$record.cliPath } else { '' }
        $data = if ($record.PSObject.Properties['dataDir']) { [string]$record.dataDir } else { '' }
        $backups = if ($record.PSObject.Properties['backupDir']) { [string]$record.backupDir } else { '' }
        $settings = [string]$record.config
        $exe = Join-Path $directory "oss-transfer-$kind.exe"
        $svc = $services[$name]
        $savedRoot = ''
        if ($selected) {
            $savedRoot = Read-InstallationRoot $record $directory
            if ([IO.Path]::GetFileName($settings) -ine 'service.json') { throw "Unexpected service configuration: $settings" }
            Assert-DirectoryPath (Split-Path $settings -Parent)
            if (Test-Path -LiteralPath $settings) {
                Assert-RegularFile $settings
                $configRecord = Get-Content -LiteralPath $settings -Raw -Encoding UTF8 | ConvertFrom-Json
                if ($configRecord.serviceName -ne $name -or ($data -and $data -ne $configRecord.dataDirectory)) { throw "Configuration does not match $recordPath" }
                $data = [string]$configRecord.dataDirectory
            }
            if ($svc -and ($svc.PathName -ine ('"'+$exe+'" --config "'+$settings+'"') -or $svc.StartName -ne 'LocalSystem')) {
                throw "Service $name does not belong to $recordPath"
            }
            if ($cli) {
                if ([IO.Path]::GetFileName($cli) -ine 'oss-transfer-cli.exe') { throw "Invalid CLI location in $recordPath" }
                Assert-DirectoryPath (Split-Path $cli -Parent)
            }
            foreach ($where in @($data,$backups)) {
                if (-not $where) { continue }
                Assert-DirectoryPath $where
                if ($where -in @($env:USERPROFILE,$env:ProgramData,$env:SystemRoot,$env:ProgramFiles,$env:APPDATA,$RootDir)) { throw "Protected directory: $where" }
            }
            if ($data -and -not $KeepData) {
                $other = if ($kind -eq 'master') { 'agent' } else { 'master' }
                if (Test-Path -LiteralPath (Join-Path $data "$other.db")) { throw "Shared state directory: $data" }
                foreach ($suffix in @('.db','.db.key')) {
                    $file = Join-Path $data ($kind+$suffix)
                    if (Test-Path -LiteralPath $file) { Assert-RegularFile $file }
                }
            }
            if (Test-Path -LiteralPath $exe) { Assert-RegularFile $exe }
        }
        [PSCustomObject]@{Selected=$selected; Name=$name; Role=$kind; Record=$recordPath; Config=$settings; Data=$data;
            CLI=$cli; Binary=$exe; Backups=$backups; Root=$savedRoot; Service=$svc; Version=(Get-RecordedVersion $record)}
    }
}

function Remove-InstalledFile([string]$Path) {
    if (Test-Path -LiteralPath $Path) {
        Assert-DirectoryPath (Split-Path $Path -Parent)
        Assert-RegularFile $Path
        [IO.File]::Delete($Path)
    }
}
function Remove-EmptyInstallationDirectory([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return }
    Assert-DirectoryPath $Path
    if (@(Get-ChildItem -LiteralPath $Path -Force).Count -eq 0) {
        [IO.Directory]::Delete($Path,$false)
    } else {
        Write-Host ((Get-InstallText 'Kept other files in {0}' '已保留 {0} 中的其他文件') -f $Path)
    }
}
function Remove-InstallationData([string]$Path,[string]$Kind,[string]$Relative = '') {
    if (-not (Test-Path -LiteralPath $Path)) { return }
    Assert-DirectoryPath $Path
    foreach ($item in @(Get-ChildItem -LiteralPath $Path -Force)) {
        if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { continue }
        $key = $Relative+$item.Name
        if ($item.PSIsContainer) {
            if ($key -match '^(logs|runtime|runtime/updates|packages|spool|comparisons|(comparisons|runtime/updates)/[a-f0-9]{32})$') {
                Remove-InstallationData $item.FullName $Kind ($key+'/')
            }
        } elseif ($key -in @("$Kind.db","$Kind.db.key",'cli-cluster.json','cli-local-auth.json','runtime/ready','runtime/ready.request','runtime/ready.committed','runtime/updates/status.json') -or
            $key -match '^logs/service\.log(\.[0-9]+(\.gz)?)?$' -or
            $key -match '^runtime/updates/[a-f0-9]{32}/(installer\.log|helper\.log|request\.json|update-helper\.exe)$' -or
            $key -match '^spool/(\.oss-transfer-[0-9a-f]{32}-[0-9a-f]{16}\.tmp|oss-transfer-part-[0-9]+)$' -or
            $key -match '^comparisons/[a-f0-9]{32}/rows\.jsonl$' -or
            $key -match '^packages/(manifest\.tsv|install\.sh|native-install\.sh|Install\.ps1|oss-transfer-run\.sh|SHA256SUMS|oss-transfer-((master|agent|cli)-)?(linux|windows|darwin|freebsd)-(amd64|arm64|armv7|riscv64|loong64)(\.zip|\.exe|\.tar\.gz)?)$') {
            Remove-InstalledFile $item.FullName
        }
    }
    Remove-EmptyInstallationDirectory $Path
}
function Remove-InstallationBackups([string]$Path,[string]$Name) {
    if (-not $Path -or -not (Test-Path -LiteralPath $Path)) { return }
    Assert-DirectoryPath $Path
    $pattern = '^'+[Regex]::Escape($Name)+'-[0-9]{8}T[0-9]{6}Z-[a-f0-9]{32}$'
    foreach ($backup in @(Get-ChildItem -LiteralPath $Path -Directory -Force)) {
        if ($backup.Name -notmatch $pattern -or ($backup.Attributes -band [IO.FileAttributes]::ReparsePoint)) { continue }
        foreach ($file in @(Get-ChildItem -LiteralPath $backup.FullName -File -Force)) {
            if ($file.Name -in @('database','database.key','service.json','install.json','service-record.json','binary.exe','cli.exe','cli.cluster.json','cli.local-auth.json','data-cli.cluster.json','data-cli.local-auth.json','backup.json') -and -not ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                Remove-InstalledFile $file.FullName
            }
        }
        Remove-EmptyInstallationDirectory $backup.FullName
    }
    $left = @(Get-ChildItem -LiteralPath $Path -Force)
    if ($left.Count -eq 1 -and $left[0].Name -eq '.retention.lock') { Remove-InstalledFile $left[0].FullName }
    Remove-EmptyInstallationDirectory $Path
}
function Invoke-Uninstall {
    Assert-DirectoryPath $RootDir
    if ($InstallDir) { Assert-DirectoryPath $InstallDir }
    $all = @(Get-UninstallTargets)
    $targets = @($all | Where-Object { $_.Selected })
    $remaining = @($all | Where-Object { -not $_.Selected })
    if (-not $targets.Count) {
        Write-Host (Get-InstallText 'No matching installation found.' '未找到匹配的安装。')
        return
    }
    $files = @{}
    foreach ($target in $targets) {
        Write-Host ((Get-InstallText 'Uninstall {0} ({1})' '卸载 {0}（{1}）') -f $target.Name,$target.Role)
        Write-Host "  $($target.Binary)"
        if ($target.CLI -and $target.CLI -notin @($remaining | ForEach-Object { $_.CLI })) {
            foreach ($suffix in @('','.cluster.json','.local-auth.json','.update.lock')) {
                $file = $target.CLI+$suffix
                if (Test-Path -LiteralPath $file) {
                    Assert-RegularFile $file
                    $files[$file] = $true
                    Write-Host "  $file"
                }
            }
        }
        if (-not $KeepData) {
            foreach ($other in $all) {
                if ($other.Record -eq $target.Record) { continue }
                if ($target.Config -eq $other.Config -or ($target.Data -and $target.Data -eq $other.Data)) { throw 'Configuration or data is shared by another installation.' }
            }
        }
        $action = if ($KeepData) { Get-InstallText 'Keep' '保留' } else { Get-InstallText 'Remove service files from' '清理服务文件' }
        foreach ($where in @($target.Config,$target.Data,$target.Backups)) { if ($where) { Write-Host "  $action  $where" } }
    }
    $sessions = ''
    if (-not $KeepData -and -not $remaining.Count -and $env:APPDATA) {
        $sessions = Join-Path $env:APPDATA 'oss-transfer-cli'
        if (Test-Path -LiteralPath $sessions) {
            Assert-DirectoryPath $sessions
            Write-Host ((Get-InstallText 'Remove CLI sessions and preferences in {0}' '删除 {0} 中的 CLI 会话和偏好设置') -f $sessions)
        }
    }
    if (-not $KeepData) { Write-Warning (Get-InstallText 'This deletes local databases and keys. Back them up first or use -KeepData.' '将删除本机数据库和密钥。请先备份，或使用 -KeepData 保留。') }
    if ($DryRun) { Write-Host (Get-InstallText 'Dry run. Nothing changed.' '仅预览，未做更改。'); return }
    if (-not $Yes -and (Read-Host (Get-InstallText 'Uninstall? [y/N]' '确认卸载？[y/N]')) -notmatch '^[yY]$') { return }
    foreach ($target in $targets) {
        if (-not $target.Service) { continue }
        $service = Get-Service -Name $target.Name -ErrorAction Stop
        try {
            if ($service.Status -ne 'Stopped') { Stop-Service -InputObject $service -ErrorAction Stop }
            $service.WaitForStatus('Stopped',[TimeSpan]::FromSeconds(60))
        } finally { $service.Dispose() }
    }
    foreach ($target in $targets) {
        if ($target.Service) {
            & sc.exe delete $target.Name | Out-Null
            if ($LASTEXITCODE -ne 0) { throw "Cannot remove service $($target.Name)" }
        }
    }
    foreach ($file in $files.Keys) { Remove-InstalledFile $file }
    if ($sessions -and (Test-Path -LiteralPath $sessions)) {
        foreach ($file in @(Get-ChildItem -LiteralPath $sessions -File -Force)) {
            if ($file.Name -match '^(config|[0-9a-f]{64})\.json$') { Remove-InstalledFile $file.FullName }
        }
        Remove-EmptyInstallationDirectory $sessions
    }
    foreach ($target in $targets) {
        $configDir = Split-Path $target.Config -Parent
        $marker = Join-Path $configDir 'installed-version'
        if ($KeepData) {
            if ((Test-Path -LiteralPath $target.Config) -and $target.Version -match '^[0-9]+\.[0-9]+\.[0-9]+(-[a-z0-9.-]+)?$') {
                if (Test-Path -LiteralPath $marker) { Assert-RegularFile $marker }
                Write-UTF8 $marker $target.Version
            }
        } else {
            if ($target.Data) { Remove-InstallationData $target.Data $target.Role }
            Remove-InstallationBackups $target.Backups $target.Name
            Remove-InstalledFile $target.Config
            Remove-InstalledFile $marker
            Remove-EmptyInstallationDirectory $configDir
        }
        Remove-InstalledFile $target.Binary
        Remove-InstalledFile $target.Record
        Remove-EmptyInstallationDirectory (Split-Path $target.Record -Parent)
        if ($target.Root) {
            Remove-EmptyInstallationDirectory (Join-Path $target.Root $target.Role)
        }
    }
    foreach ($baseDir in @($targets | ForEach-Object { $_.Root } | Sort-Object -Unique)) {
        if ($baseDir) { Remove-EmptyInstallationDirectory $baseDir }
    }
    Write-Host (Get-InstallText 'Uninstalled.' '卸载完成。')
}

$Version = Normalize-ReleaseVersion $Version
# PowerShell names are case-insensitive: $version later holds the manifest version.
$requestedVersion = $Version
$sourceWork = $null
try {
if ($env:OS -ne 'Windows_NT') { throw 'This installer requires Windows.' }
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
if (-not ([Security.Principal.WindowsPrincipal]$identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Run PowerShell as Administrator.' }
if ($ReleaseUrl -and $PackageDir) { throw 'Choose -ReleaseUrl or -PackageDir.' }
if ($ReleaseUrl) { $ReleaseUrl = Normalize-ReleaseUrl $ReleaseUrl }
if ($AdoptConfig -and $Upgrade) { throw 'Choose -AdoptConfig or -Upgrade.' }
if ($WithAgent -and $WithoutAgent) { throw 'Choose -WithAgent or -WithoutAgent.' }
if (($WithAgent -or $WithoutAgent) -and $Role -and $Role -ne 'master') { throw 'The local Agent option belongs to a Master installation.' }
$rootExplicit = $PSBoundParameters.ContainsKey('RootDir')
if (-not $RootDir) { $RootDir = Join-Path $env:ProgramData 'OSS Transfer' }
if (($KeepData -or $DryRun) -and -not $Uninstall) { throw '-KeepData and -DryRun require -Uninstall.' }
if (-not $Yes -and -not $Uninstall -and -not $Upgrade -and -not $Role -and
    @($PSBoundParameters.Keys | Where-Object { $_ -notin @('Lang','RootDir') }).Count -eq 0) {
    $choice = Read-Host (Get-InstallText '1 Install or repair / 2 Uninstall / 3 Join or switch Master [1]' '1 安装或修复 / 2 卸载 / 3 加入或切换集群 [1]')
    if ($choice -eq '2') {
        $choice = Read-Host (Get-InstallText '1 Master / 2 Agent / 3 Both' '1 主节点 / 2 执行节点 / 3 两者')
        switch ($choice) { '1' { $Role='master' } '2' { $Role='agent' } '3' { $Role='' } default { throw 'Choose 1, 2 or 3.' } }
        $choice = Read-Host (Get-InstallText '1 Keep data and keys / 2 Delete local state and keys [1]' '1 保留数据和密钥 / 2 清除本机数据和密钥 [1]')
        if ($choice -notin @('','1','2')) { throw 'Choose 1 or 2.' }
        $KeepData = $choice -ne '2'
        $Uninstall = $true
    } elseif ($choice -eq '3') {
        $secret = Read-Host (Get-InstallText 'Paste the Agent invitation link' '粘贴 Agent 邀请链接') -AsSecureString
        $JoinUrl = [Net.NetworkCredential]::new('', $secret).Password
        if (-not $JoinUrl) { throw (Get-InstallText 'No invitation entered.' '未输入邀请链接。') }
    } elseif ($choice -notin @('','1')) { throw 'Choose 1, 2 or 3.' }
}
if ($JoinUrl) {
    if ($MasterUrl -or $env:TRANSFER_JOIN_TOKEN -or ($Role -and $Role -ne 'agent') -or $Upgrade -or $Uninstall -or
        $WithAgent -or $WithoutAgent -or $JoinUrl -cnotmatch '^(https?://[^/?#@\s\\]+)/api/agents/bootstrap/([A-Za-z0-9_-]+)(?:\?(?:lang|platform|method|source)=[\w-]+(?:&(?:lang|platform|method|source)=[\w-]+)*)?$') {
        throw (Get-InstallText 'Use only the Agent invitation link from Nodes > Add node.' '请使用“执行节点 → 添加节点”中的邀请链接。')
    }
    $Role = 'agent'
    $MasterUrl = $Matches[1]
    $env:TRANSFER_JOIN_TOKEN = $Matches[2]
}
if ($SwitchMaster -and ($Role -ne 'agent' -or -not $MasterUrl -or -not $env:TRANSFER_JOIN_TOKEN -or $Upgrade -or $Force -or $Uninstall)) {
    throw (Get-InstallText 'Use -SwitchMaster with a new Agent invitation, without -Upgrade or -Force.' '请使用新 Agent 邀请切换集群，去掉 -Upgrade 和 -Force。')
}
if ($Uninstall) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Uninstall','KeepData','DryRun','Role','ServiceName','RootDir','InstallDir','Yes','Lang','Verbose','Debug','ErrorAction','WarningAction')) { throw "Cannot combine -Uninstall and -$key." }
    }
    Invoke-Uninstall
    return
}
# A repeated install repairs the original installation instead of creating a
# second database under the new layout. Explicit paths still take precedence.
if (-not $Upgrade -and -not $AdoptConfig) {
    $selectedRole = if ($Role) { $Role } else { 'master' }
    $locations = if ($InstallDir) { @($InstallDir) } else {
        @((Join-Path $RootDir "$selectedRole\bin")) + $(if (-not $rootExplicit) { @((Join-Path $env:ProgramFiles "OSS Transfer\$selectedRole")) } else { @() })
    }
    foreach ($directory in $locations) {
        $recordPath = Join-Path $directory 'install.json'
        if (Test-Path -LiteralPath $recordPath -PathType Leaf) {
            if ((Get-Item -LiteralPath $recordPath -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Installation record must not be linked.' }
            $saved = Get-Content -LiteralPath $recordPath -Raw | ConvertFrom-Json
            if ($saved.role -ne $selectedRole) { throw 'Existing installation role differs.' }
            if ($ServiceName -and $saved.serviceName -ne $ServiceName) { throw 'Existing service name differs from -ServiceName.' }
            $InstallDir = $directory; $Upgrade = $true
            Write-Host (Get-InstallText 'Existing installation found; preserving its configuration and data.' '检测到已有安装，保留配置和数据。')
            break
        }
    }
}
$architecture = [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
$arch = switch ($architecture) { 'x64' {'amd64'} 'arm64' {'arm64'} default {throw 'Unsupported CPU architecture.'} }
# A copied offline bundle beside this script (or in the current directory) is
# installed directly; nothing is downloaded. -Source forces a download.
if (-not $ReleaseUrl -and -not $PackageDir -and $Source -eq 'auto') {
    $PackageDir = Find-LocalPackageDirectory $PSScriptRoot $arch
    if ($PackageDir) {
        Write-Host ((Get-InstallText 'Using local release files (offline): {0}' '使用本地安装包目录（离线）：{0}') -f $PackageDir)
    }
}
if (-not $ReleaseUrl -and -not $PackageDir) {
    $resolved = Resolve-DownloadSource $Source $Version $arch
    Write-Host ((Get-InstallText 'Download source: {0} ({1})' '下载源：{0}（{1}）') -f $resolved.Source,$resolved.Version)
    if ($resolved.Source -eq 'github') {
        $sourceWork = Join-Path ([IO.Path]::GetTempPath()) ('oss-transfer-source-'+[Guid]::NewGuid().ToString('N'))
        Protect-Directory $sourceWork
        New-GitHubPackage $resolved $sourceWork
        $PackageDir = $sourceWork
    } else { $ReleaseUrl = $resolved.ReleaseUrl }
}
if ($PackageDir -and -not (Test-Path -LiteralPath (Join-Path $PackageDir 'manifest.tsv'))) {
    if (-not (Test-Path -LiteralPath $PackageDir -PathType Container)) { throw ((Get-InstallText 'Package directory not found: {0}' '安装包目录不存在：{0}') -f $PackageDir) }
    $sourceWork = Join-Path ([IO.Path]::GetTempPath()) ('oss-transfer-source-'+[Guid]::NewGuid().ToString('N'))
    Protect-Directory $sourceWork
    New-LocalPackage $PackageDir $arch $sourceWork $PSCommandPath
    Write-Host ((Get-InstallText 'No manifest.tsv found; verified {0} with its internal checksums.' '未找到 manifest.tsv，已按压缩包内置校验和验证 {0}。') -f (Join-Path $PackageDir "oss-transfer-windows-$arch.zip"))
    $PackageDir = $sourceWork
}

if ($Upgrade) {
    if (-not $InstallDir) {
        $candidates = @{}
        function Add-Installation([string]$Directory) {
            if ($rootExplicit -and -not $Directory.StartsWith($RootDir+'\',[StringComparison]::OrdinalIgnoreCase)) { return }
            $recordPath = Join-Path $Directory 'install.json'
            if (-not (Test-Path -LiteralPath $recordPath -PathType Leaf)) { return }
            if ((Get-Item -LiteralPath $recordPath -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { return }
            $record = Get-Content -LiteralPath $recordPath -Raw | ConvertFrom-Json
            if ($record.role -notin @('master','agent') -or ($Role -and $record.role -ne $Role) -or ($ServiceName -and $record.serviceName -ne $ServiceName)) { return }
            $candidates[$Directory] = $record
        }
        foreach ($installedRole in @('master','agent')) {
            Add-Installation (Join-Path $RootDir "$installedRole\bin")
            if (-not $rootExplicit) { Add-Installation (Join-Path $env:ProgramFiles "OSS Transfer\$installedRole") }
        }
        foreach ($installedService in @(Get-CimInstance Win32_Service)) {
            if ($installedService.PathName -match '^"([^"]+\\oss-transfer-(?:master|agent)\.exe)"(?:\s|$)') {
                Add-Installation (Split-Path $Matches[1] -Parent)
            }
        }
        if ($candidates.Count -eq 0) { throw 'No managed installation found; use -InstallDir for an installation without a service definition.' }
        Write-Host (Get-InstallText 'Upgrade installations:' '将升级以下服务：')
        foreach ($directory in @($candidates.Keys | Sort-Object)) {
            $listedVersion = Get-RecordedVersion $candidates[$directory]
            if ($listedVersion) { Write-Host "  $($candidates[$directory].serviceName) $($listedVersion): $directory" }
            else { Write-Host "  $($candidates[$directory].serviceName): $directory" }
        }
        if (-not $Yes -and (Read-Host (Get-InstallText 'Back up and upgrade these installations? [y/N]' '备份并升级这些服务？[y/N]')) -notmatch '^[yY]$') { return }
        # Resolve latest before dispatching either role, then pass that fixed URL.
        if ($ReleaseUrl -and $ReleaseUrl.EndsWith('/latest',[StringComparison]::Ordinal)) {
            $uri = [Uri]$ReleaseUrl
            if (-not $uri.IsAbsoluteUri -or $uri.UserInfo -or $uri.Query -or $uri.Fragment -or ($uri.Scheme -ne 'https' -and -not ($uri.Scheme -eq 'http' -and $uri.IsLoopback)) -or $uri.AbsolutePath -notmatch '^/[A-Za-z0-9._~/-]+$') { throw 'Release URL must use HTTPS.' }
            $latestManifest = [IO.Path]::GetTempFileName()
            $versionManifest = [IO.Path]::GetTempFileName()
            try {
                function Fetch-VersionManifest([string]$Url,[string]$Target) {
                    $response = Invoke-WebRequest -UseBasicParsing -Uri "$Url/manifest.tsv" -OutFile $Target -PassThru -TimeoutSec 600
                    if ($response.BaseResponse.PSObject.Properties['ResponseUri']) { $finalUri = $response.BaseResponse.ResponseUri } else { $finalUri = $response.BaseResponse.RequestMessage.RequestUri }
                    if ($finalUri.Scheme -ne 'https' -and -not ($finalUri.Scheme -eq 'http' -and $finalUri.IsLoopback)) { throw 'Release manifest redirected to an insecure URL.' }
                    if ((Get-Item -LiteralPath $Target).Length -ge 65536) { throw 'Manifest too large.' }
                }
                Fetch-VersionManifest $ReleaseUrl $latestManifest
                $rows = @(Get-Content -LiteralPath $latestManifest)
                if (@($rows | Where-Object { $_ -eq "format`toss-transfer-go-v1" }).Count -ne 1) { throw 'Unknown release format.' }
                $versions = @($rows | Where-Object { $_.StartsWith("version`t") })
                if ($versions.Count -ne 1) { throw 'Invalid version entry.' }
                $pinnedVersion = ($versions[0] -split "`t")[1]
                if ($pinnedVersion -notmatch '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$') { throw 'Invalid latest release version.' }
                $ReleaseUrl = $ReleaseUrl.Substring(0,$ReleaseUrl.Length-7) + '/v' + $pinnedVersion
                Fetch-VersionManifest $ReleaseUrl $versionManifest
                if ((Get-FileHash -LiteralPath $latestManifest -Algorithm SHA256).Hash -cne (Get-FileHash -LiteralPath $versionManifest -Algorithm SHA256).Hash) { throw 'Latest and versioned release manifests differ; retry after publication finishes.' }
            } finally {
                Remove-Item -LiteralPath $latestManifest,$versionManifest -Force -ErrorAction SilentlyContinue
            }
        }
        foreach ($directory in @($candidates.Keys | Sort-Object)) {
            $childArguments = @{}
            foreach ($key in $PSBoundParameters.Keys) { $childArguments[$key] = $PSBoundParameters[$key] }
            if ($ReleaseUrl) { $childArguments.ReleaseUrl = $ReleaseUrl }
            if ($PackageDir) { $childArguments.PackageDir = $PackageDir; $childArguments.Remove('ReleaseUrl') }
            $childArguments.InstallDir = $directory
            $childArguments.Yes = $true
            $childArguments.Lang = $Lang
            & $PSCommandPath @childArguments
        }
        return
    }
    $recordPath = Join-Path $InstallDir 'install.json'
    if (-not (Test-Path -LiteralPath $recordPath -PathType Leaf) -or ((Get-Item -LiteralPath $recordPath -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'No managed installation found in the selected directory.' }
    $record = Get-Content -LiteralPath $recordPath -Raw | ConvertFrom-Json
    if ($record.role -notin @('master','agent') -or ($Role -and $Role -ne $record.role)) { throw 'Installed role differs from -Role.' }
    $savedRoot = Read-InstallationRoot $record $InstallDir
    if (-not $rootExplicit -and $savedRoot) { $RootDir = $savedRoot }
    $Role = $record.role
    if (-not $ServiceName) { $ServiceName = $record.serviceName }
    if (-not $ConfigDir) { $ConfigDir = Split-Path $record.config -Parent }
    if (-not $CliPath -and $record.PSObject.Properties['cliPath']) { $CliPath = $record.cliPath }
    if (-not $DataDir) {
        if (-not (Test-Path -LiteralPath $record.config -PathType Leaf) -or ((Get-Item -LiteralPath $record.config -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Installed configuration is missing or linked.' }
        $savedConfig = Get-Content -LiteralPath $record.config -Raw | ConvertFrom-Json
        $DataDir = $savedConfig.dataDirectory
        if (-not $DataDir) { throw 'Installed data directory is missing.' }
    }
}
if (-not $Role) { $Role = 'master' }
$enrollmentRequested = $Role -eq 'agent' -and -not [string]::IsNullOrWhiteSpace($env:TRANSFER_JOIN_TOKEN)
if ($enrollmentRequested -and [string]::IsNullOrWhiteSpace($MasterUrl)) {
    throw (Get-InstallText 'An Agent join token requires -MasterUrl. Copy a new join command from Nodes > Add node.' '使用 Agent 加入凭证时必须提供 -MasterUrl。请从执行节点 > 添加节点重新复制加入指令。')
}
if (-not $ServiceName) { $ServiceName = "OSSTransfer$((Get-Culture).TextInfo.ToTitleCase($Role))" }
if ($ServiceName -notmatch '^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$') { throw 'Invalid service name.' }
$base = Join-Path $RootDir $Role
if (-not $InstallDir) { $InstallDir = Join-Path $base 'bin' }
if (-not $ConfigDir) { $ConfigDir = Join-Path $base 'config' }
if (-not $DataDir) { $DataDir = Join-Path $base 'data' }
$autoAdopt = $false
$retainedConfig = Join-Path $ConfigDir 'service.json'
if (-not $Upgrade -and -not $AdoptConfig -and (Test-Path -LiteralPath $retainedConfig -PathType Leaf)) {
    if ((Get-Item -LiteralPath $retainedConfig -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Retained configuration must not be linked.' }
    $savedConfig = Get-Content -LiteralPath $retainedConfig -Raw | ConvertFrom-Json
    if (-not $PSBoundParameters.ContainsKey('DataDir')) { $DataDir = $savedConfig.dataDirectory }
    if (-not $PSBoundParameters.ContainsKey('ServiceName')) { $ServiceName = $savedConfig.serviceName }
    if ($ServiceName -notmatch '^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$') { throw 'Invalid retained service name.' }
    if (-not $PSBoundParameters.ContainsKey('InstallDir')) {
        $savedService = Get-CimInstance Win32_Service -Filter "Name='$ServiceName'" -ErrorAction SilentlyContinue
        $commandPattern = '^"([^"]+\\oss-transfer-'+$Role+'\.exe)" --config "'+[Regex]::Escape($retainedConfig)+'"$'
        if ($savedService -and $savedService.PathName -match $commandPattern) {
            $savedBin = Split-Path $Matches[1] -Parent
            if (-not $rootExplicit -or $savedBin.StartsWith($RootDir+'\',[StringComparison]::OrdinalIgnoreCase)) { $InstallDir = $savedBin }
        }
    }
    $AdoptConfig = $retainedConfig; $autoAdopt = $true
    Write-Host (Get-InstallText 'Retained configuration found; restoring this installation with its existing data.' '检测到保留的配置，使用原有数据恢复安装。')
}
if ($ServiceName -notmatch '^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$') { throw 'Invalid retained service name.' }
function Resolve-BackupDirectory([string]$Requested,[string]$RoleName,[string]$InstallationRoot = '') {
    if ($Requested) { return $Requested }
    if (-not $InstallationRoot) { $InstallationRoot = Join-Path $env:ProgramData 'OSS Transfer' }
    return Join-Path (Join-Path $InstallationRoot $RoleName) 'backups'
}
$BackupDir = Resolve-BackupDirectory $BackupDir $Role $RootDir
if ($Role -eq 'master' -and -not $Upgrade -and -not $AdoptConfig -and -not $WithAgent -and -not $WithoutAgent) {
    if ($Yes) { $WithAgent = $true }
    else { $WithAgent = (Read-Host (Get-InstallText 'Install an Agent on this host as well? [Y/n]' '是否同时安装本机 Agent？[Y/n]')) -notmatch '^[nN]$' }
}
$directories = @($InstallDir,$ConfigDir,$DataDir,$BackupDir)
Assert-DirectoryPath $RootDir
foreach ($path in $directories) { Assert-DirectoryPath $path }
for ($i=0; $i -lt 4; $i++) { for ($j=0; $j -lt 4; $j++) {
    if ($i -ne $j -and ($directories[$i].Equals($directories[$j],[StringComparison]::OrdinalIgnoreCase) -or $directories[$i].StartsWith($directories[$j]+'\',[StringComparison]::OrdinalIgnoreCase))) { throw 'Binary, config, data and backup directories must be separate.' }
} }
function Read-PublishedMasterOrigin([string]$Directory) {
    $path = Join-Path $Directory 'cli-cluster.json'
    Assert-RegularFile $path
    if ((Get-Item -LiteralPath $path).Length -gt 65536) { throw 'Master local connection file is too large.' }
    $connection = Get-Content -LiteralPath $path -Raw | ConvertFrom-Json
    $origin = [string]$connection.masterUrl
    $uri = $null
    if ($connection.role -ne 'master' -or -not [Uri]::TryCreate($origin,[UriKind]::Absolute,[ref]$uri) -or
        $uri.Scheme -notin @('http','https') -or $uri.UserInfo -or $uri.Query -or $uri.Fragment -or $uri.AbsolutePath -ne '/') { throw 'Master local connection was not published correctly.' }
    # Preserve the actual listener's origin, including [::1]. Guessing an IPv4
    # loopback from 0.0.0.0 would no longer match the private CLI credential.
    return $origin
}
function New-LocalAgentCheck([string]$Origin) {
    # Only this local control request bypasses proxies. The Agent token must
    # never follow a redirect or be sent through a configured download proxy.
    $request = [Net.WebRequest]::Create($Origin+'/api/auth/current')
    $request.Proxy = $null
    $request.AllowAutoRedirect = $false
    $request.Timeout = 10000
    $request.ReadWriteTimeout = 10000
    return $request
}
function Get-LocalAgentMembership([string]$Origin,[string]$Token) {
    $request = New-LocalAgentCheck $Origin
    $request.Headers['Authorization'] = 'Bearer '+$Token
    $response = $request.GetResponse()
    try {
        if ([int]$response.StatusCode -ne 200) { throw 'Unexpected status from the local Master.' }
        $reader = [IO.StreamReader]::new($response.GetResponseStream())
        try { return ($reader.ReadToEnd() | ConvertFrom-Json) } finally { $reader.Dispose() }
    } finally { $response.Dispose() }
}
function Resolve-LocalAgentRoot([string]$SelectedRoot,[bool]$ExplicitRoot,[string]$MasterInstall,[string]$LegacyMaster) {
    if ($ExplicitRoot) { return $SelectedRoot }
    $suffix = '\master\bin'
    if ($MasterInstall.EndsWith($suffix,[StringComparison]::OrdinalIgnoreCase)) {
        return $MasterInstall.Substring(0,$MasterInstall.Length-$suffix.Length)
    }
    if ($MasterInstall.Equals($LegacyMaster,[StringComparison]::OrdinalIgnoreCase)) { return $SelectedRoot }
    # A custom flat installation gets a sibling Agent directory, not a node
    # silently installed in an unrelated default cluster.
    $separator = $MasterInstall.LastIndexOf('\')
    if ($separator -lt 0) { throw 'Master installation path must be absolute.' }
    return $MasterInstall.Substring(0,$separator)+'\oss-transfer-local-agent'
}
function Protect-File([string]$Path) {
    Assert-RegularFile $Path
    $acl = New-Object Security.AccessControl.FileSecurity
    $acl.SetAccessRuleProtection($true,$false)
    foreach ($sid in @('S-1-5-18','S-1-5-32-544',$identity.User.Value)) {
        $principal = New-Object Security.Principal.SecurityIdentifier($sid)
        $rule = New-Object Security.AccessControl.FileSystemAccessRule($principal,'FullControl','Allow')
        $acl.AddAccessRule($rule)
    }
    Set-Acl -LiteralPath $Path -AclObject $acl
}
$config = Join-Path $ConfigDir 'service.json'
$binary = Join-Path $InstallDir "oss-transfer-$Role.exe"
$metadata = Join-Path $InstallDir 'install.json'
if (-not $CliPath) { $CliPath = Join-Path $InstallDir 'oss-transfer-cli.exe' }
Assert-DirectoryPath (Split-Path $CliPath -Parent)
if ([IO.Path]::GetFileName($CliPath) -cne 'oss-transfer-cli.exe') { throw 'CLI path must end in oss-transfer-cli.exe.' }
foreach ($path in @($ConfigDir,$DataDir,$BackupDir)) {
    if ($CliPath.StartsWith($path+'\',[StringComparison]::OrdinalIgnoreCase)) { throw 'CLI must be outside configuration, data and backup directories.' }
}
$hadCli = Test-Path -LiteralPath $CliPath
if ($hadCli) { Assert-RegularFile $CliPath }
$hadCliSidecars = $false
foreach ($suffix in @('cluster.json','local-auth.json')) {
    $sidecar = $CliPath+'.'+$suffix
    if (Get-Item -LiteralPath $sidecar -Force -ErrorAction SilentlyContinue) {
        Assert-RegularFile $sidecar
        $hadCliSidecars = $true
    }
}
$hadDataCLIConnections = $false
foreach ($name in @('cli-cluster.json','cli-local-auth.json')) {
    $connection = Join-Path $DataDir $name
    if (Get-Item -LiteralPath $connection -Force -ErrorAction SilentlyContinue) {
        Assert-RegularFile $connection
        $hadDataCLIConnections = $true
    }
}
$cliChanged = $false
$database = Join-Path $DataDir "$Role.db"
$existing = Test-Path -LiteralPath $metadata
$hadBinary = Test-Path -LiteralPath $binary
if ($hadBinary) { Assert-RegularFile $binary }
$service = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($existing) {
    Assert-RegularFile $metadata; Assert-RegularFile $config
    $installed = Get-Content -LiteralPath $metadata -Raw | ConvertFrom-Json
    if ($installed.role -ne $Role -or $installed.serviceName -ne $ServiceName -or $installed.config -ne $config) { throw 'Existing installation identity does not match.' }
} else {
    if ($Upgrade) { throw 'No managed installation found; V4.0.x requires database migration first.' }
    if ($service) {
        $retainedService = Get-CimInstance Win32_Service -Filter "Name='$ServiceName'"
        $expectedCommand = '"'+$binary+'" --config "'+$config+'"'
        if (-not $autoAdopt -or $retainedService.PathName -cne $expectedCommand -or $retainedService.StartName -ne 'LocalSystem') { throw 'An unmanaged service already exists.' }
    }
    foreach ($path in @($InstallDir,$ConfigDir,$DataDir)) {
        if ($AdoptConfig -and $path -eq $DataDir) { continue }
        if ($autoAdopt -and $path -eq $ConfigDir) { continue }
        if ($autoAdopt -and $path -eq $InstallDir) {
            foreach ($entry in @(Get-ChildItem -LiteralPath $path -Force -ErrorAction SilentlyContinue)) {
                if ($entry.Name -notin @("oss-transfer-$Role.exe",'oss-transfer-cli.exe','oss-transfer-cli.exe.cluster.json','oss-transfer-cli.exe.local-auth.json') -or $entry.PSIsContainer -or ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Unexpected file in retained installation: $($entry.FullName)" }
            }
            continue
        }
        if ((Test-Path -LiteralPath $path) -and @(Get-ChildItem -LiteralPath $path -Force).Count -gt 0) { throw "Refusing nonempty directory: $path" }
    }
}
if ($existing -and $installed.PSObject.Properties['cliPath'] -and $installed.cliPath -ne $CliPath) { throw 'CLI path differs from the installed path; keep -CliPath unchanged during upgrade.' }
$retainedCLI = $false
if ($AdoptConfig -and $hadCliSidecars -and $hadDataCLIConnections) {
    $retainedCLI = $true
    foreach ($suffix in @('cluster.json','local-auth.json')) {
        $sidecar = $CliPath+'.'+$suffix
        $dataSidecar = Join-Path $DataDir ('cli-'+$suffix)
        if (-not (Test-Path -LiteralPath $sidecar) -or -not (Test-Path -LiteralPath $dataSidecar) -or
            (Get-FileHash -LiteralPath $sidecar -Algorithm SHA256).Hash -cne (Get-FileHash -LiteralPath $dataSidecar -Algorithm SHA256).Hash) { $retainedCLI = $false; break }
    }
}
if (($hadCli -or $hadCliSidecars) -and (-not $existing -or -not $installed.PSObject.Properties['cliPath'] -or $installed.cliPath -ne $CliPath) -and -not $ReplaceCli -and -not $retainedCLI -and -not ($autoAdopt -and $CliPath -ceq (Join-Path $InstallDir 'oss-transfer-cli.exe'))) { throw "CLI already exists: $CliPath; use -ReplaceCli to back it up and replace it, or choose -CliPath." }
$work = Join-Path ([IO.Path]::GetTempPath()) ('oss-transfer-install-'+[Guid]::NewGuid().ToString('N'))
Protect-Directory $work
$changed = $false
$installationSucceeded = $false
$agentMaintenanceStarted = $false
$script:agentWaitingForMaster = $false
$enrollmentAttempted = $false
$enrollmentJoined = $false
$enrollmentPlan = ''
$switchStarted = $false
$switchToken = ''
$script:enrollmentOutput = ''
$backup = $null
$script:ownedBackup = $null
$script:startupCommitted = $false
$hadDatabaseBackup = $false
$wasRunning = $false
$oldService = $null
$masterPackageStage = $null
function Fetch([string]$Name) {
    $target = Join-Path $work $Name
    if ($PackageDir) { $source=Join-Path $PackageDir $Name; Assert-RegularFile $source; Copy-Item -LiteralPath $source -Destination $target }
    else {
        $response = Invoke-WebRequest -UseBasicParsing -Uri "$ReleaseUrl/$Name" -OutFile $target -PassThru -TimeoutSec 600
        if ($response.BaseResponse.PSObject.Properties['ResponseUri']) { $finalUri = $response.BaseResponse.ResponseUri } else { $finalUri = $response.BaseResponse.RequestMessage.RequestUri }
        if (-not (Test-ReleaseDownloadUrl ([string]$finalUri) $ReleaseUrl $MasterUrl)) { throw 'Release download redirected outside its trusted source.' }
    }
    return $target
}
function Invoke-Native([string]$Executable,[string[]]$Arguments) {
    # Windows PowerShell 5.1 treats native stderr as an ErrorRecord. Progress
    # messages must not abort an upgrade; the process exit code decides success.
    $savedPreference = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        # Native commands update the global automatic variable. A local value
        # would shadow it in Windows PowerShell 5.1.
        $global:LASTEXITCODE = $null
        $output = & $Executable @Arguments
        $exitCode = $global:LASTEXITCODE
    } finally { $ErrorActionPreference = $savedPreference }
    if ($null -eq $exitCode -or $exitCode -ne 0) { throw "Native command failed (exit $exitCode)." }
    return $output
}
# Runs the Agent's join and keeps its explanation (stderr) for the failure
# advice: the Master refuses an unusable invitation with HTTP 403 and a
# registered node or address with HTTP 409.
function Invoke-Enrollment([string]$Executable,[string[]]$Arguments) {
    $savedPreference = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $global:LASTEXITCODE = $null
        $streams = @(& $Executable @Arguments 2>&1)
        $exitCode = $global:LASTEXITCODE
    } finally { $ErrorActionPreference = $savedPreference }
    $messages = @($streams | Where-Object { $_ -is [Management.Automation.ErrorRecord] } | ForEach-Object { $_.ToString() })
    $script:enrollmentOutput = $messages -join "`n"
    foreach ($message in $messages) { Write-Host $message }
    if ($null -eq $exitCode -or $exitCode -ne 0) { throw "Native command failed (exit $exitCode)." }
    return @($streams | Where-Object { $_ -isnot [Management.Automation.ErrorRecord] })
}
function Get-AgentPlan([string]$Mode) {
    $env:OSS_TRANSFER_JOIN_TOKEN = $env:TRANSFER_JOIN_TOKEN
    try {
        $result = @(Invoke-Enrollment $candidate @('--config',$sourceConfig,'--master-url',$MasterUrl,'--plan-enrollment',$Mode))
    } catch {
        if ($script:enrollmentOutput -match 'HTTP 403') { throw (Get-InstallText 'Invalid or expired invitation. Generate a new command in Nodes > Add node.' '邀请无效或已过期，请在“执行节点 → 添加节点”生成新命令。') }
        if ($script:enrollmentOutput -match 'HTTP 409') { throw (Get-InstallText 'The address is already taken. Use a different node address.' '节点地址已被占用，请换一个地址。') }
        throw (Get-InstallText 'Cannot check the invitation. Check the Master address and version.' '无法核验邀请，请检查 Master 地址和版本。')
    } finally { Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue }
    if ($result.Count -ne 1) { throw 'Invalid Agent enrollment plan.' }
    $pair = $result[0] -split "`t",2
    if ($pair.Count -ne 2 -or $pair[0] -notin @('current','rejoin','legacy','inspect','switch','pending') -or ($Mode -eq 'offline' -and $pair[0] -eq 'inspect')) {
        throw 'Invalid Agent enrollment plan.'
    }
    $script:enrollmentOrigin = $pair[1]
    if ($pair[0] -eq 'pending' -and $SwitchMaster) {
        throw (Get-InstallText 'Finish the first enrollment without -SwitchMaster.' '请去掉 -SwitchMaster，先完成首次加入。')
    }
    if ($pair[0] -eq 'legacy' -and $SwitchMaster) {
        throw (Get-InstallText 'Update the Master before switching.' '切换前请先更新目标 Master。')
    }
    if ($pair[0] -eq 'switch') {
        if ($pair[1] -ceq $MasterUrl) {
            Write-Host ((Get-InstallText 'Same address ({0}), but this Master has no record of the original node.' '地址仍是 {0}，但此 Master 没有原节点的注册记录。') -f $MasterUrl)
        } else {
            Write-Host ((Get-InstallText 'Switch Agent  {0} → {1}' '切换 Agent  {0} → {1}') -f $pair[1],$MasterUrl)
        }
        Write-Warning (Get-InstallText 'Stop old tasks first. Old data stays on this disk. The new cluster starts without the old tasks or progress.' '请先停止旧任务。旧数据将保留在本机，新集群不会继承任务和进度。')
        if (-not $SwitchMaster) {
            if ([Console]::IsInputRedirected) { throw (Get-InstallText 'Confirm from a terminal or explicitly use -SwitchMaster.' '请在终端运行并确认切换。无人值守时需明确指定 -SwitchMaster。') }
            if ((Read-Host (Get-InstallText 'Switch to this Master? [y/N]' '确认切换？[y/N]')) -notmatch '^(y|yes|是)$') { return 'cancel' }
        }
    }
    return $pair[0]
}
function Prepare-MasterPackages {
    if ($Role -ne 'master') { return }
    $script:masterPackageStage = Join-Path $work 'packages'
    [IO.Directory]::CreateDirectory($script:masterPackageStage) | Out-Null
    Copy-Item -LiteralPath $manifest -Destination (Join-Path $script:masterPackageStage 'manifest.tsv')
    foreach ($assetName in @('install.sh','native-install.sh','Install.ps1')) {
        $assets = @($rows | Where-Object { $_.StartsWith("asset`t$assetName`t") })
        # Older release manifests do not describe every installer. Their
        # original upstream join workflow remains available.
        if ($assets.Count -eq 0) { continue }
        if ($assets.Count -ne 1) { throw 'Duplicate installer asset.' }
        $asset = $assets[0] -split "`t"
        if ($asset.Count -ne 4 -or $asset[2] -cnotmatch '^[a-f0-9]{64}$' -or $asset[3] -cnotmatch '^[1-9][0-9]{0,6}$' -or [long]$asset[3] -gt 1048576) { throw 'Invalid installer asset.' }
        $source = Fetch $assetName
        if ((Get-Item -LiteralPath $source).Length -ne [long]$asset[3] -or (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant() -cne $asset[2]) { throw 'Installer checksum mismatch.' }
        Copy-Item -LiteralPath $source -Destination (Join-Path $script:masterPackageStage $assetName)
    }
    if (Get-Variable -Name archivePath -ErrorAction SilentlyContinue) {
        Copy-Item -LiteralPath $archivePath -Destination (Join-Path $script:masterPackageStage $archiveName)
    }
    if ($PackageDir) {
        foreach ($line in @($rows | Where-Object { $_.StartsWith("archive`t") })) {
            $entry = $line -split "`t"
            if ($entry.Count -ne 6 -or $entry[1] -cnotmatch '^[a-z0-9]+$' -or $entry[2] -cnotmatch '^[a-z0-9]+$' -or $entry[4] -cnotmatch '^[a-f0-9]{64}$' -or $entry[5] -cnotmatch '^[1-9][0-9]{0,9}$' -or [long]$entry[5] -gt 2147483647) { throw 'Invalid cached archive entry.' }
            $extension = if ($entry[1] -eq 'windows') { 'zip' } else { 'tar.gz' }
            if ($entry[3] -cne "oss-transfer-$($entry[1])-$($entry[2]).$extension") { throw 'Invalid cached archive name.' }
            $source = Join-Path $PackageDir $entry[3]
            if (-not (Test-Path -LiteralPath $source)) { continue }
            Assert-RegularFile $source
            if ((Get-Item -LiteralPath $source).Length -ne [long]$entry[5] -or (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant() -cne $entry[4]) { throw 'Cached archive checksum mismatch.' }
            Copy-Item -LiteralPath $source -Destination (Join-Path $script:masterPackageStage $entry[3])
        }
    }
}
function Publish-MasterPackages {
    if (-not $masterPackageStage) { return }
    $destination = Join-Path $DataDir 'packages'
    $incoming = Join-Path $DataDir ('.packages-new-'+[Guid]::NewGuid().ToString('N'))
    $previous = Join-Path $DataDir ('.packages-old-'+[Guid]::NewGuid().ToString('N'))
    Assert-DirectoryPath $destination
    Protect-Directory $incoming
    try {
        Get-ChildItem -LiteralPath $masterPackageStage -File | Copy-Item -Destination $incoming
        if (Test-Path -LiteralPath $destination) { Move-Item -LiteralPath $destination -Destination $previous }
        try { Move-Item -LiteralPath $incoming -Destination $destination }
        catch {
            if (Test-Path -LiteralPath $previous) { Move-Item -LiteralPath $previous -Destination $destination }
            throw
        }
        if (Test-Path -LiteralPath $previous) { Remove-Item -LiteralPath $previous -Recurse -Force }
    } finally {
        if (Test-Path -LiteralPath $incoming) { Remove-Item -LiteralPath $incoming -Recurse -Force }
    }
}
function Service-Record { Get-CimInstance Win32_Service -Filter "Name='$ServiceName'" -ErrorAction SilentlyContinue }
function Maintain-Backups([string]$Action) {
    $script:backupMaintenanceSucceeded = $false
    try {
        $arguments = @('--backup-maintenance',$Action,'--backup-dir',$BackupDir,'--config',$config)
        if ($Action -eq 'complete') { $arguments += @('--backup-entry',[IO.Path]::GetFileName($backup)) }
        $result = (Invoke-Native $candidate $arguments | Out-String) | ConvertFrom-Json
        if ($Action -eq 'prune' -and $result.count -gt 0) {
            Write-Host ((Get-InstallText 'Removed {0} completed temporary backup(s).' '已删除 {0} 份已完成的临时备份。') -f $result.count)
        }
        $script:backupMaintenanceSucceeded = $true
    } catch {
        Write-Warning ("Could not finish upgrade backup maintenance ({0}). Check {1}. {2}" -f $Action,$BackupDir,$_.Exception.Message) -WarningAction Continue
    }
}
function Assert-BackupSpace([long]$Required,[long]$Available) {
    if ($Available -lt $Required) {
        throw ("Not enough space for the upgrade backup: {0} needs {1} MiB; {2} MiB available. Free space or choose -BackupDir on another disk. The service has not been stopped." -f $BackupDir,[Math]::Ceiling($Required/1MB),[Math]::Floor($Available/1MB))
    }
}
function Test-BackupSpace {
    $required = [long](64MB)
    foreach ($path in @($database,($database+'.key'),$binary,$CliPath,($CliPath+'.cluster.json'),($CliPath+'.local-auth.json'),(Join-Path $DataDir 'cli-cluster.json'),(Join-Path $DataDir 'cli-local-auth.json'))) {
        if ($enrollmentPlan -in @('switch','inspect','pending') -and $path -in @($database,($database+'.key'))) { continue }
        if (Test-Path -LiteralPath $path -PathType Leaf) { $required += (Get-Item -LiteralPath $path).Length }
    }
    $driveRoot = [IO.Path]::GetPathRoot($BackupDir)
    $drive = [IO.DriveInfo]::new($driveRoot)
    $available = $drive.AvailableFreeSpace
    Assert-BackupSpace $required $available
}
function Prepare-BackupDirectory {
    Assert-DirectoryPath $BackupDir
    Protect-Directory $BackupDir
    $probe = Join-Path $BackupDir ('.write-test-'+[Guid]::NewGuid().ToString('N'))
    $stream = $null
    $created = $false
    try {
        $stream = [IO.File]::Open($probe,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
        $created = $true
        $stream.WriteByte(0)
        $stream.Flush($true)
    } catch {
        throw ("Cannot write the temporary backup directory: {0}. The service has not been stopped. {1}" -f $BackupDir,$_.Exception.GetBaseException().Message)
    } finally {
        if ($stream) { $stream.Dispose() }
        if ($created) { Remove-Item -LiteralPath $probe -Force }
    }
}
function New-TemporaryBackup {
    $path = Join-Path $BackupDir ($ServiceName+'-'+[DateTime]::UtcNow.ToString('yyyyMMddTHHmmssZ')+'-'+[Guid]::NewGuid().ToString('N'))
    if (Test-Path -LiteralPath $path) { throw 'Temporary backup directory already exists.' }
    Protect-Directory $path
    $script:ownedBackup = $path
    Write-Host ((Get-InstallText 'Temporary backup: {0}' '临时备份：{0}') -f $path)
    return $path
}
function Remove-TemporaryBackup([switch]$AfterCancellation) {
    try {
        if (-not $backup -or $backup -cne $script:ownedBackup -or -not (Split-Path $backup -Parent).Equals($BackupDir,[StringComparison]::OrdinalIgnoreCase)) {
            throw 'Temporary backup does not belong to this installation attempt.'
        }
        Assert-DirectoryPath $backup
        # First-time CLI replacement and adoption do not have complete managed
        # installation metadata. Only remove their exact, newly created files.
        foreach ($file in @(Get-ChildItem -LiteralPath $backup -Force)) {
            if ($file.Name -notin @('database','database.key','service.json','binary.exe','cli.exe','cli.cluster.json','cli.local-auth.json','data-cli.cluster.json','data-cli.local-auth.json') -and
                -not ($AfterCancellation -and $file.Name -in @('install.json','service-record.json'))) { throw 'Unexpected temporary backup contents.' }
            Assert-RegularFile $file.FullName
        }
        Remove-Item -LiteralPath $backup -Recurse -Force
        Write-Host ((Get-InstallText 'Removed temporary backup: {0}' '已删除临时备份：{0}') -f $backup)
    } catch {
        Write-Warning ("Could not remove the temporary backup. Retained at {0}. {1}" -f $backup,$_.Exception.GetBaseException().Message) -WarningAction Continue
    }
}
function Finish-TemporaryBackup {
    if (-not $installationSucceeded) { return }
    Commit-Start
    if (-not $script:startupCommitted) {
        if ($backup) { Write-Warning "Startup confirmation was not saved. Backup retained at $backup" -WarningAction Continue }
        return
    }
    if (-not $backup) { return }
    if ((Get-Variable switchStarted -ValueOnly -ErrorAction SilentlyContinue) -or (Get-Variable enrollmentPlan -ValueOnly -ErrorAction SilentlyContinue) -eq 'pending') {
        Write-Host ((Get-InstallText 'Previous configuration: {0}' '原配置备份：{0}') -f $backup)
        return
    }
    if ($existing) {
        Maintain-Backups 'complete'
        if ($script:backupMaintenanceSucceeded -and -not $script:agentWaitingForMaster) { Maintain-Backups 'prune' }
        if (Test-Path -LiteralPath $backup) { Write-Warning "Temporary backup retained at $backup" -WarningAction Continue }
    } else { Remove-TemporaryBackup }
}
function Copy-CLIConnection([string]$Source,[string]$Destination,[bool]$Private) {
    Assert-RegularFile $Source
    if (Get-Item -LiteralPath $Destination -Force -ErrorAction SilentlyContinue) { Assert-RegularFile $Destination }
    $temporary = $Destination+'.restore-'+[Guid]::NewGuid().ToString('N')
    try {
        $empty = [IO.File]::Open($temporary,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
        $empty.Dispose()
        # Protect the empty file before copying any private credential bytes.
        if ($Private) { Protect-File $temporary }
        [IO.File]::WriteAllBytes($temporary,[IO.File]::ReadAllBytes($Source))
        Move-Item -LiteralPath $temporary -Destination $Destination -Force
    } finally {
        if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary -Force }
    }
}
function Backup-CLIConnections {
    foreach ($suffix in @('cluster.json','local-auth.json')) {
        foreach ($kind in @('cli','data-cli')) {
            $source = if ($kind -eq 'cli') { $CliPath+'.'+$suffix } else { Join-Path $DataDir ('cli-'+$suffix) }
            if (Get-Item -LiteralPath $source -Force -ErrorAction SilentlyContinue) {
                Copy-CLIConnection $source (Join-Path $backup ($kind+'.'+$suffix)) $true
            }
        }
    }
}
function Restore-CLIConnections {
    foreach ($suffix in @('cluster.json','local-auth.json')) {
        foreach ($kind in @('cli','data-cli')) {
            $destination = if ($kind -eq 'cli') { $CliPath+'.'+$suffix } else { Join-Path $DataDir ('cli-'+$suffix) }
            if (Get-Item -LiteralPath $destination -Force -ErrorAction SilentlyContinue) { Assert-RegularFile $destination }
            $saved = if ($backup) { Join-Path $backup ($kind+'.'+$suffix) } else { $null }
            if ($saved -and (Get-Item -LiteralPath $saved -Force -ErrorAction SilentlyContinue)) {
                Copy-CLIConnection $saved $destination ($suffix -eq 'local-auth.json')
            } elseif (Test-Path -LiteralPath $destination) {
                Remove-Item -LiteralPath $destination -Force
            }
        }
    }
}
function Stop-OwnedService {
    $current = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
    if ($current -and $current.Status -ne 'Stopped') { Stop-Service -Name $ServiceName; $current.WaitForStatus('Stopped',[TimeSpan]::FromSeconds(50)) }
}
function Prepare-Start {
    $script:agentWaitingForMaster = $false
    $script:startupLogLines = 0
    if (Test-Path -LiteralPath $script:logFile -PathType Leaf) {
        $script:startupLogLines = (Get-Content -LiteralPath $script:logFile | Measure-Object).Count
    }
    Protect-Directory (Join-Path $DataDir 'runtime')
    $bytes = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    $script:launchId = -join ($bytes | ForEach-Object { $_.ToString('x2') })
    Write-UTF8 ($script:readyFile+'.request') ($script:launchId+"`n")
    # The service reads this as LocalSystem, independently of its installer.
    Protect-File ($script:readyFile+'.request')
}
function Finish-AgentMaintenance {
    if (-not $script:agentMaintenanceStarted) { return }
    if ($script:agentWaitingForMaster) {
        Write-Warning (Get-InstallText 'Agent upgrade protection expires automatically within 30 minutes.' '任务保护最长 30 分钟后自动解除。') -WarningAction Continue
        return
    }
    try {
        Invoke-Native $candidate @('--config',$config,'--upgrade-maintenance','end','--upgrade-maintenance-file',(Join-Path $work 'agent-maintenance.json')) 2>$null | Out-Null
        $script:agentMaintenanceStarted = $false
    } catch {
        Write-Warning (Get-InstallText 'Agent upgrade protection may still be active. It expires automatically within 30 minutes.' '任务保护可能仍在生效，最长 30 分钟后自动解除。') -WarningAction Continue
    }
}
function Wait-Ready {
    Write-Host ((Get-InstallText 'Waiting for {0} to become ready...' '正在等待 {0} 就绪...') -f $ServiceName)
    $deadline = [DateTime]::UtcNow.AddSeconds($StartupTimeout)
    while ([DateTime]::UtcNow -lt $deadline) {
        $current = Service-Record
        if ($current -and $current.ProcessId -gt 0) {
            & $binary --config $config --check-ready --expect-pid $current.ProcessId --expect-launch-id $script:launchId 2>$null
            if ($LASTEXITCODE -eq 0 -and $current.State -eq 'Running') { return }
            if ($Role -eq 'agent' -and $existing -and -not $enrollmentRequested -and $current.State -eq 'Running' -and (Test-Path -LiteralPath $script:readyFile -PathType Leaf)) {
                & $binary --config $config --check-waiting-for-master --expect-pid $current.ProcessId --expect-launch-id $script:launchId 2>$null
                if ($LASTEXITCODE -eq 0) {
                    $script:agentWaitingForMaster = $true
                    return
                }
            }
        }
        Start-Sleep -Seconds 1
    }
    throw 'Service did not confirm this startup before the timeout.'
}
function Commit-Start {
    $script:startupCommitted = $false
    $temporary = $null
    try {
        if ($script:launchId -cnotmatch '^[a-f0-9]{64}$') { throw 'Invalid startup confirmation.' }
        $committed = $script:readyFile+'.committed'
        Assert-DirectoryPath (Split-Path $committed -Parent)
        if (Test-Path -LiteralPath $committed) { Assert-RegularFile $committed }
        $temporary = $committed+'.'+[guid]::NewGuid().ToString('N')
        Write-UTF8 $temporary ($script:launchId+"`n")
        Protect-File $temporary
        # PowerShell converts $null to an empty backup filename for this overload.
        if (Test-Path -LiteralPath $committed) { [IO.File]::Replace($temporary,$committed,[NullString]::Value) }
        else { [IO.File]::Move($temporary,$committed) }
        $script:startupCommitted = $true
    } catch {
        Write-Warning ("Could not confirm the installation for scan cleanup; the service remains available. {0}" -f $_.Exception.GetBaseException().Message) -WarningAction Continue
    } finally {
        if ($temporary) {
            try { Remove-Item -LiteralPath $temporary -Force -ErrorAction SilentlyContinue }
            catch { Write-Warning 'Could not remove the temporary startup confirmation file.' -WarningAction Continue }
        }
    }
}
function Show-InitialCredentials {
    if ($Role -ne 'master' -or -not (Test-Path -LiteralPath $script:logFile -PathType Leaf)) { return }
    $index = 0
    $password = $null
    $token = $null
    # Only inspect this launch, not credentials retained in older log lines.
    Get-Content -LiteralPath $script:logFile | ForEach-Object {
        $index++
        if ($index -gt $script:startupLogLines -and $_ -cmatch '^Initial password: ([A-Za-z0-9_-]+)$') { $password = $Matches[1] }
        if ($index -gt $script:startupLogLines -and $_ -cmatch '^Open the console to complete setup\. Setup token: ([A-Za-z0-9_-]+)$') { $token = $Matches[1] }
    }
    if ($password) {
        Write-Host (Get-InstallText "`nInitial administrator: admin" "`n初始管理员：admin")
        Write-Host ((Get-InstallText 'Initial password: {0}' '初始密码：{0}') -f $password)
    } elseif ($token) { Write-Host ((Get-InstallText "`nSetup token: {0}" "`n初始化密钥：{0}") -f $token) }
}
function Get-LocalAccessAddress {
    $candidates = @()
    try {
    foreach ($network in [Net.NetworkInformation.NetworkInterface]::GetAllNetworkInterfaces()) {
        if ($network.OperationalStatus -ne [Net.NetworkInformation.OperationalStatus]::Up -or
            $network.NetworkInterfaceType -in @([Net.NetworkInformation.NetworkInterfaceType]::Loopback,[Net.NetworkInformation.NetworkInterfaceType]::Tunnel)) { continue }
        $properties = $network.GetIPProperties()
        foreach ($unicast in $properties.UnicastAddresses) {
            $address = $unicast.Address
            if ([Net.IPAddress]::IsLoopback($address) -or $address.Equals([Net.IPAddress]::Any) -or
                $address.Equals([Net.IPAddress]::IPv6Any) -or $address.IsIPv6LinkLocal -or
                $address.ToString().StartsWith('169.254.')) { continue }
            $priority = if ($address.AddressFamily -eq [Net.Sockets.AddressFamily]::InterNetwork) { 0 } else { 2 }
            if (@($properties.GatewayAddresses).Count -eq 0) { $priority++ }
            $candidates += [PSCustomObject]@{priority=$priority;address=$address.ToString()}
        }
    }
    } catch { return 'localhost' }
    $selected = $candidates | Sort-Object priority,address | Select-Object -First 1
    if ($selected) { return $selected.address }
    return 'localhost'
}
function Get-MasterAccessUrl([string]$Binding,[string]$LocalAddress) {
    if ($Binding.StartsWith(':')) { $Binding = '0.0.0.0'+$Binding }
    $uri = [Uri]('http://'+$Binding)
    $address = $uri.Host.Trim([char[]]'[]')
    if ($address -in @('0.0.0.0','::')) { $address = $LocalAddress }
    if (-not $address -or $address -in @('0.0.0.0','::')) { $address = 'localhost' }
    if ($address.Contains(':')) { $address = '['+$address+']' }
    return 'http://'+$address+':'+$uri.Port
}
function Show-MasterAccess {
    if ($Role -ne 'master') { return }
    $settings = Get-Content -LiteralPath $config -Raw | ConvertFrom-Json
    $binding = '0.0.0.0:1685'
    if ($settings.PSObject.Properties['listen'] -and $settings.listen) { $binding = [string]$settings.listen }
    $url = Get-MasterAccessUrl $binding (Get-LocalAccessAddress)
    Write-Host ((Get-InstallText 'Web console: {0}' '访问地址：{0}') -f $url) -ForegroundColor Cyan
    if ($binding -match '^(?:0\.0\.0\.0|\[::\])?:[0-9]+$') {
        Write-Host (Get-InstallText 'Web UI listens on all interfaces. Restrict access to trusted IPs.' 'Web 控制台监听所有网卡，请限制来源 IP。') -ForegroundColor Yellow
    }
}
function Show-InstallationSummary {
    if ($Role -eq 'agent' -and $script:agentWaitingForMaster) {
        Write-Host ((Get-InstallText 'Agent {0} upgraded locally, waiting for the Master. The Agent will reconnect automatically.' 'Agent {0} 本机升级完成，等待连接 Master。Agent 会自动重连。') -f $version)
    } else {
        Write-Host ((Get-InstallText "`nInstallation successful: {0} {1}" "`n安装成功：{0} {1}") -f $Role,$version) -ForegroundColor Green
    }
    Show-MasterAccess
    Write-Host ((Get-InstallText 'Service: {0}' '服务：{0}') -f $ServiceName)
    Write-Host ('Installation: '+$InstallDir)
    Write-Host ((Get-InstallText 'Configuration: {0}' '配置文件：{0}') -f $config)
    Write-Host ((Get-InstallText 'Data: {0}' '数据目录：{0}') -f $DataDir)
    Write-Host ('CLI: '+$CliPath)
    Write-Host ("Tasks: & '"+$CliPath.Replace("'","''")+"' task list")
    Write-Host ((Get-InstallText 'Log: {0}' '日志：{0}') -f $script:logFile)
}
try {
    if ($ReleaseUrl) {
        $ReleaseUrl = $ReleaseUrl.TrimEnd('/')
        $uri = [Uri]$ReleaseUrl
        $masterPackages = $Role -eq 'agent' -and (Test-MasterPackageUrl $ReleaseUrl $MasterUrl)
        if (-not $uri.IsAbsoluteUri -or $uri.UserInfo -or $uri.Query -or $uri.Fragment -or ($uri.Scheme -ne 'https' -and -not ($uri.Scheme -eq 'http' -and ($uri.IsLoopback -or $masterPackages))) -or $uri.AbsolutePath -notmatch '^/[A-Za-z0-9._~/-]+$') { throw 'Release URL must use HTTPS or the selected Master invitation.' }
    }
    $manifest = Fetch 'manifest.tsv'
    if ((Get-Item $manifest).Length -ge 65536) { throw 'Manifest too large.' }
    $rows = @(Get-Content -LiteralPath $manifest)
    if (@($rows | Where-Object { $_ -eq "format`toss-transfer-go-v1" }).Count -ne 1) { throw 'Unknown manifest format.' }
    $versions = @($rows | Where-Object { $_.StartsWith("version`t") })
    if ($versions.Count -ne 1) { throw 'Invalid version entry.' }
    $version = ($versions[0] -split "`t")[1]
    if ($version -notmatch '^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$') { throw 'Invalid release version.' }
    Assert-RequestedRelease $requestedVersion $version $PackageDir
    if ($ReleaseUrl.EndsWith('/latest',[StringComparison]::Ordinal)) {
        if ($version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$') { throw 'Invalid latest release version.' }
        $latestHash = (Get-FileHash -LiteralPath $manifest -Algorithm SHA256).Hash
        $ReleaseUrl = $ReleaseUrl.Substring(0,$ReleaseUrl.Length-7) + '/v' + $version
        $manifest = Fetch 'manifest.tsv'
        if ((Get-FileHash -LiteralPath $manifest -Algorithm SHA256).Hash -cne $latestHash) { throw 'Latest and versioned release manifests differ; retry after publication finishes.' }
    }
    # Data written by a newer release may not be readable by an older one.
    # install.json names the release that last used this data.
    $recordedVersion = if ($existing) { Get-RecordedVersion $installed } else { '' }
    $retainedVersion = Join-Path $ConfigDir 'installed-version'
    if ($autoAdopt -and (Test-Path -LiteralPath $retainedVersion)) {
        Assert-RegularFile $retainedVersion
        $recordedVersion = (Get-Content -LiteralPath $retainedVersion -Raw -Encoding UTF8).Trim()
    }
    if ($recordedVersion -and (Test-OlderRelease $version $recordedVersion)) {
        if ($Force) {
            Write-Warning ((Get-InstallText 'Installing {0}, older than {1}, which last used this data (-Force).' '将安装 {0}，比上次使用这些数据的 {1} 更旧（已加 -Force）。') -f $version,$recordedVersion)
        } elseif (-not $Yes) {
            if ((Read-Host ((Get-InstallText 'The {0} data was last used by {1}; {2} is older and may not read it. Install {2} anyway? [y/N]' '{0} 的数据上次由 {1} 使用；{2} 是更旧的版本，可能无法读取这些数据。仍要安装 {2} 吗？[y/N]') -f $ServiceName,$recordedVersion,$version)) -notmatch '^[yY]$') {
                Write-Host (Get-InstallText 'Cancelled; nothing was changed.' '已取消，未做任何更改。')
                return
            }
        } else {
            throw ((Get-InstallText 'The {0} data was last used by {1}; {2} is older and may not read it. Nothing was changed. Add -Version {1} to install that release, or -Force to install {2} anyway.' '{0} 的数据上次由 {1} 使用；{2} 是更旧的版本，可能无法读取这些数据。未做任何更改。请加 -Version {1} 安装该版本，或加 -Force 仍安装 {2}。') -f $ServiceName,$recordedVersion,$version)
        }
    }
    $filename = "oss-transfer-$Role-windows-$arch.exe"
    $records = @($rows | Where-Object { $_.StartsWith("file`twindows`t$arch`t$Role`t") })
    if ($records.Count -ne 1) { throw 'Missing or duplicate platform binary.' }
    $record = $records[0] -split "`t"
    if ($record.Count -ne 7 -or $record[4] -cne $filename -or $record[5] -notmatch '^[a-f0-9]{64}$' -or $record[6] -notmatch '^[0-9]+$') { throw 'Invalid binary manifest entry.' }
    $cliFilename = "oss-transfer-cli-windows-$arch.exe"
    $cliRecords = @($rows | Where-Object { $_.StartsWith("file`twindows`t$arch`tcli`t") })
    if ($cliRecords.Count -ne 1) { throw 'Missing or duplicate CLI binary.' }
    $cliRecord = $cliRecords[0] -split "`t"
    if ($cliRecord.Count -ne 7 -or $cliRecord[4] -cne $cliFilename -or $cliRecord[5] -notmatch '^[a-f0-9]{64}$' -or $cliRecord[6] -notmatch '^[0-9]+$') { throw 'Invalid CLI manifest entry.' }
    if (@($rows | Where-Object { $_.StartsWith("archive`t") }).Count -gt 0) {
        $archiveRoot = "oss-transfer-windows-$arch"
        $archiveName = "$archiveRoot.zip"
        $archiveRecords = @($rows | Where-Object { $_.StartsWith("archive`twindows`t$arch`t") })
        if ($archiveRecords.Count -ne 1) { throw 'Missing or duplicate platform archive.' }
        $archiveRecord = $archiveRecords[0] -split "`t"
        if ($archiveRecord.Count -ne 6 -or $archiveRecord[3] -cne $archiveName -or $archiveRecord[4] -notmatch '^[a-f0-9]{64}$' -or $archiveRecord[5] -notmatch '^[0-9]+$') { throw 'Invalid archive manifest entry.' }
        $archivePath = Fetch $archiveName
        if ((Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant() -cne $archiveRecord[4] -or (Get-Item $archivePath).Length -ne [long]$archiveRecord[5]) { throw 'Archive checksum mismatch.' }
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $archive = [IO.Compression.ZipFile]::OpenRead($archivePath)
        try {
            foreach ($binaryRecord in @($record,$cliRecord)) {
                $member = "$archiveRoot/oss-transfer-$($binaryRecord[3]).exe"
                $entries = @($archive.Entries | Where-Object { $_.FullName -ceq $member })
                if ($entries.Count -ne 1) { throw "Archive member must occur once: $member" }
                $entry = $entries[0]
                $kind = ($entry.ExternalAttributes -shr 16) -band 0xF000
                if ($kind -notin @(0,0x8000) -or ($entry.ExternalAttributes -band 0x10) -ne 0 -or $entry.Length -ne [long]$binaryRecord[6]) { throw "Archive member must be a regular file of the expected size: $member" }
                $destination = Join-Path $work $binaryRecord[4]
                $entryStream = $entry.Open()
                try {
                    $targetStream = [IO.File]::Create($destination)
                    try { $entryStream.CopyTo($targetStream) } finally { $targetStream.Dispose() }
                } finally { $entryStream.Dispose() }
            }
        } finally { $archive.Dispose() }
        $candidate = Join-Path $work $filename
        $cliCandidate = Join-Path $work $cliFilename
    } else {
        # Older releases publish individual binaries instead of archive rows.
        $candidate = Fetch $filename
        $cliCandidate = Fetch $cliFilename
    }
    if ((Get-FileHash -LiteralPath $candidate -Algorithm SHA256).Hash.ToLowerInvariant() -cne $record[5] -or (Get-Item $candidate).Length -ne [long]$record[6]) { throw 'Binary checksum mismatch.' }
    if ((Get-FileHash -LiteralPath $cliCandidate -Algorithm SHA256).Hash.ToLowerInvariant() -cne $cliRecord[5] -or (Get-Item $cliCandidate).Length -ne [long]$cliRecord[6]) { throw 'CLI checksum mismatch.' }
    $versionOutput = Invoke-Native $candidate @('--version')
    if (-not $versionOutput.StartsWith("oss-transfer-$Role $version ")) { throw 'Binary version or platform check failed.' }
    $cliVersion = (Invoke-Native $cliCandidate @('--version','--json') | ConvertFrom-Json).version
    if ($cliVersion -cne $version) { throw 'CLI version or platform check failed.' }
    Prepare-MasterPackages
    if ($existing -or $AdoptConfig) {
        $sourceConfig = if ($AdoptConfig) { $AdoptConfig } else { $config }
        Assert-RegularFile $sourceConfig
        $configLines = @(Invoke-Native $candidate @('--config',$sourceConfig,'--check-config'))
        $fields = @{}
        foreach ($line in $configLines) { $pair=$line -split "`t",2; $fields[$pair[0]]=$pair[1] }
        if ($fields.serviceName -ne $ServiceName -or $fields.dataDirectory -ne $DataDir) { throw 'Configured service/data paths differ; use matching installer arguments.' }
        $script:readyFile = $fields.readyFile
        $script:logFile = $fields.logFile
        if ($Role -eq 'agent' -and (Test-Path -LiteralPath (Join-Path $DataDir '.oss-transfer-switching'))) {
            if ($fields['enrollmentPlan'] -ne '1') { throw (Get-InstallText 'Use the current Agent package to recover an interrupted switch.' '上次切换中断，请用新版 Agent 安装包恢复。') }
            Write-Host (Get-InstallText 'Restoring files from an interrupted Agent switch...' '上次切换中断，正在恢复原 Agent 文件…')
            Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
            Invoke-Native $candidate @('--config',$sourceConfig,'--rollback-master-switch') | Out-Null
        }
        Assert-RegularFile $database
        if ((Get-Item -LiteralPath $database).Length -eq 0) { throw 'Existing Go database is empty; refusing to initialize a replacement.' }
        if ($AdoptConfig) {
            $freshConfig = Join-Path $work 'service.json'
            Copy-Item -LiteralPath $sourceConfig -Destination $freshConfig
        }
    } else {
        if ($Role -eq 'agent' -and (-not $MasterUrl -or -not $env:TRANSFER_JOIN_TOKEN)) { throw 'Copy an Agent join command from Nodes > Add node.' }
        $script:readyFile = Join-Path $DataDir 'runtime\ready'
        $script:logFile = Join-Path $DataDir 'logs\service.log'
        $settings = @{ serviceName=$ServiceName; dataDirectory=$DataDir; readyFile=$script:readyFile; logFile=$script:logFile }
        if ($Role -eq 'master') { $settings.listen = $Listen }
        $freshConfig = Join-Path $work 'service.json'
        Write-UTF8 $freshConfig ($settings | ConvertTo-Json)
        Invoke-Native $candidate @('--config',$freshConfig,'--check-config') | Out-Null
    }
    if ((Test-Path (Join-Path $DataDir 'CURRENT')) -or (Test-Path (Join-Path $DataDir 'rocksdb\CURRENT'))) { throw 'RocksDB requires an explicit migration.' }
    $confirmation = if ($recordedVersion) { (Get-InstallText 'Install {0} {1}, replacing {2}? [y/N]' '安装 {0} {1}，替换当前的 {2}？[y/N]') -f $Role,$version,$recordedVersion } else { (Get-InstallText 'Install {0} {1}? [y/N]' '安装 {0} {1}？[y/N]') -f $Role,$version }
    if ($SwitchMaster -and -not ($existing -or $AdoptConfig)) {
        throw (Get-InstallText 'Switching requires an existing Agent.' '未找到需要切换的 Agent。')
    }
    if (($existing -or $AdoptConfig) -and $enrollmentRequested) {
        if ($fields['enrollmentPlan'] -eq '1') {
            $enrollmentPlan = Get-AgentPlan 'check'
            if ($enrollmentPlan -eq 'cancel') { Write-Host (Get-InstallText 'Switch cancelled.' '已取消切换。'); return }
            if ($enrollmentPlan -eq 'current' -and $script:enrollmentOrigin -ceq $MasterUrl -and $existing -and
                $service -and $service.Status -eq 'Running' -and $hadBinary -and $hadCli -and -not $Force -and
                (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash -eq $record[5] -and
                (Get-FileHash -LiteralPath $CliPath -Algorithm SHA256).Hash -eq $cliRecord[5]) {
                Write-Host (Get-InstallText 'Agent already joined this Master.' 'Agent 已加入此 Master。')
                return
            }
        } else {
            $connection = Join-Path $DataDir 'cli-cluster.json'
            if ($SwitchMaster -or ((Test-Path -LiteralPath $connection) -and (Get-Content -LiteralPath $connection -Raw | ConvertFrom-Json).masterUrl -cne $MasterUrl)) {
                throw (Get-InstallText 'This package cannot switch Masters. Update the Master and use its new invitation.' '此安装包不支持切换集群。请先更新 Master，再使用新邀请。')
            }
        }
    }
    if (-not $Yes -and $enrollmentPlan -notin @('switch','inspect') -and (Read-Host $confirmation) -notmatch '^[yY]$') { return }
    if ($existing -or $AdoptConfig -or $hadCli -or $hadCliSidecars -or $hadDataCLIConnections) {
        Prepare-BackupDirectory
        if ($existing -and $enrollmentPlan -notin @('switch','inspect')) { Maintain-Backups 'prune' }
        Test-BackupSpace
    }
    foreach ($path in $directories) { Protect-Directory $path }
    if ($existing) {
        $backup = New-TemporaryBackup
        if ($hadBinary) { Copy-Item -LiteralPath $binary -Destination (Join-Path $backup 'binary.exe') }
        Copy-Item -LiteralPath $config -Destination (Join-Path $backup 'service.json')
        Copy-Item -LiteralPath $metadata -Destination (Join-Path $backup 'install.json')
        $oldService = Service-Record
        if ($oldService) {
            if ($oldService.StartName -ne 'LocalSystem') { throw 'Review the custom service account before upgrading.' }
            Write-UTF8 (Join-Path $backup 'service-record.json') ($oldService | Select-Object PathName,StartMode | ConvertTo-Json)
            $wasRunning = $oldService.State -ne 'Stopped'
        }
        if ($Role -eq 'agent' -and -not $enrollmentRequested) {
            Write-Host (Get-InstallText 'Protecting Agent tasks during the upgrade...' '正在保留 Agent 上的任务进度...')
            # Old Agents and offline Masters may not provide a local grant.
            try {
                Invoke-Native $candidate @('--config',$config,'--upgrade-maintenance','begin','--upgrade-maintenance-file',(Join-Path $work 'agent-maintenance.json')) 2>$null | Out-Null
                $agentMaintenanceStarted = $true
            } catch {
                Write-Warning (Get-InstallText 'Continuing the local upgrade without confirmed protection. Other nodes may take over tasks while this Agent is offline.' '未确认任务保护，继续本地升级。Agent 离线期间，其他节点可能接管任务。') -WarningAction Continue
            }
        }
        $changed = $true
        Write-Host ((Get-InstallText 'Stopping {0}...' '正在停止 {0}...') -f $ServiceName)
        Stop-OwnedService
    } elseif ($AdoptConfig) {
        $backup = New-TemporaryBackup
        Copy-Item -LiteralPath $freshConfig -Destination (Join-Path $backup 'service.json')
        if ($autoAdopt -and $hadBinary) { Copy-Item -LiteralPath $binary -Destination (Join-Path $backup 'binary.exe') }
        if ($autoAdopt -and $service) {
            $oldService = Service-Record
            $wasRunning = $oldService.State -ne 'Stopped'
            $changed = $true
            Stop-OwnedService
        }
    }
    if ($existing -or $AdoptConfig) {
        if ($enrollmentPlan -eq 'inspect') {
            $enrollmentPlan = Get-AgentPlan 'offline'
            if ($enrollmentPlan -eq 'cancel') {
                if ($wasRunning) { Prepare-Start; Start-Service -Name $ServiceName; Wait-Ready }
                $changed = $false
                if ($backup) { Remove-TemporaryBackup -AfterCancellation }
                Write-Host (Get-InstallText 'Switch cancelled.' '已取消切换。')
                return
            }
            if ($enrollmentPlan -ne 'switch') { Test-BackupSpace }
        }
        if ($enrollmentPlan -notin @('switch','pending')) {
            Invoke-Native $candidate @('--config',(Join-Path $backup 'service.json'),'--backup-state',(Join-Path $backup 'database')) | Out-Null
            $hadDatabaseBackup = $true
        }
    }
    if ($hadCli -or $hadCliSidecars -or $hadDataCLIConnections) {
        if (-not $backup) {
            $backup = New-TemporaryBackup
        }
        if ($hadCli) { Copy-Item -LiteralPath $CliPath -Destination (Join-Path $backup 'cli.exe') }
        Backup-CLIConnections
    }
    $changed = $true
    Write-Host ((Get-InstallText 'Installing {0} {1}...' '正在安装 {0} {1}...') -f $Role,$version)
    Copy-Item -LiteralPath $candidate -Destination ($binary+'.new')
    Move-Item -LiteralPath ($binary+'.new') -Destination $binary -Force
    [IO.Directory]::CreateDirectory((Split-Path $CliPath -Parent)) | Out-Null
    Copy-Item -LiteralPath $cliCandidate -Destination ($CliPath+'.new')
    Move-Item -LiteralPath ($CliPath+'.new') -Destination $CliPath -Force
    $cliChanged = $true
    if (-not $existing) { Copy-Item -LiteralPath $freshConfig -Destination $config }
    $installationRecord = @{role=$Role; serviceName=$ServiceName; config=$config; version=$version; cliPath=$CliPath; backupDir=$BackupDir; dataDir=$DataDir}
    if ($InstallDir.Equals((Join-Path $base 'bin'),[StringComparison]::OrdinalIgnoreCase) -and
        $ConfigDir.Equals((Join-Path $base 'config'),[StringComparison]::OrdinalIgnoreCase) -and
        $DataDir.Equals((Join-Path $base 'data'),[StringComparison]::OrdinalIgnoreCase)) {
        $installationRecord.rootDir = $RootDir
    }
    Write-UTF8 $metadata ($installationRecord | ConvertTo-Json)
    if ($enrollmentPlan -eq 'switch') {
        $switchToken = $env:TRANSFER_JOIN_TOKEN
        $env:OSS_TRANSFER_JOIN_TOKEN = $switchToken
        $switchStarted = $true
        Write-Host (Get-InstallText 'Joining the new Master...' '正在加入新集群...')
        $archive = Invoke-Enrollment $candidate @('--config',$config,'--master-url',$MasterUrl,'--switch-master')
        Write-Host ((Get-InstallText 'Previous Agent data: {0}' '原 Agent 数据：{0}') -f $archive)
        foreach ($suffix in @('.cluster.json','.local-auth.json')) {
            if (Test-Path -LiteralPath ($CliPath+$suffix)) { Remove-InstalledFile ($CliPath+$suffix) }
        }
    } elseif ($enrollmentRequested) {
        if ($existing -or $AdoptConfig) { Write-Host (Get-InstallText 'Rejoining this Agent to the cluster...' '正在将本机 Agent 重新加入集群...') }
        $env:OSS_TRANSFER_JOIN_TOKEN = $env:TRANSFER_JOIN_TOKEN
        # Join may have reached the Master even if its response is lost. Keep the
        # new or pending identity if any later installation step needs rollback.
        $enrollmentAttempted = $enrollmentPlan -ne 'current'
        $joinArgs = @('--config',$config,'--master-url',$MasterUrl)
        if ($enrollmentPlan -in @('current','rejoin')) { $joinArgs += @('--reconnect-master',$enrollmentPlan) }
        else { $joinArgs += '--enroll-only' }
        Invoke-Enrollment $binary $joinArgs | Out-Null
        $enrollmentJoined = $true
    }
    Remove-Item Env:TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    $command = '"'+$binary+'" --config "'+$config+'"'
    if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
        $result = Invoke-CimMethod -InputObject (Service-Record) -MethodName Change -Arguments @{PathName=$command}
        if ($result.ReturnValue -ne 0) { throw 'Could not update the service command.' }
    } else { New-Service -Name $ServiceName -BinaryPathName $command -DisplayName "OSS Transfer $Role" -StartupType Automatic | Out-Null }
    Prepare-Start
    Write-Host ((Get-InstallText 'Starting {0}...' '正在启动 {0}...') -f $ServiceName)
    Start-Service -Name $ServiceName
    Wait-Ready
    Publish-MasterPackages
    Finish-AgentMaintenance
    Show-InstallationSummary
    if (-not ($Role -eq 'master' -and $WithAgent)) { Show-InitialCredentials }
    if ($autoAdopt -and (Test-Path -LiteralPath $retainedVersion)) {
        try { Remove-InstalledFile $retainedVersion } catch { Write-Warning "Kept $retainedVersion" }
    }
    $installationSucceeded = $true
} catch {
    $failure = $_
    # Preserve the Win32 cause before rollback deletes a failed first service.
    # Diagnostic access must never replace the original installation exception.
    try {
        $cause = $failure.Exception
        while ($cause) {
            $native = $cause.PSObject.Properties['NativeErrorCode']
            $code = if ($native) { $native.Value } else { $cause.HResult }
            Write-Warning ("Installation error: {0}; code: {1}; {2}" -f $cause.GetType().FullName,$code,$cause.Message)
            $cause = $cause.InnerException
        }
    } catch { Write-Warning 'Could not inspect the original exception.' }
    if ($changed) {
        try {
            $failedService = Service-Record
            if ($failedService) {
                Write-Warning ("Service state: {0}; Windows exit code: {1}; service exit code: {2}" -f $failedService.State,$failedService.ExitCode,$failedService.ServiceSpecificExitCode)
                Write-Warning ("Service account: {0}; command: {1}" -f $failedService.StartName,$failedService.PathName)
            }
        } catch { Write-Warning 'Could not read the failed service record.' }
        Write-Warning (Get-InstallText 'Installation failed; restoring the previous installation.' '安装失败，正在恢复原有安装。')
        try {
            Stop-OwnedService
            if ($switchStarted) {
                $env:OSS_TRANSFER_JOIN_TOKEN = $switchToken
                Invoke-Native $candidate @('--config',$config,'--master-url',$MasterUrl,'--rollback-master-switch') | Out-Null
                Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
                Write-Host (Get-InstallText 'Previous Agent data restored. Generate a fresh command if the invitation was used.' '已恢复原 Agent 数据。邀请已使用时，请从新 Master 重新生成加入指令。')
            }
            if ($cliChanged) {
                if ($hadCli) { Copy-Item -LiteralPath (Join-Path $backup 'cli.exe') -Destination $CliPath -Force }
                else { Remove-Item -LiteralPath $CliPath -Force }
                Restore-CLIConnections
            }
            if ($existing) {
                if ($hadDatabaseBackup -and -not $enrollmentAttempted) { Invoke-Native $candidate @('--config',(Join-Path $backup 'service.json'),'--restore-state',(Join-Path $backup 'database')) | Out-Null }
                if ($hadBinary) { Copy-Item -LiteralPath (Join-Path $backup 'binary.exe') -Destination $binary -Force }
                else { Remove-Item -LiteralPath $binary -Force -ErrorAction SilentlyContinue }
                Copy-Item -LiteralPath (Join-Path $backup 'service.json') -Destination $config -Force
                Copy-Item -LiteralPath (Join-Path $backup 'install.json') -Destination $metadata -Force
                if ($oldService) {
                    $result = Invoke-CimMethod -InputObject (Service-Record) -MethodName Change -Arguments @{PathName=$oldService.PathName}
                    if ($result.ReturnValue -ne 0) { throw 'Could not restore the service command.' }
                } else {
                    $created = Service-Record
                    if ($created) { Invoke-CimMethod -InputObject $created -MethodName Delete | Out-Null }
                }
                if ($wasRunning) {
                    Prepare-Start; Start-Service -Name $ServiceName; Wait-Ready
                    Finish-AgentMaintenance
                }
            } else {
                $created = Service-Record
                if ($created -and -not $oldService) { Invoke-CimMethod -InputObject $created -MethodName Delete | Out-Null }
                if ($AdoptConfig -and $hadDatabaseBackup -and -not $enrollmentAttempted) {
                    Invoke-Native $candidate @('--config',$freshConfig,'--restore-state',(Join-Path $backup 'database')) | Out-Null
                    Write-Warning "Restored the adopted database. Backup: $backup"
                }
                if ($autoAdopt) {
                    Copy-Item -LiteralPath (Join-Path $backup 'service.json') -Destination $config -Force
                    if ($hadBinary) { Copy-Item -LiteralPath (Join-Path $backup 'binary.exe') -Destination $binary -Force }
                    else { Remove-Item -LiteralPath $binary -Force -ErrorAction SilentlyContinue }
                    Remove-Item -LiteralPath $metadata -Force -ErrorAction SilentlyContinue
                    if ($wasRunning -and $hadBinary) { Prepare-Start; Start-Service -Name $ServiceName; Wait-Ready }
                }
                Write-Warning 'Installation failed. Existing files were retained for diagnosis.'
                Write-Warning ('Service log, if created: '+(Join-Path $DataDir 'logs\service.log'))
            }
        } catch { Write-Warning ('Rollback needs attention: '+$_.Exception.Message) }
    }
    # Only a join that never reached the Master is a connection problem.
    $joined = [bool](Get-Variable enrollmentJoined -ValueOnly -ErrorAction SilentlyContinue)
    if ($enrollmentAttempted -and -not $joined) {
        $joinReason = [string](Get-Variable enrollmentOutput -Scope Script -ValueOnly -ErrorAction SilentlyContinue)
        if ($joinReason -match 'HTTP 403') {
            Write-Warning (Get-InstallText 'The Master rejected the invitation: it is invalid, has expired (invitations are valid for 30 minutes) or was already used by another node. Generate a new join command for this host in Nodes > Add node and run it.' 'Master 拒绝了加入凭证：凭证无效、已过期（有效期 30 分钟）或已被其他节点使用。请在“执行节点 → 添加节点”中为这台主机重新生成加入命令后运行。')
        } elseif ($joinReason -match 'HTTP 409') {
            Write-Warning (Get-InstallText 'The Master rejected the join: this node, or another node with the same address, is already registered. A node that is still registered does not need to join again; to rejoin, remove the old node in Nodes first, then generate a new join command.' 'Master 拒绝了加入：此节点或同一地址的其他节点已注册。仍在册的节点无需重新加入；如需重新加入，请先在“执行节点”中移除旧节点，再重新生成加入命令。')
        } elseif ($joinReason -match 'dial tcp|no such host|connection refused|network is unreachable|i/o timeout|deadline exceeded|x509|certificate') {
            Write-Warning (Get-InstallText 'Agent data and enrollment state were retained; do not delete the Agent data. Check the connection to the Master, then run the same command again.' '已保留 Agent 数据和注册状态，不要删除 Agent 数据。请检查与 Master 的连接，然后重新运行同一条命令。')
        } else {
            Write-Warning (Get-InstallText 'Agent data and enrollment state were retained; do not delete the Agent data. Fix the problem above, then run the same command again; it retries with the same identity.' '已保留 Agent 数据和注册状态，不要删除 Agent 数据。请解决上述问题后重新运行同一条命令，将以同一身份重试。')
        }
    } elseif ($enrollmentAttempted) {
        Write-Warning (Get-InstallText 'The Agent joined the cluster; its data and identity were retained, do not delete them. Fix the problem above, then run the same command again.' 'Agent 已加入集群，数据和身份信息已保留，请勿删除。请解决上述问题后重新运行同一条命令。')
    }
    if ($backup) { Write-Warning "Temporary backup retained at $backup" -WarningAction Continue }
    throw $failure
} finally {
    # This finally block is outside the catch that restores the old database.
    Finish-TemporaryBackup
    Remove-Item Env:TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}

if ($installationSucceeded -and $Role -eq 'master' -and $WithAgent) {
    try {
        # The Master keeps running if the optional Agent step fails. Rerunning this
        # command reuses the existing Master and any enrolled Agent identity.
        $localMaster = Read-PublishedMasterOrigin $DataDir
        $agentRoot = Resolve-LocalAgentRoot $RootDir $rootExplicit $InstallDir (Join-Path $env:ProgramFiles 'OSS Transfer\master')
        $agentInstall = Join-Path $agentRoot 'agent\bin'
        $agentConfig = Join-Path $agentRoot 'agent\config\service.json'
        $agentData = Join-Path $agentRoot 'agent\data'
        if (-not $rootExplicit -and $agentRoot.Equals($RootDir,[StringComparison]::OrdinalIgnoreCase) -and -not (Test-Path -LiteralPath (Join-Path $agentInstall 'install.json'))) {
            $legacyAgent = Join-Path $env:ProgramFiles 'OSS Transfer\agent'
            if (Test-Path -LiteralPath (Join-Path $legacyAgent 'install.json')) { $agentInstall = $legacyAgent }
        }
        $agentMetadata = Join-Path $agentInstall 'install.json'
        $agentService = if ($ServiceName -eq 'OSSTransferMaster') { 'OSSTransferAgent' } else { $ServiceName+'-Agent' }
        if (Test-Path -LiteralPath $agentMetadata) {
            Assert-RegularFile $agentMetadata
            $agentRecord = Get-Content -LiteralPath $agentMetadata -Raw | ConvertFrom-Json
            if ($agentRecord.role -ne 'agent') { throw 'Existing local installation is not an Agent.' }
            $agentConfig = $agentRecord.config
            $agentService = $agentRecord.serviceName
        }
        $retainedAgent = Test-Path -LiteralPath $agentConfig
        if ($retainedAgent) {
            Assert-RegularFile $agentConfig
            $agentSettings = Get-Content -LiteralPath $agentConfig -Raw | ConvertFrom-Json
            $agentData = $agentSettings.dataDirectory
            $agentService = $agentSettings.serviceName
            $grantPath = Join-Path $agentData 'cli-local-auth.json'
            try {
                Assert-RegularFile $grantPath
                $grant = Get-Content -LiteralPath $grantPath -Raw | ConvertFrom-Json
                $membership = Get-LocalAgentMembership $localMaster $grant.token
                if (-not $membership.success -or $membership.user.username -notlike 'local:agent:*') { throw 'Agent identity not recognized.' }
            } catch { throw (Get-InstallText 'The existing local Agent could not be verified as a member of this Master. Its data was left unchanged. Run a new join command from Nodes > Add node, or use -WithoutAgent for a standalone Master.' '无法确认本机 Agent 属于此集群，已保留数据。请在“执行节点 → 添加节点”生成新命令并运行。仅安装 Master 请用 -WithoutAgent。') }
        }
        $agentArguments = @{Role='agent'; RootDir=$agentRoot; InstallDir=$agentInstall; ConfigDir=(Split-Path $agentConfig -Parent); DataDir=$agentData; ServiceName=$agentService; MasterUrl=$localMaster; Lang=$Lang; Yes=$true; StartupTimeout=$StartupTimeout}
        $cached = Join-Path $DataDir 'packages'
        if ((Test-Path -LiteralPath (Join-Path $cached "oss-transfer-windows-$arch.zip")) -and (Test-Path -LiteralPath (Join-Path $cached 'manifest.tsv'))) { $agentArguments.PackageDir = $cached }
        elseif ($PackageDir) { $agentArguments.PackageDir = $PackageDir }
        else { $agentArguments.ReleaseUrl = $ReleaseUrl }
        try {
            if (-not $retainedAgent) {
                $savedAuthToken = $env:OSS_TRANSFER_AUTH_TOKEN
                $savedNoProxy = $env:NO_PROXY
                try {
                    Remove-Item Env:OSS_TRANSFER_AUTH_TOKEN -ErrorAction SilentlyContinue
                    $env:NO_PROXY = '*'
                    $invitation = (Invoke-Native $CliPath @('--host',$localMaster,'--json','agent','invite','--label',$env:COMPUTERNAME,'--master-url',$localMaster) | Out-String) | ConvertFrom-Json
                } finally {
                    $env:NO_PROXY = $savedNoProxy
                    if ($savedAuthToken) { $env:OSS_TRANSFER_AUTH_TOKEN = $savedAuthToken }
                }
                if (-not $invitation.success -or -not $invitation.data.inviteToken) { throw 'Could not invite the local Agent.' }
                $env:TRANSFER_JOIN_TOKEN = $invitation.data.inviteToken
            }
            Write-Host (Get-InstallText 'Installing the local Agent...' '正在安装本机 Agent...')
            & $PSCommandPath @agentArguments
            Write-Host (Get-InstallText "`nMaster and local Agent installed successfully." "`nMaster 和本机 Agent 安装成功。") -ForegroundColor Green
        } finally { Remove-Item Env:TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue }
    } finally {
        Show-MasterAccess
        Show-InitialCredentials
    }
}

} finally {
    if (-not $Uninstall) {
        Remove-Item Env:TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
        Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    }
    if ($sourceWork) { Remove-Item -LiteralPath $sourceWork -Recurse -Force -ErrorAction SilentlyContinue }
}
OSS_TRANSFER_EMBEDDED_WINDOWS_INSTALLER
}
# shellcheck disable=SC1111  # Quoted Chinese messages in the manual launcher.
transfer_manual() (
  manual_command="$0 run"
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
)
# END embedded offline assets
# Manual commands run beside the extracted binaries, without sudo, service
# discovery, downloads or the regular installer's prompts.
if [[ "${1:-}" == run ]]; then
  shift
  if [[ -z "${BASH_SOURCE[0]:-}" || "${BASH_SOURCE[0]:-}" != "$0" || ! -f "$0" ]]; then
    echo 'Save install.sh beside the programs first. 请先将 install.sh 保存到程序目录。' >&2
    exit 1
  fi
  transfer_manual "$@"
  exit 0
fi
lang='' role='' method='' version=latest source=auto release_url='' package_dir='' yes=0 upgrade=0 user_service=0 answer=''
install_dir='' data_dir='' cli_path='' service_name='' master_url='' join_url='' files_dir='' image='' port=1685 port_set=0
listen='' adopt_config='' root_dir='' with_agent='' config_dir=''
replace_cli=0 token_stdin=0 switch_master=0 no_deps=0 uninstall=0 install_queue=0 keep_data=0 dry_run=0 force=0
prepared_github=0 quick=0 no_systemd=0 background_action=''
local_package_dir='' package_file='' package_sha='' offline=0
native_args=()
original_args=("$@")
case "${1:-}" in start|stop|restart|status) background_action=$1; shift;; esac
say() { if [[ "$lang" == zh ]]; then printf '%s\n' "$2"; else printf '%s\n' "$1"; fi; }
fail() { printf 'Error: %s\n' "$*" >&2; exit 1; }
usage() {
  cat <<'EOF'
OSS Transfer installer
Usage: bash install.sh [options]
       bash install.sh start|stop|restart|status [--role master|agent] [--root-dir DIR]
       bash install.sh run master|agent start|stop|restart|status|logs|uninstall [options]

Offline: put the platform archive next to install.sh, or use --package FILE.
A disconnected host can reuse a verified local copy. No other installer is needed.
Linux without systemd: background mode, no automatic start after a reboot.
Use bash install.sh start to resume. No package or network is needed.
Manual: save install.sh beside the extracted binaries and use run --help.

  --lang en|zh                   Prompt language (default: asked, or system locale)
  --role master|agent            Node role
  --with-agent / --without-agent Install a local Agent with a native Master
  --root-dir DIR                Keep programs, configuration and data under DIR
  --method native|compose        Native service (default) or Docker Compose
  --version latest|VERSION       Release version (default: latest)
  --source auto|github|jdoss|jdoss-internal  Download source (default: jdoss-internal where JD Cloud's Beijing internal network is reachable, otherwise by public IP location)
  --release-url URL              Fixed release directory or latest
  --offline                      Use local files or verified cache, no downloads
                                 Compose requires Docker and the matching local image
  --package FILE                 Use a local platform .tar.gz (any filename)
  --sha256 HEX                   Check --package against a separately obtained SHA-256
  --package-dir DIR              Local release directory
  --port PORT                    Master port on all interfaces (default: 1685)
  --listen HOST:PORT             Master listener on first install. For Compose
                                 use 127.0.0.1:PORT or [::1]:PORT for local access.
  --join-url URL                 Agent invitation link
  --switch-master                Confirm a new Agent on a different cluster. Old data stays on disk.
                                 Requires a new invitation. --yes alone never switches.
  --master-url URL --token-stdin  Agent enrollment without a link
  --files-dir DIR                Agent Docker bind mount (same path inside)
  --image IMAGE                  Docker image override
  --upgrade                     Discover, back up and upgrade installed native services
  --install-queue               Add the native Master queue component offline
                                without a restart. Automatic on Linux and macOS
                                amd64/arm64. Use --cli-path for a matching CLI.
  --cli-path PATH --replace-cli  CLI location and explicit backup/replacement
  --install-dir DIR --config-dir DIR --data-dir DIR --backup-dir DIR
  --service-name NAME --adopt-config FILE
  --startup-timeout N           Native readiness timeout in seconds (10 to 600)
  --user                        Linux user background process or macOS LaunchAgent
  --no-deps                     Do not install missing Docker dependencies
  --force                       Reinstall the same version, or install a version
                                older than the one that last used the data
  --yes                         Skip routine prompts. Switching clusters still needs confirmation.

Uninstall (lists everything first; nothing is downloaded):
  --uninstall [--role master|agent] [--keep-data] [--dry-run] [--yes]
                                Native services, programs, CLI and (without
                                --keep-data) configuration, data and backups
  --dry-run                     Preview the uninstall without changing anything
  --uninstall --method compose  Docker Compose installation and (without
                                --keep-data) its data directory
EOF
}
while (($#)); do
  case "$1" in
    --help|-h) usage; exit 0;;
    --offline) offline=1; shift;;
    --package|--package-file|--sha256)
      (($# >= 2)) && [[ -n "$2" && "$2" != --* ]] || fail "Missing value: $1"
      if [[ "$1" == --sha256 ]]; then package_sha=$(printf '%s' "$2" | tr A-F a-f)
      else package_file=$2; fi
      shift 2;;
    --lang|--role|--method|--version|--source|--release-url|--package-dir|--port|--join-url|--master-url|--files-dir|--image|--install-dir|--data-dir|--cli-path|--service-name|--listen|--adopt-config|--root-dir|--config-dir)
      (($# >= 2)) && [[ -n "$2" && "$2" != --* ]] || fail "Missing value: $1"
      [[ "$1" != --port ]] || port_set=1
      key=${1#--}; key=${key//-/_}; printf -v "$key" '%s' "$2"; shift 2;;
    --backup-dir|--startup-timeout)
      (($# >= 2)) && [[ -n "$2" && "$2" != --* ]] || fail "Missing value: $1"
      if [[ "$1" == --startup-timeout ]]; then
        [[ "$2" =~ ^[1-9][0-9]{1,2}$ ]] && ((10#$2 <= 600)) || fail '--startup-timeout must be 10 to 600 seconds'
      fi
      native_args+=("$1" "$2"); shift 2;;
    --yes) yes=1; shift;;
    --with-agent|--without-agent)
      value=1; [[ "$1" == --with-agent ]] || value=0
      [[ -z "$with_agent" || "$with_agent" == "$value" ]] || fail 'Choose --with-agent or --without-agent'
      with_agent=$value; shift;;
    --upgrade) upgrade=1; shift;;
    --user) user_service=1; shift;;
    --replace-cli) replace_cli=1; shift;;
    --token-stdin) token_stdin=1; shift;;
    --switch-master) switch_master=1; shift;;
    --no-deps) no_deps=1; shift;;
    --uninstall) uninstall=1; shift;;
    --install-queue) install_queue=1; shift;;
    --dry-run) dry_run=1; shift;;
    --keep-data) keep_data=1; shift;;
    --force) force=1; shift;;
    *) fail "Unknown option: $1";;
  esac
done
[[ -z "$lang" || "$lang" == en || "$lang" == zh ]] || fail '--lang must be en or zh'
[[ -z "$method" || "$method" == native || "$method" == compose ]] || fail 'Invalid deployment method'
[[ -z "$listen" || "$port_set" == 0 ]] || fail "$(say 'Choose --port or --listen.' '--port 和 --listen 只能指定一个。')"
# Bootstrap scripts from the console pass its language this way; older
# installers that predate --lang ignore it.
if [[ -z "$lang" ]]; then case "${OSS_TRANSFER_INSTALL_LANG:-}" in en|zh) lang=$OSS_TRANSFER_INSTALL_LANG;; esac; fi
[[ "$source" == auto || "$source" == github || "$source" == jdoss || "$source" == jdoss-internal ]] || fail '--source must be auto, github, jdoss or jdoss-internal'
version=${version#v}
version_requested=$version
[[ "$version" == latest || "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] || fail 'Invalid version'
os=$(uname -s)
[[ "$os" == Linux || "$os" == Darwin || "$os" == FreeBSD ]] || fail 'Use Install.ps1 on Windows'
if [[ "$os" == Linux && "$method" != compose ]]; then
  # Avoid asking for sudo when a minimal host has no service manager. Keep
  # the same account and root for subsequent control and maintenance calls.
  if [[ -r /proc/1/comm && ! -d /run/systemd/system && $(cat /proc/1/comm) != systemd ]]; then no_systemd=1; fi
  user_root=${HOME:-}/.local/share/oss-transfer
  if [[ $(id -u) != 0 && ( "$no_systemd" == 1 || -f "$user_root/master/bin/background.service" ||
      -f "$user_root/agent/bin/background.service" || -f "${install_dir:-$user_root}/background.service" ) ]]; then
    if [[ -n "$root_dir$install_dir" || ( ! -d /opt/oss-transfer && ! -d /opt/oss-transfer-go ) ||
          -d "$user_root" ]]; then user_service=1; fi
  fi
  if ((user_service)); then
    [[ "${HOME:-}" == /* && "$HOME" != / ]] || fail 'Set HOME to a writable home directory'
    root_dir=${root_dir:-$HOME/.local/share/oss-transfer}
  fi
elif [[ "$os" != Darwin && "$user_service" == 1 ]]; then fail '--user requires Linux background mode or a macOS LaunchAgent'; fi
# Check before asking for sudo: Docker Desktop cannot use the Compose layout.
[[ "$method" != compose || "$os" == Linux ]] || fail "$(say 'Docker Compose installation needs Linux. With Docker Desktop on macOS or Windows, copy the Docker command from Nodes > Add node > Docker instead; it needs no root.' 'Docker Compose 安装仅支持 Linux。在 macOS 或 Windows 的 Docker Desktop 上，请改用“执行节点 → 添加节点 → Docker”中的 Docker 指令，无需 root。')"
if ((user_service == 0)) && [[ $(id -u) != 0 ]]; then
  # A script read from a pipe cannot be started again; ask for sudo in the pipe.
  [[ -f "${BASH_SOURCE[0]:-}" ]] || fail 'Run as root: curl ... | sudo bash (macOS user service: curl ... | bash -s -- --user)'
  command -v sudo >/dev/null || fail "$(say 'Run as root or use --user for a Linux or macOS user installation.' '请使用 root 运行，或在 Linux、macOS 上添加 --user 安装到当前账号。')"
  # Bash before 4.4 treats an empty "${array[@]}" as unset under set -u. sudo
  # resets the environment, so an inherited language is passed explicitly.
  exec sudo bash "${BASH_SOURCE[0]}" ${original_args[@]+"${original_args[@]}"} ${lang:+--lang "$lang"}
fi
prompt() {
  # The reply must not be named "answer": callers read that global after return.
  local name=$1 label=$2 fallback=$3 prompt_reply
  ((interactive)) || fail "$(say 'No interactive terminal. Use --yes with explicit options.' '未检测到交互终端。请指定安装选项并添加 --yes。')"
  printf '%s [%s]: ' "$label" "$fallback" >&2
  if [[ "$name" == join_url ]]; then
    IFS= read -rs prompt_reply </dev/tty || fail "$(say 'No invitation entered.' '未输入邀请链接。')"
    printf '\n' >&2
  else
    IFS= read -r prompt_reply </dev/tty || fail "$(say 'Input ended. Use --yes with explicit options.' '输入已结束。非交互安装请指定选项并添加 --yes。')"
  fi
  printf -v "$name" '%s' "${prompt_reply:-$fallback}"
}
interactive=0
if ((yes == 0)) && { : </dev/tty; } 2>/dev/null; then interactive=1; fi
if [[ -z "$lang" ]]; then
  case "${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}" in zh*) lang=zh;; *) lang=en;; esac
  if ((interactive)); then
    default_lang=1; [[ "$lang" != zh ]] || default_lang=2
    prompt answer 'Language / 语言: 1 English / 2 中文' "$default_lang"
    case "$answer" in 2) lang=zh;; *) lang=en;; esac
  fi
fi
# Environment propagation also works with older release installers that do
# not accept --lang. Keep the system locale unchanged.
export OSS_TRANSFER_INSTALL_LANG=$lang
case "$os" in Linux) platform=linux;; Darwin) platform=darwin;; FreeBSD) platform=freebsd;; esac
case "$(uname -m)" in x86_64|amd64) arch=amd64;; arm64|aarch64) arch=arm64;; armv7l|armv7) arch=armv7;; riscv64) arch=riscv64;; loongarch64|loong64) arch=loong64;; *) arch=unsupported;; esac
((dry_run == 0 || uninstall)) || fail "$(say '--dry-run requires --uninstall' '--dry-run 需与 --uninstall 一起使用')"
((keep_data == 0 || uninstall)) || fail "$(say '--keep-data is used with --uninstall' '--keep-data 需与 --uninstall 一起使用')"
# Uninstall a Docker Compose installation made by this installer: its project
# containers, Compose file and (without --keep-data) its data directory.
uninstall_compose() {
  local roles=master selected directory file data project removed=0 users path found=0
  [[ "$os" == Linux ]] || fail 'Compose installations exist only on Linux'
  command -v docker >/dev/null && docker compose version >/dev/null 2>&1 || fail "$(say 'Docker Compose is required to remove a Compose installation' '卸载 Compose 安装需要 Docker Compose')"
  docker info >/dev/null 2>&1 || fail "$(say 'Start the Docker daemon first; nothing was removed' '请先启动 Docker 服务；未做任何更改')"
  if [[ -n "$role" ]]; then roles=$role; else roles='master agent'; fi
  for selected in $roles; do
    directory=${install_dir:-/opt/oss-transfer-compose/$selected}
    file=$directory/docker-compose.yml
    [[ -f "$file" && ! -L "$file" ]] || continue
    found=1
    transfer_state_path "$directory" || fail "Unsafe Compose directory: $directory"
    # Only a Compose file written by this installer for this role is removed.
    grep -Fqx "    command: ['oss-transfer-$selected', '--data-dir', '/data']" "$file" || fail "$(say "$file was not written by this installer; nothing was removed" "$file 不是安装脚本生成的，未做任何更改")"
    # Act on the project and data directory this installation really uses,
    # not on today's defaults. Files from earlier releases have no project
    # line; Compose labels their containers with the file instead.
    project=$(sed -n 's/^# oss-transfer-project: \([a-z0-9][a-z0-9_-]*\)$/\1/p' "$file" | head -n 1)
    if [[ -z "$project" ]]; then
      project=$(docker ps -a --filter "label=com.docker.compose.project.config_files=$file" --format '{{.Label "com.docker.compose.project"}}' | sort -u)
      [[ "$project" != *$'\n'* ]] || fail "$(say "Several Compose projects use $file: $(printf '%s' "$project" | tr '\n' ' '); nothing was removed" "多个 Compose 项目使用 ${file}：$(printf '%s' "$project" | tr '\n' ' ')；未做任何更改")"
    fi
    project=${project:-${service_name:-oss-transfer-$selected}}
    [[ "$project" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || fail 'Invalid Compose project'
    # Do not stop another service sharing a project name.
    [[ $(sed -nE 's/^  ([a-zA-Z0-9_-]+):[[:space:]]*$/\1/p' "$file") == "$selected" ]] ||
      fail "$(say 'Unexpected Compose services. Nothing was removed.' 'Compose 中有其他服务，未做更改。')"
    [[ -z "$service_name" || "$service_name" == "$project" ]] || fail "$(say "$file belongs to Compose project $project, not $service_name; nothing was removed" "$file 属于 Compose 项目 ${project}，不是 ${service_name}；未做任何更改")"
    data=$(sed -n "s|^      - '\(/[^']*\):/data'\$|\1|p" "$file" | head -n 1)
    data=${data:-${data_dir:-/var/lib/oss-transfer-compose/$selected}}
    [[ -z "$data_dir" || "$data_dir" == "$data" ]] || fail "$(say "$file uses data directory $data, not $data_dir; nothing was removed" "$file 使用的数据目录是 ${data}，不是 ${data_dir}；未做任何更改")"
    for path in "$directory" "$data"; do
      [[ "$path" == /*/* && "$path" != *[$'\n\r\t\047"\\$']* && "$path" != *'/../'* && "$path" != */.. ]] || fail 'Use clean absolute paths'
    done
    transfer_state_path "$data" || fail "Unsafe data directory: $data"
    say "Compose project $project ($selected): $file" "Compose 项目 ${project}（${selected}）：$file"
    if ((keep_data)) || ! transfer_state_owned "$data" "$selected"; then
      say "  Keep data: $data" "  保留数据：$data"
    else
      say "  Remove data: $data (database, key and service files only)" "  删除数据：${data}（仅数据库、密钥和服务文件）"
    fi
    if ((dry_run)); then continue; fi
    if ((yes == 0)); then
      prompt answer "$(say 'Uninstall? y / n' '确认卸载？y / n')" n
      [[ "$answer" == y || "$answer" == Y ]] || { say 'Cancelled; nothing was changed.' '已取消，未做任何更改。'; continue; }
    fi
    docker compose --project-name "$project" --file "$file" down
    # A container that still mounts the data (another project name, or one
    # started by hand) would keep running on deleted files with no Compose
    # file left to stop it.
    users=$(docker ps -a --filter "volume=$data" --format '{{.Names}}' | tr '\n' ' ')
    [[ -z "${users// /}" ]] || fail "$(say "$data is still used by container(s): $users. The Compose file and data were kept; stop and remove those containers, then run the uninstall again." "$data 仍被容器使用：${users}。已保留 Compose 文件和数据；请停止并删除这些容器后重新卸载。")"
    if ((keep_data == 0)) && [[ -d "$data" ]]; then
      if transfer_state_owned "$data" "$selected"; then
        transfer_prune_state "$data" "$selected" || fail "Cannot safely clean $data"
      fi
      [[ ! -d "$data" ]] || say "Kept other files in $data" "已保留 $data 中的其他文件"
    fi
    rm -f -- "$file"
    rmdir -- "$directory" 2>/dev/null || say "Kept (contains other files): $directory" "已保留（目录中还有其他文件）：$directory"
    if [[ "$selected" == agent && "$keep_data" == 1 && -f "$data/agent.db" ]]; then
      say "To reuse this Agent, reinstall with the same data directory and no invitation." "沿用节点身份时，重装请指定原数据目录，无需加入凭证。"
    fi
    removed=1
  done
  if ((dry_run && found)); then
    say 'Dry run. Nothing changed.' '仅预览，未做更改。'
  elif ((removed == 0 && found)); then
    return 0
  elif ((removed == 0)); then
    say 'No Docker Compose installation made by this installer was found; nothing to uninstall.' '未找到由安装脚本创建的 Docker Compose 安装，无需卸载。'
  else
    say 'Docker Compose installation removed. The Docker image is kept; remove it with docker image rm if it is no longer needed.' 'Docker Compose 安装已卸载。Docker 镜像已保留，如不再需要可用 docker image rm 删除。'
  fi
}
# Both maintenance operations work with a piped copy of this script alone.
run_embedded_native() (
  local field value
  local -a args=("$@" --lang "$lang")
  for field in role root_dir install_dir service_name cli_path; do
    value=${!field}
    [[ -z "$value" ]] || args+=("--${field//_/-}" "$value")
  done
  ((keep_data == 0)) || args+=(--keep-data)
  ((dry_run == 0)) || args+=(--dry-run)
  ((yes == 0)) || args+=(--yes)
  ((user_service == 0)) || args+=(--user)
  maintenance_stage=$(mktemp -d "${TMPDIR:-/tmp}/oss-transfer-maintenance.XXXXXX")
  trap 'rm -rf -- "$maintenance_stage"' EXIT
  transfer_embedded_native_installer > "$maintenance_stage/native-install.sh"
  bash "$maintenance_stage/native-install.sh" "${args[@]}"
)
run_install_queue() {
  [[ "${role:-master}" == master && "${method:-native}" == native && "$version" == latest && "$source" == auto && "$port" == 1685 &&
     -z "$package_dir$release_url$join_url$master_url$files_dir$image$listen$adopt_config$config_dir$data_dir$with_agent" ]] &&
    ((uninstall == 0 && upgrade == 0 && force == 0 && no_deps == 0 && replace_cli == 0 && token_stdin == 0 && ${#native_args[@]} == 0)) ||
    fail "$(say 'Use --install-queue separately on a native Master.' '请在原生 Master 上单独使用 --install-queue。')"
  run_embedded_native --install-queue
  exit 0
}
run_uninstall() {
  local selected
  [[ -z "$role" || "$role" == master || "$role" == agent ]] || fail 'Role must be master or agent'
  [[ -z "$package_dir$release_url$join_url$master_url$files_dir$image$cli_path$listen$adopt_config$config_dir$with_agent" &&
     "$version" == latest && "$source" == auto && "$port" == 1685 ]] &&
    ((upgrade == 0 && force == 0 && no_deps == 0 && replace_cli == 0 && token_stdin == 0 && ${#native_args[@]} == 0)) ||
    fail "$(say 'Do not combine --uninstall with installation options.' '--uninstall 不能与安装选项一起使用。')"
  if [[ "$method" == compose ]]; then
    [[ -z "$root_dir" ]] || fail '--uninstall --method compose uses --install-dir, not --root-dir'
    [[ -n "$role" || -z "$install_dir$data_dir$service_name" ]] || fail 'Use --role with a custom Compose installation'
  else
    [[ -z "$data_dir" ]] || fail '--uninstall reads the recorded data directory. Select the installation with --root-dir or --install-dir.'
  fi
  # Nothing is downloaded: the native uninstaller is embedded in this file.
  if [[ "$method" == compose ]]; then uninstall_compose; exit 0; fi
  [[ -z "$method" || "$method" == native ]] || fail 'Invalid deployment method'
  run_embedded_native --uninstall
  for selected in master agent; do
    if [[ -f "/opt/oss-transfer-compose/$selected/docker-compose.yml" ]]; then
      say "A Docker Compose $selected installation also exists; remove it with --uninstall --method compose." "此主机还有 Docker Compose 方式安装的 ${selected}，可使用 --uninstall --method compose 卸载。"
    fi
  done
  exit 0
}
uninstall_menu() {
  if [[ -z "$method" && "$os" == Linux && -z "$root_dir" ]]; then
    prompt answer "$(say 'Deployment: 1 Native / 2 Docker Compose' '部署方式：1 原生服务 / 2 Docker Compose')" 1
    case "$answer" in 1) method=native;; 2) method=compose;; *) fail 'Choose 1 or 2';; esac
  fi
  prompt answer "$(say 'Uninstall: 1 Master / 2 Agent / 3 Both' '卸载范围：1 主节点 / 2 执行节点 / 3 两者')" 2
  case "$answer" in 1) role=master;; 2) role=agent;; 3) role='';; *) fail 'Choose 1, 2 or 3';; esac
  prompt answer "$(say '1 Keep data and keys / 2 Delete local state and keys' '1 保留数据和密钥 / 2 清除本机数据和密钥')" 1
  case "$answer" in 1) keep_data=1;; 2) keep_data=0;; *) fail 'Choose 1 or 2';; esac
  run_uninstall
}
run_background_action() {
  [[ "$os" == Linux && "${method:-native}" == native && "$version" == latest && "$source" == auto && "$port" == 1685 &&
     -z "$package_dir$package_file$package_sha$release_url$join_url$master_url$files_dir$image$listen$adopt_config$config_dir$data_dir$with_agent$cli_path" ]] &&
    ((install_queue == 0 && uninstall == 0 && upgrade == 0 && force == 0 && no_deps == 0 && replace_cli == 0 && token_stdin == 0 && ${#native_args[@]} == 0)) ||
    fail "$(say 'Use start, stop, restart or status separately for Linux background installations.' '启动、停止、重启和状态查询仅用于 Linux 后台安装，请单独执行。')"
  run_embedded_native --background-action "$1"
  exit 0
}
if ((switch_master)); then
  [[ -z "$background_action" && ( -n "$join_url" || ( -n "$master_url" && ( "$token_stdin" == 1 || -n "${TRANSFER_JOIN_TOKEN:-}" ) ) ) ]] &&
    ((upgrade == 0 && force == 0 && uninstall == 0 && install_queue == 0)) ||
    fail "$(say 'Use --switch-master only with a new Agent invitation, without --upgrade or --force.' '请使用新 Agent 邀请切换集群，去掉 --upgrade 和 --force。')"
fi
if [[ -n "$background_action" ]]; then run_background_action "$background_action"; fi
if [[ -n "$package_file$package_sha" ]] && ((install_queue || uninstall)); then
  fail "$(say 'Package options are for installation and upgrade only.' '安装包参数仅用于安装和升级。')"
fi
if ((install_queue)); then run_install_queue; fi
if ((uninstall)); then run_uninstall; fi
if [[ -n "$join_url$master_url" || "$token_stdin" == 1 ]]; then
  role=${role:-agent}
  [[ "$role" == agent ]] || fail "$(say 'Join options are for Agents only.' '加入集群参数仅用于 Agent。')"
  [[ -z "$join_url" || ( -z "$master_url" && "$token_stdin" == 0 ) ]] || fail "$(say 'Use --join-url or --master-url with --token-stdin.' '请使用 --join-url，或使用 --master-url 配合 --token-stdin。')"
  [[ -n "$master_url" || "$token_stdin" == 0 ]] || fail '--token-stdin requires --master-url'
  # Existing Agent upgrade commands can repeat --master-url as a hint.
  [[ "$upgrade" == 0 || "$method" == compose || ( -z "$join_url${TRANSFER_JOIN_TOKEN:-}" && "$token_stdin" == 0 ) ]] || fail "$(say 'To rejoin an Agent, install it with a new invitation without --upgrade.' '重新加入集群时请使用新邀请，去掉 --upgrade。')"
fi
if ((upgrade)) && [[ -n "$adopt_config" || "$replace_cli" == 1 ]]; then
  fail "$(say 'Use --adopt-config and --replace-cli during installation, without --upgrade.' '接管配置或替换 CLI 时请使用安装命令，去掉 --upgrade。')"
fi
# A file or directory supplied by the operator always takes precedence over
# directory discovery. Never silently replace a rejected input with a download.
if [[ -n "$package_sha" ]]; then
  [[ -n "$package_file" && "$package_sha" =~ ^[a-f0-9]{64}$ ]] || fail "$(say 'Use --sha256 with --package FILE and a 64-character SHA-256.' '请用 --package 指定文件，--sha256 填写 64 位 SHA-256。')"
fi
if [[ -n "$package_file$package_dir" ]] || ((offline)); then
  [[ -z "$release_url" && "$source" == auto ]] || fail "$(say 'Do not combine local packages with --source or --release-url.' '使用本地安装包时，请勿指定在线下载源。')"
  if [[ "$method" == compose ]]; then
    ((offline)) || fail "$(say 'Use --offline to match a local Docker image to a release.' '使用本地发布文件核对 Docker 镜像时请添加 --offline。')"
    no_deps=1
  fi
  [[ -z "$package_file" || -z "$package_dir" ]] || fail "$(say 'Choose --package or --package-dir.' '--package 和 --package-dir 只能指定一个。')"
  if [[ -n "$package_file$package_dir" && -z "$method" ]]; then method=native; fi
fi
if [[ -z "$release_url$package_file$package_dir" && "$source" == auto ]] && local_package_dir=$(transfer_local_package_dir "${BASH_SOURCE[0]:-}" "$platform" "$arch"); then
  printf '%s: %s\n' "$(say 'Using local release files (offline)' '使用本地安装包目录（离线）')" "$local_package_dir"
else
  local_package_dir=''
fi
default_install_dir() {
  if [[ -n "$root_dir" ]]; then printf '%s/%s/bin\n' "$root_dir" "$1"
  elif [[ "$os" == Linux ]]; then printf '/opt/oss-transfer/%s/bin\n' "$1"
  elif [[ "$os" == FreeBSD ]]; then printf '/usr/local/lib/oss-transfer/%s/bin\n' "$1"
  elif ((user_service)); then printf '%s\n' "$HOME/Library/Application Support/OSS Transfer/$1/bin"
  else printf '/Library/Application Support/OSS Transfer/%s/bin\n' "$1"; fi
}
existing_install_dir() {
  local directory legacy
  directory=$(default_install_dir "$1")
  legacy=${directory%/bin}
  if [[ -f "$directory/install.tsv" && ! -L "$directory/install.tsv" ]]; then
    printf '%s\n' "$directory"
  elif [[ -f "$legacy/install.tsv" && ! -L "$legacy/install.tsv" ]]; then
    # Older binaries lived directly in the role directory. This is still
    # inside the selected root and must receive the same identity checks.
    printf '%s\n' "$legacy"
  elif [[ -z "$root_dir" && "$os" == Linux && -f "/opt/oss-transfer/$1/install.tsv" && ! -L "/opt/oss-transfer/$1/install.tsv" ]]; then
    printf '/opt/oss-transfer/%s\n' "$1"
  elif [[ -z "$root_dir" && "$os" != Linux && -f "/usr/local/lib/oss-transfer/$1/install.tsv" && ! -L "/usr/local/lib/oss-transfer/$1/install.tsv" ]]; then
    printf '/usr/local/lib/oss-transfer/%s\n' "$1"
  elif [[ -z "$root_dir" && "$os" == Linux && -f "/opt/oss-transfer-go/$1/install.tsv" && ! -L "/opt/oss-transfer-go/$1/install.tsv" ]]; then
    printf '/opt/oss-transfer-go/%s\n' "$1"
  fi
}
retained_role_config() {
  local selected=$1 directory candidate
  if [[ -n "${config_dir:-}" ]]; then
    [[ ! -f "$config_dir/service.json" || -L "$config_dir/service.json" ]] || printf '%s\n' "$config_dir/service.json"
    return 0
  fi
  directory=${install_dir:-$(existing_install_dir "$selected")}
  if [[ -n "$directory" && -f "$directory/install.tsv" && ! -L "$directory/install.tsv" ]]; then
    candidate=$(awk -F '\t' '$1=="config"{print $2}' "$directory/install.tsv")
    [[ ! -f "$candidate" || -L "$candidate" ]] || printf '%s\n' "$candidate"
    return 0
  fi
  candidate=$(dirname "$(default_install_dir "$selected")")/config/service.json
  if [[ -f "$candidate" && ! -L "$candidate" ]]; then printf '%s\n' "$candidate"; return; fi
  if [[ -z "${root_dir:-}" && -z "${install_dir:-}" ]]; then
    case "$os" in Linux) candidate=/etc/oss-transfer/$selected/service.json;; FreeBSD) candidate=/usr/local/etc/oss-transfer/$selected/service.json;; *) candidate=/Library/Application\ Support/OSS\ Transfer/$selected/config/service.json;; esac
    [[ ! -f "$candidate" || -L "$candidate" ]] || printf '%s\n' "$candidate"
  fi
}
# The release that last used a role's installation or kept data: its
# installation record, or the marker an uninstall with --keep-data leaves
# beside the configuration. Empty when unknown.
recorded_version() {
  local selected=$1 directory config value=
  if [[ "$selected" == "$role" && -n "$install_dir" ]]; then directory=$install_dir; else directory=$(existing_install_dir "$selected"); fi
  if [[ -n "$directory" && -f "$directory/install.tsv" && ! -L "$directory/install.tsv" ]]; then
    value=$(awk -F '\t' '$1=="version"{print $2}' "$directory/install.tsv")
  else
    config=$(if [[ "$selected" != "$role" ]]; then install_dir='' config_dir=''; fi; retained_role_config "$selected")
    if [[ -n "$config" && -f "${config%/*}/installed-version" && ! -L "${config%/*}/installed-version" ]]; then value=$(head -n 1 "${config%/*}/installed-version"); fi
  fi
  [[ ! "$value" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] || printf '%s\n' "$value"
}
# Rerunning the same one-line command offers to upgrade what is already installed.
if ((interactive && upgrade == 0)) && [[ -z "$role$method$package_dir$release_url$adopt_config" ]]; then
  installed='' background_found=0
  for candidate in master agent; do
    found=$(existing_install_dir "$candidate")
    [[ -n "$found" ]] || continue
    installed+=" $candidate"
    if [[ "$os" == Linux && -f "$found/background.service" ]]; then background_found=1; fi
  done
  if [[ -n "$installed" ]]; then
    roles=${installed# }
    roles=${roles/master/Master}
    roles=${roles/agent/Agent}
    say "Installed: ${roles/ /, }" "已安装：${roles/ /、}" >&2
    if ((background_found)); then
      run_embedded_native --background-action status
      prompt answer "$(say '1 Start / 2 Stop / 3 Restart / 4 More' '1 启动 / 2 停止 / 3 重启 / 4 更多')" 1
      case "$answer" in
        1) run_background_action start;;
        2) run_background_action stop;;
        3) run_background_action restart;;
        4) method=native;;
        *) fail "$(say 'Invalid selection.' '选项无效。')";;
      esac
    fi
    choices=$(say '1 Upgrade / 2 Install another role / 3 Uninstall' '1 升级 / 2 安装其他角色 / 3 卸载')
    offer_queue=0
    if [[ "$installed" == *master* && "$platform" != freebsd && ( "$arch" == amd64 || "$arch" == arm64 ) ]]; then
      choices+=$(say ' / 4 Install queue component' ' / 4 补装队列组件')
      offer_queue=1
    fi
    offer_join=0
    if [[ "$installed" == *agent* ]]; then
      offer_join=$((4+offer_queue))
      choices+=$(say " / $offer_join Rejoin or switch Master" " / $offer_join 重新加入或切换集群")
    fi
    prompt answer "$choices" 1
    case "$answer" in
      1) upgrade=1;;
      2) :;;
      3) uninstall_menu;;
      4|5)
        if [[ "$answer" == "$offer_join" ]]; then
          role=agent; method=native
          prompt join_url "$(say 'Paste the Agent invitation link (hidden)' '粘贴 Agent 邀请链接（输入不显示）')" ''
          [[ -n "$join_url" ]] || fail "$(say 'No invitation entered.' '未输入邀请链接。')"
        elif [[ "$answer" == 4 && "$offer_queue" == 1 ]]; then run_install_queue
        else fail "$(say 'Invalid selection.' '选项无效。')"; fi;;
      *) fail "$(say 'Invalid selection.' '选项无效。')";;
    esac
    if [[ "$upgrade" == 1 && "$installed" == *master* && "$installed" != *agent* && -z "$with_agent" ]]; then
      prompt answer "$(say 'Also install a local Agent? y / n' '同时补装本机 Agent？y / n')" y
      case "$answer" in y|Y) with_agent=1; role=master;; n|N) with_agent=0;; *) fail 'Choose y or n';; esac
    fi
  fi
fi
# A first install needs only a role and a confirmation. Keep all custom
# deployment, listener and single-role choices available in the same menu.
if ((interactive && upgrade == 0)) && [[ -z "$role$method$with_agent$adopt_config$join_url$master_url$release_url$listen" ]]; then
  prompt answer "$(say '1 Master + local Agent / 2 Join a Master / 3 Customize / 4 Uninstall' '1 Master + 本机 Agent / 2 加入已有集群 / 3 自定义安装 / 4 卸载')" 1
  case "$answer" in
    1) role=master; method=native; with_agent=1; quick=1;;
    2) role=agent; method=native;;
    3) :;;
    4) uninstall_menu;;
    *) fail "$(say 'Invalid selection.' '选项无效。')";;
  esac
fi
# Generated Agent commands and local package installs already chose native mode.
if [[ -z "$method" && ( -n "$release_url" || -n "$package_dir" || -n "$local_package_dir" || "$upgrade" == 1 || "$offline" == 1 ) ]]; then method=native; fi
if ((yes == 0)); then
  if [[ -z "$role" && "$upgrade" == 0 ]]; then
    if [[ -z "$package_dir$release_url$adopt_config$join_url$master_url" ]]; then
      prompt role "$(say '1 Master / 2 Agent / 3 Uninstall' '1 安装主节点 / 2 安装执行节点 / 3 卸载')" 1
      if [[ "$role" == 3 ]]; then role=''; uninstall_menu; fi
    else
      prompt role "$(say 'Role: 1 Master / 2 Agent' '节点类型：1 主节点 / 2 执行节点')" 1
    fi
    case "$role" in 1) role=master;; 2) role=agent;; esac
  fi
  if [[ -z "$method" ]]; then
    if [[ "$os" != Linux || "$user_service" == 1 ]]; then method=native; else
      prompt method "$(say 'Deployment: 1 Native (recommended) / 2 Docker Compose' '部署方式：1 原生服务（推荐） / 2 Docker Compose')" 1
      case "$method" in 1) method=native;; 2) method=compose;; esac
    fi
  fi
fi
method=${method:-native}
if [[ "$upgrade" == 0 || "$method" == compose ]]; then role=${role:-master}; fi
if [[ "$with_agent" == 1 && -z "$role" && "$upgrade" == 1 ]]; then role=master; fi
[[ -z "$role" || "$role" == master || "$role" == agent ]] || fail 'Invalid role'
[[ "$method" == native || "$method" == compose ]] || fail 'Invalid deployment method'
if [[ "$role" == agent && ( "$port_set" == 1 || -n "$listen" ) ]]; then
  fail "$(say '--port and --listen are for a Master only.' '--port 和 --listen 仅用于 Master。')"
fi
if [[ "$method" == native && -n "$image$files_dir" ]]; then
  fail "$(say '--image and --files-dir require --method compose.' '--image 和 --files-dir 仅用于 Docker Compose。')"
fi
compose_host=''
if [[ "$method" == compose ]]; then
  [[ -z "$root_dir$config_dir" ]] || fail "$(say 'For Compose, use --install-dir and --data-dir.' 'Compose 请用 --install-dir 和 --data-dir 指定目录。')"
  [[ ${#native_args[@]} == 0 && -z "$adopt_config$cli_path" && "$replace_cli" == 0 ]] ||
    fail "$(say 'Native configuration/package options cannot be used with Compose' 'Docker Compose 不支持原生安装配置。')"
fi
if [[ "$with_agent" == 1 && ( "$role" != master || "$method" != native ) ]]; then
  fail '--with-agent requires a native Master installation'
fi
if [[ "$role" == master && "$method" == native && "$upgrade" == 0 && -z "$with_agent" ]]; then
  with_agent=1
  if ((yes == 0)); then
    prompt answer "$(say 'Install a local Agent to transfer files on this machine? y / n' '同时安装本机 Agent，让这台机器参与传输？y / n')" y
    case "$answer" in y|Y) with_agent=1;; n|N) with_agent=0;; *) fail 'Choose y or n';; esac
  fi
fi
with_agent=${with_agent:-0}
if ((yes == 0 && quick == 0)) && [[ "$role" == master && -z "$listen" && "$upgrade" == 0 && -z "$adopt_config" ]]; then
  prompt answer "$(say 'Master port (all interfaces) or 127.0.0.1:PORT (local only)' '主节点端口（所有网卡），仅本机请填 127.0.0.1:端口')" "$port"
  case "${answer%:*}" in
    127.0.0.1|'[::1]') listen=$answer; port=${answer##*:};;
    *) port=$answer;;
  esac
fi
# Restrict only the host publication. Other containers on the same
# Compose network must still be able to reach master:1685.
if [[ "$method" == compose && -n "$listen" ]]; then
  compose_host=${listen%:*}
  case "$compose_host" in
    127.0.0.1|'[::1]') port=${listen##*:};;
    *) fail "$(say 'For Compose use --listen 127.0.0.1:PORT or --listen [::1]:PORT for local access, or --port PORT for all interfaces.' 'Compose 仅本机访问请用 --listen 127.0.0.1:端口 或 --listen [::1]:端口。监听所有网卡请用 --port 端口。')";;
  esac
fi
if [[ ! "$port" =~ ^[0-9]{1,5}$ ]] || ((10#$port < 1 || 10#$port > 65535)); then fail 'Invalid port'; fi
[[ -z "$package_dir" || -z "$release_url" ]] || fail 'Choose --package-dir or --release-url'
transfer_require_tools awk dirname mktemp wc
if [[ -n "$package_dir$package_file$local_package_dir" ]]; then transfer_require_tools cp; fi
if [[ "$method" == native ]]; then transfer_require_tools tr tee; fi
valid_master_origin() {
  local host port address
  [[ "$1" =~ ^https?://(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9.-]+)(:([0-9]{1,5}))?/?$ ]] || return 1
  host=${BASH_REMATCH[1]}; port=${BASH_REMATCH[3]}
  [[ -z "$port" ]] || ((10#$port >= 1 && 10#$port <= 65535)) || return 1
  if [[ "$host" == \[* ]]; then
    address=${host:1:${#host}-2}
    # Check bracketed IPv6 without requiring Python, DNS, or a live connection.
    # An embedded IPv4 address counts as the last two 16-bit groups.
    LC_ALL=C awk -v address="$address" 'BEGIN {
      if (index(address, ".")) {
        ipv4=address; sub(/^.*:/, "", ipv4)
        if (split(ipv4, octets, "\\.")!=4) exit 1
        for (i=1;i<=4;i++) if (octets[i] !~ /^[0-9]+$/ || length(octets[i])>3 || octets[i]+0>255) exit 1
        sub(/[^:]*$/, "0:0", address)
      }
      compressed=split(address, halves, "::")
      if (compressed>2) exit 1
      groups=0
      for (i=1;i<=compressed;i++) {
        if (halves[i]=="") { if (compressed==1) exit 1; continue }
        count=split(halves[i], pieces, ":")
        for (j=1;j<=count;j++) if (pieces[j] !~ /^[0-9A-Fa-f]+$/ || length(pieces[j])>4) exit 1
        groups+=count
      }
      exit !((compressed==1 && groups==8) || (compressed==2 && groups<8))
    }' || return 1
  fi
}
enrollment_input() {
  local join_master join_token query
  if [[ "$role" == agent && "$upgrade" == 0 && -z "$adopt_config" && -z "$master_url" && -z "$join_url" && "$yes" == 0 ]] && [[ -z $(retained_role_config agent) ]]; then
    prompt join_url "$(say 'Agent invitation link from the console (hidden)' '粘贴 Agent 邀请链接（输入不显示）')" ''
    [[ -n "$join_url" ]] || fail "$(say 'No invitation entered.' '未输入邀请链接。')"
  fi
  if [[ -n "$join_url" ]]; then
    if [[ "$join_url" == *\?* ]]; then
      query=${join_url#*\?}
      [[ "$query" =~ ^(lang|platform|method|source)=[a-zA-Z0-9_-]+(\&(lang|platform|method|source)=[a-zA-Z0-9_-]+)*$ ]] ||
        fail "$(say 'Paste the invitation link from Nodes → Add node.' '请粘贴“执行节点 → 添加节点”中的邀请链接。')"
      join_url=${join_url%%\?*}
    fi
    [[ "$role" == agent && "$join_url" =~ ^(.+)/api/agents/bootstrap/([A-Za-z0-9_-]+)$ ]] || fail "$(say 'Paste the invitation link from Nodes → Add node.' '请粘贴“执行节点 → 添加节点”中的邀请链接。')"
    join_master=${BASH_REMATCH[1]}; join_token=${BASH_REMATCH[2]}
    [[ "$join_master" != */ ]] && valid_master_origin "$join_master" || fail 'Use the Agent invitation link from the console'
    master_url=$join_master; TRANSFER_JOIN_TOKEN=$join_token; export TRANSFER_JOIN_TOKEN
  fi
}
# A joining Agent may fetch packages from the exact Master that issued its
# invitation. Other remote HTTP mirrors are still rejected.
valid_release_url() {
  local origin=$master_url suffix
  if [[ -n "$join_url" && "$join_url" =~ ^(.+)/api/agents/bootstrap/([A-Za-z0-9_-]+)$ ]]; then origin=${BASH_REMATCH[1]}; fi
  if [[ "$role" == agent && -n "$origin" ]] && valid_master_origin "$origin"; then
    origin=${origin%/}
    suffix=${release_url#"$origin"}
    [[ "$release_url" == "$origin"* && "$suffix" =~ ^/api/agents/bootstrap/[A-Za-z0-9_-]+/files$ ]] && return 0
  fi
  [[ "$release_url" =~ ^https://[A-Za-z0-9.-]+(:[0-9]+)?/[A-Za-z0-9._~/-]+$ || "$release_url" =~ ^http://(127\.0\.0\.1|localhost)(:[0-9]+)?/[A-Za-z0-9._~/-]+$ ]]
}
if [[ -n "${release_url:-}" ]]; then
  release_url=$(transfer_release_url "$release_url")
  valid_release_url || fail 'Release URL must use HTTPS or the inviting Master'
fi
stage=$(mktemp -d "${TMPDIR:-/tmp}/oss-transfer-setup.XXXXXX")
cleanup() {
  local status=$?
  if ((status != 0 && with_agent)) && [[ -f "$stage/native-install.log" ]]; then
    # A failed Agent install must not hide credentials for the ready Master.
    print_master_access || true
  fi
  if ((status != 0 && (compose_switched || compose_restart))); then
    if ! compose_restore_agent; then say 'Check the Agent before restarting it. Files retained.' '请先核对 Agent 状态再重启，已保留文件。' >&2; fi
  fi
  if ((status != 0 && compose_rollback)); then rollback_compose || true; fi
  rm -rf -- "$stage"
  unset TRANSFER_JOIN_TOKEN OSS_TRANSFER_JOIN_TOKEN join_url
}
compose_rollback=0 created_install_dir=0 created_data_dir=0 reuse_data=0 compose=()
compose_restart=0 compose_switched=0 compose_action='' compose_agent_id='' compose_invitation='' compose_probe=()
# A failed Compose installation removes what this run created (containers,
# network, Compose file and data directory), so the same command can be rerun.
rollback_compose() {
  local path
  compose_rollback=0
  if ((${#compose[@]})) && [[ -f "$install_dir/docker-compose.yml" ]]; then
    "${compose[@]}" down --remove-orphans >/dev/null 2>&1 || true
  fi
  for path in "$data_dir" "$install_dir"; do
    [[ -n "$path" && "$path" == /* && "$path" != / && -d "$path" ]] || continue
    # Reused data from an earlier installation is never removed.
    [[ "$path" != "$data_dir" ]] || ((reuse_data == 0)) || continue
    if { [[ "$path" == "$data_dir" ]] && ((created_data_dir)); } || { [[ "$path" == "$install_dir" ]] && ((created_install_dir)); }; then
      rm -rf -- "$path"
    else
      # The directory existed and was empty before this run.
      find "$path" -mindepth 1 -delete 2>/dev/null || true
    fi
  done
  say 'Removed the containers, network and files created by this attempt. Fix the problem above and run the same command again.' '已清理本次创建的容器、网络和文件。请解决上述问题后重新运行同一条命令。' >&2
}
trap cleanup EXIT
# Native installers (this release and later) report into this file whether
# each run changed anything; older ones ignore it.
: > "$stage/install-result"
export OSS_TRANSFER_INSTALL_RESULT=$stage/install-result
nothing_changed() {
  [[ -s "$stage/install-result" ]] && ! grep -qv $'^unchanged\t' "$stage/install-result"
}
print_nothing_changed() {
  printf '\n=== %s ===\n' "$(say 'Nothing changed' '无需更改')"
}
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | awk '{print $1}'; elif [[ -x /sbin/sha256 ]]; then /sbin/sha256 -q "$1"; else shasum -a 256 "$1" | awk '{print $1}'; fi; }
metadata_field() { awk -F '\t' -v key="$2" '$1==key {print $2}' "$1"; }
native_output() {
  if ((with_agent)); then
    # Keep the Master's access details together at the very end of a combined
    # install. tee has already saved this run's output in the private stage.
    sed -E '/^(Web UI|访问地址|Initial administrator|初始管理员|Initial password|初始密码|Setup token|初始化密钥): /d'
  else
    cat
  fi
}
print_master_access() {
  local address password token
  address=$(sed -nE 's/^(Web UI|访问地址): (https?:\/\/[^[:space:]]+)$/\2/p' "$stage/native-install.log" | tail -n 1)
  password=$(sed -nE 's/^(Initial password|初始密码): ([A-Za-z0-9_-]+)$/\2/p' "$stage/native-install.log" | tail -n 1)
  token=$(sed -nE 's/^(Setup token|初始化密钥): ([A-Za-z0-9_-]+)$/\2/p' "$stage/native-install.log" | tail -n 1)
  [[ -z "$address" ]] || printf '%s: %s\n' "$(say 'Web UI' '访问地址')" "$address"
  if [[ -n "$password" ]]; then
    printf '%s: admin\n%s: %s\n' "$(say 'Initial administrator' '初始管理员')" "$(say 'Initial password' '初始密码')" "$password"
  elif [[ -n "$token" ]]; then
    printf '%s: %s\n' "$(say 'Setup token' '初始化密钥')" "$token"
  fi
}
verify_local_agent_cluster() {
  local origin=$1 config=$2 directory token status
  directory=$(sed -nE 's/.*"dataDirectory"[[:space:]]*:[[:space:]]*"([^"\\]*)".*/\1/p' "$config")
  [[ "$directory" == /* && -f "$directory/cli-local-auth.json" && ! -L "$directory/cli-local-auth.json" ]] ||
    fail "$(say 'Existing Agent identity could not be verified. Data retained. Run a new join command from Nodes > Add node or use --without-agent for a standalone Master.' '无法核对原 Agent 身份，已保留数据。请在“执行节点 → 添加节点”生成新命令并运行。仅安装 Master 请用 --without-agent。')"
  token=$(sed -nE 's/.*"token"[[:space:]]*:[[:space:]]*"([A-Za-z0-9_.-]+)".*/\1/p' "$directory/cli-local-auth.json")
  [[ "$token" == otcli1.* && "$token" != *$'\n'* ]] || fail 'Existing Agent credential is invalid; its data has been kept'
  # A retained Agent must belong to this Master. This also accepts an existing
  # identity using a private IP instead of the local Master's loopback origin.
  # The origin is often http://[::1]:PORT; curl 7.29 would glob its brackets.
  if command -v curl >/dev/null; then
    # This is the Master on this host. Keep its local credential off the
    # proxy, ignore curlrc redirects, and require a real identity response.
    status=$(printf 'header = "Authorization: Bearer %s"\n' "$token" |
      curl -q --noproxy '*' --config - --fail --silent --show-error --globoff --connect-timeout 5 --max-time 15 \
        "$origin/api/auth/current" -o /dev/null --write-out '%{http_code}') && [[ "$status" == 200 ]] && return 0
  else
    # The bundled CLI calls the same read-only endpoint. Never put the
    # retained Agent credential in arguments or use a saved admin session.
    NO_PROXY='*' no_proxy='*' OSS_TRANSFER_AUTH_TOKEN=$token "$master_cli" --host "$origin" --json whoami >/dev/null 2>&1 && return 0
  fi
  fail "$(say 'Existing Agent belongs to another cluster or its identity is unavailable. Data retained. To switch, run a new join command from Nodes > Add node. For a standalone Master use --without-agent.' '无法确认原 Agent 属于本集群，已保留数据。需要切换时，请在“执行节点 → 添加节点”生成新命令并运行。仅安装 Master 请用 --without-agent。')"
}
install_local_agent() {
  local master_install master_metadata master_cli master_config master_data master_service origin
  local agent_root agent_install agent_config agent_service invitation token name
  local -a agent_args
  master_install=$(sed -n 's/^Installation: //p' "$stage/native-install.log" | tail -n 1)
  [[ -n "$master_install" ]] || master_install=${install_dir:-$(default_install_dir master)}
  master_metadata=$master_install/install.tsv
  [[ -f "$master_metadata" && ! -L "$master_metadata" ]] || fail 'Master installed, but its installation metadata could not be read'
  master_cli=$(metadata_field "$master_metadata" cliPath)
  master_config=$(metadata_field "$master_metadata" config)
  master_data=$(metadata_field "$master_metadata" dataDir)
  master_service=$(metadata_field "$master_metadata" serviceName)
  "$master_install/oss-transfer-master" --config "$master_config" --check-config > "$stage/master-config.tsv"
  # The OS may turn 0.0.0.0 into a dual-stack listener. Use the exact origin
  # published with the local credential, rather than guessing an IPv4 alias.
  [[ -f "$master_data/cli-cluster.json" && ! -L "$master_data/cli-cluster.json" ]] || fail 'Master installed, but its local CLI connection is unavailable'
  origin=$(sed -nE 's/.*"masterUrl"[[:space:]]*:[[:space:]]*"([^"\\]*)".*/\1/p' "$master_data/cli-cluster.json")
  valid_master_origin "$origin" || fail 'Master installed, but its local address is invalid'
  agent_root=$root_dir
  if [[ -z "$agent_root" && "$master_install" == */master/bin ]]; then agent_root=${master_install%/master/bin}; fi
  if [[ -z "$agent_root" && "$master_install" != /opt/oss-transfer/master && "$master_install" != /usr/local/lib/oss-transfer/master && "$master_install" != /opt/oss-transfer-go/master ]]; then
    agent_root=$(dirname "$master_install")/oss-transfer-local-agent
  fi
  agent_args=(--role agent --yes --master-url "$origin")
  ((user_service == 0)) || agent_args+=(--user)
  agent_install=$(root_dir=$agent_root; existing_install_dir agent)
  if [[ -n "$agent_install" ]]; then
    agent_config=$(metadata_field "$agent_install/install.tsv" config)
    agent_args+=(--install-dir "$agent_install")
  else
    # An inferred default root is not a user-selected isolated installation:
    # it may still have an older Agent configuration under /etc.
    if [[ -z "$root_dir" && "$agent_root" == "$(dirname "$(dirname "$(default_install_dir agent)")")" ]]; then agent_root=; fi
    agent_config=$(root_dir=$agent_root; install_dir=; config_dir=; retained_role_config agent)
    if [[ -n "$agent_config" ]]; then
      agent_args+=(--config-dir "$(dirname "$agent_config")")
    else
      if [[ "$os" == FreeBSD ]]; then
        agent_service=${master_service%_master}_agent
      else
        agent_service=${master_service%-master}-agent
      fi
      agent_args+=(--service-name "$agent_service")
    fi
  fi
  [[ -z "$agent_root" ]] || agent_args+=(--root-dir "$agent_root")
  # The Master retains this exact build. Reuse it instead of downloading twice
  # or accidentally pairing a freshly installed Master with a moving latest.
  if [[ -f "$master_data/packages/manifest.tsv" ]]; then agent_args+=(--package-dir "$master_data/packages")
  elif [[ -n "$package_dir" ]]; then agent_args+=(--package-dir "$package_dir")
  else agent_args+=(--release-url "$release_url"); fi
  if [[ ! -f "$agent_config" ]]; then
    name=$(hostname 2>/dev/null || uname -n 2>/dev/null || true)
    name=${name:0:80}
    name=${name:-local-agent}
    invitation=$(NO_PROXY='*' no_proxy='*' "$master_cli" --host "$origin" --json agent invite --label "$name" --master-url "$origin") || fail 'Master installed; local Agent invitation failed'
    token=$(printf '%s\n' "$invitation" | sed -nE 's/.*"inviteToken"[[:space:]]*:[[:space:]]*"([A-Za-z0-9_-]+)".*/\1/p')
    [[ "$token" =~ ^[A-Za-z0-9_-]{20,128}$ ]] || fail 'Master installed; local Agent invitation was invalid'
    export TRANSFER_JOIN_TOKEN=$token
    unset invitation token
  else
    verify_local_agent_cluster "$origin" "$agent_config"
  fi
  ((agent_downgrade == 0)) || agent_args+=(--force)
  if [[ -f "$agent_config" ]]; then say 'Checking local Agent…' '正在检查本机 Agent…'; else say 'Installing local Agent…' '正在安装本机 Agent…'; fi
  if ! bash "$native_runner" "${agent_args[@]}"; then
    unset TRANSFER_JOIN_TOKEN
    fail "$(say 'Master is ready. Local Agent installation failed; rerun this installer to finish it.' 'Master 已就绪，但本机 Agent 安装失败。请重新运行安装脚本完成安装。')"
  fi
  unset TRANSFER_JOIN_TOKEN
  if nothing_changed; then
    print_nothing_changed
  else
    printf '\n=== %s ===\n' "$(say 'Master and local Agent installed successfully' 'Master 和本机 Agent 安装成功')"
    say 'Local Agent joined the cluster.' '本机 Agent 已加入集群。'
  fi
  print_master_access
}
release_kind() {
  if [[ "$version" == *-* ]]; then say "$version (prerelease)" "${version}（预发布版本）"; else printf '%s\n' "$version"; fi
}
# What a native installation will do, shown before it is confirmed. The
# native installer chooses the same directories and service name.
print_listen_plan() {
  local binding=$1 scope=''
  case "${binding%:*}" in
    ''|0.0.0.0|'[::]') scope=$(say ' (all interfaces, restrict source IPs)' '（所有网卡，请限制来源 IP）');;
    127.0.0.1|'[::1]'|localhost) scope=$(say ' (local only, no remote Agents)' '（仅本机，远程 Agent 无法接入）');;
  esac
  printf '  %s: %s%s\n' "$(say Listen 监听地址)" "$binding" "$scope"
}
print_native_plan() {
  local metadata_file config='' role_text version_text plan_install plan_data plan_service previous
  plan_install=${install_dir:-$(default_install_dir "$role")}
  metadata_file=$plan_install/install.tsv
  plan_data=$data_dir plan_service=$service_name
  if [[ -f "$metadata_file" && ! -L "$metadata_file" ]]; then
    plan_data=${plan_data:-$(awk -F '\t' '$1=="dataDir"{print $2}' "$metadata_file")}
    plan_service=${plan_service:-$(awk -F '\t' '$1=="serviceName"{print $2}' "$metadata_file")}
  else
    config=$(retained_role_config "$role")
    if [[ -n "$config" ]]; then
      plan_data=${plan_data:-$(sed -nE 's/.*"dataDirectory"[[:space:]]*:[[:space:]]*"([^"\\]*)".*/\1/p' "$config")}
      plan_service=${plan_service:-$(sed -nE 's/.*"serviceName"[[:space:]]*:[[:space:]]*"([^"\\]*)".*/\1/p' "$config")}
    fi
  fi
  plan_data=${plan_data:-$(dirname "$(default_install_dir "$role")")/data}
  if [[ -z "$plan_service" ]]; then
    if [[ "$os" == FreeBSD ]]; then plan_service=oss_transfer_$role; else plan_service=oss-transfer-$role; fi
  fi
  if [[ "$role" == agent ]]; then role_text=$(say Agent 执行节点)
  elif ((with_agent)); then role_text=$(say 'Master + local Agent' '主节点 + 本机 Agent')
  else role_text=$(say Master 主节点); fi
  version_text=$(release_kind)
  previous=$(recorded_version "$role")
  if [[ -n "$previous" && "$previous" != "$version" ]]; then version_text+=$(say ", replacing $previous" "，替换 $previous")
  elif [[ "$previous" == "$version" ]]; then version_text+=$(say ', already installed' '，已安装'); fi
  say 'Installation plan:' '安装计划：'
  printf '  %s: %s\n' "$(say Role 角色)" "$role_text" "$(say Version 版本)" "$version_text" \
    "$(say Programs 程序目录)" "$plan_install" "$(say Data 数据目录)" "$plan_data" "$(say Service 服务)" "$plan_service"
  if [[ "$os" == Linux && ( "$no_systemd" == 1 || "$user_service" == 1 || -f "$plan_install/background.service" ) ]]; then
    say '  Background mode. Start manually after a reboot.' '  后台运行，系统重启后需手动启动。'
  fi
  if [[ "$role" == master && ! -f "$metadata_file" && -z "$config" && -z "$adopt_config" ]]; then
    print_listen_plan "${listen:-0.0.0.0:$port}"
  fi
}

# Offline recovery belongs in the public entry point. Never invoke a helper
# from the cache. Build a private package directory from the verified archive
# and the same installers that shipped inside this script.
archive_name=oss-transfer-$platform-$arch.tar.gz
package_hint() {
  local folder=$1 wanted=${2:-$version_requested} mirror=latest github=latest/download
  case "$platform/$arch" in
    linux/amd64|linux/arm64|linux/armv7|linux/riscv64|linux/loong64|darwin/amd64|darwin/arm64|freebsd/amd64|freebsd/arm64) ;;
    *) fail "$(say "No release package for $platform/$arch." "当前平台没有可用的安装包（$platform/${arch}）。")";;
  esac
  if [[ "$wanted" != latest ]]; then mirror=v$wanted; github=download/v$wanted; fi
  say "Required file  $archive_name" "所需文件  $archive_name"
  printf '  %s/%s/%s\n' "$(transfer_oss_base jdoss)" "$mirror" "$archive_name"
  printf '  https://github.com/MoonWX/oss-transfer/releases/%s/%s\n' "$github" "$archive_name"
  say "Save as  ${folder%/}/$archive_name" "保存到  ${folder%/}/$archive_name"
  say 'Or use --package /path/to/archive.tar.gz.' '也可用 --package 指定压缩包路径。'
}
package_missing() {
  package_hint "$@" >&2
  exit 1
}
# Read exactly one host archive record. Never use a path from a manifest.
host_archive_record() {
  LC_ALL=C awk -F '\t' -v os="$platform" -v cpu="$arch" -v name="$archive_name" '
    $1=="archive" && $2==os && $3==cpu {
      if (++n!=1 || NF!=6 || $4!=name || length($5)!=64 || $5~/[^a-f0-9]/ || $6!~/^[1-9][0-9]*$/) exit 1
      print $5 "\t" $6
    }
    END { if (n!=1) exit 1 }
  ' "$1"
}
prepare_file() {
  local input=$1 output=$2 hash=$3 size=$4
  mkdir "$output" || return 1
  transfer_embedded_native_installer > "$stage/embedded-native-install.sh" || return 1
  transfer_embedded_windows_installer > "$stage/embedded-windows.ps1" || return 1
  transfer_prepare_archive "$input" "$platform" "$arch" "$output" "$hash" "$size" \
    native-install.sh "$stage/embedded-native-install.sh" Install.ps1 "$stage/embedded-windows.ps1" \
    install.sh "${BASH_SOURCE[0]:-}"
}
# Preserve a Master's other platforms when repairing from its own cache.
# The native installer verifies the extra archives before publishing them.
cache_other_platforms() {
  local source=$1 output=$2 kind os cpu name hash size rest
  while IFS=$'\t' read -r kind os cpu name hash size rest; do
    [[ "$kind" == archive && "$name" != "$archive_name" ]] || continue
    [[ "$os" =~ ^[a-z0-9]+$ && "$cpu" =~ ^[a-z0-9]+$ &&
       ( "$name" == "oss-transfer-$os-$cpu.tar.gz" || "$name" == "oss-transfer-$os-$cpu.zip" ) ]] || return 1
    [[ -e "$source/$name" || -L "$source/$name" ]] || continue
    transfer_trusted_file "$source/$name" && cp "$source/$name" "$output/$name" || return 1
  done < "$source/manifest.tsv"
  awk -F '\t' -v os="$platform" -v cpu="$arch" '
    ($1=="archive" || $1=="file") && ($2!=os || $3!=cpu)
  ' "$source/manifest.tsv" >> "$output/manifest.tsv"
}
# Return 1 for no candidate, 2 for an unusable cache. Old Masters predate
# archiveSHA256, so also compare the installed executable to the archive.
cached_package() {
  local selected=$1 directory=$2 output=$3 record data stored pinned archive manifest row hash='' size='' actual config
  record=$directory/install.tsv
  if [[ -n "$directory" && ( -e "$record" || -L "$record" ) ]]; then
    transfer_trusted_file "$record" || return 2
    [[ $(metadata_field "$record" role) == "$selected" ]] || return 1
    stored=$(metadata_field "$record" version) || return 2
    data=$(metadata_field "$record" dataDir) || return 2
  else
    config=$(retained_role_config "$selected") || return 1
    [[ -n "$config" ]] || return 1
    record=${config%/*}/installed-version
    [[ -f "$record" ]] || return 1
    transfer_trusted_file "$record" && transfer_trusted_file "$config" || return 2
    stored=$(head -n 1 "$record") || return 2
    data=$(sed -nE 's/.*"dataDirectory"[[:space:]]*:[[:space:]]*"([^"\\]*)".*/\1/p' "$config") || return 2
  fi
  [[ "$stored" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || return 1
  if [[ "$version_requested" != latest ]]; then
    [[ "$stored" == "$version_requested" ]] || return 1
  else
    [[ "$stored" != *-* ]] || return 1
  fi
  [[ -n "$data" ]] && transfer_state_path "$data" || return 2
  archive=$data/packages/$archive_name
  [[ -e "$archive" || -L "$archive" ]] || return 1
  [[ ! -L "$data/packages" ]] && transfer_trusted_file "$archive" || return 2
  # Missing receipts are expected on old releases. A malformed receipt must
  # not make a newer installation eligible for the legacy check.
  pinned=$(LC_ALL=C awk -F '\t' '$1=="archiveSHA256" {
    if (++n!=1 || NF!=2 || length($2)!=64 || $2~/[^a-f0-9]/) exit 1
    print $2
  }' "$record") || return 2
  manifest=$data/packages/manifest.tsv
  if [[ "$selected" == master && ( -e "$manifest" || -L "$manifest" ) ]]; then
    transfer_trusted_file "$manifest" || return 2
    [[ $(wc -c < "$manifest") -lt 65536 && $(metadata_field "$manifest" format) == oss-transfer-go-v1 &&
       $(metadata_field "$manifest" version) == "$stored" ]] || return 2
    row=$(host_archive_record "$manifest") || return 2
    IFS=$'\t' read -r hash size <<< "$row"
  else manifest=; fi
  if [[ -n "$pinned" ]]; then
    [[ -z "$hash" || "$pinned" == "$hash" ]] || return 2
    hash=$pinned
  else
    [[ -n "$manifest" && -n "$directory" ]] && transfer_trusted_file "$directory/oss-transfer-master" || return 2
  fi
  prepare_file "$archive" "$output" "$hash" "$size" || return 2
  [[ $(metadata_field "$output/manifest.tsv" version) == "$stored" ]] || return 2
  if [[ -n "$manifest" ]]; then
    [[ $(metadata_field "$manifest" commit) == "$(metadata_field "$output/manifest.tsv" commit)" ]] || return 2
    if [[ -z "$pinned" ]]; then
      actual=$(awk -F '\t' '$1=="file" && $4=="master" {print $6}' "$output/manifest.tsv") || return 2
      [[ "$actual" == "$(sha256 "$directory/oss-transfer-master")" ]] || return 2
    fi
    if [[ "$role" != agent ]]; then cache_other_platforms "$data/packages" "$output" || return 2; fi
  fi
}
use_cached_package() {
  local selected directory output value previous target order='master agent' bad=0
  [[ "$role" != agent ]] || order='agent master'
  for selected in $order; do
    if [[ -n "$install_dir" ]]; then directory=$install_dir
    else directory=$(existing_install_dir "$selected"); fi
    output=$stage/cache-$selected
    if cached_package "$selected" "$directory" "$output" 2>/dev/null; then
      value=$(metadata_field "$output/manifest.tsv" version)
      # A fallback must never silently downgrade another local role, even
      # when a global --force was supplied for an intended online upgrade.
      for target in master agent; do
        if [[ -n "$role" && "$target" != "$role" && "$with_agent" != 1 ]]; then continue; fi
        previous=$(recorded_version "$target")
        if [[ -n "$previous" ]] && transfer_version_older "$value" "$previous"; then continue 2; fi
      done
      package_dir=$output
      if [[ "$version_requested" == latest ]]; then
        say "Using verified cache v$value. Unable to check for updates." "使用已校验的缓存 v${value}，无法检查更新。"
      else
        say "Using verified cache v$value." "使用已校验的缓存 v${value}。"
      fi
      return 0
    else
      [[ $? != 2 ]] || bad=1
    fi
  done
  if ((bad)); then say 'Cache verification failed.' '本机缓存校验失败。' >&2; fi
  return 1
}
offline_package() {
  local folder reply
  if use_cached_package; then return; fi
  if [[ -f "${BASH_SOURCE[0]:-}" ]]; then folder=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
  else folder=$(pwd -P); fi
  say 'No usable local package.' '没有可用的本机安装包。' >&2
  package_hint "$folder" >&2
  ((interactive)) || exit 1
  printf '%s ' "$(say 'Package path (Enter to check again):' '安装包路径（回车重新检测）：')" >&2
  IFS= read -r reply </dev/tty || exit 1
  if [[ -z "$reply" ]]; then
    package_dir=$(transfer_local_package_dir "${BASH_SOURCE[0]:-}" "$platform" "$arch") || exit 1
  elif [[ -d "$reply" ]]; then package_dir=$reply
  else package_file=$reply; fi
}

if [[ -n "$local_package_dir" ]]; then package_dir=$local_package_dir; fi
if [[ "$method" == compose && "$offline" == 1 && -z "$package_dir$package_file" ]]; then
  fail "$(say 'Place manifest.tsv or the platform archive beside install.sh and load the matching Docker image with docker load -i FILE.' '请将 manifest.tsv 或平台压缩包放在 install.sh 旁，用 docker load -i 文件名 导入同版镜像。')"
fi
if [[ -z "$release_url$package_dir$package_file" ]]; then
  if ((offline)); then
    offline_package
  elif selected_source=$(transfer_select_source "$source" "$version"); then
    printf '%s: %s\n' "$(say 'Download source' '下载源')" "$selected_source"
    if [[ "$selected_source" == github ]]; then
      [[ "$arch" != unsupported ]] || fail 'Unsupported CPU architecture'
      package_dir=$stage/github
      mkdir "$package_dir"
      transfer_github_prepare "$version" "$platform" "$arch" "$package_dir" || fail 'GitHub release verification failed'
      prepared_github=1
    else
      release_part=$version; [[ "$version" == latest ]] || release_part=v$version
      release_url=$(transfer_oss_base "$selected_source")/$release_part
    fi
  elif [[ "$method" == native && "$source" == auto ]]; then
    say 'Download sources unavailable.' '无法连接下载源。' >&2
    offline_package
  else
    fail "$(say 'Cannot connect to a download source.' '无法连接下载源。')"
  fi
fi

# --package names a single archive, even if renamed. If it came with a
# manifest, enforce its digest as well as any independently supplied hash.
if [[ -n "$package_file" ]]; then
  [[ "$package_file" == /* ]] || package_file=$PWD/$package_file
  folder=$(dirname "$package_file")
  if [[ ! -f "$package_file" || -L "$package_file" ]]; then
    say "Cannot read package file $package_file" "无法读取安装包 $package_file" >&2
    package_missing "$folder"
  fi
  size=
  if [[ -e "$folder/manifest.tsv" || -L "$folder/manifest.tsv" ]]; then
    manifest=$folder/manifest.tsv
    [[ -f "$manifest" && ! -L "$manifest" && $(wc -c < "$manifest") -lt 65536 &&
       $(metadata_field "$manifest" format) == oss-transfer-go-v1 ]] || fail "$(say 'Invalid manifest.tsv.' 'manifest.tsv 无效。')"
    row=$(host_archive_record "$manifest") || fail "$(say 'Invalid archive record.' '清单中的安装包记录无效。')"
    IFS=$'\t' read -r hash size <<< "$row"
    [[ -z "$package_sha" || "$hash" == "$package_sha" ]] || fail "$(say 'SHA-256 differs from manifest.tsv.' '指定的 SHA-256 与清单不符。')"
    package_sha=$hash
  fi
  package_dir=$stage/local-file
  prepare_file "$package_file" "$package_dir" "$package_sha" "$size" || fail "$(say 'Offline package verification failed.' '离线安装包校验失败。')"
  if [[ -n "$size" ]]; then
    for key in version commit; do
      [[ $(metadata_field "$manifest" "$key") == "$(metadata_field "$package_dir/manifest.tsv" "$key")" ]] ||
        fail "$(say 'Package build differs from manifest.tsv.' '安装包版本或提交号与清单不符。')"
    done
  fi
  say "Verified local package  $package_file" "已校验本地安装包  $package_file"
fi
if [[ -n "$package_dir" && -L "$package_dir/manifest.tsv" ]]; then
  fail "$(say 'Use a regular file for manifest.tsv, not a symbolic link.' '请使用原始 manifest.tsv 文件，不支持符号链接。')"
fi
if [[ -n "$package_dir" && ! -e "$package_dir/manifest.tsv" ]]; then
  if [[ "$package_dir" != /* ]]; then package_dir=$PWD/$package_dir; fi
  [[ -d "$package_dir" && -f "$package_dir/$archive_name" && ! -L "$package_dir/$archive_name" ]] ||
    package_missing "$package_dir"
  prepare_file "$package_dir/$archive_name" "$stage/local-package" '' '' || fail "$(say 'Offline package verification failed' '离线安装包校验失败')"
  say "Verified $archive_name using internal checksums." "已按包内校验和验证 ${archive_name}。"
  package_dir=$stage/local-package
fi
fetch() {
  local name=$1 protocol=https
  if [[ -n "$package_dir" ]]; then
    [[ -f "$package_dir/$name" && ! -L "$package_dir/$name" ]] || fail "Missing release file: $name"
    cp "$package_dir/$name" "$stage/$name"
  else
    [[ "$release_url" != http://* ]] || protocol=http,https
    # An inviting Master may be an IPv6 literal; curl 7.29 would glob its brackets.
    curl -fsSL --globoff --proto "=$protocol" --proto-redir "=$protocol" --connect-timeout 15 --max-time 600 --retry 2 "$release_url/$name" -o "$stage/$name"
  fi
}
fetch manifest.tsv
[[ $(wc -c < "$stage/manifest.tsv") -lt 65536 && $(awk -F '\t' '$1=="format"{print $2}' "$stage/manifest.tsv") == oss-transfer-go-v1 ]] || fail 'Invalid release manifest'
version=$(awk -F '\t' '$1=="version"{print $2}' "$stage/manifest.tsv")
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] || fail 'Invalid release version'
commit=$(awk -F '\t' '$1=="commit"{print $2}' "$stage/manifest.tsv")
transfer_check_version "$version_requested" "$version" "$package_dir" || exit 1
if [[ "$release_url" == */latest ]]; then
  manifest_hash=$(sha256 "$stage/manifest.tsv")
  release_url=${release_url%/latest}/v$version
  fetch manifest.tsv
  [[ $(sha256 "$stage/manifest.tsv") == "$manifest_hash" ]] || fail 'Latest changed during download; retry'
fi
if [[ "$method" == native && -n "$package_dir" ]] && awk -F '\t' '$1=="archive" {found=1} END {exit !found}' "$stage/manifest.tsv"; then
  [[ -f "$package_dir/$archive_name" && ! -L "$package_dir/$archive_name" ]] || package_missing "$package_dir" "$version"
  # A user-supplied bundle has not been staged and verified yet. Check it
  # before loading the bundled installer, even on a same-version rerun.
  if [[ "$package_dir" != "$stage/"* ]]; then
    row=$(host_archive_record "$stage/manifest.tsv") || fail "$(say 'Invalid archive record.' '清单中的安装包记录无效。')"
    IFS=$'\t' read -r hash size <<< "$row"
    [[ $(wc -c < "$package_dir/$archive_name" | tr -d '[:space:]') == "$size" &&
       $(sha256 "$package_dir/$archive_name") == "$hash" ]] || fail "$(say 'Archive checksum mismatch' '安装包大小或 SHA-256 不匹配')"
  fi
fi
if [[ "$method" == native ]]; then
  # A remote install fetches the manifest again in each native transaction.
  # Pin that second fetch too, even when the URL or version stays the same.
  if [[ -n "$release_url" ]]; then
    OSS_TRANSFER_INSTALL_MANIFEST_SHA256=$(sha256 "$stage/manifest.tsv")
    export OSS_TRANSFER_INSTALL_MANIFEST_SHA256
  fi
  asset=$(awk -F '\t' '$1=="asset" && $2=="native-install.sh"{print $3 "\t" $4}' "$stage/manifest.tsv")
  IFS=$'\t' read -r checksum size <<< "$asset"
  [[ "$checksum" =~ ^[a-f0-9]{64}$ && "$size" =~ ^[0-9]+$ && "$asset" != *$'\n'* ]] || fail 'Native installer missing from manifest'
  # A copied manifest must still authenticate every installer. Recreate
  # only missing files in the private stage, never in the user's directory.
  if [[ -n "$package_dir" && ! -e "$package_dir/native-install.sh" && ! -L "$package_dir/native-install.sh" ]]; then
    transfer_embedded_native_installer > "$stage/native-install.sh"
  else
    fetch native-install.sh
  fi
  if [[ $(sha256 "$stage/native-install.sh") != "$checksum" || $(wc -c < "$stage/native-install.sh" | tr -d ' ') != "$size" ]]; then
    fail "$(say 'Native installer checksum mismatch. Use install.sh from the same release as manifest.tsv.' '安装脚本校验失败。请使用与 manifest.tsv 同一版本的 install.sh。')"
  fi
  if [[ -n "$package_dir" && "$role" != agent ]]; then
    if [[ ! -e "$package_dir/Install.ps1" && ! -L "$package_dir/Install.ps1" ]]; then
      transfer_embedded_windows_installer > "$stage/Install.ps1"
    fi
    if [[ ! -e "$package_dir/install.sh" && ! -L "$package_dir/install.sh" && -f "${BASH_SOURCE[0]:-}" && ! -L "${BASH_SOURCE[0]:-}" ]]; then
      cp "${BASH_SOURCE[0]}" "$stage/install.sh"
    fi
  fi
  native_runner=$stage/native-install.sh
  # These releases already shipped the driver inside the CLI, but their
  # installer left it there. Keep the pinned release and its verified files
  # intact. Use this script's native logic for the Master transaction.
  if [[ "$role" != agent && "$version" =~ ^4\.1\.5[1-6]$ && "$platform" != freebsd && ( "$arch" == amd64 || "$arch" == arm64 ) ]] &&
     ! grep -Fq -- '--install-queue' "$native_runner"; then
    native_runner=$stage/embedded-native-install.sh
    transfer_embedded_native_installer > "$native_runner"
  fi
  # Older bundles lack the Linux background manager. Keep all advertised
  # package digests, but use the current embedded transaction for both roles.
  if [[ "$os" == Linux && ( "$no_systemd" == 1 || "$user_service" == 1 ) ]] &&
     grep -Fq 'systemd is required' "$native_runner"; then
    native_runner=$stage/embedded-native-install.sh
    transfer_embedded_native_installer > "$native_runner"
  fi
  [[ -z "$root_dir" ]] || native_args+=(--root-dir "$root_dir")
  [[ -z "$config_dir" ]] || native_args+=(--config-dir "$config_dir")
  # Refuse to put an older release over data a newer one last used, unless
  # the user confirms it or passes --force. Same-version reruns and upgrades
  # are not affected.
  downgrades=() agent_downgrade=0
  if [[ -n "$role" ]]; then check_roles=$role; else check_roles='master agent'; fi
  ((with_agent == 0)) || [[ "$check_roles" == *agent* ]] || check_roles+=' agent'
  for selected in $check_roles; do
    previous=$(recorded_version "$selected")
    if [[ -n "$previous" ]] && transfer_version_older "$version" "$previous"; then
      downgrades+=("$selected $previous")
      [[ "$selected" != agent || "$role" == agent ]] || agent_downgrade=1
    fi
  done
  if ((${#downgrades[@]})); then
    for item in "${downgrades[@]}"; do
      say "Warning: the ${item% *} data was last used by ${item#* }; $version is older and may not read it." "警告：${item% *} 的数据上次由 ${item#* } 使用；${version} 是更旧的版本，可能无法读取这些数据。" >&2
    done
    if ((force == 0)); then
      ((interactive)) || fail "$(say "Nothing was changed. Add --version ${downgrades[0]#* } to install that release, or --force to install $version anyway." "未做任何更改。请加 --version ${downgrades[0]#* } 安装该版本，或加 --force 仍安装 ${version}。")"
      prompt answer "$(say "Install the older $version anyway? y / n" "仍要安装更旧的 ${version}？y / n")" n
      [[ "$answer" == y || "$answer" == Y ]] || { say 'Cancelled; nothing was changed.' '已取消，未做任何更改。'; exit 0; }
      force=1
    fi
  fi
  ((force == 0)) || native_args+=(--force)
  if ((upgrade)); then
    native_args+=(--upgrade)
    if [[ -n "$package_dir" ]]; then native_args+=(--package-dir "$package_dir"); else native_args+=(--release-url "$release_url"); fi
    for field in role install_dir data_dir cli_path service_name; do
      value=${!field}
      [[ -z "$value" ]] || native_args+=("--${field//_/-}" "$value")
    done
    ((user_service == 0)) || native_args+=(--user)
    ((yes == 0)) || native_args+=(--yes)
    bash "$native_runner" "${native_args[@]}" | tee "$stage/native-install.log" | native_output
    if ((with_agent)); then install_local_agent
    elif nothing_changed; then print_nothing_changed; fi
    exit 0
  fi
  # Preserve an existing installation, but let the downloaded version choose
  # its own defaults on first install (older releases used different paths).
  [[ -n "$install_dir" ]] || install_dir=$(existing_install_dir "$role")
  metadata=${install_dir:+$install_dir/install.tsv}
  owned_cli=''
  existing_invitation=0
  if [[ "$role" == agent && ( -n "$join_url${TRANSFER_JOIN_TOKEN:-}" || "$token_stdin" == 1 ) && ( -f "$metadata" || -n "$adopt_config" ) ]]; then
    existing_invitation=1
    if ! grep -Fq -- '--switch-master' "$native_runner"; then
      native_runner=$stage/embedded-native-install.sh
      transfer_embedded_native_installer > "$native_runner"
    fi
  fi
  if [[ -f "$metadata" && ! -L "$metadata" ]]; then
    if ((upgrade == 0 && yes == 0 && existing_invitation == 0)); then
      prompt answer "$(say 'Existing installation: back up and upgrade? y / n' '已有安装，是否备份后升级？y / n')" y
      [[ "$answer" == y || "$answer" == Y ]] || exit 0
      upgrade=1
    fi
    owned_cli=$(awk -F '\t' '$1=="cliPath"{print $2}' "$metadata")
    if [[ "$role" != agent && -z "$cli_path" ]]; then cli_path=$owned_cli; fi
  fi
  # The native installer chooses an unused global CLI for Agents and preserves
  # a CLI already owned by another installation on the same host.
  if [[ -z "$cli_path" ]]; then
    if [[ "$role" == master ]]; then
      if ((user_service)); then cli_path=$HOME/.local/bin/oss-transfer-cli
      else cli_path=/usr/local/bin/oss-transfer-cli; fi
    fi
  fi
  if [[ -e "$cli_path" && "$cli_path" != "$owned_cli" && "$replace_cli" == 0 && "$yes" == 0 ]] && [[ -z $(retained_role_config "$role") ]]; then
    prompt answer "$(say 'Existing CLI: back up and replace? y / n' '已有 CLI，是否备份后替换？y / n')" n
    [[ "$answer" == y || "$answer" == Y ]] || exit 0
    replace_cli=1
  fi
  if ((yes == 0 && existing_invitation == 0)); then
    print_native_plan
    prompt answer "$(say 'Install? y / n' '安装？y / n')" y
    [[ "$answer" == y || "$answer" == Y ]] || exit 0
  fi
  native_args+=(--role "$role" --yes)
  [[ -z "$cli_path" ]] || native_args+=(--cli-path "$cli_path")
  if [[ -n "$package_dir" ]]; then native_args+=(--package-dir "$package_dir"); else native_args+=(--release-url "$release_url"); fi
  for field in install_dir data_dir service_name; do
    value=${!field}
    [[ -z "$value" ]] || native_args+=("--${field//_/-}" "$value")
  done
  ((upgrade == 0)) || native_args+=(--upgrade)
  ((user_service == 0)) || native_args+=(--user)
  ((replace_cli == 0)) || native_args+=(--replace-cli)
  [[ -z "$adopt_config" ]] || native_args+=(--adopt-config "$adopt_config")
  if [[ "$role" == master ]]; then native_args+=(--listen "${listen:-0.0.0.0:$port}"); fi
  enrollment_input
  [[ -z "$master_url" ]] || native_args+=(--master-url "$master_url")
  ((token_stdin == 0)) || native_args+=(--token-stdin)
  ((switch_master == 0)) || native_args+=(--switch-master)
  bash "$native_runner" "${native_args[@]}" | tee "$stage/native-install.log" | native_output
  if ((with_agent)); then install_local_agent
  elif nothing_changed; then print_nothing_changed; fi
  exit 0
fi

[[ "$os" == Linux && "$user_service" == 0 ]] || fail 'The Compose installer requires Linux and root'
# --force only skips the native same-version check; Compose never skips.
((force == 0)) || say 'Note: --force applies to native installations only; it is ignored for Docker Compose.' '提示：--force 仅适用于原生安装，Docker Compose 安装会忽略它。'
[[ -z "$package_dir" || "$prepared_github" == 1 || -n "$local_package_dir" || "$offline" == 1 ]] || fail 'Native configuration/package options cannot be used with Compose'
service_name=${service_name:-oss-transfer-$role}
[[ "$service_name" =~ ^[a-z0-9][a-z0-9_-]{0,62}$ ]] || fail 'Invalid Compose project name'
install_dir=${install_dir:-/opt/oss-transfer-compose/$role}
data_dir=${data_dir:-/var/lib/oss-transfer-compose/$role}
port=$((10#$port))
published_port=${compose_host:+$compose_host:}$port
if [[ "$role" == master && ( -n "$compose_host" || "$port_set" == 1 ) && -f "$install_dir/docker-compose.yml" ]]; then
  # Updating an image never changes an existing port mapping. Do not imply
  # that rerunning with --listen made a previously exposed port private.
  grep -Fxq "    ports: ['$published_port:1685']" "$install_dir/docker-compose.yml" ||
    fail "$(say "Existing binding unchanged. Check ports in $install_dir/docker-compose.yml." "现有端口绑定未变更。请检查 $install_dir/docker-compose.yml 中的 ports。")"
fi
# The image a Compose file of this installer names, and the one that runs
# $version: the same repository with the release's tag. The installer pins
# the tag, so pulling the file's own image again never upgrades.
compose_image() { [[ ! -f "$1" ]] || sed -n "s/^    image: '\([^']*\)'\$/\1/p" "$1" | head -n 1; }
compose_upgrade_image() {
  local name=${1%@*}
  [[ "${name##*/}" != *:* ]] || name=${name%:*}
  printf '%s\n' "${image:-${name:-moonwx/osstransfer}:$version}"
}
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || fail 'Invalid Docker image revision in release manifest'
[[ -z "$image" || "$image" =~ ^[A-Za-z0-9][A-Za-z0-9._/:@-]+$ ]] || fail 'Invalid Docker image'
compose_image_matches() {
  local revision
  revision=$(docker image inspect "$1" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' 2>/dev/null) &&
    [[ "$revision" == "$commit" ]]
}
require_offline_image() {
  compose_image_matches "$1" ||
    fail "$(say "Local image $1 is missing or differs from v$version. Load the matching image with docker load -i FILE." "本机缺少与 v$version 匹配的镜像 $1。请用 docker load -i 文件名 导入同版镜像。")"
}
# Never recommend an online pull on a disconnected host, including when
# rerunning the installer against a project created in online mode.
offline_compose_existing() {
  local file=$1 project=$2 cmd
  [[ -f "$file" && ! -L "$file" && -n "$current_image" ]] ||
    fail "$(say "Cannot identify a Compose installation in $file." "未找到可识别的 Compose 安装，请检查 ${file}。")"
  [[ "$upgrade_image" =~ ^[A-Za-z0-9][A-Za-z0-9._/:@-]+$ ]] || fail 'Invalid Docker image'
  docker info >/dev/null 2>&1 || fail "$(say 'Start Docker first.' '请先启动 Docker。')"
  require_offline_image "$upgrade_image"
  printf -v cmd 'docker compose -p %q -f %q up -d --pull never' "$project" "$file"
  if [[ "$current_image" == "$upgrade_image" ]]; then
    say "Already configured for $upgrade_image. To recreate the container, run $cmd" "已配置镜像 ${upgrade_image}。如需重建容器，执行 $cmd"
    exit 0
  fi
  fail "$(say "Back up your data, set the image in $file to $upgrade_image and run $cmd" "请先备份数据，将 $file 中的 image 改为 ${upgrade_image}，然后执行 $cmd")"
}
if ((upgrade)); then
  # Compose upgrades by recreating the container from the new image. The
  # project name must be the installation's own: without -p, Compose would use
  # the directory name and start a second container on the same data.
  existing_file="$install_dir/docker-compose.yml"
  existing_project=$service_name
  if [[ -f "$existing_file" ]]; then
    recorded=$(sed -n 's/^# oss-transfer-project: \([a-z0-9][a-z0-9_-]*\)$/\1/p' "$existing_file" | head -n 1)
    [[ -z "$recorded" ]] || existing_project=$recorded
  fi
  current_image=$(compose_image "$existing_file")
  upgrade_image=$(compose_upgrade_image "$current_image")
  ((offline == 0)) || offline_compose_existing "$existing_file" "$existing_project"
  if [[ -n "$current_image" && "$current_image" == "$upgrade_image" ]]; then
    say "$existing_file already uses $upgrade_image; nothing was changed. To recreate its container, run: docker compose -p $existing_project -f $existing_file up -d" "${existing_file} 已使用 ${upgrade_image}，未做任何更改。如需重建容器，请运行：docker compose -p $existing_project -f $existing_file up -d"
    exit 0
  fi
  fail "$(say "This installer does not upgrade Compose installations. To upgrade to $version, change the image in $existing_file to $upgrade_image, then run docker compose -p $existing_project -f $existing_file pull, and then docker compose -p $existing_project -f $existing_file up -d" "安装脚本不升级 Compose 安装。如需升级到 ${version}，请先把 ${existing_file} 中的 image 改为 ${upgrade_image}，再运行 docker compose -p $existing_project -f $existing_file pull，然后运行 docker compose -p $existing_project -f $existing_file up -d")"
fi
for path in "$install_dir" "$data_dir" "$files_dir"; do
  [[ -z "$path" ]] && continue
  [[ "$path" == /* && "$path" != / && "$path" != *[$'\n\r\t\047"\\$']* && "$path" != *'/../'* && "$path" != */.. && "$path" != *'//'* && "$path" != *'/./'* && "$path" != */. && "$path" != */ && "$path" != *:* ]] || fail 'Use clean absolute paths'
  ancestor=$path
  while [[ "$ancestor" != / ]]; do [[ ! -L "$ancestor" ]] || fail 'Symlink in Compose path'; ancestor=$(dirname "$ancestor"); done
done
[[ "$install_dir" != "$data_dir" && "$install_dir" != "$data_dir/"* && "$data_dir" != "$install_dir/"* ]] || fail 'Compose and data directories must be separate'
if [[ -n "$files_dir" ]]; then
  [[ "$role" == agent ]] || fail '--files-dir is for Agents only'
  for path in "$install_dir" "$data_dir"; do
    [[ "$files_dir" != "$path" && "$files_dir" != "$path/"* && "$path" != "$files_dir/"* ]] || fail 'Local-files mount must be separate from service data and configuration'
  done
fi
# Verify a managed Compose Agent by its recorded project, container and
# bind mount. Never rebuild the user's project merely to change enrollment.
compose_agent_call() {
  OSS_TRANSFER_JOIN_TOKEN=$compose_invitation "${compose_probe[@]}" "$@"
}
compose_agent_plan() {
  local result code
  if ! result=$(compose_agent_call --plan-enrollment "$1" 2>"$stage/enroll.log"); then
    if grep -q 'HTTP 403' "$stage/enroll.log"; then
      say 'Invalid or expired invitation. Generate a new join command.' '邀请无效或已过期，请重新生成加入命令。' >&2
    elif grep -q 'HTTP 409' "$stage/enroll.log"; then
      say 'Node address already in use.' '节点地址已被占用。' >&2
    else
      say 'Check the Master address and update both the Master and the Agent image before switching.' '请检查 Master 地址。切换前请更新 Master 和 Agent 镜像。' >&2
    fi
    return 1
  fi
  IFS=$'\t' read -r compose_action compose_previous <<< "$result"
  case "$compose_action" in
    switch)
      transfer_confirm_switch "$lang" "$compose_previous" "$master_url" "$switch_master" || {
        code=$?
        if [[ "$code" == 2 && "$compose_restart" == 0 ]]; then exit 0; fi
        return 1
      };;
    pending) ((switch_master == 0)) || fail "$(say 'Finish the first enrollment without --switch-master.' '请去掉 --switch-master，先完成首次加入。')";;
    current|rejoin) ;;
    inspect) [[ "$1" == check ]] || return 1;;
    legacy) ((switch_master == 0)) || fail "$(say 'Update the Master before switching.' '请先更新 Master。')";;
    *) fail "$(say 'Could not verify Agent registration.' '无法核对节点归属。')";;
  esac
}
compose_activate() {
  local archive
  case "$compose_action" in
    switch)
      compose_switched=1
      archive=$(compose_agent_call --switch-master) || return 1
      [[ -s "$data_dir/.oss-transfer-awaiting-master" ]] || return 1
      printf '%s: %s%s\n' "$(say 'Previous Agent data' '原 Agent 数据')" "$data_dir" "${archive#/data}";;
    current|rejoin) compose_agent_call --reconnect-master "$compose_action";;
    pending|legacy) compose_agent_call --enroll-only;;
    *) return 1;;
  esac
}
compose_wait_agent() {
  local id=$1 deadline=$((SECONDS+60))
  if ((compose_switched)); then
    say 'Waiting for the new Master…' '正在等待新 Master 确认连接…'
    while [[ -e "$data_dir/.oss-transfer-awaiting-master" ]]; do
      [[ $(docker inspect --format '{{.State.Status}}' "$id") == running ]] && ((SECONDS < deadline)) ||
        fail "$(say 'No connection to the new Master. Restoring the previous Agent.' '新 Master 未确认连接，正在恢复原 Agent。')"
      sleep 1
    done
  else
    sleep 2
  fi
  [[ $(docker inspect --format '{{.State.Status}}' "$id") == running ]] ||
    fail "$(say 'Agent container did not stay running' 'Agent 容器未能保持运行。')"
}
compose_restore_agent() {
  if [[ -n "$compose_agent_id" ]]; then
    docker stop --time 45 "$compose_agent_id" >/dev/null || return 1
  fi
  if ((compose_switched)); then
    compose_agent_call --rollback-master-switch || return 1
    say 'Previous Agent data restored.' '已恢复原 Agent 数据。' >&2
  fi
  if ((compose_restart)); then docker start "$compose_agent_id" >/dev/null || return 1; fi
}
compose_existing_agent() {
  local file=$install_dir/docker-compose.yml project network ref mount running
  [[ ! -L "$file" && -s "$data_dir/agent.db" ]] && transfer_state_owned "$data_dir" agent ||
    fail "$(say 'Cannot verify the installed Agent. Data retained.' '无法核对原 Agent，已保留数据。')"
  project=$(sed -n 's/^# oss-transfer-project: \([a-z0-9][a-z0-9_-]*\)$/\1/p' "$file")
  [[ "$project" == "$service_name" ]] && grep -Fqx "    command: ['oss-transfer-agent', '--data-dir', '/data']" "$file" &&
    grep -Fqx "      - '$data_dir:/data'" "$file" || fail "$(say 'Check the Agent project and data directory.' '请核对 Agent 项目和数据目录。')"
  compose_agent_id=$(docker ps -aq --no-trunc --filter "label=com.docker.compose.project=$project" --filter 'label=com.docker.compose.service=agent' --filter "label=com.docker.compose.project.config_files=$file")
  [[ "$compose_agent_id" =~ ^[0-9a-f]{64}$ ]] || fail "$(say 'Select a single managed Agent.' '请选择单个由安装脚本创建的 Agent。')"
  mount=$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Type}}:{{.Source}}{{end}}{{end}}' "$compose_agent_id")
  network=$(docker inspect --format '{{range $name, $net := .NetworkSettings.Networks}}{{println $name}}{{end}}' "$compose_agent_id")
  ref=$(docker inspect --format '{{.Image}}' "$compose_agent_id")
  running=$(docker inspect --format '{{.State.Status}}' "$compose_agent_id")
  [[ "$mount" == "bind:$data_dir" && "$network" =~ ^[a-zA-Z0-9][a-zA-Z0-9_-]*$ && "$ref" =~ ^sha256:[a-f0-9]{64}$ &&
     ( "$running" == running || "$running" == exited ) ]] || fail "$(say 'Check the Agent container, network and data mount.' '请核对 Agent 容器、网络和数据挂载。')"
  # An offline invitation only runs the local image verified by the package.
  ((offline == 0)) || require_offline_image "$ref"
  enrollment_input
  valid_master_origin "$master_url" || fail 'Invalid Master address'
  if ((token_stdin)); then IFS= read -r TRANSFER_JOIN_TOKEN || true; fi
  compose_invitation=${TRANSFER_JOIN_TOKEN:-}
  [[ -n "$compose_invitation" ]] || fail 'Missing Agent invitation'
  # Pin the exact current image and network. Never mount transfer destinations
  # or run additional programs from a modified Compose file for this check.
  compose_probe=(docker run --rm --pull never --read-only --cap-drop ALL --security-opt no-new-privileges
    --network "$network" --user 65532:65532 -v "$data_dir:/data" -e OSS_TRANSFER_JOIN_TOKEN
    --entrypoint oss-transfer-agent "$ref" --data-dir /data --master-url "$master_url")
  compose_agent_plan check
  if [[ "$running" == running && "$compose_action" == current && "$compose_previous" == "$master_url" ]]; then
    say 'Agent already joined this Master.' 'Agent 已加入此 Master。'
    return
  fi
  if [[ "$running" == running ]]; then
    compose_restart=1
    docker stop --time 45 "$compose_agent_id" >/dev/null
  fi
  if [[ "$compose_action" == inspect ]]; then compose_agent_plan offline; fi
  compose_activate
  docker start "$compose_agent_id" >/dev/null
  compose_wait_agent "$compose_agent_id"
  compose_restart=0 compose_switched=0
  say 'Agent container started. Check the connection in Nodes.' 'Agent 容器已启动，请在“执行节点”中核对连接。'
}

if ((switch_master)) && [[ ! -s "$data_dir/agent.db" ]]; then
  fail "$(say 'Switching requires an existing Agent.' '未找到需要切换的 Agent。')"
fi
compose_command="docker compose -p $service_name -f $install_dir/docker-compose.yml"
if [[ -f "$install_dir/docker-compose.yml" ]] && command -v docker >/dev/null 2>&1 &&
  [[ -n $(docker ps -aq --filter "label=com.docker.compose.project=$service_name" 2>/dev/null || true) ]]; then
  if [[ "$role" == agent && -s "$data_dir/agent.db" && ( -f "$data_dir/cli-cluster.json" || "$switch_master" == 1 ) &&
        ( -n "$join_url${TRANSFER_JOIN_TOKEN:-}" || "$token_stdin" == 1 ) ]]; then
    compose_existing_agent
    exit 0
  fi
  current_image=$(compose_image "$install_dir/docker-compose.yml")
  upgrade_image=$(compose_upgrade_image "$current_image")
  ((offline == 0)) || offline_compose_existing "$install_dir/docker-compose.yml" "$service_name"
  if [[ -n "$current_image" && "$current_image" == "$upgrade_image" ]]; then
    fail "$(say "An installation of $upgrade_image already exists in $install_dir. To recreate its container, run: $compose_command up -d" "${install_dir} 中已有安装，使用 ${upgrade_image}。如需重建容器，请运行：$compose_command up -d")"
  fi
  fail "$(say "An installation already exists in $install_dir. To upgrade it to $version, change the image in $install_dir/docker-compose.yml to $upgrade_image, then run: $compose_command pull && $compose_command up -d" "${install_dir} 中已有安装。如需升级到 ${version}，请先把 ${install_dir}/docker-compose.yml 中的 image 改为 ${upgrade_image}，再运行：$compose_command pull && $compose_command up -d")"
fi
# Data kept by --uninstall --keep-data, by docker compose down or by an
# unfinished join is reused as it is; it is never offered for deletion.
reuse_data=0
if [[ -f "$data_dir/master.db" || -f "$data_dir/agent.db" ]]; then
  if [[ "$role" == master ]]; then other_role=agent; else other_role=master; fi
  [[ -f "$data_dir/$role.db" && ! -e "$data_dir/$other_role.db" ]] ||
    fail "$(say "$data_dir holds $other_role data, not $role data. It was not changed; choose another --data-dir." "$data_dir 中是 $other_role 的数据，不是 $role 的数据。未做任何更改，请改用其他 --data-dir。")"
  data_users=''
  if command -v docker >/dev/null 2>&1; then data_users=$(docker ps -a --filter "volume=$data_dir" --format '{{.Names}}' 2>/dev/null | tr '\n' ' ' || true); fi
  [[ -z "${data_users// /}" ]] ||
    fail "$(say "$data_dir is in use by container(s): $data_users. It was not changed; stop and remove that installation first." "$data_dir 正被容器使用：${data_users}。未做任何更改，请先停止并删除该安装。")"
  if [[ -e "$install_dir" && -n $(ls -A "$install_dir") ]]; then
    { [[ $(ls -A "$install_dir") == docker-compose.yml ]] && grep -Fqx "    command: ['oss-transfer-$role', '--data-dir', '/data']" "$install_dir/docker-compose.yml"; } ||
      fail "$(say "$install_dir contains other files. Nothing was changed; choose an empty --install-dir to reuse the data in $data_dir." "$install_dir 中有其他文件。未做任何更改，请指定一个空的 --install-dir 以沿用 $data_dir 中的数据。")"
  fi
  reuse_data=1
  say "Existing $role data found in $data_dir; it is reused, not removed or reset." "在 $data_dir 中找到已有的 $role 数据，将直接沿用，不会删除或重置。"
fi
for path in "$install_dir" "$data_dir"; do
  ((reuse_data == 0)) || break
  [[ ! -e "$path" || -d "$path" && -z $(ls -A "$path") ]] && continue
  fail "$(say "$path is not empty. Review its contents or choose an empty directory. Preview removal of a recorded Compose installation with" "$path 不是空目录。请检查已有文件或选择空目录。已有 Compose 安装可先预览卸载范围。")
  bash install.sh --uninstall --method compose --role $role --install-dir $(printf '%q' "$install_dir") --dry-run"
done
reuse_agent=0
if [[ "$role" == agent && "$reuse_data" == 1 && "$token_stdin" == 0 &&
      -z "$master_url$join_url${TRANSFER_JOIN_TOKEN:-}" ]]; then
  # A kept database already contains the Master address and identity.
  # An explicit invitation still takes the normal rejoin path.
  transfer_state_owned "$data_dir" agent || fail "Unsafe Agent data directory: $data_dir"
  reuse_agent=1
else
  enrollment_input
fi
if [[ "$role" == agent && "$reuse_agent" == 0 ]]; then
  valid_master_origin "$master_url" || fail 'Copy an Agent join command from Nodes > Add node'
  if ((token_stdin)); then IFS= read -r TRANSFER_JOIN_TOKEN || [[ -n "${TRANSFER_JOIN_TOKEN:-}" ]]; fi
  [[ -n "${TRANSFER_JOIN_TOKEN:-}" ]] || fail 'Copy an Agent join command from Nodes > Add node'
fi
[[ -z "$files_dir" || -d "$files_dir" ]] || fail 'Create the local-files directory and grant container UID 65532 access first'
image=${image:-moonwx/osstransfer:$version}
if ! { command -v docker >/dev/null && docker compose version >/dev/null 2>&1; }; then
  ((no_deps == 0)) || fail 'Install Docker Engine and the Compose plugin first'
  [[ -r /etc/os-release ]] || fail 'Install Docker Engine and the Compose plugin first'
  # shellcheck source=/dev/null
  . /etc/os-release
  [[ "${ID:-}" == debian || "${ID:-}" == ubuntu ]] || fail 'Automatic Docker installation supports Debian and Ubuntu'
  if ((yes == 0)); then prompt answer "$(say 'Install Docker Engine and Compose? y / n' '安装 Docker Engine 和 Compose？y / n')" y; [[ "$answer" == y || "$answer" == Y ]] || exit 0; fi
  apt-get update
  apt-get install -y --no-install-recommends ca-certificates curl
  if ! grep -Rq "download.docker.com/linux/$ID" /etc/apt/sources.list /etc/apt/sources.list.d 2>/dev/null; then
    [[ ! -e /etc/apt/sources.list.d/oss-transfer-docker.sources && ! -e /etc/apt/keyrings/oss-transfer-docker.asc ]] || fail 'Review the existing Docker package source'
    curl -fsSL --proto '=https' --connect-timeout 15 --max-time 60 "https://download.docker.com/linux/$ID/gpg" -o "$stage/docker.asc"
    install -d -m 755 /etc/apt/keyrings
    install -m 644 "$stage/docker.asc" /etc/apt/keyrings/oss-transfer-docker.asc
    printf 'Types: deb\nURIs: https://download.docker.com/linux/%s\nSuites: %s\nComponents: stable\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/oss-transfer-docker.asc\n' "$ID" "${VERSION_CODENAME:?Missing distribution codename}" "$(dpkg --print-architecture)" > /etc/apt/sources.list.d/oss-transfer-docker.sources
  fi
  apt-get update
  apt-get install -y --no-remove docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
fi
docker info >/dev/null 2>&1 || fail 'Start the Docker daemon first'
[[ -z $(docker ps -aq --filter "label=com.docker.compose.project=$service_name") ]] || fail 'Compose project already exists'
if ((yes == 0)); then
  say 'Installation plan:' '安装计划：'
  printf '  %s: %s\n' "$(say Role 角色)" "$(if [[ "$role" == master ]]; then say Master 主节点; else say Agent 执行节点; fi)" \
    "$(say Version 版本)" "$(release_kind)" "$(say Image 镜像)" "$image" "$(say 'Compose file' 'Compose 文件')" "$install_dir/docker-compose.yml" \
    "$(say Data 数据目录)" "$data_dir" "$(say 'Compose project' 'Compose 项目')" "$service_name"
  [[ "$role" != master ]] || print_listen_plan "${compose_host:-0.0.0.0}:$port"
  prompt answer "$(say 'Install? y / n' '安装？y / n')" y
  [[ "$answer" == y || "$answer" == Y ]] || exit 0
fi
# Reuse the exact release already present locally; otherwise fetch it before
# creating any application files or containers.
if ((offline)); then
  require_offline_image "$image"
elif ! compose_image_matches "$image"; then
  docker pull "$image"
  compose_image_matches "$image" || fail 'Image commit differs from the selected release'
fi
[[ -e "$install_dir" ]] || created_install_dir=1
[[ -e "$data_dir" ]] || created_data_dir=1
compose_rollback=1
mkdir -p "$install_dir" "$data_dir"
chmod 700 "$install_dir" "$data_dir"
chown 65532:65532 "$data_dir"
compose_file=$install_dir/docker-compose.yml
cat > "$compose_file" <<EOF
# Written by the OSS Transfer installer. Manage it with: docker compose -p $service_name -f $compose_file COMMAND
# oss-transfer-project: $service_name
services:
  $role:
    image: '$image'
EOF
# Compose can pull a local :latest tag by default, even after image inspect.
((offline == 0)) || printf '    pull_policy: never\n' >> "$compose_file"
cat >> "$compose_file" <<EOF
    command: ['oss-transfer-$role', '--data-dir', '/data']
    restart: unless-stopped
    read_only: true
    cap_drop: [ALL]
    security_opt: [no-new-privileges:true]
    tmpfs: ['/tmp:mode=1777']
    stop_grace_period: 45s
    volumes:
      - '$data_dir:/data'
EOF
[[ -z "$files_dir" || "$role" != agent ]] || printf "      - '%s:%s'\n" "$files_dir" "$files_dir" >> "$compose_file"
if [[ "$role" == master ]]; then printf "    ports: ['%s:1685']\n" "$published_port" >> "$compose_file"; fi
compose=(docker compose --project-name "$service_name" --file "$compose_file")
"${compose[@]}" config --quiet
if [[ "$role" == agent && "$reuse_agent" == 0 ]]; then
  compose_invitation=$TRANSFER_JOIN_TOKEN
  compose_probe=("${compose[@]}" run --rm -e OSS_TRANSFER_JOIN_TOKEN agent oss-transfer-agent --data-dir /data --master-url "$master_url")
  compose_action=legacy
  if ((reuse_data)) && [[ -f "$data_dir/cli-cluster.json" || "$switch_master" == 1 ]]; then
    compose_rollback=0
    compose_agent_plan offline
  fi
  if ! compose_activate 2> "$stage/enroll.log"; then
    unset OSS_TRANSFER_JOIN_TOKEN TRANSFER_JOIN_TOKEN
    cat "$stage/enroll.log" >&2
    if grep -qi 'permission denied' "$stage/enroll.log"; then
      say "The container user (UID 65532) cannot write $data_dir. Run this installer directly on the Docker host, not inside another container, so the directory it prepares is the one Docker mounts." "容器用户（UID 65532）无法写入 ${data_dir}。请直接在 Docker 主机上运行安装脚本，不要在其他容器内运行，确保脚本准备的目录就是 Docker 挂载的目录。" >&2
    elif grep -q 'HTTP 403' "$stage/enroll.log"; then
      say 'The invitation is invalid, expired or already used. Generate a new one in Nodes > Add node.' '加入凭证无效、已过期或已被使用。请在“执行节点 → 添加节点”中重新生成。' >&2
    elif grep -q 'HTTP 409' "$stage/enroll.log"; then
      say 'This node, or another node with the same address, is already registered on the Master. A node that is still registered does not need to join again; to rejoin, remove the old node in Nodes first, then generate a new join command.' '此节点或同一地址的其他节点已在 Master 上注册。仍在册的节点无需重新加入；如需重新加入，请先在“执行节点”中移除旧节点，再重新生成加入命令。' >&2
    elif grep -qiE 'connection refused|no such host|timeout|deadline exceeded|network is unreachable' "$stage/enroll.log"; then
      say "The Agent container cannot reach the Master at $master_url. Inside a container, localhost is the container itself; use an address of the Master that this host can reach." "Agent 容器无法连接 Master（${master_url}）。容器内的 localhost 指容器自身，请使用本机可以访问的 Master 地址。" >&2
    fi
    # A lost response or an unavailable Master may already have committed the
    # join, so the pending identity stays for an idempotent retry. Only a
    # definitive rejection, or a request that never reached the Master, rolls
    # back.
    if [[ -f "$data_dir/agent.db" ]] && ! grep -qiE 'HTTP (403|409)|dial tcp|no such host|connection refused|network is unreachable|x509' "$stage/enroll.log"; then
      compose_rollback=0
      fail "$(say "Agent enrollment did not finish; the Master may already have accepted this Agent. Its identity is kept in $data_dir. Fix the problem above, then run the same command again; it retries with the same identity." "Agent 加入未完成，Master 可能已接受此节点。身份信息保留在 ${data_dir}。请解决上述问题后重新运行同一条命令，将以同一身份重试。")"
    fi
    fail "$(say 'Agent enrollment failed' 'Agent 加入失败')"
  fi
  unset OSS_TRANSFER_JOIN_TOKEN TRANSFER_JOIN_TOKEN
  cat "$stage/enroll.log" >&2
fi
if [[ "$role" == agent ]]; then
  # Keep the Compose file for both a new enrollment and a restored identity.
  compose_rollback=0
fi
if ! "${compose[@]}" up -d; then
  if ((compose_switched)); then
    fail "$(say 'The new Agent container failed to start. Restoring previous data.' '新 Agent 容器启动失败，正在恢复原数据。')"
  fi
  if [[ "$role" == agent ]]; then
    fail "$(say "The Agent is enrolled, but its container did not start. Its identity is kept in $data_dir; after fixing the problem run: docker compose -p $service_name -f $compose_file up -d" "Agent 已加入，但容器未能启动。身份信息保留在 ${data_dir}；解决问题后运行：docker compose -p $service_name -f $compose_file up -d")"
  fi
  fail "$(say 'The Master container did not start' 'Master 容器未能启动')"
fi
compose_rollback=0
container=$("${compose[@]}" ps -q "$role")
if ((compose_switched)); then compose_agent_id=$container; fi
[[ -n "$container" ]] || fail 'Container was not created'
# A preloaded, offline Docker host may not have curl. Probe only the
# published loopback port and require an actual successful HTTP response.
compose_master_ready() (
  probe_host=${compose_host:-127.0.0.1}
  if command -v curl >/dev/null; then
    status=$(curl -q --noproxy '*' --globoff -fsS --max-time 3 "http://$probe_host:$port/healthz" -o /dev/null --write-out '%{http_code}') || exit 1
    [[ "$status" == 2[0-9][0-9] ]]
    exit $?
  fi
  tcp_host=${probe_host#[}; tcp_host=${tcp_host%]}
  exec 8<>"/dev/tcp/$tcp_host/$port" || exit 1
  printf 'GET /healthz HTTP/1.0\r\nHost: %s:%s\r\nConnection: close\r\n\r\n' "$probe_host" "$port" >&8 || exit 1
  IFS=' ' read -r -t 3 protocol status _ <&8 || exit 1
  [[ "$protocol" == HTTP/* && "$status" == 2[0-9][0-9] ]]
)
if [[ "$role" == master ]]; then
  deadline=$((SECONDS+120)); ready=0
  while ((SECONDS < deadline)); do
    if [[ $(docker inspect "$container" --format '{{.State.Status}}') == running ]] && compose_master_ready 2>/dev/null; then ready=1; break; fi
    sleep 1
  done
  ((ready)) || fail "Master did not become ready; inspect logs in $install_dir"
  printf '\n=== %s ===\n' "$(say 'Master installed successfully' 'Master 安装成功')"
  access_host=$compose_host
  if [[ -z "$access_host" ]]; then
    say 'Web UI listens on all interfaces. Restrict access to trusted IPs.' 'Web 控制台监听所有网卡，请限制来源 IP。'
    access_host=$(hostname -I 2>/dev/null | tr ' ' '\n' | awk '/^[0-9]+\./ && $0 !~ /^127\./ {print; exit}') || access_host=
  fi
  printf '%s: http://%s:%s\n' "$(say 'Web UI' '访问地址')" "${access_host:-localhost}" "$port"
  # This is a newly created container. An existing data directory does not
  # generate a new password, and unrelated log messages are never printed.
  initial_password=$(docker logs "$container" 2>&1 |
    sed -n 's/^Initial password: \([A-Za-z0-9_-][A-Za-z0-9_-]*\)$/\1/p' | tail -n 1)
  if [[ -n "$initial_password" ]]; then
    printf '%s: admin\n%s: %s\n' "$(say 'Initial administrator' '初始管理员')" "$(say 'Initial password' '初始密码')" "$initial_password"
  else
    # Older image versions still use a one-time setup token.
    setup_token=$(docker logs "$container" 2>&1 |
      sed -n 's/^Open the console to complete setup\. Setup token: \([A-Za-z0-9_-][A-Za-z0-9_-]*\)$/\1/p' | tail -n 1)
    [[ -z "$setup_token" ]] || printf '%s: %s\n' "$(say 'Setup token' '初始化密钥')" "$setup_token"
    ((reuse_data == 0)) || [[ -n "$setup_token" ]] || say 'Existing data was reused: sign in with your existing accounts.' '已沿用原有数据：请使用原有账号登录。'
  fi
else
  compose_wait_agent "$container"
  compose_switched=0
  say 'Check the Agent connection on the Master node page.' '请在主节点的执行节点页面确认连接状态。'
fi
printf 'Compose: %s\n' "$compose_file"
printf 'docker compose -p %s -f "%s" logs\n' "$service_name" "$compose_file"
exit 0
}
