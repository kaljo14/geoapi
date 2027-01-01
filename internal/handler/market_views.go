package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

func readMarketView(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, log *zap.Logger, sale bool, queueWait time.Duration) bool {
	q := r.URL.Query()
	if r.Method == http.MethodPost {
		var params map[string]string
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024))
		if err := decoder.Decode(&params); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			http.Error(w, "Invalid market filters", http.StatusBadRequest)
			return true
		}
		if q.Has("region") || q.Has("settlement") {
			http.Error(w, "Send regional filters in the request body", http.StatusBadRequest)
			return true
		}
		q = make(url.Values, len(params))
		for name, value := range params {
			q.Set(name, value)
		}
	}
	view := q.Get("view")
	if q.Has("region") || q.Has("settlement") {
		allowed := []string{"viewport", "inventory", "no-pin", "facets", "summary", "activity", "archive",
			"version", "detail", "watchlist", "analytics", "analytics-history"}
		if !sale || q.Get("region") != "oblast" || !slices.Contains(allowed, view) {
			http.Error(w, "Invalid regional market view", http.StatusBadRequest)
			return true
		}
	}
	switch view {
	case "summary", "activity", "inventory", "archive", "no-pin", "viewport", "analytics", "analytics-history", "detail", "version", "watchlist", "facets", "areas", "comparables", "neighborhood":
	case "nearby", "site-analysis":
		if sale || r.Method != http.MethodPost || r.URL.RawQuery != "" {
			http.Error(w, "Send the rental site in the request body", http.StatusBadRequest)
			return true
		}
	default:
		return false
	}
	started := time.Now()
	args, err := marketParams(q, sale)
	if err != nil {
		http.Error(w, "Invalid market filters or cursor", http.StatusBadRequest)
		return true
	}

	oblast := q.Get("region") == "oblast"
	query := marketBase
	if !sale && (view == "archive" || view == "detail") {
		query = strings.Replace(query, "/* rental archive */", marketRentalArchive, 1)
	}

	switch view {
	case "summary":
		query += marketEvents + marketEventPage + marketMeta + marketSummaryStats + marketEventResult + marketSummaryFields + marketEventCardsEnd
	case "activity":
		query += marketEvents + marketEventPage + marketMeta + marketEventResult + marketEventCardsEnd
	case "facets":
		if oblast {
			query += oblastFacets
		} else {
			query += marketFacetsResult
		}
	case "neighborhood":
		query = strings.Replace(query, "/* rental archive */", " WHERE "+askingTerms, 1)
		query = strings.ReplaceAll(query, "JOIN offer_observations b ON b.id=o.current_observation", currentObservationLookup) + neighborhoodResult
	case "areas":
		query += marketAreasResult
	case "analytics":
		part := q.Get("part")
		switch part {
		case "overview", "comparison", "trends":
			log = log.With(zap.String("part", part))
		}
		query = marketAnalyticsQuery(part)
	case "analytics-history":
		query = marketHistory
	case "detail":
		query += marketDetail(sale)
		if sale && !oblast && os.Getenv("CADASTRE_ENABLED") == "1" && q.Get("cadastre") == "1" {
			query = strings.ReplaceAll(query, "NULL::jsonb /* card resolution */", saleResolution)
		}
	case "nearby":
		query = marketNearby
	case "site-analysis":
		query = marketSiteAnalysis
	case "comparables":
		args["rental"] = !sale
		query = strings.Replace(query, "listings AS NOT MATERIALIZED", "listings AS MATERIALIZED", 1)
		query = strings.Replace(query, "FROM winners o JOIN offer_observations b ON b.id=o.current_observation", comparableListings, 1)
		query += marketMeta + marketComparables
	case "version":
		query = marketMetaQuery + " SELECT to_jsonb(meta) FROM meta"
	case "viewport":
		if !oblast && q.Get("cluster") == "neighborhood" {
			query += marketMeta + marketNeighborhoodCounts
		} else {
			query += marketViewport + marketMeta + marketViewportResult
		}
	default:
		query += marketInventoryPage + marketMeta + marketInventoryResult
	}
	if oblast {
		query = oblastQuery(query)
	}

	// Current observation fields are needed for property filters and cards only.
	// Counts, grids, and unfiltered event membership can use the offers table alone.
	hasPropertyFilter := q.Has("allowed_types") || q.Get("settlement") != "" || q.Get("district") != "" || q.Get("type") != "" || q.Get("query") != "" ||
		q.Get("min") != "" || q.Get("max") != "" || q.Get("rate") != "" || q.Has("stars") || q.Has("searches") ||
		q.Get("min_price") != "" || q.Get("max_area") != "" || q.Get("min_rate") != "" || q.Get("vat") != ""
	// Combined property filters can make the planner start at historical
	// observations and rescan all offers for each past match. Look up only
	// the current observation, including for the summary's active totals.
	filteredEvents := (view == "summary" || view == "activity") && hasPropertyFilter
	filteredAnalytics := view == "analytics" && (hasPropertyFilter || q.Get("location") != "" || q.Get("polygon") != "" || q.Get("source") != "")
	// Full analytics also disables nested loops for historical pairs.
	// Keep the current inventory on primary-key lookups in that plan, even
	// with no filters, so it avoids hashing the entire observation archive.
	trends := view == "analytics" && q.Get("part") != "overview" && q.Get("part") != "comparison"
	// Commercial map counts and cards must look up current observations
	// only. Scanning every historical observation can exceed the map timeout.
	typedListings := !oblast && (q.Has("allowed_types") || q.Has("searches") || q.Get("type") != "") &&
		(view == "viewport" || view == "inventory" || view == "no-pin" || view == "watchlist")
	if typedListings && view == "viewport" {
		// Count and map the same narrow set of winning IDs and locations once.
		query = strings.Replace(query, "viewport_base AS NOT MATERIALIZED", "viewport_base AS MATERIALIZED", 1)
	}
	if filteredEvents || filteredAnalytics || trends || typedListings {
		// Both the duplicate ranking and winner projection use this lookup.
		query = strings.ReplaceAll(query, "JOIN offer_observations b ON b.id=o.current_observation", currentObservationLookup)
	}
	if !hasPropertyFilter {
		query = strings.ReplaceAll(query, "JOIN filtered l ON l.source=obs.source AND l.external_id=obs.external_id",
			"JOIN winners l ON l.source=obs.source AND l.external_id=obs.external_id AND "+marketLocationFilters)
		query = strings.Replace(query, "SELECT source,external_id,location FROM filtered WHERE lifecycle='active'",
			"SELECT source,external_id,location FROM winners l WHERE lifecycle='active' AND "+marketLocationFilters, 1)
		if view == "summary" {
			query = strings.Replace(query, "FROM filtered WHERE lifecycle='active'",
				"FROM winners l WHERE lifecycle='active' AND "+marketLocationFilters, 1)
		}
	}

	if !sale && view != "comparables" && os.Getenv("CADASTRE_ENABLED") == "1" && q.Get("cadastre") == "1" {
		// The cadastre view aggregates candidate buildings. Resolve only selected cards.
		query = strings.ReplaceAll(query, "NULL::jsonb /* card resolution */", rentalCardResolution)
	}

	// Whole-history analytics can exceed the normal map budget on the Pi.
	// Keep room for the queue and response under the 15s HTTP write limit.
	budget := 5 * time.Second
	if view == "analytics" {
		budget = 13 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()
	statementLimit := strconv.FormatInt((budget - 500*time.Millisecond).Milliseconds(), 10)
	var body []byte
	acquireStarted := time.Now()
	var poolWait time.Duration
	pinCheck := !oblast && strings.Contains(query, "@pinIssues")
	options := pgx.TxOptions{AccessMode: pgx.ReadOnly}
	if pinCheck {
		// Do not apply a rejection from one observation to a later page.
		options.IsoLevel = pgx.RepeatableRead
	}
	err = pgx.BeginTxFunc(ctx, pool, options, func(tx pgx.Tx) error {
		poolWait = time.Since(acquireStarted)
		if _, err := tx.Exec(ctx, "SELECT set_config('max_parallel_workers_per_gather','0',true), set_config('statement_timeout',$1,true), set_config('jit','off',true)", statementLimit); err != nil {
			return err
		}
		// A generic prepared plan cannot discard unused optional predicates.
		// The same query serves everything from one district to both full markets.
		if filteredEvents || view == "analytics" || view == "analytics-history" || (oblast && view == "facets") {
			if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = force_custom_plan"); err != nil {
				return err
			}
		}
		// The planner underestimates both filtered JSON fields and the number
		// of ads referenced by a scan. A loop over paired endpoints can rescan
		// the entire closing inventory once per opening ad even without filters.
		// Keep the override local to the read, never the connection pool.
		if filteredAnalytics || trends || view == "analytics-history" {
			if _, err := tx.Exec(ctx, "SET LOCAL enable_nestloop = off"); err != nil {
				return err
			}
		}
		if view == "nearby" || view == "site-analysis" {
			// Older places imports store UTC observation times without a zone.
			if _, err := tx.Exec(ctx, "SET LOCAL TIME ZONE 'UTC'"); err != nil {
				return err
			}
		}
		if pinCheck {
			rejected, err := commercialPinIssues(ctx, tx, args)
			if err != nil {
				return err
			}
			args["pinIssues"] = rejected
		}
		return tx.QueryRow(ctx, query, args).Scan(&body)
	})
	if err != nil {
		log.Warn("market read failed", zap.String("view", view), zap.Bool("sale", sale), zap.Duration("elapsed", time.Since(started)), zap.Error(err))
		http.Error(w, "Market temporarily unavailable", http.StatusServiceUnavailable)
		return true
	}
	if len(body) > 1024*1024 {
		log.Warn("market response exceeded limit", zap.String("view", view), zap.Int("bytes", len(body)))
		http.Error(w, "Market response too large", http.StatusServiceUnavailable)
		return true
	}
	log.Info("market read", zap.String("view", view), zap.Bool("sale", sale), zap.Duration("elapsed", time.Since(started)), zap.Duration("queue_wait", queueWait), zap.Duration("pool_and_begin", poolWait), zap.Int("bytes", len(body)))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Market-View", view)
	if _, err := w.Write(body); err != nil {
		log.Debug("market response canceled", zap.Error(err))
	}
	return true
}

func marketType(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "къща", "къща/вила", "вила", "етаж от къща", "house", "houses", "villa", "villas", "къщи":
		return "Houses"
	}
	return kind
}

// Decode direct and saved areas identically. JSON null normally decodes
// to float64(0), and a short saved ring used to silently match the city.
type marketPolygon [][2]float64

func (polygon *marketPolygon) UnmarshalJSON(input []byte) error {
	var raw [][]*float64
	invalid := errors.New("invalid search polygon")
	if err := json.Unmarshal(input, &raw); err != nil || len(raw) > 200 {
		return invalid
	}
	points := make(marketPolygon, 0, len(raw))
	var first, second [2]float64
	hasArea := false
	for i, v := range raw {
		if len(v) != 2 || v[0] == nil || v[1] == nil || math.Abs(*v[0]) > 180 || math.Abs(*v[1]) > 90 {
			return invalid
		}
		pt := [2]float64{*v[0], *v[1]}
		switch {
		case i == 0:
			first, second = pt, pt
		case first == second:
			second = pt
		case (pt[0]-first[0])*(second[1]-first[1]) != (pt[1]-first[1])*(second[0]-first[0]):
			hasArea = true
		}
		points = append(points, pt)
	}
	if len(points) > 0 && !hasArea {
		return invalid
	}
	*polygon = points
	return nil
}

func marketParams(q url.Values, sale bool) (pgx.NamedArgs, error) {
	view := q.Get("view")
	if view == "nearby" {
		return nearbyParams(q, sale)
	}
	if view == "site-analysis" {
		return siteAnalysisParams(q, sale)
	}
	sources := []string{"address", "bgproperties", "home2u", "imoti", "imot"}
	invalid := errors.New("invalid parameters")
	suffix := ""
	aliases := cityAliases
	district := cityName(q.Get("district"))
	if view == "neighborhood" && (!sale || district == "") {
		return nil, invalid
	}
	search := strings.ToLower(marketType(strings.TrimSpace(q.Get("query"))))
	if sale {
		suffix = "_sale"
	}
	if q.Has("region") || q.Has("settlement") {
		if !sale || q.Get("region") != "oblast" || (q.Has("settlement") && q.Has("district")) || len(q.Get("settlement")) > 128 {
			return nil, invalid
		}
		aliases = settlementAliases
		district = q.Get("district")
		suffix = "_oblast_sale"
		if q.Has("settlement") {
			district = q.Get("settlement")
		}
		district = settlementName(district)
		if search != "" {
			search = strings.ToLower(settlementName(search))
		}
	} else {
		search = strings.ToLower(cityName(search))
	}
	for i := range sources {
		sources[i] += suffix
	}
	if cursor := q.Get("after_source"); suffix == "_oblast_sale" && cursor != "" && !slices.Contains(sources, cursor) {
		return nil, invalid
	}
	limit := 50
	switch view {
	case "summary":
		limit = 8
	case "viewport":
		limit = 250
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > limit {
			return nil, invalid
		}
		limit = n
	}
	var from, through, afterTime, publishedFrom, publishedThrough *time.Time
	for name, dst := range map[string]**time.Time{"from": &from, "through": &through, "after_time": &afterTime, "published_from": &publishedFrom, "published_through": &publishedThrough} {
		if raw := q.Get(name); raw != "" {
			value, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				return nil, invalid
			}
			*dst = &value
		}
	}
	var nums = make(map[string]*float64)
	if view == "analytics" || view == "analytics-history" {
		if from != nil && through != nil && !from.Before(*through) {
			return nil, invalid
		}
		if q.Has("before_day") {
			if _, err := time.Parse(time.DateOnly, q.Get("before_day")); err != nil || view != "analytics-history" {
				return nil, invalid
			}
		}
	}
	switch q.Get("vat") {
	case "", "included", "excluded", "unknown":
	default:
		return nil, invalid
	}
	for _, name := range []string{"min", "max", "rate", "percent", "min_price", "max_area", "min_rate"} {
		if raw := q.Get(name); raw != "" {
			value, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
				return nil, invalid
			}
			nums[name] = &value
		}
	}
	var bounds []float64
	if raw := q.Get("bounds"); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			value, err := strconv.ParseFloat(part, 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
				return nil, invalid
			}
			bounds = append(bounds, value)
		}
		if len(bounds) != 4 || bounds[0] < -180 || bounds[1] < -90 || bounds[2] > 180 || bounds[3] > 90 || bounds[0] >= bounds[2] || bounds[1] >= bounds[3] {
			return nil, invalid
		}
	}
	if view == "viewport" && len(bounds) == 0 {
		return nil, invalid
	}

	var polygon *string
	if raw := q.Get("polygon"); raw != "" {
		var vertices marketPolygon
		if len(raw) > 8192 || json.Unmarshal([]byte(raw), &vertices) != nil || len(vertices) < 3 {
			return nil, invalid
		}
		vertices = append(vertices, vertices[0])
		shape, _ := json.Marshal(struct {
			Type        string          `json:"type"`
			Coordinates []marketPolygon `json:"coordinates"`
		}{"Polygon", []marketPolygon{vertices}})
		encoded := string(shape)
		polygon = &encoded
	}

	var afterID *int64
	if raw := q.Get("after_id"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 1 {
			return nil, invalid
		}
		afterID = &value
	}
	if (view == "activity" || view == "summary") && (afterID == nil) != (afterTime == nil) {
		return nil, invalid
	}
	if len(q.Get("query")) > 256 || len(q.Get("district")) > 128 || len(q.Get("type")) > 128 ||
		len(q.Get("after_offer")) > 32 || len(q.Get("offer")) > 32 {
		return nil, invalid
	}
	source := q.Get("source")
	if source != "" {
		source += suffix
		if !slices.Contains(sources, source) {
			return nil, invalid
		}
	}
	offerSource := q.Get("offer_source")
	if offerSource != "" && sale {
		offerSource += suffix
	}
	band := 20
	if view == "comparables" && q.Get("band") != "" {
		value, err := strconv.Atoi(q.Get("band"))
		if err != nil || (value != 10 && value != 20 && value != 30) {
			return nil, invalid
		}
		band = value
	}
	if view == "detail" || view == "comparables" || view == "photos" {
		id, err := strconv.ParseInt(q.Get("offer"), 10, 64)
		if !slices.Contains(sources, offerSource) || err != nil || id < 1 {
			return nil, invalid
		}
	}
	// Limit the union of starred listings and saved rules to the current
	// workspace. An unrestricted brief must still respect that boundary.
	var allowedTypes []string
	if q.Has("allowed_types") {
		raw := q.Get("allowed_types")
		if len(raw) > 8192 || json.Unmarshal([]byte(raw), &allowedTypes) != nil || len(allowedTypes) == 0 || len(allowedTypes) > 50 {
			return nil, invalid
		}
		for i, typ := range allowedTypes {
			if strings.TrimSpace(typ) == "" || len(typ) > 256 {
				return nil, invalid
			}
			allowedTypes[i] = marketType(typ)
		}
	}
	watched := q.Has("stars") || q.Has("searches") || view == "watchlist"
	stars := []string{}
	if raw := q.Get("stars"); raw != "" {
		if len(raw) > 24000 || json.Unmarshal([]byte(raw), &stars) != nil || len(stars) > 500 {
			return nil, invalid
		}
	}
	type savedFilter struct {
		Polygon  marketPolygon `json:"polygon"`
		Source   string        `json:"source"`
		Type     string        `json:"type"`
		District string        `json:"district"`
		Location string        `json:"location"`
		Query    string        `json:"query"`
		Max      *float64      `json:"max"`
		Min      *float64      `json:"min"`
		Rate     *float64      `json:"rate"`
		MinPrice *float64      `json:"min_price"`
		MaxArea  *float64      `json:"max_area"`
		MinRate  *float64      `json:"min_rate"`
		VAT      string        `json:"vat"`
	}
	searches := []savedFilter{}
	if raw := q.Get("searches"); raw != "" {
		if len(raw) > 24000 || json.Unmarshal([]byte(raw), &searches) != nil || len(searches) > 50 {
			return nil, invalid
		}
	}
	// Business selector sends a union of property types. Avoid running the
	// full saved-search predicate for every type on every listing. Keep the
	// original rules together if any one of them also filters other fields.
	var searchTypes []string
	for i, saved := range searches {
		searches[i].Type = marketType(saved.Type)
		if saved.Type != "" && saved.Source == "" && saved.District == "" && saved.Location == "" &&
			saved.Query == "" && saved.VAT == "" && len(saved.Polygon) == 0 &&
			saved.Max == nil && saved.Min == nil && saved.Rate == nil &&
			saved.MinPrice == nil && saved.MaxArea == nil && saved.MinRate == nil {
			searchTypes = append(searchTypes, searches[i].Type)
		}
		if q.Has("region") {
			searches[i].District = settlementName(saved.District)
		} else {
			searches[i].District = cityName(saved.District)
			searches[i].Query = marketType(cityName(saved.Query))
		}
	}
	if len(searchTypes) != len(searches) {
		searchTypes = nil
	}
	encodedSearches, _ := json.Marshal(searches)
	var reviewed []string
	if raw := q.Get("reviewed"); raw != "" {
		if len(raw) > 24000 || json.Unmarshal([]byte(raw), &reviewed) != nil || len(reviewed) > 1000 {
			return nil, invalid
		}
	}
	if reviewed == nil {
		reviewed = []string{}
	}
	var due map[string]time.Time
	if view == "analytics" && q.Get("region") == "oblast" {
		due = oblastAskingDue(time.Now(), sources)
	} else if view == "analytics" || view == "neighborhood" {
		var err error
		due, err = askingDue(time.Now(), sale)
		if err != nil {
			return nil, err
		}
	}
	return pgx.NamedArgs{
		"askingDue": due, "sale": sale,
		"beforeDay":   q.Get("before_day"),
		"poolHistory": q.Get("pool") == "1" && source == "",
		"aliases":     aliases, "pinIssues": "{}",
		"sources": sources, "source": source, "view": view, "limit": limit,
		"from": from, "through": through, "afterTime": afterTime, "afterID": afterID,
		"publishedFrom": publishedFrom, "publishedThrough": publishedThrough,
		"afterSource": q.Get("after_source"), "afterOffer": q.Get("after_offer"),
		"offerSource": offerSource, "offer": q.Get("offer"), "band": band,
		"kind": q.Get("kind"), "query": search,
		"district": district, "type": marketType(q.Get("type")), "location": q.Get("location"),
		"min": nums["min"], "max": nums["max"], "rate": nums["rate"], "percent": nums["percent"],
		"min_price": nums["min_price"], "max_area": nums["max_area"], "min_rate": nums["min_rate"], "vat": q.Get("vat"),
		"polygon": polygon, "bounds": bounds, "cluster": q.Get("cluster") == "1", "pins": q.Get("pins") == "1",
		"allowedTypes": allowedTypes,
		"watched":      watched, "stars": stars, "searchTypes": searchTypes, "searches": string(encodedSearches), "reviewed": reviewed,
	}, nil
}
