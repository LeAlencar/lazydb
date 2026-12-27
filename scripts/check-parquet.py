"""Optional Linux round trip and resource check. Run with the DuckDB Python package."""

import json
import os
from pathlib import Path
import resource
import subprocess
import sys
import tempfile

binary = Path(sys.argv[1] if len(sys.argv) > 1 else "bin/lazydb").resolve()


def export(path, source, *args):
    env = dict(os.environ, XDG_CONFIG_HOME=str(path.parent), GOMAXPROCS="2")
    env.pop("LAZYDB_DSN", None)
    run = subprocess.run(
        [binary, *args, "--parquet", path, "--json"],
        input=source, text=True, stdout=subprocess.PIPE, check=True, env=env,
    )
    return json.loads(run.stdout)


with tempfile.TemporaryDirectory() as directory:
    large = Path(directory, "large.parquet")
    offline = Path(directory, "offline.parquet")
    # The first row group has only NULLs in payload. Later groups contain
    # invalid UTF-8, an empty BLOB and the literal four bytes "0xff".
    query = """
        WITH RECURSIVE series(i) AS (
            SELECT 1 UNION ALL SELECT i+1 FROM series WHERE i < 1000000
        ) SELECT printf('%0128d',i) AS padded, i AS id,
            CASE WHEN i <= 16384 THEN NULL WHEN i%3=0 THEN x'00ff'
                 WHEN i%3=1 THEN x'' ELSE x'30786666' END AS payload,
            'sensitive' AS secret FROM series
    """
    receipt = export(large, query, "--demo", "report", "--mask", "secret", "--timeout", "2m")
    assert receipt["row_count"] == 1000000 and receipt["truncated"] is False
    assert receipt["files"] == [str(large)]
    assert receipt["metadata"]["completeness"] == "complete"
    assert receipt["metadata"]["masked_columns"] == [3]
    # On Linux ru_maxrss counts KiB. Measure only the exporting subprocess.
    rss = resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss
    print(f"1,000,000 rows, {large.stat().st_size} bytes, peak RSS {rss} KiB")
    assert rss <= 128 * 1024, "export exceeded 128 MiB peak RSS on Linux"

    receipt = export(
        offline,
        '[{"z":"0007","amount":12345678901234567890.3400,"city":"Belém"},'
        '{"z":"","amount":null,"city":"東京"},{"z":"skip","amount":0,"city":""}]',
        "render", "--limit", "2",
    )
    assert receipt["row_count"] == 2 and receipt["truncated"] is True
    assert receipt["files"] == [str(offline)]
    assert receipt["metadata"]["output_truncated"] is True
    assert receipt["metadata"]["limit"] == 2

    import duckdb

    db = duckdb.connect(config={"threads": 2})
    rows = db.read_parquet(str(offline))
    assert rows.columns == ["z", "amount", "city"]
    assert rows.fetchall() == [("0007", "12345678901234567890.3400", "Belém"), ("", None, "東京")]
    assert db.execute("SELECT key, value FROM parquet_kv_metadata(?)", [str(offline)]).fetchall() == [
        (b"lazydb.truncated", b"true")
    ]
    db.read_parquet(str(large)).create_view("data")
    assert db.execute("SELECT typeof(payload) FROM data LIMIT 1").fetchone() == ("BLOB",)
    assert db.execute("""
        SELECT count(*), count(*) FILTER (WHERE
            id IS DISTINCT FROM n::VARCHAR OR padded IS DISTINCT FROM printf('%0128d',n)
            OR secret IS DISTINCT FROM '[REDACTED]' OR payload IS DISTINCT FROM
                CASE WHEN n <= 16384 THEN NULL WHEN n%3=0 THEN unhex('00ff')
                     WHEN n%3=1 THEN ''::BLOB ELSE '0xff'::BLOB END)
        FROM (SELECT *, row_number() OVER () AS n FROM data)
    """).fetchone() == (1000000, 0)
    groups, biggest = db.execute("""
        SELECT count(DISTINCT row_group_id), max(row_group_num_rows)
        FROM parquet_metadata(?)
    """, [str(large)]).fetchone()
    assert groups == 62 and biggest == 16384
    print(f"DuckDB {duckdb.__version__} verified both files and all {groups} row groups")
