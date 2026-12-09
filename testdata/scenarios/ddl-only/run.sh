#!/bin/sh
set -eu
cli=$1
migrations=$2
work=$3

"$cli" --dir "$migrations" validate
cp -R "$migrations" "$work/changed"
group="$work/changed/billing"
printf 'INSERT INTO invoices(id) VALUES (1);\n' > "$group/changes/0002_seed.up.sql"
printf 'DELETE FROM invoices WHERE id=1;\n' > "$group/changes/0002_seed.down.sql"
export DATABASE_URL="$work/billing.sqlite"
if "$cli" --dir "$group" up > "$work/rejected.log" 2>&1; then
    printf 'Expected DML in a DDL-only group to be rejected\n' >&2
    exit 1
fi
grep -F 'disableDml allows only DDL' "$work/rejected.log"
test ! -e "$DATABASE_URL"

printf '{"dialect":"sqlite","disableDml":false}\n' > "$group/group.json"
"$cli" --dir "$group" validate
"$cli" --dir "$group" up
"$cli" --dir "$group" status | grep -F 'checkpoint 2'
