#!/usr/bin/env bash
# Opt-in integration test. Both the test binary and the fixture run inside
# one disposable container with only loopback. No existing DSN is used.
set -euo pipefail

scratch=$(mktemp -d)
id=
cleanup() {
  if [[ -n $id ]]; then docker rm -fv "$id" >/dev/null; fi
  rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT HUP TERM

export XDG_CONFIG_HOME="$scratch/config"
CGO_ENABLED=0 GOOS=linux go test -c -tags clickhouse_integration -o "$scratch/db.test" ./internal/db

# Keep background pools small even when Docker sees many host CPUs.
cat > "$scratch/zz-lazydb.xml" <<'XML'
<clickhouse>
    <listen_host replace="replace">127.0.0.1</listen_host>
    <background_schedule_pool_size>16</background_schedule_pool_size>
    <background_message_broker_schedule_pool_size>4</background_message_broker_schedule_pool_size>
    <background_distributed_schedule_pool_size>4</background_distributed_schedule_pool_size>
    <background_buffer_flush_schedule_pool_size>4</background_buffer_flush_schedule_pool_size>
    <send_crash_reports><enabled>false</enabled></send_crash_reports>
</clickhouse>
XML
chmod 644 "$scratch/zz-lazydb.xml"
password="Ldb7_$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
id=$(docker create --network none --cpus 2 --memory 2g --pids-limit 768 \
  -e CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 -e CLICKHOUSE_PASSWORD="$password" clickhouse/clickhouse-server:25.8)
docker cp "$scratch/zz-lazydb.xml" "$id":/etc/clickhouse-server/config.d/
docker cp "$scratch/db.test" "$id":/tmp/db.test
docker start "$id" >/dev/null
admin() {
  docker exec -i "$id" clickhouse-client --host 127.0.0.1 --password "$password" --multiquery
}
deadline=$((SECONDS + 90))
until admin <<< 'SELECT 1' >/dev/null 2>&1; do
  if (( SECONDS >= deadline )) || [[ $(docker inspect -f '{{.State.Running}}' "$id") != true ]]; then
    echo 'ClickHouse did not start' >&2
    exit 1
  fi
  sleep 1
done

admin <<'SQL'
SELECT version();
CREATE DATABASE Analytics;
CREATE TABLE Analytics.Events (
    id UInt64,
    label LowCardinality(Nullable(String)),
    amount Decimal(38, 4),
    tags Array(String),
    created DateTime64(3, 'UTC')
) ENGINE = MergeTree ORDER BY id;
INSERT INTO Analytics.Events VALUES
    (1, NULL, 1.0123, ['a','b'], '2026-01-01 01:02:03.123'),
    (2, 'NULL', 2.0123, [], '2026-01-01 01:02:03.123'),
    (18446744073709551615, 'O''Brien_%', 12345678901234567890.0123, ['c'], '2026-01-01 01:02:03.123');
CREATE VIEW Analytics.Recent AS SELECT id FROM Analytics.Events;
CREATE TABLE Analytics.Hidden (s String) ENGINE = Memory;
SQL
admin 2> >(sed "s/$password/[redacted]/g" >&2) <<SQL
CREATE USER reader IDENTIFIED BY '$password' SETTINGS readonly = 1, cancel_http_readonly_queries_on_client_close = 1;
GRANT SELECT ON Analytics.Events TO reader;
GRANT SELECT ON Analytics.Recent TO reader;
SQL

export LAZYDB_TEST_CLICKHOUSE_DSN="clickhouse://reader:$password@127.0.0.1:8123/Analytics?tls=false"
docker exec -e LAZYDB_TEST_CLICKHOUSE_DSN -e GOMAXPROCS=2 "$id" \
  /tmp/db.test -test.v -test.timeout=60s -test.run '^TestClickHouseIntegration$'
