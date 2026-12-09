#!/bin/sh
set -eu
cli=$1
migrations=$2
work=$3

export DATABASE_URL=invalid-for-every-database
"$cli" --dir "$migrations" validate
"$cli" --dir "$migrations" schema --json > "$work/schema.json"
for dialect in postgres mysql sqlite; do
    grep -F "\"dialect\": \"$dialect\"" "$work/schema.json" > /dev/null
done

cp -R "$migrations" "$work/changed"
printf 'CREATE TABLE events (id bigint);\n' > "$work/changed/postgres/ddl/events.sql"
if "$cli" --dir "$work/changed" validate > "$work/validation.log" 2>&1; then
    printf 'Expected offline validation to reject schema drift\n' >&2
    exit 1
fi
grep -F 'changes and ddl disagree' "$work/validation.log"
