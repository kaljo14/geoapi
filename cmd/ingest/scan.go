package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const search = "https://address.bg/rent/sofia/l4451?estateTypes=16,6,1,13,20,28,29,26,22,19,21,25"
const version = "address-v1"

type manifest struct {
	Version  string    `json:"version"`
	Search   string    `json:"search"`
	Pages    []int32   `json:"pages"`
	Last     int       `json:"last_page"`
	Total    int       `json:"total"`
	Observed time.Time `json:"observed_at"`
}

type observation struct {
	ID          int64     `json:"offer_id"`
	URL         string    `json:"url"`
	Kind        string    `json:"property_type"`
	District    *string   `json:"neighborhood"`
	Area        string    `json:"area_sqm"`
	Price       *string   `json:"price_eur"`
	Floor       *int16    `json:"floor"`
	Lat         *float64  `json:"lat"`
	Lng         *float64  `json:"lng"`
	Geo         string    `json:"geo_source"`
	Transaction string    `json:"transaction"`
	Period      string    `json:"period"`
	Currency    string    `json:"currency"`
	VAT         string    `json:"vat"`
	Scraped     time.Time `json:"scraped_at,omitzero"`
}

type scan struct {
	manifest
	Rows []observation
	Hash string
}

var listingURL = regexp.MustCompile(`^https://address\.bg/[\pL0-9_-]*offer[0-9]+/?$`)
var money = regexp.MustCompile(`^(0|[1-9][0-9]{0,9})\.[0-9]{2}$`)

func validAmount(s string) bool { return money.MatchString(s) && s != "0.00" }
func validLabel(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 640 && !strings.ContainsRune(s, 0)
}
func (o observation) valid(t time.Time) bool {
	if o.ID <= 0 || !o.Scraped.Equal(t) || !listingURL.MatchString(o.URL) || !validLabel(o.Kind) ||
		(o.District != nil && !validLabel(*o.District)) || !validAmount(o.Area) || (o.Price != nil && !validAmount(*o.Price)) ||
		o.Transaction != "rent" || o.Period != "month" || o.Currency != "EUR" || o.VAT != "unknown" {
		return false
	}
	if o.Lat == nil || o.Lng == nil {
		return o.Lat == nil && o.Lng == nil && o.Geo == "none"
	}
	return (o.Geo == "search_api" || o.Geo == "listing_page") && *o.Lat >= 42.45 && *o.Lat <= 42.95 && *o.Lng >= 23 && *o.Lng <= 23.65
}

// Nullable fields must be explicit. A missing price key could mean schema drift.
func decodeObservation(line []byte, o *observation) bool {
	var fields map[string]json.RawMessage
	if !decode(line, o) || json.Unmarshal(line, &fields) != nil {
		return false
	}
	for _, key := range []string{"price_eur", "floor", "neighborhood", "lat", "lng"} {
		if fields[key] == nil {
			return false
		}
	}
	return true
}

func decode(line []byte, target any) bool {
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	return d.Decode(target) == nil && d.Decode(new(any)) == io.EOF
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func parse(r io.Reader) (*scan, error) {
	lines := bufio.NewScanner(r)
	var s scan
	if !lines.Scan() || !decode(lines.Bytes(), &s.manifest) || s.Version != version || s.Search != search ||
		s.Observed.IsZero() || s.Observed.Nanosecond()%1000 != 0 || s.Observed.After(time.Now().Add(time.Minute)) || s.Last != len(s.Pages) || s.Last < 1 || s.Last > 100 || s.Total < 1 || s.Total > 2000 {
		return nil, errors.New("invalid scan manifest")
	}
	total := 0
	for _, n := range s.Pages {
		if n < 1 {
			return nil, errors.New("empty page")
		}
		total += int(n)
	}
	if total != s.Total {
		return nil, errors.New("page count mismatch")
	}
	seen := map[int64]bool{}
	for lines.Scan() {
		var o observation
		if len(s.Rows) >= total || !decodeObservation(lines.Bytes(), &o) || !o.valid(s.Observed) || seen[o.ID] {
			return nil, fmt.Errorf("invalid or duplicate observation on line %d", len(s.Rows)+2)
		}
		seen[o.ID] = true
		o.Scraped = time.Time{} // exclude the crawl clock from business hashes
		s.Rows = append(s.Rows, o)
	}
	if lines.Err() != nil || len(s.Rows) != total {
		return nil, errors.New("truncated scan")
	}
	data, _ := json.Marshal(s.Rows)
	s.Hash = digest(data)
	return &s, nil
}
