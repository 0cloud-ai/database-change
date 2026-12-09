#!/bin/sh
set -eu

root=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
repo=$(CDPATH='' cd -- "$root/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT HUP INT TERM

if [ "$#" -eq 0 ]; then
    set -- offline ddl-only sqlite-rollback servers
fi

if [ -n "${DBCHANGE_BIN:-}" ]; then
    cli=$(command -v "$DBCHANGE_BIN")
else
    cli="$work/dbchange"
    (cd "$repo" && go build -o "$cli" ./cmd/dbchange)
fi

for name do
    case "$name" in
        ''|*[!a-z0-9-]*) printf 'Invalid scenario name: %s\n' "$name" >&2; exit 2 ;;
    esac
    scenario="$root/$name"
    if [ ! -f "$scenario/run.sh" ] || [ ! -d "$scenario/migrations" ]; then
        printf 'Unknown scenario: %s\n' "$name" >&2
        exit 2
    fi
    mkdir -p "$work/$name"
    printf '\n[%s]\n' "$name"
    sh "$scenario/run.sh" "$cli" "$scenario/migrations" "$work/$name"
done
