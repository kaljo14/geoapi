"""Independent, offline identifiability check for two local Imot database restores.

Run with python3 -B scan_ambiguity.py --container LOCAL_RESTORE.
The container must be a network-isolated disposable copy with databases quality
and early. All queries are SELECTs over a local PostgreSQL socket. No forms,
listings, member keys, alternate schedules or files are written. Outputs are
aggregate checks for this historical cohort only.

The witnesses are hypothetical allocations satisfying the enumerated scan
constraints. The input pages and their opaque content digests are outside the
model. No schedule produced here is a replacement for a historical manifest.
"""
import argparse
from collections import defaultdict
import json
import re
import subprocess


def fetch(container, name, statement):
    assert name in {"quality", "early"}
    assert statement.lstrip().startswith("SELECT")
    proc = subprocess.run(
        ["docker", "exec", "-i", "-e",
         "PGOPTIONS=-c default_transaction_read_only=on -c statement_timeout=90000",
         container, "psql", "-XqAt", "-h", "/var/run/postgresql", "-U", "postgres",
         "-v", "ON_ERROR_STOP=1", "-d", name],
        input=statement, text=True, capture_output=True, check=False,
    )
    if proc.returncode:
        raise RuntimeError(f"Local read of {name} failed. Check the isolated restore.")
    return [json.loads(line) for line in proc.stdout.splitlines()]


RUNS = """
SELECT json_build_array(id,source,(extract(epoch from observed_at)*1000000)::bigint,
 (counts->>'total')::int,(counts->>'missing')::int,(counts->>'new')::int,
 (counts->>'relisted')::int,(counts->>'withdrawn')::int)
FROM ingestion_runs
WHERE mode='collect' AND status='complete' AND source IN ('imot','imot_sale')
ORDER BY source,observed_at;
"""

# Only commercial category names present in this pair of snapshots. A generic
# standalone building, an atelier and a holiday village remain unclassified.
OBS = """
SELECT json_build_array(b.run_id,b.id,
 encode(sha256(convert_to(b.source||':'||b.external_id,'UTF8')),'hex'),
 b.source=r.source AND b.observed_at=r.observed_at,
 (b.fields->>'property_type') IN (
 'Автомивка','Автосервиз','Аптека','Банков офис','Бензиностанция/газстанция',
 'Детски център','Дом за възрастни хора','Заведение','Клиника','Лекарски кабинет',
 'Магазин','Офис','Пром. помещение','Склад','Соларен парк','Спа/соларно студио',
 'Стоматологичен кабинет','Търговски комплекс','Фабрика/завод','Ферма',
 'Фитнес зала','Фотографско студио','Фризьорски/козметичен салон','Хотел'))
FROM offer_observations b JOIN ingestion_runs r ON r.id=b.run_id
WHERE b.source IN ('imot','imot_sale') ORDER BY b.observed_at,b.id;
"""

EVENTS = """
SELECT json_build_array(e.run_id,e.observation_id,e.transition)
FROM offer_events e JOIN ingestion_runs r ON e.run_id=r.id
WHERE r.source IN ('imot','imot_sale') AND r.status='complete';
"""

REUSE = """
SELECT json_build_array(s.run_id,s.observation_ids)
FROM scan_reused_observations s JOIN ingestion_runs r ON r.id=s.run_id
WHERE r.source IN ('imot','imot_sale');
"""

STATES = """
SELECT json_build_array(source,
 encode(sha256(convert_to(source||':'||external_id,'UTF8')),'hex'),
 (extract(epoch from first_seen)*1000000)::bigint,
 (extract(epoch from last_seen)*1000000)::bigint,
 (extract(epoch from missing_since)*1000000)::bigint,
 missing_count,last_complete_run,lifecycle,current_observation)
FROM offers WHERE source IN ('imot','imot_sale');
"""


def main(container):
    def quality(query):
        return fetch(container, "quality", query)

    records = quality(RUNS)
    index = {x[0]: i for i, x in enumerate(records)}
    when = {(x[1], x[2]): i for i, x in enumerate(records)}
    assert len(records) == len(index) == len(when) == 92
    sequence = range(len(records))
    target = [x[3] for x in records]
    streams = {s: [i for i in sequence if records[i][1] == s] for s in ("imot", "imot_sale")}
    assert all(v == list(range(min(v), max(v)+1)) for v in streams.values())

    # Check that the earlier copy covers the same run and observation keys.
    previous = fetch(container, "early", RUNS)
    early_ids = {row[0] for row in previous}
    assert [row for row in records if row[0] in early_ids] == previous
    previous_end = {s: max(index[r[0]] for r in previous if r[1] == s) for s in streams}
    assert all((records[i][0] in early_ids) == (i <= previous_end[records[i][1]]) for i in sequence)
    obs = quality(OBS)
    assert [row for row in obs if row[0] in early_ids] == fetch(container, "early", OBS)
    packed = {}
    owners = {}
    direct = [dict() for _ in sequence]
    kind = {}
    for run_id, observation, token, bound, commercial in obs:
        i = index[run_id]
        u = packed.setdefault(token, len(packed))
        assert bound and observation not in owners and u not in direct[i]
        owners[observation] = u
        direct[i][u] = observation
        kind[observation] = commercial
    del obs

    transitions = [defaultdict(dict) for _ in sequence]
    for run_id, observation, action in quality(EVENTS):
        i = index[run_id]
        u = owners[observation]
        if action != "withdrawn":
            assert direct[i][u] == observation
        edges = transitions[i][action]
        assert u not in edges
        edges[u] = observation

    reused = [None for _ in sequence]
    for run_id, observations in quality(REUSE):
        i = index[run_id]
        assert reused[i] is None
        reused[i] = observations
    retained = {}
    current = {}
    for i in sequence:
        current.update(direct[i])
        members = set(direct[i])
        for observation in reused[i] or ():
            u = owners[observation]
            assert current[u] == observation and u not in members
            members.add(u)
        assert len(members) <= target[i]
        if len(members) == target[i]:
            retained[i] = members
        else:
            assert not reused[i]
        for u, observation in transitions[i]["withdrawn"].items():
            assert current[u] == observation
    del reused

    # A missing streak fixes historical absences only over that exact streak.
    positive = [set(d) for d in direct]
    absent = [set() for _ in sequence]
    snapshots = defaultdict(dict)
    anchored = {}
    for database in ("early", "quality"):
        for s, token, first, last, since, misses, completion, state, observation in fetch(container, database, STATES):
            u = packed[token]
            cutoff = previous_end[s] if database == "early" else max(streams[s])
            f, l, c = when[s, first], when[s, last], index[completion]
            assert u in transitions[f]["new"] and f <= l <= c <= cutoff
            assert owners[observation] == u and u not in snapshots[cutoff]
            assert state in ("active", "withdrawn")
            if state == "active":
                assert c == cutoff
            else:
                assert u in transitions[c]["withdrawn"]
                anchored[c, u] = l+1
            assert misses == c-l
            assert (when[s, since] if since is not None else None) == (l+1 if misses else None)
            snapshots[cutoff][u] = (f, l, c, state, observation)
            positive[l].add(u)
            for j in range(l+1, c+1):
                absent[j].add(u)

    upper = [set() for _ in sequence]
    for stream in streams.values():
        alive = set()
        for i in stream:
            adds, back, gone = (set(transitions[i][tag]) for tag in ("new", "relisted", "withdrawn"))
            assert [len(adds), len(back), len(gone)] == records[i][5:]
            assert (adds | back).isdisjoint(alive) and gone <= alive
            alive |= adds | back
            assert len(alive) == target[i] + records[i][4]
            alive -= gone
            upper[i] = alive - absent[i]
            assert positive[i] <= upper[i] and len(positive[i]) <= target[i] <= len(upper[i])
            if i in retained:
                assert positive[i] <= retained[i] <= upper[i]

    # Exclude full manifests from reconstruction and check against them above.
    partial = set(sequence) - retained.keys()
    exact = {i for i in partial if target[i] in (len(positive[i]), len(upper[i]))}
    confirmed = sum(target[i] if i in exact else len(positive[i]) for i in partial)
    print("Explicit complete scans", len(retained), "memberships", sum(map(len, retained.values())))
    print("Incomplete scans", len(partial), "direct", sum(len(direct[i]) for i in partial),
          "including snapshot anchors", sum(len(positive[i]) for i in partial),
          "after exact complements", confirmed)

    # Additional assumption for the next comparison only. Count successful
    # source scans in the streak and use observed_at with microsecond precision.
    def triggers(i, j):
        return i-j >= 2 and records[i][2] - records[j][2] >= 86_400_000_000

    unanchored = []
    for i in sequence:
        for u in transitions[i]["withdrawn"]:
            if (i, u) in anchored:
                j = anchored[i, u]
                assert triggers(i, j) and not triggers(i-1, j)
            else:
                unanchored.append((i, u))

    # The latest legal beginning of a missed sequence forces an absence from
    # that point through withdrawal. Earlier starts need not be distinguishable.
    allowed = [r.copy() for r in upper]
    required = [r.copy() for r in positive]
    for i, stored in retained.items():
        required[i] = allowed[i] = stored
    while True:
        changed = False
        for i in partial:
            assert required[i] <= allowed[i] and len(required[i]) <= target[i] <= len(allowed[i])
            if len(allowed[i]) == target[i] and required[i] != allowed[i]:
                required[i] = allowed[i].copy()
                changed = True
            if len(required[i]) == target[i] and required[i] != allowed[i]:
                allowed[i] = required[i].copy()
                changed = True
        for i, u in unanchored:
            candidates = [
                j for j in range(min(streams[records[i][1]])+1, i)
                if triggers(i, j) and not triggers(i-1, j)
                and u in allowed[j-1] and all(u not in required[h] for h in range(j, i))
                and all(u not in transitions[h]["withdrawn"] for h in range(j-1, i))
            ]
            assert candidates
            j = max(candidates)
            if len(candidates) == 1 and u not in required[j-1]:
                assert j-1 not in retained
                required[j-1].add(u)
                changed = True
            for h in range(j, i):
                if u in allowed[h]:
                    assert h not in retained
                    allowed[h].remove(u)
                    changed = True
        if not changed:
            break

    conditional = {i for i in partial-exact if len(allowed[i]) == target[i]}
    unresolved = partial - exact - conditional
    print("Withdrawals with a saved start", len(anchored), "without a saved start", len(unanchored))
    print("Additional scans by snapshot or complement", len(exact), "policy-only", len(conditional))

    # Build two different schedules. Every residual absence can be allocated
    # to an ad available in both neighboring runs. No such ID is used twice.
    removed = [[set() for _ in sequence] for _ in range(2)]
    used = set()
    current.clear()
    for i in sequence:
        current.update(direct[i])
        if i in exact or i in conditional:
            yes = {u for u in allowed[i] if kind[current[u]]}
            print("Conditional" if i in conditional else "Exact", records[i][1],
                  "members", target[i], "direct", len(direct[i]), "business", len(yes),
                  "business direct", len(yes & direct[i].keys()))
        if i not in unresolved:
            continue
        assert records[i-1][1] == records[i][1] == records[i+1][1]
        free = (allowed[i] & allowed[i-1] & allowed[i+1]) - required[i] - used
        difference = len(allowed[i]) - target[i]
        assert difference > 0
        for schedule, segment in enumerate((True, False)):
            pool = sorted(u for u in free if kind[current[u]] is segment)
            assert len(pool) >= difference
            removed[schedule][i] = set(pool[:difference])
            used.update(removed[schedule][i])

    def replay(omissions):
        commercial = 0
        states = 0
        for stream in streams.values():
            first, last, streak, ended, pointer = {}, {}, {}, {}, {}
            active = set()
            for i in stream:
                seen = allowed[i] - omissions[i]
                assert len(seen) == target[i] and direct[i].keys() <= seen
                assert i not in retained or seen == retained[i]
                assert seen - first.keys() == transitions[i]["new"].keys()
                assert (seen & first.keys()) - active == transitions[i]["relisted"].keys()
                for u in transitions[i]["new"]:
                    first[u] = i
                for u in seen:
                    last[u] = i
                pointer.update(direct[i])
                commercial += sum(bool(kind[pointer[u]]) for u in seen)
                active |= seen
                skipped = active - seen
                assert len(skipped) == records[i][4]
                streak = {u: streak.get(u, i) for u in skipped}
                closed = {u for u in skipped if triggers(i, streak[u])}
                assert closed == transitions[i]["withdrawn"].keys()
                for u in closed:
                    ended[u] = i
                active -= closed
                if i in snapshots:
                    assert snapshots[i].keys() == first.keys()
                    for u, (f, l, c, status, observation) in snapshots[i].items():
                        assert first[u] == f and last[u] == l and pointer[u] == observation
                        assert (u in active) == (status == "active")
                        assert c == (i if u in active else ended[u])
                        if u in active:
                            assert streak.get(u) == (l+1 if c > l else None)
                    states += len(snapshots[i])
        return commercial, states

    left, right = map(replay, removed)
    different = {i for i in sequence if removed[0][i] != removed[1][i]}
    assert different == unresolved and left[1] == right[1]
    assert right[0] - left[0] == sum(len(v) for v in removed[0])
    print("Each witness matches", len(records), "scans", sum(target), "memberships",
          sum(map(len, direct)), "direct observations and", left[1], "snapshot states")
    print("Different memberships in", len(different), "scans. Difference in summed business counts",
          right[0] - left[0])


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Run without -O so consistency checks are active.")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--container", required=True, help="Name of the isolated local replay container")
    options = parser.parse_args()
    if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*", options.container):
        parser.error("Pass the local container name only.")
    mode = subprocess.check_output(
        ["docker", "inspect", "--type", "container", "--format", "{{.HostConfig.NetworkMode}}", options.container],
        text=True,
    )
    if mode.strip() != "none":
        parser.error("Expected the network-isolated disposable replay container.")
    main(options.container)
