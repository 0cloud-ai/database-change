#!/bin/sh
set -eu
cli=$1
migrations=$2

"$cli" --dir "$migrations" validate
for dialect in postgres mysql; do
    case "$dialect" in
        postgres) DATABASE_URL=${DBCHANGE_POSTGRES_TEST_URL:-} ;;
        mysql) DATABASE_URL=${DBCHANGE_MYSQL_TEST_URL:-} ;;
    esac
    if [ -z "$DATABASE_URL" ]; then
        printf 'Skip %s: integration database URL unset\n' "$dialect"
        continue
    fi
    export DATABASE_URL
    group="$migrations/$dialect"
    "$cli" --dir "$group" up --steps 1
    "$cli" --dir "$group" status | grep -F 'checkpoint 1'
    "$cli" --dir "$group" up
    "$cli" --dir "$group" status | grep -F 'checkpoint 2'
    "$cli" --dir "$group" plan down --steps 2
    "$cli" --dir "$group" down --steps 2
    "$cli" --dir "$group" status | grep -F 'checkpoint 0'
done
