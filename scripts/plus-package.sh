#!/usr/bin/env bash
# Package one target using the already exported frontend.
set -euo pipefail
target=${1:?expected OS-architecture}
version=${2:?expected release version}
commit=${3:?expected commit}
test -s static/out/index.html
case "$target" in
  linux-x86_64|windows-x86_64|darwin-x86_64) arch=amd64 ;;
  linux-x86|windows-x86) arch=386 ;;
  linux-arm64|darwin-arm64) arch=arm64 ;;
  linux-armv7) arch=arm; export GOARM=7 ;;
  *) echo "Unknown target $target" >&2; exit 1 ;;
esac
os=${target%%-*}
binary=octopus
if [[ $os == windows ]]; then binary=octopus.exe; fi
dir="build/bin/$target"
archive="build/archives/octopus-$target.zip"
mkdir -p "$dir" build/archives
pkg=github.com/bestruirui/octopus/internal/conf
flags="-s -w -X $pkg.Version=$version -X $pkg.Commit=$commit -X $pkg.BuildTime=$(date -u +%FT%TZ)"
GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -tags jsoniter -ldflags="$flags" -o "$dir/$binary" .
if [[ $target == linux-x86_64 ]]; then
  "$dir/$binary" version | grep -F "Version: $version "
fi
rm -f "$archive"
zip -qj "$archive" "$dir/$binary" README.md LICENSE
unzip -tq "$archive"
