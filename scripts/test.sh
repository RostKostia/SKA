#!/usr/bin/env bash
# Runs every test in the project with one command: scripts/test.sh
# It needs Docker (for PostgreSQL and Go) and Node, and no internet: Jinius, Google, the bank
# and the mail server are all fakes inside the tests. On Windows run it from Git Bash.
# It uses its own throwaway database, kerdos_test, and never touches the "kerdos" data.
set -euo pipefail
cd "$(dirname "$0")/.."

compose=(docker compose -f db/compose.yaml --env-file db/.env)
start=$SECONDS

echo "== Database"
"${compose[@]}" up -d --wait db >/dev/null
psql=("${compose[@]}" exec -T db psql -U kerdos -v ON_ERROR_STOP=1 -q)
"${psql[@]}" -d postgres -c "DROP DATABASE IF EXISTS kerdos_test" -c "CREATE DATABASE kerdos_test"
for migration in db/migrations/*.up.sql; do
  "${psql[@]}" -d kerdos_test < "$migration"
done

echo "== Backend (Go): unit tests and API tests against fake Jinius, Google, bank and mail"
"${compose[@]}" --profile app run --rm --no-deps -T -v kerdos_gocache:/root/.cache/go-build api sh -c '
  export KERDOS_TEST_DATABASE_URL=$(echo "$KERDOS_DATABASE_URL" | sed "s#/kerdos?#/kerdos_test?#")
  go vet ./... && go test -p 1 ./...' 2>&1 | grep -v '^ Container'

echo "== Web: unit tests and one smoke test per page"
npm --prefix web test

echo "All tests passed in $((SECONDS - start)) seconds."
