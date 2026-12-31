"""Synthetic release transitions on both sides of the commercial road fix.

Only writes temporary schemas inside rolled-back transactions on the
socket-only quality restore. No historical offers or approvals participate.
"""
import json
import subprocess
import sys
import tempfile
from pathlib import Path

from metrics import render

ROOT = Path(__file__).resolve().parents[1]
INITIAL = "21f587e0aa94d8968a91a4c61ce3d42bae355c89"
FIXTURE = """
BEGIN;
SET LOCAL jit=off;
DO $$ BEGIN IF inet_server_addr() IS NOT NULL OR current_database()<>'quality'
 THEN RAISE EXCEPTION 'expected disposable socket-only historical restore'; END IF; END $$;
CREATE SCHEMA quality_synthetic;
SET LOCAL search_path=quality_synthetic,public;
CREATE TABLE offers(source text,external_id text,first_seen timestamptz,last_seen timestamptz DEFAULT now(),
 last_changed timestamptz,last_complete_run uuid,missing_count int DEFAULT 0,missing_since timestamptz,
 lifecycle text DEFAULT 'active',current_observation bigint,property_group uuid,
 match_generation bigint DEFAULT 0,location geometry(Point,4326),PRIMARY KEY(source,external_id));
CREATE TABLE offer_observations(id bigint PRIMARY KEY,canonical_url text,fields jsonb);
CREATE TABLE cadastre_current(dataset_id text);
CREATE TABLE cadastre_buildings(dataset_id text,building_id text,address text,geom geometry,purpose text);
CREATE TABLE sofiaplan_neighborhoods(properties jsonb,geom geometry);
INSERT INTO sofiaplan_neighborhoods VALUES ('{"kvname":"КВ. ТЕСТ"}',ST_MakeEnvelope(23.30,42.66,23.36,42.70,4326));
INSERT INTO cadastre_current VALUES ('a');
INSERT INTO cadastre_buildings SELECT label,'68134.1.2.3',name,ST_MakeEnvelope(23.32,42.68,23.321,42.681,4326),
 'Търговска сграда' FROM (VALUES ('a','бул. Тестова №17'),('b','бул. Тестова №17')) i(label,name);
INSERT INTO offers(source,external_id,current_observation) VALUES ('imot','1',1);
INSERT INTO offer_observations VALUES (1,'https://example.test/property-ul-testova',
 '{"property_type":"Магазин","neighborhood":"Тест","area_sqm":"75.00","price_eur":"2000.00",
   "transaction":"rent","period":"month","currency":"EUR"}');
CREATE TEMP TABLE results(label text PRIMARY KEY, want boolean, visible boolean, eligible boolean, pending boolean);
"""
APPROVE = r"""SELECT review_listing_location(fingerprint,'approve','test','synthetic positive control')
 FROM listing_location_candidates \g /dev/null
"""
RELEASE = r"SELECT release_location_rule('cadastre-id-v1','test') \g /dev/null"
EDITION = "UPDATE cadastre_current SET dataset_id='{}';"


def fixtures(path):
    """Run the same invented HTML through the actual parser in an isolated process."""
    sys.path.insert(0, path)
    from test_commercial_detail import URL, panel, photos
    clear = "ул. Тестова"
    numbered = clear + " №17"
    records = []
    for label, slug, heading, allow in (
        ("matched", "-ul-testova", clear, True),
        ("wrong_header_type", "-ul-testova", "бул. Тестова", False),
        ("wrong_header_name", "-ul-testova", "ул. Друга", False),
        ("multiple_headers", "-ul-testova", clear + "</div><div>пл. Друга", False),
        ("multiple_private", "", clear + "</div><div>пл. Друга", False),
        ("multiple_inline", "", clear + " и пл. Друга", False),
        ("number_then_second", "", numbered + "</div><div>площад Друга", False),
        ("private_match", "", clear, True),
        ("private_type", "", "бул. Тестова", False),
        ("private_name", "", "ул. Друга", False),
        ("no_header", "", None, True),
        ("uncorroborated_number", "-ul-328", "ул. 328", False),
        ("number_with_id", "", numbered, True),
        ("number_alone", "", numbered, True),
        ("number_mismatch", "", clear + " №19", False),
        ("same_address", "-ul-testova", clear, True),
        ("wrong_city_suffix", "-ul-testova", clear, False),
        ("wrong_suite", "", clear, False),
        ("other_office", "", clear, False),
        ("unscoped_number", "", clear, False),
        ("multi_registry_roads", "-ul-testova", clear, False),
        ("multi_registry_id_number", "", numbered, False),
        ("multi_registry_number_alone", "", numbered, False),
        ("multi_registry_label_address", "-ul-testova", clear, False),
        ("no_separator", "", numbered, False),
    ):
        url = URL.replace("-tsentar", "-test") + slug
        body = "" if label.endswith("number_alone") else "Сграда с идентификатор 68134.1.2.3"
        clause = {
            "same_address": "Адрес на магазина: " + numbered,
            "wrong_city_suffix": "Адрес на имота: ул. Втора №17, София",
            "wrong_suite": "Адрес на магазина: ул. Втора №17, офис 2",
            "other_office": "Адрес на офиса: ул. Втора №17",
            "unscoped_number": "ул. Втора №17",
        }.get(label)
        if clause:
            body += "; " + clause
        if label == "multi_registry_label_address":
            body = "Адрес на обекта: " + numbered
        html = panel(url=url, district="град София, Тест", price="2000", amount="2 000", area="75,00", body=body)
        html = html.replace(f"<div>{clear}</div>", f"<div>{heading}</div>" if heading else "")
        data = photos("imot", url, html, locations=True)["location"]
        if not data.get("commercial"):
            raise ValueError(f"unbound test fixture {label}")
        if body.startswith("Сграда с ") and data["category"] != "conflict" and data.get("building") != "68134.1.2.3":
            raise ValueError(f"test lost its building claim {label}")
        if label in ("same_address", "number_with_id", "number_alone") and data.get("address") != numbered:
            raise ValueError(f"test lost its numbered address {label}")
        records.append([label, url, data, allow])
    return records


def first_visits(source):
    with tempfile.TemporaryDirectory() as tmp:
        for module in ("gallery", "commercial_detail", "listing_fields", "location_evidence",
                       "recovery", "scrape_address", "test_commercial_detail"):
            (Path(tmp) / (module + ".py")).write_text(source("scraper/" + module + ".py"))
        cases = json.loads(subprocess.check_output([sys.executable, "-B", __file__, "--fixtures", tmp]))
    print("UPDATE cadastre_buildings SET address='ул. Тестова №17' WHERE dataset_id='a';")
    for n, (name, url, evidence, allow) in enumerate(cases, 10):
        if name == "multi_registry_roads":
            print("UPDATE cadastre_buildings SET address='гр. София, бул. Първи, ул. Тестова №17' WHERE dataset_id='a';")
        if name == "no_separator":
            print("UPDATE cadastre_buildings SET address='ул. Тестова 17' WHERE dataset_id='a';")
        value = json.dumps(evidence).replace("'", "''")
        print(f"""
INSERT INTO offer_observations SELECT {n},'{url}',fields FROM offer_observations WHERE id=1;
UPDATE offers SET current_observation={n};
EXECUTE visit('imot','1',{n},'{value}','{url}');
INSERT INTO results SELECT 'first_{name}',{name in ('matched','same_address')},
 (SELECT detail ? 'street_label' FROM current_commercial_evidence),{allow},
 EXISTS(SELECT FROM listing_location_candidates WHERE validation='pending');""")


def stage(revision):
    def source(name):
        if revision is None:
            return (ROOT / name).read_text()
        return subprocess.check_output(["git", "show", f"{revision}:{name}"], cwd=ROOT, text=True)
    print(FIXTURE)
    for name in ("000051_cadastre_search", "000061_listing_locations", "000072_commercial_evidence"):
        print(source(f"migrations/{name}.up.sql"))
    print("PREPARE visit(text,text,bigint,jsonb,text) AS")
    print(source("internal/handler/store_evidence.sql").rstrip(";\n") + ";")

    def visit(*, heading=True, contradict=False, vat="included"):
        note = {"rule": "imot-commercial-v1", "kind": "Магазин", "district": "Тест", "area": "75.00",
                "price": "2000.00", "floor": {"status": "absent"}, "vat": {"status": "structured", "value": vat}}
        if heading:
            note["street_label"] = "ул. Тестова"
        evidence = {"category": "building", "building": "68134.1.2.3", "rule": "imot-property-v3", "commercial": note}
        if contradict:
            evidence["address"] = "бул. Тестова №17"
        print(f"EXECUTE visit('imot','1',1,'{json.dumps(evidence)}','https://example.test/property-ul-testova');")

    def inspect(label, *, pending, visible=False):
        print(f"""
INSERT INTO results SELECT '{label}',{visible},(SELECT location IS NOT NULL FROM located_offers),{pending},
 EXISTS(SELECT FROM listing_location_candidates WHERE validation='pending');""")

    visit(heading=False)
    inspect("before_approval", pending=True)
    print(APPROVE, RELEASE, sep="\n")
    inspect("initial_review", pending=True, visible=True)
    print(EDITION.format("b"))
    inspect("id_new_edition", pending=False)
    print(EDITION.format("a"))
    inspect("id_restored_edition", pending=False)
    visit(heading=False)
    inspect("id_rechecked", pending=True)
    print(APPROVE)
    inspect("id_reviewed", pending=True, visible=True)
    visit()
    inspect("type_conflict", pending=False)
    visit(heading=False)
    inspect("missing_after_conflict", pending=False)
    visit()
    print("""UPDATE listing_location_evidence SET checked_at=clock_timestamp(),
 evidence='{"category":"building","building":"68134.1.2.3","rule":"imot-property-v3"}';""")
    inspect("legacy_after_conflict", pending=False)
    print("UPDATE cadastre_buildings SET address='ул. Тестова №17' WHERE dataset_id='a';")
    visit()
    inspect("fresh_alignment", pending=True)
    print(APPROVE)
    inspect("aligned_review", pending=True, visible=True)
    visit(vat="excluded")
    inspect("vat_only", pending=True, visible=True)
    visit(contradict=True)
    inspect("second_address_conflict", pending=False)
    visit()
    inspect("prior_evidence_returns", pending=True)
    print(APPROVE)
    inspect("fresh_review", pending=True, visible=True)
    print(EDITION.format("b"))
    inspect("changed_edition", pending=False)
    print(EDITION.format("a"))
    inspect("reverted_edition", pending=False)
    visit()
    inspect("rechecked_after_switch", pending=True)
    print(APPROVE)
    inspect("reviewed_after_switch", pending=True, visible=True)
    first_visits(source)
    print("""SELECT json_agg(to_jsonb(r) ORDER BY label) FROM results r;
DEALLOCATE visit;
ROLLBACK;""")


def summarize(rows, display):
    def classify(actual, label):
        return {"true_positive": sum(r[label] and r[actual] for r in rows),
                "false_positive": sum(not r[label] and r[actual] for r in rows),
                "true_negative": sum(not r[label] and not r[actual] for r in rows),
                "false_negative": sum(r[label] and not r[actual] for r in rows),
                "errors": [r["label"] for r in rows if r[label] != r[actual]]}
    return {display: classify("visible", "want"), "eligible_for_review": classify("pending", "eligible")}


if __name__ == "__main__":
    if "--fixtures" in sys.argv:
        print(json.dumps(fixtures(sys.argv[2])))
    elif "--summary" in sys.argv:
        # PostgreSQL pretty-prints JSON arrays over several lines.
        decoder = json.JSONDecoder()
        text = sys.stdin.read().strip()
        before, end = decoder.raw_decode(text)
        after = json.loads(text[end:])
        if (len(before) != 44 or [(r["label"], r["want"], r["eligible"]) for r in before] !=
                [(r["label"], r["want"], r["eligible"]) for r in after]):
            raise ValueError("mismatched release cases")
        result = {"initial": INITIAL}
        for suite, field in (("transitions", "display"), ("first_visit", "public_label")):
            results = {}
            for name, items in (("before", before), ("after", after)):
                rows = [r for r in items if r["label"].startswith("first_") == (suite == "first_visit")]
                if any(r["visible"] is None for r in rows):
                    raise ValueError("missing commercial evidence fixture")
                results[name] = summarize(rows, field)
            if any(case["errors"] for case in results["after"].values()):
                raise ValueError(f"stale release or positive control lost: {results['after']}")
            result[suite] = results
        print(render(result), end="")
    else:
        stage(INITIAL)
        stage(None)
