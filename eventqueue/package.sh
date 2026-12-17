#!/usr/bin/env bash
# Shared by the standalone queue archive and the offline CLI export.
queue_platform() {
  case "$1" in
    linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64) return 0 ;;
    *) return 1 ;;
  esac
}

stage_queue() (
  set -euo pipefail
  local dir="$1" platform="$2" version="$3" revision="$4" stamp="$5"
  local system="${platform%/*}" arch="${platform#*/}" exe files
  cd "$(dirname -- "${BASH_SOURCE[0]}")"
  queue_platform "$platform" || { printf 'Unsupported queue service platform %s\n' "$platform" >&2; exit 1; }
  exe=oss-transfer-queue
  if [[ "$system" = windows ]]; then exe+=.exe; fi
  mkdir "$dir"
  CGO_ENABLED=0 GOOS="$system" GOARCH="$arch" GOAMD64=v1 GOARM64=v8.0 \
    go build -mod=readonly -trimpath -buildvcs=false \
    -ldflags "-s -w -X main.version=$version -X main.commit=$revision -X main.builtAt=$stamp" \
    -o "$dir/$exe" .
  mkdir "$dir/examples"
  cp examples/*.json "$dir/examples/"
  mkdir "$dir/receiver"
  cp receiver/*.json receiver/haproxy.cfg receiver/README.md receiver/README.zh-CN.md "$dir/receiver/"
  printf 'Version: %s\nCommit: %s\nBuildTime: %s\nPlatform: %s\n' "$version" "$revision" "$stamp" "$platform" > "$dir/VERSION"
  files=("$exe" VERSION)
  if [[ "$system" = linux ]]; then
    cp oss-transfer-queue@.service "$dir/"
    cp receiver/oss-transfer-receiver@.service "$dir/receiver/"
    files+=(oss-transfer-queue@.service)
  fi
  (cd "$dir" && shasum -a 256 "${files[@]}" examples/*.json receiver/* > SHA256SUMS && shasum -a 256 -c SHA256SUMS >/dev/null)
)
