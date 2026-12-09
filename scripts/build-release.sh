#!/usr/bin/env bash
set -euo pipefail

version=${1:-}
if [[ ! "$version" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    echo "Usage: $0 vMAJOR.MINOR.PATCH [output directory]" >&2
    exit 2
fi

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
output=${2:-"$repo/dist"}
mkdir -p -- "$output"
output=$(cd -- "$output" && pwd)
stage=$(mktemp -d "$output/.build-XXXXXX")
trap 'rm -rf -- "$stage"' EXIT
cd -- "$repo"

platforms=(linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64 windows-arm64)
assets=()
for platform in "${platforms[@]}"; do
    os=${platform%-*}
    arch=${platform##*-}
    package="$stage/$platform"
    mkdir -- "$package"
    binary=dbchange
    if [[ "$os" == windows ]]; then
        binary=dbchange.exe
    fi

    printf 'Building %s for %s/%s\n' "$version" "$os" "$arch"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -mod=readonly -trimpath -buildvcs=false \
        -ldflags "-s -w -X main.version=$version" -o "$package/$binary" ./cmd/dbchange
    cp -- LICENSE README.md "$package/"

    name="dbchange-$version-$platform"
    if [[ "$os" == windows ]]; then
        archive="$name.zip"
        (
            cd -- "$package"
            TZ=UTC touch -t 198001010000 "$binary" LICENSE README.md
            TZ=UTC zip -q -X "$stage/$archive" "$binary" LICENSE README.md
        )
    else
        archive="$name.tar.gz"
        tar --owner=0 --group=0 --numeric-owner --mtime='@0' -C "$package" \
            -czf "$stage/$archive" "$binary" LICENSE README.md
    fi
    assets+=("$archive")
done

(
    cd -- "$stage"
    sha256sum "${assets[@]}" > SHA256SUMS
    sha256sum --strict --check SHA256SUMS
)
for asset in "${assets[@]}" SHA256SUMS; do
    mv -- "$stage/$asset" "$output/$asset"
done
