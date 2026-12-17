#!/usr/bin/env bash
# Local, optional queue relay. Independent of the Master/Agent release build.
set -euo pipefail
root="$(cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$root/eventqueue"
source "$root/eventqueue/package.sh"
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
  system="${platform%/*}"
  arch="${platform#*/}"
  name="oss-transfer-queue-$system-$arch"
  dir="$stage/$name"
  stage_queue "$dir" "$platform" "$version" "$revision" "$stamp"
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
