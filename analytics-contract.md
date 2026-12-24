# City rentals and sales analytics (additive)

Use the existing market endpoints and filters. Dates are Europe/Sofia; `from`
inclusive and `through` exclusive RFC3339. Omit both for All scans.
Additional property filters: `min_price` (EUR), `max_area` (m²), `min_rate`
(EUR/m²) and `vat` (`included`, `excluded`, `unknown`). Saved searches use
the same names. Historical pin and polygon filters return `unsupported`.

The `summary` and `activity` views return two scan coverage flags. `covered`
means at least one completed collection matched the portal and time filters.
`baseline_only` means every such scan was the first successful inventory for
its portal and scope. Both are false if no completed collection matched.
The first inventory suppresses initial `new` events. Property filters and
pagination do not change these flags.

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
