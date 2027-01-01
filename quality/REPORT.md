# Sofia commercial listings · evidence audit

**Decision for the 30 December 2026 snapshot** · Show current, attributed facts alongside the original offer. Keep location, parcel, unit and duplicate decisions behind review. This is a replay of local backups and bounded source checks from 31 December. Production data, collection schedules, releases and asking prices are unchanged.

[Run the benchmarks](README.md) · [Field scores](results/outcomes.json) · [Collector controls](results/regressions.json) · [Independent review](review/independent-supplement.md) · [Review queue totals](results/triage.json)

## What changes for a searcher

In a search for a **50–150 m² shop for rent, up to €2,000 per month**, 204 results qualify. Only 20 had a floor and 63 a VAT treatment. The additional evidence supports **161 floors and 184 VAT treatments** after withholding disputes. Of those treatments, 86 specify included or excluded and 98 explicitly say no VAT is charged. The distinction matters for comparing prices. We made no tax calculation. Six offers have approximate points. Only one has all three fields. **No new point, entrance, building, parcel or unit has been assigned.**

| Same offer set | N | Floors before → after | VAT treatment before → after | Saved approximate points | All three before → after |
|---|---:|---:|---:|---:|---:|
| Commercial inventory | 7,283 | 3,478 → 3,775 | 3,447 → 3,715 | 46 | 6 → 6 |
| Rental | 4,709 | 2,753 → 2,961 | 2,787 → 2,959 | 46 | 6 → 6 |
| Sale | 2,574 | 725 → 814 | 660 → 756 | 0 | 0 → 0 |
| Shop pilot above, subset of rentals | 204 | 20 → 161 | 63 → 184 | 6 | 1 → 1 |
| Matched source checks, overlapping subset | 491 | 88 → 385 | 212 → 480 | 0 | 0 → 0 |

All 298 newly supported floors were labelled ground floor, a frequent omission in catalogue rows. Of 269 additional VAT treatments, 65 were included or excluded and 204 were explicitly not charged. One pre-existing floor and one pre-existing VAT term are disputed. Their stored values remain in history. Excluding them explains the net changes of +297 and +268. These counts describe the evidence available **if the checked pages were freshly processed together**. There is no full-inventory extrapolation. Saved fields elsewhere can still be wrong.

Of the 46 saved points, **42 pass the map checks**, including five of six in the shop pilot. The four withheld points have neither a usable level nor a VAT treatment. The all-three counts are unchanged if restricted to points passing the checks. No displayed point is a verified entrance.

### Counting rules

* Use the app's grouped, active city offers across its 28 commercial types. Keep original eligibility, ranking, prices, districts, currencies, active misses, repost handling and known approximations. Exclude the surrounding oblast, homes, land, parking and categories outside this filter. A result is an offer, potentially one of several for the same property. The check key is source, listing ID and the specific observation.
* A floor is one explicit level, including zero. A VAT treatment is an explicit inclusion, exclusion or non-charge. A point requires an existing latitude and longitude. An area outline, street, reference intersection or text clue contributes zero points. The all-three measure requires a floor, a treatment and an existing point, even when approximate.
* Coverage is outputs divided by the fixed scope. For discrete labels, exact means same value and type. Wrong means emitted and inconsistent with a readable reference. A missing reference is **unsupported**, separately counted. An abstention on a readable reference is a miss. Label agreement is exact / (exact + wrong). Label recall is exact / readable. Undefined rates stay null. The synthetic controls also have explicit negative cases, so a false positive there means an assertion that should have been withheld. Name collisions, spatial mismatches, candidate-set failures and confirmed errors are separate measures.
* The reference tests transcription. A second parser read literal primary labels, an alternate price panel and visible Cyrillic street headings. Some evidence comes from the same publisher, markup or repeated ad. Later guards consume the alternate panel too. Agreement cannot verify an agent's claims, an actual lease, a unit, an entrance or VAT liability. We have **no representative independently surveyed property labels**. Physical accuracy and false-positive rates for real placements and duplicates remain unknown. Absence of new placements is abstention.

## Baseline and change over time

| As of latest underlying observations | Commercial rent / sale | Shop rentals | Pilot | Floors | VAT known | Points | All three |
|---|---:|---:|---:|---:|---:|---:|---:|
| 16 Dec · two identical small exports | 62 / 0 | 31 | 8 | 3 | 1 | 5 | 0 |
| 19 Dec · older development copy | 4,807 / 2,584 | 691 | 205 | 22 | 67 | 5 | 1 |
| 22 Dec · earlier city copy | 4,870 / 2,612 | 703 | 212 | 21 | 69 | 6 | 1 |
| 30 Dec · main evaluation | 4,709 / 2,574 | 661 | 204 | 20 | 63 | 6 | 1 |

The last four columns refer to the pilot. Differences in inventory and source coverage prevent a causal time comparison. The Dec 28 filename contains older data than the Dec 23 filename. The two small copies count once. For narrower searches on 30 Dec, 55 shops in the pilot's core districts had 5 floors, 14 VAT terms and 2 points, none with all three. For 30–60 m² up to €1,900, the respective totals were 14, 33 and 4 of 142, two complete.

| Saved source | Offers | Floors | VAT included or excluded | Approximate points | Pilot |
|---|---:|---:|---:|---:|---:|
| Imot rentals | 4,633 | 2,716 | 2,781 | 0 | 192 |
| Address rentals | 49 | 12 | 0 | 30 | 7 |
| BulgarianProperties rentals | 16 | 14 | 6 | 16 | 2 |
| Home2U rentals | 11 | 11 | 0 | 0 | 3 |
| Imot sales | 2,574 | 725 | 660 | 0 | 0 |

4,606 rentals and 2,503 sales have a price. 46 rentals and 19 sales have an active miss. Missing does not mean withdrawn. No commercial winner had a retained address. Neither a description nor address text was available to reparse in the 709,812 main observations. The location table held 2,002 current street-marker records, 1,352 generic, three building and one conflict. Another 3,800 pointed at other observations and 125 were absent. A marker supplies no street string. Neither a shared URL nor a matching business fingerprint refreshes old evidence.

See [inventory](results/inventory.json), [small exports](results/origin.json), [run health](results/health.json) and [time series](results/timeline.json).

## Where the losses arise

### Collection and lineage

* The city Imot rental reader completed 18 of 24 runs. Its last attempt failed around 13:00 UTC on 30 Dec, after the last good run at 10:00. Sales completed 74 of 82. The failure label collapsed collection and validation. No retained scan artifact was referenced by any of the 663 runs. Saved observations plus recorded reuse reconcile only 10 of 18 rental and 45 of 74 sales successes. Do not treat the other 37 as complete point-in-time inventories. The timeline tests membership and same-ID continuity separately. Earlier failed pages cannot be reconstructed. Typed, allowlisted failure categories now distinguish access, throttling, fetch, movement, coverage, price, scope, format and Go validation without saving the body or stderr.
* Address, BulgarianProperties and Home2U completed all 31, 28 and 24 city rental runs respectively. The saved Imoti rental presence in older data is absent here. Other sale catalogues serve residential categories in this snapshot. Only Imot supplies commercial sales. New access or broader catalogues would change the denominator.
* The card reader used the early numeric floor slot and a narrow VAT suffix. Ground-floor words in the same slot and explicit non-charge on the detail page were lost. The v1 scan format only has included, excluded and unknown. We keep it compatible. The distinct non-charge claim travels in attributed detail evidence. Unknown is never a synonym for zero. Detail cannot change asking prices, market events, withdrawal logic, repost keys or user review state.
* In the separate 10-page catalogue audit, 38 commercial cards were visible, 37 bound to saved terms. Readable levels went from 16 to 27 on those same 37. In the 36 with detail references, 15/26 became 26/26, no wrong labels and ten blanks in both inputs. One numeric result had no independent check. Of those 36, 21 carried excluded VAT. Detail resolved the other 15 into 14 not charged and one included. Two IDs overlap the main cohort. Card gains are **never added** to detail gains. On the 34 additional distinct matched IDs, separate retained detail fields support 15 → 25/25 labelled floors and 19 → 34/34 VAT terms. Ten more floors and 15 VAT treatments have no reference mismatches. These earlier checks lack the complete worker payload and exact detail timestamps. They are reported separately in `outcomes.separate_cards`.
* The other collectors had little usable historical text. Address now requires complete, unambiguous levels, scopes map extraction and invalidates obsolete map cache records. An unavailable cache cannot abort a valid observation. Home2U and Imoti guard ranges and contradictory levels. BulgarianProperties rejects ambiguous size/level, multiple tax contexts, hidden or unrelated map widgets and agency locations. These are control-tested safety changes. There is no paired new live yield estimate on those portals.

### Recovering missing scan membership

The raw history verifies **55 of 92** completed Imot city scans. The backup comparison and recorded absences identify three more whole scans, taking the total to **58 of 92**. This restores 90,993 previously unrecorded memberships, including 9,904 commercial memberships. These are repeated sightings across time. They add no offers to the 30 December inventory. The original databases and the [direct timeline](results/timeline.json) remain unchanged.

| Successful scan, UTC | All members | Direct observations | Commercial | Shops | With floor | VAT included or excluded | URL clues | Evidence |
|---|---:|---:|---:|---:|---:|---:|---:|---|
| 19 Dec 17:20 sale | 37,038 | 20 | 2,580 | 895 | 726 | 666 | 729 | All 17 absences identified |
| 22 Dec 13:00 rental | 16,991 | 82 | 4,742 | 653 | 2,749 | 2,826 | 1,767 | Last-seen snapshot |
| 22 Dec 14:20 sale | 37,193 | 127 | 2,595 | 902 | 732 | 673 | 734 | Last-seen snapshot |
| 23 Dec 20:20 sale, **conditional only** | 37,277 | 36,479 | 2,604 | 906 | 737 | 673 | 734 | Withdrawals at the historical threshold |

Across the 37 incomplete scans, 55,691 direct observations plus exact last sightings identify 110,885 of 1,212,588 memberships. Filling only sets with every absence accounted for increases this to 147,863. The preserved 22 December prefix matches on 28 run UUIDs, their full stored records, all 55,802 observations including media and all entry and withdrawal events. The 19 December development copy shares 27,460 integer observation IDs with the later database, but **zero matching rows or runs**. It is excluded from recovery. For each admitted checkpoint we check source, observation, successful run time, last complete run, lifecycle, consecutive misses and total count. A missing ad also advances its last complete run. Using that field as a sighting would be wrong.

To test the reconstruction, we hid all 53 reuse lists and scored predictions against the saved memberships. The other two complete scans are the initial full imports. The test spans 1,775,351 memberships of all types, 154,832 commercial. The records overlap across time. The snapshot tier uses only the checkpoint sets. The next tier also uses earlier last-seen and consecutive absence records. The last tier assumes the historical withdrawal policy throughout.

| Masked comparison | Full sets recovered | All required IDs / total | Commercial required IDs / total | Wrong inclusions / exclusions | Excess commercial IDs if every possible ad were included |
|---|---:|---:|---:|---:|---:|
| Direct and lifecycle events | 0 | 6,737 (0.38%) | 643 (0.42%) | 0 / 0 | 1,211 |
| Also exact checkpoints | 2 | 59,257 (3.34%) | 7,716 (4.98%) | 0 / 0 | 1,146 |
| Also earlier clocks and totals | 2 | 60,854 (3.43%) | 7,929 (5.12%) | 0 / 0 | 73 |
| Also historical withdrawal policy | 12 | 428,116 (24.11%) | 33,492 (21.63%) | 0 / 0 | 23 |

The 318 count intervals at each step contained their references. Ten full sets under the last rule were interior scans. Precision on required IDs was 100% in these masked tests. All other candidates remain unresolved. Without the rule the first three recovered scans have complete membership. The 23 December scan retains **2,598–2,604** possible commercial members. Six later withdrawals close that gap only if three consecutive misses spanning at least 24 hours, measured at observation time, governed every withdrawal. No rule-dependent member list is exported.

An [independent reconstruction](review/scan_ambiguity.py) exhibits two different histories. Both reproduce all 3,041,895 scan memberships by total, all 116,384 direct observations, all 55 retained sets, lifecycle transitions and 111,898 stored offer states. They differ in every one of the other 33 scans. Their summed commercial counts differ by 173, the entire residual width under this policy. Neither history purports to reconstruct unretained pages or their original content digests. The [per-scan ranges](results/membership.json) and offline viewer preserve this uncertainty. The three extra scans are assessed separately against later readable fields only for the exact same observation. No later text is backdated.

### Same-ID measurement

The detailed replay joins the latest attempted check per ID, including later failures. The 503 distinct checks are deliberately enriched for shops, rare clues and known gaps. Ten no longer supplied a live offer, one had changed terms, one failed identity or price binding. Of the 491 matched, 333 are rentals and 158 sales. **6,780 rows are outside the 503-case worker experiment.** Of those, 34 have a separate matched catalogue check. That leaves 6,746 with neither type of detail check. Failures and other unexamined rows keep their saved baseline, with no added fact.

| Cumulative experiment on 7,283 | Floors | VAT included/excluded | Explicit non-charge | Treatments | Floor exact / 386 | VAT exact / 487 | Wrong / unsupported on matches |
|---|---:|---:|---:|---:|---:|---:|---:|
| Saved catalogue | 3,478 | 3,447 | 0 | 3,447 | 88 | 212 | 0 / 0 |
| Add primary level | 3,776 | 3,447 | 0 | 3,447 | 386 | 212 | 0 / 0 |
| Add binary price notes | 3,776 | 3,514 | 0 | 3,514 | 386 | 279 | 0 / 0 |
| Separate non-charge | 3,776 | 3,514 | 208 | 3,722 | 386 | 487 | 0 / 0 |
| Withhold new conflicts | 3,776 | 3,512 | 204 | 3,716 | 386 | 481 | 0 / 0 |
| Also accept text, experiment only | 3,776 | 3,514 | 204 | 3,718 | 386 | 481 | 0 / 2 |
| Also flag disputed saved values | 3,775 | 3,513 | 204 | 3,717 | 385 | 480 | 0 / 2 |
| **Undisputed, structured** | **3,775** | **3,511** | **204** | **3,715** | **385** | **480** | **0 / 0** |

The labels cover 386/491 levels and 487/491 VAT treatments. Accuracy conditional on a readable, emitted label was 88/88 → 385/385 and 212/212 → 480/480. Among previously missing fields with a readable reference, 298/298 new levels agree and 269/275 VAT terms are recovered with six abstentions. Seven VAT conflicts and one level conflict across the whole matched set explain why the preferred policy accepts less than an unguarded panel. The quote in another part of the ad can contradict an otherwise correctly transcribed panel. Above, wrong and unsupported measure the matched checks only. Saved coverage elsewhere has no such reference.

The final pilot state splits cleanly. Of the 204 floors, 19 remain saved without dispute, 142 are additions, one conflicts, 19 have no label or useful floor mention in the matched source, 11 mention a level without a label and 12 lack a usable check. For VAT, 63 remain saved, 121 are additions, four conflict and 16 lack a usable check. The oldest and newest saved terms do not get combined to fill a gap.

### Challenge design and limits

| Source check | Denominator | What it tested | Result |
|---|---:|---|---|
| First pass and confirmation | 285 | 191 non-missed pilot ads, 40 rental controls, 50 sale controls, four location exceptions | 278 matched. 216/217 level labels and 274/278 VAT labels, one and four held |
| Date streets | 15 | Three dates written as street names | Checked separately from short numbers |
| Prespecified new controls | 80 | Eight per market and category, excluding earlier samples and card checks | 80 matched. 66/66 level, 77/78 VAT, 30/30 named URL clues |
| Numeric streets | 13 | Three also in pilot, no pooling | 12 readable headings. Nine meet extra registry tests |
| Context revisit | 48 | Repeated challenge cases | Two weak prose floors removed. Two unlabelled VAT notes stay provisional |
| Availability and price | 16 repeats and 40 new | Revisions evaluated on the same live response in the 40 | 38/40 matched. All three readers gave the same decisions. 9 → 32/32 floors and 16 → 38/38 VAT |
| Archive-selected new cases | 53 | 37 rentals, 16 sales, unchanged terms | 53 matched. 9 → 40/40 level, 31 → 50/51 VAT |
| Building fields | 29 repeats, 20 new sales, 25 repeats | Paired visibility, mixed-script labels and construction formats | See below. Rechecks replace earlier versions even on failure |
| Transaction and page layout | 40 repeats | Same 20 rental and 20 sale observations as the price check, no replacements | 38 comparable bodies, two unavailable. No changed results on the 38 |

The first 390 unique attempts use the main, date and validation sets with overlaps removed. New sets of 40, 53 and 20 raise this to 503. Repeated pages do not inflate the denominator. The first 153 confirmations predate later visibility and text-range hardening. Additional forms were inspected to diagnose format losses. Paired checks and synthetic controls cover later revisions, including tenancy language, **without pretending every archived page was rerun on the last code**. Raw source HTML, gallery content, contact fields and free-text descriptions were not retained. The reproducible offline material is normalized evidence, independent reference fields, synthetic fixtures and pinned reader revisions. Rechecking live pages later changes the experiment.

See [anonymous cells](results/observations.json), [field stages](results/outcomes.json), [study selection](results/study.json), [worker replay](results/followup.json) and [attribute tests](results/attributes.json).

On the later layout check, readers `924665b` and `d2d8a7a` ran on each of the 38 available responses in memory. Both agreed with 32 floor labels, 38 VAT treatments, 13 headings, 20 construction types, 14 commissioning intervals, 32 storey counts, 15 gas and 23 heating labels. Neither read a construction year. There were no mismatches or extra claims on these fields. The two unavailable pages supplied no reading. The retained codes cannot establish how the **subsequent** visibility and nested-offer guards would have behaved on those same pages.

## Bulgarian, structured fields and identity

The Imot reader binds the canonical URL, offer identity, transaction, property kind, district and visible primary panel to the same observation. It uses structured price, currency, SKU, term, status, date and business fields as consistency checks. The commercial parser excludes seller, agency, hidden, adjacent and unrelated product blocks. A structurally valid [Offer](https://schema.org/Offer), [availability](https://schema.org/ItemAvailability) or [unit price](https://schema.org/UnitPriceSpecification) alone cannot establish the property address. Historical, annual, per-metre and different-currency quotes must not silently become current monthly totals. Contradictions block the affected fact or the entire binding.

* `Партер от 5` separates the unit's ground floor from five building storeys. Basement, mezzanine, an entrance on another level and multi-level space require different handling. Whole label matching and context guards suppress stray numbers, repeated values for different units, ranges, future plans and negations. A newly readable level cannot create an Imot repost merge.
* `Цената е с ДДС`, `без ДДС` and `Не се начислява ДДС` express different claims. Separate maintenance charges, historical rent, a tenant's lease in an investment sale and adjacent offers cannot determine the subject price. A second conflicting panel is a reason to abstain. A provisional statement carries its text status to the client.
* A stated [business function](https://schema.org/businessFunction) must agree with the transaction on the page. Absence contributes no evidence. Only a single matching primary [Offer](https://schema.org/Offer) with the expected product and price can supply terms. A duplicate key, inactive script, competing offer for the same item, or contradictory status can also veto a location proposal. Alternative type spellings, lists and nested product offers can block an assertion but never establish it. An unidentified secondary offer may also cause an abstention.
* The title and visible text can veto a claim even if part of the description is hidden. Partial descriptions never supply new values. The reader checks explicit Bulgarian status language and distinguishes an already let rental from a sale with a tenant. It only sees local markup and supported inline styles. External CSS, rendered script state, arbitrary JSON-LD aliases and paraphrases outside the grammar remain untested.
* The 29 paired format checks recovered 20/20 heating labels from mixed-script ТЕЦ and two explicit years. Construction went from 0 to 2/15, gas stayed at 15/15 and storeys at 26/26. On 20 previously unseen sales the additional grammar recovered 9/16 construction labels and 9/10 commissioning intervals, with the ten storey, six heating and one gas readings unchanged. On the final 25 targeted repeats, material went from 7 to 20/20, commissioning stayed at 7/8 and five unclassified constructions stayed unknown. Planned delivery is never a completed construction year.
* On 73 distinct checks with an attribute comparison, 62 provide **143 separate supported fields**. Storeys 50/50, construction 31/31, heating 26/26, gas 18/18, explicit year 2/2 and commissioning 16/17. Zero mismatches or unsupported outputs in those comparisons. A separate offline replay of short floor labels suggests 385/386 readable building-storey totals versus none saved. Only 50 were actually in the evaluated detail payloads. Do not count the other 335 as active evidence.

### What survives a blind reading of floor context

Forty matched ads mention levels without a primary field. Masking retained short grammatical windows and semantic tags, stripping names, addresses, measurements and identifiers. The prioritizer and inputs were frozen before the reviewer saw them. The reviewer judged 11 probable ground floors, three probable basements, 19 references to multiple levels or a different subject, and seven uncertain. There are 39 distinct patterns.

| Cumulative requirement | Suggested for inspection | Agreed with reviewer | Overreached | Unresolved | Probable cases missed |
|---|---:|---:|---:|---:|---:|
| Keyword | 29 | 14 | 12 | 3 | 0 |
| Single level | 14 | 11 | 1 | 2 | 3 |
| Context | 9 | 9 | 0 | 0 | 5 |
| Explicit subject | 5 | 5 | 0 | 0 | 9 |

The nine stronger matches prioritize review, including four in the pilot. The nine include eight distinct patterns because two cases have identical windows. No prose-only floor enters the totals. A masked reading is a check on context, with less information than an owner or a site visit. [Frozen review](review/grammar.md) · [Reading scores](results/reading.json)

Mentions of parking (170), window (113), status (99), frontage (99), height (94), maintenance (36), usable area (33), deposit (13), power (10) and lease duration (6) occur among the 491. Units, gross versus usable area, subject, period, inclusion in price and whether the number is a minimum or estimate are material. Strong pattern checks singled out one frontage, five height, four usable-area and one window cue for inspection. Stricter follow-up removed two weak cues in the revisit sample. There are no reliable independent numeric labels here. None of these cues is automatically published as a term.

## Streets, neighbourhoods and points

| Street clue change | City ads with a clue | Agreements / 170 readable headings on matched pages | Wrong | Unsupported |
|---|---:|---:|---:|---:|
| Original shop URL rule | 224 | 73 | 0 | 0 |
| Verified city commercial URL structure and letter-only road | 2,414 | 145 | 0 | 0 |
| Add three attested date names | 2,429 | 158 | 0 | 0 |
| Alternative, require dictionary for every name | 2,243 | 147 | 0 | 0 |
| Block unavailable checks | 2,426 | 158 | 0 | 0 |
| Add corroborated direct headings | 2,435 | 167 | 0 | 0 |
| **Also withhold conflicting registered street type** | **2,434** | **166** | **0** | **0** |

The date rule recognizes 8 December, 11 August and 6 September as names. Other digits, ranges, unscoped names, multiple street markers, references to an office and ambiguous tails are suppressed. The Cyrillic heading check compares forward spelling to the URL. Nine of 12 readable short numeric names also passed the explicit numbered-street, district and multiple distinct house-number checks. Only those nine add coverage. **A numeric street name is never a house number.** Three unavailable results remove their old URL clue. Adding the cadastral challenge removes a fourth. The final API simulation shows 71 direct Bulgarian headings, 62 overlapping existing clues. The 2,434 total includes 1,714 rentals and 720 sales. The pilot moves from 55 to 58. The independent language check tests consistency with the publisher, without locating any doorway.

The same URL rules yield 1,745 rental and 729 sale clues on Dec 19, then 1,767 and 734 on Dec 22. In 805 archived Imot observations the old and new URL shapes recovered 116 and 155 of 158 recorded hints, with zero slug differences. Some historical hints come from URLs themselves. This is format coverage, with correlated references.

The 2,434 is a **projection on frozen readings**. Only 71 direct labels survived the replay. Other headings have a reference transcription or no direct field, without the original markup. The current reader also rejects ambiguous visible primary fields. Its yield on a fresh citywide scan cannot be determined from those records.

At upgrade, **before any new visits**, the compiled detail query shows 2,427 clues, 1,712 rentals and 715 sales, including 55 in the pilot. Two of the 2,429 raw URL clues are temporarily held on previously unbound building claims. The table above measures the individual rules on one fixed input. Do not add the two temporary holds to the later vetoes.

### Testing the spatial interpretation

* The first citywide road test supported 1,917/2,429 name and district intersections, found 72 disagreements, 126 unresolved areas and 314 unattested names. Adding mapped squares and explicit area aliases gives 1,168 typed roads, 750 untyped intersections and 68 squares. Of the 66 remaining disagreements, 36 are within 25 m of a boundary, two within 100–250 m and 28 farther or missing. A further 30 have registry-only support, 107 deserve abbreviation review, 138 lack a resolved area and 102 lack a resolved name. These are **plausibility checks**, never reasons to relocate an ad or expand a name automatically.
* In the separate spelling challenge, shortening to plausible prefixes can recover names when a reference exists. Even strict comparisons to 1,002 untyped map/registry examples leave 24 disagreements among 942 proposals. A looser expansion gave 26 among 948. Keep the original label. Coinciding abbreviation, district or street cannot identify a building.
* Three reviewed district labels now resolve to existing area outlines. ПЗ Илиянци adds eight, ПЗ Хладилника six and ж.гр.Зоопарк one. On the same frontend inputs, unmatched rentals drop from 313 to 302 and unmatched sales from 231 to 227. Visible points stay at 42 of 46. Five of six pilot points display and 13 pilot rows lack a matching area. The other points fail existing map checks. Homonymous districts, a campus and industrial-zone coincidences were left unresolved. Area outlines only.
* The 46 saved approximate points occupy 44 positions. Only 23 intersect a single cadastral building. Of the 46, eight have zero buildings within 25 m, eight have one and 30 have several. The pilot split is 1/1/4. The entrance test against 5,099 mapped entrances gives 39/6/1, and 6/0/0 for the pilot. Lack of a mapped entrance is not evidence that a site lacks one. Neither nearest nor sole geometry establishes the listed premises.

### Testing the type of road separately

For each known district we hid the road type on a different set of addresses and compared the readings of the same transliterated name. We used the street or square geometry, the recorded type on at least two distinct cadastral house numbers and, in separate tests, the other reference. The two repeated numbers of one building or entrance count once. Nobody's coordinates were assigned to an offer. We tried current and former OSM name tags separately. The `official_name:bg` tag records a mapper's label. It cannot certify a municipal renaming.

Of 41,546 census and 16,503 Places readings lying in one district, 33,646 and 16,106 parsed as usable typed names. Repetitions collapse to 2,036 and 3,260 district/name groups, respectively. Three and 49 groups give conflicting types. Each table entry gives **agreement / disagreement / unsupported**. A withheld group is the column total minus these three counts. Each source is excluded from its own predictions. These measures test compatibility with reference spelling. The 2011 census may predate a renaming. Map, registry and place labels can share upstream sources.

| Comparison | Census, 2,036 | Places, 3,260 | Same rule against 2,429 offer clues, agree / differ |
|---|---:|---:|---:|
| Explicit map type only | 150 / 19 / 0 | 249 / 4 / 21 | 1,148 / 6 |
| Assume a street for untyped roads, diagnostic | 1,799 / 20 / 1 | 1,939 / 18 / 37 | 1,901 / 12 |
| Unique type with two registry numbers | 1,595 / 23 / 3 | 1,385 / 27 / 23 | 1,427 / 59 |
| Require an explicit map type and matching registry | 93 / 7 / 0 | 129 / 1 / 8 | 686 / 1 |
| Also allow untyped segments with unique spelling | 1,523 / 11 / 1 | 1,337 / 9 / 16 | 1,342 / 9 |
| Veto even one competing registered number | 1,512 / 9 / 1 | 1,321 / 8 / 14 | 1,273 / 9 |
| Alternative, also allow the OSM official spelling | 1,513 / 9 / 1 | 1,323 / 8 / 15 | 1,279 / 9 |
| Apply any opposing external type as a veto | 1,497 / 7 / 1 | 1,313 / 6 / 14 | 1,140 / 6 |
| Require affirmative support from another source | 970 / 7 / 1 | 970 / 3 / 12 | 1,123 / 6 |

With the single-number veto, the fixed name split had five disagreements in 366 assessed groups of 514 census groups, and one in 338 of 874 Places groups. With external corroboration the two reference columns share the same 970 matching groups, including the same 237 held-out matches. They cannot be counted twice. The single-number veto compares 1,282 offer readings across 293 district/name groups. Of those, 654 rely on a map name with no explicit road type.

The nine offer disagreements span four groups. Six share one district and name, with the older census supporting the competing type and no Places label. On two, both external sources support the ad. One has mixed Places labels and no census reading. Another 43 have a conflict between a map type and the registry, with both external sources supporting the ad on 34 of those 43. Four have a different registry type with insufficient mapping support. All are flagged privately. Requiring both external sources to agree leaves 806 comparisons in 208 groups and no different offer labels, versus 832 comparisons on 19 Dec and 841 on 22 Dec. This agreement cannot decide which party is correct elsewhere. We did not change any publisher's road type. [Type comparisons](results/road-types.json)

### Getting the same offers on the map and in search

The earlier API counted every saved point as mapped. The app declined some of them after receiving the page. Those offers disappeared from both filtered lists. Apply the same existing SofiaPlan neighbourhood screen before the API filters, groups grid markers or takes a page. Preserve the original point and grouped winner. Return a reason on the card, expose the offer under No pin and withhold suggestions derived from a failed point. An independent manual confirmation can still open on request.

| December rentals | N | Mapped API before → after | No pin before → after | Lost between views | Visible markers | Offers rendered with delayed tiles before → after |
|---|---:|---:|---:|---:|---:|---:|
| 19 | 4,807 | 43 → 40 | 4,764 → 4,767 | 3 → 0 | 39 | 0 → 40 |
| 22 | 4,870 | 48 → 44 | 4,822 → 4,826 | 4 → 0 | 42 | 0 → 44 |
| 30 | 4,709 | 46 → 42 | 4,663 → 4,667 | 4 → 0 | 40 | 0 → 42 |

The display validator supplies the reference label for eligibility. Across 137 saved rental observations including repeats, the API had 126 supported inclusions, 11 false inclusions and zero missed eligible points. The new API kept all 126 supported, blocked the 11 and moved none. The 30 Dec holds cover two shops, an office and a workshop, all from Address. All sales are unplaced at all three dates. Citywide review fields and asking prices are unchanged by this screen. The 20,376 synthetic area-policy probes include ring vertices, holes, ambiguous districts, suburbs, spelling and non-breaking spaces. Both implementations now agree on all 6,597 allowed and 13,779 held results and the exact reasons.

When the map was ready all three versions rendered all 126 eligible observations, with zero coordinate or grouping errors. The delayed case in the table returns listings before style readiness and then allows all tiles to arrive. We also withheld unrelated tiles through the measurement. The counts below refer to the same 137 saved observations in each trial.

| At measurement | Original | Wait for all tiles, `414fa1f` | Allow a usable style | Extra, misplaced or wrongly grouped |
|---|---:|---:|---:|---:|
| Style and tiles ready | 126 | 126 | 126 | 0 |
| First response before style, then full load | 0 | 126 | 126 | 0 |
| Style already present, district tiles pending | 0 | 0 | 126 | 0 |
| Style arrives later, district tiles pending | 0 | 0 | 126 | 0 |

All trials used one viewport response. The layer can now register markers when the style is available even if unrelated tiles are still pending. It restores a lost style and unregisters listeners on detachment. With a held district tile, the intermediate version timed out after 15 seconds in Chrome. The current guest view displayed the single test listing before that tile arrived and still showed it afterwards. Reversing the response order also passed. These tests do not measure how often a user encounters the race. [Map measurements](results/maps.json)

The reviewer also found that a count label waiting for a font could prevent circles on the same source tile from appearing. We separated the label data from the clickable point data. In [local Chrome with the real map layer](map-glyphs.mjs) we withheld the font response for two seconds after its first request. The input was identical in each run, with one response per date and no identifying ad keys. Five groups of two and 116 single offers account for the 121 markers representing 126 eligible observations across the dates.

| Measured while font pending | 19 Dec | 22 Dec | 30 Dec | Total shown before → after | Wrong grouping, extra or moved |
|---|---:|---:|---:|---:|---:|
| Wide view, zoom 10 | 0 → 40 | 0 → 44 | 0 → 42 | 0 → 126 | 0 |
| Closer view, zoom 13 | 36 → 40 | 37 → 44 | 35 → 42 | 108 → 126 | 0 |
| After response, either zoom | 40 → 40 | 44 → 44 | 42 → 42 | 126 → 126 | 0 |

This compares `62edfa0` with the separate source on the same unclustered offer data. At low zoom the live API may group its own grid cells. This test deliberately holds the offers fixed. It checks MapLibre circle features, geometry and group sizes against the screened records. It does not measure text legibility, initial basemap failure, traffic to the live service or physical location accuracy. The separate source includes only geometry, total count and the aggregate flag. No label can supply a missing point. [Browser measurements](inputs/optional-map.json) · [Independent forced refresh tests](review/independent-supplement.md#delayed-map-resources)

In nine warm local SQL measurements, median mapped-count time changed from 6.27 to 6.34 ms for rentals and 30.56 to 30.59 ms for sales. Collecting the points for the screen took an additional median 1.58 and 13.51 ms respectively. The screen selects raw and approved points separately, then checks them in Go on the same read snapshot. These SQL timings exclude client evaluation and network overhead. They are hardware-specific. See the optional timing run in the [reproduction guide](README.md).

The old saved-polygon SQL failed on a citywide rectangle in all six market/date runs. Correctly closing the ring returned all 126 eligible rental observations and no false inclusions across those runs. With a valid server shape, the former browser missed five of nine covered axis probes and kept zero of 21 outside. It now includes all nine and keeps zero outside. Across 4,360 synthetic sloping and near-edge probes PostgreSQL covered 3,182. The original client gave 387 false inclusions and 1,071 misses. Including explicit edges alone left 387 and 28. Following the database's edge order and double-precision cross product gave zero and zero. Exact rational arithmetic on the same binary inputs disagrees with both on 42 sub-resolution cases, 41 on deliberately world-spanning polygons. These checks cover membership in a drawn search area. They confer no additional spatial precision.

[Street audit](results/streets.json) · [Spatial checks](results/geography.json) · [Actual map replay](results/maps.json) · [Synthetic edges](edges.py)

## Address normalization and cadastral matching

We tested more precise matching in a **private review tool**. It accepts a single explicitly typed city property address. It has no map output or release path. The market API does not use this experiment to assign points. Never feed an agency address, a district, the road name by itself or a number inferred from prose into the tool.

The Sofia 68134 reference contains 162,542 buildings and 872,355 units. The address trial hides the commercial parent ID and compares proposals with that recorded parent. It includes 31,726 retail, 17,123 offices and 19,302 units in storage, food, personal services, health/social, sport/leisure, administration and childcare. Missing and malformed addresses stay in the denominator. The two tables come from the same cadastre. This tests internal consistency and ambiguity. A correct parent is not an entrance.

Case, nonbreaking space, punctuation, quotes, street type, initials, explicit title variants and number suffixes need separate treatment. The tool preserves street versus boulevard versus square, keeps the full number and letter, declines qualifiers and other competing addresses, and vetoes contradictions across keys. Garages cannot supply the winning address. A supplied building ID can veto a mismatch but cannot break a tie. Apartment, studio and garage support is disjoint from the target uses. For map confirmation, require an addressed building outline tied to the same building with substantial overlap both ways, plus an explicit matching street type on the outline or in an unambiguous exact-name road match within 50 m. A guessed type cannot supply a positive vote.

| Alternative tested on 68,151 units | Proposed | Same parent | Different parent | Held-out same / different |
|---|---:|---:|---:|---:|
| Existing normalized key | 23,212 | 22,019 | 1,193 | 5,700 / 208 |
| Strict spelling | 21,787 | 20,866 | 921 | 5,315 / 215 |
| Explicit title variants | 23,605 | 22,730 | 875 | 6,027 / 205 |
| Veto competing keys | 23,599 | 22,724 | 875 | 6,027 / 205 |
| Exclude incompatible auxiliary uses | 23,352 | 22,704 | 648 | 6,023 / 99 |
| Apartment contradiction veto | 22,551 | 22,353 | 198 | 5,893 / 50 |
| Require apartment agreement | 17,150 | 17,106 | 44 | 4,451 / 16 |
| Add studio and garage vetoes | 17,037 | 16,996 | 41 | 4,439 / 16 |
| Allow positive studio support too | 17,411 | 17,370 | 41 | 4,572 / 16 |
| Apartment and outline, type may be inferred | 4,622 | 4,615 | 7 | 1,048 / 3 |
| Require type on outline | 1,043 | 1,041 | 2 | 243 / 0 |
| Also veto conflicting studio or garage | 1,037 | 1,036 | 1 | 243 / 0 |
| **Review with local type evidence and joint support** | **1,130** | **1,129** | **1** | **268 / 0** |
| Also require corroboration from a different commercial sector | 858 | 858 | 0 | 214 / 0 |

Variants are branches, with the exact combinations in [address.py](address.py) and [all scores](results/addresses.json). Excluding the entire queried sector prevents evaluating it against itself. The different-sector option still draws on the same registry. In the review branch, 1,129 agreements come from just **184 buildings**. The stricter 858 come from 71. A deterministic split by folded road reserves 12,403 commercial probes. Its 268 and 214 agreements span just 34 and nine buildings respectively. Repeated addresses are correlated. The held-out figures are diagnostics after iterative testing. An apartment fallback increased mismatches to 242. A census veto lost ten agreements and kept the remaining error. Neither alternative is used.

### Independent geometry comparisons

A unique footprint at the reference point is a **spatial proxy**. Points can represent a different entrance, occupant, street, historical building or arbitrary published pin. The matcher cannot see probe geometry. Ambiguous, outside and missing intersections remain unverified. Outline evidence is excluded when evaluating OpenStreetMap itself. Different sources can share upstream data.

| External probes | N | Comparable anchors | Legacy same / different / unverified | Review same / different / unverified |
|---|---:|---:|---:|---:|
| SofiaPlan historical address points | 41,751 | 25,662 | 6,909 / 646 / 2,163 | 170 / 5 / 28 |
| Typed OSM buildings, no OSM votes | 3,716 | 1,083 | 336 / 20 / 663 | 239 / 2 / 466 |
| Typed OSM nodes, no OSM votes | 1,044 | 806 | 164 / 36 / 46 | 81 / 11 / 28 |
| Overture Places address points | 16,877 | 9,606 | 2,199 / 1,027 / 1,908 | 109 / 31 / 87 |
| Unanimous by original spelling | 10,806 | 4,657 | 1,198 / 360 / 1,683 | 49 / 5 / 74 |
| Unanimous across canonical spellings | 10,011 | 4,159 | 1,078 / 309 / 1,583 | 45 / 4 / 69 |

The last three rows are alternative aggregations of the same input. A second review found multiple written forms of an address. The last row requires all the forms to support the same match and a unique anchor before scoring it. Only 49 comparable proposals remain and four disagree. On the reserved streets, 12 agree and 14 lack a single anchor. These external checks are a material warning against auto-publication even where registry consistency looks excellent.

### A uniquely matching unit can still be wrong

The [unit experiment](results/units.json) grants the **correct building**. For 14,738 buildings containing 486,012 possible units, 16,934 of the 68,151 target units lack area and 4,135 are multi-level. Of the latter, 1,897 already lack area. Exclude only the remaining 2,238 and another eight single-level rows with less than 0.5 m². That leaves 48,971 single-level probes with known area. Hide unit ID, order, number and entrance, round area to whole square metres and optionally supply registered use and floor. Only a sole survivor would count as a hypothetical proposal.

| Step | Right single | Wrong single | Wrong with area inflated 5% | Wrong after deleting true unit |
|---|---:|---:|---:|---:|
| Within 3% | 20,508 | 931 | 7,386 | 8,807 |
| Same use | 27,922 | 924 | 5,037 | 7,225 |
| Also floor | 32,504 | 1,126 | 4,729 | 6,916 |
| Veto competitors across uses, nearby levels and missing areas | 14,372 | 53 | 101 | 2,056 |
| Alternative, allow the larger of 3% and 0.5 m² | 33,363 | 0 | 3,809 | 6,231 |
| Rounding plus 8% + 0.5 m² competing window | 14,285 | 0 | 0 | 2,052 |

The last rule checks competing levels 0/1 together and refuses multi-level winners. At +5% only 643 correct singles survive. Removing the true candidate still leaves 494 wrong singles in 11,676 held-out probes. Neither a rounded area nor a high apparent precision in clean data establishes unit identity. The operational cadastral command continues to use area only as a review hint.

### What the actual offers supply

Three commercial sale descriptions supplied a single formal cadastral building identifier in context. Each existing record fits the district and building use. Two also had named street headings consistent with URL clues. A separate in-memory reading found house-number references in two descriptions. This observation is outside the reproducible ledger and adds no verified address. None passed the automatic explicit-address marker test. One additional ad cites multiple buildings and stays conflicted.

The independent reviewer checked both headings against the cadastral streets. Both road names agree, **one type disagrees** (street versus boulevard) and the remaining building lacks a heading. The source could use an alternate entrance, a different designation or an incorrect address. A conditional replay pairs each saved building ID only with the same observation where the later reader also reported a single building. The ledger kept the category only. It cannot prove the later identifier remained identical. No old ID is carried forward by the production worker.

The challenge reduced two displayable headings to one and blocked one of three pending proposals. In the actual writer, a conflicting location payload vetoes a fresh approval, hides both street presentations and invalidates the earlier location fingerprint. A new matching street requires review. Changing VAT alone leaves that fingerprint alone. All three are still in the manual queue. A valid identifier can describe a larger sale, an adjoining lot or a different unit. We did not infer exact coordinates, use an office as an address, publish the legal text or retain any portal contact details.

### Keeping a withheld point from returning

The independent review found that an earlier approved point could reappear when an older payload or cadastral edition returned. The revised writer records the edition even for a building with no heading. It checks a full registered address when only a number and road were supplied. A separate heading with no corresponding URL may veto a building without supplying a public clue. Competing property and office clauses, two primary roads and ambiguous registry prefixes hold the decision. A numerical ID never establishes a frontage. A changed spatial decision advances a revision on the same observation. A district or URL fallback cannot undo a road conflict.

| Synthetic decision, starting at `21f587e` | Tests | Before TP / FP / TN / FN | After TP / FP / TN / FN |
|---|---:|---:|---:|
| First visit eligible for human review | 25 | 6 / 18 / 1 / 0 | 6 / 0 / 19 / 0 |
| Same first visits, visible source spelling | 25 | 2 / 3 / 20 / 0 | 2 / 0 / 23 / 0 |
| Sequential states eligible for human review | 19 | 11 / 6 / 2 / 0 | 11 / 0 / 8 / 0 |
| Same states, visible individually approved point | 19 | 6 / 7 / 6 / 0 | 6 / 0 / 13 / 0 |

The two rows per suite measure different decisions on the same cases. A review candidate is never an automatic placement. The sequences include a rule release and explicit approvals in rolled-back synthetic schemas only. [Release challenge](releases.py) · [Per-case errors](results/releases.json)

We also applied the upgrade to a shadow copy of all 55,204 prior location checks. Exactly three changed status. All three old commercial building claims were pending before, zero after, and zero after replaying the old writes. Their stored IDs and observations were preserved. One unrelated pending candidate retained its fingerprint. No approvals or releases existed in this history. A separate synthetic upgrade hid an old approved point. The rollback test uncovered a risk of restoring it when the older writer resumed. The down migration now appends a withdrawal only for an invalidated commercial approval, preserving the original record. No actual user review was made. A two-connection test also exercises a collector before and during an edition switch. The second visit waited for the new edition, detected its changed road type and held the point. [Upgrade benchmark](results/upgrade.json)

## Longitudinal and cross-portal evidence

The earlier backups expose 17 older Address floors on otherwise stable offers missing that field today, two in the pilot. Older April tables contain 51 Address and 19 BulgarianProperties ads with only 11 and two comparable current rows. Twenty-seven Address snippets include 25 with digits, but no usable typed street and trailing house number. Two April points were geocoded. Neither source supplies a missing current floor or point among those comparable rows. Seven manual Home2U rows have zero URL overlaps with saved history, though two match on size and price. Five had a default exact flag, insufficient evidence of provenance. All historical transfers remain disabled.

In a separate local research archive, excluding 47,663 GeoPulse copies leaves 5,160 Common Crawl and 496 Wayback records from 2006–2026 for 1,951 distinct shop IDs. Of 127 active IDs, 90 have comparable latest terms. All 90 are over seven days old and 75 over 90 days. Thirty-eight had an older level missing today. The first overlap checks supported 16, and the next archive-selected checks supported 20 more. Two remain outside that comparison. For the 53 additional live matches, old readings supplied 28/40 levels and 24/51 VAT labels, the current panel supplied 40 and 50. An expired archive clue is useful to prioritize a fresh check. It cannot certify today's terms. [April data](results/legacy.json) · [Archive audit](results/archives.json)

The [additional backup comparison](inputs/optional-copies.json) found no new records in the selected tables. Four readable copies had identical rows and column lists for the legacy tables they contained. The rehearsal copy also matched all 11 runs, 406 observations, 64 offers and 64 events in the staged mirror. One supplemental April dump ended prematurely. It was excluded. Its readable companion contained the same 51 Address and seven manual records already counted.

### What a previous observation can predict

We separately replayed direct observations of the **same active IDs** in each backup. A reused observation is not another reading. The 30 Dec inventory has 16,895 direct rows for its 7,283 offers. Hide the final floor, VAT label and position for each offer. Use only earlier observations for those fields. Position comparisons use equality codes within one listing. No coordinates enter the output. The reference is the last stored value, so a changed listing, repeated error or missing current label can all limit interpretation.

Each cell gives **same / different / no current label**. The first rule requires only the same portal and ID. The second excludes active misses, changed URLs, type, district, area, price, currency, transaction or period and previous disagreement on the predicted field. The next two rows apply different clocks to the same stability rule. The last row requires two days in the sighting window.

| Masked comparison, 7,283 offers | Level | VAT | Saved position |
|---|---:|---:|---:|
| Last known earlier value | 3,336 / 1 / 1 | 3,334 / 0 / 1 | 46 / 0 / 0 |
| Restrict to stable history | 3,269 / 0 / 1 | 3,272 / 0 / 0 | 46 / 0 / 0 |
| Seven days at the direct observation | 3,268 / 0 / 0 | 3,271 / 0 / 0 | 46 / 0 / 0 |
| Seven days at the latest sighting | 261 / 0 / 0 | 220 / 0 / 0 | 46 / 0 / 0 |
| Two earlier days within that window | 60 / 0 / 0 | 33 / 0 / 0 | 46 / 0 / 0 |

Most of the apparent coverage disappears when timing is measured at the last sighting. The earlier floor error and the earlier VAT value without a current label involve changed terms. The remaining unsupported floor involves a newly pinned offer. **Neither seven-day test supplies a single missing current field.** Repeated coordinates test stability only. All four withheld points also repeated. See the [complete comparisons](results/continuity.json), including 8,377 direct observations for the 22 Dec inventory and 11,763 for the 19 Dec inventory. The histories partially overlap and cannot be pooled.

### Why Address merits a separate check

In the earlier collector history, the **same 48 commercial Address ads** on 17 Dec went from 13 floors at 13:49 UTC to 31 at 13:58. Every recorded field except floor, the publication time, URL and geolocation source and quality stayed the same. All 18 additions had unchanged search pins. Twelve were ground floors. Those 18 fields were all blank for the 20 earlier panels and held their new values across all 10 later panels. In the 30 Dec history **none** of the 31 direct Address panels for current IDs contained a single ad with both a floor and a pin. Sixteen of the 17 stable, older-only floor readings came from the pinned cohort. The other gained a pin on 21 Dec. Eleven of the 17 were ground level, including both pilot gaps.

The optional Address detail path handles records that already have a search pin. In a reproduction with a non-writable cache, the original collector discarded four successful floor readings. A cache miss or failed write now leaves the result of a successful, correctly identified detail intact. Changed price, an incompatible URL and an expired or future entry cannot authorize a reused floor. The cache is optional. The reader makes no extra visits to test these cases. No logs identify the original cause of the historical differences. Cached readings and repeated panels may be correlated. This evidence supports checking the 17 leads on a permitted future refresh, with no transfer of old values.

### How convincing is an apparent duplicate?

We compared exact and near area and price, district, kind, market, period, VAT, floor, pin distance, street spelling, arithmetic ambiguity and temporal continuity. We found no confirmed rental links, approved location reviews, released rules or existing grouped winners in the evaluation. The 69,015 distinct media URLs for 7,035 offers have no exact cross-portal match. This compares URLs only. No image was downloaded or fingerprinted. Similar photos or a shared agent alone would not prove identity.

| Experiment | Earlier result | With checks | Interpretation |
|---|---:|---:|---|
| Offline exact shop pairs | 24 exact, 21 isolated, 15 equal VAT state | 19 isolated without conflict, 9 preserve equal state | Two internal or cross-ad conflicts and four asymmetric VAT cases veto previous hints |
| Offline office pairs | 19 exact, 15 isolated, 12 equal VAT state | 15 without conflict, 12 preserve state | Within 5% there are 53 pairs and 13 conflicts |
| All offline rental pairs | 43 exact, 36 isolated | 34 remain for private review | 13 have extra support and none agree on both known floor and VAT |
| Real shop detail API, 661 rows | 14 undirected pairs, five pilot | 8 undirected pairs, zero pilot | Reciprocal, no new pairs or one-to-many hints |
| Browser-only rental fallback | 669 pairs, 626 same-portal, 446 with multiple candidates | 7, zero same-portal, zero ambiguous | Five share known floor, two share known VAT |
| Browser-only sale fallback | 182 pairs, every one same-portal | 0 | All current sales are from a single portal |

The separate offline analysis accepts more raw district spellings than the API's reviewed alias table. It also retains potential review leads where VAT is missing. A heuristic match and a confirmed pair are distinct outcomes. Equality of two unknown values is not positive support. The API only **removes** previous shop hints when current evidence disagrees. Local results use reciprocal uniqueness, compatible current terms and extra support. The shop drawer also checks the actual citywide API list and peer version. Do not sum UI and API counts or apply pair evidence to another ad. [Pair experiments](results/combined_links.json) · [UI checks](results/maps.json)

The private queue flags three of the 34 leads for a pin dispute first. These stay available for manual investigation. No location transfers. The earlier browser fallback on 19 Dec had 711 pairs. The terms screen left seven and the pin screen six. On 22 Dec the sequence was 736 → 7 → 7 and on 30 Dec 669 → 7 → 7. These are counts of review suggestions. A suppressed pair might still refer to the same property.

As a check on the value of older fields, we froze those 80 near pairs and compared **only** earlier records with the same terms on both sides. All 80 qualified in the 22 Dec snapshot, with no extra floor comparisons. In the 19 Dec copy, 74 pairs qualified. Eleven already agreed on level, 13 differed and 50 lacked one or both readings. Consulting old floors for those gaps would add **eight agreements and 18 disagreements**, leaving 24 unresolved. Those 26 extra comparisons came from just **six** earlier ads. Three of the six agreed with one possible counterpart and disagreed with another. One ad alone accounts for 14 comparisons and 13 of the 18 disagreements. Excluding that one leaves seven additional agreements and five disagreements. Among the 34 leads, 28 had both earlier records. Two additional floors agreed, neither in the 13 already corroborated pairs. There was no simultaneous price movement between the stable snapshots to corroborate identity. The two older matches do not promote a pair. This is a consistency test of recorded fields only. [Historical pair diagnostics](results/combined_links.json)

A control hides source-local IDs between two backups, scores links only after matching and repeats with all true edges removed. On the Dec 22 → Dec 30 comparison there are 7,236 eligible earlier rows, 6,903 with the same ID still present. A wrong ID is a real disagreement for this test even if a repost might describe the same property.

| Mutual-unique decision | Selected | Wrong ID | Wrong if no true edge remains |
|---|---:|---:|---:|
| Within 5% | 4,280 | 11 | 1,118 |
| Exact area and price | 5,730 | 12 | 682 |
| Remove explicit contradictions | 5,955 | 12 | 578 |
| Require equal VAT state | 6,036 | 12 | 555 |
| Require corroboration | 4,094 | 8 | 406 |
| Also same street | 1,595 | 2 | 71 |
| Alternative, both known fields match | 1,659 | 2 | 161 |

Pruning edges can create singletons, so coverage is not monotone. The earlier Dec 19 control gives 15 wrong of 5,570 exact, two of 1,538 with corroboration and street, and 71 in that last test without true edges. These are same-portal controls. **Cross-portal identity accuracy remains unknown.** No terms, pins or addresses were transferred. [Hidden IDs](results/hidden_ids.json)

### Do photo links corroborate a match?

We tested only the saved references. The 30 Dec URLs cover 7,035 of 7,283 offers. In **all three inventories**, literal URLs, lowercase paths, filenames and stems without extensions gave zero cross-portal matches. Keeping just the digits of the stem yielded nine shared keys on 30 Dec. Those keys connected 52 ads into 101 Address–Home2U rental pairs, with up to seven shared keys per pair. Three pairs shared a district after alias resolution, 40 a property type, one a price and **none an area**. None met the existing review criteria. Allowing matches across dates adds five more pairs. None of the 106 agreed within 5% on both area and price in any combination of the observed dates. Their actual unit identities are unknown. No photo links were used as matching evidence.

The same-source test reconnected earlier and later ads using a shared key only if each ad had just one counterpart in its own source. It includes all grouped offers, so the denominators differ from the terms screen above. The 22 Dec set has 7,482 ads with 7,137 IDs present on 30 Dec. The 19 Dec set has 7,391 with 6,991 present. All suggested links in the ordinary test agreed with their source-local IDs, at different observation times. We then removed every true edge **before** testing uniqueness.

| Saved reference | IDs recovered, 22 Dec | IDs recovered, 19 Dec | Wrong after removing true edges, 22 / 19 Dec |
|---|---:|---:|---:|
| Literal URL | 6,791 | 6,636 | 0 / 0 |
| Lowercase path | 6,791 | 6,636 | 0 / 0 |
| Filename | 6,820 | 6,653 | 0 / 0 |
| Stem | 6,820 | 6,653 | 0 / 0 |
| Digits of stem | 6,824 | 6,668 | 1 / 1 |

This apparent success largely comes from the label itself. **68,839 of 69,015** current references contain the external ID in their path. Excluding such references on both sides leaves 176 references on only 11 current ads. The first four rules now recover 11 and 10 IDs. Digits alone recover nine and eight and make the same single wrong suggestion in both negative tests. The overlap prevents counting those errors as independent. Even identical photographs could be reused for several units. [Saved media checks](results/media.json)

## Independent review and false positives

An independent reviewer used separate SQL and Python, a pre-reveal code snapshot, sealed tests, fresh temporal joins, geometry and projection checks, and later a blinded grammar reading. The reviewer challenged missing candidates, geographic leakage, stale browser peers, numeric street ambiguity, parser context, visible structured fields, price identity and incomplete historical runs. The resulting fixes were retested. In particular we now split even malformed address rows by the same folded street, reject conflicting spellings and arbitrary numeric slugs, check the exact observation and reject stale peers. Earlier results retaining disputed saved values were 3,776/3,716. The headline removes those values.

Each column below uses the same labelled cases before and after the respective change. TP means accepting a legitimate assertion, FP accepting one that should be refused, TN refusing an invalid one, FN refusing a valid one. Cases include adversarial fixtures, some deliberately reused, and are **not prevalence estimates**. A correct abstention can reduce output count. See [sealed review and pinned regressions](results/regressions.json).

| Fixture and pre-change version | Cases | Before TP / FP / TN / FN | After TP / FP / TN / FN |
|---|---:|---:|---:|
| Shared collector controls, d9bda14 | 73 | 11 / 48 / 12 / 2 | 13 / 0 / 60 / 0 |
| New detail-only contract | 17 | No reader | 2 / 0 / 15 / 0 |
| Independent initial challenge, pre-reveal | 198 | 52 / 25 / 121 / 0 | 50 / 0 / 146 / 2 |
| Bulgarian context, 23e7e87 | 62 | 16 / 29 / 17 / 0 | 16 / 0 / 46 / 0 |
| Availability and streets, 886fbd3 | 32 | 7 / 15 / 10 / 0 | 7 / 0 / 25 / 0 |
| Price and terms, 499aa4b | 61 | 16 / 23 / 22 / 0 | 16 / 0 / 45 / 0 |
| Transfer and tenancy, 3d2d754 | 16 | 3 / 5 / 5 / 3 | 6 / 0 / 10 / 0 |
| Transaction, duplicates and page layout, 924665b | 68 | 26 / 39 / 3 / 0 | 26 / 0 / 42 / 0 |
| Visibility, identity and conflicts, d2d8a7a | 66 | 21 / 42 / 3 / 0 | 21 / 0 / 45 / 0 |
| [Independent visibility checks](review/visibility_independent.py), d2d8a7a | 45 | 8 / 27 / 10 / 0 | 8 / 0 / 37 / 0 |
| Nested offers and statuses, b70cf05 | 50 | 19 / 24 / 6 / 1 | 19 / 0 / 30 / 1 |
| Five collectors, hidden fields and map bindings, 18a1934 | 97 | 31 / 54 / 12 / 0 | 31 / 0 / 66 / 0 |
| [Independent five-portal checks](review/collector_independent.py), 18a1934 | 70 | 14 / 35 / 21 / 0 | 14 / 0 / 56 / 0 |
| Address detail and cache, d9bda14 | 17 | 4 / 5 / 4 / 4 | 8 / 0 / 9 / 0 |

The initial independent challenge was sealed before disclosure and subsequently became regression coverage. Its two withheld positives concern levels attributed to differently named premises in a shop ad. Keeping them withheld avoids silently assigning another space's level. The nested-offer suite has a separate miss in both versions. Mention of a previous meeting triggers the historical-context guard even when the fixture's building is valid. The price and floor survive. A meeting point is unsafe evidence of the property location, so the benchmark retains that cost. The later suites overlap. In particular, the first duplicate-key cases scored terms only and the subsequent suites checked location as well. See the [independent supplement](review/independent-supplement.md).

The other portal checks exercise invisible and partial levels, hidden VAT and ambiguous coordinates. The Address reader now requires the matching canonical link for optional detail data. A second Vue or literal coordinate declaration can veto a conflicting pair. The BulgarianProperties reader accepts only a single supported map iframe, with no competing coordinates in query parameters or a second link. These stricter requirements can suppress useful facts on unobserved layouts. We have no current independently labelled HTML sample for those portals.

The independent replays also covered the 503 IDs, 90 unit comparisons, 16,877 external point comparisons, database guards and frontend rendering. See [reviewer's independent snapshot SQL](review/reproduce.sql) and [availability SQL](review/availability.sql).

## Remaining work, in decision order

1. **Verify the 204 pilot locations.** The private queue has 198 requests for a confirmed entrance and six requests to confirm existing approximate pins. For each, record the advertiser's property-specific street name, house number including suffix, entrance and pin precision separately. Ask whether the entrance faces that road and which floor and room the terms apply to. Verify a formal building claim against the same cadastral edition. Keep multi-building, tenant, privacy and address discrepancies open. A street or district never becomes a point.
2. **Resolve disputes at the source.** Across the checks, one level and seven VAT fields conflict. Four of the latter are in the pilot. Establish which price and term the note covers and whether taxes and common charges are separate. Recheck the 12 changed, unbound or unavailable offers before collecting any new fields. Read the nine prioritized floor contexts first. Require a clear, current answer for the remaining unlabelled cases. No outreach has been made.
3. **Use permitted regular refreshes to measure the rest.** At the 30 Dec snapshot, 4,485 Imot rentals and 2,484 sales were eligible for the existing gallery workflow. Of these, 4,416 and 437 would be due by the 24-hour cutoff, assuming unchanged data. Due status does not guarantee a visit. Of 191 eligible pilot ads, 65 already had current fresh location evidence, 123 had stale observations with media-only changes, and 186 were due within 24 hours. Stale evidence is not inherited. Avoid increasing requests or reprocessing an entire city solely for this feature. Track conversion, conflicts and withdrawals on new observations before extrapolating. No live job was enabled.
4. **Obtain a versioned municipal reference** for authoritative street types, renamings, numbers and building addresses. The [Sofia Municipal Council response, p. 11](https://council.sofia.bg/documents/d/guest/2026-11-18-otgovor_soa25-gr94-3393#page=11) identifies public GIS datasets. Access to the [municipal catalogue](https://urbandata.sofia.bg/dataset/?organization=gis-sofia-eood) was blocked in this environment. No evasion was attempted. Obtain the actual release and reuse terms, then repeat whole-street and external tests. [GIS Sofia's address certificates](https://www.gis-sofia.bg/en/services/cadastre-and-spatial-planning/address-certificates) are another property-specific verification route. Neither a reference address nor an official building outline verifies a commercial entrance.
5. **Calibrate duplicates and locations with independent confirmations.** The separate private pair queue has 34 leads. Confirm same and different units, deliberately including adjacent shops, repeated developer price lists, ads with unknown VAT and expired IDs. Sample negative pairs and abstentions as well as predictions. Preserve the adjudication source, date and precision. No release threshold can be estimated responsibly from the current selected samples.
6. **Recover collection observability.** Of the 37 incomplete scans, three can be fully identified and one more depends on the withdrawal rule. The other 33 require additional contemporaneous records. A new scan establishes membership only at its observation time. Keep explicit full/reuse counts, run references and non-sensitive failure categories for future checks. Include new portals only with demonstrably permitted scope and a supported category, price period, evidence and withdrawal contract.

The private triage file covers 585 distinct offers, with overlapping reasons and no contact details. The street-type checks added 52 distinct offers to the original 533. Its ordering favors conflicts and the pilot. The queue covers selected cases in this snapshot. Revalidate each observation before acting. [Queue totals](results/triage.json)

For independent follow-up, the [private verification protocol](VERIFICATION.md) prepares 899 offers including 100 controls, all 46 saved points and all 80 near pairs. It keeps predicted values off the forms and scores both retained and withheld cases against explicit answers. The dry run had zero such answers. Real-world unit, point and contract accuracy remain unknown.

## Scope of access and attribution

* Historical inputs are local, authorized snapshots and a fixed local research archive. Only selected public city Imot pages were checked using the repository's serial reader after checking the [portal terms](https://www.imot.bg/obshti-uslovia) and [robots rules](https://www.imot.bg/robots.txt). No login, challenge bypass, paid API, contact lookup, bulk image collection or publication. Access rules can change. Check them again before any future live work.
* The other portal audits use code, saved rows and controlled fixtures. No additional collection under the [Address terms](https://address.bg/terms-of-use), [BulgarianProperties terms](https://www.bulgarianproperties.com/terms_of_use.htm), [Imoti terms](https://imoti.bg/общи-условия-за-ползване-на-сайт.html) or uncertain Home2U reuse scope. This is a conservative research scope, not a legal opinion.
* АГКК · КАИС · София · Open Data, local cadastral edition `sofia-68134-20261217`. Building and unit extracts stay private. Софияплан / SofiaPlan [open spatial data](https://sofiaplan.bg/api/), [2011 census address linkage](https://sofiaplan.bg/en/portfolio/binding-nsi-statistics-to-addresses/) and [conditions of use](https://sofiaplan.bg/права-за-ползване-на-материали/). Census points measure historical agreement. No demographics were used.
* © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright), ODbL 1.0, local [BBBike Sofia extract](https://download.bbbike.org/osm/bbbike/Sofia/). The spatial checks use 32,355 addressed building outlines, 3,530 address nodes, 23,606 named road segments, 87 squares and 5,099 entrances. Only counts are in this report.
* [Overture Maps Foundation](https://docs.overturemaps.org/attribution/), release 2026-12-16.0. No intersecting address row groups were found in the pinned [Addresses](https://docs.overturemaps.org/guides/addresses/) search. [Places](https://docs.overturemaps.org/guides/places/) yielded 55,428 points in the study box, with 19,650 typed readings before deduplication. No business names or contact data were needed. Providers include Overture, Meta, Microsoft, Uberall, PinMeTo and OpenTravel under [CDLA Permissive 2.0](https://cdla.dev/permissive-2-0/), Foursquare Open Source Places under [Apache 2.0](https://www.apache.org/licenses/LICENSE-2.0), and AllThePlaces under [CC0](https://creativecommons.org/publicdomain/zero/1.0/). Consult the release attribution for source-specific conditions. [Probe metadata](results/places.json)

Benchmarks are local research. The feature worktrees have no authority to deploy, make a release, relicense research data, send a message or rewrite production history.
