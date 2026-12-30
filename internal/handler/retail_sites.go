package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf16"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var siteUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

type siteEdit struct {
	Account  string          `json:"account"`
	ID       string          `json:"id"`
	Revision int64           `json:"revision"`
	Data     json.RawMessage `json:"data"`
}

// Match the exact, case-sensitive field names read by the browser. A document
// that cannot be reopened should never displace a usable revision.
var siteAmount = regexp.MustCompile(`^[0-9]{1,9}([.,][0-9]{1,2})?$`)
var siteStages = []string{"lead", "check", "shortlist", "accepted", "rejected", "archived"}
var siteChecks = []string{"Frontage", "Depth", "Floor", "Access", "Deliveries", "Parking",
	"Permitted use evidence", "Ventilation", "Utilities", "Lease constraints"}

type siteObject = map[string]any

func siteText(o siteObject, key string) string {
	s, _ := o[key].(string)
	return strings.TrimSpace(s)
}

func siteStrings(o siteObject, keys ...string) bool {
	for _, key := range keys {
		if _, ok := o[key].(string); !ok {
			return false
		}
	}
	return true
}

func siteDay(v any, today string) bool {
	day, _ := v.(string)
	_, err := time.Parse(time.DateOnly, day)
	return err == nil && day <= today
}

func sitePoint(v any, sofia bool) bool {
	point, _ := v.(siteObject)
	lat, okLat := point["lat"].(float64)
	lng, okLng := point["lng"].(float64)
	if !okLat || !okLng || lat < -90 || lat > 90 || lng < -180 || lng > 180 {
		return false
	}
	return !sofia || (lat >= 42.55 && lat <= 42.85 && lng >= 23.15 && lng <= 23.60)
}

func validSiteLocation(v any, today string) bool {
	loc, _ := v.(siteObject)
	if !siteStrings(loc, "address", "building", "unit", "entrance", "source", "reviewer", "date") ||
		(loc["point"] != nil && !sitePoint(loc["point"], true)) {
		return false
	}
	switch loc["evidence"] {
	case "candidate":
		return loc["date"] == "" || siteDay(loc["date"], today)
	case "visit", "contact":
		return loc["point"] != nil && siteDay(loc["date"], today) &&
			siteText(loc, "source") != "" && siteText(loc, "reviewer") != ""
	}
	return false
}

func validSiteSource(src siteObject) bool {
	if !siteStrings(src, "label", "observedAt", "status") || siteText(src, "key") == "" ||
		(src["kind"] != "rent" && src["kind"] != "sale" && src["kind"] != "manual") ||
		(src["original"] != nil && !sitePoint(src["original"], false)) {
		return false
	}
	if _, ok := src["savedPin"].(bool); !ok && src["savedPin"] != nil {
		return false
	}
	if src["asking"] != nil {
		asking, ok := src["asking"].(siteObject)
		if !ok {
			return false
		}
		for _, k := range []string{"price_eur", "price_usd", "area_sqm", "area_max_sqm"} {
			if _, ok := asking[k].(float64); !ok && asking[k] != nil {
				return false
			}
		}
		if _, ok := asking["price_from"].(bool); !ok && asking["price_from"] != nil {
			return false
		}
		if vat := asking["vat"]; vat != nil && vat != "unknown" && vat != "included" && vat != "excluded" {
			return false
		}
	}
	return true
}

func (s siteEdit) valid() bool { return s.validAt(time.Now()) }

func (s siteEdit) validAt(now time.Time) bool {
	if !siteUUID.MatchString(s.ID) || s.Revision < 0 || s.Revision >= 1<<53-1 || len(s.Data) > 65536 {
		return false
	}
	var doc siteObject
	if json.Unmarshal(s.Data, &doc) != nil || doc["schema"] != float64(1) ||
		!siteStrings(doc, "name", "district", "format", "requirements", "nextAction", "due", "notes", "decision") {
		return false
	}
	name := doc["name"].(string)
	stage, _ := doc["stage"].(string)
	if strings.TrimSpace(name) == "" || len(utf16.Encode([]rune(name))) > 120 ||
		!slices.Contains(siteStages, stage) {
		return false
	}
	zone, err := time.LoadLocation("Europe/Sofia")
	if err != nil {
		return false
	}
	today := now.In(zone).Format(time.DateOnly)
	if !validSiteLocation(doc["location"], today) || !validSiteSelection(doc, today) {
		return false
	}
	for _, key := range []string{"sources", "history", "visits", "corrections"} {
		items, ok := doc[key].([]any)
		if !ok {
			return false
		}
		for _, item := range items {
			o, _ := item.(siteObject)
			switch key {
			case "sources", "history":
				if !validSiteSource(o) {
					return false
				}
			case "visits":
				if !siteDay(o["date"], today) || siteText(o, "note") == "" {
					return false
				}
			case "corrections":
				if _, err := time.Parse(time.RFC3339, siteText(o, "changedAt")); err != nil || !validSiteLocation(o["prior"], today) {
					return false
				}
			}
		}
	}
	if entries, present := doc["decisions"]; present {
		decisions, ok := entries.([]any)
		if !ok {
			return false
		}
		for _, raw := range decisions {
			entry, _ := raw.(siteObject)
			stageName, _ := entry["stage"].(string)
			if _, err := time.Parse(time.RFC3339, siteText(entry, "changedAt")); err != nil ||
				!slices.Contains(siteStages, stageName) || !siteStrings(entry, "reason") {
				return false
			}
		}
	}
	checks, _ := doc["checks"].(siteObject)
	for _, key := range siteChecks {
		check, _ := checks[key].(siteObject)
		status := check["status"]
		if _, ok := check["required"].(bool); !ok || (status != "unknown" && status != "pass" && status != "fail") {
			return false
		}
	}
	costs, _ := doc["costs"].(siteObject)
	for _, key := range []string{"rent", "extras", "upfront", "estimate"} {
		amount, ok := costs[key].(string)
		if !ok || (amount != "" && !siteAmount.MatchString(strings.TrimSpace(amount))) {
			return false
		}
	}
	vat := costs["vat"]
	return vat == "unknown" || vat == "included" || vat == "excluded"
}

const siteJSON = "jsonb_build_object('id',site_id,'revision',revision,'updatedAt',updated_at,'data',document)"
const listSitesSQL = "SELECT coalesce(jsonb_agg(" + siteJSON + " ORDER BY updated_at DESC,site_id),'[]'::jsonb) FROM retail_sites WHERE owner_id=$1"
const createSiteSQL = "INSERT INTO retail_sites (owner_id,site_id,document,revision) VALUES ($1,$2::text::uuid,$3,1) ON CONFLICT DO NOTHING RETURNING " + siteJSON
const updateSiteSQL = "UPDATE retail_sites SET document=$3, revision=revision+1,updated_at=now() WHERE owner_id=$1 AND site_id=$2::text::uuid AND revision=$4 RETURNING " + siteJSON

// Serialize creates for one account so GET can always serve the full workspace.
func saveSite(ctx context.Context, pool *pgxpool.Pool, owner string, s siteEdit, out *[]byte) error {
	if s.Revision > 0 {
		return pool.QueryRow(ctx, updateSiteSQL, owner, s.ID, s.Data, s.Revision).Scan(out)
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 34791))", owner); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM retail_sites WHERE owner_id=$1", owner).Scan(&count); err != nil {
			return err
		}
		if count >= 200 {
			return errSiteLimit
		}
		return tx.QueryRow(ctx, createSiteSQL, owner, s.ID, s.Data).Scan(out)
	})
}

var errSiteLimit = errors.New("site limit reached")

func RegisterRetailSites(router chi.Router, pool *pgxpool.Pool) {
	keys := new(siteKeys)
	h := privateSites(pool, keys.session)
	router.Get("/api/retail-sites", h)
	router.Post("/api/retail-sites", h)
}
func privateSites(pool *pgxpool.Pool, session func(*http.Request) (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		owner, err := session(r)
		if errors.Is(err, errSiteSession) || (err == nil && owner == "") {
			http.Error(w, "Sign in to manage sites", http.StatusUnauthorized)
			return
		}
		if err != nil {
			http.Error(w, "Session check unavailable", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		var result []byte
		if r.Method == http.MethodGet {
			err = pool.QueryRow(ctx, listSitesSQL, owner).Scan(&result)
		} else {
			var edit siteEdit
			d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 70*1024))
			d.DisallowUnknownFields()
			if d.Decode(&edit) != nil || d.Decode(new(json.RawMessage)) != io.EOF || !edit.valid() {
				http.Error(w, "Invalid site", http.StatusBadRequest)
				return
			}
			// Reject in-flight edits started by a different signed-in account.
			if edit.Account != owner {
				http.Error(w, "Session changed", http.StatusForbidden)
				return
			}
			err = saveSite(ctx, pool, owner, edit, &result)
		}
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			http.Error(w, "Site changed", http.StatusConflict)
		case errors.Is(err, errSiteLimit):
			http.Error(w, "Site limit reached", http.StatusUnprocessableEntity)
		case err != nil:
			http.Error(w, "Site workspace unavailable", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(struct {
				Account string          `json:"account"`
				Result  json.RawMessage `json:"result"`
			}{owner, result})
		}
	}
}
