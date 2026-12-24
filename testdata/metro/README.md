# Sofia metro test feed · 24 December 2026

[Център за градска мобилност (Sofia Urban Mobility Centre)](https://sofiatraffic.bg/en/info-center/gtfs-danni) published the [static city GTFS feed](https://gtfs.sofiatraffic.bg/api/v1/static). The audited download was version 1.2 on 24 December 2026. The URL changes contents as the timetable is refreshed.

The reduced ZIP is for offline regression tests only. It preserves the 50 stop records used in passenger service, the original point sequences for eight directional shapes, one complete trip per direction with its stop times, one M3 short turn and matching service exceptions. Two unreferenced combined shapes (M1M2_0 and M4M2_1) catch regressions that select lines by name prefix. The extract omits surface services, most trips, contact fields and parent station and level references. It cannot provide a full timetable.

## Run from the repository root

```sh
go test -count=1 ./internal/metrofeed ./internal/metro
```

With METRO_TEST_DATABASE_URL set to a disposable PostGIS database, these tests also run the migration, publication, station and vector tile checks in isolated schemas. The database user needs permission to create schemas. Without it, the parser and staging checks still run offline.

## Rebuild or cross-check

Use the archived original ZIP and Python 3. The reducer checks the original SHA-256 before writing the fixture. The second command compares the reduced snapshot against every station, line and vertex parsed from the original archive.

```sh
python3 testdata/metro/reduce.py /path/to/2026-12-24-original.zip
SOFIA_GTFS_ZIP=/path/to/2026-12-24-original.zip go test -count=1 ./internal/metrofeed ./internal/metro
```

| Archive | SHA-256 |
| --- | --- |
| Original | `2ff2fd1fa2cc727c2a0a652aec9c324d39feaed4826b7d10021c33613cf0dfc3` |
| Reduced (Python 3.14.4, zlib 1.2.12) | `457bfd6229532e10fc7d63c575984e5291f413c037ca09d0664193bd21002de5` |

The ZIP stores fixed timestamps. Other compressor versions may produce different bytes even when CSV contents match.
