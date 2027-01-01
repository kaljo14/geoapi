# Sofia listing location review

Migration 61 creates the evidence, review and release tables. No location rule starts enabled. The gallery collector reads Imot.bg city property evidence during normal visits. This requires `COLLECT_GALLERIES=1`. Existing galleries are checked on their regular refresh schedule. On-demand gallery reads return only the photo array. No description or page HTML is stored.

## Commercial street clues

The city rental or sale detail response can include `offers[0].street_clue`. The API reads the existing canonical Imot.bg link for an active, unpinned commercial offer seen on its most recent scan. It verifies the portal, city, district, transaction, property type and listing ID. A link ending in `banishora-bul-hristo-botev` yields `{"kind":"bul","name":"hristo botev","source":"imot_url"}`. The other supported labels are `ul` for street and `pl` for square. The text retains the link's transliteration. Blocks, multiple street markers and unsupported links yield null. Only three named dates pass the numeric URL guard. A contradictory or unavailable v3 check on the current observation suppresses the clue.

Use the clue to ask the advertiser which street and entrance to verify. It changes no coordinates, district assignments, review decisions or proximity calculations. A read-only local check found eligible labels on 229 of 652 active Imot.bg rental shops. Nine of 34 shops between 90 and 110 m² asking at most €2,000 monthly had a label. These are sample counts for links, with no additional pins.

The gallery extractor also recognizes an explicitly labelled, numbered property address such as `Адрес на магазина: бул. „Витоша“ 21а`. Without the № sign, it requires a quoted street name with letters and a single building number in a complete property-address clause. It marks this evidence `imot-property-v3` and passes it through the existing offline review process. This extraction is independent of URL clues. Number ranges and text mentioning nearby landmarks do not establish an address.

## Commercial detail checks

Migration 72 stores separate, dated review fields alongside the location check. The worker validates the page against the exact current observation, including URL, area, district, category, price, currency, period and operation. A failed binding cannot supply an address or point. Lease and building attributes are excluded from the location evidence hash. A validated street on a precise claim is spatial evidence. An incompatible or unresolvable street name or type on the claimed address or registered building blocks the proposal and invalidates any earlier approval. The current view withholds stale checks and flags disagreement with saved terms. A short numbered street can appear in the source spelling only when there is a matching property header and district-specific cadastral evidence. This supplies no house number.

When the location has a single readable primary heading and the URL has no street, the heading may challenge a building privately. It cannot produce a public label. A second road, a competing office address, an ambiguous number or multiple registered streets must remain unresolved. Edition changes invalidate prior spatial checks. A later payload omitting a previously checked street cannot silently clear the hold. A newly aligned claim requires a new review. Changes in price annotations alone cannot release or revoke an approval.

On upgrade, migration 72 keeps the original unbound commercial claim and places it on `legacy_hold`. A newly bound check against the current observation and edition is required before review. Existing approval hashes cannot release it. An old collector rewriting a precise claim will hold it again. Upgrade the gallery worker and API together. After a reader or edition change, inspect validation and the current evidence hash before acting. Avoid reviewing a point using an old queue entry.

See the [detail field contract](../analytics-contract.md#city-commercial-detail-evidence) and [full audit](../quality/REPORT.md). The gallery collector uses its existing schedule. Do not initialize a rule release, force a city crawl or ingest the private benchmark queues. To back out, stop the new worker, revert the API and frontend together and retain migration 72 until all consumers have been reverted. Its down migration discards supplemental detail columns. It records a `remove` decision on already invalidated commercial approvals to prevent an old writer from reviving them. It preserves current and unrelated approvals. Once the older rules resume, an unbound claim can again appear in the review list. Recheck it manually before any approval.

## Audit

From the API repository, run the following against a local snapshot with the scraper dependencies installed. Use a private destination for audit IDs. Requests run serially through the existing reader and respect its robots and crawl-delay checks. A failed or throttled request stops collection.

```sh
umask 077
psql -XAt -v ON_ERROR_STOP=1 "$DATABASE_URL" -f scraper/location_sample.sql |
  python3 -B scraper/audit_locations.py > location-audit.jsonl
```

The sample interleaves markets and spreads selection across property types, neighborhoods and URL hints. The reader stops at 100 accessible listings per market, with 25 reserves. To resume, pass the previous JSONL file as the first argument and write to a new file. Only listing identifiers, market, URL hint flag and outcome are retained. The categories describe what the extractor recognized. A street mention can refer to a nearby landmark.

The 23 December 2026 pilot examined 208 distinct listings from the local inventory. Seven rentals and one sale were unavailable. Among the 100 readable rentals, 52 had street hints and 48 had generic address information only. For the 100 readable sales those figures were 53 and 47. URL hints were present on 35 rentals and 34 sales. No page supplied a recognized property point, explicit building ID or full street address with the number sign. This stratified sample cannot establish a portal-wide rate.

## Review and release

Run these queries in psql as a trusted database operator. Keep the queue off the public API. The candidate query uses the current dataset and neighborhood geometry, so run it outside interactive map requests.

```sql
SELECT source, evidence->>'category' AS category, count(*)
FROM listing_location_evidence GROUP BY 1,2 ORDER BY 1,2;

SELECT c.source,c.external_id,c.canonical_url,c.district,c.validation,c.rule,
       c.building_id,c.donor_source,c.donor_id,c.evidence,
       ST_AsText(c.pt) AS proposed_point,c.fingerprint,r.decision
FROM listing_location_candidates c
LEFT JOIN latest_location_reviews r USING(source,external_id,fingerprint)
ORDER BY c.rule,c.source,c.external_id;
```

Check the published listing, property identity, exact district and point independently. Verify that a numbered address identifies the property itself. Agency addresses and nearby landmarks are invalid. When reviewing a shared point, verify both ads and the existing property group. A building point is the cadastral footprint's point on surface and conveys no unit-level precision.

Use psql variables for a single inspected proposal. An approval requires the current fingerprint and a pending validation result. A rejection holds the entire rule version. A removal withdraws an earlier approval even after the evidence changes. Choose one decision per review.

```sql
SELECT review_listing_location(:'fingerprint', :'decision', :'reviewer', :'reason');
```

Use `approve`, `reject` or `remove`. Review the first 100 eligible proposals per rule or all when fewer are available. After a successful manual trial, a separate operator action releases that rule. Release only publishes individually approved points. A rejected rule needs investigation and a corrected rule version before reuse.

```sql
SELECT release_location_rule(:'rule', :'reviewer');
```

To immediately disable all derived points for a rule while keeping decisions and source observations, delete its entry from `listing_location_releases`. For rollback, restore the previous application before dropping the new views. Preserve evidence and reviews before running the down migration, which removes these tables.
