# Checking the private sample against independent facts

[Study](REPORT.md) · [Rebuild the inputs](README.md) · [Form generator and scorer](adjudicate.py)

The anonymous study scores transcription and consistency. It cannot certify an actual unit, entrance, level, taxable treatment or pair of ads. These forms let a reviewer supply independent, observation-specific answers later. They are blank. This workflow issues no requests, changes no offers and has no approval or publication path.

## What to check

| Form | Rows | Question |
|---|---:|---|
| `offers.csv` | 899 | Which level, VAT treatment and type of road applied to the advertised premises at the recorded time? |
| `pins.csv` | 46 | Did the original approximate point fall on the independently verified advertised building? |
| `pairs.csv` | 80 | Were both offers for the very same commercial unit? |

The first sample contains all 503 checked offers and 585 queue entries. They overlap on 289 offers. The remaining 100 are fixed controls picked by sorting a separate digest of source, ID, observation ID and last-seen timestamp, taking 50 other rentals and 50 other sales. All 204 pilot offers are included. The controls measure gaps outside these two selected groups. The combined sample is deliberately enriched, so avoid citywide extrapolation.

The pairs include every cross-portal comparison in scope within 5% on both area and price. Only 43 have identical terms, 36 are isolated, 34 survive the contradiction checks and 13 have extra support. Assess the rejected pairs as well. This sample can estimate errors **within this comparison set**. It cannot count unseen matches outside the blocking rules. All 46 earlier pins are included, even the four withheld after screening.

Four controls also have separate catalogue checks. The 80 pairs share 123 observations and one observation participates in 14 pairs. Do not treat pairs sharing a listing as independent trials. Preserve groups if estimating uncertainty.

## Prepare a fresh copy

From the backend worktree, use the completed, verified [full replay](README.md) and its original private archive. The folder for a new form set must be absent. Its parent must be private. Do not commit the files. To obtain two independent opinions, make two new folders and keep the readings separate until both are complete.

```sh
umask 077
export PYTHON="$PWD/../venv/bin/python"
out=../private/new-full
forms=../private/reader-one
archive=../../property-history/private/release-v1
"$PYTHON" -B quality/adjudicate.py prepare "$out" "$forms" --archive "$archive"
```

Only a case code and empty answer columns appear on the forms. Keep `lookup.jsonl` private and unchanged. It contains each code's source, ID, observation ID and last-seen time. Preserve that file with the exact forms. The case codes are deterministic pseudonyms and grant no access. Keep the queue, predictions, other reviewer’s results and source labels out of the initial reading. A coordinator can use the lookup to request or locate independent support. This protocol grants no authority to contact anyone or collect additional records.

## Record only supported answers

* Match the original offer and the historical observation first. Check market, premises, effective date and lease or sale terms. Later reuse of an ID, a changed price, a shared office or an adjacent storefront can invalidate a match. Keep the row entirely blank after the case code when the historical claim cannot be verified. Never substitute today's observation.
* On an answered row enter `yes` for `same_observation`. Use a single `basis` of `owner_confirmation`, `premises_check`, `signed_terms` or `official_record`. Record the UTC verification date as `YYYY-MM-DD` on or after the last recorded sighting of the ad or both ads. Keep supporting documents and any necessary audit trail under separate access controls, linked only by case code. No names, contact details, addresses or coordinates belong in the forms.
* Enter only fields that the stated basis actually substantiates. A building registry alone cannot verify VAT. If a separate basis is needed, use a separate copy of the forms and compare results per field. Resolve disagreements before combining evidence. Use an integer for `floor`, with 0 for ground and −1 for the first basement. Leave ambiguous split levels, entrances and shared facilities blank. For `vat` enter `included`, `excluded` or `not_charged` only for the advertised price, excluding unrelated service fees. For `road_type` use `ul` for улица, `bul` for булевард or `pl` for площад. Leave multiple frontages and unknowns blank.
* Establish building identity before comparing the saved approximate point to its verified footprint. Use `yes` or `no` for `same_building`. Keep boundary, multi-building and unverifiable cases blank. This measures a building-level test only. Even a positive comparison says nothing about the exact commercial entrance.
* Enter `yes` or `no` for `same_unit` only with evidence of a shared or different unit. Matching photos, building, price or advertiser alone cannot settle it. Neither answer transfers data between ads.

## Score the same cases before and after

```sh
"$PYTHON" -B quality/adjudicate.py score "$out" "$forms" --archive "$archive"
```

CSV files are UTF-8 with commas. Keep every case once, including unanswered cases. The scorer checks the frozen replay, lookup identities, dates, source category and allowed values. It cannot authenticate evidence. A blank comparison means unknown. A score of `null` means the denominator is zero. Report the labelled count for each field or decision alongside every rate.

Offer scores compare saved fields with undisputed structured fields for the full selected sample, pilot and controls. For road type only, the comparison uses the original and expanded **URL rules** before subsequent page checks. It measures the prefix, never the road name or position. Wrong means the prediction disagrees with a supplied value. Unsupported counts emitted values lacking a reference.

The binary tables compare treating each point or pair as a candidate. A false positive is selected with a verified negative answer. A false negative is withheld despite verified support. False positive rate uses all verified negatives, precision uses labelled selections and recall uses verified positives. Missing answers remain separate for selections and abstentions. A confirmed match still requires the separate operational review process.
