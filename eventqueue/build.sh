#!/usr/bin/env bash
# Local, optional queue relay. Independent of the Master/Agent release build.
set -euo pipefail
root="$(cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$root/eventqueue"
version="$(cat ../VERSION)"
revision="$(git rev-parse --short HEAD)"
if ! git diff --quiet HEAD -- . ../internal/jdnotify ../internal/objectevent ../internal/queueconfig ../internal/state ../VERSION ||
   [[ -n "$(git ls-files --others --exclude-standard -- . ../internal/jdnotify ../internal/objectevent ../internal/queueconfig ../internal/state)" ]]; then
  revision="$revision-dirty"
fi
stamp="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
platforms="${BUILD_PLATFORMS:-$(go env GOOS)/$(go env GOARCH)}"
dest="$root/output/packages"
mkdir -p "$dest"
stage="$(mktemp -d "$root/output/.eventqueue.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
export COPYFILE_DISABLE=1
read -r -a targets <<< "$platforms"
if [[ "${#targets[@]}" -eq 0 ]]; then
  printf 'Select at least one platform\n' >&2
  exit 1
fi
for platform in "${targets[@]}"; do
  case "$platform" in
    linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64) ;;
    *) printf 'Unsupported queue service platform %s\n' "$platform" >&2; exit 1 ;;
  esac
  system="${platform%/*}"
  arch="${platform#*/}"
  name="oss-transfer-queue-$system-$arch"
  dir="$stage/$name"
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
  if [[ "$system" = windows ]]; then
    archive="$name.zip"
    (cd "$stage" && zip -X -q -r "$archive" "$name")
  else
    archive="$name.tar.gz"
    (cd "$stage" && tar -czf "$archive" "$name")
  fi
  (cd "$stage" && shasum -a 256 "$archive" > "$archive.sha256")
  mv "$stage/$archive" "$stage/$archive.sha256" "$dest/"
  printf '%s\n' "$dest/$archive"
done
