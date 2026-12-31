# Independent checks on street claims and displayed points

I checked the server and map client against Sofia inventories from December 2026. I used read-only historical queries, coded page readings and generated examples. I tested migrations in separate copies inside transactions that were rolled back. I made no portal requests or persistent database changes.

## Which points appear

| December | Rentals | Saved points | Withheld | Eligible | Visible positions | Eligible pilot offers | Sales with points |
|---|---|---|---|---|---|---|---|
| 19 | 4,807 | 43 | 3 | 40 | 39 | 4 of 205 | 0 of 2,584 |
| 22 | 4,870 | 48 | 4 | 44 | 42 | 5 of 212 | 0 of 2,612 |
| 30 | 4,709 | 46 | 4 | 42 | 40 | 5 of 204 | 0 of 2,574 |

The 137 saved points include repeat observations. I reproduced all 11 decisions to withhold a point. Every eligible point kept its original coordinates.

On 30 December the old server counted 46 mapped rentals. The client already withheld four. With the revised server filter, 42 rentals appear under Mapped and 4,667 under No pin. For shop rentals overlapping 50–150 m² at up to €2,000 a month, the split is five and 199. These tests establish which points the software shows. Physical accuracy remains unknown.

I ran the map component with simulated map events and saved responses. When data arrived before the map style, the earlier component drew nothing in all three tests. The revised component drew the same eligible listings as on a ready map. The latest response won. Two style changes retained one listener per interaction, and disposal removed those listeners. I did not test real tiles or network timing.

I checked saved areas with open and closed rings across all three inventories and both markets. The server and client also agreed on 20,376 synthetic point checks. Both use the same neighbourhood policy.

## Drawn search boundaries

I compared archived and revised clients on 4,360 generated points on or very near polygon edges. The database included 3,182 in their respective areas.

| Client rule | Included despite database rejection | Missed despite database inclusion |
|---|---|---|
| Archived client | 387 | 1,071 |
| Add explicit edge checks | 387 | 28 |
| Match database edge order and arithmetic | 0 | 0 |

Both final implementations differed from exact arithmetic on the binary inputs in 42 cases. Of these, 41 used a polygon spanning much of the world. The tests deliberately stress rounding. They give no estimate of the disagreement rate in real searches.

## What the heading supports

I joined three previous building claims to the registry and later readings for the same observations. One street matched, one matched in name but differed in road type, and one had no usable heading. The later readings retained claim categories without identifiers. This comparison therefore assumes the previously saved building in each case.

I reran the worker and detail query expressions on 503 coded attempts. Of 491 matched observations, 170 had readable reference headings. The registry check reduced the retained count from 167 to 166. No emitted clue in the matched set contradicted or lacked a reference. Of 71 direct Bulgarian headings, 62 overlap URL clues. The city projection has 2,434 clues across 7,283 offers. Only the checked subset supports the transcription comparison. The coded observations cannot reveal how newer checks would handle the original page layouts.

Of 102,502 registry entries with a typed final road and marked house number, 81 had another distinct typed road before it. The private matcher's stricter input rules identified 80 such buildings. Withholding these changed none of its proposals on the saved commercial, census or place inputs.

The parser passed 24 additional controls, including 19 competing primary road claims. Combining 15 invented building and address descriptions with five heading patterns produced 60 holds and 15 possible registry checks. These were regression checks after disclosure. The writer also withheld an unsupported numeric street attached to a building claim while retaining the zero floor.

## Road types

I rebuilt the ten comparisons from the local extracts, including both reference sets, the reserved names, all three inventories and their shop subsets. I checked the census and cadastral inputs separately against the historical database. I reproduced 41,546 census readings and 44,137 distinct combinations of road label, house number and district after trimming spaces. Excluding 21 combinations with potentially competing roads left the scores unchanged. I used the supplied OpenStreetMap and Places extracts.

Of 2,429 offer clues on 30 December, 1,282 could be compared across 293 district and name groups. The rule required two different registered house numbers after dropping letter suffixes, one normalized spelling, a mapped name and no contrary type in either source. In 654 comparisons the mapped name supplied no explicit type. These included eight of the nine disagreements.

The nine disagreements covered four groups. Six were in one group where the census supported the competing type and Places gave no usable type. On two offers both references supported the ad. On the last, the census gave no usable type and Places had competing types. Requiring support from both references left 806 offer labels across 208 groups. All 806 agreed. Of those, 478 lacked an explicit map type. In the shop subset, 37 of 55 clues could be compared and 27 met the stronger standard.

I also withheld each reference source from predictions about its own labels. On the reserved names, 361 of 366 comparisons agreed across 514 census groups, and 337 of 338 across 874 Places groups. Under the stronger rule the same 237 groups agreed in both directions. Counting these twice would overstate the evidence. These tests compare names and road types. They cannot establish a property's location or identify which source made an error.

## What happens when evidence changes

I replayed 44 generated cases on backend revision `21f587e` and the revised code. I ran each parser and evaluated the writer, road comparison, candidate, label and point display queries. I modelled the approval and trigger transitions in memory. All eight groups of counts matched the separate migration replay.

| Decision | States tested | Intended positives retained in both versions | Earlier false positives | Revised false positives |
|---|---|---|---|---|
| First visit eligible for human review | 25 | 6 | 18 | 0 |
| First visit shows a public street heading | 25 | 2 | 3 | 0 |
| Later state eligible for human review | 19 | 11 | 6 | 0 |
| Later state displays an approved point | 19 | 6 | 7 | 0 |

Neither version missed an intended positive here. Each pair of rows tests the same inputs. After an edition switch or a conflict, restoring an old value no longer restored the old approval. A VAT change alone preserved the approval. These related scenarios cannot estimate error rates on real listings.

## What changes during rollout

I reran the migration benchmark on a copy of the complete 30 December location evidence table. Three of 55,204 rows changed. All three commercial building claims were pending before migration. Migration 72 held all three while preserving the original claims and observations. The one pending candidate outside the commercial group and all other candidate fingerprints were unchanged.

The holds removed two of 2,429 available URL clues immediately. Before any fresh visits, that left 1,712 rentals and 715 sales, or 2,427 in all, including 55 pilot clues. The 2,434 figure above assumes a separate replay of 503 coded visits.

In a second isolated copy I ran the actual migrations and triggers with the archived writer from `d9bda14` and the revised writer. The old writer kept all three historical claims on hold. Combining their saved identifiers with the later coded readings allowed two to return to human review. Only one had a visible street heading. Neither produced a point. The third stayed on hold for the road-type conflict. A later old write withheld all three again and suppressed the current detail annotations.

The historical database contained no reviews or released rules. With invented records, a previously approved point disappeared on migration. It stayed hidden after an older write and a successful new check, returned after an explicit new approval, and disappeared after another old write.

I reproduced a stale display after an initial downgrade followed by an old write. The revised downgrade kept the superseded approval withdrawn. An old writer could submit the claim for review again, but the point stayed hidden. A separate control kept a current commercial approval, a residential approval and the rule release intact. Repeating the migration cycle did not duplicate the withdrawal. I verified rollback and unchanged original database state. Simultaneous changes were outside this test.

## Review leads and limits

I reproduced 28 earlier directed suggestions and 16 remaining ones among 661 active shop rentals. The latter represent eight reciprocal pairs with no additions. Pilot suggestions fell from ten directed links to zero. In the separate browser fallback, the latest 669 rental pairs fell to seven and all 182 sale pairs disappeared. Eleven stale or contradictory peer controls stayed hidden and one unchanged control remained visible.

The historical inventories had no reviewed commercial groups. In a generated group, screening the winning point did not substitute another member. Two withdrawn rentals with points stayed outside active totals. A separately confirmed building may be shown by the review interface while the listing retains its server-side location classification.

I checked the new private queue against the earlier 533 offers. The nine road type disagreements and 43 further conflicts between map and registry added 52 offers. Another four registry warnings concerned offers already in the queue. I reproduced the membership and reasons for all 585 offers, including all 204 pilot offers. Three of 34 review pairs require point conflicts to be resolved first. None of these comparisons establishes that two ads describe one unit. Confirming a precise location still requires reliable evidence tied to the advertised property.

## Independent verification forms

I rebuilt the sample from the frozen observations and checked every case code and lookup entry. The 503 attempted offers and 585 queue entries overlapped on 289 offers. The forms added 50 other rentals and 50 other sales for 899 offers in total. All 46 saved points were included.

My separate price, area and district comparison found the same 80 eligible cross-portal pairs. All were rentals. They shared 123 observations, with one ad in 14 pairs. Of the 80, 43 had equal terms, 36 were isolated, 34 passed the conflict checks and 13 had additional support. These comparisons cannot measure missed duplicates outside the sample.

The forms and lookup contained no predictions. I reproduced every decision and the blank scores. I also tested invented answers in memory, including negative answers, zero floors and missing labels. The scores matched separate counts and all 36 malformed submissions were rejected. No independent property answers were supplied. Physical accuracy remains unknown.

## Which ads were present in a scan

I compared three local histories. The 22 December copy matched the later history on 28 completed source scans and all 55,802 observation records. No scan in the separate 19 December copy matched that history on both source and time.

Direct and reused observations gave 55 complete scans. For the other 37, I recovered 110,885 memberships from direct records and saved last sightings, up from 55,691 direct records alone. I recovered both final scans on 22 December in full. I checked the exact time, source, last completed scan, active state, zero misses and current observation. The rental scan contained 16,991 ads, including 16,909 without a new observation. The sale scan contained 37,193, including 37,066 without a new observation.

For one earlier sale scan, the saved missing streaks identified all 17 absent ads. This left exactly 37,038 on 19 December. Including that completion gave 147,863 confirmed memberships across the original 37 incomplete scans. These counts cover all property types. Reusing an observation cannot establish that the advertised facts were unchanged.

I reconstructed one more sale scan on 23 December by assuming withdrawal after at least three consecutive misses spanning at least 24 hours, measured by observation times. Six later withdrawals then rule out six potential members. That leaves 37,277 ads, including 2,604 commercial ads. Of the 798 ads without a direct record, 92 were commercial.

I generated two hypothetical histories in memory. Both matched all 92 scan totals, direct records, 55 retained sets, lifecycle transitions and the saved states in both matching snapshots. They differed in every one of the remaining 33 scans. Their summed commercial counts differed by 173. This demonstrates ambiguity under those constraints. Neither history was checked against original page contents or run digests.

## Page layout and transaction checks

I reran 68 synthetic cases with readers from `924665b` and `d2d8a7a`. Both retained all 26 intended positives. The earlier reader accepted 39 of 42 negative cases and the later reader accepted none under the tested criteria. The duplicate JSON examples in this set checked terms only. Separate tests exposed location claims that still survived a malformed offer, along with missed withdrawal notices and visible contradictions beside hidden elements.

I then compared `d2d8a7a` with `b70cf05` on 66 visibility and identity controls. Both retained 21 intended positives. The revised reader reduced false assertions from 42 to zero. I also ran a separate set of 45 cases that exercised hidden styles, duplicate and competing offers, transaction changes in titles, Bulgarian status notices and visible contradictions beside hidden elements. The earlier reader made 27 false assertions among 37 negative cases. The revised reader made none. Both retained all eight intended positives. These suites overlap and include cases disclosed during development. Their counts cannot be combined or used to estimate live error rates.

A further 50 cases tested conflicting structured offers and notices. Starting from `b70cf05`, I reproduced a drop from 24 false assertions to zero among 30 negative cases. Both versions retained 19 of 20 intended positives. A cancelled meeting mentioned in the description still caused the reader to withhold the building claim. The conservative rule also withholds evidence when an additional structured offer cannot be identified clearly. Both earlier suites of 45 and 66 cases still passed after this change.

I checked the later visit against the original 40 observations, evenly split between rentals and sales. Only 38 had paired readings. Two unavailable pages supplied no comparison. The coded results showed no change between `924665b` and `d2d8a7a` on those 38. Both agreed with 32 recorded floor labels, 38 VAT treatments and 13 headings. Neither supplied a construction year. These are readings of the same publisher's pages. Without the original HTML, the coded records cannot test subsequent markup changes.

## Historical agreement across collectors

I rebuilt the three active commercial cohorts from the isolated databases and masked each final direct reading in turn. All 90 comparisons agreed with the report across three snapshots, two cohorts, three fields and five rules. The latest snapshot had 7,283 offers and 16,895 direct observations. Measuring the seven days before the last sighting instead of the final direct observation reduced eligible floor estimates from 3,268 to 261 and VAT estimates from 3,271 to 220. Every difference involved Imot rentals or sales. This measures agreement with saved readings. It uses current listing terms and cannot establish a property's floor or location.

In one history, two Address scans roughly nine minutes apart on 17 December shared 48 offers with unchanged non-floor fields. Floor coverage rose from 13 to 31. All 18 additions had unchanged map points and 12 indicated ground level. All 18 were blank in 20 earlier scans and consistent across the next ten including the change. Of 46 offers with stable terms across that history and the latest snapshot, 17 lost a floor, including 11 ground levels. Sixteen of the losses came from those 18 additions. The histories overlap and cannot identify the cause of the switch.

## Floor, map and cache controls

Against `18a1934`, I reproduced a fall from 54 false assertions to zero in 66 negative collector tests. Both readers retained 31 positives. My separate 70 examples found a conflicting map declaration. After the fix, false assertions fell from 35 to zero in 56 negatives with all 14 positives retained. I also checked 14 alternative coordinate labels. Each could veto a conflicting value and none could supply a missing primary value.

Against `d9bda14`, the revised cache passed all 17 tests. False assertions fell from five to zero in nine negatives. Correct readings rose from four to eight in eight positives. These synthetic suites overlap and include cases disclosed during development. They cannot establish live error rates.

## Earlier floors in cross-portal comparisons

I rebuilt the 80 rental pairs within the area and price tolerances from the 30 December inventory and the combined checks. Membership matched the blinded form. I recovered the same 34 review leads and the same 13 with additional support before consulting earlier floors. I kept those decisions fixed.

One earlier copy had stable terms on both sides for 74 pairs. Current floors agreed in 11 and differed in 13. Earlier floors allowed eight more agreements and 18 more differences, leaving 24 unresolved. The other copy had stable terms for all 80 but supplied no additional comparisons. Just two of the 34 leads gained a comparison. Both agreed.

The 26 additional comparisons used only six earlier Address ads against 26 distinct counterpart ads. Three earlier ads produced both outcomes. One accounted for 14 comparisons and 13 of the 18 differences. Omitting it leaves seven agreements and five differences. These counts cannot establish how often ads describe the same unit or whether any map point is correct.

## What photo references can establish

I checked saved covers, arrays and galleries with matching listing URLs, without fetching images. Across all three inventories I found no shared cross-portal URL, lowercase path, filename or filename stem, even when comparing different snapshots. Keeping only digits from stems produced nine shared keys across 101 rental pairs in the latest inventory. Three pairs agreed on district after applying aliases, 40 on kind, none on area and one on price. Pooling dates added five pairs. None of the 106 agreed within five percent on both area and price.

Within each source I required each ad to have exactly one possible counterpart in both directions. Literal references recovered 6,791 of 7,137 shared ads from the early copy and 6,636 of 6,991 from the prior copy. All had different observation times. Yet 68,839 of 69,015 latest references contained the ad identifier in the path. Excluding such references left just 11 and 10 literal matches respectively. Removing true edges before testing uniqueness exposed the same wrong digits-only pair in both comparisons. Repeated references can help trace an ad within one portal. They do not verify image content, a shared unit or a physical location.

## Delayed map resources

In a local Chrome test using the installed MapLibre and the commercial layer, I tried both orders of style availability and listing response. With unrelated vector tiles held back, `414fa1f` showed no circles. `62edfa0` showed the single offer and the grouped pair when font data could arrive. Holding back the font request hid the pair, even after tiles finished.

Separating count labels from marker data restored both circles with font data delayed, on shared and separate local origins. All 12 forced refreshes showed the latest eligible circles and group sizes. A hidden offer stayed off the map. Closing, detaching or disposing before the style arrived prevented a late render. Replacing the style restored both circles without duplicating application listeners.

These checks used synthetic listings. They measured rendered circles and count data. They did not test the readability of font labels, initial base map availability or the accuracy of physical locations.
