# City rentals and sales analytics (additive)

Use the existing market endpoints and filters. Dates are Europe/Sofia; `from`
inclusive and `through` exclusive RFC3339. Omit both for All scans.
Additional property filters: `min_price` (EUR), `max_area` (m²), `min_rate`
(EUR/m²) and `vat` (`included`, `excluded`, `unknown`). Saved searches use
the same names. Historical pin and polygon filters return `unsupported`.

For city commercial categories, current `mapped` counts, saved areas,
viewport grids and asking-map coverage use the same portal-point screen
as the browser. The screen runs before pagination, after choosing grouped
winners. Failed checks return null `lat` and `lng` plus a `hiddenPin`
reason. An offer remains discoverable under No pin. A valid coordinate is
still approximate. Original observations and prices are unchanged.
Candidates computed from a rejected coordinate are withheld. A separately
confirmed rental building or unit can still be displayed by the review UI.
The map uses the eligible portal point or a separately approved replacement
from migration 61. The same coverage check applies to both. An explicit
reviewer selection in the rental interface does not change the search
filters. The oblast uses its own rules.

Pass each drawn area as longitude and latitude pairs. A saved search may
omit the polygon or send an empty list. A populated polygon needs three
non-collinear points and at most 200 vertices. Saved and direct searches
include the boundary and apply to usable points only. The client follows
the server's edge order and double-precision cross product. Tiny differences
from exact geometry can occur at machine precision.

The `summary` and `activity` views return two scan coverage flags. `covered`
means at least one completed collection matched the portal and time filters.
`baseline_only` means every such scan was the first successful inventory for
its portal and scope. Both are false if no completed collection matched.
The first inventory suppresses initial `new` events. Property filters and
pagination do not change these flags.

## Listing observation dates

Listing cards expose `first_seen` and `scraped_at` as RFC3339 timestamps for
the first and last confirmed sightings of that portal's ad ID. An unchanged
scan advances `scraped_at`. A missed scan or withdrawal leaves it unchanged.
Price changes and relistings retain `first_seen`, so the observed span can
include gaps. The original portal publication date is unknown. Historical
rentals with only a baseline snapshot have a null `first_seen`.

## Comparable asking prices on an ad

`view=detail` includes `offers[0].asking` for the requested portal and offer ID.
This optional field is null when a reliable comparison is unavailable.

```ts
type AskingPeriod = {
  first_at: string; last_at: string
  first_eur: number; last_eur: number
  cuts: number; rises: number; first_cut_at: string | null
}
```

The period covers comparable fixed positive EUR asks on this source ad.
Rentals are monthly and sales are purchase amounts. The first point belongs
to the most recent comparable period. Relisting, changed collection scope,
changed property type, currency, VAT, area, floor or period, and ineligible
prices can reset it. Legacy baseline records and replay runs are excluded.
The last point uses the actual last sighting, including a confirmed unchanged
ad. Missed scans and withdrawals do not extend the period. At least two
distinct observation times are required. The summary uses the full period
even when the displayed history or recent events reach their row limits.
The client uses differences between Sofia calendar dates for elapsed days.

## Shop rental benchmarks

Request `/api/rental-offers?view=comparables&offer_source=imot&offer=123&band=20`
with the ad's portal and ID. The optional `band` accepts 10, 20 (default) or
30 percent on either side of the subject's area, including both boundaries.
The optional `source` filters peers while keeping the requested subject.
The comparison uses current inventory regardless of the user's price ceiling
or search page. Pagination with `limit` and `next_offer` affects only the
district ads returned in `offers`.

Both subject and peers must be active shops (`Shop` or `Магазин`) with no
missed scans, a stated district, one positive area and a fixed positive
monthly EUR rent. Starting prices, area ranges and USD asks are excluded.
VAT labels must match. A missing VAT label counts as `unknown`, so confirm
the basis before comparing total occupancy costs. Coordinates are optional.
District matching uses reviewed aliases. Each confirmed property group
contributes at most one ad. The subject and its group are excluded from both
samples. Unverified duplicates can still appear.

An absent or ineligible ad returns `comparison: null`. Eligible rental shops
return the following object. Sales and other property types keep their
existing comparison fields.

```ts
type ShopRentComparison = {
  district: string; category: 'Shop'; area: number; vat: 'included' | 'excluded' | 'unknown'
  rate: number; sample: number; portal_count: number
  oldest: string | null; latest: string | null
  p25: number | null; median: number | null; p75: number | null
  median_monthly_eur: number | null; monthly_delta_eur: number | null
  delta_pct: number | null; city_sample: number; city_median: number | null
}
```

`rate` and the quartiles use EUR/m²/month. The district `sample` counts
peers, `portal_count` counts distinct contributing portals, and `oldest`
and `latest` bound their last sightings. Both dates are null for zero peers.
Below ten district peers the quartiles, monthly reference and differences
are null. Otherwise multiply the district median by the subject's area and
round to cents for `median_monthly_eur`. Subtract that reference from the
actual ask for `monthly_delta_eur`. The same difference as a percentage of
the reference gives `delta_pct`, rounded to one decimal. Positive means above
the reference. These numbers describe advertised asking rents only.

`city_sample` applies the same rules across all districts, including local
peers. `city_median` requires at least ten such peers. When the local sample
is small, show this as a separately labeled Sofia reference. Never use it to
fill a district gap or calculate the subject's district price difference.

## City commercial detail evidence

These are optional review fields for the requested active ad. They do
not change the saved ad, inventory totals, group, location or asking
history. Treat missing, expired and unsupported evidence as unknown.

- `street_clue` in rental and sale detail is null or a street label from
  an active unpinned Imot.bg commercial offer's canonical URL. It has
  a transliterated `name`, a `kind` of `ul`, `bul` or `pl`, and
  `source: "imot_url"`. See the [location review rules](scraper/location_review.md#commercial-street-clues).
- `commercial_evidence` in rental and sale detail is null or a source
  check with `source` equal to `imot_detail`, `rule` equal to
  `imot-commercial-v1`, string `observation_id`, `checked_at` and
  `review_only` set to true. Require the exact current observation,
  active unplaced ad with no misses and both sighting and check within
  seven days. The nested `floor` and `vat` each carry a `status`.
  Only `structured` and provisional `text` can carry `value`.
  `absent`, `ambiguous`, `unparsed` and `conflict` withhold it.
  Floor zero means ground. `not_charged` is an explicit statement
  distinct from included and excluded. Never map this fourth state to
  a catalogue VAT filter, change the EUR ask or infer tax liability.
  Optional `street_label` retains the source spelling. A numeric street
  name requires matching registry evidence and a current `street_dataset`.
  Optional `attributes` can contain `storeys`, `gas`, `tec`, `construction`,
  `year` or a `commissioning` interval. An interval supplies no single year.
- Rental shop `possible_duplicates` contains at most one ad from a second portal.
  Active ungrouped shops must have no missed scans, a matching district
  alias, one identical area, the same fixed EUR monthly ask and the same VAT
  label. Unknown VAT may only match unknown VAT. A third matching ad,
  conflicting known floors or two known pins more than 100 m apart suppress
  the hint. Current detail can veto a conflicting or asymmetrically known
  treatment or level. A withheld coordinate on either offer also vetoes
  the pair. Detail cannot create a new pair or supply a peer's
  fields. Each result includes the other portal and ID, URL, area, price,
  VAT, floor, last sighting, optional distance in metres and `evidence` of
  `same_terms`, `same_floor` or `nearby_pins`. Review the other ad separately.

## Businesses near a selected point

Use `POST /api/rental-offers` with a single JSON object and no query string.

```json
{"view":"nearby","lat":"42.69","lng":"23.32"}
```

Coordinates are decimal strings inside the Sofia study bounds (latitude
42.55–42.85, longitude 23.15–23.60). The server reads the point for this
request only and sends `Cache-Control: private, no-store`. No ad ID is required.

The response has `radius: 500` in metres and a `categories` array for grocery
stores, barbershops, gyms and car washes. Each row has `category`, the total
usable `records` in the study area plus a boundary buffer, their `latest`
observation, a local `count` and up to ten nearest `businesses` with ID, name,
coordinates, rounded metres and `seen` time. Membership uses the unrounded
spherical distance including 500 m. Only operational records qualify.
No usable records yields a null count. Zero means no nearby businesses in
the available sample. Trading status and data completeness require verification.

## Site comparisons

Use the same private rental POST with one to five Sofia coordinates in
longitude, latitude order. Send the array as a JSON string within the body.
The handler rejects extra filters, query strings and sales requests. It
works in one read-only transaction and never saves the submitted pins.

```json
{"view":"site-analysis","pins":"[[23.32,42.69],[23.36,42.69]]"}
```

`analysed_at` dates the query. `radius` is 500 metres. The ordered `sites`
array uses one-based `index` values and preserves separate units at a shared
entrance. Each metric includes its `source`, `method` and a nullable `reason`.
Unknown dates remain null. Never add counts across overlapping circles.

- `categories` follows the nearby business rules above. `oldest` and `latest`
  describe the category sample across the study area, including its buffer.
- `population` estimates residents from the fraction of each local
  `population_grid` cell inside a 500 m buffer, assuming uniform distribution
  within cells. Areas use the European equal-area projection (EPSG 3035).
  `cells` and `coverage_pct` describe usable coverage. Overlap or missing
  coverage above a 1 m² tolerance suppresses `estimate` with
  `overlapping_cells` or `partial_coverage`. Absent data yields `no_data`.
  The import lacks a confirmed reference year. This cannot measure footfall.
- `transit` counts distinct GTFS stop/platform IDs and lists the nearest ten
  `stops` by straight-line distance. The optional `feed_start` and `feed_end`
  dates describe a single valid static feed. `service_date` remains null
  because this query cannot verify active routes or timetables.
- `parking` reports labelled SofiaPlan blue or green `zones` covering the pin.
  `records` counts usable labelled source polygons across both imports.
  The source tables mix colours. Use feature labels and withhold the result
  for unknown labels or `conflicting_zones`. An empty list means no mapped
  match in the two-colour sample. Verify local restrictions and availability.

## Aggregate analytics

`view=analytics` retains existing keys and adds:

```ts
type Rates = { n:number; low:number|null; median:number|null; high:number|null }
type Additions = {
  pricing: Rates & { offers:number; priced:number; span:number|null; p10:number|null; p90:number|null; total_median:number|null; total_n:number }
  by_type: (Rates & {category:string; count:number})[]
  reduced_listings: number | null
  reductions: {portal:string; external_id:string; neighborhood:string|null; largest:number; edits:number}[]
  duration: number[] // observed spans in days: <7, 7–29, 30–89, 90+
  histogram: { low:number; high:number; count:number }[]
  vat: (Rates & { terms:string; count:number })[]
  lifecycle: { active:number; missing:number; withdrawn:number }
  districts: (Rates & { name:string; count:number; unpinned:number; total_median:number|null; span:number|null; new_count:number; withdrawn:number; cuts:number })[]
  coverage: { source:string; first_day:string|null; last_day:string|null; days:number; completed:number; failed:number }[]
  previous_daily: { day:string; label:string; count:number }[]
  previous_scan_days: { day:string; completed:number; portals:number; baselines:number }[]
}
```

Previous arrays cover the immediately preceding equal number of Sofia calendar
days when both bounds supplied, otherwise empty. Coverage is selected period,
per portal, days with completed scans. Current grouped active inventory uses
positive exact EUR/m²; low/high = p25/p75. Histogram bins include lower bound,
last bin includes maximum. Missing is a subset of active (not yet withdrawn).
The activity total counts each cut. `reduced_listings` counts distinct
portal and ad ID pairs with a qualifying cut across the entire filtered
period, before limiting `reductions` to the ten largest. A period without
a comparable scan or explicit cut returns null. Activity still follows
current group winners, which can change when a different ad becomes primary.

Load independently: `view=analytics-history` with same filters; repeat with
`before_day=YYYY-MM-DD` equal to `next_day` until null. Newest pages first.

```ts
type History = {
  next_day:string|null
  history: (Rates & {
    day:string; source:string; active:number|null; observed_at:string|null; reused:number|null
    gap:null|'missing'|'sparse'|'scope'|'unsupported'
  })[]
}
```

Per-portal last completed scan per day, not deduplicated across portals.
With `pool=1` and no source filter, each day has one `source="all"` row.
Percentiles use the combined listing sample after property filters.
Any portal gap leaves the combined day blank.
Never sum partial days or average medians. Gap rows have null active/prices
and n=0. Historical pins, polygon and watch filters unsupported. Scope changes relative to the newest selected
scope are gaps. No interpolation. For historical comparison request the
preceding period separately.

`observed_at` is the latest contributing scan timestamp, even if an unchanged
ad's stored price was first seen earlier. `reused` counts matching ads whose
details were reused within `active`. It includes only ads seen again. A valid
empty filtered sample has zero active, reused and priced ads. Gap rows have
null `observed_at` and `reused`. The client preserves gaps as blank numbers in
CSV, including the priced sample, and writes the scan time with Sofia's UTC
offset. Activity and inventory coverage are reported separately.

## Scan membership and rollout

Apply migration 62 before running the new API or publisher. It grants INSERT
on `scan_reused_observations` to an existing `rental_publisher` that can
insert observations. Apply the updated publisher grants when provisioning a
new role. The API must be able to read the table.

New and changed ad details are stored in `offer_observations`. When Imot.bg
reuses unchanged details, the publisher records a sorted array of observation
IDs for that run in the same transaction. Each reference must resolve to the
same portal and ad in an earlier successful run. No array is needed when
every listing has its own new observation.

History and trends check the recorded scan total, distinct ad IDs and all
reused references before applying property filters. Incomplete legacy scans
remain sparse. Today's inventory cannot establish which ads were seen on
an earlier date. Retain the referenced observations for as long as scan
history is needed. The down migration drops the arrays and would leave
affected snapshots sparse. Rolling back application code alone preserves them.

## Optional analytics projections

Both city endpoints accept `part` alongside `view=analytics` in the GET query
or POST filter body. Omitting `part` keeps the full response. Older servers
ignore it and return all fields. The `X-Market-View` header remains `analytics`.

| Part | Returned fields | Use |
| --- | --- | --- |
| `overview` | All original analytics fields except `trends` | Initial load and filter changes |
| `trends` | `version`, `trends` | Expand same-listing prices using the overview filters |
| `comparison` | `version`, `coverage`, `daily`, `scan_days` | Request just the comparison window with its own date bounds |

Use the same market and filters on every part. Ignore delayed trend results
after a filter change or version mismatch. For a full calendar comparison,
reuse `previous_daily` and `previous_scan_days` if the bounds match and the
combined results are below the 6,000 activity and 3,000 scan row caps.
Rolling and partial-day comparisons still need explicit bounds. Snapshot
history remains separately paginated. Send watch filters in the POST body.

## Private retail sites

Migration 64 creates a separate store of site documents. It has no foreign
key to the public listings, so ad withdrawal and a change of primary ad
leave a site intact. The UI can explicitly save another source snapshot.
Users decide which ads belong to a unit. Changes in a private rent assumption
or in a linked ad never enter the market event stream.

The frontend proxy forwards the bearer token for GET and POST on
`/api/retail-sites`. The service verifies the session signature against the
configured Clerk issuer and requires an allowed application origin, session
ID, subject and expiration. No public or local guest API is provided.
Browser-only local preview is separate from signed sessions.

- GET returns `account` and `result`, the current account's rows ordered
  by most recent update. Each row has an ID, revision, update time and data.
- POST accepts `account`, `id` (UUID v4), `revision` and `data`. The
  account is checked against the session subject to catch a changed session.
  Revision zero creates a new row. An edit must supply the last saved revision.
  Successful responses contain the new row. A stale revision or duplicate
  creation returns 409. Never automatically overwrite another edit.
- The version 1 document includes independent source snapshots, evidence and
  prior locations, fit checks, costs, visits, tasks, decisions and private text.
  Confirmed points require evidence, date and reviewer. A location can be
  unknown. Saved points must fall inside the Sofia analysis bounds.
- Limits are 200 sites per account including archived sites, 64 KiB of data
  per document and 70 KiB per POST. Invalid data returns 400, an absent or
  invalid session 401, a changed account 403, the account limit 422 and an
  unavailable key service or database 503. Responses request private no-store
  caching. Never include these documents in shared reports or analytics.
