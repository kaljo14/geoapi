# Lonctus analyst

Ask questions in English or Bulgarian about the local Sofia city data. GeoPulse runs the filtered queries and computes the statistics. The agent selects tools and explains the results. It has no SQL, file, shell or collection tools in the configured OpenCode profile.

## Use the configured workspace

From the **mymap** directory with the local API running, start a fresh OpenCode 2 session. The existing workshop default is unchanged.

```sh
opencode run --standalone --agent lonctus-analyst 'How many shops in Sofia are for rent at 50–150 m² up to €2,000 monthly? Show the median, VAT split, pin coverage and scan dates.'
```

For an interactive session, open OpenCode in that directory and select **lonctus-analyst**. The project configuration points at the local API on port 18080. When you use an external model, its provider receives the question and tool results. The local MCP process itself only queries GeoPulse.

After a fresh checkout or a server code change, build the executable from **mymap** and start a fresh session.

```sh
go -C neofyis-geopulse build -o bin/lonctus-mcp ./cmd/mcp-server
curl -fsS 'http://127.0.0.1:18080/api/rental-offers?view=version'
```

The version request checks the source clocks. Rebuilding the MCP executable does not update the data, apply migrations or restart the API.

## Connect a different local agent

In a client with local MCP support, select **stdio**. Use the absolute path printed by the first command below as the executable. Set the environment variable `GEOPULSE_API_URL` to `http://127.0.0.1:18080` for this Compose workspace. Without that setting the server expects port 8080. Copy [analyst.txt](analyst.txt) into the agent instructions and allow the 12 tools below. The older tracked executable in the repository root lacks the market tools.

```sh
echo "$PWD/neofyis-geopulse/bin/lonctus-mcp"
# Optional registration in Codex CLI, from mymap
codex mcp add lonctus --env GEOPULSE_API_URL=http://127.0.0.1:18080 -- "$PWD/neofyis-geopulse/bin/lonctus-mcp"
```

A hosted agent without local process access cannot reach this stdio connection. No remote endpoint or production credentials are configured.

| Question | Tool | Evidence and limits |
|---|---|---|
| Which districts and types can I filter? | `get_market_filters` | Exact active categories and advertised names per market |
| How many match and what do they ask? | `get_market_stats` | Full grouped inventory, eligible sample, rates, VAT, mapped coverage and detected event counts. Optional district or category breakdown |
| Show me ads I can check | `search_offers` | Source URLs, last sightings and terms. Copy both cursor fields for subsequent pages |
| What changed in a given window? | `get_market_changes` | Event examples and counts by kind. Check coverage. For timeouts use event_counts from stats with the same filters and dates |
| What happened to this ad? | `get_offer` | Use market, offer_source and offer_id as a string. Some API versions omit the comparable asking period |
| Is the asking rate typical? | `compare_offer` | Same district, type, VAT label and area band. Requires ten peers for a median |
| How did prices evolve? | `get_market_history`, `get_market_trends` | Daily portal snapshots and matched-ad changes answer different questions. Preserve gaps |
| Which businesses and stops are nearby? | `search_places`, `search_transit` | Operational records with coordinates, and stop IDs. Distances are straight-line. Business scrapes can be older than the ads. Transit service dates are unavailable |
| Which neighborhood covers this point? | `get_location_context` | Coordinates and SofiaPlan neighborhood properties where available |
| Which spaces were entered manually? | `list_retail_listings` | Separate records with unconfirmed transaction type and availability |

The MCP server retains two experimental tools for existing clients. The workspace analyst excludes `get_saturation` and `get_opportunity_heatmap` because those scores cannot substantiate site performance. The analyst covers the listed datasets. It does not expose every PostGIS layer, regional sales, private browser watchlists or raw backups.

## Check the answers

1. Ask the example question above. Compare its figures against the complete [filtered local response](http://127.0.0.1:18080/api/rental-offers?view=analytics&part=overview&type=Shop&min=50&max_area=150&max=2000). On the 19 December 2026 snapshot there were 205 grouped active offers, five pins and a median of €13.45/m²/month on 205 asks. Of these, 138 had unknown VAT terms and 67 excluded VAT. Expect different numbers as collections advance.
2. Ask about changes after the last source clock. The answer should say that observations are unavailable. A failed request and a scan without matching changes are distinct outcomes.
3. Ask “Колко тристайни апартамента се продават в Лозенец и каква е медианната цена на квадратен метър?” Verify the agent selected sale, 2-bedroom apartment and Лозенец, and distinguished the total listings from the priced sample.

See the [analytics contract](../../analytics-contract.md) for grouping, gaps, scan coverage and UTC offsets. To run offline checks from the backend directory, use `go test -race ./internal/mcp`.
