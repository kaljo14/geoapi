# City rentals and sales analytics (additive)

Use the existing market endpoints and filters. Dates are Europe/Sofia; `from`
inclusive and `through` exclusive RFC3339. Omit both for All scans.
Additional property filters: `min_price` (EUR), `max_area` (m²), `min_rate`
(EUR/m²) and `vat` (`included`, `excluded`, `unknown`). Saved searches use
the same names. Historical pin and polygon filters return `unsupported`.

`view=analytics` retains existing keys and adds:

```ts
type Rates = { n:number; low:number|null; median:number|null; high:number|null }
type Additions = {
  pricing: Rates & { offers:number; priced:number; span:number|null; p10:number|null; p90:number|null; total_median:number|null; total_n:number }
  by_type: (Rates & {category:string; count:number})[]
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

Load independently: `view=analytics-history` with same filters; repeat with
`before_day=YYYY-MM-DD` equal to `next_day` until null. Newest pages first.

```ts
type History = {
  next_day:string|null
  history: (Rates & {
    day:string; source:string; active:number|null
    gap:null|'missing'|'sparse'|'scope'|'unsupported'
  })[]
}
```

Per-portal last completed scan per day, not deduplicated across portals.
With `pool=1` and no source filter, each day has one `source="all"` row.
Percentiles use the combined listing sample after property filters.
Any portal gap leaves the combined day blank.
Never sum partial days or average medians. Gap rows have null active/prices
and n=0. Historical pins, polygon and watch filters unsupported. Sparse scans
omit unchanged observations. Scope changes relative to the newest selected
scope are gaps. No interpolation. For historical comparison request the
preceding period separately.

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
