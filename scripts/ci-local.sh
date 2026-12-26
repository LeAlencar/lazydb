#!/usr/bin/env bash
# Run from the project root. No test database or saved connection is reused.
set -euo pipefail
if [[ ${ACCEPT_EULA:-} != Y ]]; then
  echo "SQL Server Developer requires license acceptance. Review the Microsoft terms before setting ACCEPT_EULA=Y." >&2
  exit 2
fi
for tool in docker go make jq tar zip unzip; do command -v "$tool" >/dev/null || { echo "Missing $tool" >&2; exit 1; }; done
docker info >/dev/null

unset LAZYDB_DSN LAZYDB_TEST_DSN LAZYDB_TEST_MYSQL_DSN LAZYDB_TEST_MARIADB_DSN
unset LAZYDB_TEST_SQLSERVER_DSN LAZYDB_TEST_ORACLE_DSN
unset PGHOST PGHOSTADDR PGSERVICE PGSERVICEFILE PGOPTIONS
scratch=$(mktemp -d)
export XDG_CONFIG_HOME="$scratch/config"
containers=()
cleanup() {
  if (( ${#containers[@]} )); then docker rm -fv "${containers[@]}" >/dev/null || true; fi
  rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP

# The password is ephemeral and URL safe. Docker chooses unused loopback ports.
password="Ldb7_$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
start_database() {
  local port=$1 id
  shift
  id=$(docker run -d -p "127.0.0.1::$port" "$@")
  containers+=("$id")
  address=$(docker port "$id" "$port/tcp")
  [[ $address =~ ^127\.0\.0\.1:[0-9]+$ ]] || { echo "Unexpected Docker port mapping" >&2; exit 1; }
}
wait_ready() {
  local label=$1 target=$2 deadline=$((SECONDS + 240))
  echo "Waiting for $label"
  until LAZYDB_DSN="$target" ./bin/lazydb ping --timeout 4s --json >/dev/null 2>&1; do
    if (( SECONDS >= deadline )); then echo "$label did not become ready" >&2; return 1; fi
    sleep 2
  done
}

make lint build
start_database 1521 -e "ORACLE_PASSWORD=$password" -e APP_USER=lazydb -e "APP_USER_PASSWORD=$password" gvenzl/oracle-free:23-slim-faststart
export LAZYDB_TEST_ORACLE_DSN="oracle://lazydb:$password@$address/FREEPDB1"
start_database 1433 -e ACCEPT_EULA=Y -e MSSQL_PID=Developer -e "MSSQL_SA_PASSWORD=$password" mcr.microsoft.com/mssql/server:2022-latest
export LAZYDB_TEST_SQLSERVER_DSN="sqlserver://sa:$password@$address?database=master&TrustServerCertificate=true"
start_database 3306 -e "MYSQL_ROOT_PASSWORD=$password" -e MYSQL_DATABASE=lazydb -e MYSQL_USER=lazydb -e "MYSQL_PASSWORD=$password" mysql:8.4
export LAZYDB_TEST_MYSQL_DSN="mysql://lazydb:$password@$address/lazydb?tls=false"
start_database 3306 -e "MARIADB_ROOT_PASSWORD=$password" -e MARIADB_DATABASE=lazydb -e MARIADB_USER=lazydb -e "MARIADB_PASSWORD=$password" mariadb:11.4
export LAZYDB_TEST_MARIADB_DSN="mariadb://lazydb:$password@$address/lazydb?tls=false"
postgres=()
for version in 16 17 18; do
  start_database 5432 -e "POSTGRES_PASSWORD=$password" "postgres:$version-alpine"
  postgres[$version]="postgres://postgres:$password@$address/postgres?sslmode=disable"
done
wait_ready MySQL "$LAZYDB_TEST_MYSQL_DSN"
wait_ready MariaDB "$LAZYDB_TEST_MARIADB_DSN"
wait_ready 'SQL Server' "$LAZYDB_TEST_SQLSERVER_DSN"
wait_ready Oracle "$LAZYDB_TEST_ORACLE_DSN"
for version in 16 17 18; do
  export LAZYDB_TEST_DSN="${postgres[$version]}"
  wait_ready "PostgreSQL $version" "$LAZYDB_TEST_DSN"
  go test -count=1 -race -json ./... > "$scratch/tests.json" || {
    jq -rs '[.[]|select(.Action=="fail" and .Package)|.Package] as $failed |
      .[]|select(.Action=="output" and (.Package as $p|$failed|index($p))) | .Output' "$scratch/tests.json" >&2
    exit 1
  }
  jq -es '[.[]|select(.Test and .Action=="skip")]|length==0' "$scratch/tests.json" >/dev/null || {
    jq -r 'select(.Test and .Action=="skip") | .Test' "$scratch/tests.json" >&2
    exit 1
  }
  jq -rs '"Passed \([.[]|select(.Test and .Action=="pass")]|length) tests and subtests"' "$scratch/tests.json"
done
./bin/lazydb --help --json | jq -e '.commands|length>0' >/dev/null
./bin/lazydb --demo query 'SELECT 1' --json | jq -e '.rows == [["1"]] and .row_count == 1 and .truncated == false' >/dev/null
