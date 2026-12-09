#!/bin/sh
set -eu
cli=$1
migrations=$2
work=$3
export DATABASE_URL="$work/shared.sqlite"

"$cli" --dir "$migrations" validate
"$cli" --dir "$migrations" plan up
"$cli" --dir "$migrations" up
"$cli" --dir "$migrations/billing" status | grep -F 'checkpoint 3'

old="$work/previous-release/billing"
mkdir -p "$old/changes" "$old/ddl"
cp "$migrations/billing/group.json" "$old/"
cp "$migrations/billing/changes"/0001_create.*.sql "$old/changes/"
cp "$old/changes/0001_create.up.sql" "$old/ddl/invoices.sql"
"$cli" --dir "$old" down --to 1
"$cli" --dir "$old" status | grep -F 'checkpoint 1'
"$cli" --dir "$migrations/accounts" status | grep -F 'checkpoint 1'
"$cli" --dir "$old" down --steps 1
"$cli" --dir "$old" status | grep -F 'checkpoint 0'
"$cli" --dir "$migrations/accounts" status | grep -F 'checkpoint 1'
