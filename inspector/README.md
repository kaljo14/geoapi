# Rental inspector

Run from this directory after starting either local Lonctus map stack.

```sh
docker compose up -d --build
docker compose logs --tail 20
```

Open [Rental review](http://127.0.0.1:8891/) or use Inspector in the local retail overview or original map header. This is a separate Compose project. Stop it with `docker compose down` before removing the map network. Keep the reviews volume. To run locally without model requests use `AI_ENABLED=0 docker compose up -d`.

## Data and review

The worker reads the shared GeoPulse rental feed at startup and every 30 minutes after processing. It retries failed reads in one minute. It does not access the database, sales, manual retail listings or scraper controls. The local SQLite volume stores findings, decisions and successful scan counts. Inactive findings remain in history. This is a single-user review surface without login. Keep it on loopback.

- Duplicate checks use a confirmed cadastral unit when present, or compatible floors, same type, area within 3% and approximate pins within 100 m across portals. Another check finds pairs with matching district, type, floor, exact area, rent and VAT status, even on one portal. It skips groups larger than two. Similar units can match by coincidence.
- A withdrawn listing with one matching active listing under a different ID on the same portal suggests a relisting. Historical baselines alone do not count.
- Checks include nonpositive rent or area, rent doubling or halving at unchanged area and VAT status, and unit rents below 0.3× or above 3× the district median for at least ten rentals of that type and VAT status. Starting prices, USD and area ranges are excluded from rent comparisons.
- Confirm, dismiss or reopen a finding. Review actions never merge, edit or remove offers. Changed listing evidence gets a separate review. Changes in sample size alone preserve decisions.

## AI

OpenCode runs in a fresh temporary directory with tools denied, no inherited API keys and no paid model selection. Only rule names, derived measurements, counts and booleans go to the hosted models. Identical inputs share a suggestion. The worker processes up to four groups of eight distinct inputs per scan. Check [OpenCode availability](https://opencode.ai/docs/zen/) before updating the two explicit free IDs in agent.py. A 429 stops AI work for this scan. Other failures allow the second free model. Invalid output stays queued. Suggestions cannot decide findings. Refresh the dashboard to see new results.

## Verification and K3s

Run `python3 -m unittest -v` with Python 3.11+ for offline tests. The image pins OpenCode 2.5.1 by architecture and checksum.

The K3s example is an unapplied template for a private namespace. Replace the image and feed placeholders with a published build and a reachable read-only JSON feed matching the rental API. Do not enable the unauthenticated local guest API on a public service. The template has no ingress or Service. Access through a local port forward to deployment/rental-inspector on 8891. Use one replica with persistent storage. The production Flux configuration is unchanged.
