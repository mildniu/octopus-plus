#!/usr/bin/env python3
"""Import older SQLite model_hourly aggregates. Back up Octopus first."""
import argparse
import sqlite3
from contextlib import closing
from datetime import datetime
from pathlib import Path


COLUMNS = ("hour_bucket", "model_name", "requests_success", "requests_failed",
           "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens",
           "wait_time_total_ms", "ftut_total_ms", "ftut_count", "cost")


def read_hours(conn, table, boundary):
    sql = f"SELECT {','.join(COLUMNS)} FROM {table} WHERE hour_bucket <= ?"
    rows = {}
    for hour, name, *metrics in conn.execute(sql, (boundary,)):
        key = (hour, name)
        if key in rows or not name or hour < 0 or None in metrics:
            raise ValueError("Invalid hourly aggregate")
        rows[key] = metrics
    return rows


def import_history(source, target, boundary, apply):
    legacy = read_hours(source, "model_hourly", boundary)
    target.execute("BEGIN IMMEDIATE" if apply else "BEGIN")
    try:
        current = read_hours(target, "model_usage_hours", boundary)
        # Require a matching full hour. Do not blend two versions of the same hour.
        def overlap(rows):
            return {key: row[:-1] for key, row in rows.items() if key[0] == boundary}

        if not overlap(current) or overlap(current) != overlap(legacy):
            raise ValueError("Choose a first complete hour with matching counts and timings")
        for key, row in current.items():
            if key[0] < boundary and (key not in legacy or
                    any(a > b for a, b in zip(row[:-1], legacy[key][:-1])) or row[-1] > legacy[key][-1] + 1e-6):
                raise ValueError("Legacy data would lose existing usage")
        changes = [(hour, name, *row) for (hour, name), row in legacy.items()
                   if hour < boundary and current.get((hour, name)) != row]
        old = [row for (hour, _), row in legacy.items() if hour < boundary]
        print("Historical buckets:", len(old), "requests:", sum(r[0] + r[1] for r in old),
              "buckets to update:", len(changes))
        if not apply:
            print("Dry run. Pass --apply to write.")
            return
        updates = ",".join(f"{col}=excluded.{col}" for col in COLUMNS[2:])
        target.executemany(
            f"INSERT INTO model_usage_hours ({','.join(COLUMNS)}) "
            f"VALUES ({','.join('?' for _ in COLUMNS)}) "
            f"ON CONFLICT(hour_bucket,model_name) DO UPDATE SET {updates}", changes)
        result = read_hours(target, "model_usage_hours", boundary)
        expected = {k: v for k, v in legacy.items() if k[0] < boundary}
        expected.update({k: v for k, v in current.items() if k[0] == boundary})
        if result != expected:
            raise ValueError("Verification failed")
        target.commit()
        print("Verified and committed.")
    finally:
        if target.in_transaction:
            target.rollback()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("legacy", type=Path)
    parser.add_argument("octopus", type=Path)
    parser.add_argument("--before", type=datetime.fromisoformat, required=True,
                        help="First complete Octopus hour with UTC offset (exclusive cut-off)")
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    if args.before.tzinfo is None or args.before.timestamp() % 3600:
        parser.error("--before must specify an exact UTC hour with timezone")
    mode = "rw" if args.apply else "ro"
    with closing(sqlite3.connect(args.legacy.resolve().as_uri() + "?mode=ro", uri=True)) as src, \
         closing(sqlite3.connect(args.octopus.resolve().as_uri() + "?mode=" + mode, uri=True)) as dst:
        import_history(src, dst, int(args.before.timestamp()) // 3600, args.apply)
